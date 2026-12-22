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
	pixW, pixH int     // 그림의 픽셀 크기
	ptW, ptH   float64 // 그림의 원래 포인트 크기
	shotScale  float64 // 캡처한 화면의 배율

	pinned  bool
	focused bool
	closed  bool

	hoverBtn   int
	pressedBtn int
	tipBtn     int  // 마우스가 올라간 캡션 버튼(누를 수 없는 버튼 포함)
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

func (w *window) invalidate() {
	if !w.closed {
		C.mvInvalidate(C.uintptr_t(w.handle))
	}
}

func (w *window) canReset() bool {
	return w.mgr != nil && w.mgr.canResetNumbering()
}

// controlAt은 창 안의 점에 있는 캡션 버튼과 그 자리, 누를 수 있는지를 돌려준다.
func (w *window) controlAt(x, y, width float64) (int, rect, bool) {
	if y < 0 || y >= captionHeight {
		return btnNone, rect{}, false
	}
	for _, it := range computeCaptionLayout(width, w.canReset()).items {
		if it.r.contains(x, y) {
			return it.id, it.r, it.enabled
		}
	}
	return btnNone, rect{}, false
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

// mouseDown은 창 안의 점 (x, y)를 누를 때 부른다. (sx, sy)는 Quartz 전역 좌표의 마우스 위치다.
// 캡션 빈자리를 한 번 누르면 창 옮기기를 맡기고, 두 번 누르면 처음 크기로 되돌린다.
func (w *window) mouseDown(x, y float64, clicks int, sx, sy float64) int {
	w.hideTooltip()
	fr := w.frame()
	switch hit := w.hitAt(x, y, fr); {
	case hit >= edgeLeft && hit <= edgeBottomRight:
		w.sizingEdge = hit
		w.sizingStart = fr
		w.sizingMouseX, w.sizingMouseY = sx, sy
		C.mvSetCursor(C.int(hit))
		return C.MVMouseNone
	case hit == hitCaption:
		if clicks >= 2 {
			w.resetToActualSize()
			return C.MVMouseNone
		}
		return C.MVMouseDragWindow
	}
	if btn := w.buttonAt(x, y, fr.width()); btn != btnNone {
		w.pressedBtn = btn
		w.invalidate()
	}
	return C.MVMouseNone
}

// mouseDragged는 가장자리를 끄는 중이면 그림 비율을 지켜 창 크기를 바꾼다.
func (w *window) mouseDragged(sx, sy float64) {
	if w.sizingEdge == edgeNone {
		return
	}
	dx := math.Round(sx - w.sizingMouseX)
	dy := math.Round(sy - w.sizingMouseY)
	cur := w.frame()
	r := proposedSizingRect(w.sizingStart, cur, w.sizingEdge, dx, dy)
	next := adjustSizingRect(w.sizingStart, cur, r, w.sizingEdge, w.ptW, w.ptH,
		captionHeight, borderWidth, minWinWidth, minImageHeight)
	C.mvSetFrame(C.uintptr_t(w.handle), toMVRect(next))
}

func (w *window) mouseUp(x, y float64) {
	if w.sizingEdge != edgeNone {
		w.sizingEdge = edgeNone
		w.keepCaptionReachable()
		return
	}
	if w.pressedBtn == btnNone {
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
		C.mvSetFrame(C.uintptr_t(w.handle), toMVRect(next))
	}
}

// visibleFrameFor는 r과 가장 많이 겹치는 화면에서 메뉴 막대와 Dock을 뺀 영역이다.
func visibleFrameFor(r rect) rect {
	return fromMVRect(C.mvVisibleFrameForRect(toMVRect(r)))
}

// mouseMoved는 커서 모양, 버튼 호버 표시, 툴팁을 마우스 위치에 맞춘다.
func (w *window) mouseMoved(x, y float64) {
	if w.sizingEdge != edgeNone {
		return
	}
	fr := w.frame()
	cursor := edgeNone
	if hit := w.hitAt(x, y, fr); hit >= edgeLeft && hit <= edgeBottomRight {
		cursor = hit
	}
	C.mvSetCursor(C.int(cursor))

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
	w.hideTooltip()
	if w.hoverBtn != btnNone {
		w.hoverBtn = btnNone
		w.invalidate()
	}
	if w.sizingEdge == edgeNone {
		C.mvSetCursor(C.int(edgeNone))
	}
}

func (w *window) showTooltipNow() {
	if w.tipBtn == btnNone {
		return
	}
	text := tooltipText(w.tipBtn, w.pinned, w.canReset(), w.copyFailed)
	if text == "" {
		w.hideTooltipWindow()
		return
	}
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	C.mvShowTooltip(C.uintptr_t(w.handle), cs, C.double(w.tipRect.Left), C.double(w.tipRect.Bottom+tooltipGap))
	w.tipVisible = true
}

// hideTooltipWindow는 툴팁만 숨기고 마우스가 올라간 버튼은 그대로 기억한다.
func (w *window) hideTooltipWindow() {
	C.mvHideTooltip(C.uintptr_t(w.handle))
	w.tipVisible = false
}

// hideTooltip은 툴팁을 숨기고 띄우려던 툴팁도 취소한다.
func (w *window) hideTooltip() {
	C.mvStopTimer(C.uintptr_t(w.handle), timerTooltip)
	w.tipBtn = btnNone
	w.hideTooltipWindow()
}

func (w *window) executeButton(btn int) {
	switch btn {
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

// copyToClipboard는 그림을 PNG와 TIFF로 클립보드에 넣는다. 성공하면 복사 버튼에 1.2초 동안 체크를,
// 실패하면 빨간 X를 보인다.
func (w *window) copyToClipboard() error {
	if w.closed {
		return nil
	}
	ok := C.mvCopyImage(C.uintptr_t(w.handle), C.double(w.ptW), C.double(w.ptH)) == 1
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
	originY := fr.Top + captionHeight
	if dst := computeImageDestRect(fr.width(), fr.height(), w.ptW, w.ptH, captionHeight, borderWidth); dst.width() > 0 && dst.height() > 0 {
		originX = fr.Left + (dst.Left+dst.Right)/2 - w.ptW/2
		originY = fr.Top + (dst.Top+dst.Bottom)/2 - w.ptH/2
	}
	target := computeInitialRect(originX, originY, w.ptW, w.ptH, work,
		captionHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	C.mvSetFrame(C.uintptr_t(w.handle), toMVRect(target))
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
	out.capH = C.double(pl.capH)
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
}

//export macviewerGoRenderCaption
func macviewerGoRenderCaption(h C.uintptr_t, buf *C.uint8_t, pw, ph C.int, viewW, scale C.double) {
	w := lookup(h)
	if w == nil || buf == nil || pw <= 0 || ph <= 0 {
		return
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(pw)*int(ph)*4)
	renderCaption(dst, int(pw), int(ph), captionStyle{
		width:          float64(viewW),
		scale:          float64(scale),
		pinned:         w.pinned,
		focused:        w.focused,
		canReset:       w.canReset(),
		resetFeedback:  w.resetFeedback,
		copiedFeedback: w.copiedFeedback,
		copyFailed:     w.copyFailed,
		hoverBtn:       w.hoverBtn,
		pressedBtn:     w.pressedBtn,
	})
}

//export macviewerGoMouseDown
func macviewerGoMouseDown(h C.uintptr_t, x, y C.double, clicks C.int, sx, sy C.double) C.int {
	w := lookup(h)
	if w == nil {
		return C.MVMouseNone
	}
	return C.int(w.mouseDown(float64(x), float64(y), int(clicks), float64(sx), float64(sy)))
}

//export macviewerGoMouseDragged
func macviewerGoMouseDragged(h C.uintptr_t, sx, sy C.double) {
	if w := lookup(h); w != nil {
		w.mouseDragged(float64(sx), float64(sy))
	}
}

//export macviewerGoMouseUp
func macviewerGoMouseUp(h C.uintptr_t, x, y C.double) {
	if w := lookup(h); w != nil {
		w.mouseUp(float64(x), float64(y))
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
	}
}

//export macviewerGoFocus
func macviewerGoFocus(h C.uintptr_t, focused C.int) {
	w := lookup(h)
	if w == nil {
		return
	}
	w.focused = focused != 0
	if !w.focused {
		w.hideTooltip()
	}
	w.invalidate()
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
