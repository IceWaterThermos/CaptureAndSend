//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

const (
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE = (DPI_AWARENESS_CONTEXT)-3
	dpiAwarenessContextPerMonitorAware = ^uintptr(2)

	monitorDefaultToNull    = 0x00000000
	monitorDefaultToNearest = 0x00000002
)

// Rect mirrors Win32 RECT.
type Rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// Width returns Right - Left.
func (r Rect) Width() int32 { return r.Right - r.Left }

// Height returns Bottom - Top.
func (r Rect) Height() int32 { return r.Bottom - r.Top }

type monitorInfo struct {
	cbSize    uint32
	rcMonitor Rect
	rcWork    Rect
	dwFlags   uint32
}

var (
	modUser32 = syscall.NewLazyDLL("user32.dll")

	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = modUser32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	procMonitorFromRect               = modUser32.NewProc("MonitorFromRect")
	procMonitorFromPoint              = modUser32.NewProc("MonitorFromPoint")

	modShcore            = syscall.NewLazyDLL("shcore.dll")
	procGetDpiForMonitor = modShcore.NewProc("GetDpiForMonitor")
	mdtEffectiveDPI      = uintptr(0)
	procGetMonitorInfoW  = modUser32.NewProc("GetMonitorInfoW")
)

// EnablePerMonitorDPIAwareness enables Per-Monitor V2 DPI awareness so virtual screen
// coordinates and window sizing are exact physical pixels on multi-monitor / scaled setups.
func EnablePerMonitorDPIAwareness() {
	if err := procSetProcessDpiAwarenessContext.Find(); err == nil {
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2); r != 0 {
			return
		}
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAware); r != 0 {
			return
		}
	}
	if err := procSetProcessDPIAware.Find(); err == nil {
		procSetProcessDPIAware.Call()
	}
}

// GetWindowDPI returns the DPI of the given window (defaults to 96 if unavailable).
func GetWindowDPI(hwnd uintptr) int32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi > 0 {
			return int32(dpi)
		}
	}
	return 96
}

// MonitorDPIAt은 화면 좌표 (x, y)에 가장 가까운 모니터의 DPI를 돌려준다. 프로세스가 모니터별 DPI를
// 인식하므로 모니터마다 다른 배율이 그대로 나온다. 알 수 없으면(Windows 8.1 이전 등) 0이다.
func MonitorDPIAt(x, y int32) int32 {
	if procGetDpiForMonitor.Find() != nil {
		return 0
	}
	packed := uintptr(uint32(x)) | uintptr(uint32(y))<<32
	hMon, _, _ := procMonitorFromPoint.Call(packed, monitorDefaultToNearest)
	if hMon == 0 {
		return 0
	}
	var dpiX, dpiY uint32
	if hr, _, _ := procGetDpiForMonitor.Call(hMon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY))); hr != 0 || dpiY == 0 {
		return 0
	}
	return int32(dpiY)
}

// ScaleDPI scales a 96-DPI pixel value to the target DPI.
func ScaleDPI(px, dpi int32) int32 {
	if dpi <= 0 {
		dpi = 96
	}
	return (px*dpi + 48) / 96
}

// WorkAreaAt은 화면 좌표 (x, y)가 어느 모니터의 작업 영역(작업 표시줄 제외) 안에 있으면 그 작업 영역을
// 돌려준다. 어느 모니터에도 없거나 작업 표시줄 위면 false다.
func WorkAreaAt(x, y int32) (Rect, bool) {
	packed := uintptr(uint32(x)) | uintptr(uint32(y))<<32
	hMon, _, _ := procMonitorFromPoint.Call(packed, monitorDefaultToNull)
	if hMon == 0 {
		return Rect{}, false
	}
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return Rect{}, false
	}
	w := mi.rcWork
	if x < w.Left || x >= w.Right || y < w.Top || y >= w.Bottom {
		return Rect{}, false
	}
	return w, true
}

// PointOnMonitor는 화면 좌표 (x, y)가 어느 모니터 위에 있는지 알려 준다. 작업 표시줄 자리도 모니터 위로 친다.
func PointOnMonitor(x, y int32) bool {
	packed := uintptr(uint32(x)) | uintptr(uint32(y))<<32
	hMon, _, _ := procMonitorFromPoint.Call(packed, monitorDefaultToNull)
	return hMon != 0
}

// WorkAreaForRect returns the work area (excluding taskbar) of the monitor nearest to r.
func WorkAreaForRect(r Rect) (Rect, bool) {
	hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNearest)
	if hMon == 0 {
		return Rect{}, false
	}
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	if ok == 0 {
		return Rect{}, false
	}
	return mi.rcWork, true
}
