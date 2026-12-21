//go:build windows

package aichat

import (
	"errors"
	"runtime"
	"testing"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 입력란 위치가 없으면 대상 창을 건드리거나 키를 보내기 전에 멈춘다. 앱은 맨 앞으로 올라올 때
// 마지막 포커스(터미널·편집기)로 키 입력을 보내므로, 클릭 없이 붙여넣으면 안 된다.
func TestRunPasteJobRefusesWithoutInputPoint(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	checked, err := runPasteJob(pasteJob{hwnd: edit, clipOwner: edit, target: TargetConfig{Provider: ProviderClaudeApp}, text: "hello"})
	if !errors.Is(err, errNoInputPoint) || checked {
		t.Fatalf("runPasteJob without an input box point = %v (checked %v), want errNoInputPoint", err, checked)
	}
}

// 누를 지점이 다른 창에 가려져 있으면 클릭하지 않고 false를 돌려준다. 마우스 커서도 움직이지 않는다.
func TestClickScreenPointRefusesCoveredPoint(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t) // 보이지 않는 창이라 화면의 어느 지점도 이 창이 아니다
	var before, after point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&before)))
	if clickScreenPoint(edit, point{x: 200, y: 100}) {
		t.Fatal("clickScreenPoint clicked a point that belongs to another window")
	}
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&after)))
	if before != after {
		t.Fatalf("cursor moved from %v to %v", before, after)
	}
}

func TestTitleChangeNeedsConfirm(t *testing.T) {
	for _, tc := range []struct {
		saved, live, shown string
		want               bool
	}{
		{"A — Claude", "A — Claude", "A — Claude", false}, // 그대로
		{"A — Claude", "B — Claude", "B — Claude", false}, // 알약에 이미 보인 새 대화
		{"A — Claude", "B — Claude", "A — Claude", true},  // 알약을 그린 뒤에 바뀐 대화
		{"A — Claude", "B — Claude", "", true},            // 알약에 대화가 보이지 않았다
	} {
		if got := titleChangeNeedsConfirm(tc.saved, tc.live, tc.shown); got != tc.want {
			t.Errorf("titleChangeNeedsConfirm(%q, %q, %q) = %v, want %v", tc.saved, tc.live, tc.shown, got, tc.want)
		}
	}
}

// 화면 밖 지점은 누르지 않는다. 커서를 그곳으로 옮기면 화면 가장자리에 멈춰 작업 표시줄 같은 다른 창을
// 누르게 되기 때문이다.
func TestClickScreenPointRefusesOffScreenPoint(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	off := point{x: -100000, y: -100000}
	if pointOnScreen(off) {
		t.Fatal("a point far outside every monitor counts as on screen")
	}
	var before, after point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&before)))
	if clickScreenPoint(edit, off) {
		t.Fatal("clickScreenPoint clicked a point outside the screen")
	}
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&after)))
	if before != after {
		t.Fatalf("cursor moved from %v to %v", before, after)
	}
}

// 주 모니터 작업 영역의 가운데는 화면 안이고, 작업 표시줄을 포함한 작업 영역 바깥 한 칸은 화면 밖이다.
func TestPointOnScreenUsesWorkArea(t *testing.T) {
	work, ok := win32.WorkAreaForRect(win32.Rect{Left: 0, Top: 0, Right: 1, Bottom: 1})
	if !ok {
		t.Skip("no monitor information")
	}
	if !pointOnScreen(point{x: (work.Left + work.Right) / 2, y: (work.Top + work.Bottom) / 2}) {
		t.Fatalf("center of the work area %+v is not on screen", work)
	}
	if got, ok := win32.WorkAreaAt((work.Left+work.Right)/2, (work.Top+work.Bottom)/2); !ok || got != work {
		t.Fatalf("WorkAreaAt = %+v, %v; want %+v", got, ok, work)
	}
}

func TestShiftIntoView(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	cases := []struct {
		name   string
		pt     point
		dx, dy int32
	}{
		{"already inside", point{900, 500}, 0, 0},
		{"below the screen", point{900, 1200}, 0, 1040 - 48 - 1 - 1200},
		{"on the taskbar", point{900, 1060}, 0, 1040 - 48 - 1 - 1060},
		{"left of the screen", point{-300, 500}, 348, 0},
		{"above and right", point{2000, -50}, 1920 - 48 - 1 - 2000, 98},
		{"inside but too close to the bottom", point{900, 1030}, 0, 1040 - 48 - 1 - 1030},
	}
	for _, c := range cases {
		dx, dy := shiftIntoView(c.pt, work, 48)
		if dx != c.dx || dy != c.dy {
			t.Errorf("%s: shift = (%d, %d), want (%d, %d)", c.name, dx, dy, c.dx, c.dy)
		}
		if moved := (point{c.pt.x + dx, c.pt.y + dy}); moved.x < work.Left || moved.x >= work.Right || moved.y < work.Top || moved.y >= work.Bottom {
			t.Errorf("%s: moved point %v is still outside %+v", c.name, moved, work)
		}
	}
	// 작업 영역이 여백의 두 배보다 작아도 지점이 작업 영역 안에 들어온다.
	tiny := win32.Rect{Left: 0, Top: 0, Right: 60, Bottom: 60}
	dx, dy := shiftIntoView(point{500, 500}, tiny, 48)
	if x, y := 500+dx, 500+dy; x < 0 || x >= 60 || y < 0 || y >= 60 {
		t.Fatalf("tiny work area: moved point (%d, %d) is outside", x, y)
	}
}

// 조합 밑줄을 다시 그릴 영역은 조합 글자가 놓인 줄 전체 폭이고, 다른 줄은 포함하지 않는다.
func TestIMELinesRectCoversOnlyCompositionLines(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	edit := newHiddenEdit(t)
	setText(edit, "first line\r\nsecond line\r\nthird line")
	if _, ok := imeLinesRect(edit, 0, 0); ok {
		t.Fatal("an empty composition has no lines to redraw")
	}
	second := len(u16("first line\r\n"))
	r, ok := imeLinesRect(edit, second, 3)
	if !ok {
		t.Fatal("imeLinesRect returned no rectangle")
	}
	first, _ := imeLinesRect(edit, 0, 1)
	third, _ := imeLinesRect(edit, second+len(u16("second line\r\n")), 1)
	var fr win32.Rect
	procSendMessageW.Call(edit, emGetRect, 0, uintptr(unsafe.Pointer(&fr)))
	if r.Left != fr.Left || r.Right != fr.Right {
		t.Fatalf("rect %+v should span the formatting rect %+v", r, fr)
	}
	if r.Top < first.Bottom || r.Bottom > third.Top || r.Height() <= 0 {
		t.Fatalf("second line rect %+v overlaps first %+v or third %+v", r, first, third)
	}
	both, ok := imeLinesRect(edit, second, len(u16("second line\r\nth")))
	if !ok || both.Top != r.Top || both.Bottom != third.Bottom {
		t.Fatalf("a composition over two lines = %+v, want %d..%d", both, r.Top, third.Bottom)
	}
}

func TestShiftAwayFrom(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	composer := win32.Rect{Left: 710, Top: 752, Right: 1210, Bottom: 1012} // 기본 자리: 작업 영역 아래쪽 가운데
	pt := point{900, 991}                                                  // 옮긴 입력란: 바닥에서 48px 위
	dy, ok := shiftAwayFrom(pt, composer, work, 48)
	if !ok || pt.y+dy != composer.Top-48 {
		t.Fatalf("shift above the composer = %d, %v; want the point at y %d", dy, ok, composer.Top-48)
	}
	// 가린 창이 작업 영역 위쪽에 붙어 있으면 그 아래로 옮긴다.
	top := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 300}
	if dy, ok := shiftAwayFrom(point{900, 100}, top, work, 48); !ok || 100+dy != 348 {
		t.Fatalf("shift below a window at the top = %d, %v", dy, ok)
	}
	// 가린 창이 작업 영역을 거의 다 덮으면 옮길 자리가 없다.
	full := win32.Rect{Left: 0, Top: 20, Right: 1920, Bottom: 1020}
	if _, ok := shiftAwayFrom(point{900, 500}, full, work, 48); ok {
		t.Fatal("a window covering the whole work area left room to move")
	}
}

func TestRestoreMovedWindow(t *testing.T) {
	if !restoreMovedWindow(nil, true) || !restoreMovedWindow(errFocusLost, false) {
		t.Fatal("a sent message or a stop before pasting must put the window back")
	}
	if restoreMovedWindow(errFocusLost, true) {
		t.Fatal("after pasting something the window must stay in view so its input box can be checked")
	}
}

// 화면 밖 지점을 작업 영역 안으로 들이도록 창을 옮기고, 원래 자리로 되돌린다. 크기는 바뀌지 않는다.
// 숨은 창이라 화면에 보이지 않는다.
func TestMoveIntoViewAndBack(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd := newHiddenEdit(t)
	var rc win32.Rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	work, ok := win32.WorkAreaForRect(rc)
	if !ok {
		t.Skip("no monitor information")
	}
	pt := point{x: rc.Left + 50, y: work.Bottom + 300}
	if !moveIntoView(hwnd, rc, pt) {
		t.Fatal("moveIntoView did not move the window")
	}
	var moved win32.Rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&moved)))
	if moved.Width() != rc.Width() || moved.Height() != rc.Height() {
		t.Fatalf("size changed from %+v to %+v", rc, moved)
	}
	if y := pt.y + (moved.Top - rc.Top); !pointOnScreen(point{pt.x + (moved.Left - rc.Left), y}) {
		t.Fatalf("the point is still off screen after moving the window to %+v", moved)
	}
	if !moveWindowTo(hwnd, rc) {
		t.Fatal("moveWindowTo failed")
	}
	var back win32.Rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&back)))
	if back != rc {
		t.Fatalf("window is at %+v, want %+v", back, rc)
	}
}
