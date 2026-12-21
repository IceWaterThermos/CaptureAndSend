//go:build windows

package aichat

import (
	"runtime"
	"syscall"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// newHiddenEdit는 화면에 보이지 않는 여러 줄 EDIT 컨트롤을 만든다(WS_VISIBLE 없음).
func newHiddenEdit(t *testing.T) uintptr {
	t.Helper()
	cls, _ := syscall.UTF16PtrFromString("EDIT")
	const wsPopup = 0x80000000
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), 0,
		wsPopup|esMultiline|esAutoVScroll|esWantReturn, 0, 0, 400, 120, 0, 0, hInst, 0)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW(EDIT): %v", err)
	}
	t.Cleanup(func() { procDestroyWindow.Call(hwnd) })
	return hwnd
}

func u16(s string) []uint16 { return utf16.Encode([]rune(s)) }

func mustText(t *testing.T, hwnd uintptr, want string, wantCaret int) {
	t.Helper()
	if got := getText(hwnd); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if s, e := editSelection(hwnd); s != wantCaret || e != wantCaret {
		t.Fatalf("selection = %d..%d, want caret at %d", s, e, wantCaret)
	}
}

// 한국어 IME 순서(ㅎ → 하 → 한 → 확정 "한" + 조합 "ㄱ" → 지움 → 끝)대로 조합 글자가 선택 영역 없이
// 들어가고, 확정된 글자만 남는다.
func TestPromptIMECompositionKeepsTextUnselected(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "메모: ")
	setEditSelection(edit, 4, 4)
	w := &Window{}

	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("ㅎ"), true, -1)
	mustText(t, edit, "메모: ㅎ", 5)
	w.applyComposition(edit, nil, false, u16("하"), true, -1)
	w.applyComposition(edit, nil, false, u16("한"), true, -1)
	mustText(t, edit, "메모: 한", 5)
	if w.ime.start != 4 || string(utf16.Decode(w.ime.text)) != "한" {
		t.Fatalf("composition = %d %q, want 4 \"한\"", w.ime.start, string(utf16.Decode(w.ime.text)))
	}

	// 다음 음절을 치면 앞 음절 확정과 새 조합이 한 메시지로 온다.
	w.applyComposition(edit, u16("한"), true, u16("ㄱ"), true, -1)
	mustText(t, edit, "메모: 한ㄱ", 6)
	if w.ime.start != 5 {
		t.Fatalf("composition must move past the committed syllable, start=%d", w.ime.start)
	}
	// 지움 키로 조합 글자를 모두 지우면 빈 조합 문자열이 온다.
	w.applyComposition(edit, nil, false, nil, true, -1)
	mustText(t, edit, "메모: 한", 5)
	w.imeEnd(edit)
	if w.ime.active || len(w.ime.text) != 0 {
		t.Fatal("ending the composition must clear its state")
	}
}

// 선택한 글자 위에서 조합을 시작하면 선택한 글자를 지우고 그 자리에서 조합한다.
func TestPromptIMECompositionReplacesSelection(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "abcd")
	setEditSelection(edit, 1, 3)
	w := &Window{}
	w.imeStart(edit)
	mustText(t, edit, "ad", 1)
	w.applyComposition(edit, nil, false, u16("가"), true, -1)
	mustText(t, edit, "a가d", 2)
	w.applyComposition(edit, u16("가"), true, nil, false, -1)
	mustText(t, edit, "a가d", 2)
	w.imeEnd(edit)
}

// 조합 중에 프로그램이 내용을 바꿔 조합 글자가 기억한 자리에 없으면, 옛 자리를 덮어쓰지 않고 캐럿에서 이어 간다.
func TestPromptIMECompositionSurvivesProgramTextChange(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	w := &Window{}
	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("가"), true, -1)
	setText(edit, "new text")
	setEditSelection(edit, 8, 8)
	w.applyComposition(edit, nil, false, u16("나"), true, -1)
	mustText(t, edit, "new text나", 9)
	w.imeEnd(edit)
}

// 조합 창 표시는 끄고 넘기며, 조합 메시지는 직접 처리해 기본 처리(반전 표시)로 넘기지 않는다.
func TestPromptIMEMessageRouting(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	w := &Window{}
	handled, lp := w.handlePromptIME(edit, wmImeSetContext, 0xC000000F)
	if handled || lp != 0x4000000F {
		t.Fatalf("WM_IME_SETCONTEXT: handled=%v lParam=%#x, want pass-through without the composition window flag", handled, lp)
	}
	for _, msg := range []uint32{wmImeStartComposition, wmImeEndComposition} {
		if handled, _ := w.handlePromptIME(edit, msg, 0); !handled {
			t.Fatalf("message %#x must be handled here", msg)
		}
	}
	if handled, _ := w.handlePromptIME(edit, wmKeyDown, 0); handled {
		t.Fatal("other messages must reach the edit control")
	}
}

// 밑줄은 조합 글자 바로 아래에만 그린다. 화면에 띄우지 않고 메모리 DC에 그려 확인한다.
func TestPaintIMEUnderlineCoversOnlyComposedText(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "ab가c")
	const bw, bh = 400, 120
	memDC, _, _ := procCreateCompatibleDC.Call(0)
	defer procDeleteDC.Call(memDC)
	hbm, bits, err := createTopDownDIB(memDC, bw, bh)
	if err != nil {
		t.Fatal(err)
	}
	defer procDeleteObject.Call(hbm)
	old, _, _ := procSelectObject.Call(memDC, hbm)
	defer procSelectObject.Call(memDC, old)
	pix := unsafe.Slice((*byte)(bits), bw*bh*4)
	for i := range pix {
		pix[i] = 0
	}

	const red = 0x000000FF // COLORREF RGB(255, 0, 0)
	paintIMEUnderline(memDC, edit, 2, u16("가"), 2, red)
	procGdiFlush.Call()

	posX := func(i int) int32 {
		p, _, _ := procSendMessageW.Call(edit, emPosFromChar, uintptr(i), 0)
		return int32(int16(p & 0xFFFF))
	}
	x0, x1 := posX(2), posX(3)
	minX, maxX, rows := int32(bw), int32(-1), map[int]bool{}
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			i := (y*bw + x) * 4
			if pix[i+2] == 0xFF && pix[i+1] == 0 && pix[i] == 0 {
				rows[y] = true
				if int32(x) < minX {
					minX = int32(x)
				}
				if int32(x) > maxX {
					maxX = int32(x)
				}
			}
		}
	}
	if len(rows) != 2 {
		t.Fatalf("underline must be 2px thick, got %d rows", len(rows))
	}
	if minX != x0 || maxX != x1-1 {
		t.Fatalf("underline spans x %d..%d, want %d..%d (under the composed character only)", minX, maxX, x0, x1-1)
	}
}

// 한국어 IME 중에는 WM_IME_ENDCOMPOSITION을 확정 글자보다 먼저 보내는 것이 있다. 뒤늦은 확정 글자는
// 남아 있던 조합 글자 자리를 바꿔야 하고, 같은 음절이 두 번 들어가면 안 된다. 조합 중 다른 곳을
// 클릭했으면 캐럿은 클릭한 곳에 남는다.
func TestPromptIMELateResultAfterEndReplacesComposition(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "ab ")
	setEditSelection(edit, 3, 3)
	w := &Window{}

	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("가"), true, -1)
	w.imeEnd(edit)
	mustText(t, edit, "ab 가", 4)
	w.applyComposition(edit, u16("가"), true, nil, false, -1)
	mustText(t, edit, "ab 가", 4)

	// 조합 중 앞쪽을 클릭한 경우: 확정 글자는 조합 자리에 들어가고 캐럿은 클릭한 곳에 있다.
	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("ㄴ"), true, -1)
	w.imeEnd(edit)
	setEditSelection(edit, 1, 1)
	w.applyComposition(edit, u16("나"), true, nil, false, -1)
	mustText(t, edit, "ab 가나", 1)
	if w.ime.active || w.ime.ended {
		t.Fatal("the late result must clear the ended composition")
	}

	// 확정 글자보다 먼저 사용자가 입력을 이어 가면 남은 자리는 버리고, 확정 글자는 캐럿 자리에 들어간다.
	setEditSelection(edit, 5, 5)
	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("다"), true, -1)
	w.imeEnd(edit)
	if handled, _ := w.handlePromptIME(edit, wmKeyDown, 0); handled || w.ime.ended {
		t.Fatalf("a key press must drop the ended composition (handled=%v ended=%v)", handled, w.ime.ended)
	}
}

// 프로그램이 내용을 바꿔 남은 조합 글자가 기억한 자리에 없으면, 뒤늦은 확정 글자를 캐럿 자리에 넣지
// 않는다. 화면에 보이던 조합 글자가 이미 남아 있어 같은 음절이 두 번 들어가기 때문이다.
func TestPromptIMELateResultDroppedAfterProgramChange(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "x")
	setEditSelection(edit, 1, 1)
	w := &Window{}
	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("가"), true, -1)
	w.imeEnd(edit)
	setText(edit, "#1 : x가")
	setEditSelection(edit, 7, 7)
	w.applyComposition(edit, u16("가"), true, nil, false, -1)
	mustText(t, edit, "#1 : x가", 7)
}

// 조합을 취소하면(일본어·중국어 IME의 Esc 등) IME가 빈 조합 글자를 알리고, 조합 글자가 지워진다.
func TestPromptIMECancelRemovesComposition(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "ab")
	setEditSelection(edit, 2, 2)
	w := &Window{}
	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("かん"), true, -1)
	w.applyComposition(edit, nil, false, nil, true, -1) // lParam 0: onIMEComposition이 빈 조합 글자로 바꿔 넘긴다
	w.imeEnd(edit)
	mustText(t, edit, "ab", 2)
	if w.ime.ended {
		t.Fatal("a cancelled composition must not leave an ended range")
	}
	// 조합 밖에서 온 빈 알림은 선택한 글자를 지우지 않는다.
	setEditSelection(edit, 0, 2)
	w.applyComposition(edit, nil, false, nil, true, -1)
	if getText(edit) != "ab" {
		t.Fatalf("an empty notification outside a composition changed the text: %q", getText(edit))
	}
}

// IME로 이어서 입력한 음절은 Ctrl+Z 한 번에 되돌아가고, 한 번 더 누르면 다시 실행된다. IME 입력 뒤에
// 다른 방법으로 내용이 바뀌면 이 기록은 쓰지 않는다(EDIT의 실행 취소에 맡긴다).
func TestPromptIMEUndoRevertsTypedRun(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "abc ")
	setEditSelection(edit, 4, 4)
	w := &Window{}

	type step struct {
		res, comp string
	}
	w.imeStart(edit)
	for _, st := range []step{{"", "ㅎ"}, {"", "하"}, {"", "한"}, {"한", "ㄱ"}, {"", "그"}, {"", "글"}, {"글", ""}} {
		w.applyComposition(edit, u16(st.res), st.res != "", u16(st.comp), true, -1)
	}
	w.imeEnd(edit)
	// 다음 단어를 이어서 입력한다(새 조합이지만 같은 실행 취소 묶음).
	w.imeStart(edit)
	w.applyComposition(edit, nil, false, u16("말"), true, -1)
	w.applyComposition(edit, u16("말"), true, nil, false, -1)
	w.imeEnd(edit)
	mustText(t, edit, "abc 한글말", 7)

	if handled, lp := w.handlePromptIME(edit, emCanUndo, 0); !handled || lp != 1 {
		t.Fatalf("EM_CANUNDO = handled %v, %d; want 1", handled, lp)
	}
	if handled, _ := w.handlePromptIME(edit, wmUndo, 0); !handled {
		t.Fatal("WM_UNDO must undo the IME input")
	}
	mustText(t, edit, "abc ", 4)
	if !w.undoIMEInput(edit) {
		t.Fatal("a second undo must redo")
	}
	mustText(t, edit, "abc 한글말", 7)

	// IME 입력 뒤에 다른 글자를 치면 IME 기록으로 되돌리지 않는다.
	setEditSelection(edit, 7, 7)
	procSendMessageW.Call(edit, wmChar, 'x', 0)
	if w.undoIMEInput(edit) || w.canUndoIMEInput(edit) {
		t.Fatal("the IME undo record must not apply after other typing")
	}
	if getText(edit) != "abc 한글말x" {
		t.Fatalf("text = %q", getText(edit))
	}
}

// 되돌린 뒤 다시 IME로 입력하면 새 실행 취소 묶음이 시작된다.
func TestPromptIMEUndoStartsNewRunAfterUndo(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "")
	w := &Window{}
	w.imeStart(edit)
	w.applyComposition(edit, u16("가"), true, nil, false, -1)
	w.imeEnd(edit)
	if !w.undoIMEInput(edit) {
		t.Fatal("undo failed")
	}
	mustText(t, edit, "", 0)
	w.imeStart(edit)
	w.applyComposition(edit, u16("나"), true, nil, false, -1)
	w.imeEnd(edit)
	if !w.undoIMEInput(edit) {
		t.Fatal("undo of the new run failed")
	}
	mustText(t, edit, "", 0)
}
