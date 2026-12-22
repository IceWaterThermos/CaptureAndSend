//go:build windows

package viewer

import (
	"image"
	"image/color"
	"math"
	"sync"
	"syscall"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 좁은 캡처 창에서 툴바의 ⋮ 버튼이 여는 세로 팝업이다. 색상 5개와 두께 3개를 세로로 늘어놓고,
// 캡션 막대에 자리가 없어 빠진 그리기 도구(Rect/Ellipse/Arrow)도 맨 위에 넣는다.
// 팝업은 활성화되지 않는(WS_EX_NOACTIVATE) 소유 창이라 캡처 창이 계속 앞 창으로 남는다.
// 고른 항목은 캡처 창의 executeButton으로 처리하며, 여러 항목을 연달아 고를 수 있게 팝업은
// 열어 둔다. 캡처 창 안을 누르거나, 캡처 창이 비활성화되거나, 움직이거나, Esc를 누르면 닫힌다.

const (
	stylePopupClassName = "CaptureAgentViewerStylePopup"

	wmMouseActivate = 0x0021
	wmNcLButtonDown = 0x00A1
	maNoActivate    = 3

	// 팝업 치수(96 DPI 기준).
	popupWidth = 36
	popupPadY  = 4
	popupItemH = 28
	popupSepH  = 9
)

var (
	stylePopupClassOnce sync.Once
	stylePopupClassErr  error

	popupRegistryMu sync.Mutex
	popupRegistry   = map[uintptr]*Window{}
)

type popupItem struct {
	id   int
	rect win32.Rect
}

type stylePopupLayout struct {
	width, height int32
	items         []popupItem
	sepYs         []int32 // 구분선 y(클라이언트 좌표)
}

// computeStylePopupLayout은 팝업 항목을 위에서 아래로 배치한다.
// includeTools가 true면 맨 위에 그리기 도구 세 개와 구분선을 둔다.
func computeStylePopupLayout(dpi int32, includeTools bool) stylePopupLayout {
	s := func(px int32) int32 { return win32.ScaleDPI(px, dpi) }
	lay := stylePopupLayout{width: s(popupWidth)}
	itemH := s(popupItemH)
	sepH := s(popupSepH)
	y := s(popupPadY)
	add := func(id int) {
		lay.items = append(lay.items, popupItem{id: id, rect: win32.Rect{Left: 0, Top: y, Right: lay.width, Bottom: y + itemH}})
		y += itemH
	}
	sep := func() {
		lay.sepYs = append(lay.sepYs, y+sepH/2)
		y += sepH
	}
	if includeTools {
		add(btnRect)
		add(btnEllipse)
		add(btnArrow)
		sep()
	}
	for i := range annotate.Palette {
		add(btnColorBase + i)
	}
	sep()
	for i := range annotate.StrokeWidths {
		add(btnStrokeBase + i)
	}
	lay.height = y + s(popupPadY)
	return lay
}

func (lay stylePopupLayout) itemAt(x, y int32) (popupItem, bool) {
	for _, it := range lay.items {
		if x >= it.rect.Left && x < it.rect.Right && y >= it.rect.Top && y < it.rect.Bottom {
			return it, true
		}
	}
	return popupItem{}, false
}

type stylePopupStyle struct {
	dpi        int32
	activeTool annotate.Tool
	colorIdx   int
	strokeIdx  int
	hoverID    int
}

// renderStylePopupBGRA는 팝업 전체를 top-down BGRA 버퍼에 그린다.
func renderStylePopupBGRA(dst []byte, lay stylePopupLayout, st stylePopupStyle) {
	w := int(lay.width)
	h := int(lay.height)
	if w <= 0 || h <= 0 || len(dst) < w*h*4 {
		return
	}
	scale := float64(st.dpi) / 96.0
	if scale <= 0 {
		scale = 1
	}

	fillRectSolid(dst, w, h, 0, 0, w, h, rgba{28, 32, 41, 255}) // #1C2029, 툴바와 같은 바탕
	border := rgba{51, 65, 85, 255}                             // #334155
	fillRectSolid(dst, w, h, 0, 0, w, 1, border)
	fillRectSolid(dst, w, h, 0, h-1, w, h, border)
	fillRectSolid(dst, w, h, 0, 0, 1, h, border)
	fillRectSolid(dst, w, h, w-1, 0, w, h, border)

	inset := maxInt(5, w/6)
	for _, sy := range lay.sepYs {
		fillRectSolid(dst, w, h, inset, int(sy), w-inset, int(sy)+1, border)
	}

	padX := maxInt(3, w/9)
	padY := maxInt(2, int(3*scale))
	for _, it := range lay.items {
		x0, y0, x1, y1 := int(it.rect.Left), int(it.rect.Top), int(it.rect.Right), int(it.rect.Bottom)
		cx := float64(x0+x1) * 0.5
		cy := float64(y0+y1-1) * 0.5
		pillR := float64(maxInt(4, (y1-y0-padY*2)/4))
		hovered := st.hoverID == it.id
		pill := func(c rgba) {
			fillRoundRectAA(dst, w, h, float64(x0+padX), float64(y0+padY), float64(x1-padX), float64(y1-padY), pillR, c)
		}

		switch {
		case it.id == btnRect || it.id == btnEllipse || it.id == btnArrow:
			active := (it.id == btnRect && st.activeTool == annotate.ToolRect) ||
				(it.id == btnEllipse && st.activeTool == annotate.ToolEllipse) ||
				(it.id == btnArrow && st.activeTool == annotate.ToolArrow)
			glyph := rgba{148, 163, 184, 255}
			switch {
			case active && hovered:
				pill(rgba{59, 130, 246, 255})
				glyph = rgba{255, 255, 255, 255}
			case active:
				pill(rgba{37, 99, 235, 255})
				glyph = rgba{255, 255, 255, 255}
			case hovered:
				pill(rgba{51, 65, 85, 255})
				glyph = rgba{241, 245, 249, 255}
			}
			iconScale := math.Min(float64(y1-y0)*0.48, float64(x1-x0)*0.44)
			stroke := math.Max(1.4, iconScale*0.12)
			clip := image.Rect(x0, y0, x1, y1)
			switch it.id {
			case btnRect:
				hw := math.Max(4.5, iconScale*0.44)
				hh := math.Max(3.5, iconScale*0.34)
				bgraCanvas(dst, w, h).RectOutline(clip, cx-hw, cy-hh, cx+hw, cy+hh, stroke, color.NRGBA(glyph))
			case btnEllipse:
				rx := math.Max(4.2, iconScale*0.41)
				ry := math.Max(4.0, iconScale*0.39)
				bgraCanvas(dst, w, h).EllipseOutline(clip, cx-rx, cy-ry, cx+rx, cy+ry, stroke, color.NRGBA(glyph))
			case btnArrow:
				drawArrowIconAA(dst, w, h, cx, cy, scale, glyph)
			}

		case it.id >= btnColorBase && it.id < btnColorBase+len(annotate.Palette):
			idx := it.id - btnColorBase
			if hovered {
				pill(rgba{45, 55, 72, 255})
			}
			dotR := 5.4 * scale
			if idx == st.colorIdx {
				drawRingAA(dst, w, h, cx, cy, 8.1*scale, 1.5*scale, rgba{241, 245, 249, 255})
				dotR = 5.0 * scale
			}
			fillCircleAA(dst, w, h, cx, cy, dotR, rgba(annotate.Palette[idx]))

		case it.id >= btnStrokeBase && it.id < btnStrokeBase+len(annotate.StrokeWidths):
			idx := it.id - btnStrokeBase
			selected := idx == st.strokeIdx
			dotCol := rgba{203, 213, 225, 255}
			switch {
			case selected && hovered:
				pill(rgba{59, 130, 246, 255})
				dotCol = rgba{255, 255, 255, 255}
			case selected:
				pill(rgba{37, 99, 235, 255})
				dotCol = rgba{255, 255, 255, 255}
			case hovered:
				pill(rgba{51, 65, 85, 255})
				dotCol = rgba{241, 245, 249, 255}
			}
			dotRadii := [3]float64{2.1, 3.3, 4.7}
			fillCircleAA(dst, w, h, cx, cy, dotRadii[idx]*scale, dotCol)
		}
	}
}

func ensureStylePopupClass() error {
	stylePopupClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(stylePopupClassName)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(stylePopupWndProc),
			hInstance:     hInstance,
			hCursor:       arrow,
			lpszClassName: clsPtr,
		}
		if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			stylePopupClassErr = err
		}
	})
	return stylePopupClassErr
}

// styleMenuOpen은 ⋮ 팝업이 열려 있는지 알려 준다.
func (w *Window) styleMenuOpen() bool { return w.stylePopup != 0 }

// toggleStyleMenu는 ⋮ 버튼이 부른다. 열려 있으면 닫고, 닫혀 있으면 버튼 아래에 연다.
func (w *Window) toggleStyleMenu() {
	if w.styleMenuOpen() {
		w.closeStyleMenu()
		return
	}
	w.openStyleMenu()
}

// popupIncludesTools는 캡션 막대에 그리기 도구가 없어 팝업에 넣어야 하는지 알려 준다.
func (w *Window) popupIncludesTools(clientW int32) bool {
	lay := computeCaptionLayout(clientW, w.captionHeight(), w.buttonWidth(), w.toolBtnWidth(), w.captionSepW(), w.canResetNumbering())
	for _, it := range lay.items {
		if it.id == btnRect {
			return false
		}
	}
	return true
}

func (w *Window) openStyleMenu() {
	if w.hwnd == 0 || w.destroyed || ensureStylePopupClass() != nil {
		return
	}
	var rc win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	tb := computeToolbarLayout(rc.Width(), w.captionHeight(), w.toolbarHeight(), w.dpi, w.notes.CanUndo(), w.notes.CanRedo(), w.notes.Len() > 0)
	var anchor win32.Rect
	found := false
	for _, it := range tb.items {
		if it.id == btnStyleMenu {
			anchor, found = it.rect, true
			break
		}
	}
	if !found {
		return
	}

	w.popupTools = w.popupIncludesTools(rc.Width())
	lay := computeStylePopupLayout(w.dpi, w.popupTools)
	gap := win32.ScaleDPI(2, w.dpi)

	topLeft := point{x: anchor.Left, y: anchor.Top}
	bottomLeft := point{x: anchor.Left, y: anchor.Bottom}
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&topLeft)))
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&bottomLeft)))
	x, y := bottomLeft.x, bottomLeft.y+gap
	if work, ok := win32.WorkAreaForRect(win32.Rect{Left: x, Top: topLeft.y, Right: x + lay.width, Bottom: bottomLeft.y}); ok {
		// 아래에 자리가 없으면 버튼 위로 연다.
		if y+lay.height > work.Bottom && topLeft.y-gap-lay.height >= work.Top {
			y = topLeft.y - gap - lay.height
		}
		if x+lay.width > work.Right {
			x = work.Right - lay.width
		}
		if x < work.Left {
			x = work.Left
		}
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(stylePopupClassName)
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(wsExToolWindow|wsExNoActivate),
		uintptr(unsafe.Pointer(clsPtr)),
		0,
		uintptr(wsPopup),
		uintptr(int64(x)), uintptr(int64(y)), uintptr(lay.width), uintptr(lay.height),
		w.hwnd, // 소유 창: 캡처 창 위에 머물고, 캡처 창과 함께 닫힌다
		0, hInstance, 0,
	)
	if hwnd == 0 {
		return
	}
	popupRegistryMu.Lock()
	popupRegistry[hwnd] = w
	popupRegistryMu.Unlock()
	w.stylePopup = hwnd
	w.popupHover = btnNone
	w.popupTracking = false
	applyDWMChrome(hwnd)
	procShowWindow.Call(hwnd, swShowNoActivate)
	procInvalidateRect.Call(w.hwnd, 0, 0)
}

// closeStyleMenu는 팝업이 열려 있으면 닫는다.
func (w *Window) closeStyleMenu() {
	if w.stylePopup == 0 {
		return
	}
	h := w.stylePopup
	w.stylePopup = 0
	w.popupHover = btnNone
	if w.tooltip != nil {
		w.tooltip.Hide()
	}
	procDestroyWindow.Call(h)
	if w.hwnd != 0 {
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

// refreshStyleMenu는 캡처 창의 도구·색상·두께가 바뀌었을 때 팝업을 다시 그린다.
func (w *Window) refreshStyleMenu() {
	if w.stylePopup != 0 {
		procInvalidateRect.Call(w.stylePopup, 0, 0)
	}
}

func (w *Window) paintStylePopup(hwnd, hdc uintptr) {
	lay := computeStylePopupLayout(w.dpi, w.popupTools)
	backDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if backDC == 0 {
		return
	}
	defer procDeleteDC.Call(backDC)
	bmp, bits, err := createTopDownDIB(backDC, lay.width, lay.height)
	if err != nil {
		return
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(backDC, bmp)
	defer procSelectObject.Call(backDC, old)

	buf := unsafe.Slice((*byte)(bits), int(lay.width)*int(lay.height)*4)
	renderStylePopupBGRA(buf, lay, stylePopupStyle{
		dpi:        w.dpi,
		activeTool: w.activeTool,
		colorIdx:   w.colorIdx,
		strokeIdx:  w.strokeIdx,
		hoverID:    w.popupHover,
	})
	procGdiFlush.Call()
	procBitBlt.Call(hdc, 0, 0, uintptr(lay.width), uintptr(lay.height), backDC, 0, 0, srcCopy)
}

// showPopupTooltip은 마우스를 올린 팝업 항목의 이름을 팝업 오른쪽에 보여 준다.
func (w *Window) showPopupTooltip(hwnd uintptr, it popupItem) {
	if w.tooltip == nil {
		return
	}
	text := TooltipTextForButton(it.id, w.pinned, w.canResetNumbering(), w.copyFailed)
	if text == "" {
		w.tooltip.Hide()
		return
	}
	pt := point{x: it.rect.Right + win32.ScaleDPI(6, w.dpi), y: it.rect.Top + win32.ScaleDPI(4, w.dpi)}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	w.tooltip.Show(text, pt.x, pt.y, it.id)
}

func stylePopupWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	popupRegistryMu.Lock()
	w := popupRegistry[hwnd]
	popupRegistryMu.Unlock()

	if w != nil {
		switch msg {
		case wmMouseActivate:
			return maNoActivate

		case wmEraseBkgnd:
			return 1

		case wmPaint:
			var ps paintStruct
			hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			if hdc != 0 {
				w.paintStylePopup(hwnd, hdc)
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			}
			return 0

		case wmMouseMove:
			if !w.popupTracking {
				tme := trackMouseEventStruct{
					cbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
					dwFlags:   tmeLeave,
					hwndTrack: hwnd,
				}
				procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
				w.popupTracking = true
			}
			x, y := unpackPoint(lParam)
			it, ok := computeStylePopupLayout(w.dpi, w.popupTools).itemAt(x, y)
			id := btnNone
			if ok {
				id = it.id
			}
			if id != w.popupHover {
				w.popupHover = id
				if ok {
					w.showPopupTooltip(hwnd, it)
				} else if w.tooltip != nil {
					w.tooltip.Hide()
				}
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0

		case wmMouseLeave:
			w.popupTracking = false
			w.popupHover = btnNone
			if w.tooltip != nil {
				w.tooltip.Hide()
			}
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmLButtonDown:
			x, y := unpackPoint(lParam)
			if it, ok := computeStylePopupLayout(w.dpi, w.popupTools).itemAt(x, y); ok {
				// 도구를 다시 누르면 꺼지는 등 동작은 캡션·툴바 버튼과 같다.
				w.executeButton(it.id)
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0

		case wmDestroy:
			popupRegistryMu.Lock()
			delete(popupRegistry, hwnd)
			popupRegistryMu.Unlock()
			if w.stylePopup == hwnd {
				w.stylePopup = 0
			}
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
