package macviewer

import (
	"image/color"
	"math"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/glyph"
)

// rgba는 그리기 색이다.
type rgba color.NRGBA

// 캡처 창의 색. 캡션 막대, 도구 막대, ⋮ 메뉴는 Go가, 나머지는 Objective-C 쪽이 이 값을 받아 그린다.
var (
	colorCaptionFocused   = rgba{24, 24, 27, 255}    // #18181B
	colorCaptionUnfocused = rgba{30, 34, 42, 255}    // rgb(30,34,42)
	colorCaptionSep       = rgba{51, 65, 85, 255}    // #334155 막대 아래 구분선과 버튼 사이 구분선
	colorToolbar          = rgba{28, 32, 41, 255}    // #1C2029 도구 막대와 ⋮ 메뉴의 바탕
	colorBorder           = rgba{71, 85, 105, 255}   // #475569 강조선과 테두리
	colorBorderPinned     = rgba{56, 189, 248, 255}  // #38BDF8 고정한 창의 강조선과 테두리
	colorBackdrop         = rgba{15, 23, 42, 255}    // #0F172A 그림 밖 바탕
	colorTitleFocused     = rgba{241, 245, 249, 255} // #F1F5F9
	colorTitleUnfocused   = rgba{148, 163, 184, 255} // #94A3B8

	colorGlyph           = rgba{148, 163, 184, 255}
	colorGlyphHover      = rgba{241, 245, 249, 255}
	colorGlyphDisabled   = rgba{74, 86, 106, 255}
	colorWhite           = rgba{255, 255, 255, 255}
	colorPillHover       = rgba{51, 65, 85, 255}
	colorPillPressed     = rgba{71, 85, 105, 255}
	colorActivePill      = rgba{37, 99, 235, 255} // #2563EB 고른 도구·두께와 고정한 창의 고정 버튼
	colorActivePillHover = rgba{59, 130, 246, 255}
	colorActivePillPress = rgba{29, 78, 216, 255}
	colorSuccess         = rgba{22, 163, 74, 255}
	colorFailure         = rgba{220, 38, 38, 255}
	colorCloseHover      = rgba{225, 29, 72, 255} // #E11D48
	colorClosePressed    = rgba{190, 18, 60, 255} // #BE123C
	colorCloseGlyph      = rgba{203, 213, 225, 255}

	colorToolGlyph         = rgba{203, 213, 225, 255} // 도구 막대의 아이콘과 두께 점
	colorToolGlyphDisabled = rgba{82, 96, 117, 255}
	colorSwatchPillHover   = rgba{45, 55, 72, 255} // 색 버튼에 마우스를 올렸을 때의 바탕
	colorSwatchPillPress   = rgba{64, 76, 98, 255}
)

// rgbHex는 색을 0xRRGGBB 정수로 바꾼다. Objective-C 쪽에 색을 넘길 때 쓴다.
func (c rgba) rgbHex() uint32 {
	return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

// captionStyle은 캡션 막대를 그릴 때의 창 상태다.
type captionStyle struct {
	width          float64 // 창 너비(포인트)
	scale          float64 // 포인트당 픽셀 수
	pinned         bool
	focused        bool
	activeTool     annotate.Tool
	canReset       bool
	resetFeedback  bool
	copiedFeedback bool
	copyFailed     bool
	hoverBtn       int
	pressedBtn     int
}

// renderCaption은 캡션 막대를 pw×ph 픽셀의 RGBA 버퍼(위 줄부터, 알파 255)에 그린다. 바탕, 맨 위 강조선,
// 아래 구분선, 버튼 사이 구분선, 버튼 아이콘을 그리고 제목 글자는 그리지 않는다. 배치는 포인트로 정하고
// scale을 곱해 픽셀로 바꾼다.
func renderCaption(dst []byte, pw, ph int, st captionStyle) {
	w, h := pw, ph
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	scale := st.scale
	if scale <= 0 {
		scale = 1
	}

	bg := colorCaptionFocused
	if !st.focused {
		bg = colorCaptionUnfocused
	}
	accent := colorBorder
	if st.pinned {
		accent = colorBorderPinned
	}
	accentRows := maxInt(1, int(math.Round(borderWidth*scale)))
	sepRows := maxInt(1, int(math.Round(scale)))
	contentH := h - sepRows // 아래 구분선을 뺀 높이

	for y := 0; y < h; y++ {
		c := bg
		if y < accentRows {
			c = accent
		} else if y >= contentH {
			c = colorCaptionSep
		}
		row := y * w * 4
		for x := 0; x < w; x++ {
			i := row + x*4
			dst[i+0] = c.R
			dst[i+1] = c.G
			dst[i+2] = c.B
			dst[i+3] = 255
		}
	}

	lay := computeCaptionLayout(st.width, st.canReset)
	if len(lay.items) == 0 {
		return
	}
	px := func(v float64) int { return int(math.Round(v * scale)) }

	divPadY := maxInt(7, h/4)
	for _, sx := range []float64{lay.sep1X, lay.sep2X} {
		if sx > 0 && sx < st.width {
			fillRectSolid(dst, w, h, px(sx), divPadY, px(sx)+sepRows, contentH-divPadY, colorCaptionSep)
		}
	}

	cy := float64(contentH) * 0.5
	padY := maxInt(4, h/6)
	pillR := float64(maxInt(4, (h-padY*2)/4))
	pill := func(x0, x1, padX int, c rgba) {
		fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(contentH-padY), pillR, c)
	}

	for _, item := range lay.items {
		x0 := px(item.r.Left)
		x1 := px(item.r.Right)
		bw := x1 - x0
		cx := float64(x0) + float64(bw)*0.5
		iconScale := math.Min(float64(h)*0.48, float64(bw)*0.44)
		padX := maxInt(3, bw/9)
		hovered := st.hoverBtn == item.id
		pressed := st.pressedBtn == item.id

		switch item.id {
		case btnReset:
			if st.resetFeedback {
				pill(x0, x1, padX, colorSuccess)
				drawCheckIconAA(dst, w, h, cx, cy, scale, colorWhite)
				continue
			}
			hovered = hovered && item.enabled
			pressed = pressed && item.enabled
			if pressed {
				pill(x0, x1, padX, colorPillPressed)
			} else if hovered {
				pill(x0, x1, padX, colorPillHover)
			}
			c := colorGlyph
			if !item.enabled {
				c = colorGlyphDisabled
			} else if hovered || pressed {
				c = colorGlyphHover
			}
			drawResetOneIconAA(dst, w, h, cx, cy, scale, c)

		case btnRect, btnEllipse, btnArrow:
			tool := toolForButton(item.id)
			selected := tool == st.activeTool
			if c, ok := selectablePill(selected, hovered, pressed); ok {
				pill(x0, x1, padX, c)
			}
			c := colorGlyph
			if selected {
				c = colorWhite
			} else if hovered || pressed {
				c = colorGlyphHover
			}
			drawToolIcon(dst, w, h, cx, cy, iconScale, scale, tool, c)

		case btnCopy:
			switch {
			case st.copyFailed:
				// 실패는 색만으로 알리지 않도록 성공의 체크 대신 X 모양을 쓴다.
				pill(x0, x1, padX, colorFailure)
				drawCrossAA(dst, w, h, cx, cy, math.Max(3.5, iconScale*0.34), math.Max(1.6, iconScale*0.125), colorWhite)
			case st.copiedFeedback:
				pill(x0, x1, padX, colorSuccess)
				drawCheckIconAA(dst, w, h, cx, cy, scale, colorWhite)
			default:
				if pressed {
					pill(x0, x1, padX, colorPillPressed)
				} else if hovered {
					pill(x0, x1, padX, colorPillHover)
				}
				c := colorGlyph
				if hovered || pressed {
					c = colorGlyphHover
				}
				drawCopyIconAA(dst, w, h, cx, cy, scale, c)
			}

		case btnPin:
			if c, ok := selectablePill(st.pinned, hovered, pressed); ok {
				pill(x0, x1, padX, c)
			}
			c := colorGlyph
			if st.pinned {
				c = colorWhite
			} else if hovered {
				c = colorGlyphHover
			}
			// 고정되면 똑바로 선 채운 압정, 아니면 45도 기운 윤곽선 압정이다.
			angle := 0.0
			if !st.pinned {
				angle = math.Pi / 4
			}
			g, stroke := glyph.PushpinMetrics(scale)
			drawPushpinAA(dst, w, h, cx, cy, g, stroke, angle, st.pinned, c)

		case btnClose:
			if hovered || pressed {
				c := colorCloseHover
				if pressed {
					c = colorClosePressed
				}
				fillRectSolid(dst, w, h, x0, 0, x1, contentH, c)
			}
			c := colorCloseGlyph
			if hovered || pressed {
				c = colorWhite
			}
			drawCrossAA(dst, w, h, cx, cy, math.Max(3.5, iconScale*0.34), math.Max(1.35, iconScale*0.105), c)
		}
	}
}

func fillRectSolid(dst []byte, w, h, x0, y0, x1, y1 int, c rgba) {
	x0, y0 = maxInt(x0, 0), maxInt(y0, 0)
	x1, y1 = minInt(x1, w), minInt(y1, h)
	for y := y0; y < y1; y++ {
		row := y * w * 4
		for x := x0; x < x1; x++ {
			i := row + x*4
			dst[i+0] = c.R
			dst[i+1] = c.G
			dst[i+2] = c.B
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
	alpha := cov * (float64(c.A) / 255.0)
	inv := 1.0 - alpha
	i := (y*w + x) * 4
	dst[i+0] = uint8(float64(c.R)*alpha + float64(dst[i+0])*inv + 0.5)
	dst[i+1] = uint8(float64(c.G)*alpha + float64(dst[i+1])*inv + 0.5)
	dst[i+2] = uint8(float64(c.B)*alpha + float64(dst[i+2])*inv + 0.5)
	dst[i+3] = 255
}

func fillRoundRectAA(dst []byte, w, h int, x0, y0, x1, y1, radius float64, c rgba) {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hw := (x1 - x0) * 0.5
	hh := (y1 - y0) * 0.5
	radius = math.Min(radius, math.Min(hw, hh))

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
			if cov := clamp01(0.5 - dist); cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// strokeIcon은 (cx, cy) 둘레 bound 픽셀 안에서, 아이콘 중심 기준 좌표의 거리 함수 dist가 반지름 r 안에
// 드는 만큼 칠한다. 선으로 이루어진 아이콘을 그리는 공통 부분이다.
func strokeIcon(dst []byte, w, h int, cx, cy, bound, r float64, c rgba, dist func(lx, ly float64) float64) {
	b := int(math.Ceil(bound))
	minX := maxInt(0, int(cx)-b)
	maxX := minInt(w-1, int(cx)+b)
	minY := maxInt(0, int(cy)-b)
	maxY := minInt(h-1, int(cy)+b)
	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			if cov := clamp01(0.5 - (dist(lx, ly) - r)); cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawCrossAA(dst []byte, w, h int, cx, cy, half, thickness float64, c rgba) {
	r := thickness * 0.5
	strokeIcon(dst, w, h, cx, cy, half+r+2, r, c, func(lx, ly float64) float64 {
		return math.Min(
			distSegment(lx, ly, -half, -half, half, half),
			distSegment(lx, ly, -half, half, half, -half),
		)
	})
}

// drawCopyIconAA는 겹친 두 장의 종이 모양 복사 아이콘을 그린다. s는 포인트당 픽셀 수다.
func drawCopyIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	r := math.Max(1.3, 1.35*s) * 0.5
	strokeIcon(dst, w, h, cx, cy, 9*s, r, c, func(lx, ly float64) float64 {
		d := distSegment(lx, ly, -1.4*s, -2.0*s, 4.6*s, -2.0*s)
		d = math.Min(d, distSegment(lx, ly, 4.6*s, -2.0*s, 4.6*s, 5.0*s))
		d = math.Min(d, distSegment(lx, ly, 4.6*s, 5.0*s, -1.4*s, 5.0*s))
		d = math.Min(d, distSegment(lx, ly, -1.4*s, 5.0*s, -1.4*s, -2.0*s))
		// 뒤쪽 종이의 위·왼쪽 가장자리
		d = math.Min(d, distSegment(lx, ly, -4.6*s, -5.0*s, 1.6*s, -5.0*s))
		d = math.Min(d, distSegment(lx, ly, -4.6*s, -5.0*s, -4.6*s, 2.0*s))
		d = math.Min(d, distSegment(lx, ly, -4.6*s, 2.0*s, -3.2*s, 2.0*s))
		return math.Min(d, distSegment(lx, ly, 1.6*s, -5.0*s, 1.6*s, -3.6*s))
	})
}

// drawCheckIconAA는 복사·번호 리셋에 성공한 뒤 잠깐 보이는 체크 표시를 그린다.
func drawCheckIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	r := math.Max(1.6, 1.7*s) * 0.5
	strokeIcon(dst, w, h, cx, cy, 9*s, r, c, func(lx, ly float64) float64 {
		return math.Min(
			distSegment(lx, ly, -4.2*s, 0.2*s, -1.2*s, 3.4*s),
			distSegment(lx, ly, -1.2*s, 3.4*s, 4.6*s, -3.4*s),
		)
	})
}

// drawResetOneIconAA는 가운데에 "1"이 든 시계 방향 원형 화살표를 그린다. 번호를 #1로 되돌린다는 뜻이다.
func drawResetOneIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	arcR := 5.7 * s
	arcHalf := math.Max(1.25, 1.3*s) * 0.5
	numHalf := math.Max(1.15, 1.2*s) * 0.5

	// 오른쪽 위 endAng(-0.82 rad)과 startAng(+0.20 rad) 사이가 열려 있다.
	const endAng = -0.82
	const startAng = 0.20
	tipX, tipY := arcR*math.Cos(endAng), arcR*math.Sin(endAng)
	startX, startY := arcR*math.Cos(startAng), arcR*math.Sin(startAng)

	// 끝에서 오른쪽 아래를 가리키는 화살촉
	wingLen := 2.7 * s
	w1X, w1Y := tipX-0.96*wingLen, tipY-0.28*wingLen
	w2X, w2Y := tipX-0.14*wingLen, tipY-0.99*wingLen

	strokeIcon(dst, w, h, cx, cy, 9.5*s, 0, c, func(lx, ly float64) float64 {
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

		return math.Min(dArc-arcHalf, dNum-numHalf)
	})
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
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/l2))
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

func clamp01(v float64) float64 {
	return math.Max(0, math.Min(1, v))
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
