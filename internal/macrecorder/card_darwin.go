package macrecorder

/*
#include <stdlib.h>
#include "card_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/glyph"
)

// 이 파일은 녹화가 끝나면 뜨는 영상 카드 창을 다룬다. 배치와 문구는 Windows 판 카드와 같고, 단추 모양과 툴팁은 맥 판
// 캡처 창과 같다. 모든 함수는 메인 스레드에서 부른다.

// 캡션 단추. 왼쪽부터 고정, 재생, 닫기 순서다.
const (
	cardBtnNone = iota
	cardBtnPin
	cardBtnPlay
	cardBtnClose
)

// 카드의 크기(포인트).
const (
	cardImageWidth     = 360.0
	cardMinImageWidth  = 260.0
	cardMinImageHeight = 120.0
	cardMaxImageHeight = 320.0
	cardCaptionHeight  = 30.0
	cardBorder         = 1.0
	cardButtonWidth    = 32.0
	cardTitleLeft      = 10.0
	cardTitleGap       = 4.0 // 제목 끝과 고정 단추 사이의 간격
	cardBadgeWidth     = 116.0
	cardBadgeHeight    = 28.0
	cardCascade        = 28.0 // 연이어 열리는 카드 사이의 간격
	cardMaxSlots       = 64   // 겹치지 않는 자리를 찾아보는 횟수

	cardTipSeconds = 0.32 // 단추 위에 멈춘 뒤 툴팁을 띄우기까지의 시간
	cardTipGap     = 5.0  // 단추 아래 가장자리와 툴팁 사이 간격
)

const (
	cardTipPin   = "Pin always on top"
	cardTipUnpin = "Unpin window"
	cardTipPlay  = "Play in the default video player"
	cardTipClose = "Close and delete this clip"
	// cardTipCloseKept는 파일을 캡처 폴더에 보관한 클립의 문구다. 닫아도 파일은 남는다.
	cardTipCloseKept = "Close this card (the clip file is kept)"

	// VoiceOver가 읽는 단추 이름. 고정 단추는 툴팁 문구를 함께 쓴다.
	cardLabelPlay  = "Play video"
	cardLabelClose = "Close"
)

// cardColor는 0xRRGGBB 색이다.
type cardColor uint32

const (
	cardColorBack       cardColor = 0x18181B // 캡션과 테두리, 그림이 없을 때의 바탕
	cardColorTitle      cardColor = 0xF1F5F9
	cardColorBadgeBack  cardColor = 0x0F172A
	cardColorBadgeText  cardColor = 0xF8FAFC
	cardColorPlay       cardColor = 0x38BDF8
	cardColorClose      cardColor = 0xCBD5E1
	cardColorPin        cardColor = 0x94A3B8
	cardColorPinHover   cardColor = 0xF1F5F9
	cardColorWhite      cardColor = 0xFFFFFF
	cardColorPill       cardColor = 0x334155 // 마우스를 올린 단추
	cardColorPillPress  cardColor = 0x475569 // 누른 단추
	cardColorPinned     cardColor = 0x2563EB
	cardColorPinnedOver cardColor = 0x3B82F6
	cardColorPinnedDown cardColor = 0x1D4ED8
	cardColorCloseOver  cardColor = 0xE11D48
	cardColorCloseDown  cardColor = 0xBE123C
)

var (
	// openCardFile은 영상을 기본 플레이어로 열고 cardBeep은 경고음을 낸다. 화면 테스트는 기록만 하는 함수로 바꾼다.
	openCardFile = openInDefaultPlayer
	cardBeep     = func() { C.mrCardBeep() }

	cards          = make(map[uintptr]*card) // 열려 있는 카드
	lastCardHandle uintptr                   // 핸들은 다시 쓰지 않는다
)

// point는 Quartz 전역 좌표의 점이다(포인트).
type point struct{ X, Y float64 }

// card는 영상 카드 창 하나다.
type card struct {
	clip   *Clip
	origin point // 처음 놓인 자리
	pinned bool

	handle     uintptr
	metrics    cardMetrics
	onClosed   func(*card)
	closed     bool
	hoverBtn   int
	pressedBtn int
	tipBtn     int // 툴팁을 띄웠거나 띄우려는 단추
	tipVisible bool
}

// cardMetrics는 카드의 크기다. 창 왼쪽 위가 원점이다.
type cardMetrics struct {
	winW, winH float64
}

// newCardMetrics는 clipW×clipH 영상의 비율을 지키는 너비 360의 그림에 맞춰 카드 크기를 정한다.
func newCardMetrics(clipW, clipH int) cardMetrics {
	aspect := float64(clipW) / math.Max(1, float64(clipH))
	w := cardImageWidth
	h := math.Round(w / aspect)
	if h > cardMaxImageHeight {
		h = cardMaxImageHeight
		w = math.Round(h * aspect)
	}
	w = math.Max(w, cardMinImageWidth)
	h = math.Max(h, cardMinImageHeight)
	return cardMetrics{winW: w + 2*cardBorder, winH: cardCaptionHeight + h + cardBorder}
}

// imageRect는 첫 장면을 채워 그릴 자리다. 가늘고 긴 영상은 Windows 판처럼 이 자리에 맞게 늘인다.
func (m cardMetrics) imageRect() rect {
	return rect{X: cardBorder, Y: cardCaptionHeight, W: m.winW - 2*cardBorder, H: m.winH - cardCaptionHeight - cardBorder}
}

func (m cardMetrics) buttonRect(btn int) rect {
	return rect{X: m.winW - float64(cardBtnClose-btn+1)*cardButtonWidth, W: cardButtonWidth, H: cardCaptionHeight}
}

// buttonAt은 창 안의 점에 있는 단추다. 단추 밖이면 cardBtnNone이다.
func (m cardMetrics) buttonAt(x, y float64) int {
	for btn := cardBtnPin; btn <= cardBtnClose; btn++ {
		if m.buttonRect(btn).contains(x, y) {
			return btn
		}
	}
	return cardBtnNone
}

func (m cardMetrics) titleRect() rect {
	return rect{X: cardTitleLeft, W: m.buttonRect(cardBtnPin).X - cardTitleGap - cardTitleLeft, H: cardCaptionHeight}
}

// badgeRect는 그림 가운데의 배지 자리다. 1배 화면에서도 가장자리가 흐려지지 않게 정수로 맞춘다.
func (m cardMetrics) badgeRect() rect {
	img := m.imageRect()
	return rect{
		X: math.Floor(img.X + (img.W-cardBadgeWidth)/2), Y: math.Floor(img.Y + (img.H-cardBadgeHeight)/2),
		W: cardBadgeWidth, H: cardBadgeHeight,
	}
}

// cardPlacement는 녹화 영역의 왼쪽 위에서 시작하는 계단식 배치에서 slot번째 카드의 왼쪽 위 모서리다. 카드는 work
// 안에 둔다. 다음 slot은 오른쪽 아래로 옮겨 가다가 work를 벗어나게 되면 반대 방향으로 옮긴다.
func cardPlacement(work, region rect, m cardMetrics, slot int) point {
	off := float64(slot) * cardCascade
	along := func(start, size, lo, hi float64) float64 {
		base := math.Max(lo, math.Min(start, hi-size))
		v := base + off
		if v+size > hi {
			v = base - off
		}
		return math.Max(lo, math.Min(v, hi-size))
	}
	return point{
		X: along(region.X, m.winW, work.X, work.right()),
		Y: along(region.Y, m.winH, work.Y, work.bottom()),
	}
}

// nextCardPosition은 used에 없는 첫 번째 자리를 고른다. 1포인트 안으로 겹치는 자리는 같은 자리로 본다.
func nextCardPosition(work, region rect, m cardMetrics, used []point) point {
	var p point
	for slot := 0; slot < cardMaxSlots; slot++ {
		p = cardPlacement(work, region, m, slot)
		free := true
		for _, u := range used {
			if math.Abs(u.X-p.X) < 1 && math.Abs(u.Y-p.Y) < 1 {
				free = false
				break
			}
		}
		if free {
			break
		}
	}
	return p
}

func cardTitle(clip *Clip) string {
	return fmt.Sprintf("#%d · %s · Video %.1fs", clip.ID, clip.CapturedAt.Format("15:04:05"), clip.Duration.Seconds())
}

func cardBadge(clip *Clip) string {
	return fmt.Sprintf("▶ MP4 · %.1fs", clip.Duration.Seconds())
}

func cardTooltip(btn int, pinned, saved bool) string {
	switch btn {
	case cardBtnPin:
		if pinned {
			return cardTipUnpin
		}
		return cardTipPin
	case cardBtnPlay:
		return cardTipPlay
	case cardBtnClose:
		if saved {
			return cardTipCloseKept
		}
		return cardTipClose
	}
	return ""
}

// cardButtonLabel은 VoiceOver가 읽는 단추 이름이다.
func cardButtonLabel(btn int, pinned bool) string {
	switch btn {
	case cardBtnPlay:
		return cardLabelPlay
	case cardBtnClose:
		return cardLabelClose
	}
	return cardTooltip(btn, pinned, false)
}

// openCard는 clip의 카드를 녹화 영역 자리에 띄운다. used는 열려 있는 카드들이 처음 놓인 자리다. onClosed는 카드가 닫힌
// 뒤 메인 스레드에서 한 번 불린다. 실패하면 onClosed를 부르지 않는다. 클립 파일은 지우지 않는다.
func openCard(clip *Clip, used []point, onClosed func(*card)) (*card, error) {
	if clip == nil {
		return nil, errors.New("no clip to show")
	}
	m := newCardMetrics(clip.Width, clip.Height)
	lastCardHandle++
	c := &card{
		clip:     clip,
		origin:   nextCardPosition(visibleFrameFor(clip.Region), clip.Region, m, used),
		handle:   lastCardHandle,
		metrics:  m,
		onClosed: onClosed,
	}

	var strs []*C.char
	str := func(s string) *C.char {
		cs := C.CString(s)
		strs = append(strs, cs)
		return cs
	}
	defer func() {
		for _, cs := range strs {
			C.free(unsafe.Pointer(cs))
		}
	}()
	spec := C.MRCardSpec{
		frame:       toMRRect(rect{X: c.origin.X, Y: c.origin.Y, W: m.winW, H: m.winH}),
		windowTitle: str(fmt.Sprintf("CaptureAgent #%d", clip.ID)),
		captionH:    cardCaptionHeight,
		image:       toMRRect(m.imageRect()),
		backdrop:    C.uint32_t(cardColorBack),
		title:       str(cardTitle(clip)),
		titleRect:   toMRRect(m.titleRect()),
		titleColor:  C.uint32_t(cardColorTitle),
		badge:       str(cardBadge(clip)),
		badgeRect:   toMRRect(m.badgeRect()),
		badgeBack:   C.uint32_t(cardColorBadgeBack),
		badgeColor:  C.uint32_t(cardColorBadgeText),
	}
	for i := range spec.buttons {
		btn := cardBtnPin + i
		spec.buttons[i] = C.MRCardButton{
			button: C.int(btn),
			rect:   toMRRect(m.buttonRect(btn)),
			label:  str(cardButtonLabel(btn, false)),
		}
	}
	var thumb *C.uint8_t
	if n := clip.Width * clip.Height * 4; n > 0 && len(clip.Thumb) >= n {
		thumb = (*C.uint8_t)(unsafe.Pointer(&clip.Thumb[0]))
	}

	// 창을 만드는 동안 이미 그리기를 부르므로 먼저 등록한다.
	cards[c.handle] = c
	if C.mrCardCreate(C.uintptr_t(c.handle), &spec, thumb, C.int(clip.Width), C.int(clip.Height)) != 0 {
		delete(cards, c.handle)
		return nil, errors.New("cannot create the card window")
	}
	return c, nil
}

// close는 카드를 닫는다. 이미 닫힌 카드에는 아무 일도 하지 않는다.
func (c *card) close() {
	C.mrCardClose(C.uintptr_t(c.handle))
}

// setPinned는 카드를 항상 위에 고정하거나 푼다.
func (c *card) setPinned(pinned bool) {
	if c.closed {
		return
	}
	c.pinned = pinned
	h := C.uintptr_t(c.handle)
	level := C.int(0)
	if pinned {
		level = 1
	}
	C.mrCardSetPinned(h, level)
	label := C.CString(cardButtonLabel(cardBtnPin, pinned))
	defer C.free(unsafe.Pointer(label))
	C.mrCardSetButtonLabel(h, C.int(cardBtnPin), label)
	if c.tipVisible && c.tipBtn == cardBtnPin {
		c.showTip()
	}
	C.mrCardInvalidate(h)
}

// play는 영상을 기본 플레이어로 연다. 열지 못하면 로그를 남기고 경고음을 낸다.
func (c *card) play() {
	if _, err := os.Stat(c.clip.FilePath); err != nil {
		cardOpenFailed(c.clip.ID, err.Error())
		return
	}
	openCardFile(c.clip.ID, c.clip.FilePath)
}

func openInDefaultPlayer(clipID int, path string) {
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	C.mrCardOpenFile(C.int(clipID), cs)
}

func cardOpenFailed(clipID int, reason string) {
	log.Printf("[recorder] #%d cannot play the clip: %s", clipID, reason)
	cardBeep()
}

func (c *card) pressButton(btn int) {
	switch btn {
	case cardBtnPin:
		c.setPinned(!c.pinned)
	case cardBtnPlay:
		c.play()
	case cardBtnClose:
		c.close()
	}
}

// mouseDown은 창 안의 점 (x, y)를 clicks번째로 누를 때 불린다. 단추 밖을 두 번 누르면 영상을 열고, 캡션 빈자리를 한 번
// 누르면 창 옮기기를 맡긴다.
func (c *card) mouseDown(x, y float64, clicks int) C.int {
	c.hideTip()
	btn := c.metrics.buttonAt(x, y)
	switch {
	case btn != cardBtnNone:
		c.pressedBtn = btn
		C.mrCardInvalidate(C.uintptr_t(c.handle))
	case clicks == 2:
		c.play()
	case y < cardCaptionHeight:
		return C.MRCardMouseDragWindow
	}
	return C.MRCardMouseNone
}

// mouseUp은 누른 단추 위에서 손을 뗐을 때만 그 단추를 실행한다.
func (c *card) mouseUp(x, y float64) {
	pressed := c.pressedBtn
	if pressed == cardBtnNone {
		return
	}
	c.pressedBtn = cardBtnNone
	btn := c.metrics.buttonAt(x, y)
	c.hoverBtn = btn
	C.mrCardInvalidate(C.uintptr_t(c.handle))
	if btn == pressed {
		c.pressButton(btn)
	}
}

func (c *card) mouseMoved(x, y float64) {
	btn := c.metrics.buttonAt(x, y)
	if btn != c.hoverBtn {
		c.hoverBtn = btn
		C.mrCardInvalidate(C.uintptr_t(c.handle))
	}
	if btn == c.tipBtn {
		return
	}
	if btn == cardBtnNone {
		c.hideTip()
		return
	}
	c.tipBtn = btn
	if c.tipVisible {
		c.showTip()
	} else {
		C.mrCardStartTipTimer(C.uintptr_t(c.handle), cardTipSeconds)
	}
}

func (c *card) mouseExited() {
	c.hideTip()
	if c.hoverBtn != cardBtnNone {
		c.hoverBtn = cardBtnNone
		C.mrCardInvalidate(C.uintptr_t(c.handle))
	}
}

// showTip은 tipBtn의 툴팁을 단추 아래에 띄운다.
func (c *card) showTip() {
	if c.tipBtn == cardBtnNone {
		return
	}
	r := c.metrics.buttonRect(c.tipBtn)
	text := C.CString(cardTooltip(c.tipBtn, c.pinned, c.clip.Saved))
	defer C.free(unsafe.Pointer(text))
	C.mrCardShowTip(C.uintptr_t(c.handle), text, C.double(r.X), C.double(r.bottom()+cardTipGap))
	c.tipVisible = true
}

// hideTip은 툴팁을 숨기고 띄우려던 툴팁도 취소한다.
func (c *card) hideTip() {
	C.mrCardStopTipTimer(C.uintptr_t(c.handle))
	C.mrCardHideTip(C.uintptr_t(c.handle))
	c.tipBtn = cardBtnNone
	c.tipVisible = false
}

// cardCaptionState는 캡션을 그릴 때의 단추 상태다.
type cardCaptionState struct {
	pinned               bool
	hoverBtn, pressedBtn int
}

// renderCardCaption은 캡션 바탕과 단추를 pw×ph 픽셀의 RGBA 버퍼(위 줄부터, 알파 255)에 그린다. scale은 포인트당 픽셀
// 수다. 제목 글자는 Objective-C가 그린다. 단추의 바탕과 아이콘 크기는 맥 판 캡처 창과 같다.
func renderCardCaption(dst []byte, pw, ph int, m cardMetrics, scale float64, st cardCaptionState) {
	if pw <= 0 || ph <= 0 || len(dst) < pw*ph*4 || scale <= 0 {
		return
	}
	cv := cardCanvas{pix: dst, w: pw, h: ph}
	cv.fill(0, 0, float64(pw), float64(ph), cardColorBack, func(_, _ float64) bool { return true })

	h := float64(ph)
	padY := math.Max(4, math.Floor(h/6))
	pillR := math.Max(4, math.Floor((h-2*padY)/4))
	for btn := cardBtnPin; btn <= cardBtnClose; btn++ {
		r := m.buttonRect(btn)
		x0, x1 := math.Round(r.X*scale), math.Round(r.right()*scale)
		bw := x1 - x0
		cx, cy := (x0+x1)/2, h/2
		hovered, pressed := st.hoverBtn == btn, st.pressedBtn == btn
		pill := func(c cardColor) {
			padX := math.Max(3, math.Floor(bw/9))
			cv.roundRect(x0+padX, padY, x1-padX, h-padY, pillR, c)
		}
		switch btn {
		case cardBtnPin:
			glyphColor := cardColorPin
			switch {
			case st.pinned && pressed:
				pill(cardColorPinnedDown)
			case st.pinned && hovered:
				pill(cardColorPinnedOver)
			case st.pinned:
				pill(cardColorPinned)
			case pressed:
				pill(cardColorPillPress)
			case hovered:
				pill(cardColorPill)
			}
			if st.pinned {
				glyphColor = cardColorWhite
			} else if hovered {
				glyphColor = cardColorPinHover
			}
			cv.pushpin(cx, cy, scale, st.pinned, glyphColor)
		case cardBtnPlay:
			if pressed {
				pill(cardColorPillPress)
			} else if hovered {
				pill(cardColorPill)
			}
			cv.triangle(cx, cy, scale, cardColorPlay)
		case cardBtnClose:
			glyphColor := cardColorClose
			if hovered || pressed {
				back := cardColorCloseOver
				if pressed {
					back = cardColorCloseDown
				}
				cv.fill(x0, 0, x1, h, back, func(_, _ float64) bool { return true })
				glyphColor = cardColorWhite
			}
			size := math.Min(h*0.48, bw*0.44)
			cv.cross(cx, cy, math.Max(3.5, size*0.34), math.Max(1.35, size*0.105), glyphColor)
		}
	}
}

// cardCanvas는 위 줄부터 놓인 불투명한 RGBA 픽셀이다.
type cardCanvas struct {
	pix  []byte
	w, h int
}

// fill은 [x0, x1)×[y0, y1) 픽셀 영역에서 inside가 참인 만큼을 4×4 표본으로 재어 c로 칠한다.
func (cv cardCanvas) fill(x0, y0, x1, y1 float64, c cardColor, inside func(x, y float64) bool) {
	const sub = 4
	rgb := [3]float64{float64(c >> 16 & 0xFF), float64(c >> 8 & 0xFF), float64(c & 0xFF)}
	left, right := int(math.Max(0, math.Floor(x0))), int(math.Min(float64(cv.w), math.Ceil(x1)))
	top, bottom := int(math.Max(0, math.Floor(y0))), int(math.Min(float64(cv.h), math.Ceil(y1)))
	for y := top; y < bottom; y++ {
		for x := left; x < right; x++ {
			hits := 0
			for sy := 0; sy < sub; sy++ {
				for sx := 0; sx < sub; sx++ {
					if inside(float64(x)+(float64(sx)+0.5)/sub, float64(y)+(float64(sy)+0.5)/sub) {
						hits++
					}
				}
			}
			if hits == 0 {
				continue
			}
			a := float64(hits) / (sub * sub)
			i := (y*cv.w + x) * 4
			for k, v := range rgb {
				cv.pix[i+k] = byte(float64(cv.pix[i+k])*(1-a) + v*a + 0.5)
			}
			cv.pix[i+3] = 0xFF
		}
	}
}

func (cv cardCanvas) roundRect(x0, y0, x1, y1, r float64, c cardColor) {
	cv.fill(x0, y0, x1, y1, c, func(x, y float64) bool {
		if x < x0 || x > x1 || y < y0 || y > y1 {
			return false
		}
		dx := x - math.Max(x0+r, math.Min(x, x1-r))
		dy := y - math.Max(y0+r, math.Min(y, y1-r))
		return dx*dx+dy*dy <= r*r
	})
}

// pushpin은 고정했으면 똑바로 선 채운 압정을, 아니면 45도 기운 윤곽선 압정을 그린다.
func (cv cardCanvas) pushpin(cx, cy, scale float64, pinned bool, c cardColor) {
	g, stroke := glyph.PushpinMetrics(scale)
	angle := math.Pi / 4
	if pinned {
		angle = 0
	}
	sin, cos := math.Sincos(-angle)
	b := glyph.PushpinBound(g, stroke)
	cv.fill(cx-b, cy-b, cx+b, cy+b, c, func(x, y float64) bool {
		dx, dy := x-cx, y-cy
		return glyph.InsidePushpin(dx*cos-dy*sin, dx*sin+dy*cos, g, stroke, pinned)
	})
}

// triangle은 오른쪽을 가리키는 재생 표시를 그린다. 시스템 글꼴의 ▶보다 어느 배율에서나 모양이 같다.
func (cv cardCanvas) triangle(cx, cy, scale float64, c cardColor) {
	left, w, half := cx-3*scale, 8*scale, 4.5*scale
	cv.fill(left, cy-half, left+w, cy+half, c, func(x, y float64) bool {
		return x >= left && math.Abs(y-cy) <= half*(1-(x-left)/w)
	})
}

// cross는 가운데에서 끝까지 가로세로 half인 X를 그린다. 선 끝은 둥글다.
func (cv cardCanvas) cross(cx, cy, half, thickness float64, c cardColor) {
	r := thickness / 2
	length := half * math.Sqrt2
	b := half + r
	cv.fill(cx-b, cy-b, cx+b, cy+b, c, func(x, y float64) bool {
		u := math.Abs(x-cx+y-cy) / math.Sqrt2
		v := math.Abs(x-cx-(y-cy)) / math.Sqrt2
		return math.Hypot(math.Max(0, u-length), v) <= r || math.Hypot(math.Max(0, v-length), u) <= r
	})
}

//export macrecorderGoCardRenderCaption
func macrecorderGoCardRenderCaption(h C.uintptr_t, buf unsafe.Pointer, pw, ph C.int, scale C.double) {
	if c := cards[uintptr(h)]; c != nil && buf != nil && pw > 0 && ph > 0 {
		renderCardCaption(unsafe.Slice((*byte)(buf), int(pw)*int(ph)*4), int(pw), int(ph), c.metrics, float64(scale),
			cardCaptionState{pinned: c.pinned, hoverBtn: c.hoverBtn, pressedBtn: c.pressedBtn})
	}
}

//export macrecorderGoCardMouseDown
func macrecorderGoCardMouseDown(h C.uintptr_t, x, y C.double, clicks C.int) C.int {
	if c := cards[uintptr(h)]; c != nil {
		return c.mouseDown(float64(x), float64(y), int(clicks))
	}
	return C.MRCardMouseNone
}

//export macrecorderGoCardMouseUp
func macrecorderGoCardMouseUp(h C.uintptr_t, x, y C.double) {
	if c := cards[uintptr(h)]; c != nil {
		c.mouseUp(float64(x), float64(y))
	}
}

//export macrecorderGoCardMouseMoved
func macrecorderGoCardMouseMoved(h C.uintptr_t, x, y C.double) {
	if c := cards[uintptr(h)]; c != nil {
		c.mouseMoved(float64(x), float64(y))
	}
}

//export macrecorderGoCardMouseExited
func macrecorderGoCardMouseExited(h C.uintptr_t) {
	if c := cards[uintptr(h)]; c != nil {
		c.mouseExited()
	}
}

//export macrecorderGoCardTipTimer
func macrecorderGoCardTipTimer(h C.uintptr_t) {
	if c := cards[uintptr(h)]; c != nil {
		c.showTip()
	}
}

// macrecorderGoCardPress는 VoiceOver 같은 보조 기술이 단추를 누를 때 불린다.
//
//export macrecorderGoCardPress
func macrecorderGoCardPress(h C.uintptr_t, btn C.int) {
	if c := cards[uintptr(h)]; c != nil {
		c.pressButton(int(btn))
	}
}

//export macrecorderGoCardClosed
func macrecorderGoCardClosed(h C.uintptr_t) {
	c := cards[uintptr(h)]
	if c == nil {
		return
	}
	delete(cards, c.handle)
	c.closed = true
	if c.onClosed != nil {
		c.onClosed(c)
	}
}

//export macrecorderGoCardOpenFailed
func macrecorderGoCardOpenFailed(clipID C.int, reason *C.char) {
	cardOpenFailed(int(clipID), C.GoString(reason))
}
