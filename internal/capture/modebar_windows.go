//go:build windows

package capture

import (
	"fmt"
	"math"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 오버레이 위쪽 가운데의 모드 막대(Screenshot / Video / 닫기)를 배치하고 그린다.
// 배치 계산은 순수 함수로 두어 DPI별로 단위 테스트한다.

const (
	monitorDefaultToNearest = 0x00000002

	dtLeft = 0x00000000

	// 아래 값은 96 DPI 논리 픽셀이다.
	modeBarTopMargin = 16
	modeBarPad       = 4
	modeBarBtnH      = 32
	modeBarIconSize  = 16
	modeBarIconGap   = 8
	modeBarBtnPadX   = 12
	modeBarBtnGap    = 4
	modeBarSepGap    = 8
	modeBarRadius    = 10
	modeBarBtnRadius = 6
	modeBarHintGap   = 8
)

const (
	hintScreenshot  = "Drag to capture  •  Esc or Right-click to cancel"
	hintVideoFormat = "Drag to record up to %ds  •  Esc or Right-click to cancel"
	hintVideoNoCap  = "Drag to record  •  Esc or Right-click to cancel"

	// 막대 버튼 위에 마우스를 올리면 안내 알약에 버튼 이름과 단축키를 보여 준다(아이콘만 있는 X 버튼의 툴팁 역할).
	tipScreenshot       = "Screenshot mode  (S)"
	tipVideo            = "Video mode  (V)"
	tipVideoUnavailable = "Video is unavailable while a recording is running"
	tipClose            = "Cancel  (Esc)"

	labelScreenshot = "Screenshot"
	labelVideo      = "Video"
)

var (
	procGetCursorPos     = modUser32.NewProc("GetCursorPos")
	procMonitorFromPoint = modUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW  = modUser32.NewProc("GetMonitorInfoW")
	procGdiFlush         = modGdi32.NewProc("GdiFlush")
)

type monitorInfo struct {
	cbSize    uint32
	rcMonitor win32.Rect
	rcWork    win32.Rect
	dwFlags   uint32
}

type point struct {
	X, Y int32
}

// modeBarPart는 모드 막대 안의 위치를 나타낸다.
type modeBarPart int

const (
	partNone modeBarPart = iota
	partBar              // 막대 위지만 버튼이 아닌 곳(여백, 구분선)
	partScreenshot
	partVideo
	partClose
)

// modeBarLayout은 오버레이 클라이언트 좌표의 모드 막대 배치다.
type modeBarLayout struct {
	dpi        int32
	bar        win32.Rect
	screenshot win32.Rect
	video      win32.Rect
	close      win32.Rect
	sep        win32.Rect
}

// computeModeBarLayout은 모니터 사각형 mon(오버레이 클라이언트 좌표) 위쪽 가운데에 막대를 놓는다.
// shotLabelW, videoLabelW는 버튼 글자의 실제 너비(픽셀)다.
func computeModeBarLayout(mon win32.Rect, dpi, shotLabelW, videoLabelW int32) modeBarLayout {
	sc := func(v int32) int32 { return win32.ScaleDPI(v, dpi) }
	pad := sc(modeBarPad)
	btnH := sc(modeBarBtnH)
	padX := sc(modeBarBtnPadX)
	icon := sc(modeBarIconSize)
	iconGap := sc(modeBarIconGap)
	btnGap := sc(modeBarBtnGap)
	sepGap := sc(modeBarSepGap)
	sepW := sc(1)
	if sepW < 1 {
		sepW = 1
	}

	shotW := padX + icon + iconGap + shotLabelW + padX
	videoW := padX + icon + iconGap + videoLabelW + padX
	closeW := btnH
	barW := pad + shotW + btnGap + videoW + sepGap + sepW + sepGap + closeW + pad
	barH := btnH + 2*pad

	x := mon.Left + (mon.Width()-barW)/2
	if x < mon.Left {
		x = mon.Left
	}
	y := mon.Top + sc(modeBarTopMargin)

	l := modeBarLayout{dpi: dpi}
	l.bar = win32.Rect{Left: x, Top: y, Right: x + barW, Bottom: y + barH}
	bx := x + pad
	by := y + pad
	l.screenshot = win32.Rect{Left: bx, Top: by, Right: bx + shotW, Bottom: by + btnH}
	bx = l.screenshot.Right + btnGap
	l.video = win32.Rect{Left: bx, Top: by, Right: bx + videoW, Bottom: by + btnH}
	bx = l.video.Right + sepGap
	sepInset := sc(6)
	l.sep = win32.Rect{Left: bx, Top: by + sepInset, Right: bx + sepW, Bottom: by + btnH - sepInset}
	bx = l.sep.Right + sepGap
	l.close = win32.Rect{Left: bx, Top: by, Right: bx + closeW, Bottom: by + btnH}
	return l
}

// hintRect는 안내 알약을 막대 바로 아래 같은 가운데에 놓는다.
func (l modeBarLayout) hintRect(w, h int32) win32.Rect {
	cx := l.bar.Left + l.bar.Width()/2
	top := l.bar.Bottom + win32.ScaleDPI(modeBarHintGap, l.dpi)
	left := cx - w/2
	return win32.Rect{Left: left, Top: top, Right: left + w, Bottom: top + h}
}

func (l modeBarLayout) hitTest(x, y int32) modeBarPart {
	if !rectContains(l.bar, x, y) {
		return partNone
	}
	switch {
	case rectContains(l.screenshot, x, y):
		return partScreenshot
	case rectContains(l.video, x, y):
		return partVideo
	case rectContains(l.close, x, y):
		return partClose
	}
	return partBar
}

func rectContains(r win32.Rect, x, y int32) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

// hintTextForPart는 마우스가 올라간 막대 버튼의 이름을 돌려준다. 버튼 위가 아니면 모드별 안내 문구를 쓴다.
// 사용할 수 없는 Video 버튼은 흐린 색만으로 알리지 않고 그 이유를 글자로 보여 준다.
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

// hintTextFor는 모드별 안내 문구를 만든다. 녹화 시간은 videoLimit의 초 단위 값에서 만든다.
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

// monitorRectAtCursor는 마우스가 있는 모니터의 사각형(가상 화면 좌표)을 돌려준다.
// 알아내지 못하면 주 모니터 사각형을 돌려준다.
func monitorRectAtCursor() win32.Rect {
	primary := win32.Rect{Right: getSystemMetric(smCXScreen), Bottom: getSystemMetric(smCYScreen)}
	var pt point
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return primary
	}
	// x64 호출 규약에서 POINT(8바이트)는 값 하나로 넘어간다.
	packed := uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32
	hMon, _, _ := procMonitorFromPoint.Call(packed, monitorDefaultToNearest)
	if hMon == 0 {
		return primary
	}
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return primary
	}
	return mi.rcMonitor
}

// layoutModeBar는 글자 너비를 재서 막대 배치를 정한다. initGDI 뒤에 부른다.
func (s *overlaySession) layoutModeBar() {
	shotW, _ := s.measureText(s.backDC, labelScreenshot)
	videoW, _ := s.measureText(s.backDC, labelVideo)
	s.layout = computeModeBarLayout(s.monitor, s.dpi, shotW, videoW)
}

// ---- 그리기 ----

type bgra struct {
	r, g, b, a uint8
}

var (
	colBarBorder = bgra{0x33, 0x41, 0x55, 0xFF} // #334155
	colBarBg     = bgra{0x18, 0x18, 0x1B, 0xFF} // #18181B
	colSelected  = bgra{0x25, 0x63, 0xEB, 0xFF} // #2563EB
	colHover     = bgra{0x33, 0x41, 0x55, 0xFF} // #334155
	colText      = bgra{0xE2, 0xE8, 0xF0, 0xFF} // #E2E8F0
	colTextOn    = bgra{0xFF, 0xFF, 0xFF, 0xFF} // 선택된 버튼 글자
	colDisabled  = bgra{0x64, 0x74, 0x8B, 0xFF} // #64748B
)

type canvas struct {
	pix  []byte
	w, h int
}

func (c canvas) blend(x, y int, col bgra, cov float64) {
	if x < 0 || x >= c.w || y < 0 || y >= c.h || cov <= 0 {
		return
	}
	if cov > 1 {
		cov = 1
	}
	a := cov * float64(col.a) / 255.0
	inv := 1 - a
	i := (y*c.w + x) * 4
	c.pix[i+0] = uint8(float64(col.b)*a + float64(c.pix[i+0])*inv + 0.5)
	c.pix[i+1] = uint8(float64(col.g)*a + float64(c.pix[i+1])*inv + 0.5)
	c.pix[i+2] = uint8(float64(col.r)*a + float64(c.pix[i+2])*inv + 0.5)
	c.pix[i+3] = 0xFF
}

// shade는 (x0,y0)-(x1,y1) 범위의 픽셀마다 거리 함수 sd(음수가 안쪽)로 덮임 정도를 구해 칠한다.
func (c canvas) shade(x0, y0, x1, y1 float64, col bgra, sd func(px, py float64) float64) {
	minX := int(math.Max(0, math.Floor(x0-1)))
	maxX := int(math.Min(float64(c.w-1), math.Ceil(x1+1)))
	minY := int(math.Max(0, math.Floor(y0-1)))
	maxY := int(math.Min(float64(c.h-1), math.Ceil(y1+1)))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			if cov := clamp01(0.5 - sd(px, py)); cov > 0 {
				c.blend(x, y, col, cov)
			}
		}
	}
}

func sdRoundRect(px, py, x0, y0, x1, y1, r float64) float64 {
	cx, cy := (x0+x1)/2, (y0+y1)/2
	hw, hh := (x1-x0)/2, (y1-y0)/2
	r = math.Min(r, math.Min(hw, hh))
	dx := math.Abs(px-cx) - (hw - r)
	dy := math.Abs(py-cy) - (hh - r)
	return math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - r
}

func (c canvas) fillRoundRect(x0, y0, x1, y1, r float64, col bgra) {
	c.shade(x0, y0, x1, y1, col, func(px, py float64) float64 {
		return sdRoundRect(px, py, x0, y0, x1, y1, r)
	})
}

func (c canvas) strokeRoundRect(x0, y0, x1, y1, r, t float64, col bgra) {
	c.shade(x0-t, y0-t, x1+t, y1+t, col, func(px, py float64) float64 {
		return math.Abs(sdRoundRect(px, py, x0, y0, x1, y1, r)) - t/2
	})
}

func (c canvas) segment(ax, ay, bx, by, t float64, col bgra) {
	c.shade(math.Min(ax, bx)-t, math.Min(ay, by)-t, math.Max(ax, bx)+t, math.Max(ay, by)+t, col,
		func(px, py float64) float64 { return distToSegment(px, py, ax, ay, bx, by) - t/2 })
}

// fillConvex는 볼록 다각형을 4×4 표본으로 안티에일리어싱해 칠한다.
func (c canvas) fillConvex(pts [][2]float64, col bgra) {
	x0, y0, x1, y1 := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
	for _, p := range pts[1:] {
		x0, y0 = math.Min(x0, p[0]), math.Min(y0, p[1])
		x1, y1 = math.Max(x1, p[0]), math.Max(y1, p[1])
	}
	inside := func(px, py float64) bool {
		sign := 0.0
		for i := range pts {
			a, b := pts[i], pts[(i+1)%len(pts)]
			cr := (b[0]-a[0])*(py-a[1]) - (b[1]-a[1])*(px-a[0])
			if cr != 0 {
				if sign == 0 {
					sign = cr
				} else if (cr > 0) != (sign > 0) {
					return false
				}
			}
		}
		return true
	}
	for y := int(math.Max(0, math.Floor(y0))); y <= int(math.Min(float64(c.h-1), math.Ceil(y1))); y++ {
		for x := int(math.Max(0, math.Floor(x0))); x <= int(math.Min(float64(c.w-1), math.Ceil(x1))); x++ {
			n := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					if inside(float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4) {
						n++
					}
				}
			}
			if n > 0 {
				c.blend(x, y, col, float64(n)/16)
			}
		}
	}
}

func distToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = clamp01(((px-ax)*dx + (py-ay)*dy) / l2)
	}
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// drawScreenshotIcon은 점선 선택 사각형 모양을 16 논리 픽셀 칸에 그린다. s는 칸 배율이다.
func (c canvas) drawScreenshotIcon(cx, cy, s float64, col bgra) {
	t := 1.5 * s
	l, r := cx-6.5*s, cx+6.5*s
	top, bot := cy-5.5*s, cy+5.5*s
	arm := 3.5 * s
	// 네 귀퉁이 꺾쇠
	c.segment(l, top, l+arm, top, t, col)
	c.segment(l, top, l, top+arm, t, col)
	c.segment(r, top, r-arm, top, t, col)
	c.segment(r, top, r, top+arm, t, col)
	c.segment(l, bot, l+arm, bot, t, col)
	c.segment(l, bot, l, bot-arm, t, col)
	c.segment(r, bot, r-arm, bot, t, col)
	c.segment(r, bot, r, bot-arm, t, col)
	// 위아래 변 가운데의 짧은 선
	c.segment(cx-1.25*s, top, cx+1.25*s, top, t, col)
	c.segment(cx-1.25*s, bot, cx+1.25*s, bot, t, col)
}

// drawVideoIcon은 몸체와 렌즈로 된 비디오 카메라 모양을 그린다.
func (c canvas) drawVideoIcon(cx, cy, s float64, col bgra) {
	t := 1.5 * s
	c.strokeRoundRect(cx-6.75*s, cy-4.25*s, cx+2.25*s, cy+4.25*s, 2*s, t, col)
	c.fillConvex([][2]float64{
		{cx + 3.5*s, cy - 1.25*s},
		{cx + 7.5*s, cy - 3.75*s},
		{cx + 7.5*s, cy + 3.75*s},
		{cx + 3.5*s, cy + 1.25*s},
	}, col)
}

func (c canvas) drawCloseIcon(cx, cy, s float64, col bgra) {
	t := 1.5 * s
	d := 4.5 * s
	c.segment(cx-d, cy-d, cx+d, cy+d, t, col)
	c.segment(cx-d, cy+d, cx+d, cy-d, t, col)
}

func rectF(r win32.Rect) (x0, y0, x1, y1 float64) {
	return float64(r.Left), float64(r.Top), float64(r.Right), float64(r.Bottom)
}

// drawModeBar는 백버퍼에 모드 막대를 그린다. 도형은 DIB 픽셀에 직접 안티에일리어싱으로 그리고,
// 글자는 그 위에 GDI로 쓴다.
func (s *overlaySession) drawModeBar() {
	l := s.layout
	if l.bar.Width() <= 0 || s.backBits == nil {
		return
	}
	w, h := int(s.shot.Width), int(s.shot.Height)
	// GDI가 미뤄 둔 그리기를 마친 뒤에 DIB 픽셀을 직접 고친다.
	procGdiFlush.Call()
	cv := canvas{pix: unsafe.Slice((*byte)(s.backBits), w*h*4), w: w, h: h}

	sc := func(v float64) float64 { return v * float64(s.dpi) / 96 }
	border := math.Max(1, math.Round(sc(1)))

	x0, y0, x1, y1 := rectF(l.bar)
	radius := sc(modeBarRadius)
	cv.fillRoundRect(x0, y0, x1, y1, radius, colBarBorder)
	cv.fillRoundRect(x0+border, y0+border, x1-border, y1-border, radius-border, colBarBg)

	type button struct {
		part     modeBarPart
		rect     win32.Rect
		selected bool
		enabled  bool
	}
	buttons := []button{
		{partScreenshot, l.screenshot, s.mode == ModeScreenshot, true},
		{partVideo, l.video, s.mode == ModeVideo, s.videoAvailable},
		{partClose, l.close, false, true},
	}
	iconScale := float64(win32.ScaleDPI(modeBarIconSize, s.dpi)) / 16
	iconSize := win32.ScaleDPI(modeBarIconSize, s.dpi)
	padX := win32.ScaleDPI(modeBarBtnPadX, s.dpi)
	btnRadius := sc(modeBarBtnRadius)

	textColors := make([]bgra, len(buttons))
	for i, b := range buttons {
		bx0, by0, bx1, by1 := rectF(b.rect)
		switch {
		case b.selected && b.enabled:
			cv.fillRoundRect(bx0, by0, bx1, by1, btnRadius, colSelected)
		case b.enabled && s.hover == b.part:
			cv.fillRoundRect(bx0, by0, bx1, by1, btnRadius, colHover)
		}
		fg := colText
		if b.selected && b.enabled {
			fg = colTextOn
		}
		if !b.enabled {
			fg = colDisabled
		}
		textColors[i] = fg

		cy := (by0 + by1) / 2
		switch b.part {
		case partScreenshot:
			cv.drawScreenshotIcon(bx0+float64(padX)+float64(iconSize)/2, cy, iconScale, fg)
		case partVideo:
			cv.drawVideoIcon(bx0+float64(padX)+float64(iconSize)/2, cy, iconScale, fg)
		case partClose:
			cv.drawCloseIcon((bx0+bx1)/2, cy, iconScale, fg)
		}
	}

	sx0, sy0, sx1, sy1 := rectF(l.sep)
	cv.shade(sx0, sy0, sx1, sy1, colBarBorder, func(px, py float64) float64 {
		return sdRoundRect(px, py, sx0, sy0, sx1, sy1, 0)
	})

	// 버튼 글자
	labelLeft := padX + iconSize + win32.ScaleDPI(modeBarIconGap, s.dpi)
	s.drawLabel(labelScreenshot, win32.Rect{Left: l.screenshot.Left + labelLeft, Top: l.screenshot.Top, Right: l.screenshot.Right, Bottom: l.screenshot.Bottom}, textColors[0])
	s.drawLabel(labelVideo, win32.Rect{Left: l.video.Left + labelLeft, Top: l.video.Top, Right: l.video.Right, Bottom: l.video.Bottom}, textColors[1])
}

func (s *overlaySession) drawLabel(text string, rc win32.Rect, col bgra) {
	utf16Text, _ := syscall.UTF16FromString(text)
	if len(utf16Text) <= 1 {
		return
	}
	oldFont, _, _ := procSelectObject.Call(s.backDC, s.badgeFont)
	procSetBkMode.Call(s.backDC, transparent)
	procSetTextColor.Call(s.backDC, rgbColor(col.r, col.g, col.b))
	procDrawTextW.Call(
		s.backDC,
		uintptr(unsafe.Pointer(&utf16Text[0])),
		uintptr(len(utf16Text)-1),
		uintptr(unsafe.Pointer(&rc)),
		dtSingleLine|dtLeft|dtVCenter|dtNoPrefix,
	)
	procSelectObject.Call(s.backDC, oldFont)
}

// drawHint는 모드 막대 아래에 현재 모드의 안내 알약을 그린다.
func (s *overlaySession) drawHint() {
	text := hintTextForPart(s.tipPart, s.mode, s.videoLimit, s.videoAvailable)
	tw, th := s.measureText(s.backDC, text)
	hintW := tw + win32.ScaleDPI(32, s.dpi)
	hintH := th + win32.ScaleDPI(14, s.dpi)
	if minH := win32.ScaleDPI(32, s.dpi); hintH < minH {
		hintH = minH
	}
	r := s.layout.hintRect(hintW, hintH)
	s.drawPill(s.backDC, text, r.Left, r.Top, r.Width(), r.Height())
}
