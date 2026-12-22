package maccapture

/*
#include "overlay_darwin.h"
*/
import "C"

import (
	"fmt"
	"math"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

// 오버레이 위쪽 가운데의 모드 막대(Screenshot / Video / 닫기)를 배치하고 판정한다. 창 없이 계산만 하므로 단위
// 테스트한다. 그리기는 overlay_darwin.m이 맡는다. 수치와 문구는 Windows 판(internal/capture/modebar_windows.go)과
// 같고 단위만 포인트다.

const (
	modeBarTopMargin = 16
	modeBarPad       = 4
	modeBarBtnH      = 32
	modeBarIconSize  = C.MCBarIconSize
	modeBarIconGap   = C.MCBarIconGap
	modeBarBtnPadX   = C.MCBarBtnPadX
	modeBarBtnGap    = 4
	modeBarSepGap    = 8
	modeBarSepW      = 1
	modeBarSepInset  = 6
	modeBarHintGap   = 8

	// minVideoPixels보다 가로나 세로가 작은 녹화 영역(짝수로 내린 픽셀 크기)은 취소로 본다.
	minVideoPixels = 16
)

const (
	hintScreenshot  = "Drag to capture  •  Esc or Right-click to cancel"
	hintVideoFormat = "Drag to record up to %ds  •  Esc or Right-click to cancel"
	hintVideoNoCap  = "Drag to record  •  Esc or Right-click to cancel"

	// 막대 단추 위에 마우스를 올리면 안내 알약에 단추 이름과 단축키를 보여 준다.
	tipScreenshot       = "Screenshot mode  (S)"
	tipVideo            = "Video mode  (V)"
	tipVideoUnavailable = "Video is unavailable while a recording is running"
	tipClose            = "Cancel  (Esc)"
)

// 가상 키 코드다. 글자가 아니라 키 자리로 판단하므로 한글 자판에서도 같은 키가 듣는다.
const (
	keyCodeS      = 1
	keyCodeV      = 9
	keyCodeEscape = 53
)

// Mode는 오버레이에서 고른 영역을 어떻게 처리할지 나타낸다.
type Mode int

const (
	// ModeScreenshot은 고른 영역을 정지 화면으로 잘라 낸다.
	ModeScreenshot Mode = iota
	// ModeVideo는 고른 영역을 화면 녹화 대상으로 쓴다.
	ModeVideo
)

// Region은 Video 모드에서 고른 녹화 영역이다.
type Region struct {
	DisplayID      uint32  // CGDirectDisplayID
	X, Y, W, H     float64 // Quartz 전역 좌표(주 화면 왼쪽 위 원점, y는 아래로, 포인트)
	PixelX, PixelY int     // 그 화면 안의 픽셀 위치
	PixelW, PixelH int     // 픽셀 크기. 짝수로 맞춘 값이고 X, Y, W, H와 같은 자리다
	Scale          float64 // 그 화면의 포인트당 픽셀 수
}

// modeBarPart는 모드 막대 안의 위치를 나타낸다.
type modeBarPart int

const (
	partNone       modeBarPart = C.MCPartNone
	partBar        modeBarPart = C.MCPartBar // 막대 위지만 단추가 아닌 곳(여백, 구분선)
	partScreenshot modeBarPart = C.MCPartScreenshot
	partVideo      modeBarPart = C.MCPartVideo
	partClose      modeBarPart = C.MCPartClose
)

// modeBarLayout은 오버레이 뷰 좌표의 모드 막대 배치다.
type modeBarLayout struct {
	bar, screenshot, video, close, sep rectF
}

// computeModeBarLayout은 너비가 boundsW인 화면의 위쪽 가운데에 막대를 놓는다. topInset은 카메라 자리(노치)처럼
// 화면 위쪽에서 가려지는 높이이고, shotLabelW와 videoLabelW는 단추 글자의 너비다.
func computeModeBarLayout(boundsW, topInset, shotLabelW, videoLabelW float64) modeBarLayout {
	const labelLeft = modeBarBtnPadX + modeBarIconSize + modeBarIconGap
	shotW := labelLeft + shotLabelW + modeBarBtnPadX
	videoW := labelLeft + videoLabelW + modeBarBtnPadX
	const closeW = modeBarBtnH
	barW := modeBarPad + shotW + modeBarBtnGap + videoW + modeBarSepGap + modeBarSepW + modeBarSepGap + closeW + modeBarPad

	x := math.Max(0, math.Floor((boundsW-barW)/2))
	y := math.Max(0, topInset) + modeBarTopMargin

	var l modeBarLayout
	l.bar = rectF{X: x, Y: y, W: barW, H: modeBarBtnH + 2*modeBarPad}
	bx, by := x+modeBarPad, y+modeBarPad
	l.screenshot = rectF{X: bx, Y: by, W: shotW, H: modeBarBtnH}
	bx += shotW + modeBarBtnGap
	l.video = rectF{X: bx, Y: by, W: videoW, H: modeBarBtnH}
	bx += videoW + modeBarSepGap
	l.sep = rectF{X: bx, Y: by + modeBarSepInset, W: modeBarSepW, H: modeBarBtnH - 2*modeBarSepInset}
	bx += modeBarSepW + modeBarSepGap
	l.close = rectF{X: bx, Y: by, W: closeW, H: modeBarBtnH}
	return l
}

// hintOrigin은 너비가 w인 안내 알약을 막대 바로 아래 같은 가운데에 놓을 때의 왼쪽 위 모서리다.
func (l modeBarLayout) hintOrigin(w float64) (x, y float64) {
	return math.Floor(l.bar.X + (l.bar.W-w)/2), l.bar.Y + l.bar.H + modeBarHintGap
}

func (l modeBarLayout) hitTest(x, y float64) modeBarPart {
	switch {
	case !l.bar.contains(x, y):
		return partNone
	case l.screenshot.contains(x, y):
		return partScreenshot
	case l.video.contains(x, y):
		return partVideo
	case l.close.contains(x, y):
		return partClose
	}
	return partBar
}

func (r rectF) contains(x, y float64) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// partForKey는 키가 하는 일을 막대 단추로 돌려준다. 쓰지 않는 키면 partNone이다.
func partForKey(keyCode int) modeBarPart {
	switch keyCode {
	case keyCodeS:
		return partScreenshot
	case keyCodeV:
		return partVideo
	case keyCodeEscape:
		return partClose
	}
	return partNone
}

// modeAfter는 막대 단추 part를 눌렀을 때의 모드다. 고를 수 없는 Video와 다른 자리는 모드를 바꾸지 않는다.
func modeAfter(cur Mode, part modeBarPart, videoAvailable bool) Mode {
	switch {
	case part == partScreenshot:
		return ModeScreenshot
	case part == partVideo && videoAvailable:
		return ModeVideo
	}
	return cur
}

// startMode는 오버레이를 열 때의 모드다. Video를 고를 수 없으면 Screenshot으로 연다.
func startMode(opts Options) Mode {
	if opts.InitialMode == ModeVideo && opts.VideoAvailable {
		return ModeVideo
	}
	return ModeScreenshot
}

// hintTextForPart는 마우스가 올라간 막대 단추의 이름을 돌려준다. 단추 위가 아니면 모드별 안내 문구를 쓴다.
// 고를 수 없는 Video는 흐린 색만으로 알리지 않고 그 이유를 글자로 보여 준다.
func hintTextForPart(part modeBarPart, mode Mode, videoLimit time.Duration, videoAvailable bool) string {
	switch part {
	case partScreenshot:
		return tipScreenshot
	case partVideo:
		if !videoAvailable {
			return tipVideoUnavailable
		}
		return tipVideo
	case partClose:
		return tipClose
	}
	return hintTextFor(mode, videoLimit)
}

// hintTextFor는 모드별 안내 문구를 만든다. 녹화 시간은 videoLimit을 초 단위로 반올림해 쓴다.
func hintTextFor(mode Mode, videoLimit time.Duration) string {
	if mode != ModeVideo {
		return hintScreenshot
	}
	secs := int(videoLimit.Round(time.Second) / time.Second)
	if secs <= 0 {
		return hintVideoNoCap
	}
	return fmt.Sprintf(hintVideoFormat, secs)
}

// evenPixelRect는 녹화할 수 있게 너비와 높이를 짝수로 내린다. 왼쪽 위 모서리는 그대로다.
func evenPixelRect(p pixelRect) pixelRect {
	w, h := recorder.EvenDimensions(int32(p.W), int32(p.H))
	return pixelRect{X: p.X, Y: p.Y, W: int(w), H: int(h)}
}

// selectable은 픽셀 선택이 그 모드에서 쓸 만큼 큰지 판정한다.
func selectable(p pixelRect, mode Mode) bool {
	if mode == ModeVideo {
		e := evenPixelRect(p)
		return e.W >= minVideoPixels && e.H >= minVideoPixels
	}
	return largeEnough(p)
}

// newRegion은 화면 안의 픽셀 선택 p로 녹화 영역을 만든다. (originX, originY)는 그 화면의 Quartz 전역 원점이다.
func newRegion(displayID uint32, originX, originY, scale float64, p pixelRect) Region {
	e := evenPixelRect(p)
	r := Region{
		DisplayID: displayID,
		W:         pixelToPoint(e.W, scale),
		H:         pixelToPoint(e.H, scale),
		PixelX:    e.X,
		PixelY:    e.Y,
		PixelW:    e.W,
		PixelH:    e.H,
		Scale:     normScale(scale),
	}
	r.X, r.Y = shotOrigin(originX, originY, e.X, e.Y, scale)
	return r
}

// ---- Objective-C 쪽과 주고받는 부분 ----

func (r rectF) toC() C.MCRect {
	return C.MCRect{x: C.double(r.X), y: C.double(r.Y), w: C.double(r.W), h: C.double(r.H)}
}

func rectFromC(r C.MCRect) rectF {
	return rectF{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)}
}

func layoutFromC(l *C.MCModeBarLayout) modeBarLayout {
	return modeBarLayout{
		bar:        rectFromC(l.bar),
		screenshot: rectFromC(l.screenshot),
		video:      rectFromC(l.video),
		close:      rectFromC(l.close),
		sep:        rectFromC(l.sep),
	}
}

// copyCString은 text를 NUL로 끝나는 C 문자열로 dst에 넣는다. 넘치는 글자는 자른다.
func copyCString(dst []C.char, text string) {
	n := min(len(text), len(dst)-1)
	for i := 0; i < n; i++ {
		dst[i] = C.char(text[i])
	}
	dst[n] = 0
}

//export maccaptureGoModeBarLayout
func maccaptureGoModeBarLayout(boundsW, topInset, shotLabelW, videoLabelW C.double, out *C.MCModeBarLayout) {
	l := computeModeBarLayout(float64(boundsW), float64(topInset), float64(shotLabelW), float64(videoLabelW))
	out.bar, out.screenshot, out.video = l.bar.toC(), l.screenshot.toC(), l.video.toC()
	out.close, out.sep = l.close.toC(), l.sep.toC()
}

//export maccaptureGoModeBarHit
func maccaptureGoModeBarHit(l *C.MCModeBarLayout, x, y C.double) C.int {
	return C.int(layoutFromC(l).hitTest(float64(x), float64(y)))
}

//export maccaptureGoHintOrigin
func maccaptureGoHintOrigin(l *C.MCModeBarLayout, w C.double, outX, outY *C.double) {
	x, y := layoutFromC(l).hintOrigin(float64(w))
	*outX, *outY = C.double(x), C.double(y)
}

// maccaptureGoBarState는 세션 gen의 모드와, 마우스가 단추 part 위에 있을 때의 안내 문구를 out에 채운다.
//
//export maccaptureGoBarState
func maccaptureGoBarState(gen C.uint64_t, part C.int, out *C.MCBarState) {
	mu.Lock()
	var mode Mode
	var opts Options
	if active != nil && active.gen == uint64(gen) {
		mode, opts = active.mode, active.opts
	}
	mu.Unlock()
	out.mode = C.MCModeScreenshot
	if mode == ModeVideo {
		out.mode = C.MCModeVideo
	}
	out.videoAvailable = 0
	if opts.VideoAvailable {
		out.videoAvailable = 1
	}
	copyCString(out.hint[:], hintTextForPart(modeBarPart(part), mode, opts.VideoLimit, opts.VideoAvailable))
}

// maccaptureGoPress는 막대 단추 part를 눌렀을 때 메인 스레드에서 불린다. 닫기 단추면 취소하고, 모드가 바뀌었으면
// 막대를 다시 그리도록 1을 돌려준다.
//
//export maccaptureGoPress
func maccaptureGoPress(gen C.uint64_t, part C.int) C.int {
	if modeBarPart(part) == partClose {
		maccaptureGoCancel(gen)
		return 0
	}
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.gen != uint64(gen) {
		return 0
	}
	next := modeAfter(active.mode, modeBarPart(part), active.opts.VideoAvailable)
	if next == active.mode {
		return 0
	}
	active.mode = next
	return 1
}

// maccaptureGoKeyPart는 가상 키 코드가 하는 일을 막대 단추로 돌려준다.
//
//export maccaptureGoKeyPart
func maccaptureGoKeyPart(keyCode C.int) C.int {
	return C.int(partForKey(int(keyCode)))
}

// maccaptureGoRegion은 Video 모드에서 영역을 고르면 메인 스레드에서 불린다. (originX, originY)는 그 화면의 Quartz
// 전역 원점, (px, py, pw, ph)는 그 화면 안의 픽셀 영역이다.
//
//export maccaptureGoRegion
func maccaptureGoRegion(gen C.uint64_t, displayID C.uint32_t, originX, originY, scale C.double, px, py, pw, ph C.int) {
	s := take(uint64(gen))
	if s == nil {
		return
	}
	r := newRegion(uint32(displayID), float64(originX), float64(originY), float64(scale),
		pixelRect{X: int(px), Y: int(py), W: int(pw), H: int(ph)})
	// 녹화는 다른 앱의 화면을 찍는 일이므로 이전 앱을 앞으로 가져온다.
	C.maccapture_close_overlays(1)
	if s.opts.OnRegion != nil {
		s.opts.OnRegion(r)
	}
}
