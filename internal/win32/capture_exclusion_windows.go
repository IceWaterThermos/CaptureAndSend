//go:build windows

package win32

import (
	"sync"
	"syscall"
	"unsafe"
)

// 화면을 얼리거나 녹화하는 동안 이 앱의 창(캡처 창, 영상 클립 카드, AI Chat 등)이 결과에 찍히지 않게 한다.
// 창은 화면에 그대로 보이지만 화면 캡처에서는 빠진다(WDA_EXCLUDEFROMCAPTURE, Windows 10 2004 이상).
// 그보다 오래된 Windows에서는 이 값이 실패하지 않고 WDA_MONITOR처럼 창 자리를 검게 찍으므로, 빌드 번호를
// 확인해 그때는 창을 잠시 숨긴다.

const (
	wdaNone               = 0x00000000
	wdaExcludeFromCapture = 0x00000011

	swHide            = 0
	swShowNA          = 8 // 크기·활성 상태를 바꾸지 않고 다시 보인다(최소화된 창은 최소화된 채로)
	captureFlushCount = 2

	// excludeFromCaptureBuild는 WDA_EXCLUDEFROMCAPTURE가 동작하는 첫 빌드(Windows 10 2004)다.
	excludeFromCaptureBuild = 19041
)

type exclusionMethod int

const (
	excludedByAffinity exclusionMethod = iota + 1
	excludedByHiding
)

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	modNtdll    = syscall.NewLazyDLL("ntdll.dll")

	procRtlGetVersion = modNtdll.NewProc("RtlGetVersion")

	// excludeByAffinity가 거짓이면 캡처 제외 대신 창을 숨긴다. 테스트는 숨기는 경로를 확인하려고 바꾼다.
	excludeByAffinity = supportsExcludeFromCapture

	procEnumWindows              = modUser32.NewProc("EnumWindows")
	procGetWindowThreadProcessId = modUser32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = modUser32.NewProc("IsWindowVisible")
	procIsWindow                 = modUser32.NewProc("IsWindow")
	procGetWindowDisplayAffinity = modUser32.NewProc("GetWindowDisplayAffinity")
	procSetWindowDisplayAffinity = modUser32.NewProc("SetWindowDisplayAffinity")
	procShowWindow               = modUser32.NewProc("ShowWindow")
	procGetCurrentProcessId      = modKernel32.NewProc("GetCurrentProcessId")
	procDwmFlush                 = modDwmapi.NewProc("DwmFlush")

	exclusionMu sync.Mutex
	excluded    = map[uintptr]exclusionMethod{}

	enumOnce     sync.Once
	enumCallback uintptr
	enumMu       sync.Mutex
	enumPID      uint32
	enumFound    []uintptr
)

// processWindows는 이 프로세스의 보이는 최상위 창을 돌려준다.
func processWindows() []uintptr {
	enumOnce.Do(func() {
		enumCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
			var pid uint32
			procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			if pid == enumPID {
				if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
					enumFound = append(enumFound, hwnd)
				}
			}
			return 1
		})
	})
	enumMu.Lock()
	defer enumMu.Unlock()
	pid, _, _ := procGetCurrentProcessId.Call()
	enumPID = uint32(pid)
	enumFound = nil
	procEnumWindows.Call(enumCallback, 0)
	out := enumFound
	enumFound = nil
	return out
}

// ExcludeAppWindowsFromCapture는 이 프로세스의 보이는 최상위 창을 화면 캡처에서 빼고, 바꾼 창 수를 돌려준다.
// 이미 캡처에서 빠진 창(오버레이, 녹화 HUD)과 다른 표시 보호를 쓰는 창은 건드리지 않는다. 여러 번 불러도
// 되며, 그때는 새로 생긴 창만 더 뺀다. 바꾼 창이 있으면 DWM이 화면을 다시 합성할 때까지 기다린 뒤에
// 돌아오므로, 곧바로 찍은 화면에는 이 창들이 없다. UI 스레드에서 부른다.
func ExcludeAppWindowsFromCapture() int {
	changed := 0
	for _, hwnd := range processWindows() {
		exclusionMu.Lock()
		_, done := excluded[hwnd]
		exclusionMu.Unlock()
		if done {
			continue
		}
		var affinity uint32
		if procGetWindowDisplayAffinity.Find() == nil {
			if ok, _, _ := procGetWindowDisplayAffinity.Call(hwnd, uintptr(unsafe.Pointer(&affinity))); ok == 0 {
				continue
			}
		}
		if affinity != wdaNone {
			continue
		}
		method := excludedByHiding
		if excludeByAffinity() && procSetWindowDisplayAffinity.Find() == nil {
			if ok, _, _ := procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture); ok != 0 {
				method = excludedByAffinity
			}
		}
		if method == excludedByHiding {
			procShowWindow.Call(hwnd, swHide)
		}
		exclusionMu.Lock()
		excluded[hwnd] = method
		exclusionMu.Unlock()
		changed++
	}
	if changed > 0 {
		waitForComposition()
	}
	return changed
}

// RestoreAppWindowsForCapture는 ExcludeAppWindowsFromCapture로 바꾼 창을 모두 원래대로 되돌린다.
// 그사이 닫힌 창은 건너뛴다. UI 스레드에서 부른다.
func RestoreAppWindowsForCapture() {
	exclusionMu.Lock()
	list := excluded
	excluded = map[uintptr]exclusionMethod{}
	exclusionMu.Unlock()
	for hwnd, method := range list {
		if alive, _, _ := procIsWindow.Call(hwnd); alive == 0 {
			continue
		}
		switch method {
		case excludedByAffinity:
			procSetWindowDisplayAffinity.Call(hwnd, wdaNone)
		case excludedByHiding:
			procShowWindow.Call(hwnd, swShowNA)
		}
	}
}

// IsExcludedFromCapture는 hwnd가 ExcludeAppWindowsFromCapture로 캡처에서 빠져 있는지 알려 준다.
func IsExcludedFromCapture(hwnd uintptr) bool {
	exclusionMu.Lock()
	defer exclusionMu.Unlock()
	_, ok := excluded[hwnd]
	return ok
}

type osVersionInfo struct {
	size, major, minor, build, platform uint32
	csdVersion                          [128]uint16
}

var (
	windowsBuildOnce sync.Once
	windowsBuildNum  uint32
)

// windowsBuild는 실제 Windows 빌드 번호를 돌려준다. 호환성 설정의 영향을 받지 않도록 RtlGetVersion을 쓴다.
// 알 수 없으면 0이다.
func windowsBuild() uint32 {
	windowsBuildOnce.Do(func() {
		if procRtlGetVersion.Find() != nil {
			return
		}
		vi := osVersionInfo{size: uint32(unsafe.Sizeof(osVersionInfo{}))}
		if status, _, _ := procRtlGetVersion.Call(uintptr(unsafe.Pointer(&vi))); status == 0 {
			windowsBuildNum = vi.build
		}
	})
	return windowsBuildNum
}

// supportsExcludeFromCapture는 WDA_EXCLUDEFROMCAPTURE로 창을 캡처에서 뺄 수 있는지 알려 준다.
func supportsExcludeFromCapture() bool {
	return windowsBuild() >= excludeFromCaptureBuild
}

// ExcludeFromCaptureSupported는 창을 화면에 보이면서 화면 캡처에서만 뺄 수 있는지 알려 준다. 거짓이면
// 캡처 영역 위에 둔 창이 캡처에 찍힌다(캡처 제외를 걸어 두면 그 자리가 검게 찍힌다).
func ExcludeFromCaptureSupported() bool {
	return supportsExcludeFromCapture()
}

// waitForComposition은 DWM이 화면을 두 번 다시 합성할 때까지 기다린다. 창 표시 방식을 바꾼 결과가
// 화면 캡처에 반영되려면 다음 합성이 끝나야 하기 때문이다.
func waitForComposition() {
	if procDwmFlush.Find() != nil {
		return
	}
	for i := 0; i < captureFlushCount; i++ {
		procDwmFlush.Call()
	}
}
