//go:build windows

package tray

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	wmNull        = 0x0000
	wmDestroy     = 0x0002
	wmHotKey      = 0x0312
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmAppInvoke   = wmApp + 2
	wmAppHotkey   = wmApp + 3
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000
	vkKeyA      = 0x41

	captureHotkeyID = 1

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo    = 0x00000001
	niifWarning = 0x00000002

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100
	tpmNonotify    = 0x0080

	errorAlreadyExists = 183

	trayIconID = 1

	trayClassName = "CaptureAgentTrayClass"
	trayTitle     = "CaptureAgent"

	// alreadyRunningMessage는 모든 인스턴스가 등록하는 메시지다. 두 번째로 실행한 쪽이 이 메시지를
	// 첫 인스턴스의 트레이 창에 post하면, 첫 인스턴스가 이미 실행 중임을 사용자에게 알린다.
	alreadyRunningMessage = "CaptureAgentAlreadyRunning"

	alreadyRunningBody = "CaptureAgent is already running. Press Win + Shift + A to capture."
)

// Menu command IDs.
const (
	CmdCapture     = 1001
	CmdCloseAll    = 1002
	CmdAutoStart   = 1003
	CmdResetNumber = 1004
	CmdRecordVideo = 1005
	CmdOpenAIChat  = 1006
	CmdOpenFolder  = 1007
	CmdOpenConfig  = 1008
	CmdExit        = 1099
)

type point struct {
	x, y int32
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msgStruct struct {
	hWnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize            uint32
	hWnd              uintptr
	uID               uint32
	uFlags            uint32
	uCallbackMessage  uint32
	hIcon             uintptr
	szTip             [128]uint16
	dwState           uint32
	dwStateMask       uint32
	szInfo            [256]uint16
	uTimeoutOrVersion uint32
	szInfoTitle       [64]uint16
	dwInfoFlags       uint32
	guidItem          [16]byte
	hBalloonIcon      uintptr
}

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")

	procRegisterClassExW       = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW        = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow          = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW         = modUser32.NewProc("DefWindowProcW")
	procGetMessageW            = modUser32.NewProc("GetMessageW")
	procTranslateMessage       = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW       = modUser32.NewProc("DispatchMessageW")
	procPostMessageW           = modUser32.NewProc("PostMessageW")
	procPostQuitMessage        = modUser32.NewProc("PostQuitMessage")
	procRegisterWindowMessageW = modUser32.NewProc("RegisterWindowMessageW")
	procFindWindowW            = modUser32.NewProc("FindWindowW")
	procRegisterHotKey         = modUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey       = modUser32.NewProc("UnregisterHotKey")
	procCreatePopupMenu        = modUser32.NewProc("CreatePopupMenu")
	procDestroyMenu            = modUser32.NewProc("DestroyMenu")
	procAppendMenuW            = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu         = modUser32.NewProc("TrackPopupMenu")
	procGetCursorPos           = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow    = modUser32.NewProc("SetForegroundWindow")

	procGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")
	procCreateMutexW     = modKernel32.NewProc("CreateMutexW")
	procCloseHandle      = modKernel32.NewProc("CloseHandle")

	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
)

// MenuState describes the dynamic labels and check states for the tray popup menu.
type MenuState struct {
	OpenCount        int
	NextNumber       int
	Recording        bool
	HotkeyRegistered bool
	AutoStart        bool
}

// Callbacks connects native Win32 tray and hotkey events to application logic.
type Callbacks struct {
	OnReady       func(hwnd uintptr, appIcon uintptr, hotkeyErr error)
	OnHotkey      func()
	GetMenuState  func() MenuState
	OnMenuCommand func(cmdID int)
	OnExit        func()
}

// App manages the hidden Win32 message window, Win+Shift+A global hotkey, and tray icon.
type App struct {
	cb Callbacks

	hwnd             uintptr
	taskbarCreated   uint32
	alreadyRunning   uint32
	icon             uintptr
	currentTip       string
	hotkeyRegistered bool

	queueMu sync.Mutex
	queue   []func()
}

var (
	activeAppMu sync.Mutex
	activeApp   *App
)

// AcquireSingleInstance는 사용자 세션마다 CaptureAgent 인스턴스가 하나만 실행되게 한다.
func AcquireSingleInstance(name string) (uintptr, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
	if h == 0 {
		return 0, fmt.Errorf("CreateMutexW failed: %v", lastErr)
	}
	if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		procCloseHandle.Call(h)
		return 0, errors.New("already running")
	}
	return h, nil
}

// ReleaseHandle closes a Win32 handle (e.g. single-instance mutex).
func ReleaseHandle(h uintptr) {
	if h != 0 {
		procCloseHandle.Call(h)
	}
}

// New creates a new tray App.
func New(cb Callbacks) *App {
	return &App{
		cb:         cb,
		currentTip: "CaptureAgent (Win + Shift + A)",
	}
}

// HWND returns the hidden message window handle.
func (a *App) HWND() uintptr {
	return a.hwnd
}

// Run starts the Win32 message loop on the current OS thread (blocking until Quit is called).
func (a *App) Run() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	activeAppMu.Lock()
	activeApp = a
	activeAppMu.Unlock()
	defer func() {
		activeAppMu.Lock()
		if activeApp == a {
			activeApp = nil
		}
		activeAppMu.Unlock()
	}()

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(trayClassName)
	winTitle, _ := syscall.UTF16PtrFromString(trayTitle)

	tbMsg, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	tbRet, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tbMsg)))
	a.taskbarCreated = uint32(tbRet)
	a.alreadyRunning = registerWindowMessage(alreadyRunningMessage)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInstance,
		lpszClassName: className,
	}
	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW failed: %v", err)
	}

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winTitle)),
		0,
		0, 0, 0, 0,
		0, 0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW failed: %v", err)
	}
	a.hwnd = hwnd

	a.icon = CreateAppIcon()
	defer func() {
		if a.icon != 0 {
			procDestroyIcon.Call(a.icon)
			a.icon = 0
		}
	}()

	// 전역 단축키 Win + Shift + A를 등록한다.
	// 먼저 RegisterHotKey를 시도하고, Windows Shell이나 다른 앱이 Win+Shift+A를 이미 잡고 있으면
	// 자체 스레드에서 도는 저수준 키보드 훅으로 대신한다.
	var hotkeyErr error
	ok, _, regErr := procRegisterHotKey.Call(hwnd, captureHotkeyID, modWin|modShift|modNoRepeat, vkKeyA)
	if ok != 0 {
		a.hotkeyRegistered = true
		log.Print("hotkey: RegisterHotKey로 등록했다")
		defer procUnregisterHotKey.Call(hwnd, captureHotkeyID)
	} else {
		hook, hookErr := startKeyboardHook(hwnd)
		if hookErr == nil {
			a.hotkeyRegistered = true
			log.Print("hotkey: 저수준 훅으로 대신했다")
			defer hook.Stop()
		} else {
			hotkeyErr = fmt.Errorf("RegisterHotKey failed (%v) and LL hook failed (%v)", regErr, hookErr)
		}
	}

	a.addTrayIcon()
	defer a.removeTrayIcon()

	if a.cb.OnReady != nil {
		a.cb.OnReady(hwnd, a.icon, hotkeyErr)
	}

	var m msgStruct
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	if a.cb.OnExit != nil {
		a.cb.OnExit()
	}
	return nil
}

// Invoke runs fn asynchronously on the Win32 UI thread.
func (a *App) Invoke(fn func()) {
	if fn == nil || a.hwnd == 0 {
		return
	}
	a.queueMu.Lock()
	a.queue = append(a.queue, fn)
	a.queueMu.Unlock()
	procPostMessageW.Call(a.hwnd, wmAppInvoke, 0, 0)
}

// SetTooltip updates the system tray hover tooltip.
func (a *App) SetTooltip(tooltip string) {
	a.Invoke(func() {
		a.currentTip = tooltip
		a.updateTrayIcon()
	})
}

// ShowNotification displays a Windows tray balloon notification.
func (a *App) ShowNotification(title, body string, warning bool) {
	a.Invoke(func() {
		a.showBalloon(title, body, warning)
	})
}

// showBalloon은 UI 스레드에서 실행해야 한다.
func (a *App) showBalloon(title, body string, warning bool) {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.hwnd
	nid.uID = trayIconID
	nid.uFlags = nifInfo
	copyUTF16(nid.szInfoTitle[:], title)
	copyUTF16(nid.szInfo[:], body)
	if warning {
		nid.dwInfoFlags = niifWarning
	} else {
		nid.dwInfoFlags = niifInfo
	}
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func registerWindowMessage(name string) uint32 {
	ptr, _ := syscall.UTF16PtrFromString(name)
	id, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(ptr)))
	return uint32(id)
}

// NotifyRunningInstance는 이미 실행 중인 인스턴스에 "이미 실행 중" 풍선 알림을 띄우라고 요청한다.
// 그 인스턴스의 트레이 창을 찾았는지를 돌려준다.
func NotifyRunningInstance() bool {
	return notifyInstance(trayClassName, trayTitle)
}

func notifyInstance(className, title string) bool {
	clsPtr, _ := syscall.UTF16PtrFromString(className)
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(clsPtr)), uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return false
	}
	msg := registerWindowMessage(alreadyRunningMessage)
	if msg == 0 {
		return false
	}
	ok, _, _ := procPostMessageW.Call(hwnd, uintptr(msg), 0, 0)
	return ok != 0
}

// Quit destroys the hidden tray window and exits the Win32 message loop cleanly.
func (a *App) Quit() {
	a.Invoke(func() {
		procDestroyWindow.Call(a.hwnd)
	})
}

func (a *App) drainQueue() {
	a.queueMu.Lock()
	items := a.queue
	a.queue = nil
	a.queueMu.Unlock()
	for _, fn := range items {
		fn()
	}
}

func (a *App) addTrayIcon() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.hwnd
	nid.uID = trayIconID
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayIcon
	nid.hIcon = a.icon
	copyUTF16(nid.szTip[:], a.currentTip)
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func (a *App) updateTrayIcon() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.hwnd
	nid.uID = trayIconID
	nid.uFlags = nifIcon | nifTip
	nid.hIcon = a.icon
	copyUTF16(nid.szTip[:], a.currentTip)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (a *App) removeTrayIcon() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.hwnd
	nid.uID = trayIconID
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

// statusLine은 트레이 메뉴의 비활성 첫 줄이다.
func statusLine(st MenuState) string {
	switch {
	case !st.HotkeyRegistered:
		return "CaptureAgent — Hotkey unavailable"
	case st.OpenCount == 1:
		return "CaptureAgent — 1 capture open"
	case st.OpenCount > 1:
		return fmt.Sprintf("CaptureAgent — %d captures open", st.OpenCount)
	}
	return "CaptureAgent — Ready (Win+Shift+A)"
}

// resetMenuItem은 초기화 항목의 라벨과 선택할 수 있는지를 돌려준다. 초기화하면 모든 캡처 창과
// 영상 창을 닫고 번호를 #1부터 다시 매기므로, 창이 열려 있거나 다음 번호가 #1을 넘었을 때 쓸 수 있다.
func resetMenuItem(st MenuState) (string, bool) {
	if st.OpenCount > 0 || st.NextNumber > 1 {
		return "Reset Numbering (Close All, Next #1)", true
	}
	return "Reset Numbering (Next: #1)", false
}

func (a *App) showContextMenu() {
	if a.cb.GetMenuState == nil {
		return
	}
	st := a.cb.GetMenuState()

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendItem := func(flags uintptr, id uintptr, label string) {
		if flags&mfSeparator != 0 {
			procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
			return
		}
		ptr, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(ptr)))
	}

	appendItem(mfString|mfDisabled|mfGrayed, 0, statusLine(st))
	appendItem(mfSeparator, 0, "")

	appendItem(mfString, CmdCapture, "Capture Region (Win + Shift + A)")
	if st.Recording {
		appendItem(mfString, CmdRecordVideo, "Stop Video Recording")
	} else {
		appendItem(mfString, CmdRecordVideo, "Record Region Video (15s)")
	}
	appendItem(mfString, CmdOpenAIChat, "Open AI Agent Chat")
	appendItem(mfString, CmdOpenFolder, "Open Captures Folder")
	appendItem(mfString, CmdOpenConfig, "Open Settings File")
	appendItem(mfSeparator, 0, "")

	closeAllFlags := uintptr(mfString)
	closeAllLabel := "Close All Captures"
	if st.OpenCount == 0 {
		closeAllFlags |= mfDisabled | mfGrayed
	} else {
		closeAllLabel = fmt.Sprintf("Close All Captures (%d)", st.OpenCount)
	}
	appendItem(closeAllFlags, CmdCloseAll, closeAllLabel)

	resetLabel, resetEnabled := resetMenuItem(st)
	resetFlags := uintptr(mfString)
	if !resetEnabled {
		resetFlags |= mfDisabled | mfGrayed
	}
	appendItem(resetFlags, CmdResetNumber, resetLabel)

	appendItem(mfSeparator, 0, "")
	autoFlags := uintptr(mfString)
	if st.AutoStart {
		autoFlags |= mfChecked
	}
	appendItem(autoFlags, CmdAutoStart, "Launch on Windows Startup")

	appendItem(mfSeparator, 0, "")
	appendItem(mfString, CmdExit, "Quit")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(a.hwnd)

	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmBottomAlign|tpmReturnCmd|tpmNonotify,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		a.hwnd,
		0,
	)
	procPostMessageW.Call(a.hwnd, wmNull, 0, 0)

	if cmd != 0 && a.cb.OnMenuCommand != nil {
		a.cb.OnMenuCommand(int(cmd))
	}
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	activeAppMu.Lock()
	app := activeApp
	activeAppMu.Unlock()

	if app != nil {
		if app.taskbarCreated != 0 && msg == app.taskbarCreated {
			app.addTrayIcon()
			return 0
		}

		if app.alreadyRunning != 0 && msg == app.alreadyRunning {
			app.showBalloon(trayTitle, alreadyRunningBody, false)
			return 0
		}

		switch msg {
		case wmHotKey:
			if wParam == captureHotkeyID && app.cb.OnHotkey != nil {
				app.cb.OnHotkey()
			}
			return 0

		case wmAppHotkey:
			if app.cb.OnHotkey != nil {
				app.cb.OnHotkey()
			}
			return 0

		case wmAppInvoke:
			app.drainQueue()
			return 0

		case wmTrayIcon:
			ev := uint32(lParam & 0xFFFF)
			if ev == wmRButtonUp || ev == wmLButtonUp || ev == wmContextMenu {
				app.showContextMenu()
			}
			return 0

		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func copyUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	encoded := utf16.Encode([]rune(s))
	n := len(encoded)
	if n >= len(dst) {
		n = len(dst) - 1
	}
	copy(dst[:n], encoded[:n])
	dst[n] = 0
}
