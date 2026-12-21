//go:build windows

package viewer

import (
	"log"
	"sync"
	"syscall"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	ttsAlwaysTip = 0x01
	ttsNoPrefix  = 0x02

	ttfIdIsHwnd = 0x0001
	ttfTrack    = 0x0020
	ttfAbsolute = 0x0080

	ttmTrackActivate  = 0x0400 + 17
	ttmTrackPosition  = 0x0400 + 18
	ttmSetMaxTipWidth = 0x0400 + 24
	ttmAddToolW       = 0x0400 + 50
	ttmUpdateTipTextW = 0x0400 + 57

	iccBarClasses      = 0x00000004
	iccStandardClasses = 0x00004000

	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000
)

type initCommonControlsExStruct struct {
	dwSize uint32
	dwICC  uint32
}

// toolInfoW은 TTTOOLINFOW에서 comctl32 v6 전용 lpReserved를 뺀 V2 크기(64비트에서 64바이트) 구조체다.
// 앱 매니페스트가 없어 comctl32 v5가 로드되어도 TTM_ADDTOOLW가 받아들이는 크기다.
type toolInfoW struct {
	cbSize   uint32
	uFlags   uint32
	hwnd     uintptr
	uId      uintptr
	rect     win32.Rect
	hinst    uintptr
	lpszText *uint16
	lParam   uintptr
}

var (
	modComctl32            = syscall.NewLazyDLL("comctl32.dll")
	procInitCommonControls = modComctl32.NewProc("InitCommonControlsEx")
	procSendMessageW       = modUser32.NewProc("SendMessageW")
	procClientToScreen     = modUser32.NewProc("ClientToScreen")

	comctlInitOnce sync.Once
)

func ensureCommonControls() {
	comctlInitOnce.Do(func() {
		if procInitCommonControls.Find() == nil {
			icc := initCommonControlsExStruct{
				dwSize: uint32(unsafe.Sizeof(initCommonControlsExStruct{})),
				dwICC:  iccBarClasses | iccStandardClasses,
			}
			procInitCommonControls.Call(uintptr(unsafe.Pointer(&icc)))
		}
	})
}

type hoverTooltip struct {
	owner   uintptr
	hwnd    uintptr
	visible bool
	lastBtn int
}

func newHoverTooltip(owner uintptr) *hoverTooltip {
	ensureCommonControls()
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString("tooltips_class32")

	ttHwnd, _, _ := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow|wsExNoActivate),
		uintptr(unsafe.Pointer(clsPtr)),
		0,
		uintptr(wsPopup|ttsNoPrefix|ttsAlwaysTip),
		0, 0, 0, 0,
		owner,
		0,
		hInstance,
		0,
	)
	if ttHwnd == 0 {
		return nil
	}

	empty, _ := syscall.UTF16PtrFromString("")
	ti := toolInfoW{
		cbSize:   uint32(unsafe.Sizeof(toolInfoW{})),
		uFlags:   ttfIdIsHwnd | ttfTrack | ttfAbsolute,
		hwnd:     owner,
		uId:      owner,
		hinst:    hInstance,
		lpszText: empty,
	}
	added, _, _ := procSendMessageW.Call(ttHwnd, ttmAddToolW, 0, uintptr(unsafe.Pointer(&ti)))
	if added == 0 {
		// 도구가 등록되지 않으면 이후 툴팁 메시지가 모두 무시되므로 툴팁 없이 동작한다.
		log.Printf("[viewer] TTM_ADDTOOLW failed (cbSize=%d); tooltips disabled for this window", ti.cbSize)
		procDestroyWindow.Call(ttHwnd)
		return nil
	}
	procSendMessageW.Call(ttHwnd, ttmSetMaxTipWidth, 0, 320)

	return &hoverTooltip{
		owner: owner,
		hwnd:  ttHwnd,
	}
}

func (t *hoverTooltip) Show(text string, screenX, screenY int32, btnID int) {
	if t == nil || t.hwnd == 0 || text == "" {
		return
	}
	txtPtr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	ti := toolInfoW{
		cbSize:   uint32(unsafe.Sizeof(toolInfoW{})),
		uFlags:   ttfIdIsHwnd | ttfTrack | ttfAbsolute,
		hwnd:     t.owner,
		uId:      t.owner,
		lpszText: txtPtr,
	}
	procSendMessageW.Call(t.hwnd, ttmUpdateTipTextW, 0, uintptr(unsafe.Pointer(&ti)))
	lParam := uintptr(uint32(uint16(screenX)) | (uint32(uint16(screenY)) << 16))
	procSendMessageW.Call(t.hwnd, ttmTrackPosition, 0, lParam)
	if !t.visible {
		procSendMessageW.Call(t.hwnd, ttmTrackActivate, 1, uintptr(unsafe.Pointer(&ti)))
		t.visible = true
	}
	t.lastBtn = btnID
}

func (t *hoverTooltip) Hide() {
	if t == nil || t.hwnd == 0 || !t.visible {
		return
	}
	ti := toolInfoW{
		cbSize: uint32(unsafe.Sizeof(toolInfoW{})),
		uFlags: ttfIdIsHwnd | ttfTrack | ttfAbsolute,
		hwnd:   t.owner,
		uId:    t.owner,
	}
	procSendMessageW.Call(t.hwnd, ttmTrackActivate, 0, uintptr(unsafe.Pointer(&ti)))
	t.visible = false
	t.lastBtn = btnNone
}

func (t *hoverTooltip) Destroy() {
	if t == nil || t.hwnd == 0 {
		return
	}
	t.Hide()
	procDestroyWindow.Call(t.hwnd)
	t.hwnd = 0
}

// TooltipTextForButton returns the English tooltip label for any caption bar or toolbar control.
// copyFailed가 true이면 복사 실패 표시가 떠 있는 동안 복사 버튼의 문구를 바꾼다.
func TooltipTextForButton(btn int, pinned, canResetNum, copyFailed bool) string {
	switch btn {
	case btnResetNum:
		if canResetNum {
			return "Close all captures and restart at #1 in a new folder"
		}
		return "Numbering already starts at #1"
	case btnRect:
		return "Rectangle (R)"
	case btnEllipse:
		return "Ellipse / Circle (O)"
	case btnArrow:
		return "Arrow (A)"
	case btnCopy:
		if copyFailed {
			return "Copy failed (clipboard busy)"
		}
		return "Copy to clipboard (Ctrl+C)"
	case btnPin:
		if pinned {
			return "Unpin window"
		}
		return "Pin always on top"
	case btnClose:
		return "Close"
	case btnColorBase + 0:
		return "Color: Red"
	case btnColorBase + 1:
		return "Color: Amber"
	case btnColorBase + 2:
		return "Color: Green"
	case btnColorBase + 3:
		return "Color: Sky Blue"
	case btnColorBase + 4:
		return "Color: White"
	case btnStrokeBase + 0:
		return "Stroke: Thin"
	case btnStrokeBase + 1:
		return "Stroke: Medium"
	case btnStrokeBase + 2:
		return "Stroke: Thick"
	case btnUndo:
		return "Undo (Ctrl+Z)"
	case btnRedo:
		return "Redo (Ctrl+Y)"
	case btnClear:
		return "Clear all annotations (Ctrl+Z to undo)"
	case btnAIChat:
		return "Open AI Agent Chat"
	case btnStyleMenu:
		return "Drawing options"
	default:
		return ""
	}
}
