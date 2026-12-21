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
	other.Name = "검색"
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
