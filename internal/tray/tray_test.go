//go:build windows

package tray

import (
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"unsafe"
)

func TestCreateAppIcon(t *testing.T) {
	icon := CreateAppIcon()
	if icon == 0 {
		t.Fatal("CreateAppIcon returned 0")
	}
	procDestroyIcon.Call(icon)
}

func TestKeyboardHookRunsOnOwnThreadAndStops(t *testing.T) {
	hook, err := startKeyboardHook(0)
	if err != nil {
		t.Fatalf("WH_KEYBOARD_LL hook could not start: %v", err)
	}
	if hook.threadID == 0 {
		t.Fatal("hook thread id not recorded")
	}
	if llHookHandle == 0 {
		t.Fatal("hook handle not set while running")
	}
	hook.Stop()
	select {
	case <-hook.done:
	default:
		t.Fatal("hook thread still running after Stop")
	}
	if llHookHandle != 0 || llHookTarget.Load() != 0 {
		t.Fatal("hook state not cleared after Stop")
	}
	hook.Stop() // 두 번째 Stop은 아무 일도 하지 않아야 한다
}

func TestKeyInputMatchesWin32InputSize(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("INPUT layout is checked for 64-bit builds only")
	}
	if got := unsafe.Sizeof(keyInput{}); got != 40 {
		t.Fatalf("sizeof(keyInput) = %d, want 40 (sizeof(INPUT) on 64-bit Windows)", got)
	}
}

// 더미 키는 할당되지 않은 가상 키라서 보내도 눈에 보이는 영향이 없다. Windows가
// 호출을 거부하면(INPUT 크기가 틀린 경우) 0을 돌려준다.
func TestInjectDummyKeyIsAccepted(t *testing.T) {
	if n := injectDummyKey(); n != 2 {
		t.Fatalf("SendInput accepted %d of 2 events", n)
	}
}

func TestDecideHotkey(t *testing.T) {
	cases := []struct {
		name                                            string
		vk, flags                                       uint32
		msg                                             uintptr
		win, shift, ctrl, alt, latched                  bool
		wantConsume, wantTrigger, wantInject, wantLatch bool
	}{
		{name: "win+shift+A down fires", vk: vkKeyA, msg: wmKeyDown, win: true, shift: true, wantConsume: true, wantTrigger: true, wantInject: true, wantLatch: true},
		{name: "sys keydown also fires", vk: vkKeyA, msg: wmSysKeyDown, win: true, shift: true, wantConsume: true, wantTrigger: true, wantInject: true, wantLatch: true},
		{name: "auto-repeat is swallowed but silent", vk: vkKeyA, msg: wmKeyDown, win: true, shift: true, latched: true, wantConsume: true, wantLatch: true},
		{name: "key up after a hotkey press is swallowed", vk: vkKeyA, msg: wmKeyUp, latched: true, wantConsume: true},
		{name: "plain key up passes", vk: vkKeyA, msg: wmKeyUp},
		{name: "A without win passes", vk: vkKeyA, msg: wmKeyDown, shift: true},
		{name: "A without shift passes", vk: vkKeyA, msg: wmKeyDown, win: true},
		{name: "ctrl blocks the hotkey", vk: vkKeyA, msg: wmKeyDown, win: true, shift: true, ctrl: true},
		{name: "alt blocks the hotkey", vk: vkKeyA, msg: wmKeyDown, win: true, shift: true, alt: true},
		{name: "other key passes", vk: 0x42, msg: wmKeyDown, win: true, shift: true},
		{name: "injected A is never handled", vk: vkKeyA, flags: llkhfInjected, msg: wmKeyDown, win: true, shift: true},
	}
	for _, c := range cases {
		d := decideHotkey(c.vk, c.flags, c.msg, c.win, c.shift, c.ctrl, c.alt, c.latched)
		if d.consume != c.wantConsume || d.trigger != c.wantTrigger || d.inject != c.wantInject || d.latch != c.wantLatch {
			t.Errorf("%s: got %+v, want consume=%v trigger=%v inject=%v latch=%v", c.name, d, c.wantConsume, c.wantTrigger, c.wantInject, c.wantLatch)
		}
	}
}

func TestMenuTexts(t *testing.T) {
	statuses := []struct {
		st   MenuState
		want string
	}{
		{MenuState{HotkeyRegistered: true}, "CaptureAgent — Ready (Win+Shift+A)"},
		{MenuState{HotkeyRegistered: true, OpenCount: 1}, "CaptureAgent — 1 capture open"},
		{MenuState{HotkeyRegistered: true, OpenCount: 3}, "CaptureAgent — 3 captures open"},
		{MenuState{HotkeyRegistered: false, OpenCount: 3}, "CaptureAgent — Hotkey unavailable"},
	}
	for _, c := range statuses {
		if got := statusLine(c.st); got != c.want {
			t.Errorf("statusLine(%+v) = %q, want %q", c.st, got, c.want)
		}
	}

	resets := []struct {
		st      MenuState
		label   string
		enabled bool
	}{
		{MenuState{}, "Reset Numbering (Next: #1)", false},
		{MenuState{NextNumber: 1}, "Reset Numbering (Next: #1)", false},
		{MenuState{NextNumber: 4}, "Reset Numbering (Close All, Next #1)", true},
		{MenuState{OpenCount: 1, NextNumber: 1}, "Reset Numbering (Close All, Next #1)", true},
		{MenuState{OpenCount: 2, NextNumber: 3}, "Reset Numbering (Close All, Next #1)", true},
	}
	for _, c := range resets {
		label, enabled := resetMenuItem(c.st)
		if label != c.label || enabled != c.enabled {
			t.Errorf("resetMenuItem(%+v) = %q,%v want %q,%v", c.st, label, enabled, c.label, c.enabled)
		}
	}
	if strings.Contains(New(Callbacks{}).currentTip, "MultiCapture") || New(Callbacks{}).currentTip != "CaptureAgent (Win + Shift + A)" {
		t.Errorf("unexpected initial tooltip %q", New(Callbacks{}).currentTip)
	}
}

// TestNotifyInstancePostsRegisteredMessage는 전용 창 클래스를 쓰므로, 설치되어 실행 중인
// CaptureAgent의 트레이 창에는 닿지 않는다.
func TestNotifyInstancePostsRegisteredMessage(t *testing.T) {
	const className = "CaptureAgentTrayTestClass"
	const title = "CaptureAgentTrayTest"

	if notifyInstance(className, title) {
		t.Fatal("notifyInstance reported success without a window")
	}

	want := registerWindowMessage(alreadyRunningMessage)
	if want == 0 {
		t.Fatal("RegisterWindowMessage failed")
	}
	var got atomic.Uint32
	cb := syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		if msg == want {
			got.Store(msg)
			return 0
		}
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	})
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(className)
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   cb,
		hInstance:     hInstance,
		lpszClassName: clsPtr,
	}
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		t.Fatalf("RegisterClassExW failed: %v", err)
	}
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(clsPtr)), uintptr(unsafe.Pointer(titlePtr)), 0, 0, 0, 0, 0, 0, 0, hInstance, 0)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW failed: %v", err)
	}
	defer procDestroyWindow.Call(hwnd)

	if !notifyInstance(className, title) {
		t.Fatal("notifyInstance did not find the window")
	}
	// 메시지는 post되므로, 이 스레드의 큐를 처리해 전달한다.
	var m msgStruct
	for i := 0; i < 100 && got.Load() == 0; i++ {
		if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r != 0 {
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	if got.Load() != want {
		t.Fatal("window did not receive the registered already-running message")
	}
	if alreadyRunningBody != "CaptureAgent is already running. Press Win + Shift + A to capture." || trayTitle != "CaptureAgent" {
		t.Fatalf("notification text changed: %q / %q", trayTitle, alreadyRunningBody)
	}
}
