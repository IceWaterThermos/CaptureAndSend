// Package macapp은 맥 앱의 뼈대를 맡는다. Dock 아이콘 없는 앱(accessory), 메뉴 막대 아이콘과 메뉴,
// 전역 단축키 ⌘⇧A, 메인 스레드 실행, 알림, 로그인할 때 자동 시작, 종료를 다룬다.
package macapp

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework Carbon -framework UserNotifications -framework ServiceManagement
#cgo guitest CFLAGS: -DMACAPP_GUITEST
#include <stdlib.h>
#include "app_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"unsafe"
)

// Callbacks는 맥 이벤트를 앱 동작에 잇는다. 모두 메인 스레드에서 불린다.
type Callbacks struct {
	OnReady       func(hotkeyErr error) // 상태 아이콘과 단축키를 준비한 뒤.
	OnHotkey      func()
	GetMenuState  func() MenuState // 메뉴를 열 때마다.
	OnMenuCommand func(cmd int)    // 메뉴가 닫힌 뒤.
	OnExit        func()           // Run이 돌아오기 직전, 또는 시스템이 앱을 끝내기 직전. 한 번만 불린다.
}

// App은 메뉴 막대 아이콘, 전역 단축키, 실행 루프를 가진 맥 앱이다.
type App struct {
	cb   Callbacks
	icon []byte

	mu      sync.Mutex
	started bool // Run을 불렀다
	running bool // [NSApp run]이 도는 중이다
	quit    bool // Quit을 불렀다

	exitOnce sync.Once
}

var (
	// activeApp은 Objective-C 콜백이 찾아갈 실행 중인 App이다.
	activeMu  sync.Mutex
	activeApp *App

	// Invoke로 넘긴 Go 함수는 cgo 포인터 규칙 때문에 정수 핸들로 넘긴다.
	invokeMu   sync.Mutex
	invokeNext uintptr
	invokeFns  = map[uintptr]func(){}

	noBundleOnce sync.Once
)

// New는 App을 만든다. iconPNG는 메뉴 막대 아이콘으로 쓸 36px PNG다.
func New(cb Callbacks, iconPNG []byte) *App {
	return &App{
		cb:   cb,
		icon: append([]byte(nil), iconPNG...),
	}
}

// Run은 앱을 준비하고 실행 루프를 돌린다. 메인 고루틴에서 부르며 Quit까지 돌아오지 않는다.
func (a *App) Run() error {
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return errors.New("macapp: Run was already called")
	}
	a.started = true
	a.mu.Unlock()

	if len(a.icon) == 0 {
		return errors.New("macapp: status bar icon is empty")
	}
	if !bool(C.macappInit()) {
		return errors.New("macapp: Run must be called on the main thread")
	}

	setActiveApp(a)
	defer setActiveApp(nil)

	if !bool(C.macappCreateStatusItem(unsafe.Pointer(&a.icon[0]), C.int(len(a.icon)))) {
		return errors.New("macapp: could not decode the status bar icon PNG")
	}
	defer C.macappShutdown()

	hotkeyErr := registerHotkey()
	if a.cb.OnReady != nil {
		a.cb.OnReady(hotkeyErr)
	}
	a.rebuildMenu()

	a.mu.Lock()
	quit := a.quit
	a.running = !quit
	a.mu.Unlock()
	if !quit {
		C.macappRunLoop()
	}
	a.mu.Lock()
	a.running = false
	a.mu.Unlock()

	a.runOnExit()
	return nil
}

// runOnExit는 OnExit를 한 번만 부른다. Quit 뒤 Run이 돌아올 때와 시스템이 앱을 끝낼 때 함께 쓴다.
func (a *App) runOnExit() {
	a.exitOnce.Do(func() {
		if a.cb.OnExit != nil {
			a.cb.OnExit()
		}
	})
}

// registerHotkey는 전역 단축키 ⌘⇧A를 등록한다. 손쉬운 사용 권한이 필요 없는 Carbon 방식이다.
func registerHotkey() error {
	var step C.int
	st := C.macappRegisterHotkey(&step)
	if st == 0 {
		return nil
	}
	if step == 1 {
		return fmt.Errorf("InstallEventHandler failed (OSStatus %d)", int32(st))
	}
	return fmt.Errorf("RegisterEventHotKey for %s failed (OSStatus %d)", HotkeyLabel, int32(st))
}

// Invoke는 fn을 메인 스레드에서 비동기로 실행한다. 어느 고루틴에서나 부를 수 있다.
func (a *App) Invoke(fn func()) {
	if fn == nil {
		return
	}
	invokeMu.Lock()
	invokeNext++
	h := invokeNext
	invokeFns[h] = fn
	invokeMu.Unlock()
	C.macappDispatch(C.uintptr_t(h))
}

// SetTooltip은 메뉴 막대 아이콘의 툴팁을 바꾼다. Run 전에 부르면 아이콘을 만들 때 적용한다.
func (a *App) SetTooltip(text string) {
	ct := C.CString(text)
	defer C.free(unsafe.Pointer(ct))
	C.macappSetTooltip(ct)
}

// ShowNotification은 알림 센터에 알림을 올리고 로그에도 남긴다. 앱 번들로 실행하지 않았으면
// 알림 센터가 예외를 내므로 로그에만 남긴다. 어느 고루틴에서나 부를 수 있다.
func (a *App) ShowNotification(title, body string, warning bool) {
	level := "info"
	if warning {
		level = "warning"
	}
	log.Printf("[notify] %s: %s: %s", level, title, body)
	a.Invoke(func() {
		if !bool(C.macappHasBundleID()) {
			noBundleOnce.Do(func() {
				log.Print("[notify] 앱 번들로 실행하지 않아 알림 센터를 쓰지 않고 로그에만 남긴다")
			})
			return
		}
		ct := C.CString(title)
		cb := C.CString(body)
		defer C.free(unsafe.Pointer(ct))
		defer C.free(unsafe.Pointer(cb))
		C.macappNotify(ct, cb)
	})
}

// Quit은 실행 루프를 멈춰 Run이 OnExit를 한 번 부르고 돌아오게 한다. 프로세스를 바로 끝내지 않으므로
// main은 Run이 돌아온 뒤 정리 작업을 할 수 있다.
func (a *App) Quit() {
	a.mu.Lock()
	// 두 번째 Quit이 또 멈추라고 하면, 남은 정지 요청이 나중에 도는 실행 루프를 멈출 수 있다.
	stop := a.running && !a.quit
	a.quit = true
	a.mu.Unlock()
	if stop {
		C.macappStop()
	}
}

// rebuildMenu는 지금 상태로 메뉴 항목을 다시 만든다.
func (a *App) rebuildMenu() {
	var st MenuState
	if a.cb.GetMenuState != nil {
		st = a.cb.GetMenuState()
	}
	C.macappMenuClear()
	for _, it := range MenuItems(st) {
		title := C.CString(it.Title)
		key := C.CString(it.KeyEquivalent)
		C.macappMenuAddItem(title, C.int(it.Cmd), C.bool(it.Enabled), C.bool(it.Checked), C.bool(it.Separator), key, C.bool(it.Shift))
		C.free(unsafe.Pointer(title))
		C.free(unsafe.Pointer(key))
	}
}

func setActiveApp(a *App) {
	activeMu.Lock()
	activeApp = a
	activeMu.Unlock()
}

func getActiveApp() *App {
	activeMu.Lock()
	defer activeMu.Unlock()
	return activeApp
}

//export macappGoInvoke
func macappGoInvoke(h C.uintptr_t) {
	invokeMu.Lock()
	fn := invokeFns[uintptr(h)]
	delete(invokeFns, uintptr(h))
	invokeMu.Unlock()
	if fn != nil {
		fn()
	}
}

//export macappGoHotkey
func macappGoHotkey() {
	if a := getActiveApp(); a != nil && a.cb.OnHotkey != nil {
		a.cb.OnHotkey()
	}
}

//export macappGoMenuNeedsUpdate
func macappGoMenuNeedsUpdate() {
	if a := getActiveApp(); a != nil {
		a.rebuildMenu()
	}
}

//export macappGoMenuCommand
func macappGoMenuCommand(cmd C.int) {
	if a := getActiveApp(); a != nil && a.cb.OnMenuCommand != nil {
		a.cb.OnMenuCommand(int(cmd))
	}
}

//export macappGoWillTerminate
func macappGoWillTerminate() {
	if a := getActiveApp(); a != nil {
		a.runOnExit()
	}
}

//export macappGoLog
func macappGoLog(msg *C.char) {
	log.Print(C.GoString(msg))
}
