//go:build windows

package tray

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	whKeyboardLL = 13

	wmQuit       = 0x0012
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105

	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLMenu    = 0xA4
	vkRMenu    = 0xA5
	vkLWin     = 0x5B
	vkRWin     = 0x5C

	// vkDummy는 할당되지 않은 가상 키다. Win을 누른 채 이 키를 누르면 Shell이 Win을 조합키로
	// 쓴 것으로 보므로, Win을 떼어도 시작 메뉴가 열리지 않는다.
	vkDummy = 0xE8

	llkhfInjected = 0x00000010

	inputKeyboard   = 1
	keyeventfKeyUp  = 0x0002
	hookStopTimeout = 2 * time.Second
)

type kbdLLHookStruct struct {
	vkCode      uint32
	scanCode    uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

// keyInput은 키보드 이벤트용 Win32 INPUT 구조체를 그대로 옮긴 것이다. type 필드 뒤의 공용체는
// 8바이트 경계에서 시작하며, 가장 큰 멤버인 MOUSEINPUT은 32바이트다.
type keyInput struct {
	inputType   uint32
	_           uint32
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
	_           [8]byte
}

var (
	procSetWindowsHookExW   = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = modUser32.NewProc("CallNextHookEx")
	procGetAsyncKeyState    = modUser32.NewProc("GetAsyncKeyState")
	procSendInput           = modUser32.NewProc("SendInput")
	procPeekMessageW        = modUser32.NewProc("PeekMessageW")
	procPostThreadMessageW  = modUser32.NewProc("PostThreadMessageW")
	procGetCurrentThreadID  = modKernel32.NewProc("GetCurrentThreadId")
)

// 저수준 훅 콜백은 패키지 수준 함수이므로(syscall 콜백은 해제할 수 없다) 활성 훅 하나의 상태를
// 여기에 둔다. llHookHandle과 llHookLatch는 훅 스레드에서만 건드린다. llHookTarget은
// 훅을 시작하는 쪽도 쓰므로 atomic으로 둔다.
var (
	llHookCallback = syscall.NewCallback(keyboardLLProc)
	llHookHandle   uintptr
	llHookLatch    bool
	llHookTarget   atomic.Uintptr
)

// keyboardHook은 자체 스레드와 메시지 루프에서 도는 WH_KEYBOARD_LL 훅이다. UI 스레드가 느려도
// 시스템 전체의 키보드 입력이 멈추지 않는다(Windows는 응답이 늦은 훅을 떼어 낸다).
type keyboardHook struct {
	threadID uint32
	done     chan struct{}
}

// startKeyboardHook은 RegisterHotKey를 쓸 수 없을 때 Win + Shift + A를 감지하는 훅을 설치한다.
// 감지하면 targetHwnd에 wmAppHotkey를 post해 알린다.
func startKeyboardHook(targetHwnd uintptr) (*keyboardHook, error) {
	k := &keyboardHook{done: make(chan struct{})}
	ready := make(chan error, 1)
	llHookTarget.Store(targetHwnd)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(k.done)

		tid, _, _ := procGetCurrentThreadID.Call()
		k.threadID = uint32(tid)

		// 메시지 큐를 미리 만들어 둔다. 그래야 PostThreadMessage(WM_QUIT)가 이 스레드에 닿는다.
		var m msgStruct
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0)

		hMod, _, _ := procGetModuleHandleW.Call(0)
		h, _, err := procSetWindowsHookExW.Call(whKeyboardLL, llHookCallback, hMod, 0)
		if h == 0 {
			ready <- fmt.Errorf("SetWindowsHookExW(WH_KEYBOARD_LL) failed: %v", err)
			return
		}
		llHookHandle = h
		llHookLatch = false
		ready <- nil

		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
		}

		procUnhookWindowsHookEx.Call(h)
		llHookHandle = 0
		llHookLatch = false
	}()

	if err := <-ready; err != nil {
		llHookTarget.Store(0)
		return nil, err
	}
	return k, nil
}

// Stop은 훅을 제거하고 훅 스레드를 끝낸다.
func (k *keyboardHook) Stop() {
	if k == nil {
		return
	}
	procPostThreadMessageW.Call(uintptr(k.threadID), wmQuit, 0, 0)
	select {
	case <-k.done:
	case <-time.After(hookStopTimeout):
	}
	llHookTarget.Store(0)
}

func isKeyDown(vk uintptr) bool {
	state, _, _ := procGetAsyncKeyState.Call(vk)
	return int16(state) < 0
}

// hotkeyDecision은 훅이 키 이벤트 하나에 내리는 결정이다.
type hotkeyDecision struct {
	consume bool // 이벤트를 삼켜서 Shell이 보지 못하게 한다
	trigger bool // 단축키가 눌렸다고 알린다
	inject  bool // 더미 키를 보내서 Win을 뗄 때 시작 메뉴가 열리지 않게 한다
	latch   bool // 새 래치 상태
}

// decideHotkey는 키보드 이벤트 하나가 Win + Shift + A 단축키인지 판단한다. SendInput으로 주입된
// 이벤트(이 훅이 보낸 더미 키 포함)는 처리하지 않는다. 래치는 키를 계속 누를 때 자동 반복으로
// 단축키가 다시 발동하지 않게 하고, 짝이 되는 키 뗌 이벤트도 삼키게 한다.
func decideHotkey(vk, flags uint32, msg uintptr, winDown, shiftDown, ctrlDown, altDown, latched bool) hotkeyDecision {
	d := hotkeyDecision{latch: latched}
	if vk != vkKeyA || flags&llkhfInjected != 0 {
		return d
	}
	switch msg {
	case wmKeyDown, wmSysKeyDown:
		if winDown && shiftDown && !ctrlDown && !altDown {
			d.consume = true
			if !latched {
				d.trigger = true
				d.inject = true
				d.latch = true
			}
		}
	case wmKeyUp, wmSysKeyUp:
		if latched {
			d.consume = true
			d.latch = false
		}
	}
	return d
}

// injectDummyKey는 vkDummy를 눌렀다 떼고, Windows가 받아들인 이벤트 수를 돌려준다.
func injectDummyKey() int {
	inputs := [2]keyInput{
		{inputType: inputKeyboard, wVk: vkDummy},
		{inputType: inputKeyboard, wVk: vkDummy, dwFlags: keyeventfKeyUp},
	}
	n, _, _ := procSendInput.Call(2, uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	return int(n)
}

func keyboardLLProc(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		info := (*kbdLLHookStruct)(cPtr(lParam))
		if info.vkCode == vkKeyA && info.flags&llkhfInjected == 0 {
			d := decideHotkey(
				info.vkCode, info.flags, wParam,
				isKeyDown(vkLWin) || isKeyDown(vkRWin),
				isKeyDown(vkLShift) || isKeyDown(vkRShift),
				isKeyDown(vkLControl) || isKeyDown(vkRControl),
				isKeyDown(vkLMenu) || isKeyDown(vkRMenu),
				llHookLatch,
			)
			llHookLatch = d.latch
			if d.trigger {
				if target := llHookTarget.Load(); target != 0 {
					procPostMessageW.Call(target, wmAppHotkey, 0, 0)
				}
			}
			if d.inject {
				injectDummyKey()
			}
			if d.consume {
				return 1
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(llHookHandle, uintptr(nCode), wParam, lParam)
	return ret
}

func cPtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}
