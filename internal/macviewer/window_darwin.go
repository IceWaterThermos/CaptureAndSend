package macviewer

/*
#include <stdlib.h>
#include "window_darwin.h"
*/
import "C"

import (
	"log"
	"math"
	"sync"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
)

// Objective-C 쪽 타이머 번호.
const (
	timerCopyFeedback  = 1
	timerResetFeedback = 2
	timerTooltip       = 3
	timerCopyFailed    = 4
)

const (
	feedbackSeconds = 1.2  // 복사·리셋 결과 표시를 보이는 시간
	tooltipSeconds  = 0.32 // 버튼 위에 멈춘 뒤 툴팁을 띄우기까지의 시간
)

// window는 캡처 창 하나의 상태다. 메인 스레드에서만 읽고 쓴다.
type window struct {
	handle     uintptr
	id         int
	mgr        *Manager
	capturedAt time.Time
	pixels     []byte  // 원본 그림(위 줄부터 RGBA). 만든 뒤에는 바꾸지 않는다
	pixW, pixH int     // 그림의 픽셀 크기
	ptW, ptH   float64 // 그림의 원래 포인트 크기
	shotScale  float64 // 캡처한 화면의 배율

	pinned  bool
	focused bool
	closed  bool

	hoverBtn   int
	pressedBtn int
	tipBtn     int  // 마우스가 올라간 버튼(누를 수 없는 버튼 포함)
	tipRect    rect // tipBtn의 자리
	tipVisible bool

	copiedFeedback bool
	copyFailed     bool
	resetFeedback  bool

	// 가장자리 크기 조절 상태. sizingEdge가 edgeNone이 아니면 끄는 중이다.
	sizingEdge   int
	sizingStart  rect
	sizingMouseX float64
	sizingMouseY float64

	// 그리기 도구 상태
	activeTool annotate.Tool
	colorIdx   int // annotate.Palette의 순서
	strokeIdx  int // annotate.StrokeWidths의 순서
	notes      annotate.History

	// 그리는 중인 도형. 좌표는 원본 그림의 픽셀이다.
	drawing                bool
	dragStartX, dragStartY float64
	dragCurX, dragCurY     float64
	dragConstrain          bool // Shift를 누르고 있는지(정사각형·원·45도 화살표)

	// ⋮ 메뉴 상태
	menuOpen  bool
	menuRect  rect // 메뉴 창의 틀(Quartz 전역 좌표)
	menuTools bool // 메뉴에 그리기 도구를 넣었는지
	menuHover int
}

var (
	registryMu sync.Mutex
	registry   = make(map[uintptr]*window)
	lastHandle uintptr
)

// newHandle은 창마다 겹치지 않는 핸들을 만든다. 핸들은 다시 쓰지 않는다.
func newHandle() uintptr {
	registryMu.Lock()
	defer registryMu.Unlock()
	lastHandle++
	return lastHandle
}

func register(w *window) {
	registryMu.Lock()
	registry[w.handle] = w
	registryMu.Unlock()
}

func unregister(handle uintptr) {
	registryMu.Lock()
	delete(registry, handle)
	registryMu.Unlock()
}

func lookup(h C.uintptr_t) *window {
	registryMu.Lock()
	defer registryMu.Unlock()
	w := registry[uintptr(h)]
	if w == nil || w.closed {
		return nil
	}
	return w
}

func (w *window) frame() rect {
	return fromMVRect(C.mvGetFrame(C.uintptr_t(w.handle)))
}

func (w *window) setFrame(r rect) {
	C.mvSetFrame(C.uintptr_t(w.handle), toMVRect(r))
}

// invalidate는 창과, 열려 있으면 ⋮ 메뉴를 다시 그리게 한다.
func (w *window) invalidate() {
	if w.closed {
		return
	}
	C.mvInvalidate(C.uintptr_t(w.handle))
	if w.menuOpen {
		C.mvInvalidateMenu(C.uintptr_t(w.handle))
	}
}

func (w *window) canReset() bool {
	return w.mgr != nil && w.mgr.canResetNumbering()
}

func (w *window) toolbarLayout(width float64) toolbarLayout {
	return computeToolbarLayout(width, w.notes.CanUndo(), w.notes.CanRedo(), w.notes.Len() > 0)
}

// controlAt은 창 안의 점에 있는 캡션·도구 막대 버튼과 그 자리, 누를 수 있는지를 돌려준다.
func (w *window) controlAt(x, y, width float64) (int, rect, bool) {
	items := computeCaptionLayout(width, w.canReset()).items
	if y >= captionHeight {
		items = w.toolbarLayout(width).items
	}
	it, _ := itemAt(items, x, y)
	return it.id, it.r, it.enabled
}

func (w *window) buttonAt(x, y, width float64) int {
	id, _, enabled := w.controlAt(x, y, width)
	if !enabled {
		return btnNone
	}
	return id
}

func (w *window) hitAt(x, y float64, fr rect) int {
	lay := computeCaptionLayout(fr.width(), w.canReset())
	return hitTest(x, y, fr.width(), fr.height(), captionHeight, lay.buttonsLeft, resizeMargin, cornerPriority)
}

// cursorAt은 점 (x, y)에서 쓸 커서(edge* 값, 도구가 켜져 있으면 그림 위에서 cursorDraw)를 돌려준다. 창 밖이면
// 화살표(edgeNone)다.
func (w *window) cursorAt(x, y float64, fr rect) int {
	if x < 0 || y < 0 || x >= fr.width() || y >= fr.height() {
		return edgeNone
	}
	if hit := w.hitAt(x, y, fr); hit >= edgeLeft && hit <= edgeBottomRight {
		return hit
	}
	if w.activeTool != annotate.ToolNone && w.imageRect(fr).contains(x, y) {
		return cursorDraw
	}
	return edgeNone
}

// setCursor는 kind(edge* 값 또는 cursorDraw)에 맞는 커서를 쓴다.
func setCursor(kind int) {
	if kind == cursorDraw {
		// 영역 선택 화면과 같은 형광 초록 십자를 쓴다.
		C.mvSetDrawCursor(C.uintptr_t(maccapture.CrossCursor()))
		return
	}
	C.mvSetCursor(C.int(kind))
}

// mouseDown은 창 안의 점 (x, y)를 누를 때 부른다. (sx, sy)는 Quartz 전역 좌표의 마우스 위치, shift는 Shift를 누르고
// 있는지다. 캡션 빈자리를 한 번 누르면 창 옮기기를 맡기고, 두 번 누르면 처음 크기로 되돌린다.
func (w *window) mouseDown(x, y float64, clicks int, sx, sy float64, shift bool) int {
	w.hideTooltip()
	w.cancelDrawing()
	fr := w.frame()
	hit := w.hitAt(x, y, fr)
	btn := btnNone
	if hit == hitClient {
		btn = w.buttonAt(x, y, fr.width())
	}
	if btn != btnStyleMenu {
		// ⋮ 버튼은 손을 뗄 때 메뉴를 여닫으므로, 그 밖을 누를 때만 여기서 닫는다.
		w.closeStyleMenu()
	}
	switch {
	case hit >= edgeLeft && hit <= edgeBottomRight:
		w.sizingEdge = hit
		w.sizingStart = fr
		w.sizingMouseX, w.sizingMouseY = sx, sy
		setCursor(hit)
	case hit == hitCaption:
		if clicks < 2 {
			return C.MVMouseDragWindow
		}
		w.resetToActualSize()
	case btn != btnNone:
		w.pressedBtn = btn
		w.invalidate()
	case w.beginDrawing(x, y, fr, shift):
		setCursor(cursorDraw)
	}
	return C.MVMouseNone
}

// mouseDragged는 그리는 중이면 도형의 끝을 옮기고, 가장자리를 끄는 중이면 그림 비율을 지켜 창 크기를 바꾼다.
func (w *window) mouseDragged(x, y, sx, sy float64, shift bool) {
	if w.drawing {
		w.moveDrawing(x, y, shift)
		return
	}
	if w.sizingEdge == edgeNone {
		return
	}
	dx := math.Round(sx - w.sizingMouseX)
	dy := math.Round(sy - w.sizingMouseY)
	cur := w.frame()
	r := proposedSizingRect(w.sizingStart, cur, w.sizingEdge, dx, dy)
	next := adjustSizingRect(w.sizingStart, cur, r, w.sizingEdge, w.ptW, w.ptH,
		headerHeight, borderWidth, minWinWidth, minImageHeight)
	w.setFrame(next)
}

func (w *window) mouseUp(x, y float64, shift bool) {
	if w.drawing {
		w.moveDrawing(x, y, shift)
		w.finishDrawing()
	}
	if w.sizingEdge != edgeNone {
		w.sizingEdge = edgeNone
		w.keepCaptionReachable()
	}
	if w.pressedBtn == btnNone {
		// 끄는 동안에는 커서를 바꾸지 않으므로, 창 밖에서 놓았거나 도중에 취소했을 때 여기서 맞춘다.
		setCursor(w.cursorAt(x, y, w.frame()))
		return
	}
	pressed := w.pressedBtn
	w.pressedBtn = btnNone
	w.invalidate()
	if w.buttonAt(x, y, w.frame().width()) == pressed {
		w.executeButton(pressed)
	}
}

// keepCaptionReachable은 크기 조절로 캡션이 메뉴 막대 뒤나 화면 위로 들어갔으면 창을 내린다. 캡션이 가려지면 창을
// 옮기거나 단추를 누를 수 없다. macOS 27은 창 틀을 정할 때 스스로 메뉴 막대 아래로 내리지만, 테두리 없는 창에도
// 늘 그렇게 한다는 문서가 없어 여기서도 확인한다.
func (w *window) keepCaptionReachable() {
	fr := w.frame()
	caption := rect{Left: fr.Left, Top: fr.Top, Right: fr.Right, Bottom: fr.Top + captionHeight}
	if next := lowerToShowCaption(fr, visibleFrameFor(caption), visibleFrameFor(fr)); next != fr {
		w.setFrame(next)
	}
}

// visibleFrameFor는 r과 가장 많이 겹치는 화면에서 메뉴 막대와 Dock을 뺀 영역이다.
func visibleFrameFor(r rect) rect {
	return fromMVRect(C.mvVisibleFrameForRect(toMVRect(r)))
}

// mouseMoved는 커서 모양, 버튼 호버 표시, 툴팁을 마우스 위치에 맞춘다.
func (w *window) mouseMoved(x, y float64) {
	if w.sizingEdge != edgeNone || w.drawing {
		return
	}
	fr := w.frame()
	if w.menuOpen && w.menuRect.contains(fr.Left+x, fr.Top+y) {
		w.leaveButtons() // 마우스가 이 창 위에 겹친 ⋮ 메뉴에 있다
		return
	}
	setCursor(w.cursorAt(x, y, fr))

	id, r, enabled := w.controlAt(x, y, fr.width())
	btn := btnNone
	if enabled {
		btn = id
	}
	if btn != w.hoverBtn {
		w.hoverBtn = btn
		w.invalidate()
	}
	if id != w.tipBtn {
		w.tipBtn = id
		w.tipRect = r
		C.mvStopTimer(C.uintptr_t(w.handle), timerTooltip)
		switch {
		case id == btnNone:
			w.hideTooltipWindow()
		case w.tipVisible:
			w.showTooltipNow()
		default:
			C.mvStartTimer(C.uintptr_t(w.handle), timerTooltip, tooltipSeconds)
		}
	}
}

func (w *window) mouseExited() {
	w.leaveButtons()
	if w.sizingEdge == edgeNone && !w.drawing {
		setCursor(edgeNone)
	}
}

// leaveButtons는 마우스가 캡션·도구 막대 버튼을 떠났을 때 호버 표시와 툴팁, 띄우려던 툴팁을 치운다. 마우스가 ⋮ 메뉴
// 항목에 있으면 지금 뜬 툴팁은 그 항목의 것이므로 그대로 둔다.
func (w *window) leaveButtons() {
	if w.menuHover == btnNone {
		w.hideTooltip()
	} else {
		w.cancelTooltip()
	}
	if w.hoverBtn != btnNone {
		w.hoverBtn = btnNone
		w.invalidate()
	}
}

// showTooltipNow는 마우스가 올라간 버튼의 툴팁을 버튼 아래에 띄운다.
func (w *window) showTooltipNow() {
	if w.tipBtn == btnNone {
		return
	}
	text := ""
	if w.tipBtn != btnStyleMenu || !w.menuOpen {
		// ⋮ 버튼의 툴팁은 바로 아래에 열린 메뉴의 첫 항목을 가리므로 띄우지 않는다.
		text = tooltipText(w.tipBtn, w.pinned, w.canReset(), w.copyFailed)
	}
	w.showTooltipAt(text, w.tipRect.Left, w.tipRect.Bottom+tooltipGap)
}

// showTooltipAt은 창 안의 점 (x, y)에 왼쪽 위를 맞춰 툴팁을 띄운다. text가 비어 있으면 떠 있는 툴팁을 숨긴다.
func (w *window) showTooltipAt(text string, x, y float64) {
	if text == "" {
		w.hideTooltipWindow()
		return
	}
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	C.mvShowTooltip(C.uintptr_t(w.handle), cs, C.double(x), C.double(y))
	w.tipVisible = true
}

// hideTooltipWindow는 툴팁만 숨기고 마우스가 올라간 버튼은 그대로 기억한다.
func (w *window) hideTooltipWindow() {
	C.mvHideTooltip(C.uintptr_t(w.handle))
	w.tipVisible = false
}

// hideTooltip은 툴팁을 숨기고 띄우려던 툴팁도 취소한다.
func (w *window) hideTooltip() {
	w.cancelTooltip()
	w.hideTooltipWindow()
}

// cancelTooltip은 띄우려던 툴팁을 취소한다. 떠 있는 툴팁은 그대로 둔다.
func (w *window) cancelTooltip() {
	C.mvStopTimer(C.uintptr_t(w.handle), timerTooltip)
	w.tipBtn = btnNone
}

func (w *window) executeButton(btn int) {
	switch {
	case isColorButton(btn):
		w.setStyle(btn-btnColorBase, -1)
		return
	case isStrokeButton(btn):
		w.setStyle(-1, btn-btnStrokeBase)
		return
	}
	switch btn {
	case btnRect, btnEllipse, btnArrow:
		w.setTool(toolForButton(btn))
	case btnUndo:
		w.undo()
	case btnRedo:
		w.redo()
	case btnClear:
		w.clearNotes()
	case btnStyleMenu:
		w.toggleStyleMenu()
	case btnPin:
		w.setPinned(!w.pinned)
	case btnClose:
		w.close()
	case btnCopy:
		if err := w.copyToClipboard(); err != nil {
			log.Printf("[macviewer] #%d copy to clipboard failed: %v", w.id, err)
		}
	case btnReset:
		if w.mgr == nil {
			return
		}
		// 핸들러가 이 창을 포함한 모든 캡처 창을 닫는다. 닫힌 뒤에는 이 창의 상태를 쓰지 않는다.
		w.mgr.runReset()
		if !w.closed {
			w.resetFeedback = true
			C.mvStartTimer(C.uintptr_t(w.handle), timerResetFeedback, feedbackSeconds)
			w.invalidate()
		}
	}
}

func (w *window) setPinned(pinned bool) {
	if w.closed {
		return
	}
	w.pinned = pinned
	p := 0
	if pinned {
		p = 1
	}
	C.mvSetPinned(C.uintptr_t(w.handle), C.int(p))
	w.invalidate()
}

// copyToClipboard는 주석을 그린 그림을 PNG와 TIFF로 클립보드에 넣는다. 성공하면 복사 버튼에 1.2초 동안 체크를,
// 실패하면 빨간 X를 보인다.
func (w *window) copyToClipboard() error {
	if w.closed {
		return nil
	}
	pix := composeNotes(w.pixels, w.pixW, w.pixH, w.notes.Shapes(), w.exportBadgeRadius())
	ok := C.mvCopyImage((*C.uint8_t)(unsafe.Pointer(&pix[0])), C.int(w.pixW), C.int(w.pixH), C.double(w.ptW), C.double(w.ptH)) == 1
	w.copiedFeedback = ok
	w.copyFailed = !ok
	h := C.uintptr_t(w.handle)
	if ok {
		C.mvStopTimer(h, timerCopyFailed)
		C.mvStartTimer(h, timerCopyFeedback, feedbackSeconds)
	} else {
		C.mvStopTimer(h, timerCopyFeedback)
		C.mvStartTimer(h, timerCopyFailed, feedbackSeconds)
	}
	if w.tipVisible && w.tipBtn == btnCopy {
		w.showTooltipNow()
	}
	w.invalidate()
	if !ok {
		return errClipboard
	}
	return nil
}

func (w *window) close() {
	if !w.closed {
		C.mvCloseWindow(C.uintptr_t(w.handle))
	}
}

// resetToActualSize는 지금 보이는 그림의 가운데를 캡처 위치로 삼아 처음 배치 규칙으로 창을 다시 놓는다.
// 창 왼쪽 위를 캡처 위치로 넘기면, 확대되었거나 양옆 여백이 있는 창이 더블클릭할 때마다 옮겨진다.
func (w *window) resetToActualSize() {
	fr := w.frame()
	work := visibleFrameFor(fr)
	originX := fr.Left + borderWidth
	originY := fr.Top + headerHeight
	if r := w.imageRect(fr); r.width() > 0 && r.height() > 0 {
		originX = fr.Left + (r.Left+r.Right)/2 - w.ptW/2
		originY = fr.Top + (r.Top+r.Bottom)/2 - w.ptH/2
	}
	target := computeInitialRect(originX, originY, w.ptW, w.ptH, work,
		headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	w.setFrame(target)
}

func (w *window) timer(id int) {
	switch id {
	case timerCopyFeedback:
		w.copiedFeedback = false
	case timerCopyFailed:
		w.copyFailed = false
		if w.tipVisible && w.tipBtn == btnCopy {
			w.showTooltipNow()
		}
	case timerResetFeedback:
		w.resetFeedback = false
	case timerTooltip:
		w.showTooltipNow()
		return
	}
	w.invalidate()
}

// closedByCocoa는 창이 닫힐 때 Objective-C 쪽에서 불린다.
func (w *window) closedByCocoa() {
	if w.closed {
		return
	}
	w.closeStyleMenu()
	w.closed = true
	unregister(w.handle)
	if w.mgr != nil {
		w.mgr.removeWindow(w)
	}
}

//export macviewerGoPaint
func macviewerGoPaint(h C.uintptr_t, viewW, viewH, backing C.double, out *C.MVPaint) {
	w := lookup(h)
	if w == nil || out == nil {
		return
	}
	pl := computePaintLayout(paintInput{
		viewW:        float64(viewW),
		viewH:        float64(viewH),
		backingScale: float64(backing),
		id:           w.id,
		capturedAt:   w.capturedAt,
		pixW:         w.pixW,
		pixH:         w.pixH,
		ptW:          w.ptW,
		ptH:          w.ptH,
		shotScale:    w.shotScale,
		canReset:     w.canReset(),
	})
	out.headerH = C.double(pl.headerH)
	out.border = C.double(borderWidth)
	out.image = toMVRect(pl.image)
	out.smooth = 0
	if pl.smooth {
		out.smooth = 1
	}
	out.backdrop = C.uint32_t(colorBackdrop.rgbHex())
	border := colorBorder
	if w.pinned {
		border = colorBorderPinned
	}
	out.borderColor = C.uint32_t(border.rgbHex())
	title := colorTitleUnfocused
	if w.focused {
		title = colorTitleFocused
	}
	out.titleColor = C.uint32_t(title.rgbHex())
	if pl.title != "" {
		out.titleRect = toMVRect(pl.titleRect)
		out.title = C.CString(pl.title)
	}
	if w.notes.Len() > 0 || w.drawing {
		w.paintNotes(pl.image, float64(backing), out)
	}
}

// paintNotes는 주석 그림을 만들어 out에 넣는다. 버퍼는 Objective-C 쪽이 놓아준다.
func (w *window) paintNotes(img rect, backing float64, out *C.MVPaint) {
	ov := overlayFor(img, backing)
	if ov.w <= 0 || ov.h <= 0 || w.ptW <= 0 {
		return
	}
	buf := C.calloc(C.size_t(ov.w)*C.size_t(ov.h), 4)
	if buf == nil {
		return
	}
	w.renderNotes(unsafe.Slice((*byte)(buf), ov.w*ov.h*4), ov, img.width()/w.ptW, backing)
	out.notes = (*C.uint8_t)(buf)
	out.notesW = C.int(ov.w)
	out.notesH = C.int(ov.h)
	out.notesRect = toMVRect(ov.at)
}

// macviewerGoRenderHeader는 캡션 막대와 그 아래 도구 막대를 pw×ph 픽셀의 버퍼에 그린다.
//
//export macviewerGoRenderHeader
func macviewerGoRenderHeader(h C.uintptr_t, buf *C.uint8_t, pw, ph C.int, viewW, scale C.double) {
	w := lookup(h)
	if w == nil || buf == nil || pw <= 0 || ph <= 0 {
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(pw)*int(ph)*4)
	capRows := minInt(int(ph), int(math.Round(captionHeight*float64(scale))))
	renderCaption(dst, int(pw), capRows, captionStyle{
		width:          float64(viewW),
		scale:          float64(scale),
		pinned:         w.pinned,
		focused:        w.focused,
		activeTool:     w.activeTool,
		canReset:       w.canReset(),
		resetFeedback:  w.resetFeedback,
		copiedFeedback: w.copiedFeedback,
		copyFailed:     w.copyFailed,
		hoverBtn:       w.hoverBtn,
		pressedBtn:     w.pressedBtn,
	})
	renderToolbar(dst[capRows*int(pw)*4:], int(pw), int(ph)-capRows, toolbarStyle{
		width:      float64(viewW),
		scale:      float64(scale),
		colorIdx:   w.colorIdx,
		strokeIdx:  w.strokeIdx,
		canUndo:    w.notes.CanUndo(),
		canRedo:    w.notes.CanRedo(),
		canClear:   w.notes.Len() > 0,
		menuOpen:   w.menuOpen,
		hoverBtn:   w.hoverBtn,
		pressedBtn: w.pressedBtn,
	})
}

//export macviewerGoMouseDown
func macviewerGoMouseDown(h C.uintptr_t, x, y C.double, clicks C.int, sx, sy C.double, shift C.int) C.int {
	w := lookup(h)
	if w == nil {
		return C.MVMouseNone
	}
	return C.int(w.mouseDown(float64(x), float64(y), int(clicks), float64(sx), float64(sy), shift != 0))
}

//export macviewerGoMouseDragged
func macviewerGoMouseDragged(h C.uintptr_t, x, y, sx, sy C.double, shift C.int) {
	if w := lookup(h); w != nil {
		w.mouseDragged(float64(x), float64(y), float64(sx), float64(sy), shift != 0)
	}
}

//export macviewerGoMouseUp
func macviewerGoMouseUp(h C.uintptr_t, x, y C.double, shift C.int) {
	if w := lookup(h); w != nil {
		w.mouseUp(float64(x), float64(y), shift != 0)
	}
}

// macviewerGoRightMouseDown은 그리는 중에 오른쪽 버튼을 누르면 그리던 도형을 버린다.
//
//export macviewerGoRightMouseDown
func macviewerGoRightMouseDown(h C.uintptr_t) {
	if w := lookup(h); w != nil {
		w.cancelDrawing()
	}
}

//export macviewerGoMouseMoved
func macviewerGoMouseMoved(h C.uintptr_t, x, y C.double) {
	if w := lookup(h); w != nil {
		w.mouseMoved(float64(x), float64(y))
	}
}

//export macviewerGoMouseExited
func macviewerGoMouseExited(h C.uintptr_t) {
	if w := lookup(h); w != nil {
		w.mouseExited()
	}
}

//export macviewerGoKey
func macviewerGoKey(h C.uintptr_t, cmd C.int) {
	w := lookup(h)
	if w == nil {
		return
	}
	switch cmd {
	case C.MVKeyCopy:
		if err := w.copyToClipboard(); err != nil {
			log.Printf("[macviewer] #%d copy to clipboard failed: %v", w.id, err)
		}
	case C.MVKeyClose:
		w.close()
	case C.MVKeyUndo:
		w.undo()
	case C.MVKeyRedo:
		w.redo()
	case C.MVKeyRect:
		w.setTool(annotate.ToolRect)
	case C.MVKeyEllipse:
		w.setTool(annotate.ToolEllipse)
	case C.MVKeyArrow:
		w.setTool(annotate.ToolArrow)
	case C.MVKeyEscape:
		w.escape()
	}
}

// escape는 열린 ⋮ 메뉴, 그리는 중인 도형, 켜진 도구 순서로 하나만 끝낸다.
func (w *window) escape() {
	switch {
	case w.menuOpen:
		w.closeStyleMenu()
	case w.drawing:
		w.cancelDrawing()
	default:
		w.setTool(annotate.ToolNone)
	}
}

//export macviewerGoFocus
func macviewerGoFocus(h C.uintptr_t, focused C.int) {
	if w := lookup(h); w != nil {
		w.setFocus(focused != 0)
	}
}

// setFocus는 창이 키 창이 되었거나 아니게 되었을 때 불린다. 포커스를 잃으면 메뉴, 그리던 도형, 툴팁을 치운다.
func (w *window) setFocus(focused bool) {
	w.focused = focused
	if !focused {
		w.closeStyleMenu()
		w.cancelDrawing()
		w.hideTooltip()
	}
	w.invalidate()
}

// macviewerGoFrameChanged는 창이 움직였거나 크기가 바뀌었을 때 불린다.
//
//export macviewerGoFrameChanged
func macviewerGoFrameChanged(h C.uintptr_t) {
	if w := lookup(h); w != nil {
		w.closeStyleMenu()
		w.hideTooltip()
	}
}

//export macviewerGoTimer
func macviewerGoTimer(h C.uintptr_t, id C.int) {
	if w := lookup(h); w != nil {
		w.timer(int(id))
	}
}

//export macviewerGoClosed
func macviewerGoClosed(h C.uintptr_t) {
	if w := lookup(h); w != nil {
		w.closedByCocoa()
	}
}
