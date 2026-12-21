//go:build windows

package aichat

import (
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 입력창(EDIT)의 IME 조합 표시.
//
// 기본 EDIT 컨트롤은 한국어 조합 글자를 선택 영역처럼 색을 반전해 그린다. 여기서는 WM_IME_COMPOSITION을
// 직접 처리해 조합 글자를 보통 글자로 넣고, 그 아래에 밑줄을 그린다. Chrome·VS Code·Claude 데스크톱 앱과
// 같은 표시 방식이다. 확정된 글자는 밑줄 없이 남는다.
//
// 조합 글자를 EM_REPLACESEL로 바꿀 때마다 EDIT의 실행 취소 기록이 지워진다. 그래서 IME로 입력한 글자는
// EDIT의 실행 취소 대신, 입력을 시작하기 전 내용을 기억해 둔 imeUndoState로 한 번에 되돌린다.

const (
	wmKillFocus           = 0x0008
	wmGetFont             = 0x0031
	wmImeStartComposition = 0x010D
	wmImeEndComposition   = 0x010E
	wmImeComposition      = 0x010F
	wmMButtonDown         = 0x0207
	wmImeSetContext       = 0x0281
	wmUndo                = 0x0304

	emCanUndo = 0x00C6
	emUndo    = 0x00C7

	emGetSel      = 0x00B0
	emGetRect     = 0x00B2
	emReplaceSel  = 0x00C2
	emPosFromChar = 0x00D6

	gcsCompStr   = 0x0008
	gcsCursorPos = 0x0080
	gcsResultStr = 0x0800

	// iscShowUICompositionWindow를 끄면 IME가 따로 조합 창을 띄우지 않는다.
	iscShowUICompositionWindow = 0x80000000
	cfsCandidatePos            = 0x0040
)

var (
	procImmGetCompositionStringW = modImm32.NewProc("ImmGetCompositionStringW")
	procImmSetCandidateWindow    = modImm32.NewProc("ImmSetCandidateWindow")
	procGetDC                    = modUser32.NewProc("GetDC")
	procReleaseDC                = modUser32.NewProc("ReleaseDC")
	procFillRect                 = modUser32.NewProc("FillRect")
	procHideCaret                = modUser32.NewProc("HideCaret")
	procShowCaret                = modUser32.NewProc("ShowCaret")
	procGetTextMetricsW          = modGdi32.NewProc("GetTextMetricsW")
	procGetTextExtentPoint32W    = modGdi32.NewProc("GetTextExtentPoint32W")
	procSaveDC                   = modGdi32.NewProc("SaveDC")
	procRestoreDC                = modGdi32.NewProc("RestoreDC")
	procIntersectClipRect        = modGdi32.NewProc("IntersectClipRect")
)

// imeUnderlineColor는 조합 글자 밑줄 색이다. 입력창 글자색과 같다(WM_CTLCOLOREDIT 참고).
const imeUnderlineColor = 0x00F9F5F1 // RGB(241, 245, 249)

// imeInline은 입력창에서 진행 중인 IME 조합이다.
type imeInline struct {
	active bool
	start  int      // 조합 글자가 시작하는 UTF-16 오프셋
	text   []uint16 // 지금 입력창에 들어가 있는 조합 글자. 비어 있으면 캐럿 자리에서 조합한다
	// ended가 참이면 조합은 끝났지만 확정되지 않은 조합 글자(text)가 입력창에 남아 있다. 한국어 IME 중에는
	// 조합 중 스페이스를 누르거나 조합을 강제로 확정할 때 WM_IME_ENDCOMPOSITION을 확정 글자보다 먼저
	// 보내는 것이 있다. 뒤따라오는 확정 글자는 캐럿 자리가 아니라 이 자리를 바꾼다.
	ended bool
}

// imeUndoState는 IME로 입력한 글자를 Ctrl+Z로 되돌리기 위한 기록이다. 이어서 입력한 여러 음절은 한
// 번에 되돌린다. 기본 EDIT처럼 한 번 더 누르면 다시 실행된다.
type imeUndoState struct {
	run       bool // before를 기록했다
	undoable  bool // 지금 내용이 after이면 before로 되돌릴 수 있다
	undone    bool // 마지막으로 되돌리기를 했다. 다음 되돌리기는 다시 실행이다
	before    []uint16
	after     []uint16
	beforeSel [2]int
	afterSel  [2]int
}

type textMetricW struct {
	tmHeight           int32
	tmAscent           int32
	tmDescent          int32
	tmInternalLeading  int32
	tmExternalLeading  int32
	tmAveCharWidth     int32
	tmMaxCharWidth     int32
	tmWeight           int32
	tmOverhang         int32
	tmDigitizedAspectX int32
	tmDigitizedAspectY int32
	tmFirstChar        uint16
	tmLastChar         uint16
	tmDefaultChar      uint16
	tmBreakChar        uint16
	tmItalic           byte
	tmUnderlined       byte
	tmStruckOut        byte
	tmPitchAndFamily   byte
	tmCharSet          byte
}

type candidateForm struct {
	dwIndex      uint32
	dwStyle      uint32
	ptCurrentPos struct{ x, y int32 }
	rcArea       win32.Rect
}

// handlePromptIME는 입력창 서브클래스에서 IME 관련 메시지를 처리한다. 처리를 끝냈으면 handled가 참이고,
// 원래 창 프로시저로 넘길 때 쓸 lParam도 돌려준다(WM_IME_SETCONTEXT는 조합 창 표시만 끄고 넘긴다).
func (w *Window) handlePromptIME(hwnd uintptr, msg uint32, lParam uintptr) (handled bool, newLParam uintptr) {
	switch msg {
	case wmImeSetContext:
		return false, lParam &^ iscShowUICompositionWindow
	case wmImeStartComposition:
		w.imeStart(hwnd)
		return true, lParam
	case wmImeComposition:
		w.onIMEComposition(hwnd, lParam)
		return true, lParam
	case wmImeEndComposition:
		w.imeEnd(hwnd)
		return true, lParam
	case wmLButtonDown, wmRButtonDown, wmMButtonDown, wmKillFocus, wmKeyDown, wmChar:
		// 사용자가 이어서 입력하면 끝난 조합의 남은 자리는 더 기다리지 않는다.
		if w.ime.ended {
			w.ime = imeInline{}
		}
		// 캐럿이 옮겨 가기 전에 조합을 확정해, 조합 글자가 옛 자리에 남거나 새 자리로 끌려가지 않게 한다.
		if msg != wmKeyDown && msg != wmChar && w.ime.active {
			commitIMEComposition(hwnd)
		}
	case wmUndo, emUndo:
		if w.undoIMEInput(hwnd) {
			return true, 1
		}
	case emCanUndo:
		if w.canUndoIMEInput(hwnd) {
			return true, 1
		}
	}
	return false, lParam
}

// finishComposition은 진행 중인 IME 조합을 확정한다. 프로그램이 입력창 내용이나 캐럿을 바꾸기 전에 부른다.
func (w *Window) finishComposition() {
	if w.ime.active && w.editPrompt != 0 {
		commitIMEComposition(w.editPrompt)
	}
}

// imeStart는 조합을 시작한다. 선택된 글자가 있으면 지우고 그 자리에서 조합한다.
func (w *Window) imeStart(hwnd uintptr) {
	w.beginIMEUndo(hwnd)
	start, end := editSelection(hwnd)
	if end > start {
		replaceEditRange(hwnd, start, end, nil)
	}
	w.ime = imeInline{active: true, start: start}
}

// onIMEComposition은 WM_IME_COMPOSITION에서 확정 글자와 조합 글자를 읽어 입력창에 반영한다.
// DefWindowProc로 넘기지 않으므로 WM_IME_CHAR는 생기지 않는다.
func (w *Window) onIMEComposition(hwnd uintptr, lParam uintptr) {
	himc, _, _ := procImmGetContext.Call(hwnd)
	if himc == 0 {
		return
	}
	defer procImmReleaseContext.Call(hwnd, himc)
	var result, comp []uint16
	hasResult := lParam&gcsResultStr != 0
	// 확정 글자도 조합 글자도 알리지 않는 메시지는 조합 취소(lParam 0)이거나 캐럿 이동이다. 어느 쪽이든
	// IME가 지금 가진 조합 글자를 읽어 맞추면 된다. 취소면 빈 글자라 조합 글자가 지워진다.
	hasComp := lParam&gcsCompStr != 0 || !hasResult
	if hasResult {
		result = imeString(himc, gcsResultStr)
	}
	if hasComp {
		comp = imeString(himc, gcsCompStr)
	}
	cursor := -1
	if lParam&gcsCursorPos != 0 {
		if n, _, _ := procImmGetCompositionStringW.Call(himc, gcsCursorPos, 0, 0); int32(uint32(n)) >= 0 {
			cursor = int(int32(uint32(n)))
		}
	}
	w.applyComposition(hwnd, result, hasResult, comp, hasComp, cursor)
	w.placeCandidateWindow(hwnd, himc)
}

// applyComposition은 확정 글자(result)를 보통 글자로 넣고, 그 뒤에 조합 글자(comp)를 넣는다. cursor는
// 조합 글자 안의 캐럿 위치이며, 음수면 조합 글자 끝이다. 한국어 IME는 앞 음절 확정과 다음 음절 조합을
// 한 메시지로 보낸다.
func (w *Window) applyComposition(hwnd uintptr, result []uint16, hasResult bool, comp []uint16, hasComp bool, cursor int) {
	if !w.ime.active {
		if hasResult && w.ime.ended {
			w.commitLateResult(hwnd, result)
			hasResult = false
		}
		if !hasResult && len(comp) == 0 {
			// 조합 밖에서 온 빈 조합 글자(취소 뒤 알림 등)는 바꿀 것이 없다.
			return
		}
		w.imeStart(hwnd)
	}
	defer w.noteIMEEdit(hwnd)
	// 지난 밑줄이 있던 줄은 글자를 바꾸기 전에 구해 둔다. 바꾼 뒤에는 줄바꿈이 달라질 수 있다.
	oldLines, oldOK := imeLinesRect(hwnd, w.ime.start, len(w.ime.text))
	start, end := w.imeRange(hwnd)
	if hasResult {
		replaceEditRange(hwnd, start, end, result)
		start += len(result)
		end = start
		w.ime.text = nil
	}
	if hasComp {
		replaceEditRange(hwnd, start, end, comp)
		w.ime.text = append([]uint16(nil), comp...)
		caret := start + len(comp)
		if cursor >= 0 && cursor <= len(comp) {
			caret = start + cursor
		}
		setEditSelection(hwnd, caret, caret)
	}
	w.ime.start = start
	// 바뀐 글자 줄을 입력창이 다시 그린 뒤 WM_PAINT에서 밑줄을 긋는다. 지난 밑줄도 이때 지워진다.
	// 입력창 전체를 다시 그리면 글자를 칠 때마다 모든 줄이 깜빡이므로 조합 글자가 있던 줄과 지금 있는 줄만 그린다.
	newLines, newOK := imeLinesRect(hwnd, w.ime.start, len(w.ime.text))
	invalidateEditLines(hwnd, oldLines, oldOK, newLines, newOK)
}

// imeEnd는 조합을 끝낸다. 남은 밑줄을 지우려고 조합 글자가 있던 줄을 다시 그린다. 확정되지 않은 조합 글자가 남아
// 있으면 그 자리를 기억해 두고, 뒤늦게 오는 확정 글자가 그 자리를 바꾸게 한다(imeInline.ended).
// 확정 글자가 오지 않으면 조합 글자는 입력한 그대로 남는다.
func (w *Window) imeEnd(hwnd uintptr) {
	hadUnderline := w.ime.active && len(w.ime.text) > 0
	lines, ok := imeLinesRect(hwnd, w.ime.start, len(w.ime.text))
	wasActive := w.ime.active
	if wasActive && len(w.ime.text) > 0 {
		w.ime = imeInline{start: w.ime.start, text: w.ime.text, ended: true}
	} else {
		w.ime = imeInline{}
	}
	if wasActive {
		// 조합 없이 온 END는 기록하지 않는다. 그사이 일반 키로 친 글자까지 IME 입력 묶음에 들어가지 않게 한다.
		w.noteIMEEdit(hwnd)
	}
	if hadUnderline {
		invalidateEditLines(hwnd, lines, ok, lines, ok)
	}
}

// commitLateResult는 조합이 끝난 뒤 늦게 온 확정 글자로 남아 있던 조합 글자를 바꾼다. 사용자의 캐럿과
// 선택 영역은 그대로 둔다(조합 중 다른 곳을 클릭했으면 캐럿은 그곳에 있다). 그사이 프로그램이 내용을
// 바꿔 조합 글자가 기억한 자리에 없으면 확정 글자를 버린다. 화면에 보이던 조합 글자가 이미 남아 있으므로,
// 캐럿 자리에 넣으면 같은 글자가 두 번 들어가기 때문이다.
func (w *Window) commitLateResult(hwnd uintptr, result []uint16) {
	tail := w.ime
	oldLines, oldOK := imeLinesRect(hwnd, tail.start, len(tail.text))
	w.ime = imeInline{}
	full := editTextUTF16(hwnd)
	s, n := tail.start, len(tail.text)
	if s < 0 || s+n > len(full) || !equalUTF16(full[s:s+n], tail.text) {
		return
	}
	if equalUTF16(result, tail.text) {
		return
	}
	selStart, selEnd := editSelection(hwnd)
	replaceEditRange(hwnd, s, s+n, result)
	delta := len(result) - n
	moved := func(pos int) int {
		switch {
		case pos >= s+n:
			return pos + delta
		case pos > s:
			return s + len(result)
		}
		return pos
	}
	setEditSelection(hwnd, moved(selStart), moved(selEnd))
	w.noteIMEEdit(hwnd)
	newLines, newOK := imeLinesRect(hwnd, s, len(result))
	invalidateEditLines(hwnd, oldLines, oldOK, newLines, newOK)
}

// beginIMEUndo는 IME 입력을 시작할 때 되돌릴 내용을 기억한다. 지난 IME 입력 바로 뒤에 이어서 입력하면
// 처음 기억한 내용을 그대로 둬서, 이어 쓴 음절을 한 번에 되돌린다.
func (w *Window) beginIMEUndo(hwnd uintptr) {
	cur := editTextUTF16(hwnd)
	u := &w.imeUndo
	if u.run && !u.undone && equalUTF16(cur, u.after) {
		return
	}
	s, e := editSelection(hwnd)
	*u = imeUndoState{run: true, before: cur, after: cur, beforeSel: [2]int{s, e}, afterSel: [2]int{s, e}}
}

// noteIMEEdit는 IME가 입력창을 바꾼 뒤의 내용을 기록한다.
func (w *Window) noteIMEEdit(hwnd uintptr) {
	u := &w.imeUndo
	if !u.run {
		return
	}
	u.after = editTextUTF16(hwnd)
	s, e := editSelection(hwnd)
	u.afterSel = [2]int{s, e}
	u.undoable = !equalUTF16(u.before, u.after)
	u.undone = false
}

// canUndoIMEInput은 지금 Ctrl+Z가 IME 입력을 되돌릴(또는 다시 실행할) 수 있는지 알려 준다. IME 입력 뒤에
// 다른 방법으로 내용이 바뀌었으면 거짓이고, 그때는 EDIT의 실행 취소를 쓴다.
func (w *Window) canUndoIMEInput(hwnd uintptr) bool {
	u := &w.imeUndo
	return u.undoable && !w.ime.active && equalUTF16(editTextUTF16(hwnd), u.after)
}

// undoIMEInput은 IME로 입력한 글자를 되돌린다. 되돌린 뒤 한 번 더 부르면 다시 실행한다.
func (w *Window) undoIMEInput(hwnd uintptr) bool {
	if !w.canUndoIMEInput(hwnd) {
		if !w.ime.active {
			// IME 입력 뒤에 내용이 다른 방법으로 바뀌었다. 이 기록은 더 쓰지 않는다.
			w.imeUndo.undoable = false
		}
		return false
	}
	u := &w.imeUndo
	w.ime = imeInline{}
	replaceEditText(hwnd, u.after, u.before)
	setEditSelection(hwnd, u.beforeSel[0], u.beforeSel[1])
	procSendMessageW.Call(hwnd, emScrollCaret, 0, 0)
	u.before, u.after = u.after, u.before
	u.beforeSel, u.afterSel = u.afterSel, u.beforeSel
	u.undone = !u.undone
	procInvalidateRect.Call(hwnd, 0, 0)
	return true
}

// replaceEditText는 입력창 내용 cur를 want로 바꾼다. 스크롤이 튀지 않도록 앞뒤의 같은 부분은 두고
// 달라진 가운데만 바꾼다.
func replaceEditText(hwnd uintptr, cur, want []uint16) {
	p := 0
	for p < len(cur) && p < len(want) && cur[p] == want[p] {
		p++
	}
	q := 0
	for q < len(cur)-p && q < len(want)-p && cur[len(cur)-1-q] == want[len(want)-1-q] {
		q++
	}
	replaceEditRange(hwnd, p, len(cur)-q, want[p:len(want)-q])
}

// imeRange는 지금 입력창에 들어가 있는 조합 글자의 범위다. 프로그램이 내용을 바꿔 조합 글자가 기억한
// 자리에 없으면 현재 선택 영역(캐럿)을 쓴다.
func (w *Window) imeRange(hwnd uintptr) (int, int) {
	if n := len(w.ime.text); n > 0 {
		full := editTextUTF16(hwnd)
		if s := w.ime.start; s >= 0 && s+n <= len(full) && equalUTF16(full[s:s+n], w.ime.text) {
			return s, s + n
		}
		w.ime.text = nil
	}
	return editSelection(hwnd)
}

// drawIMEUnderline은 입력창 위에 조합 글자 밑줄을 그린다. 입력창이 자기 내용을 그린 뒤에 불러야 한다.
func (w *Window) drawIMEUnderline(hwnd uintptr) {
	if !w.ime.active || len(w.ime.text) == 0 {
		return
	}
	hdc, _, _ := procGetDC.Call(hwnd)
	if hdc == 0 {
		return
	}
	defer procReleaseDC.Call(hwnd, hdc)
	// 깜박이는 캐럿은 XOR로 그려지므로, 그 위에 덧그리면 캐럿이 꺼질 때 밑줄 일부가 깨진다.
	procHideCaret.Call(hwnd)
	paintIMEUnderline(hdc, hwnd, w.ime.start, w.ime.text, imeUnderlineThickness(w.dpi), imeUnderlineColor)
	procShowCaret.Call(hwnd)
}

// imeUnderlineThickness는 밑줄 굵기(픽셀)다. 96 DPI에서 1px이고 배율에 맞춰 굵어진다.
func imeUnderlineThickness(dpi int32) int32 {
	if t := win32.ScaleDPI(1, dpi); t > 1 {
		return t
	}
	return 1
}

// paintIMEUnderline은 hdc에 입력창 hwnd의 글자 [start, start+len(text)) 아래 color(COLORREF) 밑줄을
// 긋는다. 여러 줄에 걸친 조합도 글자마다 위치를 구해 그린다. 입력창의 글자 영역 밖으로는 그리지 않는다.
func paintIMEUnderline(hdc, hwnd uintptr, start int, text []uint16, thick int32, color uintptr) {
	font, _, _ := procSendMessageW.Call(hwnd, wmGetFont, 0, 0)
	saved, _, _ := procSaveDC.Call(hdc)
	defer procRestoreDC.Call(hdc, saved)
	if font != 0 {
		procSelectObject.Call(hdc, font)
	}
	var tm textMetricW
	procGetTextMetricsW.Call(hdc, uintptr(unsafe.Pointer(&tm)))
	var fr win32.Rect
	procSendMessageW.Call(hwnd, emGetRect, 0, uintptr(unsafe.Pointer(&fr)))
	if fr.Width() > 0 && fr.Height() > 0 {
		procIntersectClipRect.Call(hdc, uintptr(fr.Left), uintptr(fr.Top), uintptr(fr.Right), uintptr(fr.Bottom))
	}
	brush, _, _ := procCreateSolidBrush.Call(color)
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)

	// 밑줄은 글자 기준선 바로 아래, 아래 여백 안에 둔다.
	gap := tm.tmDescent / 3
	if gap < 1 {
		gap = 1
	}
	underY := tm.tmAscent + gap
	if underY+thick > tm.tmHeight {
		underY = tm.tmHeight - thick
	}
	for i := 0; i < len(text); {
		n := 1
		if text[i] >= 0xD800 && text[i] <= 0xDBFF && i+1 < len(text) {
			n = 2 // 서로게이트 쌍은 한 글자다
		}
		pos, _, _ := procSendMessageW.Call(hwnd, emPosFromChar, uintptr(start+i), 0)
		if uint32(pos) != 0xFFFFFFFF {
			x := int32(int16(pos & 0xFFFF))
			y := int32(int16((pos >> 16) & 0xFFFF))
			var sz struct{ cx, cy int32 }
			procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&text[i])), uintptr(n), uintptr(unsafe.Pointer(&sz)))
			r := win32.Rect{Left: x, Top: y + underY, Right: x + sz.cx, Bottom: y + underY + thick}
			procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), brush)
		}
		i += n
	}
}

// imeLinesRect는 입력창 hwnd에서 글자 [start, start+n)이 놓인 줄들의 영역(클라이언트 좌표)이다. 줄의
// 왼쪽 끝부터 오른쪽 끝까지다. 글자가 없거나 위치를 알 수 없으면 false다.
func imeLinesRect(hwnd uintptr, start, n int) (win32.Rect, bool) {
	if n <= 0 || start < 0 {
		return win32.Rect{}, false
	}
	first, _, _ := procSendMessageW.Call(hwnd, emPosFromChar, uintptr(start), 0)
	last, _, _ := procSendMessageW.Call(hwnd, emPosFromChar, uintptr(start+n-1), 0)
	if uint32(first) == 0xFFFFFFFF || uint32(last) == 0xFFFFFFFF {
		return win32.Rect{}, false
	}
	var fr win32.Rect
	procSendMessageW.Call(hwnd, emGetRect, 0, uintptr(unsafe.Pointer(&fr)))
	if fr.Width() <= 0 {
		return win32.Rect{}, false
	}
	top := int32(int16((first >> 16) & 0xFFFF))
	bottom := int32(int16((last >> 16) & 0xFFFF))
	if bottom < top {
		top, bottom = bottom, top
	}
	return win32.Rect{Left: fr.Left, Top: top, Right: fr.Right, Bottom: bottom + editLineHeight(hwnd)}, true
}

// invalidateEditLines는 입력창의 두 줄 영역을 합쳐 배경을 지우지 않고 다시 그리게 한다. 입력창은 글자 줄을
// 불투명하게 그리므로 배경을 지울 필요가 없다. 둘 다 알 수 없으면 입력창 전체를 다시 그린다.
func invalidateEditLines(hwnd uintptr, a win32.Rect, aOK bool, b win32.Rect, bOK bool) {
	switch {
	case aOK && bOK:
		u := win32.Rect{Left: min(a.Left, b.Left), Top: min(a.Top, b.Top), Right: max(a.Right, b.Right), Bottom: max(a.Bottom, b.Bottom)}
		procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&u)), 0)
	case aOK:
		procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&a)), 0)
	case bOK:
		procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&b)), 0)
	default:
		procInvalidateRect.Call(hwnd, 0, 0)
	}
}

// editLineHeight는 입력창 글꼴의 줄 높이(픽셀)다. 알 수 없으면 16이다.
func editLineHeight(hwnd uintptr) int32 {
	lineH := int32(16)
	if hdc, _, _ := procGetDC.Call(hwnd); hdc != 0 {
		font, _, _ := procSendMessageW.Call(hwnd, wmGetFont, 0, 0)
		old, _, _ := procSelectObject.Call(hdc, font)
		var tm textMetricW
		procGetTextMetricsW.Call(hdc, uintptr(unsafe.Pointer(&tm)))
		procSelectObject.Call(hdc, old)
		procReleaseDC.Call(hwnd, hdc)
		if tm.tmHeight > 0 {
			lineH = tm.tmHeight
		}
	}
	return lineH
}

// placeCandidateWindow는 한자 변환 같은 후보 창을 조합 글자 바로 아래에 띄운다. 조합을 직접 그리므로
// 입력창이 후보 창 위치를 알려 주지 못하기 때문이다.
func (w *Window) placeCandidateWindow(hwnd, himc uintptr) {
	if !w.ime.active || procImmSetCandidateWindow.Find() != nil {
		return
	}
	pos, _, _ := procSendMessageW.Call(hwnd, emPosFromChar, uintptr(w.ime.start), 0)
	if uint32(pos) == 0xFFFFFFFF {
		return
	}
	lineH := editLineHeight(hwnd)
	cf := candidateForm{dwStyle: cfsCandidatePos}
	cf.ptCurrentPos.x = int32(int16(pos & 0xFFFF))
	cf.ptCurrentPos.y = int32(int16((pos>>16)&0xFFFF)) + lineH
	procImmSetCandidateWindow.Call(himc, uintptr(unsafe.Pointer(&cf)))
}

func imeString(himc, kind uintptr) []uint16 {
	n, _, _ := procImmGetCompositionStringW.Call(himc, kind, 0, 0)
	bytes := int32(uint32(n))
	if bytes <= 0 {
		return nil
	}
	buf := make([]uint16, bytes/2)
	procImmGetCompositionStringW.Call(himc, kind, uintptr(unsafe.Pointer(&buf[0])), uintptr(bytes))
	return buf
}

func editSelection(hwnd uintptr) (int, int) {
	var start, end uint32
	procSendMessageW.Call(hwnd, emGetSel, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end)))
	return int(start), int(end)
}

func setEditSelection(hwnd uintptr, start, end int) {
	procSendMessageW.Call(hwnd, emSetSel, uintptr(start), uintptr(end))
}

// replaceEditRange는 입력창의 [start, end)를 text로 바꾼다. EDIT의 실행 취소 기록에는 넣지 않는다.
// IME 입력의 실행 취소는 imeUndoState가 맡는다.
func replaceEditRange(hwnd uintptr, start, end int, text []uint16) {
	setEditSelection(hwnd, start, end)
	buf := make([]uint16, len(text)+1)
	copy(buf, text)
	procSendMessageW.Call(hwnd, emReplaceSel, 0, uintptr(unsafe.Pointer(&buf[0])))
}

func editTextUTF16(hwnd uintptr) []uint16 {
	n, _, _ := procGetWindowTextLenW.Call(hwnd)
	if n == 0 {
		return nil
	}
	buf := make([]uint16, n+1)
	got, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return buf[:got]
}

func equalUTF16(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
