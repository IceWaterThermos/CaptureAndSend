//go:build windows

package recorder

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 녹화하는 동안 녹화 영역 둘레에 빨간 테두리를 그려 어디가 찍히고 있는지 보여 준다. 테두리 창은 화면
// 캡처에서 빠지므로 녹화에 찍히지 않고, 클릭은 아래 창으로 그대로 간다.

const (
	recFrameClassName = "CaptureAgentRecFrameClass"
	baseRecFrameWidth = 3 // 테두리 두께(96 DPI 기준 픽셀)

	wsExLayered     = 0x00080000
	wsExTransparent = 0x00000020
	lwaAlpha        = 0x00000002
	rgnDiff         = 4
)

var (
	procSetLayeredWindowAttributes = modUser32.NewProc("SetLayeredWindowAttributes")
	procSetWindowRgn               = modUser32.NewProc("SetWindowRgn")
	procCreateRectRgn              = modGdi32.NewProc("CreateRectRgn")
	procCombineRgn                 = modGdi32.NewProc("CombineRgn")

	recFrameClassOnce sync.Once
	recFrameClassErr  error
)

// recFrameRects는 녹화 영역 region 둘레에 두께 t인 테두리를 놓을 자리를 정한다. 테두리 창은 outer를
// 차지하고, inner를 뺀 부분만 그린다.
//
// 테두리는 녹화하는 화면을 가리지 않게 영역 바깥에 둔다. 바깥이 화면 밖인 변(화면 가장자리에 붙은 영역)은
// insideOK일 때만 영역 안쪽에 그린다. 안쪽 테두리는 캡처 제외가 되어야 녹화에 찍히지 않기 때문이다.
// 안쪽 테두리가 영역을 다 덮을 만큼 영역이 작으면 안쪽에는 그리지 않는다. 그릴 변이 없으면 ok가 거짓이다.
// onScreen은 화면 좌표가 어느 모니터 위에 있는지 알려 준다.
func recFrameRects(region win32.Rect, t int32, onScreen func(x, y int32) bool, insideOK bool) (outer, inner win32.Rect, ok bool) {
	outer, inner = region, region
	if t <= 0 || region.Width() <= 0 || region.Height() <= 0 {
		return outer, inner, false
	}
	cx := region.Left + region.Width()/2
	cy := region.Top + region.Height()/2

	if onScreen(cx, region.Top-1) {
		outer.Top -= t
	} else if insideOK {
		inner.Top += t
	}
	if onScreen(cx, region.Bottom) {
		outer.Bottom += t
	} else if insideOK {
		inner.Bottom -= t
	}
	if onScreen(region.Left-1, cy) {
		outer.Left -= t
	} else if insideOK {
		inner.Left += t
	}
	if onScreen(region.Right, cy) {
		outer.Right += t
	} else if insideOK {
		inner.Right -= t
	}

	if inner.Width() <= 0 || inner.Height() <= 0 {
		inner = region
	}
	return outer, inner, outer != inner
}

// recFrameWndProc는 테두리 창의 메시지를 처리한다. 배경은 창 클래스의 빨간 브러시로 칠해진다.
func recFrameWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmDpiChanged {
		// 녹화 영역은 물리 픽셀로 정해져 있으므로 배율이 바뀌어도 창을 옮기거나 키우지 않는다.
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func ensureRecFrameClass() error {
	recFrameClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(recFrameClassName)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		red, _, _ := procCreateSolidBrush.Call(rgbColor(239, 68, 68))
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(recFrameWndProc),
			hInstance:     hInstance,
			hCursor:       arrow,
			hbrBackground: red,
			lpszClassName: clsPtr,
		}
		if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			if red != 0 {
				procDeleteObject.Call(red)
			}
			recFrameClassErr = fmt.Errorf("RegisterClassExW(rec frame) failed: %v", err)
		}
	})
	return recFrameClassErr
}

// openRecFrame은 녹화 영역 region 둘레에 빨간 테두리 창을 연다. 창은 owner(녹화 HUD)가 소유하므로
// HUD가 닫힐 때 Windows가 함께 닫는다. 그릴 변이 없으면(모니터 하나 전체를 녹화하는데 캡처 제외를 못 쓸 때)
// 창을 열지 않고 0을 돌려준다.
func openRecFrame(owner uintptr, region win32.Rect) (uintptr, error) {
	if err := ensureRecFrameClass(); err != nil {
		return 0, err
	}

	// 창은 숨긴 채로 만들어 먼저 캡처에서 뺀다. 자리와 크기는 캡처 제외가 되었는지 알고 나서 정한다.
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(recFrameClassName)
	titlePtr, _ := syscall.UTF16PtrFromString("Recording Area")
	hwnd, _, err := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered|wsExTransparent),
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsPopup),
		uintptr(int64(region.Left)), uintptr(int64(region.Top)), uintptr(region.Width()), uintptr(region.Height()),
		owner, 0, hInstance, 0,
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW(rec frame) failed: %v", err)
	}

	// 캡처에서 빠진 창만 녹화 영역 안쪽에 그릴 수 있다. 빠지지 않은 창을 안쪽에 그리면 녹화에 찍힌다.
	// 캡처에서 빠진 창은 녹화 중에 앱 창을 캡처에서 뺄 때(ExcludeAppWindowsFromCapture)도 건너뛰므로 숨겨지지 않는다.
	excluded := false
	if procSetWindowDisplayAff.Find() == nil {
		ok, _, _ := procSetWindowDisplayAff.Call(hwnd, wdaExcludeFromCapture)
		excluded = ok != 0
	}
	dpi := win32.MonitorDPIAt(region.Left+region.Width()/2, region.Top+region.Height()/2)
	t := win32.ScaleDPI(baseRecFrameWidth, dpi)
	outer, inner, ok := recFrameRects(region, t, win32.PointOnMonitor, excluded && win32.ExcludeFromCaptureSupported())
	if !ok {
		procDestroyWindow.Call(hwnd)
		return 0, nil
	}
	procSetWindowPos.Call(hwnd, 0, uintptr(int64(outer.Left)), uintptr(int64(outer.Top)), uintptr(outer.Width()), uintptr(outer.Height()), swpNoZOrder|swpNoActivate)

	// 투명 창(WS_EX_LAYERED + WS_EX_TRANSPARENT)이어야 클릭이 아래 창으로 간다. 불투명도는 그대로 둔다.
	if ok, _, err := procSetLayeredWindowAttributes.Call(hwnd, 0, 255, lwaAlpha); ok == 0 {
		procDestroyWindow.Call(hwnd)
		return 0, fmt.Errorf("SetLayeredWindowAttributes failed: %v", err)
	}
	// 테두리 모양으로 창을 깎는다. 깎지 못하면 창이 녹화 영역을 빨갛게 덮으므로 창을 닫는다.
	if err := setFrameRegion(hwnd, outer, inner); err != nil {
		procDestroyWindow.Call(hwnd)
		return 0, err
	}
	procShowWindow.Call(hwnd, swShowNoAct)
	return hwnd, nil
}

// setFrameRegion은 창 모양을 outer에서 inner를 뺀 테두리로 정한다. 좌표는 화면 좌표다.
func setFrameRegion(hwnd uintptr, outer, inner win32.Rect) error {
	rgn, _, _ := procCreateRectRgn.Call(0, 0, uintptr(outer.Width()), uintptr(outer.Height()))
	if rgn == 0 {
		return fmt.Errorf("CreateRectRgn failed")
	}
	hole, _, _ := procCreateRectRgn.Call(
		uintptr(int64(inner.Left-outer.Left)), uintptr(int64(inner.Top-outer.Top)),
		uintptr(int64(inner.Right-outer.Left)), uintptr(int64(inner.Bottom-outer.Top)),
	)
	if hole == 0 {
		procDeleteObject.Call(rgn)
		return fmt.Errorf("CreateRectRgn failed")
	}
	kind, _, _ := procCombineRgn.Call(rgn, rgn, hole, rgnDiff)
	procDeleteObject.Call(hole)
	if kind == 0 { // ERROR
		procDeleteObject.Call(rgn)
		return fmt.Errorf("CombineRgn failed")
	}
	// 성공하면 영역은 Windows가 가지므로 지우지 않는다.
	if ok, _, err := procSetWindowRgn.Call(hwnd, rgn, 0); ok == 0 {
		procDeleteObject.Call(rgn)
		return fmt.Errorf("SetWindowRgn failed: %v", err)
	}
	return nil
}
