package macviewer

import (
	"image"
	"image/color"
	"math"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
)

// 도구 막대의 치수. 단위는 포인트다.
const (
	tbPadX       = 8.0  // 막대 양 끝 여백
	tbColorWidth = 22.0 // 색 버튼 너비
	tbStrokeW    = 24.0 // 두께 버튼 너비
	tbSepWidth   = 11.0 // 묶음 사이 구분선이 차지하는 너비
	tbActionW    = 24.0 // 실행 취소, 다시 실행, 전체 지우기 버튼 너비
	tbMenuWidth  = 34.0 // ⋮ 버튼 너비
)

// 색 점과 두께 점의 치수(포인트).
const (
	colorDotRadius         = 5.4
	colorDotSelectedRadius = 5.0
	colorRingRadius        = 8.1
	colorRingWidth         = 1.5
)

// strokeDotRadius는 두께 버튼에 그리는 점의 반지름이다. annotate.StrokeWidths와 같은 순서다.
var strokeDotRadius = [...]float64{2.1, 3.3, 4.7}

type toolbarLayout struct {
	items     []buttonItem
	sep1X     float64 // 색과 두께 사이 구분선의 x. 접었으면 0이다.
	sep2X     float64 // 왼쪽 묶음과 동작 버튼 사이 구분선의 x. 사이가 넓으면 0이다.
	collapsed bool    // 색·두께 버튼 대신 ⋮ 버튼 하나를 두었는지
}

// fullToolbarWidth는 색과 두께 버튼을 모두 펼쳐 놓는 데 필요한 창 너비다.
func fullToolbarWidth() float64 {
	return tbPadX + tbColorWidth*float64(len(annotate.Palette)) + tbSepWidth +
		tbStrokeW*float64(len(annotate.StrokeWidths)) + tbSepWidth + tbActionW*3 + tbPadX
}

// computeToolbarLayout은 도구 막대에 [색 다섯] | [두께 셋] | [Undo] [Redo] [Clear]를 놓는다. 창이 fullToolbarWidth보다
// 좁으면 색과 두께를 ⋮ 버튼 하나로 접는다. 동작 버튼은 오른쪽에 붙인다. 좌표는 창 왼쪽 위 기준이다.
func computeToolbarLayout(width float64, canUndo, canRedo, canClear bool) toolbarLayout {
	var lay toolbarLayout
	if width <= 0 {
		return lay
	}
	x := tbPadX
	place := func(id int, w float64, enabled bool) {
		r := rect{Left: x, Top: captionHeight, Right: x + w, Bottom: headerHeight}
		lay.items = append(lay.items, buttonItem{id: id, r: r, enabled: enabled})
		x += w
	}

	if width < fullToolbarWidth() {
		lay.collapsed = true
		place(btnStyleMenu, tbMenuWidth, true)
	} else {
		for i := range annotate.Palette {
			place(btnColorBase+i, tbColorWidth, true)
		}
		lay.sep1X = x + math.Floor(tbSepWidth/2)
		x += tbSepWidth
		for i := range annotate.StrokeWidths {
			place(btnStrokeBase+i, tbStrokeW, true)
		}
	}

	left := x
	x = math.Max(width-tbPadX-3*tbActionW, left+tbSepWidth)
	if gap := x - left; gap <= tbSepWidth*3 {
		lay.sep2X = left + math.Floor(gap/2)
	}
	place(btnUndo, tbActionW, canUndo)
	place(btnRedo, tbActionW, canRedo)
	place(btnClear, tbActionW, canClear)
	return lay
}

// toolbarStyle은 도구 막대를 그릴 때의 창 상태다.
type toolbarStyle struct {
	width      float64 // 창 너비(포인트)
	scale      float64 // 포인트당 픽셀 수
	colorIdx   int
	strokeIdx  int
	canUndo    bool
	canRedo    bool
	canClear   bool
	menuOpen   bool // ⋮ 메뉴가 열려 있는지
	hoverBtn   int
	pressedBtn int
}

// renderToolbar는 도구 막대를 pw×ph 픽셀의 RGBA 버퍼(위 줄부터, 알파 255)에 그린다. 버퍼의 맨 위가 막대의 맨 위다.
func renderToolbar(dst []byte, pw, ph int, st toolbarStyle) {
	w, h := pw, ph
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	scale := st.scale
	if scale <= 0 {
		scale = 1
	}
	px := func(v float64) int { return int(math.Round(v * scale)) }
	sepRows := maxInt(1, px(1))
	contentH := h - sepRows // 아래 구분선을 뺀 높이

	fillRectSolid(dst, w, h, 0, 0, w, contentH, colorToolbar)
	fillRectSolid(dst, w, h, 0, contentH, w, h, colorCaptionSep)

	lay := computeToolbarLayout(st.width, st.canUndo, st.canRedo, st.canClear)
	divPadY := maxInt(6, h/5)
	for _, sx := range []float64{lay.sep1X, lay.sep2X} {
		if sx > 0 && sx < st.width {
			fillRectSolid(dst, w, h, px(sx), divPadY, px(sx)+sepRows, contentH-divPadY, colorCaptionSep)
		}
	}

	cy := float64(contentH) * 0.5
	padY := maxInt(4, h/7)
	pillR := float64(maxInt(4, (h-padY*2)/4))
	for _, it := range lay.items {
		x0, x1 := px(it.r.Left), px(it.r.Right)
		cx := float64(x0+x1) * 0.5
		hovered := it.enabled && st.hoverBtn == it.id
		pressed := it.enabled && st.pressedBtn == it.id
		pill := func(inset float64, c rgba) {
			i := float64(maxInt(1, px(inset)))
			fillRoundRectAA(dst, w, h, float64(x0)+i, float64(padY), float64(x1)-i, float64(contentH-padY), pillR, c)
		}

		switch {
		case isColorButton(it.id):
			if pressed {
				pill(1, colorSwatchPillPress)
			} else if hovered {
				pill(1, colorSwatchPillHover)
			}
			idx := it.id - btnColorBase
			drawColorDot(dst, w, h, cx, cy, scale, idx, idx == st.colorIdx)

		case isStrokeButton(it.id):
			idx := it.id - btnStrokeBase
			selected := idx == st.strokeIdx
			if c, ok := selectablePill(selected, hovered, pressed); ok {
				pill(2, c)
			}
			drawStrokeDot(dst, w, h, cx, cy, scale, idx, selected, hovered)

		case it.id == btnStyleMenu:
			// 지금 색의 점과 세로 점 세 개
			active := st.menuOpen || hovered || pressed
			if st.menuOpen || pressed {
				pill(2, colorPillPressed)
			} else if hovered {
				pill(2, colorPillHover)
			}
			idx := st.colorIdx
			if idx < 0 || idx >= len(annotate.Palette) {
				idx = 0
			}
			drawColorDot(dst, w, h, cx-5.5*scale, cy, scale, idx, false)
			c := colorToolGlyph
			if active {
				c = colorWhite
			}
			drawKebabAA(dst, w, h, cx+7*scale, cy, scale, c)

		default:
			if pressed {
				pill(2, colorPillPressed)
			} else if hovered {
				pill(2, colorPillHover)
			}
			c := colorToolGlyph
			if !it.enabled {
				c = colorToolGlyphDisabled
			} else if hovered || pressed {
				c = colorWhite
			}
			switch it.id {
			case btnUndo:
				drawUndoIconAA(dst, w, h, cx, cy, scale, false, c)
			case btnRedo:
				drawUndoIconAA(dst, w, h, cx, cy, scale, true, c)
			case btnClear:
				drawTrashIconAA(dst, w, h, cx, cy, scale, c)
			}
		}
	}
}

func isColorButton(id int) bool {
	return id >= btnColorBase && id < btnColorBase+len(annotate.Palette)
}

func isStrokeButton(id int) bool {
	return id >= btnStrokeBase && id < btnStrokeBase+len(annotate.StrokeWidths)
}

// toolForButton은 그리기 도구 버튼이 켜는 도구를 돌려준다. 도구 버튼이 아니면 annotate.ToolNone이다.
func toolForButton(id int) annotate.Tool {
	switch id {
	case btnRect:
		return annotate.ToolRect
	case btnEllipse:
		return annotate.ToolEllipse
	case btnArrow:
		return annotate.ToolArrow
	}
	return annotate.ToolNone
}

// selectablePill은 고를 수 있는 버튼(도구, 두께)의 바탕색을 돌려준다. 바탕을 그리지 않으면 두 번째 값이 false다.
func selectablePill(selected, hovered, pressed bool) (rgba, bool) {
	switch {
	case selected && pressed:
		return colorActivePillPress, true
	case selected && hovered:
		return colorActivePillHover, true
	case selected:
		return colorActivePill, true
	case pressed:
		return colorPillPressed, true
	case hovered:
		return colorPillHover, true
	}
	return rgba{}, false
}

// drawToolIcon은 그리기 도구 버튼의 아이콘을 (cx, cy) 가운데에 그린다. iconSize는 아이콘 크기의 기준(픽셀), s는
// 포인트당 픽셀 수다.
func drawToolIcon(dst []byte, w, h int, cx, cy, iconSize, s float64, tool annotate.Tool, c rgba) {
	cv := annotate.Canvas{Pix: dst, W: w, H: h}
	all := image.Rect(0, 0, w, h)
	stroke := math.Max(1.4, iconSize*0.12)
	switch tool {
	case annotate.ToolRect:
		hw, hh := math.Max(4.5, iconSize*0.44), math.Max(3.5, iconSize*0.34)
		cv.RectOutline(all, cx-hw, cy-hh, cx+hw, cy+hh, stroke, color.NRGBA(c))
	case annotate.ToolEllipse:
		rx, ry := math.Max(4.2, iconSize*0.41), math.Max(4.0, iconSize*0.39)
		cv.EllipseOutline(all, cx-rx, cy-ry, cx+rx, cy+ry, stroke, color.NRGBA(c))
	case annotate.ToolArrow:
		drawArrowIconAA(dst, w, h, cx, cy, s, c)
	}
}

// drawColorDot은 색 idx의 점을 그린다. 고른 색이면 둘레에 고리를 두른다.
func drawColorDot(dst []byte, w, h int, cx, cy, s float64, idx int, selected bool) {
	r := colorDotRadius
	if selected {
		drawRingAA(dst, w, h, cx, cy, colorRingRadius*s, colorRingWidth*s, colorGlyphHover)
		r = colorDotSelectedRadius
	}
	fillCircleAA(dst, w, h, cx, cy, r*s, rgba(annotate.Palette[idx]))
}

// drawStrokeDot은 두께 idx를 나타내는 점을 그린다.
func drawStrokeDot(dst []byte, w, h int, cx, cy, s float64, idx int, selected, hovered bool) {
	c := colorToolGlyph
	if selected {
		c = colorWhite
	} else if hovered {
		c = colorGlyphHover
	}
	fillCircleAA(dst, w, h, cx, cy, strokeDotRadius[idx]*s, c)
}

// fillCircleAA는 반지름 r의 원을 채운다.
func fillCircleAA(dst []byte, w, h int, cx, cy, r float64, c rgba) {
	strokeIcon(dst, w, h, cx, cy, r+2, r, c, math.Hypot)
}

// drawRingAA는 반지름 r, 두께 thickness의 고리를 그린다.
func drawRingAA(dst []byte, w, h int, cx, cy, r, thickness float64, c rgba) {
	strokeIcon(dst, w, h, cx, cy, r+thickness+2, thickness*0.5, c, func(lx, ly float64) float64 {
		return math.Abs(math.Hypot(lx, ly) - r)
	})
}

// drawKebabAA는 세로로 놓인 점 세 개(⋮)를 그린다.
func drawKebabAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	for i := -1; i <= 1; i++ {
		fillCircleAA(dst, w, h, cx, cy+float64(i)*4.6*s, 1.45*s, c)
	}
}

// drawUndoIconAA는 왼쪽으로 굽은 화살표를 그린다. mirror가 참이면 좌우를 뒤집어 다시 실행 아이콘이 된다.
func drawUndoIconAA(dst []byte, w, h int, cx, cy, s float64, mirror bool, c rgba) {
	dir := 1.0
	if mirror {
		dir = -1.0
	}
	r := math.Max(1.4, 1.45*s) * 0.5
	// 화살촉 끝에서 오른쪽으로 갔다가 반원을 돌아 왼쪽 아래로 돌아오는 선이다.
	tipX, tipY := -4.8*s, -1.6*s
	barRightX := 1.5 * s
	arcCy, arcR := 1.5*s, 3.1*s
	botY := arcCy + arcR
	strokeIcon(dst, w, h, cx, cy, 9*s, r, c, func(lx, ly float64) float64 {
		lx *= dir
		d := distSegment(lx, ly, tipX, tipY, barRightX, tipY)
		d = math.Min(d, distSegment(lx, ly, tipX, tipY, tipX+2.6*s, tipY-2.5*s))
		d = math.Min(d, distSegment(lx, ly, tipX, tipY, tipX+2.6*s, tipY+2.5*s))
		d = math.Min(d, distSegment(lx, ly, -1.8*s, botY, barRightX, botY))
		if lx >= barRightX {
			d = math.Min(d, math.Abs(math.Hypot(lx-barRightX, ly-arcCy)-arcR))
		}
		return d
	})
}

// drawTrashIconAA는 휴지통을 그린다. 모든 주석을 지운다는 뜻이다.
func drawTrashIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	r := math.Max(1.3, 1.35*s) * 0.5
	strokeIcon(dst, w, h, cx, cy, 9*s, r, c, func(lx, ly float64) float64 {
		// 뚜껑 손잡이와 뚜껑
		d := distSegment(lx, ly, -1.6*s, -5.2*s, 1.6*s, -5.2*s)
		d = math.Min(d, distSegment(lx, ly, -1.6*s, -5.2*s, -1.6*s, -3.5*s))
		d = math.Min(d, distSegment(lx, ly, 1.6*s, -5.2*s, 1.6*s, -3.5*s))
		d = math.Min(d, distSegment(lx, ly, -5.0*s, -3.5*s, 5.0*s, -3.5*s))
		// 아래로 좁아지는 통
		d = math.Min(d, distSegment(lx, ly, -3.8*s, -3.3*s, -3.2*s, 5.0*s))
		d = math.Min(d, distSegment(lx, ly, 3.8*s, -3.3*s, 3.2*s, 5.0*s))
		d = math.Min(d, distSegment(lx, ly, -3.2*s, 5.0*s, 3.2*s, 5.0*s))
		// 통 안의 세로줄
		d = math.Min(d, distSegment(lx, ly, -1.2*s, -1.2*s, -1.0*s, 3.0*s))
		return math.Min(d, distSegment(lx, ly, 1.2*s, -1.2*s, 1.0*s, 3.0*s))
	})
}

// drawArrowIconAA는 오른쪽 위를 가리키는 화살표를 그린다.
func drawArrowIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	r := math.Max(1.4, 1.5*s) * 0.5
	strokeIcon(dst, w, h, cx, cy, 9*s, r, c, func(lx, ly float64) float64 {
		d := distSegment(lx, ly, -4.3*s, 4.3*s, 4.3*s, -4.3*s)
		d = math.Min(d, distSegment(lx, ly, 4.3*s, -4.3*s, -0.4*s, -4.3*s))
		return math.Min(d, distSegment(lx, ly, 4.3*s, -4.3*s, 4.3*s, 0.4*s))
	})
}
