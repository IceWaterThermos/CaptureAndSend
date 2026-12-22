//go:build windows

package viewer

import (
	"image"
	"image/color"
	"math"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/glyph"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// rgba는 그리기 색이다. 알파는 미리 곱하지 않은 값이다.
type rgba color.NRGBA

type captionStyle struct {
	width          int32
	height         int32
	btnWidth       int32
	toolBtnW       int32
	sepWidth       int32
	dpi            int32
	pinned         bool
	focused        bool
	activeTool     annotate.Tool
	canResetNum    bool
	resetFeedback  bool
	copiedFeedback bool
	copyFailed     bool
	hoverBtn       int
	pressedBtn     int
	// accentW는 맨 위 강조선의 두께다. 창 둘레 테두리와 같게 맞춘다. 0이면 1픽셀(고정한 창은 2픽셀)이다.
	accentW int32
}

type toolbarStyle struct {
	width      int32
	capH       int32
	height     int32
	dpi        int32
	colorIdx   int
	strokeIdx  int
	canUndo    bool
	canRedo    bool
	canClear   bool
	hoverBtn   int
	pressedBtn int
	menuOpen   bool // ⋮ 팝업이 열려 있으면 버튼을 눌린 상태로 그린다
}

const (
	btnNone     = 0
	btnPin      = 1
	btnClose    = 2
	btnRect     = 3
	btnEllipse  = 4
	btnResetNum = 5
	btnArrow    = 6

	// Toolbar controls
	btnColorBase  = 10 // 10..14
	btnStrokeBase = 20 // 20..22
	btnUndo       = 30
	btnRedo       = 31
	btnClear      = 32
	btnCopy       = 33
	btnAIChat     = 34
	btnStyleMenu  = 35 // 좁은 창에서 색상·두께(와 숨은 도구)를 세로 팝업으로 여는 ⋮ 버튼
)

type captionButtonItem struct {
	id      int
	rect    win32.Rect
	enabled bool
}

type captionLayout struct {
	items       []captionButtonItem
	sep1X       int32 // divider between tools and Pin/Close
	sep2X       int32 // divider between Reset#1 and tools
	buttonsLeft int32
}

// computeCaptionLayout returns the exact right-aligned hitboxes for caption bar buttons:
// [Reset#1] | [Rect] [Ellipse] [Arrow] | [Copy] [Pin] [Close]
// 창이 좁으면 Reset#1, 도구 묶음 순서로 뺀다. 왼쪽 제목에는 캡처 번호가 보일 만큼(titleMin)
// 자리를 남기며, 뺀 도구는 툴바의 ⋮ 팝업에서 고른다.
func computeCaptionLayout(width, capH, btnW, toolBtnW, sepW int32, canResetNum bool) captionLayout {
	var lay captionLayout
	if width <= 0 || capH <= 0 || btnW < 16 {
		lay.buttonsLeft = width
		return lay
	}
	titleMin := btnW * baseCaptionTitleMin / baseButtonWidth
	closeX0 := width - btnW
	pinX0 := closeX0 - btnW
	if pinX0 < 0 {
		lay.buttonsLeft = width
		return lay
	}

	lay.items = append(lay.items,
		captionButtonItem{id: btnPin, rect: win32.Rect{Left: pinX0, Top: 0, Right: closeX0, Bottom: capH}, enabled: true},
		captionButtonItem{id: btnClose, rect: win32.Rect{Left: closeX0, Top: 0, Right: width, Bottom: capH}, enabled: true},
	)
	lay.buttonsLeft = pinX0

	copyW := toolBtnW
	if copyW < 16 {
		copyW = btnW
	}
	rightGroupLeft := pinX0
	if pinX0 >= copyW {
		copyX0 := pinX0 - copyW
		lay.items = append([]captionButtonItem{
			{id: btnCopy, rect: win32.Rect{Left: copyX0, Top: 0, Right: pinX0, Bottom: capH}, enabled: true},
		}, lay.items...)
		rightGroupLeft = copyX0
		lay.buttonsLeft = copyX0
	}

	if toolBtnW >= 16 && rightGroupLeft >= toolBtnW*3+sepW+titleMin {
		lay.sep1X = rightGroupLeft - sepW/2 - 1
		arrowX1 := rightGroupLeft - sepW
		arrowX0 := arrowX1 - toolBtnW
		ellipseX0 := arrowX0 - toolBtnW
		rectX0 := ellipseX0 - toolBtnW
		lay.items = append([]captionButtonItem{
			{id: btnRect, rect: win32.Rect{Left: rectX0, Top: 0, Right: ellipseX0, Bottom: capH}, enabled: true},
			{id: btnEllipse, rect: win32.Rect{Left: ellipseX0, Top: 0, Right: arrowX0, Bottom: capH}, enabled: true},
			{id: btnArrow, rect: win32.Rect{Left: arrowX0, Top: 0, Right: arrowX1, Bottom: capH}, enabled: true},
		}, lay.items...)
		lay.buttonsLeft = rectX0

		if rectX0 >= toolBtnW+sepW+titleMin {
			lay.sep2X = rectX0 - sepW/2 - 1
			resetX1 := rectX0 - sepW
			resetX0 := resetX1 - toolBtnW
			lay.items = append([]captionButtonItem{
				{id: btnResetNum, rect: win32.Rect{Left: resetX0, Top: 0, Right: resetX1, Bottom: capH}, enabled: canResetNum},
			}, lay.items...)
			lay.buttonsLeft = resetX0
		}
	}
	return lay
}

type toolbarItem struct {
	id      int
	rect    win32.Rect
	enabled bool
}

type toolbarLayout struct {
	items     []toolbarItem
	sep1X     int32
	sep2X     int32
	collapsed bool // 색상·두께 버튼 대신 ⋮ 버튼 하나를 둔다
}

// toolbar 치수(96 DPI 기준).
const (
	tbPadX      = 8
	tbColorW    = 22
	tbStrokeW   = 24
	tbSepW      = 11
	tbActW      = 24
	tbAIW       = 32
	tbAIGap     = 4
	tbStyleMenu = 34
)

// fullToolbarWidth는 색상 5개와 두께 3개를 모두 펼쳐 놓는 데 필요한 툴바 너비다.
// 창이 이보다 좁으면 computeToolbarLayout이 둘을 ⋮ 버튼 하나로 접는다.
func fullToolbarWidth(dpi int32) int32 {
	s := func(px int32) int32 { return win32.ScaleDPI(px, dpi) }
	return s(tbPadX) + s(tbColorW)*int32(len(annotate.Palette)) + s(tbSepW) +
		s(tbStrokeW)*int32(len(annotate.StrokeWidths)) + s(tbSepW) +
		s(tbActW)*3 + s(tbAIGap) + s(tbAIW) + s(tbPadX)
}

// computeToolbarLayout computes deterministic hitboxes and divider positions for the edit toolbar
// in window client coordinates (y in [capH, capH+tbH)).
// 창이 fullToolbarWidth보다 좁으면 [⋮] | [Undo][Redo][Clear][AI]로 접는다.
func computeToolbarLayout(width, capH, tbH, dpi int32, canUndo, canRedo, canClear bool) toolbarLayout {
	var lay toolbarLayout
	if width <= 0 || tbH <= 0 {
		return lay
	}
	s := func(px int32) int32 { return win32.ScaleDPI(px, dpi) }

	padX := s(tbPadX)
	colorW := s(tbColorW)
	strokeW := s(tbStrokeW)
	sepW := s(tbSepW)

	y0 := capH
	y1 := capH + tbH
	x := padX

	if width < fullToolbarWidth(dpi) {
		lay.collapsed = true
		menuW := s(tbStyleMenu)
		lay.items = append(lay.items, toolbarItem{
			id:      btnStyleMenu,
			rect:    win32.Rect{Left: x, Top: y0, Right: x + menuW, Bottom: y1},
			enabled: true,
		})
		x += menuW
	} else {
		// 1. Color swatches
		for i := 0; i < len(annotate.Palette); i++ {
			lay.items = append(lay.items, toolbarItem{
				id:      btnColorBase + i,
				rect:    win32.Rect{Left: x, Top: y0, Right: x + colorW, Bottom: y1},
				enabled: true,
			})
			x += colorW
		}

		// Separator 1
		lay.sep1X = x + sepW/2
		x += sepW

		// 2. Stroke thickness presets
		for i := 0; i < len(annotate.StrokeWidths); i++ {
			lay.items = append(lay.items, toolbarItem{
				id:      btnStrokeBase + i,
				rect:    win32.Rect{Left: x, Top: y0, Right: x + strokeW, Bottom: y1},
				enabled: true,
			})
			x += strokeW
		}
	}

	// 3. Action buttons (Undo, Redo, Clear, AI Chat): right-aligned when space allows
	actW := s(tbActW)
	aiW := s(tbAIW)
	aiGap := s(tbAIGap)
	actionsTotal := actW*3 + aiGap + aiW
	rightAlignedX := width - padX - actionsTotal
	minActionsX := x + sepW
	actionsX := rightAlignedX
	if actionsX < minActionsX {
		actionsX = minActionsX
	}
	if actionsX-x <= sepW*3 {
		lay.sep2X = x + (actionsX-x)/2
	}

	ax := actionsX
	lay.items = append(lay.items,
		toolbarItem{id: btnUndo, rect: win32.Rect{Left: ax, Top: y0, Right: ax + actW, Bottom: y1}, enabled: canUndo},
		toolbarItem{id: btnRedo, rect: win32.Rect{Left: ax + actW, Top: y0, Right: ax + actW*2, Bottom: y1}, enabled: canRedo},
		toolbarItem{id: btnClear, rect: win32.Rect{Left: ax + actW*2, Top: y0, Right: ax + actW*3, Bottom: y1}, enabled: canClear},
		toolbarItem{id: btnAIChat, rect: win32.Rect{Left: ax + actW*3 + aiGap, Top: y0, Right: ax + actW*3 + aiGap + aiW, Bottom: y1}, enabled: true},
	)

	return lay
}

// renderCaptionBarBGRA renders an anti-aliased 32-bit top-down BGRA caption bar background,
// top accent line, and vector Rect / Ellipse / Pin / Close buttons.
func renderCaptionBarBGRA(dst []byte, st captionStyle) {
	w := int(st.width)
	h := int(st.height)
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}

	bg := rgba{24, 24, 27, 255} // #18181B
	if !st.focused {
		bg = rgba{30, 34, 42, 255}
	}
	bottomSep := rgba{51, 65, 85, 255} // #334155
	accentTop := rgba{71, 85, 105, 255}
	if st.pinned {
		accentTop = rgba{56, 189, 248, 255} // #38BDF8 sky accent when pinned
	}

	accentRows := int(st.accentW)
	if accentRows < 1 {
		accentRows = 1
	}
	if st.pinned && accentRows < 2 {
		accentRows = 2
	}

	// Fill background
	for y := 0; y < h; y++ {
		c := bg
		if y < accentRows {
			c = accentTop
		} else if y == h-1 {
			c = bottomSep
		}
		rowOff := y * w * 4
		for x := 0; x < w; x++ {
			i := rowOff + x*4
			dst[i+0] = c.B
			dst[i+1] = c.G
			dst[i+2] = c.R
			dst[i+3] = 255
		}
	}

	lay := computeCaptionLayout(st.width, st.height, st.btnWidth, st.toolBtnW, st.sepWidth, st.canResetNum)
	if len(lay.items) == 0 {
		return
	}

	// Subtle vertical dividers between caption button groups
	divPadY := maxInt(7, h/4)
	if lay.sep1X > 0 && lay.sep1X < st.width {
		fillRectSolid(dst, w, h, int(lay.sep1X), divPadY, int(lay.sep1X)+1, h-1-divPadY, rgba{51, 65, 85, 255})
	}
	if lay.sep2X > 0 && lay.sep2X < st.width {
		fillRectSolid(dst, w, h, int(lay.sep2X), divPadY, int(lay.sep2X)+1, h-1-divPadY, rgba{51, 65, 85, 255})
	}

	cy := float64(h-1) * 0.5
	padY := maxInt(4, h/6)
	pillR := float64(maxInt(4, (h-padY*2)/4))
	dpiScale := float64(st.dpi) / 96.0
	if dpiScale <= 0 {
		dpiScale = float64(h) / 30.0
	}

	for _, item := range lay.items {
		x0 := int(item.rect.Left)
		x1 := int(item.rect.Right)
		bw := x1 - x0
		cx := float64(x0) + float64(bw)*0.5
		iconScale := math.Min(float64(h)*0.48, float64(bw)*0.44)
		padX := maxInt(3, bw/9)

		switch item.id {
		case btnResetNum:
			if st.resetFeedback {
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, rgba{22, 163, 74, 255})
				drawCheckIconAA(dst, w, h, cx, cy, dpiScale, rgba{255, 255, 255, 255})
			} else {
				hovered := item.enabled && st.hoverBtn == btnResetNum
				pressed := item.enabled && st.pressedBtn == btnResetNum
				if hovered || pressed {
					pillCol := rgba{51, 65, 85, 255}
					if pressed {
						pillCol = rgba{71, 85, 105, 255}
					}
					fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, pillCol)
				}
				glyphCol := rgba{148, 163, 184, 255}
				if !item.enabled {
					glyphCol = rgba{74, 86, 106, 255}
				} else if hovered || pressed {
					glyphCol = rgba{241, 245, 249, 255}
				}
				drawResetOneIconAA(dst, w, h, cx, cy, dpiScale, glyphCol)
			}

		case btnRect, btnEllipse, btnArrow:
			isActive := (item.id == btnRect && st.activeTool == annotate.ToolRect) ||
				(item.id == btnEllipse && st.activeTool == annotate.ToolEllipse) ||
				(item.id == btnArrow && st.activeTool == annotate.ToolArrow)
			if isActive {
				pillCol := rgba{37, 99, 235, 255} // #2563EB blue-600
				if st.pressedBtn == item.id {
					pillCol = rgba{29, 78, 216, 255}
				} else if st.hoverBtn == item.id {
					pillCol = rgba{59, 130, 246, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, pillCol)
			} else if st.hoverBtn == item.id || st.pressedBtn == item.id {
				pillCol := rgba{51, 65, 85, 255}
				if st.pressedBtn == item.id {
					pillCol = rgba{71, 85, 105, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, pillCol)
			}

			glyphCol := rgba{148, 163, 184, 255}
			if isActive {
				glyphCol = rgba{255, 255, 255, 255}
			} else if st.hoverBtn == item.id || st.pressedBtn == item.id {
				glyphCol = rgba{241, 245, 249, 255}
			}
			stroke := math.Max(1.4, iconScale*0.12)
			clip := image.Rect(x0, 0, x1, h)
			switch item.id {
			case btnRect:
				hw := math.Max(4.5, iconScale*0.44)
				hh := math.Max(3.5, iconScale*0.34)
				bgraCanvas(dst, w, h).RectOutline(clip, cx-hw, cy-hh, cx+hw, cy+hh, stroke, color.NRGBA(glyphCol))
			case btnEllipse:
				rx := math.Max(4.2, iconScale*0.41)
				ry := math.Max(4.0, iconScale*0.39)
				bgraCanvas(dst, w, h).EllipseOutline(clip, cx-rx, cy-ry, cx+rx, cy+ry, stroke, color.NRGBA(glyphCol))
			case btnArrow:
				drawArrowIconAA(dst, w, h, cx, cy, dpiScale, glyphCol)
			}

		case btnCopy:
			if st.copyFailed {
				// 실패는 색만으로 알리지 않도록 성공의 체크 대신 X 모양을 쓴다.
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, rgba{220, 38, 38, 255})
				drawCrossAA(dst, w, h, cx, cy, math.Max(3.5, iconScale*0.34), math.Max(1.6, iconScale*0.125), rgba{255, 255, 255, 255})
			} else if st.copiedFeedback {
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, rgba{22, 163, 74, 255})
				drawCheckIconAA(dst, w, h, cx, cy, dpiScale, rgba{255, 255, 255, 255})
			} else {
				hovered := st.hoverBtn == btnCopy
				pressed := st.pressedBtn == btnCopy
				if hovered || pressed {
					pillCol := rgba{51, 65, 85, 255}
					if pressed {
						pillCol = rgba{71, 85, 105, 255}
					}
					fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, pillCol)
				}
				glyphCol := rgba{148, 163, 184, 255}
				if hovered || pressed {
					glyphCol = rgba{241, 245, 249, 255}
				}
				drawCopyIconAA(dst, w, h, cx, cy, dpiScale, glyphCol)
			}

		case btnPin:
			if st.pinned {
				pillCol := rgba{37, 99, 235, 255}
				if st.pressedBtn == btnPin {
					pillCol = rgba{29, 78, 216, 255}
				} else if st.hoverBtn == btnPin {
					pillCol = rgba{59, 130, 246, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, pillCol)
			} else if st.hoverBtn == btnPin || st.pressedBtn == btnPin {
				pillCol := rgba{51, 65, 85, 255}
				if st.pressedBtn == btnPin {
					pillCol = rgba{71, 85, 105, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+padX), float64(padY), float64(x1-padX), float64(h-1-padY), pillR, pillCol)
			}

			pinColor := rgba{148, 163, 184, 255}
			if st.pinned {
				pinColor = rgba{255, 255, 255, 255}
			} else if st.hoverBtn == btnPin {
				pinColor = rgba{241, 245, 249, 255}
			}
			// 고정되면 똑바로 선 채운 압정, 아니면 45도 기운 윤곽선 압정이다.
			angle := 0.0
			if !st.pinned {
				angle = math.Pi / 4.0
			}
			pinG, pinStroke := glyph.PushpinMetrics(dpiScale)
			drawPushpinAA(dst, w, h, cx, cy, pinG, pinStroke, angle, st.pinned, pinColor)

		case btnClose:
			if st.hoverBtn == btnClose || st.pressedBtn == btnClose {
				c := rgba{225, 29, 72, 255} // #E11D48 rose-600
				if st.pressedBtn == btnClose {
					c = rgba{190, 18, 60, 255} // #BE123C rose-700
				}
				fillRectSolid(dst, w, h, x0, 0, x1, h-1, c)
			}
			crossHalf := math.Max(3.5, iconScale*0.34)
			stroke := math.Max(1.35, iconScale*0.105)
			closeColor := rgba{203, 213, 225, 255}
			if st.hoverBtn == btnClose || st.pressedBtn == btnClose {
				closeColor = rgba{255, 255, 255, 255}
			}
			drawCrossAA(dst, w, h, cx, cy, crossHalf, stroke, closeColor)
		}
	}
}

// renderToolbarBGRA renders the sleek dark annotation options bar directly into the
// backbuffer rows [capH, capH+height).
func renderToolbarBGRA(dst []byte, st toolbarStyle) {
	w := int(st.width)
	h := int(st.height)
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}

	bg := rgba{28, 32, 41, 255}        // #1C2029
	bottomSep := rgba{51, 65, 85, 255} // #334155
	for y := 0; y < h; y++ {
		c := bg
		if y == h-1 {
			c = bottomSep
		}
		rowOff := y * w * 4
		for x := 0; x < w; x++ {
			i := rowOff + x*4
			dst[i+0] = c.B
			dst[i+1] = c.G
			dst[i+2] = c.R
			dst[i+3] = 255
		}
	}

	lay := computeToolbarLayout(st.width, st.capH, st.height, st.dpi, st.canUndo, st.canRedo, st.canClear)
	divPadY := maxInt(6, h/5)
	divCol := rgba{51, 65, 85, 255}
	if lay.sep1X > 0 && lay.sep1X < st.width {
		fillRectSolid(dst, w, h, int(lay.sep1X), divPadY, int(lay.sep1X)+1, h-1-divPadY, divCol)
	}
	if lay.sep2X > 0 && lay.sep2X < st.width {
		fillRectSolid(dst, w, h, int(lay.sep2X), divPadY, int(lay.sep2X)+1, h-1-divPadY, divCol)
	}

	cy := float64(h-1) * 0.5
	padY := maxInt(4, h/7)
	pillR := float64(maxInt(4, (h-padY*2)/4))
	scale := float64(st.dpi) / 96.0
	if scale <= 0 {
		scale = 1.0
	}

	for _, item := range lay.items {
		x0 := int(item.rect.Left)
		x1 := int(item.rect.Right)
		if x1 > w {
			continue
		}
		bw := x1 - x0
		cx := float64(x0) + float64(bw)*0.5
		hovered := item.enabled && st.hoverBtn == item.id
		pressed := item.enabled && st.pressedBtn == item.id

		// Color swatch buttons
		if item.id >= btnColorBase && item.id < btnColorBase+len(annotate.Palette) {
			idx := item.id - btnColorBase
			selected := idx == st.colorIdx
			if hovered || pressed {
				bgPill := rgba{45, 55, 72, 255}
				if pressed {
					bgPill = rgba{64, 76, 98, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+1), float64(padY), float64(x1-1), float64(h-1-padY), pillR, bgPill)
			}
			dotR := 5.4 * scale
			if selected {
				ringR := 8.1 * scale
				drawRingAA(dst, w, h, cx, cy, ringR, 1.5*scale, rgba{241, 245, 249, 255})
				dotR = 5.0 * scale
			}
			fillCircleAA(dst, w, h, cx, cy, dotR, rgba(annotate.Palette[idx]))
			continue
		}

		// Stroke width buttons
		if item.id >= btnStrokeBase && item.id < btnStrokeBase+len(annotate.StrokeWidths) {
			idx := item.id - btnStrokeBase
			selected := idx == st.strokeIdx
			if selected {
				pillCol := rgba{37, 99, 235, 255}
				if pressed {
					pillCol = rgba{29, 78, 216, 255}
				} else if hovered {
					pillCol = rgba{59, 130, 246, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+2), float64(padY), float64(x1-2), float64(h-1-padY), pillR, pillCol)
			} else if hovered || pressed {
				pillCol := rgba{51, 65, 85, 255}
				if pressed {
					pillCol = rgba{71, 85, 105, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+2), float64(padY), float64(x1-2), float64(h-1-padY), pillR, pillCol)
			}
			dotRadii := [3]float64{2.1, 3.3, 4.7}
			dotCol := rgba{203, 213, 225, 255}
			if selected {
				dotCol = rgba{255, 255, 255, 255}
			} else if hovered {
				dotCol = rgba{241, 245, 249, 255}
			}
			fillCircleAA(dst, w, h, cx, cy, dotRadii[idx]*scale, dotCol)
			continue
		}

		// 접힌 툴바의 ⋮ 버튼: 지금 색상 점과 세로 점 세 개
		if item.id == btnStyleMenu {
			if st.menuOpen || hovered || pressed {
				pillCol := rgba{51, 65, 85, 255}
				if pressed || st.menuOpen {
					pillCol = rgba{71, 85, 105, 255}
				}
				fillRoundRectAA(dst, w, h, float64(x0+2), float64(padY), float64(x1-2), float64(h-1-padY), pillR, pillCol)
			}
			colorIdx := st.colorIdx
			if colorIdx < 0 || colorIdx >= len(annotate.Palette) {
				colorIdx = 0
			}
			fillCircleAA(dst, w, h, cx-5.5*scale, cy, 5.0*scale, rgba(annotate.Palette[colorIdx]))
			kebabCol := rgba{203, 213, 225, 255}
			if st.menuOpen || hovered || pressed {
				kebabCol = rgba{255, 255, 255, 255}
			}
			drawKebabAA(dst, w, h, cx+7.0*scale, cy, scale, kebabCol)
			continue
		}

		// Action buttons (Undo, Redo, Clear, AI Chat)
		if item.id == btnAIChat {
			pillCol := rgba{37, 99, 235, 255} // #2563EB accent CTA
			if pressed {
				pillCol = rgba{29, 78, 216, 255}
			} else if hovered {
				pillCol = rgba{59, 130, 246, 255}
			}
			fillRoundRectAA(dst, w, h, float64(x0+1), float64(padY), float64(x1-1), float64(h-1-padY), pillR, pillCol)
			drawAIIconAA(dst, w, h, cx, cy, scale, rgba{255, 255, 255, 255})
			continue
		}

		if hovered || pressed {
			pillCol := rgba{51, 65, 85, 255}
			if pressed {
				pillCol = rgba{71, 85, 105, 255}
			}
			fillRoundRectAA(dst, w, h, float64(x0+2), float64(padY), float64(x1-2), float64(h-1-padY), pillR, pillCol)
		}

		glyphCol := rgba{203, 213, 225, 255}
		if !item.enabled {
			glyphCol = rgba{82, 96, 117, 255}
		} else if hovered || pressed {
			glyphCol = rgba{255, 255, 255, 255}
		}

		switch item.id {
		case btnUndo:
			drawUndoIconAA(dst, w, h, cx, cy, scale, false, glyphCol)
		case btnRedo:
			drawUndoIconAA(dst, w, h, cx, cy, scale, true, glyphCol)
		case btnClear:
			drawTrashIconAA(dst, w, h, cx, cy, scale, glyphCol)
		}
	}
}

// drawKebabAA는 세로로 놓인 점 세 개(⋮)를 그린다.
func drawKebabAA(dst []byte, w, h int, cx, cy, scale float64, c rgba) {
	for i := -1; i <= 1; i++ {
		fillCircleAA(dst, w, h, cx, cy+float64(i)*4.6*scale, 1.45*scale, c)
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
			dst[i+0] = c.B
			dst[i+1] = c.G
			dst[i+2] = c.R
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
	dst[i+0] = uint8(float64(c.B)*alpha + float64(dst[i+0])*inv + 0.5)
	dst[i+1] = uint8(float64(c.G)*alpha + float64(dst[i+1])*inv + 0.5)
	dst[i+2] = uint8(float64(c.R)*alpha + float64(dst[i+2])*inv + 0.5)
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

func drawRingAA(dst []byte, w, h int, cx, cy, r, thickness float64, c rgba) {
	hs := thickness * 0.5
	pad := hs + 1.5
	minX := maxInt(0, int(math.Floor(cx-r-pad)))
	maxX := minInt(w-1, int(math.Ceil(cx+r+pad)))
	minY := maxInt(0, int(math.Floor(cy-r-pad)))
	maxY := minInt(h-1, int(math.Ceil(cy+r+pad)))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5 - cx
			d := math.Abs(math.Hypot(px, py)-r) - hs
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

func drawSegmentAA(dst []byte, w, h int, ax, ay, bx, by, thickness float64, c rgba) {
	r := thickness * 0.5
	minX := maxInt(0, int(math.Floor(math.Min(ax, bx)-r-1.5)))
	maxX := minInt(w-1, int(math.Ceil(math.Max(ax, bx)+r+1.5)))
	minY := maxInt(0, int(math.Floor(math.Min(ay, by)-r-1.5)))
	maxY := minInt(h-1, int(math.Ceil(math.Max(ay, by)+r+1.5)))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			d := distSegment(px, py, ax, ay, bx, by) - r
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

// drawUndoIconAA draws a crisp curved undo (mirror=false) or redo (mirror=true) arrow.
func drawUndoIconAA(dst []byte, w, h int, cx, cy, s float64, mirror bool, c rgba) {
	dir := 1.0
	if mirror {
		dir = -1.0
	}
	st := math.Max(1.4, 1.45*s)
	r := st * 0.5
	bound := int(math.Ceil(9.0 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)

	// Coordinates in unmirrored undo space:
	// Arrowhead tip at (-4.8, -1.6), top bar to (+1.6, -1.6), right semicircle centered at (+1.6, +1.5) radius 3.1,
	// bottom bar back to (-1.8, +4.6).
	tipX, tipY := -4.8*s, -1.6*s
	barRightX := 1.5 * s
	arcCy := 1.5 * s
	arcR := 3.1 * s
	botLeftX, botY := -1.8*s, arcCy+arcR
	headDx, headDy := 2.6*s, 2.5*s

	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := (float64(x) + 0.5 - cx) * dir
			d := 1e9
			// Top horizontal segment
			d = math.Min(d, distSegment(lx, ly, tipX, tipY, barRightX, tipY))
			// Arrowhead wings
			d = math.Min(d, distSegment(lx, ly, tipX, tipY, tipX+headDx, tipY-headDy))
			d = math.Min(d, distSegment(lx, ly, tipX, tipY, tipX+headDx, tipY+headDy))
			// Bottom horizontal tail
			d = math.Min(d, distSegment(lx, ly, botLeftX, botY, barRightX, botY))
			// Right semicircle (lx >= barRightX)
			if lx >= barRightX {
				dArc := math.Abs(math.Hypot(lx-barRightX, ly-arcCy) - arcR)
				d = math.Min(d, dArc)
			}
			cov := clamp01(0.5 - (d - r))
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawTrashIconAA draws a clean trash-can vector glyph for Clear All.
func drawTrashIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.3, 1.35*s)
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
			d := 1e9
			// Handle on lid
			d = math.Min(d, distSegment(lx, ly, -1.6*s, -5.2*s, 1.6*s, -5.2*s))
			d = math.Min(d, distSegment(lx, ly, -1.6*s, -5.2*s, -1.6*s, -3.5*s))
			d = math.Min(d, distSegment(lx, ly, 1.6*s, -5.2*s, 1.6*s, -3.5*s))
			// Lid rim
			d = math.Min(d, distSegment(lx, ly, -5.0*s, -3.5*s, 5.0*s, -3.5*s))
			// Can body (slightly tapered)
			d = math.Min(d, distSegment(lx, ly, -3.8*s, -3.3*s, -3.2*s, 5.0*s))
			d = math.Min(d, distSegment(lx, ly, 3.8*s, -3.3*s, 3.2*s, 5.0*s))
			d = math.Min(d, distSegment(lx, ly, -3.2*s, 5.0*s, 3.2*s, 5.0*s))
			// Inner vertical ribs
			d = math.Min(d, distSegment(lx, ly, -1.2*s, -1.2*s, -1.0*s, 3.0*s))
			d = math.Min(d, distSegment(lx, ly, 1.2*s, -1.2*s, 1.0*s, 3.0*s))

			cov := clamp01(0.5 - (d - r))
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawCopyIconAA draws two crisp overlapping document rectangles for Copy to Clipboard.
func drawCopyIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.3, 1.35*s)
	r := st * 0.5
	bound := int(math.Ceil(9.0 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)

	// Front sheet: [-1.4, -2.0] to [+4.6, +5.2]
	// Back sheet (L-shape peeking top-left): [-4.6, -5.2] to [+1.6, +2.0]
	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d := 1e9
			// Front rectangle
			d = math.Min(d, distSegment(lx, ly, -1.4*s, -2.0*s, 4.6*s, -2.0*s))
			d = math.Min(d, distSegment(lx, ly, 4.6*s, -2.0*s, 4.6*s, 5.0*s))
			d = math.Min(d, distSegment(lx, ly, 4.6*s, 5.0*s, -1.4*s, 5.0*s))
			d = math.Min(d, distSegment(lx, ly, -1.4*s, 5.0*s, -1.4*s, -2.0*s))
			// Back sheet top and left peeking edges
			d = math.Min(d, distSegment(lx, ly, -4.6*s, -5.0*s, 1.6*s, -5.0*s))
			d = math.Min(d, distSegment(lx, ly, -4.6*s, -5.0*s, -4.6*s, 2.0*s))
			d = math.Min(d, distSegment(lx, ly, -4.6*s, 2.0*s, -3.2*s, 2.0*s))
			d = math.Min(d, distSegment(lx, ly, 1.6*s, -5.0*s, 1.6*s, -3.6*s))

			cov := clamp01(0.5 - (d - r))
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawAIIconAA는 AI Chat 버튼 아이콘을 그린다. 꼬리가 왼쪽 아래로 난 말풍선 윤곽선 안에 네 갈래 반짝임을
// 넣어, 대화창과 AI를 함께 나타낸다. s는 DPI 배율이다.
func drawAIIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.3, 1.35*s)
	// 말풍선 몸통: (-7.6, -6.6)~(7.6, 4.0), 모서리 반지름 3.2(96 DPI 픽셀)
	bx0, by0, bx1, by1, br := -7.6*s, -6.6*s, 7.6*s, 4.0*s, 3.2*s
	inRound := func(x, y, x0, y0, x1, y1, r float64) bool {
		if x < x0 || x > x1 || y < y0 || y > y1 {
			return false
		}
		qx := math.Max(x0+r, math.Min(x, x1-r))
		qy := math.Max(y0+r, math.Min(y, y1-r))
		return (x-qx)*(x-qx)+(y-qy)*(y-qy) <= r*r
	}
	sparkR := 3.6 * s
	inside := func(x, y float64) bool {
		if inRound(x, y, bx0, by0, bx1, by1, br) && !inRound(x, y, bx0+st, by0+st, bx1-st, by1-st, math.Max(0.1, br-st)) {
			return true
		}
		// 말풍선 꼬리
		if distSegment(x, y, -4.2*s, by1, -5.4*s, 7.4*s) <= st*0.5 || distSegment(x, y, -5.4*s, 7.4*s, -0.6*s, by1) <= st*0.5 {
			return true
		}
		// 네 갈래 반짝임(애스트로이드)
		ax, ay := math.Abs(x)/sparkR, math.Abs(y+1.3*s)/sparkR
		return ax <= 1 && ay <= 1 && math.Pow(ax, 2.0/3)+math.Pow(ay, 2.0/3) <= 1
	}
	bound := int(math.Ceil(10.0 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)
	const sub = 4
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			hits := 0
			for sy := 0; sy < sub; sy++ {
				for sx := 0; sx < sub; sx++ {
					if inside(float64(x)+(float64(sx)+0.5)/sub-cx, float64(y)+(float64(sy)+0.5)/sub-cy) {
						hits++
					}
				}
			}
			if hits > 0 {
				blendPixel(dst, w, h, x, y, c, float64(hits)/(sub*sub))
			}
		}
	}
}

// drawArrowIconAA draws a crisp diagonal north-east arrow (↗) glyph for the Arrow tool button.
func drawArrowIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	st := math.Max(1.4, 1.5*s)
	r := st * 0.5
	bound := int(math.Ceil(9.0 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)

	tailX, tailY := -4.3*s, 4.3*s
	tipX, tipY := 4.3*s, -4.3*s
	wing1X, wing1Y := -0.4*s, -4.3*s
	wing2X, wing2Y := 4.3*s, 0.4*s

	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx
			d := distSegment(lx, ly, tailX, tailY, tipX, tipY)
			d = math.Min(d, distSegment(lx, ly, tipX, tipY, wing1X, wing1Y))
			d = math.Min(d, distSegment(lx, ly, tipX, tipY, wing2X, wing2Y))
			cov := clamp01(0.5 - (d - r))
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawCheckIconAA draws a crisp checkmark shown briefly after copying to clipboard or resetting numbering.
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

// drawResetOneIconAA draws a crisp clockwise circular reset arrow with a centered "1" inside,
// representing resetting capture numbering back to #1.
func drawResetOneIconAA(dst []byte, w, h int, cx, cy, s float64, c rgba) {
	arcR := 5.7 * s
	arcHalf := math.Max(1.25, 1.3*s) * 0.5
	numHalf := math.Max(1.15, 1.2*s) * 0.5
	bound := int(math.Ceil(9.5 * s))
	minX := maxInt(0, int(cx)-bound)
	maxX := minInt(w-1, int(cx)+bound)
	minY := maxInt(0, int(cy)-bound)
	maxY := minInt(h-1, int(cy)+bound)

	// Open gap on upper-right between endAng (-0.82 rad) and startAng (+0.20 rad).
	const endAng = -0.82
	const startAng = 0.20
	tipX := arcR * math.Cos(endAng)
	tipY := arcR * math.Sin(endAng)
	startX := arcR * math.Cos(startAng)
	startY := arcR * math.Sin(startAng)

	// Clockwise arrowhead at tip pointing slightly down-right.
	wingLen := 2.7 * s
	w1X := tipX - 0.96*wingLen
	w1Y := tipY - 0.28*wingLen
	w2X := tipX - 0.14*wingLen
	w2Y := tipY - 0.99*wingLen

	for y := minY; y <= maxY; y++ {
		ly := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			lx := float64(x) + 0.5 - cx

			// Distance to circular arc (with rounded endpoint caps)
			ang := math.Atan2(ly, lx)
			var dArc float64
			if ang > endAng && ang < startAng {
				dArc = math.Min(math.Hypot(lx-tipX, ly-tipY), math.Hypot(lx-startX, ly-startY))
			} else {
				dArc = math.Abs(math.Hypot(lx, ly) - arcR)
			}
			// Arrowhead wings
			dArc = math.Min(dArc, distSegment(lx, ly, tipX, tipY, w1X, w1Y))
			dArc = math.Min(dArc, distSegment(lx, ly, tipX, tipY, w2X, w2Y))

			// Centered numeral "1"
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
	projX := ax + t*dx
	projY := ay + t*dy
	return math.Hypot(px-projX, py-projY)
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
