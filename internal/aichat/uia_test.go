//go:build windows

package aichat

import (
	"testing"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// Claude 앱 입력란을 UI Automation으로 읽었을 때와 같은 값이다.
var claudeComposer = uiaElementInfo{
	ControlType: uiaControlTypeEdit, Name: "프롬프트", ClassName: "tiptap ProseMirror",
	Rect: win32.Rect{Left: 703, Top: 1319, Right: 1419, Bottom: 1341}, Focusable: true,
}

// Antigravity 앱 입력란을 읽었을 때와 같은 값이다(클래스는 앞부분만).
var antigravityComposer = uiaElementInfo{
	ControlType: uiaControlTypeComboBox, Name: "Message input", ClassName: "max-h-[300px] rounded-md cursor-text",
	Rect: win32.Rect{Left: 1245, Top: 1000, Right: 2004, Bottom: 1040}, Focusable: true, Editable: true,
}

// 글을 쓸 수 있는 콤보 상자는 입력란이고, 고르기만 하는 콤보 상자는 입력란이 아니다.
func TestEditableComboBoxIsInput(t *testing.T) {
	p, ok := inputIdentity(antigravityComposer)
	if !ok || p.ControlType != uiaControlTypeComboBox || !matchesInput(antigravityComposer, p) {
		t.Fatalf("Antigravity composer must give a usable identity: %+v ok=%v", p, ok)
	}
	list := antigravityComposer
	list.Editable = false
	if _, ok := inputIdentity(list); ok {
		t.Fatal("a drop-down list that takes no text is not an input box")
	}
	for _, tc := range []struct{ readOnly, known, hasText, want bool }{
		{false, true, true, true},   // 글을 쓰는 칸
		{false, true, false, false}, // Chromium의 고르기만 하는 목록: 값은 고칠 수 있다고 답하지만 글 패턴이 없다
		{true, true, true, false},   // 읽기 전용
		{false, false, true, false}, // 값의 속성을 읽지 못했다
	} {
		if got := comboTakesText(tc.readOnly, tc.known, tc.hasText); got != tc.want {
			t.Errorf("comboTakesText(%v, %v, %v) = %v, want %v", tc.readOnly, tc.known, tc.hasText, got, tc.want)
		}
	}
}

// 붙여넣으면 칸이 커지고 안내 글이 바뀔 수 있다. 그래도 같은 칸으로 보되, 다른 자리의 같은 종류 칸은 받지 않는다.
func TestSameInputAfterPaste(t *testing.T) {
	before := uiaElementInfo{ControlType: uiaControlTypeEdit, Name: "무엇이든 요청하세요", ClassName: "ProseMirror",
		Rect: win32.Rect{Left: 929, Top: 1006, Right: 1592, Bottom: 1046}, Focusable: true}
	p, _ := inputIdentity(before)
	grown := before
	grown.Name, grown.Rect.Top = "", 860
	if !isSameInput(grown, p, before) {
		t.Error("the box that grew and lost its placeholder is still the same box")
	}
	moved := before
	moved.Rect = win32.Rect{Left: 929, Top: 400, Right: 1592, Bottom: 440}
	if !isSameInput(moved, p, before) {
		t.Error("a box that keeps its name is the same box wherever it moves")
	}
	other := moved
	other.Name = "메시지 편집"
	if isSameInput(other, p, before) {
		t.Error("another box of the same kind elsewhere must not get Enter")
	}
	terminal := before
	terminal.ClassName = "xterm-helper-textarea"
	if isSameInput(terminal, p, before) {
		t.Error("a box of another class must not get Enter")
	}
}

// 안내 글을 이름으로 내주는 앱(Codex)에서는 입력란의 이름이 화면 상태에 따라 바뀐다.
func TestInputIsFoundAfterItsNameChanges(t *testing.T) {
	window := win32.Rect{Left: 0, Top: 0, Right: 2560, Bottom: 1400}
	box := uiaElementInfo{ControlType: uiaControlTypeEdit, Name: "무엇이든 요청하세요", ClassName: "ProseMirror",
		Rect: win32.Rect{Left: 929, Top: 1006, Right: 1592, Bottom: 1046}, Focusable: true}
	p, _ := inputIdentity(box)
	p.RelX, p.RelY = 0.2, 0.5
	renamed := box
	renamed.Name = "Codex와 함께 작업하세요"
	if !matchesInput(renamed, p) {
		t.Fatal("the same box with another placeholder must still match")
	}
	focused := renamed
	focused.ClassName += " ProseMirror-focused"
	moved := renamed
	moved.Rect = win32.Rect{Left: 400, Top: 700, Right: 1100, Bottom: 740}
	at, away := point{x: 1000, y: 1020}, point{x: 2000, y: 300}
	for _, c := range []struct {
		name  string
		cands []uiaElementInfo
		hint  point
		want  int
	}{
		{"only box, moved", []uiaElementInfo{moved}, at, 0},
		{"the saved name wins over the saved spot", []uiaElementInfo{renamed, func() uiaElementInfo { b := moved; b.Name = box.Name; return b }()}, at, 1},
		{"two renamed boxes, one at the saved spot", []uiaElementInfo{moved, renamed}, at, 1},
		{"the box at the saved spot has the focus", []uiaElementInfo{moved, focused}, at, 1},
		{"two renamed boxes, none at the saved spot", []uiaElementInfo{moved, renamed}, away, -1},
	} {
		if got := chooseInput(c.cands, p, window, c.hint); got != c.want {
			t.Errorf("%s: chooseInput = %d, want %d", c.name, got, c.want)
		}
	}
	// 누른 뒤의 포커스는 이름이 같거나 누른 지점을 품은 칸에 있어야 한다. 같은 종류의 다른 칸은 받지 않는다.
	if !isClickedInput(focused, p, at) || isClickedInput(moved, p, at) {
		t.Error("only the box under the click counts when the name has changed")
	}
	if same := box; !isClickedInput(same, p, away) {
		t.Error("a box with the saved name counts wherever the click was")
	}
	// 클래스가 없으면 이름이 유일한 단서다.
	p.ClassName, renamed.ClassName = "", ""
	if matchesInput(renamed, p) {
		t.Error("without a class, a different name means a different box")
	}
}

func TestInputIdentityAndMatch(t *testing.T) {
	p, ok := inputIdentity(claudeComposer)
	if !ok || !p.HasElement() || !matchesInput(claudeComposer, p) {
		t.Fatalf("Claude composer must give a usable identity: %+v ok=%v", p, ok)
	}
	view := uiaElementInfo{ControlType: 50033, ClassName: "View", Rect: claudeComposer.Rect}
	if _, ok := inputIdentity(view); ok {
		t.Fatal("a pane that cannot take keyboard input is not an input box")
	}
	anon := claudeComposer
	anon.Name, anon.ClassName = "", ""
	if _, ok := inputIdentity(anon); ok {
		t.Fatal("an input box without name or class cannot be told apart from others")
	}
	terminal := uiaElementInfo{ControlType: uiaControlTypeEdit, Name: "Terminal input", ClassName: "xterm-helper-textarea", Rect: claudeComposer.Rect, Focusable: true}
	if matchesInput(terminal, p) {
		t.Fatal("the terminal's text box must not count as the chat input box")
	}
	if matchesInput(claudeComposer, InputPoint{XRatio: 0.4}) {
		t.Fatal("a point without an identity matches nothing")
	}
}

func TestClickPointInRectKeepsRelativeSpot(t *testing.T) {
	rc := claudeComposer.Rect
	picked := point{x: 900, y: 1330}
	rx, ry := relativeInRect(rc, picked)
	if got := clickPointInRect(rc, rx, ry); got != picked {
		t.Fatalf("round trip = %v, want %v", got, picked)
	}
	// 옆 패널이 닫혀 입력란이 넓어지고 옮겨 갔다. 칸 안의 같은 비율 자리를 누른다.
	moved := win32.Rect{Left: 400, Top: 1300, Right: 1832, Bottom: 1344}
	got := clickPointInRect(moved, rx, ry)
	if got.x <= moved.Left || got.x >= moved.Right || got.y <= moved.Top || got.y >= moved.Bottom {
		t.Fatalf("point %v must stay inside the moved box %v", got, moved)
	}
	// 가장자리를 눌렀어도 칸 안쪽으로 둔다.
	if e := clickPointInRect(rc, 1, 1); e.x != rc.Right-3 || e.y != rc.Bottom-3 {
		t.Fatalf("edge point = %v", e)
	}
}

func TestChooseInputPicksVisibleNearestMatch(t *testing.T) {
	p, _ := inputIdentity(claudeComposer)
	p.RelX, p.RelY = 0.3, 0.5
	window := win32.Rect{Left: -8, Top: -8, Right: 2568, Bottom: 1400}
	hidden := claudeComposer
	hidden.Offscreen = true
	other := claudeComposer
	other.Name, other.ClassName = "검색", "search-box"
	far := claudeComposer
	far.Rect = win32.Rect{Left: 703, Top: 200, Right: 1419, Bottom: 222}
	near := claudeComposer
	near.Rect = win32.Rect{Left: 400, Top: 1300, Right: 1832, Bottom: 1344}
	outside := claudeComposer
	outside.Rect = win32.Rect{Left: 3000, Top: 1319, Right: 3600, Bottom: 1341}
	cands := []uiaElementInfo{hidden, other, outside, far, near}
	if i := chooseInput(cands, p, window, point{x: 1000, y: 1337}); i != 4 {
		t.Fatalf("chooseInput = %d, want the visible matching box nearest the saved spot (4)", i)
	}
	if i := chooseInput([]uiaElementInfo{hidden, other, outside}, p, window, point{x: 1000, y: 1337}); i != -1 {
		t.Fatalf("no usable box must give -1, got %d", i)
	}
}

// 클래스는 포커스 상태 토큰을 빼고 비교한다. 다른 칸의 클래스와는 같다고 보지 않는다.
func TestSameClassIgnoresFocusStateTokens(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"tiptap ProseMirror", "tiptap ProseMirror", true},
		{"tiptap ProseMirror", "tiptap ProseMirror ProseMirror-focused", true},
		{"ProseMirror-focused tiptap ProseMirror", "ProseMirror tiptap", true},
		{"inputarea monaco-mouse-cursor-text", "monaco-mouse-cursor-text inputarea focused", true},
		{"tiptap ProseMirror", "xterm-helper-textarea", false},
		{"tiptap ProseMirror", "tiptap", false},
		{"", "", true},
		{"", "focused", true},
	} {
		if got := sameClass(c.a, c.b); got != c.want {
			t.Errorf("sameClass(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	saved := InputPoint{ControlType: uiaControlTypeEdit, Name: "프롬프트", ClassName: "tiptap ProseMirror"}
	live := uiaElementInfo{ControlType: uiaControlTypeEdit, Name: "프롬프트", ClassName: "tiptap ProseMirror ProseMirror-focused"}
	if !matchesInput(live, saved) {
		t.Fatal("the focused input box must still match the saved one")
	}
}

// 앱 안의 터미널 입력칸(xterm.js)은 입력란으로 받지 않는다.
func TestIsTerminalInput(t *testing.T) {
	for _, c := range []struct {
		name, class string
		want        bool
	}{
		{"Terminal input", "xterm-helper-textarea", true},
		{"터미널 입력", "xterm-helper-textarea", true}, // Claude 앱(한국어 표시)에서 읽은 값
		{"터미널 입력", "", true},
		{"", "xterm-helper-textarea", true},
		{"terminal input", "", true},
		{"프롬프트", "tiptap ProseMirror", false},
		{"Editor content", "inputarea monaco-mouse-cursor-text", false},
		{"", "", false},
	} {
		if got := isTerminalInput(c.name, c.class); got != c.want {
			t.Errorf("isTerminalInput(%q, %q) = %v, want %v", c.name, c.class, got, c.want)
		}
	}
}
