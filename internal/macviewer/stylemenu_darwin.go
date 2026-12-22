package macviewer

/*
#include <stdlib.h>
#include "window_darwin.h"
*/
import "C"

import (
	"math"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
)

// 좁은 캡처 창에서 도구 막대의 ⋮ 버튼이 여는 세로 메뉴다. 색 다섯과 두께 셋을 세로로 늘어놓고, 캡션 막대에 자리가
// 없어 뺀 그리기 도구도 맨 위에 넣는다. 메뉴는 키 창이 되지 않는 자식 창이라 캡처 창이 계속 키 창으로 남는다. 여러
// 항목을 연달아 고를 수 있게 골라도 열어 두고, 캡처 창을 누르거나 옮기거나 크기를 바꾸거나 캡처 창이 포커스를 잃거나
// Esc를 누르면 닫는다.

// ⋮ 메뉴의 치수(포인트).
const (
	menuWidth      = 36.0
	menuPadY       = 4.0  // 위아래 여백
	menuItemHeight = 28.0 // 항목 높이
	menuSepHeight  = 9.0  // 구분선이 차지하는 높이
	menuGap        = 2.0  // ⋮ 버튼과 메뉴 사이 간격
	menuTipGapX    = 6.0  // 메뉴 오른쪽 가장자리와 툴팁 사이 간격
	menuTipOffsetY = 4.0  // 항목 위쪽에서 툴팁까지의 거리
)

type styleMenuLayout struct {
	height float64
	items  []buttonItem
	sepYs  []float64
}

// computeStyleMenuLayout은 메뉴 항목을 위에서 아래로 놓는다. withTools가 참이면 맨 위에 그리기 도구 셋과 구분선을
// 둔다. 좌표는 메뉴 왼쪽 위 기준이다.
func computeStyleMenuLayout(withTools bool) styleMenuLayout {
	var lay styleMenuLayout
	y := menuPadY
	place := func(id int) {
		r := rect{Left: 0, Top: y, Right: menuWidth, Bottom: y + menuItemHeight}
		lay.items = append(lay.items, buttonItem{id: id, r: r, enabled: true})
		y += menuItemHeight
	}
	separator := func() {
		lay.sepYs = append(lay.sepYs, y+math.Floor(menuSepHeight/2))
		y += menuSepHeight
	}
	if withTools {
		place(btnRect)
		place(btnEllipse)
		place(btnArrow)
		separator()
	}
	for i := range annotate.Palette {
		place(btnColorBase + i)
	}
	separator()
	for i := range annotate.StrokeWidths {
		place(btnStrokeBase + i)
	}
	lay.height = y + menuPadY
	return lay
}

// placeStyleMenu는 높이가 height인 메뉴를 ⋮ 버튼 anchor 아래에 놓는다. 화면(work) 아래로 넘치면 버튼 위에, 위에도
// 자리가 없으면 버튼을 가리지 않도록 오른쪽 옆에, 오른쪽이 모자라면 왼쪽 옆에 놓는다. 좌표는 Quartz 전역 좌표다.
func placeStyleMenu(anchor rect, height float64, work rect) rect {
	x, y := anchor.Left, anchor.Bottom+menuGap
	if work.width() > 0 && work.height() > 0 {
		if y+height > work.Bottom {
			if above := anchor.Top - menuGap - height; above >= work.Top {
				y = above
			} else {
				x = anchor.Right + menuGap
				if x+menuWidth > work.Right {
					x = anchor.Left - menuGap - menuWidth
				}
				y = math.Max(work.Bottom-height, work.Top)
			}
		}
		x = math.Max(math.Min(x, work.Right-menuWidth), work.Left)
	}
	return rect{Left: x, Top: y, Right: x + menuWidth, Bottom: y + height}
}

// styleMenuStyle은 ⋮ 메뉴를 그릴 때의 창 상태다.
type styleMenuStyle struct {
	scale      float64 // 포인트당 픽셀 수
	activeTool annotate.Tool
	colorIdx   int
	strokeIdx  int
	hoverBtn   int
}

// renderStyleMenu는 메뉴 전체를 pw×ph 픽셀의 RGBA 버퍼(위 줄부터, 알파 255)에 그린다.
func renderStyleMenu(dst []byte, pw, ph int, lay styleMenuLayout, st styleMenuStyle) {
	w, h := pw, ph
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	scale := st.scale
	if scale <= 0 {
		scale = 1
	}
	px := func(v float64) int { return int(math.Round(v * scale)) }
	line := maxInt(1, px(1))

	fillRectSolid(dst, w, h, 0, 0, w, h, colorCaptionSep) // 테두리
	fillRectSolid(dst, w, h, line, line, w-line, h-line, colorToolbar)

	inset := maxInt(5, w/6)
	for _, sy := range lay.sepYs {
		fillRectSolid(dst, w, h, inset, px(sy), w-inset, px(sy)+line, colorCaptionSep)
	}

	padX := maxInt(3, w/9)
	padY := maxInt(2, px(3))
	for _, it := range lay.items {
		x0, y0, x1, y1 := px(it.r.Left), px(it.r.Top), px(it.r.Right), px(it.r.Bottom)
		cx, cy := float64(x0+x1)*0.5, float64(y0+y1)*0.5
		pillR := float64(maxInt(4, (y1-y0-padY*2)/4))
		hovered := st.hoverBtn == it.id
		pill := func(c rgba) {
			fillRoundRectAA(dst, w, h, float64(x0+padX), float64(y0+padY), float64(x1-padX), float64(y1-padY), pillR, c)
		}

		switch {
		case isColorButton(it.id):
			if hovered {
				pill(colorSwatchPillHover)
			}
			idx := it.id - btnColorBase
			drawColorDot(dst, w, h, cx, cy, scale, idx, idx == st.colorIdx)
		case isStrokeButton(it.id):
			idx := it.id - btnStrokeBase
			selected := idx == st.strokeIdx
			if c, ok := selectablePill(selected, hovered, false); ok {
				pill(c)
			}
			drawStrokeDot(dst, w, h, cx, cy, scale, idx, selected, hovered)
		default:
			tool := toolForButton(it.id)
			selected := tool == st.activeTool
			if c, ok := selectablePill(selected, hovered, false); ok {
				pill(c)
			}
			c := colorGlyph
			if selected {
				c = colorWhite
			} else if hovered {
				c = colorGlyphHover
			}
			iconSize := math.Min(float64(y1-y0)*0.48, float64(x1-x0)*0.44)
			drawToolIcon(dst, w, h, cx, cy, iconSize, scale, tool, c)
		}
	}
}

// toggleStyleMenu는 ⋮ 버튼이 부른다. 메뉴가 열려 있으면 닫고, 닫혀 있으면 버튼 아래에 연다.
func (w *window) toggleStyleMenu() {
	if w.menuOpen {
		w.closeStyleMenu()
		return
	}
	fr := w.frame()
	var anchor rect
	for _, it := range w.toolbarLayout(fr.width()).items {
		if it.id == btnStyleMenu {
			anchor = rect{Left: fr.Left + it.r.Left, Top: fr.Top + it.r.Top, Right: fr.Left + it.r.Right, Bottom: fr.Top + it.r.Bottom}
		}
	}
	if anchor == (rect{}) {
		return
	}
	w.menuTools = !computeCaptionLayout(fr.width(), w.canReset()).hasTools
	w.menuHover = btnNone
	w.menuRect = placeStyleMenu(anchor, computeStyleMenuLayout(w.menuTools).height, visibleFrameFor(anchor))
	w.menuOpen = C.mvOpenMenu(C.uintptr_t(w.handle), toMVRect(w.menuRect)) == 1
	w.invalidate()
}

func (w *window) closeStyleMenu() {
	if !w.menuOpen {
		return
	}
	w.menuOpen = false
	w.menuHover = btnNone
	w.hideTooltipWindow()
	C.mvCloseMenu(C.uintptr_t(w.handle))
	w.invalidate()
}

func (w *window) setMenuHover(it buttonItem) {
	if it.id == w.menuHover {
		return
	}
	w.menuHover = it.id
	C.mvInvalidateMenu(C.uintptr_t(w.handle))
	if it.id == btnNone {
		w.hideTooltipWindow()
		return
	}
	// 툴팁은 메뉴 오른쪽에 띄워 다른 항목을 가리지 않게 한다. 툴팁의 자리는 캡처 창 기준 좌표로 넘긴다.
	fr := w.frame()
	w.showTooltipAt(tooltipText(it.id, w.pinned, w.canReset(), w.copyFailed),
		w.menuRect.Right-fr.Left+menuTipGapX, w.menuRect.Top-fr.Top+it.r.Top+menuTipOffsetY)
}

//export macviewerGoRenderMenu
func macviewerGoRenderMenu(h C.uintptr_t, buf *C.uint8_t, pw, ph C.int, scale C.double) {
	w := lookup(h)
	if w == nil || buf == nil || pw <= 0 || ph <= 0 {
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(pw)*int(ph)*4)
	renderStyleMenu(dst, int(pw), int(ph), computeStyleMenuLayout(w.menuTools), styleMenuStyle{
		scale:      float64(scale),
		activeTool: w.activeTool,
		colorIdx:   w.colorIdx,
		strokeIdx:  w.strokeIdx,
		hoverBtn:   w.menuHover,
	})
}

//export macviewerGoMenuMouseDown
func macviewerGoMenuMouseDown(h C.uintptr_t, x, y C.double) {
	w := lookup(h)
	if w == nil || !w.menuOpen {
		return
	}
	if it, ok := itemAt(computeStyleMenuLayout(w.menuTools).items, float64(x), float64(y)); ok {
		w.executeButton(it.id)
	}
}

//export macviewerGoMenuMouseMoved
func macviewerGoMenuMouseMoved(h C.uintptr_t, x, y C.double) {
	w := lookup(h)
	if w == nil || !w.menuOpen {
		return
	}
	setCursor(edgeNone)
	it, _ := itemAt(computeStyleMenuLayout(w.menuTools).items, float64(x), float64(y))
	w.setMenuHover(it)
}

//export macviewerGoMenuMouseExited
func macviewerGoMenuMouseExited(h C.uintptr_t) {
	if w := lookup(h); w != nil && w.menuOpen {
		w.setMenuHover(buttonItem{})
	}
}
