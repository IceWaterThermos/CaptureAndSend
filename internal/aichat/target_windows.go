//go:build windows

package aichat

import (
	"math"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	gwlExStyle   = ^uintptr(19) // GWL_EXSTYLE (-20)
	dwmwaCloaked = 14
	gaRoot       = 2

	processQueryLimitedInfo = 0x1000

	whMouseLL     = 14
	llmhfInjected = 0x00000001 // MSLLHOOKSTRUCT.flags: SendInput으로 만든 입력
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
)

var (
	procEnumWindows              = modUser32.NewProc("EnumWindows")
	procIsWindow                 = modUser32.NewProc("IsWindow")
	procIsWindowVisible          = modUser32.NewProc("IsWindowVisible")
	procGetWindowLongPtrW        = modUser32.NewProc("GetWindowLongPtrW")
	procGetWindowRect            = modUser32.NewProc("GetWindowRect")
	procGetClassNameW            = modUser32.NewProc("GetClassNameW")
	procGetWindowThreadProcessId = modUser32.NewProc("GetWindowThreadProcessId")
	procGetAncestor              = modUser32.NewProc("GetAncestor")
	procWindowFromPoint          = modUser32.NewProc("WindowFromPoint")
	procSetWindowsHookExW        = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx      = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx           = modUser32.NewProc("CallNextHookEx")
	procDwmGetWindowAttribute    = modDwmapi.NewProc("DwmGetWindowAttribute")

	procGetCurrentProcessId    = modKernel32.NewProc("GetCurrentProcessId")
	procOpenProcess            = modKernel32.NewProc("OpenProcess")
	procCloseHandle            = modKernel32.NewProc("CloseHandle")
	procQueryFullProcessImageW = modKernel32.NewProc("QueryFullProcessImageNameW")
)

var (
	errNoTarget        = &userError{"Choose a chat window", "Click the target button and choose an Antigravity, Claude or Codex window."}
	errTargetNotFound  = &userError{"Chat window not found", "The chosen app has no open window. Open it, or choose another window with the target button."}
	errTargetAmbiguous = &userError{"Choose the chat window again", "The app has several windows and none has the saved title. Choose one with the target button."}
)

// AppWindow는 붙여넣은 메시지를 받을 수 있는 다른 애플리케이션의 보이는 최상위 창이다.
type AppWindow struct {
	HWND     uintptr
	Title    string
	ExePath  string
	Provider Provider // 앱이 Providers에 없으면 비어 있다
}

func currentPID() uint32 {
	pid, _, _ := procGetCurrentProcessId.Call()
	return uint32(pid)
}

func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func processImagePath(pid uint32) string {
	h, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	sz := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if ok == 0 || sz == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:sz])
}

func windowClassName(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func isWindowCloaked(hwnd uintptr) bool {
	if procDwmGetWindowAttribute.Find() != nil {
		return false
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	return hr == 0 && cloaked != 0
}

func windowAlive(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
		return false
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	return vis != 0
}

func rootWindow(hwnd uintptr) uintptr {
	if hwnd == 0 {
		return 0
	}
	root, _, _ := procGetAncestor.Call(hwnd, gaRoot)
	if root == 0 {
		return hwnd
	}
	return root
}

func rootWindowFromPoint(pt point) uintptr {
	// WindowFromPoint는 POINT를 값으로 받는다. x64에서는 레지스터 하나에 묶어 넘긴다.
	packed := uintptr(uint32(pt.x)) | uintptr(uint32(pt.y))<<32
	hwnd, _, _ := procWindowFromPoint.Call(packed)
	return rootWindow(hwnd)
}

// isEligibleAppWindow는 hwnd가 다른 프로세스의 실제로 보이는 앱 창인지 알려 준다.
func isEligibleAppWindow(hwnd uintptr, selfPID uint32) (uint32, bool) {
	if hwnd == 0 {
		return 0, false
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return 0, false
	}
	pid := windowPID(hwnd)
	if pid == 0 || pid == selfPID {
		return 0, false
	}
	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	if (exStyle & wsExToolWindow) != 0 {
		return 0, false
	}
	if isWindowCloaked(hwnd) {
		return 0, false
	}
	switch windowClassName(hwnd) {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Progman", "WorkerW", "Windows.UI.Core.CoreWindow", "tooltips_class32":
		return 0, false
	}
	// 최소화된 창은 GetWindowRect가 아주 작은 크기를 돌려주므로 크기 검사를 건너뛴다.
	// 보낼 때 창을 복원한다.
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic == 0 {
		var rc win32.Rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if rc.Width() < 120 || rc.Height() < 80 {
			return 0, false
		}
	}
	return pid, true
}

// EnumWindows에는 Go 콜백이 필요한데 syscall.NewCallback 슬롯은 반환되지 않는다(프로세스당 약 2000개).
// 그래서 콜백은 한 번만 만들고, 호출마다 달라지는 visitor는 잠금 아래에서 바꿔 끼운다.
var (
	enumMu    sync.Mutex
	enumOnce  sync.Once
	enumCB    uintptr
	enumVisit func(hwnd uintptr) bool
)

func enumTopLevelWindows(visit func(hwnd uintptr) bool) {
	enumOnce.Do(func() {
		enumCB = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
			if fn := enumVisit; fn != nil && !fn(hwnd) {
				return 0
			}
			return 1
		})
	})
	enumMu.Lock()
	defer enumMu.Unlock()
	enumVisit = visit
	procEnumWindows.Call(enumCB, 0)
	enumVisit = nil
}

func describeAppWindow(hwnd uintptr, pid uint32) AppWindow {
	exe := processImagePath(pid)
	prov, _ := ProviderForExe(exe)
	return AppWindow{
		HWND:     hwnd,
		Title:    strings.TrimSpace(getText(hwnd)),
		ExePath:  exe,
		Provider: prov,
	}
}

// listAppWindows는 다른 프로세스의 제목 있는 앱 창을 z-order 순서(맨 위가 먼저)로 돌려준다.
func listAppWindows() []AppWindow {
	selfPID := currentPID()
	var out []AppWindow
	enumTopLevelWindows(func(hwnd uintptr) bool {
		pid, ok := isEligibleAppWindow(hwnd, selfPID)
		if !ok {
			return true
		}
		aw := describeAppWindow(hwnd, pid)
		if aw.Title != "" {
			out = append(out, aw)
		}
		return true
	})
	return out
}

// matchesTarget은 창이 저장된 대상과 같은 앱에 속하는지 알려 준다.
// 실행 파일 경로 대신 앱 종류를 비교한다. Store 패키지 앱(Claude, Codex)은 업데이트할 때마다
// 버전이 붙은 새 폴더로 옮겨 가기 때문이다.
func matchesTarget(t TargetConfig, aw AppWindow) bool {
	if t.Provider != "" {
		return aw.Provider == t.Provider
	}
	p := strings.TrimSpace(t.ExePath)
	return p != "" && strings.EqualFold(p, strings.TrimSpace(aw.ExePath))
}

// chooseTargetWindow는 열려 있는 창 중에서 저장된 대상에 맞는 창을 고른다.
// 같은 앱이면서 제목도 같은 창을 먼저 고르고, 없으면 그 앱의 유일한 창을 고른다.
func chooseTargetWindow(t TargetConfig, windows []AppWindow) (AppWindow, error) {
	if t.IsEmpty() {
		return AppWindow{}, errNoTarget
	}
	var same []AppWindow
	for _, aw := range windows {
		if matchesTarget(t, aw) {
			same = append(same, aw)
		}
	}
	if t.Title != "" {
		for _, aw := range same {
			if aw.Title == t.Title {
				return aw, nil
			}
		}
	}
	switch len(same) {
	case 0:
		return AppWindow{}, errTargetNotFound
	case 1:
		return same[0], nil
	default:
		return AppWindow{}, errTargetAmbiguous
	}
}

// resolveTargetWindow는 저장된 대상에 해당하는 살아 있는 창을 돌려준다. 이번 실행에서 사용자가
// 고른 창이 아직 열려 있고 같은 앱에 속하면 그 창을 우선한다.
func resolveTargetWindow(t TargetConfig, current uintptr) (AppWindow, error) {
	if t.IsEmpty() {
		return AppWindow{}, errNoTarget
	}
	if windowAlive(current) {
		aw := describeAppWindow(current, windowPID(current))
		if matchesTarget(t, aw) {
			return aw, nil
		}
	}
	return chooseTargetWindow(t, listAppWindows())
}

// targetClickPoint는 저장된 입력란 위치를 창의 현재 사각형과 DPI에 맞는 화면 좌표로 바꾼다.
// 저장된 지점이 없거나 창 밖이면 ok가 false다.
func targetClickPoint(t TargetConfig, rc win32.Rect, dpi int32) (point, bool) {
	if !t.HasPoint || rc.Width() <= 0 || rc.Height() <= 0 {
		return point{}, false
	}
	if dpi <= 0 {
		dpi = 96
	}
	x := rc.Left + int32(math.Round(t.PointXRatio*float64(rc.Width())))
	y := rc.Bottom - int32(math.Round(t.PointYFromBottom*float64(dpi)/96.0))
	if x <= rc.Left || x >= rc.Right-1 || y <= rc.Top || y >= rc.Bottom-1 {
		return point{}, false
	}
	return point{x: x, y: y}, true
}

// pickPointToTarget은 사용자가 대상 창 안에서 클릭한 위치를 기록한다.
func pickPointToTarget(t TargetConfig, pt point, rc win32.Rect, dpi int32) TargetConfig {
	if rc.Width() <= 0 || rc.Height() <= 0 {
		return t
	}
	if dpi <= 0 {
		dpi = 96
	}
	t.HasPoint = true
	t.PointXRatio = float64(pt.x-rc.Left) / float64(rc.Width())
	t.PointYFromBottom = float64(rc.Bottom-pt.y) * 96.0 / float64(dpi)
	return t
}

// ---- 클릭으로 지정: 잠깐 켜 두는 저수준 마우스 훅이 대상 입력란의 클릭 한 번을 가로챈다.

type msllHookStruct struct {
	pt        point
	mouseData uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

var (
	pickMu         sync.Mutex
	pickOwner      *Window
	pickHook       uintptr
	pickCBOnce     sync.Once
	pickCB         uintptr
	pickSwallowUp  bool
	pickSwallowRUp bool
)

func pickMouseProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) >= 0 && lParam != 0 {
		pickMu.Lock()
		owner := pickOwner
		pickMu.Unlock()
		ms := (*msllHookStruct)(cPtr(lParam))
		// SendInput으로 만든 합성 클릭(보내기 중 입력칸 클릭 등)은 위치 지정으로 받지 않는다.
		if owner != nil && ms.flags&llmhfInjected == 0 {
			switch wParam {
			case wmLButtonDown:
				root := rootWindowFromPoint(ms.pt)
				// CaptureAgent 자신의 창에 한 클릭은 그대로 통과시켜 입력창을 계속 쓸 수 있게 한다.
				if root != 0 && windowPID(root) != currentPID() {
					owner.pickHWND = root
					owner.pickPt = ms.pt
					pickSwallowUp = true
					return 1
				}
			case wmLButtonUp:
				if pickSwallowUp {
					pickSwallowUp = false
					procPostMessageW.Call(owner.hwnd, wmPickResult, 1, 0)
					return 1
				}
			case wmRButtonDown:
				pickSwallowRUp = true
				return 1
			case wmRButtonUp:
				if pickSwallowRUp {
					pickSwallowRUp = false
					procPostMessageW.Call(owner.hwnd, wmPickResult, 0, 0)
					return 1
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return ret
}

func installPickHook(owner *Window) bool {
	pickCBOnce.Do(func() {
		pickCB = syscall.NewCallback(pickMouseProc)
	})
	pickMu.Lock()
	defer pickMu.Unlock()
	if pickHook != 0 {
		return true
	}
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	h, _, _ := procSetWindowsHookExW.Call(whMouseLL, pickCB, hInstance, 0)
	if h == 0 {
		return false
	}
	pickHook = h
	pickOwner = owner
	pickSwallowUp = false
	pickSwallowRUp = false
	return true
}

func removePickHook() {
	pickMu.Lock()
	defer pickMu.Unlock()
	if pickHook != 0 {
		procUnhookWindowsHookEx.Call(pickHook)
		pickHook = 0
	}
	pickOwner = nil
}
