//go:build windows

package aichat

import (
	"math"

	"github.com/IceWaterThermos/CaptureAndSend/internal/glyph"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

type rgba struct {
	r, g, b, a uint8
}

const (
	hitNone     = 0
	hitPin      = 1
	hitClose    = 2
	hitAgent    = 3
	hitSend     = 4
	hitCloseAll = 5
	hitReset    = 6
	hitStatus   = 7 // 상태 문구. 마우스를 올리면 전체 메시지를 보여 준다
	hitPinAll   = 8
	hitCapture  = 9
)

type composerLayout struct {
	capH        int32
	btnCapture  win32.Rect
	btnPinAll   win32.Rect
	btnCloseAll win32.Rect
	btnReset    win32.Rect
	btnPin      win32.Rect
	btnClose    win32.Rect
	card        win32.Rect
	attachRow   win32.Rect
	promptBox   win32.Rect
	bottomBar   win32.Rect
	btnAgent    win32.Rect
	statusBox   win32.Rect
	btnSend     win32.Rect
}

func computeComposerLayout(cw, ch, dpi int32) composerLayout {
	s := func(px int32) int32 { return win32.ScaleDPI(px, dpi) }
	var lay composerLayout
	capH := s(30)
	btnW := s(32)
	groupGap := s(6)
	lay.capH = capH
	lay.btnClose = win32.Rect{Left: cw - btnW, Top: 0, Right: cw, Bottom: capH}
	lay.btnPin = win32.Rect{Left: cw - btnW*2, Top: 0, Right: cw - btnW, Bottom: capH}
	lay.btnReset = win32.Rect{Left: lay.btnPin.Left - groupGap - btnW, Top: 0, Right: lay.btnPin.Left - groupGap, Bottom: capH}
	lay.btnCloseAll = win32.Rect{Left: lay.btnReset.Left - btnW, Top: 0, Right: lay.btnReset.Left, Bottom: capH}
	// 캡처와 모두 고정은 창을 닫지 않으므로 닫는 버튼 묶음과 간격을 둔다.
	lay.btnPinAll = win32.Rect{Left: lay.btnCloseAll.Left - groupGap - btnW, Top: 0, Right: lay.btnCloseAll.Left - groupGap, Bottom: capH}
	lay.btnCapture = win32.Rect{Left: lay.btnPinAll.Left - btnW, Top: 0, Right: lay.btnPinAll.Left, Bottom: capH}

	pad := s(10)
	lay.card = win32.Rect{
		Left:   pad,
		Top:    capH + s(8),
		Right:  cw - pad,
		Bottom: ch - pad,
	}

	innerL := lay.card.Left + s(12)
	innerR := lay.card.Right - s(12)
	lay.attachRow = win32.Rect{
		Left:   innerL,
		Top:    lay.card.Top + s(9),
		Right:  innerR,
		Bottom: lay.card.Top + s(27),
	}

	botH := s(36)
	lay.bottomBar = win32.Rect{
		Left:   innerL,
		Top:    lay.card.Bottom - botH - s(8),
		Right:  innerR,
		Bottom: lay.card.Bottom - s(8),
	}

	lay.promptBox = win32.Rect{
		Left:   innerL,
		Top:    lay.attachRow.Bottom + s(6),
		Right:  innerR,
		Bottom: lay.bottomBar.Top - s(6),
	}

	sendD := s(32)
	sendY := lay.bottomBar.Top + (lay.bottomBar.Height()-sendD)/2
	lay.btnSend = win32.Rect{
		Left:   lay.bottomBar.Right - sendD,
		Top:    sendY,
		Right:  lay.bottomBar.Right,
		Bottom: sendY + sendD,
	}

	// 대상 알약("Claude · 대화 제목")이 막대의 절반쯤을 차지하고, 상태 문구는 알약과 Send 버튼
	// 사이의 남은 공간을 채운다.
	pillH := s(26)
	pillY := lay.bottomBar.Top + (lay.bottomBar.Height()-pillH)/2
	x := lay.bottomBar.Left
	avail := lay.btnSend.Left - s(8) - x
	agentW := avail * 11 / 20
	if agentW < s(150) {
		agentW = s(150)
	}
	if agentW > s(280) {
		agentW = s(280)
	}
	if agentW > avail {
		agentW = max32(0, avail)
	}
	lay.btnAgent = win32.Rect{Left: x, Top: pillY, Right: x + agentW, Bottom: pillY + pillH}
	lay.statusBox = win32.Rect{
		Left:   lay.btnAgent.Right + s(10),
		Top:    pillY,
		Right:  lay.btnSend.Left - s(8),
		Bottom: pillY + pillH,
	}
	return lay
}

type composerPaintState struct {
	cw, ch      int32
	dpi         int32
	pinned      bool
	focused     bool
	sending     bool
	sentFlash   bool
	canCloseAll bool
	canPinAll   bool
	allPinned   bool // 열린 캡처 창과 클립 카드가 모두 고정됨. Pin all 버튼이 모두 풀기 버튼으로 바뀐다
	// inputBox는 대상 앱의 입력란 지정 상태다(inputBoxNone 등). 대상이 없으면 점을 그리지 않는다.
	inputBox   int
	hoverHit   int
	pressedHit int
	lay        composerLayout
}

// agentDotInset은 대상 알약 오른쪽 끝에서 입력란 상태 점 중심까지의 거리(96 DPI)다.
const agentDotInset = 23.0

// inputBoxColor는 입력란 지정 상태 색이다. 지정됨은 초록(#22C55E), 위치만 지정됨은 주황(#F59E0B),
// 지정 안 됨은 빨강(#EF4444)이다.
func inputBoxColor(state int) rgba {
	switch state {
	case inputBoxSet:
		return rgba{34, 197, 94, 255}
	case inputBoxSpotOnly:
		return rgba{245, 158, 11, 255}
	}
	return rgba{239, 68, 68, 255}
}

// buildDotBGRA는 sz×sz 크기의 투명 배경에 색 점 하나를 미리 곱한 알파(premultiplied) BGRA로 그린다.
// 메뉴 항목 비트맵에 쓴다.
func buildDotBGRA(sz int, c rgba) []byte {
	px := make([]byte, sz*sz*4)
	cx := float64(sz) / 2
	r := float64(sz) * 0.28
	const n = 4
	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			hit := 0
			for sy := 0; sy < n; sy++ {
				for sx := 0; sx < n; sx++ {
					dx := float64(x) + (float64(sx)+0.5)/n - cx
					dy := float64(y) + (float64(sy)+0.5)/n - cx
					if dx*dx+dy*dy <= r*r {
						hit++
					}
				}
			}
			cov := float64(hit) / (n * n)
			i := (y*sz + x) * 4
			px[i] = uint8(math.Round(float64(c.b) * cov))
			px[i+1] = uint8(math.Round(float64(c.g) * cov))
			px[i+2] = uint8(math.Round(float64(c.r) * cov))
			px[i+3] = uint8(math.Round(255 * cov))
		}
	}
	return px
}

// renderComposerBackbufferBGRA는 어두운 창 배경, 사용자 지정 캡션 막대(Capture / Pin all /
// Close all / Reset numbering / Pin / Close), 둥근 입력창 카드, 대상 알약, 원형 Send 버튼을 그린다.
func renderComposerBackbufferBGRA(dst []byte, st composerPaintState) {
	w := int(st.cw)
	h := int(st.ch)
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	scale := float64(st.dpi) / 96.0
	if scale <= 0 {
		scale = 1.0
	}

	// 1. 창 배경을 채운다(#121318)
	fillRectSolid(dst, w, h, 0, 0, w, h, rgba{18, 19, 24, 255})

	// 2. 캡처 뷰어 창과 맞춘 사용자 지정 캡션 막대
	capH := int(st.lay.capH)
	if capH > h {
		capH = h
	}
	capBg := rgba{24, 24, 27, 255} // #18181B
	if !st.focused {
		capBg = rgba{30, 34, 42, 255}
	}
	accentTop := rgba{71, 85, 105, 255}
	if st.pinned {
		accentTop = rgba{56, 189, 248, 255} // #38BDF8 고정했을 때의 하늘색 강조
	}
	bottomSep := rgba{51, 65, 85, 255}
	for y := 0; y < capH; y++ {
		c := capBg
		if y == 0 || (st.pinned && y == 1) {
			c = accentTop
		} else if y == capH-1 {
			c = bottomSep
		}
		rowOff := y * w * 4
		for x := 0; x < w; x++ {
			i := rowOff + x*4
			dst[i+0] = c.b
			dst[i+1] = c.g
			dst[i+2] = c.r
			dst[i+3] = 255
		}
	}

	cy := float64(capH-1) * 0.5
	padY := maxInt(4, capH/6)
	pillR := float64(maxInt(4, (capH-padY*2)/4))
	iconScale := math.Min(float64(capH)*0.48, float64(st.lay.btnPin.Width())*0.44)

	hoverPill := func(r win32.Rect, hit int) {
		if st.hoverHit != hit && st.pressedHit != hit {
			return
		}
		bw := int(r.Width())
		padX := maxInt(3, bw/9)
		col := rgba{51, 65, 85, 255}
		if st.pressedHit == hit {
			col = rgba{71, 85, 105, 255}
		}
		fillRoundRectAA(dst, w, h, float64(int(r.Left)+padX), float64(padY), float64(int(r.Right)-padX), float64(capH-1-padY), pillR, col)
	}
	// accentPill은 켜진 버튼(고정됨)의 파란 알약이다. 올리면 밝게, 누르면 어둡게 그린다.
	accentPill := func(r win32.Rect, hit int) {
		padX := maxInt(3, int(r.Width())/9)
		col := rgba{37, 99, 235, 255}
		if st.pressedHit == hit {
			col = rgba{29, 78, 216, 255}
		} else if st.hoverHit == hit {
			col = rgba{59, 130, 246, 255}
		}
		fillRoundRectAA(dst, w, h, float64(int(r.Left)+padX), float64(padY), float64(int(r.Right)-padX), float64(capH-1-padY), pillR, col)
	}
	glyphColor := func(hit int, enabled bool) rgba {
		switch {
		case !enabled:
			return rgba{71, 85, 105, 255}
		case st.hoverHit == hit:
			return rgba{241, 245, 249, 255}
		default:
			return rgba{148, 163, 184, 255}
		}
	}
	iconS := scale * 0.92

	// 화면 영역 캡처
	cpR := st.lay.btnCapture
	hoverPill(cpR, hitCapture)
	drawCaptureIconAA(dst, w, h, float64(cpR.Left)+float64(cpR.Width())*0.5, cy, iconS, glyphColor(hitCapture, true))

	// 모든 캡처 창과 클립 고정. 모두 고정되어 있으면 파란 알약 위의 채운 압정으로 그리고, 누르면 모두 풀린다.
	paR := st.lay.btnPinAll
	paCx := float64(paR.Left) + float64(paR.Width())*0.5
	if st.canPinAll && st.allPinned {
		accentPill(paR, hitPinAll)
		drawPinAllIconAA(dst, w, h, paCx, cy, scale, true, rgba{255, 255, 255, 255})
	} else {
		if st.canPinAll {
			hoverPill(paR, hitPinAll)
		}
		drawPinAllIconAA(dst, w, h, paCx, cy, scale, false, glyphColor(hitPinAll, st.canPinAll))
	}

	// 모든 캡처 닫기
	caR := st.lay.btnCloseAll
	if st.canCloseAll {
		hoverPill(caR, hitCloseAll)
	}
	drawCloseAllIconAA(dst, w, h, float64(caR.Left)+float64(caR.Width())*0.5, cy, iconS, glyphColor(hitCloseAll, st.canCloseAll))

	// 번호 초기화(모두 닫고 #1부터 다시 시작한다)
	rsR := st.lay.btnReset
	hoverPill(rsR, hitReset)
	drawResetOneIconAA(dst, w, h, float64(rsR.Left)+float64(rsR.Width())*0.5, cy, iconS, glyphColor(hitReset, true))

	// 고정 버튼
	pinR := st.lay.btnPin
	pinCx := float64(pinR.Left) + float64(pinR.Width())*0.5
	if st.pinned {
		accentPill(pinR, hitPin)
	} else {
		hoverPill(pinR, hitPin)
	}
	pinColor := rgba{148, 163, 184, 255}
	if st.pinned {
		pinColor = rgba{255, 255, 255, 255}
	} else if st.hoverHit == hitPin {
		pinColor = rgba{241, 245, 249, 255}
	}
	pinAngle := math.Pi / 4.0
	if st.pinned {
		pinAngle = 0.0
	}
	pinG, pinStroke := glyph.PushpinMetrics(scale)
	drawPushpinAA(dst, w, h, pinCx, cy, pinG, pinStroke, pinAngle, st.pinned, pinColor)

	// 닫기 버튼
	closeR := st.lay.btnClose
	closeCx := float64(closeR.Left) + float64(closeR.Width())*0.5
	if st.hoverHit == hitClose || st.pressedHit == hitClose {
		c := rgba{225, 29, 72, 255}
		if st.pressedHit == hitClose {
			c = rgba{190, 18, 60, 255}
		}
		fillRectSolid(dst, w, h, int(closeR.Left), 0, int(closeR.Right), capH-1, c)
	}
	closeColor := rgba{203, 213, 225, 255}
	if st.hoverHit == hitClose || st.pressedHit == hitClose {
		closeColor = rgba{255, 255, 255, 255}
	}
	drawCrossAA(dst, w, h, closeCx, cy, math.Max(3.5, iconScale*0.34), math.Max(1.35, iconScale*0.105), closeColor)

	// 3. 둥근 안쪽 입력창 카드(#1C1E26, 선명한 1px #2F3340 테두리)
	card := st.lay.card
	cardR := 12.0 * scale
	fillRoundRectAA(dst, w, h, float64(card.Left), float64(card.Top), float64(card.Right), float64(card.Bottom), cardR, rgba{47, 51, 64, 255})
	fillRoundRectAA(dst, w, h, float64(card.Left)+1, float64(card.Top)+1, float64(card.Right)-1, float64(card.Bottom)-1, math.Max(2, cardR-1), rgba{28, 30, 38, 255})

	// 4. 카드 안의 대상 알약
	ctrlR := 7.0 * scale
	agentBg := rgba{34, 37, 48, 255}
	if st.pressedHit == hitAgent {
		agentBg = rgba{55, 62, 80, 255}
	} else if st.hoverHit == hitAgent {
		agentBg = rgba{46, 51, 66, 255}
	}
	ag := st.lay.btnAgent
	if ag.Width() > 0 {
		fillRoundRectAA(dst, w, h, float64(ag.Left), float64(ag.Top), float64(ag.Right), float64(ag.Bottom), ctrlR, agentBg)
		sparkCx := float64(ag.Left) + 12.0*scale
		sparkCy := float64(ag.Top+ag.Bottom) * 0.5
		drawSparkleAA(dst, w, h, sparkCx, sparkCy, 5.2*scale, rgba{96, 165, 250, 255})
		chevCx := float64(ag.Right) - 10.0*scale
		drawChevronDownAA(dst, w, h, chevCx, sparkCy, 3.0*scale, 1.35*scale, rgba{148, 163, 184, 255})
		// 입력란 지정 상태 점: 초록이면 바로 붙여넣고, 빨강이면 보내기 전에 입력란을 한 번 클릭받는다.
		if st.inputBox != 0 {
			fillCircleAA(dst, w, h, float64(ag.Right)-agentDotInset*scale, sparkCy, 3.6*scale, inputBoxColor(st.inputBox))
		}
	}

	// 5. 오른쪽 아래 모서리의 원형 Send 버튼(→)
	sb := st.lay.btnSend
	sendCx := float64(sb.Left+sb.Right) * 0.5
	sendCy := float64(sb.Top+sb.Bottom) * 0.5
	sendR := float64(sb.Width()) * 0.5
	var sendCol rgba
	switch {
	case st.sending:
		sendCol = rgba{71, 85, 105, 255} // 붙여넣는 동안은 흐리게 한다
	case st.sentFlash:
		sendCol = rgba{22, 163, 74, 255} // 성공했을 때 잠깐 보이는 초록색
	default:
		sendCol = rgba{59, 130, 246, 255} // #3B82F6 선명한 파란색
		if st.pressedHit == hitSend {
			sendCol = rgba{37, 99, 235, 255}
		} else if st.hoverHit == hitSend {
			sendCol = rgba{96, 165, 250, 255}
		}
	}
	fillCircleAA(dst, w, h, sendCx, sendCy, sendR, sendCol)
	switch {
	case st.sending:
		// 점 세 개: 붙여넣는 중
		dotR := 1.7 * scale
		for i := -1; i <= 1; i++ {
			fillCircleAA(dst, w, h, sendCx+float64(i)*5.0*scale, sendCy, dotR, rgba{255, 255, 255, 255})
		}
	case st.sentFlash:
		drawCheckIconAA(dst, w, h, sendCx, sendCy, scale, rgba{255, 255, 255, 255})
	default:
		drawRightArrowAA(dst, w, h, sendCx, sendCy, scale, rgba{255, 255, 255, 255})
	}

	// 6. 선명한 1px 바깥 창 테두리(고정하면 하늘색, 아니면 슬레이트색)
	borderCol := rgba{71, 85, 105, 255}
	if st.pinned {
		borderCol = rgba{56, 189, 248, 255}
	}
	fillRectSolid(dst, w, h, 0, 0, 1, h, borderCol)
	fillRectSolid(dst, w, h, w-1, 0, w, h, borderCol)
	fillRectSolid(dst, w, h, 0, h-1, w, h, borderCol)
}

// drawCaptureIconAA는 네 모서리 괄호와 가운데 점으로 된 뷰파인더를 그린다. "영역 캡처" 아이콘이다.
func drawCaptureIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.2, 1.3*s)
	r := st * 0.5
	e := 5.6 * s   // 괄호 바깥 끝까지의 거리
	arm := 2.4 * s // 괄호 한쪽 팔의 길이
	dotR := 1.5 * s
	bound := int(math.Ceil(9.5 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d := 1e9
			for _, sx := range []float64{-1, 1} {
				for _, sy := range []float64{-1, 1} {
					d = math.Min(d, distSegment(lx, ly, sx*e, sy*e, sx*(e-arm), sy*e))
					d = math.Min(d, distSegment(lx, ly, sx*e, sy*e, sx*e, sy*(e-arm)))
				}
			}
			d -= r
			d = math.Min(d, math.Hypot(lx, ly)-dotR)
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawPinAllIconAA는 똑바로 선 작은 압정 두 개를 겹치지 않게 나란히 그린다. 왼쪽 압정을 조금 낮춘다.
// "모든 창 고정" 아이콘이다. filled가 참이면 모두 고정된 상태로 채워 그린다. s는 DPI 배율이다.
func drawPinAllIconAA(dst []byte, w, h int, cx, cy, s float64, filled bool, c rgba) {
	g, _ := glyph.PushpinMetrics(s)
	_, stroke := glyph.PushpinMetrics(s * 0.8)
	g *= 0.82
	dx, dy := 4.0*s, 0.8*s
	drawPushpinAA(dst, w, h, cx-dx, cy+dy, g, stroke, 0, filled, c)
	drawPushpinAA(dst, w, h, cx+dx, cy-dy, g, stroke, 0, filled, c)
}

// drawCloseAllIconAA는 겹쳐 놓은 창 윤곽선 두 개를 그리고 앞쪽 창에 가위표를 넣는다.
// "모든 캡처 창 닫기" 아이콘이다.
func drawCloseAllIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.2, 1.3*s)
	r := st * 0.5
	bound := int(math.Ceil(9.5 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d := 1e9
			// 뒤쪽 창: 위쪽과 오른쪽 가장자리만 앞쪽 창 뒤로 삐져나온다.
			d = math.Min(d, distSegment(lx, ly, -2.6*s, -5.4*s, 5.6*s, -5.4*s))
			d = math.Min(d, distSegment(lx, ly, 5.6*s, -5.4*s, 5.6*s, 2.6*s))
			d = math.Min(d, distSegment(lx, ly, -2.6*s, -5.4*s, -2.6*s, -3.0*s))
			d = math.Min(d, distSegment(lx, ly, 3.2*s, 2.6*s, 5.6*s, 2.6*s))
			// 앞쪽 창
			d = math.Min(d, distSegment(lx, ly, -5.6*s, -2.6*s, 2.8*s, -2.6*s))
			d = math.Min(d, distSegment(lx, ly, 2.8*s, -2.6*s, 2.8*s, 5.6*s))
			d = math.Min(d, distSegment(lx, ly, 2.8*s, 5.6*s, -5.6*s, 5.6*s))
			d = math.Min(d, distSegment(lx, ly, -5.6*s, 5.6*s, -5.6*s, -2.6*s))
			// 앞쪽 창 안의 가위표
			d = math.Min(d, distSegment(lx, ly, -3.1*s, -0.1*s, 0.3*s, 3.3*s))
			d = math.Min(d, distSegment(lx, ly, -3.1*s, 3.3*s, 0.3*s, -0.1*s))
			cov := clamp01(0.5 - (d - r))
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawResetOneIconAA는 가운데에 "1"이 들어간 시계 방향 원형 초기화 화살표를 그린다
// (캡처 뷰어의 Reset numbering 버튼과 같은 글리프다).
func drawResetOneIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	arcR := 5.7 * s
	arcHalf := math.Max(1.25, 1.3*s) * 0.5
	numHalf := math.Max(1.15, 1.2*s) * 0.5
	bound := int(math.Ceil(9.5 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)

	// endAng(-0.82 rad)와 startAng(+0.20 rad) 사이, 오른쪽 위에 틈을 낸다.
	const endAng = -0.82
	const startAng = 0.20
	tipX := arcR * math.Cos(endAng)
	tipY := arcR * math.Sin(endAng)
	startX := arcR * math.Cos(startAng)
	startY := arcR * math.Sin(startAng)

	wingLen := 2.7 * s
	w1X := tipX - 0.96*wingLen
	w1Y := tipY - 0.28*wingLen
	w2X := tipX - 0.14*wingLen
	w2Y := tipY - 0.99*wingLen

	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			ang := math.Atan2(ly, lx)
			var dArc float64
			if ang > endAng && ang < startAng {
				dArc = math.Min(math.Hypot(lx-tipX, ly-tipY), math.Hypot(lx-startX, ly-startY))
			} else {
				dArc = math.Abs(math.Hypot(lx, ly) - arcR)
			}
			dArc = math.Min(dArc, distSegment(lx, ly, tipX, tipY, w1X, w1Y))
			dArc = math.Min(dArc, distSegment(lx, ly, tipX, tipY, w2X, w2Y))

			dNum := distSegment(lx, ly, 0.25*s, -2.4*s, 0.25*s, 2.5*s)
			dNum = math.Min(dNum, distSegment(lx, ly, -1.25*s, -1.35*s, 0.25*s, -2.4*s))
			dNum = math.Min(dNum, distSegment(lx, ly, -1.15*s, 2.5*s, 1.55*s, 2.5*s))

			d := math.Min(dArc-arcHalf, dNum-numHalf)
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func fillRectSolid(dst []byte, w, h, x0, y0, x1, y1 int, c rgba) {
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	for y := y0; y < y1; y++ {
		row := y * w * 4
		for x := x0; x < x1; x++ {
			i := row + x*4
			dst[i+0] = c.b
			dst[i+1] = c.g
			dst[i+2] = c.r
			dst[i+3] = 255
		}
	}
}

func blendPixel(dst []byte, w, h, x, y int, c rgba, cov float64) {
	if x < 0 || x >= w || y < 0 || y >= h || cov <= 0 {
		return
	}
	if cov > 1 {
		cov = 1
	}
	alpha := cov * (float64(c.a) / 255.0)
	inv := 1.0 - alpha
	i := (y*w + x) * 4
	dst[i+0] = uint8(float64(c.b)*alpha + float64(dst[i+0])*inv + 0.5)
	dst[i+1] = uint8(float64(c.g)*alpha + float64(dst[i+1])*inv + 0.5)
	dst[i+2] = uint8(float64(c.r)*alpha + float64(dst[i+2])*inv + 0.5)
	dst[i+3] = 255
}

func fillRoundRectAA(dst []byte, w, h int, x0, y0, x1, y1, radius float64, c rgba) {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hw := (x1 - x0) * 0.5
	hh := (y1 - y0) * 0.5
	if radius > hw {
		radius = hw
	}
	if radius > hh {
		radius = hh
	}
	minX := maxInt(0, int(math.Floor(x0-1)))
	maxX := minInt(w-1, int(math.Ceil(x1+1)))
	minY := maxInt(0, int(math.Floor(y0-1)))
	maxY := minInt(h-1, int(math.Ceil(y1+1)))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dx := math.Abs(px-cx) - (hw - radius)
			dy := math.Abs(py-cy) - (hh - radius)
			dist := math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - radius
			cov := clamp01(0.5 - dist)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func fillCircleAA(dst []byte, w, h int, cx, cy, r float64, c rgba) {
	minX := maxInt(0, int(math.Floor(cx-r-1.5)))
	maxX := minInt(w-1, int(math.Ceil(cx+r+1.5)))
	minY := maxInt(0, int(math.Floor(cy-r-1.5)))
	maxY := minInt(h-1, int(math.Ceil(cy+r+1.5)))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5 - cx
			d := math.Hypot(px, py) - r
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawRightArrowAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.65, 1.75*s)
	r := st * 0.5
	bound := int(math.Ceil(9.0 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)

	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d := distSegment(lx, ly, -5.0*s, 0, 4.6*s, 0)
			d = math.Min(d, distSegment(lx, ly, 0.8*s, -4.0*s, 4.8*s, 0))
			d = math.Min(d, distSegment(lx, ly, 0.8*s, 4.0*s, 4.8*s, 0))
			cov := clamp01(0.5 - (d - r))
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawSparkleAA(dst []byte, w, h int, cx, cy, r float64, c rgba) {
	bound := int(math.Ceil(r + 2))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	for y := minY; y <= maxY; y++ {
		py := math.Abs(float64(y)+0.5-cy) / r
		for x := minX; x <= maxX; x++ {
			px := math.Abs(float64(x)+0.5-cx) / r
			// 선명한 4꼭짓점 별(아스트로이드 곡선: sqrt(x)+sqrt(y) <= 1)
			v := math.Pow(px, 0.62) + math.Pow(py, 0.62)
			d := (v - 1.0) * r * 0.7
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawChevronDownAA(dst []byte, w, h int, cx, cy, half, thickness float64, c rgba) {
	r := thickness * 0.5
	bound := int(math.Ceil(half + r + 2))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d1 := distSegment(lx, ly, -half, -half*0.45, 0, half*0.55)
			d2 := distSegment(lx, ly, 0, half*0.55, half, -half*0.45)
			d := math.Min(d1, d2) - r
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawCheckIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.6, 1.7*s)
	r := st * 0.5
	bound := int(math.Ceil(9.0 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d1 := distSegment(lx, ly, -4.2*s, 0.2*s, -1.2*s, 3.4*s)
			d2 := distSegment(lx, ly, -1.2*s, 3.4*s, 4.6*s, -3.4*s)
			d := math.Min(d1, d2) - r
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawCrossAA(dst []byte, w, h int, cx, cy, half, thickness float64, c rgba) {
	r := thickness * 0.5
	minX := maxInt(0, int(math.Floor(cx-half-r-2)))
	maxX := minInt(w-1, int(math.Ceil(cx+half+r+2)))
	minY := maxInt(0, int(math.Floor(cy-half-r-2)))
	maxY := minInt(h-1, int(math.Ceil(cy+half+r+2)))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			d1 := distSegment(px, py, cx-half, cy-half, cx+half, cy+half)
			d2 := distSegment(px, py, cx-half, cy+half, cx+half, cy-half)
			d := math.Min(d1, d2) - r
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawPushpinAA는 (cx, cy)를 중심으로 압정을 4x4 표본으로 그린다. angle이 0이면 똑바로 서고 π/4면
// 오른쪽으로 기운다. filled가 참이면 몸통을 채운다. 모양은 glyph 패키지가 정한다.
func drawPushpinAA(dst []byte, w, h int, cx, cy, g, stroke, angle float64, filled bool, c rgba) {
	cosA := math.Cos(-angle)
	sinA := math.Sin(-angle)
	bound := int(math.Ceil(glyph.PushpinBound(g, stroke)))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	const sub = 4
	const invSub = 1.0 / float64(sub)
	const invTotal = 1.0 / float64(sub*sub)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			hits := 0
			for sy := 0; sy < sub; sy++ {
				py := float64(y) + (float64(sy)+0.5)*invSub - cy
				for sx := 0; sx < sub; sx++ {
					px := float64(x) + (float64(sx)+0.5)*invSub - cx
					if glyph.InsidePushpin(px*cosA-py*sinA, px*sinA+py*cosA, g, stroke, filled) {
						hits++
					}
				}
			}
			if hits > 0 {
				blendPixel(dst, w, h, x, y, c, float64(hits)*invTotal)
			}
		}
	}
}

func distSegment(px, py, ax, ay, bx, by float64) float64 {
	dx := bx - ax
	dy := by - ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := ((px-ax)*dx + (py-ay)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
