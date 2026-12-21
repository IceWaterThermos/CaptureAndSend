//go:build windows

package win32

import (
	"runtime"
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

type testWndClass struct {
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

var testClassOnce sync.Once

// 실제 화면 캡처(BitBlt)에서 이 앱의 창이 빠졌다가 되돌아오는지 확인한다.
func TestExcludeAppWindowsFromCapture(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	modGdi32 := syscall.NewLazyDLL("gdi32.dll")
	createBrush := modGdi32.NewProc("CreateSolidBrush")
	getPixel := modGdi32.NewProc("GetPixel")
	getDC := modUser32.NewProc("GetDC")
	releaseDC := modUser32.NewProc("ReleaseDC")
	registerClass := modUser32.NewProc("RegisterClassExW")
	createWindow := modUser32.NewProc("CreateWindowExW")
	destroyWindow := modUser32.NewProc("DestroyWindow")
	updateWindow := modUser32.NewProc("UpdateWindow")
	defProc := modUser32.NewProc("DefWindowProcW")
	getModule := modKernel32.NewProc("GetModuleHandleW")
	windowFromPoint := modUser32.NewProc("WindowFromPoint")

	const magenta = 0x00FF00FF // COLORREF 0x00BBGGRR
	hInst, _, _ := getModule.Call(0)
	cls, _ := syscall.UTF16PtrFromString("CaptureAgentExclusionTest")
	// 창 클래스와 배경 붓은 프로세스에 한 번만 만든다. -count로 되풀이할 때 지운 붓을 다시 쓰지 않게 한다.
	testClassOnce.Do(func() {
		brush, _, _ := createBrush.Call(magenta)
		wc := testWndClass{
			cbSize:        uint32(unsafe.Sizeof(testWndClass{})),
			lpfnWndProc:   syscall.NewCallback(func(h, m, w, l uintptr) uintptr { r, _, _ := defProc.Call(h, m, w, l); return r }),
			hInstance:     hInst,
			hbrBackground: brush,
			lpszClassName: cls,
		}
		registerClass.Call(uintptr(unsafe.Pointer(&wc)))
	})

	const x, y, size = 120, 120, 80
	const wsPopup, wsVisible = 0x80000000, 0x10000000
	const wsExTopmost, wsExToolWindow, wsExNoActivate = 0x8, 0x80, 0x08000000
	hwnd, _, err := createWindow.Call(wsExTopmost|wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(cls)), 0,
		wsPopup|wsVisible, x, y, size, size, 0, 0, hInst, 0)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW: %v", err)
	}
	defer destroyWindow.Call(hwnd)
	defer RestoreAppWindowsForCapture()
	updateWindow.Call(hwnd)
	waitForComposition()

	sample := func() uintptr {
		dc, _, _ := getDC.Call(0)
		defer releaseDC.Call(0, dc)
		c, _, _ := getPixel.Call(dc, x+size/2, y+size/2)
		return c
	}
	// 샘플 지점을 다른 창(다른 패키지 테스트의 창 등)이 가리면 화면 픽셀로 판단할 수 없으므로 건너뛴다.
	ownsPoint := func() bool {
		top, _, _ := windowFromPoint.Call(uintptr(uint32(x+size/2)) | uintptr(uint32(y+size/2))<<32)
		return top == hwnd
	}
	if c := sample(); c != magenta || !ownsPoint() {
		t.Skipf("the test window is not visible on screen (covered or no desktop session): got 0x%06x", c)
	}

	if n := ExcludeAppWindowsFromCapture(); n < 1 {
		t.Fatalf("ExcludeAppWindowsFromCapture changed %d windows", n)
	}
	if !IsExcludedFromCapture(hwnd) {
		t.Fatal("the test window must be recorded as excluded")
	}
	if c := sample(); c == magenta {
		t.Fatal("excluded window still appears in a screen capture")
	}
	// 다시 불러도 이미 뺀 창은 건드리지 않는다.
	if n := ExcludeAppWindowsFromCapture(); n != 0 {
		t.Fatalf("second call changed %d windows, want 0", n)
	}

	RestoreAppWindowsForCapture()
	if IsExcludedFromCapture(hwnd) {
		t.Fatal("restore must clear the excluded list")
	}
	waitForComposition()
	if !ownsPoint() {
		t.Skip("another window covered the test window while restoring")
	}
	if c := sample(); c != magenta {
		t.Fatalf("restored window must appear in a screen capture again, got 0x%06x", c)
	}
	var affinity uint32
	procGetWindowDisplayAffinity.Call(hwnd, uintptr(unsafe.Pointer(&affinity)))
	if affinity != wdaNone {
		t.Fatalf("display affinity after restore = 0x%x, want 0", affinity)
	}
}

func TestMonitorDPIAtUsesNearestMonitor(t *testing.T) {
	if procGetDpiForMonitor.Find() != nil {
		t.Skip("GetDpiForMonitor is not available")
	}
	dpi := MonitorDPIAt(1, 1)
	if dpi < 96 {
		t.Fatalf("MonitorDPIAt(1,1) = %d, want at least 96", dpi)
	}
	if far := MonitorDPIAt(-100000, -100000); far <= 0 {
		t.Fatalf("a point off every monitor must use the nearest monitor, got %d", far)
	}
}

func TestPointOnMonitor(t *testing.T) {
	// 주 모니터의 왼쪽 위는 언제나 (0, 0)이다.
	if !PointOnMonitor(0, 0) {
		t.Fatal("(0, 0) must be on the primary monitor")
	}
	if PointOnMonitor(-100000, -100000) {
		t.Fatal("a point far from every monitor must not be on a monitor")
	}
	if ExcludeFromCaptureSupported() != supportsExcludeFromCapture() {
		t.Fatal("ExcludeFromCaptureSupported must follow the Windows build check")
	}
}

// Windows 10 2004 이전처럼 캡처 제외를 쓸 수 없으면 창을 숨겼다가, 되돌릴 때 다시 보인다.
func TestExcludeAppWindowsFallsBackToHiding(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if build := windowsBuild(); build == 0 {
		t.Fatal("windowsBuild must read the build number")
	} else if build >= excludeFromCaptureBuild != supportsExcludeFromCapture() {
		t.Fatalf("supportsExcludeFromCapture disagrees with build %d", build)
	}

	saved := excludeByAffinity
	excludeByAffinity = func() bool { return false }
	defer func() { excludeByAffinity = saved }()

	createWindow := modUser32.NewProc("CreateWindowExW")
	destroyWindow := modUser32.NewProc("DestroyWindow")
	getModule := modKernel32.NewProc("GetModuleHandleW")
	hInst, _, _ := getModule.Call(0)
	cls, _ := syscall.UTF16PtrFromString("STATIC")
	const wsPopup, wsVisible = 0x80000000, 0x10000000
	const wsExToolWindow, wsExNoActivate = 0x80, 0x08000000
	hwnd, _, err := createWindow.Call(wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(cls)), 0,
		wsPopup|wsVisible, 140, 140, 40, 40, 0, 0, hInst, 0)
	if hwnd == 0 {
		t.Fatalf("CreateWindowExW: %v", err)
	}
	defer destroyWindow.Call(hwnd)
	defer RestoreAppWindowsForCapture()

	ExcludeAppWindowsFromCapture()
	if !IsExcludedFromCapture(hwnd) {
		t.Fatal("the window must be recorded as excluded")
	}
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
		t.Fatal("without capture exclusion the window must be hidden")
	}
	var affinity uint32
	procGetWindowDisplayAffinity.Call(hwnd, uintptr(unsafe.Pointer(&affinity)))
	if affinity != wdaNone {
		t.Fatalf("hiding must not change the display affinity, got 0x%x", affinity)
	}
	RestoreAppWindowsForCapture()
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		t.Fatal("restore must show the hidden window again")
	}
}
