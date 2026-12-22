//go:build windows

package aichat

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	chatClassName = "CaptureAgentAIChatWindowClass"

	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsChild        = 0x40000000
	wsTabStop      = 0x00010000
	wsThickFrame   = 0x00040000
	wsMinimizeBox  = 0x00020000
	wsSysMenu      = 0x00080000
	wsVScroll      = 0x00200000
	wsClipChildren = 0x02000000

	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000

	csHRedraw = 0x0002
	csVRedraw = 0x0001

	esLeft        = 0x0000
	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esWantReturn  = 0x1000

	wmDestroy      = 0x0002
	wmMove         = 0x0003
	wmSize         = 0x0005
	wmActivate     = 0x0006
	wmPaint        = 0x000F
	wmClose        = 0x0010
	wmEraseBkgnd   = 0x0014
	wmGetMinMax    = 0x0024
	wmSetFont      = 0x0030
	wmNcCalcSize   = 0x0083
	wmNcHitTest    = 0x0084
	wmNcActivate   = 0x0086
	wmKeyDown      = 0x0100
	wmChar         = 0x0102
	wmCommand      = 0x0111
	wmTimer        = 0x0113
	wmCtlColorEdit = 0x0133
	wmMouseMove    = 0x0200
	wmLButtonDown  = 0x0201
	wmLButtonUp    = 0x0202
	wmCaptureChgd  = 0x0215
	wmMouseLeave   = 0x02A3
	wmDpiChanged   = 0x02E0
	wmApp          = 0x8000
	wmChatResult   = wmApp + 10
	wmPickResult   = wmApp + 11

	htClient      = 1
	htCaption     = 2
	htLeft        = 10
	htRight       = 11
	htTop         = 12
	htTopLeft     = 13
	htTopRight    = 14
	htBottom      = 15
	htBottomLeft  = 16
	htBottomRight = 17

	tmeLeave = 0x00000002

	emSetSel       = 0x00B1
	emScrollCaret  = 0x00B7
	emGetLineCount = 0x00BA

	enChange = 0x0300
	sbVert   = 1

	swHide        = 0
	swShow        = 5
	swShowNA      = 8
	swRestore     = 9
	hwndTopmost   = ^uintptr(0)
	hwndNoTopmost = ^uintptr(1)
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swpFrameChgd  = 0x0020

	srcCopy      = 0x00CC0020
	dibRGBColors = 0
	biRGB        = 0
	transparent  = 1
	idcArrow     = 32512
	vkReturn     = 0x0D
	vkControl    = 0x11
	vkKeyA       = 0x41

	dtLeft        = 0x00000000
	dtSingleLine  = 0x00000020
	dtVCenter     = 0x00000004
	dtEndEllipsis = 0x00008000
	dtNoPrefix    = 0x00000800

	mfString     = 0x00000000
	mfGrayed     = 0x00000001
	mfChecked    = 0x00000008
	mfSeparator  = 0x00000800
	tpmReturnCmd = 0x0100
	tpmNonotify  = 0x0080

	gwlpWndProc = ^uintptr(3)

	dwmwaWindowCornerPreference = 33
	dwmwcpRoundSmall            = 3

	ttsAlwaysTip      = 0x01
	ttsNoPrefix       = 0x02
	ttfIdIsHwnd       = 0x0001
	ttfTrack          = 0x0020
	ttfAbsolute       = 0x0080
	ttmTrackActivate  = 0x0400 + 17
	ttmTrackPosition  = 0x0400 + 18
	ttmSetMaxTipWidth = 0x0400 + 24
	ttmAddToolW       = 0x0400 + 50
	ttmUpdateTipTextW = 0x0400 + 57

	niCompositionStr = 0x0015
	cpsComplete      = 0x0001

	timerSentFlash   = 1
	timerTooltip     = 2
	timerPickTimeout = 3
	timerTarget      = 4

	// targetRefreshMs는 입력창이 보이는 동안 대상 창 제목을 다시 읽는 간격이다. Claude 앱은 대화를
	// 바꾸면 창 제목이 바뀌므로, 대상 알약이 늘 지금 대화를 보여 주게 한다.
	targetRefreshMs = 1000

	pickTimeoutMs = 30000

	idEditPrompt = 301

	// 앱별 입력란 메뉴 항목. Providers의 순서를 더한 값이다. 앱은 10개를 넘지 않아야 범위가 겹치지
	// 않는다(TestMenuIDRangesDoNotOverlap).
	menuIDPickBase   = 10
	menuIDForgetBase = 20
	menuIDWindowBase = 100
)

type point struct{ x, y int32 }

type minMaxInfo struct {
	ptReserved     point
	ptMaxSize      point
	ptMaxPosition  point
	ptMinTrackSize point
	ptMaxTrackSize point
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

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     win32.Rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type trackMouseEventStruct struct {
	cbSize      uint32
	dwFlags     uint32
	hwndTrack   uintptr
	dwHoverTime uint32
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type dwmMargins struct {
	cxLeftWidth    int32
	cxRightWidth   int32
	cyTopHeight    int32
	cyBottomHeight int32
}

// toolInfoW는 끝의 lpReserved 필드를 뺀 TTTOOLINFOW다(TTTOOLINFOW_V2_SIZE, x64에서 64바이트).
// comctl32 v5와 v6이 모두 받아들인다. v6의 전체 크기는 comctl32 v5가 거부한다.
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
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	modUxTheme  = syscall.NewLazyDLL("uxtheme.dll")
	modImm32    = syscall.NewLazyDLL("imm32.dll")

	procGetModuleHandleW             = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW             = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW              = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow                = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW               = modUser32.NewProc("DefWindowProcW")
	procCallWindowProcW              = modUser32.NewProc("CallWindowProcW")
	procSetWindowLongPtrW            = modUser32.NewProc("SetWindowLongPtrW")
	procLoadCursorW                  = modUser32.NewProc("LoadCursorW")
	procShowWindow                   = modUser32.NewProc("ShowWindow")
	procUpdateWindow                 = modUser32.NewProc("UpdateWindow")
	procIsIconic                     = modUser32.NewProc("IsIconic")
	procGetCursorPos                 = modUser32.NewProc("GetCursorPos")
	procShowScrollBar                = modUser32.NewProc("ShowScrollBar")
	procSetWindowTheme               = modUxTheme.NewProc("SetWindowTheme")
	procSetForegroundWindow          = modUser32.NewProc("SetForegroundWindow")
	procSetFocus                     = modUser32.NewProc("SetFocus")
	procMoveWindow                   = modUser32.NewProc("MoveWindow")
	procSetWindowPos                 = modUser32.NewProc("SetWindowPos")
	procGetClientRect                = modUser32.NewProc("GetClientRect")
	procScreenToClient               = modUser32.NewProc("ScreenToClient")
	procClientToScreen               = modUser32.NewProc("ClientToScreen")
	procGetWindowTextLenW            = modUser32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW               = modUser32.NewProc("GetWindowTextW")
	procSetWindowTextW               = modUser32.NewProc("SetWindowTextW")
	procSendMessageW                 = modUser32.NewProc("SendMessageW")
	procPostMessageW                 = modUser32.NewProc("PostMessageW")
	procInvalidateRect               = modUser32.NewProc("InvalidateRect")
	procBeginPaint                   = modUser32.NewProc("BeginPaint")
	procEndPaint                     = modUser32.NewProc("EndPaint")
	procDrawTextW                    = modUser32.NewProc("DrawTextW")
	procSetCapture                   = modUser32.NewProc("SetCapture")
	procReleaseCapture               = modUser32.NewProc("ReleaseCapture")
	procTrackMouseEvent              = modUser32.NewProc("TrackMouseEvent")
	procGetKeyState                  = modUser32.NewProc("GetKeyState")
	procSetTimer                     = modUser32.NewProc("SetTimer")
	procKillTimer                    = modUser32.NewProc("KillTimer")
	procCreatePopupMenu              = modUser32.NewProc("CreatePopupMenu")
	procDestroyMenu                  = modUser32.NewProc("DestroyMenu")
	procAppendMenuW                  = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu               = modUser32.NewProc("TrackPopupMenu")
	procCreateCompatibleDC           = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC                     = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection             = modGdi32.NewProc("CreateDIBSection")
	procSelectObject                 = modGdi32.NewProc("SelectObject")
	procDeleteObject                 = modGdi32.NewProc("DeleteObject")
	procBitBlt                       = modGdi32.NewProc("BitBlt")
	procCreateFontW                  = modGdi32.NewProc("CreateFontW")
	procCreateSolidBrush             = modGdi32.NewProc("CreateSolidBrush")
	procSetTextColor                 = modGdi32.NewProc("SetTextColor")
	procSetBkColor                   = modGdi32.NewProc("SetBkColor")
	procSetBkMode                    = modGdi32.NewProc("SetBkMode")
	procGdiFlush                     = modGdi32.NewProc("GdiFlush")
	procDwmSetWindowAttribute        = modDwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClientArea = modDwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procImmGetContext                = modImm32.NewProc("ImmGetContext")
	procImmReleaseContext            = modImm32.NewProc("ImmReleaseContext")
	procImmNotifyIME                 = modImm32.NewProc("ImmNotifyIME")
)

var (
	chatClassOnce sync.Once
	chatClassErr  error

	chatRegMu sync.Mutex
	chatReg   = make(map[uintptr]*Window)

	promptSubMu    sync.Mutex
	promptSubOwner = make(map[uintptr]*Window)
	promptOrigProc = make(map[uintptr]uintptr)
	promptProcOnce sync.Once
	promptProcCB   uintptr
)

type statusKind int

const (
	statusInfo statusKind = iota
	statusOK
	statusWarn
	statusError
)

// pasteOutcome은 붙여넣기 고루틴이 UI 스레드로 돌려주는 결과다.
type pasteOutcome struct {
	err      error
	app      string
	attached int
	checked  bool // 입력란 포커스를 UI Automation으로 확인했다
}

// Window는 떠 있는 AI Chat 입력창이다. 열려 있는 캡처와 입력한 메시지를 고른 Antigravity /
// Claude / Codex 데스크톱 창에 붙여넣고 Enter를 누른다.
type Window struct {
	appIcon        uintptr
	getAttachments func() []Attachment
	actions        CaptureActions

	hwnd    uintptr
	ttHwnd  uintptr
	ttShown bool
	dpi     int32
	pinned  bool
	focused bool

	hoverHit      int
	pressedHit    int
	trackingMouse bool

	editPrompt uintptr
	ime        imeInline    // 입력창에서 진행 중인 IME 조합(밑줄로 그린다)
	imeUndo    imeUndoState // IME로 입력한 글자의 실행 취소 기록
	// shownTargetTitle은 대상 알약에 마지막으로 그린 창 제목이다. 사용자가 실제로 본 대화다.
	shownTargetTitle string
	// sendAfterPick이 참이면 입력란 클릭 지정이 끝나는 대로 보내기를 이어 간다.
	sendAfterPick bool
	// pickProvider는 입력란을 지정하는 앱이다. 비어 있으면 어느 앱이든 받는다.
	pickProvider Provider

	fontTitle   uintptr
	fontPrompt  uintptr
	fontSmall   uintptr
	promptBrush uintptr

	cfg         Config
	disableSave bool

	// targetHWND는 이번 실행에서 고른 살아 있는 창이고, targetTitle은 그 창의 현재 제목이다.
	targetHWND  uintptr
	targetTitle string
	// targetAmbiguous는 같은 앱 창이 여럿 열려 있어 저장된 대상을 하나로 정하지 못한 상태다.
	targetAmbiguous bool
	// sentPrompt는 보내기를 누른 순간의 편집기 글이다. 보내는 동안 글이 바뀌지 않았을 때만
	// 성공 뒤에 새 템플릿으로 비운다.
	sentPrompt string

	attachText   string
	attachCount  int
	statusText   string
	statusDetail string
	statusKind   statusKind
	sentFlash    bool

	// 클릭으로 지정하는 상태다. UI 스레드에서만 쓴다(마우스 훅도 UI 스레드에서 돈다).
	picking  bool
	pickHWND uintptr
	pickPt   point

	mu         sync.Mutex
	sending    bool
	lastResult *pasteOutcome
}

// NewWindow는 AI Chat 입력창 컨트롤러를 만든다. 네이티브 HWND는 Show / EnsureCreated에서 처음
// 필요할 때 만든다.
func NewWindow(appIcon uintptr, getAttachments func() []Attachment) *Window {
	return &Window{
		appIcon:        appIcon,
		getAttachments: getAttachments,
		dpi:            96,
		focused:        true,
		cfg:            LoadConfig(),
	}
}

// CaptureActions는 캡션 버튼이 실행할 앱 동작이다. 모든 콜백은 UI 스레드에서 실행되며,
// nil인 동작의 버튼은 눌러도 아무 일도 하지 않는다.
type CaptureActions struct {
	Capture        func()     // 화면 영역 캡처를 시작한다
	PinAll         func() int // 열린 캡처 창과 영상 클립 카드를 모두 항상 위에 고정하고, 고정한 창 수를 돌려준다
	UnpinAll       func() int // 고정된 캡처 창과 영상 클립 카드를 모두 풀고, 푼 창 수를 돌려준다
	CloseAll       func()     // 모든 캡처 창과 영상 클립을 닫는다
	ResetNumbering func()     // 모두 닫고 다음 캡처를 #1로 되돌린다

	// PinCounts는 열린 캡처 창과 영상 클립 카드 가운데 고정된 수와 전체 수를 돌려준다. 모두 고정되어 있으면
	// Pin all 버튼이 모두 풀기 버튼으로 바뀐다. 그릴 때마다 부르므로 가벼워야 한다.
	PinCounts func() (pinned, total int)
}

// SetCaptureActions는 캡션 버튼 Capture, Pin all captures(모두 고정되어 있으면 Unpin all),
// Close all captures, Reset numbering에 동작을 연결한다.
func (w *Window) SetCaptureActions(a CaptureActions) {
	w.actions = a
}

// HWND는 네이티브 Win32 핸들을 돌려준다. 아직 만들지 않았으면 0이다.
func (w *Window) HWND() uintptr { return w.hwnd }

// IsPinned는 입력창이 항상 위에 고정되어 있는지 알려 준다.
func (w *Window) IsPinned() bool { return w.pinned }

// SetPinned는 입력창의 항상 위 고정 상태를 바꾼다.
func (w *Window) SetPinned(pinned bool) {
	w.pinned = pinned
	if w.hwnd != 0 {
		insertAfter := hwndNoTopmost
		if pinned {
			insertAfter = hwndTopmost
		}
		procSetWindowPos.Call(w.hwnd, insertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

// ComputeBottomCenterRect는 창을 workArea 아래쪽에 가로 가운데로 배치한다.
func ComputeBottomCenterRect(winW, winH int32, work win32.Rect, bottomMargin int32) win32.Rect {
	if work.Width() <= 0 || work.Height() <= 0 {
		return win32.Rect{Left: 140, Top: 120, Right: 140 + winW, Bottom: 120 + winH}
	}
	x := work.Left + (work.Width()-winW)/2
	y := work.Bottom - winH - bottomMargin
	if x < work.Left {
		x = work.Left
	}
	if y < work.Top {
		y = work.Top
	}
	if x+winW > work.Right {
		x = work.Right - winW
	}
	if y+winH > work.Bottom {
		y = work.Bottom - winH
	}
	return win32.Rect{Left: x, Top: y, Right: x + winW, Bottom: y + winH}
}

func currentMonitorWorkArea() win32.Rect {
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	r := win32.Rect{Left: pt.x, Top: pt.y, Right: pt.x + 1, Bottom: pt.y + 1}
	if work, ok := win32.WorkAreaForRect(r); ok && work.Width() > 0 && work.Height() > 0 {
		return work
	}
	return win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
}

// EnsureCreated는 숨겨진 입력창을 활성 모니터의 아래쪽 가운데에 만든다.
func (w *Window) EnsureCreated() error {
	if w.hwnd != 0 {
		return nil
	}
	if err := ensureChatClass(w.appIcon); err != nil {
		return err
	}
	w.promptBrush, _, _ = procCreateSolidBrush.Call(rgbColor(28, 30, 38)) // #1C1E26 카드 바탕색

	workArea := currentMonitorWorkArea()
	initRC := ComputeBottomCenterRect(500, 260, workArea, 28)

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(chatClassName)
	titlePtr, _ := syscall.UTF16PtrFromString("CaptureAgent — AI Chat")

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsPopup|wsThickFrame|wsMinimizeBox|wsSysMenu|wsClipChildren),
		uintptr(int64(initRC.Left)), uintptr(int64(initRC.Top)),
		uintptr(initRC.Width()), uintptr(initRC.Height()),
		0, 0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		w.cleanupGDI()
		return fmt.Errorf("CreateWindowExW(aichat) failed: %v", err)
	}
	w.hwnd = hwnd
	w.dpi = win32.GetWindowDPI(hwnd)

	chatRegMu.Lock()
	chatReg[hwnd] = w
	chatRegMu.Unlock()

	applyDWMChrome(hwnd)
	w.initTooltip(hInstance)
	w.createChildren(hInstance)
	w.rebuildFonts()
	w.applyFonts()

	dpiW := win32.ScaleDPI(500, w.dpi)
	dpiH := win32.ScaleDPI(260, w.dpi)
	dpiRC := ComputeBottomCenterRect(dpiW, dpiH, workArea, win32.ScaleDPI(28, w.dpi))
	procSetWindowPos.Call(
		hwnd, hwndNoTopmost,
		uintptr(int64(dpiRC.Left)), uintptr(int64(dpiRC.Top)),
		uintptr(dpiRC.Width()), uintptr(dpiRC.Height()),
		swpFrameChgd|swpNoActivate,
	)

	var rc win32.Rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w.layoutChildren(rc.Width(), rc.Height())
	w.refreshTarget()
	w.RefreshAttachments(true)
	procSetTimer.Call(hwnd, timerTarget, targetRefreshMs, 0)
	return nil
}

// Show는 입력창을 보여 주고 포커스를 주며, 열린 캡처를 동기화하고 캐럿을 " : " 바로 뒤에 둔다.
func (w *Window) Show() error {
	if err := w.EnsureCreated(); err != nil {
		return err
	}
	w.refreshTarget()
	w.RefreshAttachments(true)
	if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
		procShowWindow.Call(w.hwnd, swRestore)
	} else {
		procShowWindow.Call(w.hwnd, swShow)
	}
	procUpdateWindow.Call(w.hwnd)
	procSetForegroundWindow.Call(w.hwnd)
	procSetFocus.Call(w.editPrompt)
	w.placeCaretAfterColon()
	return nil
}

// Destroy는 애플리케이션을 끝낼 때 입력창을 완전히 없앤다.
func (w *Window) Destroy() {
	if w.picking {
		removePickHook()
		w.picking = false
	}
	// 클립보드 소유 창이 사라지기 전에 남은 클립보드 복구를 끝낸다.
	flushClipboardRestore()
	if w.hwnd != 0 {
		procDestroyWindow.Call(w.hwnd)
	}
}

// RefreshPinState는 캡처 창이나 클립 카드의 고정 상태가 바뀌었을 때 Pin all 버튼을 다시 그린다.
func (w *Window) RefreshPinState() {
	if w.hwnd != 0 {
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

// allWindowsPinned는 이 AI Chat 창과 열린 모든 캡처 창·클립 카드가 항상 위에 고정되어 있는지 알려 준다.
func (w *Window) allWindowsPinned() bool {
	if !w.pinned {
		return false
	}
	if w.attachCount == 0 {
		return true
	}
	if w.actions.PinCounts == nil {
		return false
	}
	pinned, total := w.actions.PinCounts()
	return total > 0 && pinned == total
}

// RefreshAttachments는 첨부 요약을 갱신하고, 프롬프트 템플릿을 지금 열린 캡처와 번호 표시에
// 맞춘다.
func (w *Window) RefreshAttachments(syncTemplate bool) {
	if w.hwnd == 0 {
		return
	}
	var items []Attachment
	if w.getAttachments != nil {
		items = w.getAttachments()
	}
	w.attachText = formatCompactAttachments(items)
	w.attachCount = len(items)
	if syncTemplate {
		cur := getText(w.editPrompt)
		synced := SyncPromptTemplate(cur, items)
		if synced != cur {
			// 내용을 바꿀 때만 조합을 확정한다. 녹화가 끝나는 등 비동기로 오는 갱신이 입력 중인 음절을
			// 쓸데없이 끊지 않게 한다. 조합 글자는 이미 입력창에 들어 있으므로 확정 전후 내용이 같다.
			w.finishComposition()
			cur = getText(w.editPrompt)
			synced = SyncPromptTemplate(cur, items)
			setText(w.editPrompt, synced)
			w.updatePromptScrollBar()
			w.placeCaretAfterColon()
		}
	}
	procInvalidateRect.Call(w.hwnd, 0, 0)
}

func (w *Window) updatePromptScrollBar() {
	if w.editPrompt == 0 {
		return
	}
	var rc win32.Rect
	procGetClientRect.Call(w.editPrompt, uintptr(unsafe.Pointer(&rc)))
	lineCount, _, _ := procSendMessageW.Call(w.editPrompt, emGetLineCount, 0, 0)
	lineH := win32.ScaleDPI(19, w.dpi)
	if lineH < 12 {
		lineH = 12
	}
	visibleLines := int(rc.Height() / lineH)
	if visibleLines < 1 {
		visibleLines = 1
	}
	needsScroll := uintptr(0)
	if int(lineCount) > visibleLines {
		needsScroll = 1
	}
	procShowScrollBar.Call(w.editPrompt, sbVert, needsScroll)
}

func (w *Window) placeCaretAfterColon() {
	if w.editPrompt == 0 {
		return
	}
	w.finishComposition()
	pos := uintptr(FirstUnfilledCaretPos(getText(w.editPrompt)))
	procSendMessageW.Call(w.editPrompt, emSetSel, pos, pos)
	procSendMessageW.Call(w.editPrompt, emScrollCaret, 0, 0)
}

func formatCompactAttachments(items []Attachment) string {
	sorted := sortAttachments(items)
	if len(sorted) == 0 {
		return "No open captures"
	}
	parts := make([]string, 0, len(sorted))
	for _, it := range sorted {
		if it.Kind == "video" {
			parts = append(parts, fmt.Sprintf("#%d (video %.1fs)", it.ID, it.Duration.Seconds()))
		} else if it.ShapeCount > 0 {
			parts = append(parts, fmt.Sprintf("#%d (%d)", it.ID, it.ShapeCount))
		} else {
			parts = append(parts, fmt.Sprintf("#%d", it.ID))
		}
	}
	return strings.Join(parts, "  ·  ")
}

func (w *Window) createChildren(hInstance uintptr) {
	clsEdit, _ := syscall.UTF16PtrFromString("EDIT")
	empty, _ := syscall.UTF16PtrFromString("")

	// 테두리가 없는 여러 줄 메시지 편집기다. 다크 모드 세로 스크롤바는 자동으로 숨는다.
	w.editPrompt, _, _ = procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsEdit)),
		uintptr(unsafe.Pointer(empty)),
		wsChild|wsVisible|wsTabStop|wsVScroll|esLeft|esMultiline|esAutoVScroll|esWantReturn,
		0, 0, 10, 10,
		w.hwnd,
		idEditPrompt,
		hInstance,
		0,
	)
	if procSetWindowTheme.Find() == nil {
		themePtr, _ := syscall.UTF16PtrFromString("DarkMode_Explorer")
		procSetWindowTheme.Call(w.editPrompt, uintptr(unsafe.Pointer(themePtr)), 0)
	}
	procShowScrollBar.Call(w.editPrompt, sbVert, 0)

	// Ctrl+Enter(보내기)와 Ctrl+A(전체 선택)를 처리하려고 편집기를 서브클래싱한다.
	promptProcOnce.Do(func() {
		promptProcCB = syscall.NewCallback(promptEditSubclassProc)
	})
	orig, _, _ := procSetWindowLongPtrW.Call(w.editPrompt, gwlpWndProc, promptProcCB)
	promptSubMu.Lock()
	promptSubOwner[w.editPrompt] = w
	promptOrigProc[w.editPrompt] = orig
	promptSubMu.Unlock()
}

func (w *Window) rebuildFonts() {
	for _, f := range []*uintptr{&w.fontTitle, &w.fontPrompt, &w.fontSmall} {
		if *f != 0 {
			procDeleteObject.Call(*f)
			*f = 0
		}
	}
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	titleH := -win32.ScaleDPI(12, w.dpi)
	w.fontTitle, _, _ = procCreateFontW.Call(uintptr(int64(titleH)), 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	promptH := -win32.ScaleDPI(14, w.dpi)
	w.fontPrompt, _, _ = procCreateFontW.Call(uintptr(int64(promptH)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	smallH := -win32.ScaleDPI(12, w.dpi)
	w.fontSmall, _, _ = procCreateFontW.Call(uintptr(int64(smallH)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
}

func (w *Window) applyFonts() {
	if w.editPrompt != 0 {
		procSendMessageW.Call(w.editPrompt, wmSetFont, w.fontPrompt, 1)
	}
}

func (w *Window) clientLayout() composerLayout {
	var rc win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	return computeComposerLayout(rc.Width(), rc.Height(), w.dpi)
}

func (w *Window) layoutChildren(cw, ch int32) {
	lay := computeComposerLayout(cw, ch, w.dpi)
	if w.editPrompt != 0 {
		r := lay.promptBox
		procMoveWindow.Call(w.editPrompt, uintptr(int64(r.Left)), uintptr(int64(r.Top)), uintptr(max32(1, r.Width())), uintptr(max32(1, r.Height())), 1)
		w.updatePromptScrollBar()
	}
}

func (w *Window) persistConfig() {
	if w.disableSave {
		return
	}
	if err := SaveConfig(w.cfg); err != nil {
		log.Printf("[aichat] 설정 저장 실패: %v", err)
	}
}

func (w *Window) setStatus(kind statusKind, text, detail string) {
	w.statusKind = kind
	w.statusText = text
	w.statusDetail = detail
	if w.hwnd != 0 {
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

func (w *Window) setStatusFromError(err error) {
	var ue *userError
	if errors.As(err, &ue) {
		w.setStatus(statusError, ue.short, ue.detail)
		return
	}
	w.setStatus(statusError, "Paste failed", err.Error())
}

// refreshTarget은 고른 채팅 창을 다시 찾는다. 그 창은 닫혔다가 다시 열렸을 수 있다.
func (w *Window) refreshTarget() {
	t := w.cfg.Target
	w.targetAmbiguous = false
	if t.IsEmpty() {
		w.targetHWND, w.targetTitle = 0, ""
		return
	}
	aw, err := resolveTargetWindow(t, w.targetHWND)
	if err != nil {
		w.targetHWND, w.targetTitle = 0, ""
		w.targetAmbiguous = errors.Is(err, errTargetAmbiguous)
		return
	}
	w.targetHWND, w.targetTitle = aw.HWND, aw.Title
}

// 입력란 지정 상태(composerPaintState.inputBox, 대상 메뉴의 점).
const (
	inputBoxNone     = 0  // 대상이 없다. 점을 그리지 않는다
	inputBoxSet      = 1  // 칸 정보까지 지정됨(초록)
	inputBoxSpotOnly = 2  // 위치만 지정됨. 포커스를 확인하지 못한다(주황)
	inputBoxUnset    = -1 // 지정 안 됨(빨강)
)

// inputPointState는 저장된 입력란 하나의 지정 상태다.
func inputPointState(ip InputPoint, set bool) int {
	switch {
	case !set:
		return inputBoxUnset
	case ip.HasElement():
		return inputBoxSet
	default:
		return inputBoxSpotOnly
	}
}

// inputBoxState는 대상 알약에 그릴 입력란 지정 상태다.
func (w *Window) inputBoxState() int {
	switch {
	case w.cfg.Target.IsEmpty():
		return inputBoxNone
	case !w.cfg.Target.HasPoint:
		return inputBoxUnset
	}
	if ip, ok := w.cfg.InputPointFor(w.cfg.Target.Provider); ok {
		return inputPointState(ip, true)
	}
	return inputBoxSet
}

// menuItemInfoW는 Win32 MENUITEMINFOW와 같은 배치다.
type menuItemInfoW struct {
	cbSize, fMask, fType, fState, wID                            uint32
	hSubMenu, hbmpChecked, hbmpUnchecked, dwItemData, dwTypeData uintptr
	cch                                                          uint32
	hbmpItem                                                     uintptr
}

const miimBitmap = 0x00000080

var procSetMenuItemInfoW = modUser32.NewProc("SetMenuItemInfoW")

// setMenuItemBitmap은 메뉴 항목 id 앞에 비트맵을 붙인다.
func setMenuItemBitmap(hMenu, id, hbm uintptr) {
	if hbm == 0 {
		return
	}
	mii := menuItemInfoW{fMask: miimBitmap, hbmpItem: hbm}
	mii.cbSize = uint32(unsafe.Sizeof(mii))
	procSetMenuItemInfoW.Call(hMenu, id, 0, uintptr(unsafe.Pointer(&mii)))
}

// menuDotBitmap은 메뉴 항목에 붙일 색 점 비트맵(32비트, 미리 곱한 알파)을 만든다. 호출한 쪽이 지운다.
func menuDotBitmap(c rgba, dpi int32) uintptr {
	sz := win32.ScaleDPI(16, dpi)
	hbm, bits, err := createTopDownDIB(0, sz, sz)
	if err != nil {
		return 0
	}
	copy(unsafe.Slice((*byte)(bits), int(sz*sz*4)), buildDotBGRA(int(sz), c))
	return hbm
}

// onTargetTimer는 입력창이 보이는 동안 대상 창을 다시 읽고, 알약 글이 바뀌었으면 다시 그린다.
// 입력창이 숨어 있으면 아무것도 하지 않는다.
func (w *Window) onTargetTimer() {
	if vis, _, _ := procIsWindowVisible.Call(w.hwnd); vis == 0 {
		return
	}
	if w.picking {
		return
	}
	before := w.targetLabel()
	w.refreshTarget()
	if w.targetLabel() != before {
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

// titleChangeNeedsConfirm은 대상 창 제목(live)이 저장된 제목(saved)과 다를 때 한 번 더 눌러야
// 하는지 알려 준다. 대상 알약에 마지막으로 그린 제목(shown)과 같으면 사용자가 이미 본 대화다.
func titleChangeNeedsConfirm(saved, live, shown string) bool {
	return live != saved && live != shown
}

// targetLabel은 대상 알약에 표시할 글이다. 예: "Claude · Fix login bug".
func (w *Window) targetLabel() string {
	t := w.cfg.Target
	if t.IsEmpty() {
		return "Choose chat window"
	}
	app := t.AppLabel()
	if w.targetHWND == 0 {
		if w.targetAmbiguous {
			return app + " · choose window"
		}
		return app + " · not open"
	}
	disp := displayWindowTitle(app, w.targetTitle)
	if disp == "" || strings.EqualFold(disp, app) {
		return app
	}
	return app + " · " + disp
}

func menuText(s string) string {
	return strings.ReplaceAll(s, "&", "&&")
}

func appendMenuItem(hMenu, flags, id uintptr, label string) {
	ptr, _ := syscall.UTF16PtrFromString(label)
	procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

// showTargetMenu는 열려 있는 Antigravity / Claude / Codex 창을 제목으로 나열해 사용자가
// 붙여넣을 채팅("방")을 고르게 하고, 입력란 클릭 지정 명령도 함께 보여 준다.
func (w *Window) showTargetMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	windows := listAppWindows()
	var entries []AppWindow
	dots := map[int]uintptr{} // 입력란 상태별 점 비트맵. 메뉴를 닫은 뒤 지운다
	defer func() {
		for _, hbm := range dots {
			if hbm != 0 {
				procDeleteObject.Call(hbm)
			}
		}
	}()
	for i, spec := range Providers {
		if i > 0 {
			procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
		}
		appendMenuItem(hMenu, mfString|mfGrayed, 0, spec.DisplayName)
		found := false
		for _, aw := range windows {
			if aw.Provider != spec.Provider {
				continue
			}
			found = true
			entries = append(entries, aw)
			label := displayWindowTitle(spec.DisplayName, aw.Title)
			if label == "" {
				label = aw.Title
			}
			flags := uintptr(mfString)
			if aw.HWND == w.targetHWND {
				flags |= mfChecked
			}
			appendMenuItem(hMenu, flags, uintptr(menuIDWindowBase+len(entries)-1), "    "+menuText(label))
		}
		if !found {
			appendMenuItem(hMenu, mfString|mfGrayed, 0, "    (no open window)")
		}
		// 앱마다 입력란 위치를 따로 기억한다. 점 색이 지정 상태다(초록 지정됨, 주황 위치만 지정됨,
		// 빨강 지정 안 됨).
		ip, set := w.cfg.InputPointFor(spec.Provider)
		label := "    Pick input box by clicking…"
		switch {
		case set && ip.HasElement():
			label = "    Input box set · pick again…"
		case set:
			label = "    Input box set (spot only) · pick again…"
		}
		pickID := uintptr(menuIDPickBase + i)
		appendMenuItem(hMenu, mfString, pickID, label)
		k := inputPointState(ip, set)
		if dots[k] == 0 {
			dots[k] = menuDotBitmap(inputBoxColor(k), w.dpi)
		}
		setMenuItemBitmap(hMenu, pickID, dots[k])
		if set {
			appendMenuItem(hMenu, mfString, uintptr(menuIDForgetBase+i), "    Forget input box")
		}
	}

	lay := w.clientLayout()
	pt := point{x: lay.btnAgent.Left, y: lay.btnAgent.Bottom + 2}
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))
	cmd, _, _ := procTrackPopupMenu.Call(hMenu, tpmReturnCmd|tpmNonotify, uintptr(int64(pt.x)), uintptr(int64(pt.y)), 0, w.hwnd, 0)

	switch {
	case cmd >= menuIDPickBase && int(cmd)-menuIDPickBase < len(Providers):
		w.startPick(Providers[int(cmd)-menuIDPickBase].Provider)
	case cmd >= menuIDForgetBase && int(cmd)-menuIDForgetBase < len(Providers):
		spec := Providers[int(cmd)-menuIDForgetBase]
		w.cfg.forgetInputPoint(spec.Provider)
		w.persistConfig()
		w.setStatus(statusInfo, spec.DisplayName+" input box cleared", "")
		procInvalidateRect.Call(w.hwnd, 0, 0)
	case cmd >= menuIDWindowBase && int(cmd)-menuIDWindowBase < len(entries):
		w.selectTarget(entries[int(cmd)-menuIDWindowBase])
	}
}

func (w *Window) selectTarget(aw AppWindow) {
	// 입력란 위치는 앱마다 기억한다. 같은 앱의 모든 창에서 입력란은 같은 자리에 있다.
	w.cfg.Target = TargetConfig{Provider: aw.Provider, ExePath: aw.ExePath, Title: aw.Title}
	w.cfg.syncTargetPoint()
	w.targetHWND, w.targetTitle = aw.HWND, aw.Title
	w.persistConfig()
	w.setStatus(statusInfo, "", "")
}

// startPick은 앱 p의 채팅 입력란을 클릭으로 지정하기 시작한다. p가 비어 있으면 어느 앱이든 받는다.
func (w *Window) startPick(p Provider) {
	if w.picking {
		return
	}
	w.mu.Lock()
	busy := w.sending
	w.mu.Unlock()
	if busy {
		// 보내는 중에는 입력칸 클릭을 합성하므로 위치 지정을 시작하지 않는다.
		return
	}
	if !installPickHook(w) {
		w.setStatus(statusError, "Couldn't start picking", "The mouse hook for picking the input box could not be installed.")
		return
	}
	w.picking = true
	w.pickProvider = p
	procSetTimer.Call(w.hwnd, timerPickTimeout, pickTimeoutMs, 0)
	// 사용자가 입력란으로 마우스를 옮기는 동안 대상 앱이 접근성 트리를 만들게 해, 클릭한 칸의 정보를
	// 바로 읽을 수 있게 한다.
	var hwnds []uintptr
	for _, aw := range listAppWindows() {
		if p == "" || aw.Provider == p {
			hwnds = append(hwnds, aw.HWND)
		}
	}
	warmUpAccessibility(hwnds)
	if w.sendAfterPick {
		w.setStatus(statusWarn, "Click the chat input box to send",
			"Click the message box of the "+w.cfg.Target.AppLabel()+" window once. CaptureAgent remembers the spot, clicks it before every paste, and sends right away. Right-click to cancel.")
		return
	}
	if name := ProviderDisplayName(p); name != "" {
		w.setStatus(statusWarn, "Click the "+name+" input box…", "Click the message box of a "+name+" window. Right-click to cancel.")
		return
	}
	w.setStatus(statusWarn, "Click the chat input box…", "Click the message input box of an Antigravity, Claude or Codex window. Right-click to cancel.")
}

// finishPick은 클릭으로 지정하기를 끝낸다. 취소했거나 시간이 지났으면 ok가 false다.
func (w *Window) finishPick(ok bool, cancelText string) {
	if !w.picking {
		return
	}
	removePickHook()
	w.picking = false
	procKillTimer.Call(w.hwnd, timerPickTimeout)
	sendNext := w.sendAfterPick
	want := w.pickProvider
	w.sendAfterPick, w.pickProvider = false, ""
	if !ok {
		w.setStatus(statusInfo, cancelText, "")
		return
	}
	hwnd := w.pickHWND
	aw := describeAppWindow(hwnd, windowPID(hwnd))
	if aw.Provider == "" {
		w.setStatus(statusError, "Not a chat app window", "The clicked window is not Antigravity, Claude or Codex. Choose the input box again.")
		return
	}
	if want != "" && aw.Provider != want {
		name := ProviderDisplayName(want)
		w.setStatus(statusError, "Not a "+name+" window",
			"You clicked a "+ProviderDisplayName(aw.Provider)+" window. Pick the input box again and click the message box of a "+name+" window.")
		return
	}
	var rc win32.Rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	picked := pickPointToTarget(TargetConfig{Provider: aw.Provider}, w.pickPt, rc, win32.GetWindowDPI(hwnd))
	ip := InputPoint{XRatio: picked.PointXRatio, YFromBottom: picked.PointYFromBottom}
	// 누른 칸의 정체도 읽어 두면, 앱 안의 배치가 바뀌어도 보낼 때 같은 칸을 다시 찾는다.
	el, tracked := captureInputElement(w.pickPt, 2*time.Second)
	if tracked && isTerminalInput(el.Name, el.ClassName) {
		w.setStatus(statusError, "That's a terminal, not the message box",
			"Pasting into a terminal would run the text as a command. Pick the input box again and click the chat's message box.")
		return
	}
	if tracked {
		ip.ControlType, ip.Name, ip.ClassName, ip.RelX, ip.RelY = el.ControlType, el.Name, el.ClassName, el.RelX, el.RelY
	}
	log.Printf("[aichat] %s 입력란을 지정했다(칸 추적 %v)", ProviderDisplayName(aw.Provider), tracked)
	w.cfg.setInputPoint(aw.Provider, ip)
	// 지금 대상과 같은 앱이면(대상이 없거나 앱을 알 수 없는 옛 설정이어도) 클릭한 창을 대상으로 삼는다.
	// 다른 앱의 입력란만 지정했으면 대상은 그대로 둔다.
	if w.cfg.Target.IsEmpty() || w.cfg.Target.Provider == "" || w.cfg.Target.Provider == aw.Provider {
		w.cfg.Target = TargetConfig{Provider: aw.Provider, ExePath: aw.ExePath, Title: aw.Title}
		w.cfg.syncTargetPoint()
		w.targetHWND, w.targetTitle = hwnd, aw.Title
	}
	w.persistConfig()
	procInvalidateRect.Call(w.hwnd, 0, 0)
	if sendNext {
		// 클릭 지정 중의 클릭은 대상 창에 전달하지 않으므로 입력창이 아직 맨 앞 창이다. 그래서
		// 보내기가 대상 창을 앞으로 가져올 수 있다.
		w.handleSend()
		return
	}
	if !tracked {
		// 글 상자로 읽히지 않는 곳이다. 입력란 밖을 눌렀을 수 있으므로 알린다.
		w.setStatus(statusWarn, ProviderDisplayName(aw.Provider)+" input box set (spot only)",
			"CaptureAgent couldn't read a text box at this spot, so it will click the same spot in the window but can't check the focus. If you clicked outside the message box, pick it again.")
	} else {
		w.setStatus(statusOK, ProviderDisplayName(aw.Provider)+" input box set",
			"CaptureAgent finds this input box again even if the app's layout changes, and pastes only after it has the keyboard focus.")
	}
	procSetForegroundWindow.Call(w.hwnd)
}

// commitIMEComposition은 아직 진행 중인 한국어/일본어/중국어 IME 조합을 확정한다. Send를 누르기
// 직전에 입력한 마지막 음절도 메시지에 들어가게 하기 위해서다.
func commitIMEComposition(hwnd uintptr) {
	if hwnd == 0 || procImmGetContext.Find() != nil {
		return
	}
	himc, _, _ := procImmGetContext.Call(hwnd)
	if himc == 0 {
		return
	}
	procImmNotifyIME.Call(himc, niCompositionStr, cpsComplete, 0)
	procImmReleaseContext.Call(hwnd, himc)
}

// splitForPaste는 실제로 붙여넣을 첨부를 붙여넣는 순서대로 돌려준다.
func splitForPaste(items []Attachment) (images, videos []Attachment) {
	for _, it := range sortAttachments(items) {
		switch {
		case it.Kind == "video":
			if strings.TrimSpace(it.FilePath) != "" {
				videos = append(videos, it)
			}
		case it.ExportPNG != nil:
			images = append(images, it)
		}
	}
	return images, videos
}

func (w *Window) handleSend() {
	w.mu.Lock()
	busy := w.sending
	w.mu.Unlock()
	if busy {
		return
	}
	if w.picking {
		w.finishPick(false, "")
	}

	commitIMEComposition(w.editPrompt)
	prompt := getText(w.editPrompt)
	var items []Attachment
	if w.getAttachments != nil {
		items = w.getAttachments()
	}
	images, videos := splitForPaste(items)
	message := BuildPasteMessage(prompt, images, videos)
	if len(images)+len(videos) == 0 && strings.TrimSpace(stripEmptyTemplateLines(prompt)) == "" {
		w.setStatus(statusWarn, "Nothing to send", "Open a capture or type a message first.")
		return
	}

	t := w.cfg.Target
	aw, err := resolveTargetWindow(t, w.targetHWND)
	if err != nil {
		w.targetHWND, w.targetTitle = 0, ""
		w.targetAmbiguous = errors.Is(err, errTargetAmbiguous)
		w.setStatusFromError(err)
		return
	}
	w.targetHWND, w.targetTitle, w.targetAmbiguous = aw.HWND, aw.Title, false
	app := t.AppLabel()

	// 데스크톱 앱은 창 하나에 대화 하나를 보여 주고 제목이 그 대화 이름이다. 대상 알약에 이미 그린
	// 대화면 사용자가 보고 누른 것이므로 바로 보낸다. 알약을 그린 뒤에 대화가 바뀌었으면 다른
	// 채팅에 붙여넣지 않고 한 번 더 누르도록 요청한다.
	if aw.Title != t.Title {
		w.cfg.Target.Title = aw.Title
		w.persistConfig()
		if titleChangeNeedsConfirm(t.Title, aw.Title, w.shownTargetTitle) {
			log.Printf("[aichat] 대상 대화가 바뀌어 보내지 않았다(%s)", app)
			shown := displayWindowTitle(app, aw.Title)
			if shown == "" {
				shown = aw.Title
			}
			w.setStatus(statusWarn, "Chat changed — press Send again",
				fmt.Sprintf("%s now shows “%s”. Press Send again to paste there.", app, shown))
			procInvalidateRect.Call(w.hwnd, 0, 0)
			return
		}
	}

	// 입력란 위치를 모르면 붙여넣지 않고, 사용자가 입력란을 한 번 클릭하게 한 뒤 이어서 보낸다.
	// 클릭하지 않고 붙여넣으면 앱 안의 터미널이나 편집기에 글이 들어갈 수 있다.
	if !w.cfg.Target.HasPoint {
		log.Printf("[aichat] 입력란 위치가 없어 클릭 지정부터 한다(%s)", app)
		w.sendAfterPick = true
		w.startPick(w.cfg.Target.Provider)
		if !w.picking {
			w.sendAfterPick = false
		}
		return
	}

	pngs := make([][]byte, 0, len(images))
	for _, it := range images {
		data, err := it.ExportPNG()
		if err != nil {
			w.setStatus(statusError, fmt.Sprintf("Couldn't export #%d", it.ID), err.Error())
			return
		}
		pngs = append(pngs, data)
	}
	paths := make([]string, 0, len(videos))
	for _, it := range videos {
		paths = append(paths, it.FilePath)
	}

	input, _ := w.cfg.InputPointFor(w.cfg.Target.Provider)
	job := pasteJob{
		hwnd:        aw.HWND,
		clipOwner:   w.hwnd,
		returnFocus: w.pinned,
		target:      w.cfg.Target,
		input:       input,
		images:      pngs,
		videos:      paths,
		text:        message,
	}

	w.mu.Lock()
	w.sending = true
	w.mu.Unlock()
	w.sentPrompt = prompt
	w.sentFlash = false
	w.hideTooltip()
	w.setStatus(statusInfo, "Pasting into "+app+"…", "")

	// 입력창이 아직 맨 앞 창인 동안에는 Windows가 이 프로세스가 맨 앞 창을 채팅 창에 넘기는 것을
	// 허용한다. 그러면 붙여넣기 고루틴은 확인만 하면 된다.
	if iconic, _, _ := procIsIconic.Call(aw.HWND); iconic != 0 {
		procShowWindow.Call(aw.HWND, swRestore)
	}
	procSetForegroundWindow.Call(aw.HWND)
	if !w.pinned {
		procShowWindow.Call(w.hwnd, swHide)
	}

	hwnd := w.hwnd
	pinned := w.pinned
	attached := len(pngs) + len(paths)
	go func() {
		checked, err := runPasteJob(job)
		if err != nil {
			log.Printf("[aichat] 붙여넣기 실패(대상 %s): %v", app, err)
		}
		// 고정한 입력창은 보낸 뒤 바로 이어 쓸 수 있게 다시 앞으로 가져온다. 실패하면 고정하지 않았어도
		// 상태를 보여 주려고 가져온다. 채팅 창이 맨 앞이라 UI 스레드에서는 Windows가 거부할 수 있어
		// 맨 앞 창을 넘겨받는 방법(ensureForeground)을 여기서 쓴다.
		if err != nil || pinned {
			returnToComposer(hwnd, !pinned)
		}
		w.mu.Lock()
		w.lastResult = &pasteOutcome{err: err, app: app, attached: attached, checked: checked}
		w.sending = false
		w.mu.Unlock()
		procPostMessageW.Call(hwnd, wmChatResult, 0, 0)
	}()
}

func (w *Window) onAsyncResult() {
	w.mu.Lock()
	ar := w.lastResult
	w.lastResult = nil
	w.mu.Unlock()
	if ar == nil {
		procInvalidateRect.Call(w.hwnd, 0, 0)
		return
	}
	if ar.err != nil {
		// 실패가 보이도록 입력창을 다시 앞으로 가져온다.
		w.setStatusFromError(ar.err)
		procShowWindow.Call(w.hwnd, swShow)
		procSetForegroundWindow.Call(w.hwnd)
		w.focusPromptIfActive()
		return
	}
	w.sentFlash = true
	text := "Sent to " + ar.app
	if ar.attached > 0 {
		text += fmt.Sprintf(" · %d attached", ar.attached)
	}
	detail := ""
	if !ar.checked {
		detail = "The input box was clicked at its saved spot, but CaptureAgent couldn't confirm it had the keyboard focus. If text lands in the wrong place, pick the input box again."
	}
	w.setStatus(statusOK, text, detail)
	// 보낸 메모는 전달됐으므로 다음 메시지는 새 템플릿에서 시작한다. 보내는 동안 사용자가 글을
	// 고쳤으면 그 글을 지우지 않는다.
	if getText(w.editPrompt) == w.sentPrompt {
		w.finishComposition()
		var items []Attachment
		if w.getAttachments != nil {
			items = w.getAttachments()
		}
		setText(w.editPrompt, SyncPromptTemplate("", items))
		w.updatePromptScrollBar()
		w.placeCaretAfterColon()
	}
	w.sentPrompt = ""
	procSetTimer.Call(w.hwnd, timerSentFlash, 1600, 0)
	w.focusPromptIfActive()
}

// focusPromptIfActive는 입력창이 맨 앞 창이면 메시지 편집기에 키보드 포커스를 준다.
func (w *Window) focusPromptIfActive() {
	if fg, _, _ := procGetForegroundWindow.Call(); fg == w.hwnd && w.editPrompt != 0 {
		procSetFocus.Call(w.editPrompt)
	}
}

// returnToComposer는 보낸 뒤 입력창 hwnd를 다시 맨 앞 창으로 만든다. show면 숨겨 둔 창을 먼저 보인다.
// 붙여넣기 고루틴에서 부른다.
// 사용자가 최소화해 둔 입력창은 그대로 둔다. 채팅 앱에 합성 Alt 키를 보내지 않는다(bringToForeground).
func returnToComposer(hwnd uintptr, show bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if show {
		procShowWindow.Call(hwnd, swShowNA)
	} else if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return
	}
	if !bringToForeground(hwnd, focusTimeout, false) {
		log.Printf("[aichat] 보낸 뒤 입력창을 맨 앞으로 가져오지 못했다")
	}
}

func (w *Window) paint(hdc uintptr) {
	var rc win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	cw, ch := rc.Width(), rc.Height()
	if cw <= 0 || ch <= 0 {
		return
	}

	backDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if backDC == 0 {
		return
	}
	defer procDeleteDC.Call(backDC)

	backBmp, backBits, err := createTopDownDIB(backDC, cw, ch)
	if err != nil {
		return
	}
	defer procDeleteObject.Call(backBmp)

	oldBack, _, _ := procSelectObject.Call(backDC, backBmp)
	defer procSelectObject.Call(backDC, oldBack)

	lay := computeComposerLayout(cw, ch, w.dpi)
	w.mu.Lock()
	sending := w.sending
	w.mu.Unlock()

	backSlice := unsafe.Slice((*byte)(backBits), int(cw)*int(ch)*4)
	renderComposerBackbufferBGRA(backSlice, composerPaintState{
		cw:          cw,
		ch:          ch,
		dpi:         w.dpi,
		pinned:      w.pinned,
		focused:     w.focused,
		sending:     sending,
		sentFlash:   w.sentFlash,
		canCloseAll: w.attachCount > 0,
		canPinAll:   true,
		allPinned:   w.allWindowsPinned(),
		inputBox:    w.inputBoxState(),
		hoverHit:    w.hoverHit,
		pressedHit:  w.pressedHit,
		lay:         lay,
	})

	procSetBkMode.Call(backDC, transparent)
	s := func(px int32) int32 { return win32.ScaleDPI(px, w.dpi) }

	// 캡션 제목
	titleRC := win32.Rect{Left: s(10), Top: 1, Right: lay.btnCapture.Left - s(6), Bottom: lay.capH - 1}
	oldF, _, _ := procSelectObject.Call(backDC, w.fontTitle)
	if w.focused {
		procSetTextColor.Call(backDC, rgbColor(241, 245, 249))
	} else {
		procSetTextColor.Call(backDC, rgbColor(148, 163, 184))
	}
	drawTextLine(backDC, "AI Chat", titleRC)

	// 카드 위쪽 안의 첨부 요약 줄
	procSelectObject.Call(backDC, w.fontSmall)
	if w.attachCount == 0 {
		procSetTextColor.Call(backDC, rgbColor(100, 116, 139))
	} else {
		procSetTextColor.Call(backDC, rgbColor(56, 189, 248))
	}
	drawTextLine(backDC, w.attachText, lay.attachRow)

	// 대상 알약 글
	if w.targetHWND == 0 {
		procSetTextColor.Call(backDC, rgbColor(148, 163, 184))
	} else {
		procSetTextColor.Call(backDC, rgbColor(226, 232, 240))
	}
	agentTxtRC := win32.Rect{
		Left:   lay.btnAgent.Left + s(21),
		Top:    lay.btnAgent.Top,
		Right:  lay.btnAgent.Right - s(17),
		Bottom: lay.btnAgent.Bottom,
	}
	if w.inputBoxState() != 0 {
		agentTxtRC.Right = lay.btnAgent.Right - s(int32(agentDotInset)+6) // 상태 점과 겹치지 않게
	}
	drawTextLine(backDC, w.targetLabel(), agentTxtRC)
	w.shownTargetTitle = ""
	if w.targetHWND != 0 {
		w.shownTargetTitle = w.targetTitle
	}

	// 상태 문구(대기 중이면 키보드 안내)
	status := w.statusText
	switch {
	case status == "":
		status = "Ctrl+Enter to paste & send"
		procSetTextColor.Call(backDC, rgbColor(100, 116, 139))
	case w.statusKind == statusError:
		procSetTextColor.Call(backDC, rgbColor(248, 113, 113))
	case w.statusKind == statusWarn:
		procSetTextColor.Call(backDC, rgbColor(251, 191, 36))
	case w.statusKind == statusOK:
		procSetTextColor.Call(backDC, rgbColor(74, 222, 128))
	default:
		procSetTextColor.Call(backDC, rgbColor(148, 163, 184))
	}
	drawTextLine(backDC, status, lay.statusBox)

	procSelectObject.Call(backDC, oldF)
	procGdiFlush.Call()

	for i := 3; i < len(backSlice); i += 4 {
		backSlice[i] = 0xFF
	}
	procBitBlt.Call(hdc, 0, 0, uintptr(cw), uintptr(ch), backDC, 0, 0, srcCopy)
}

func hitRect(lay composerLayout, hit int) win32.Rect {
	switch hit {
	case hitPin:
		return lay.btnPin
	case hitClose:
		return lay.btnClose
	case hitCapture:
		return lay.btnCapture
	case hitPinAll:
		return lay.btnPinAll
	case hitCloseAll:
		return lay.btnCloseAll
	case hitReset:
		return lay.btnReset
	case hitAgent:
		return lay.btnAgent
	case hitSend:
		return lay.btnSend
	case hitStatus:
		return lay.statusBox
	}
	return win32.Rect{}
}

func (w *Window) hitControl(x, y, cw, ch int32) int {
	lay := computeComposerLayout(cw, ch, w.dpi)
	for _, hit := range []int{hitClose, hitPin, hitReset, hitCloseAll, hitPinAll, hitCapture, hitAgent, hitSend} {
		if inRect(x, y, hitRect(lay, hit)) {
			return hit
		}
	}
	if w.statusDetail != "" && inRect(x, y, lay.statusBox) {
		return hitStatus
	}
	return hitNone
}

func (w *Window) tooltipText(hit int) string {
	switch hit {
	case hitPin:
		if w.pinned {
			return "Unpin window"
		}
		return "Pin always on top"
	case hitClose:
		return "Close"
	case hitCapture:
		return "Capture region (Win + Shift + A)"
	case hitPinAll:
		if w.allWindowsPinned() {
			return "Unpin all windows (captures, clips & AI Chat)"
		}
		return "Pin all windows on top (captures, clips & AI Chat)"
	case hitCloseAll:
		if w.attachCount == 0 {
			return "No open captures"
		}
		return "Close all captures and clips"
	case hitReset:
		return "Close all captures and restart at #1 in a new folder"
	case hitAgent:
		if w.cfg.Target.IsEmpty() {
			return "Choose the chat window to paste into"
		}
		title := w.targetTitle
		if w.targetHWND == 0 {
			title = w.cfg.Target.Title
		}
		if title == "" {
			title = w.cfg.Target.AppLabel()
		}
		switch w.inputBoxState() {
		case inputBoxSet:
			return "Paste into: " + title + " · input box set (green). Click to change."
		case inputBoxSpotOnly:
			return "Paste into: " + title + " · input box set by spot only (amber): its focus can't be checked. Pick it again from the target menu. Click to change."
		}
		return "Paste into: " + title + " · input box not set (red): Send asks you to click it first. Click to change."
	case hitSend:
		w.mu.Lock()
		sending := w.sending
		w.mu.Unlock()
		if sending {
			return "Pasting…"
		}
		app := w.cfg.Target.AppLabel()
		if app == "" {
			app = "the chat window"
		}
		return "Paste captures and message into " + app + ", then press Enter (Ctrl+Enter)"
	case hitStatus:
		return w.statusDetail
	default:
		return ""
	}
}

func (w *Window) initTooltip(hInstance uintptr) {
	clsPtr, _ := syscall.UTF16PtrFromString("tooltips_class32")
	tt, _, _ := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow|wsExNoActivate),
		uintptr(unsafe.Pointer(clsPtr)),
		0,
		uintptr(wsPopup|ttsNoPrefix|ttsAlwaysTip),
		0, 0, 0, 0,
		w.hwnd, 0, hInstance, 0,
	)
	if tt == 0 {
		return
	}
	empty, _ := syscall.UTF16PtrFromString("")
	ti := toolInfoW{
		cbSize:   uint32(unsafe.Sizeof(toolInfoW{})),
		uFlags:   ttfIdIsHwnd | ttfTrack | ttfAbsolute,
		hwnd:     w.hwnd,
		uId:      w.hwnd,
		hinst:    hInstance,
		lpszText: empty,
	}
	if ok, _, _ := procSendMessageW.Call(tt, ttmAddToolW, 0, uintptr(unsafe.Pointer(&ti))); ok == 0 {
		log.Printf("[aichat] TTM_ADDTOOLW 실패: 툴팁을 쓰지 않는다")
		procDestroyWindow.Call(tt)
		return
	}
	procSendMessageW.Call(tt, ttmSetMaxTipWidth, 0, uintptr(win32.ScaleDPI(320, w.dpi)))
	w.ttHwnd = tt
}

func (w *Window) showTooltipNow() {
	if w.ttHwnd == 0 || w.hoverHit == hitNone {
		return
	}
	text := w.tooltipText(w.hoverHit)
	if text == "" {
		w.hideTooltip()
		return
	}
	anchor := hitRect(w.clientLayout(), w.hoverHit)
	pt := point{x: anchor.Left, y: anchor.Bottom + win32.ScaleDPI(5, w.dpi)}
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))

	txtPtr, _ := syscall.UTF16PtrFromString(text)
	ti := toolInfoW{
		cbSize:   uint32(unsafe.Sizeof(toolInfoW{})),
		uFlags:   ttfIdIsHwnd | ttfTrack | ttfAbsolute,
		hwnd:     w.hwnd,
		uId:      w.hwnd,
		lpszText: txtPtr,
	}
	procSendMessageW.Call(w.ttHwnd, ttmUpdateTipTextW, 0, uintptr(unsafe.Pointer(&ti)))
	lp := uintptr(uint32(uint16(pt.x)) | (uint32(uint16(pt.y)) << 16))
	procSendMessageW.Call(w.ttHwnd, ttmTrackPosition, 0, lp)
	if !w.ttShown {
		procSendMessageW.Call(w.ttHwnd, ttmTrackActivate, 1, uintptr(unsafe.Pointer(&ti)))
		w.ttShown = true
	}
}

func (w *Window) hideTooltip() {
	if w.hwnd != 0 {
		procKillTimer.Call(w.hwnd, timerTooltip)
	}
	if w.ttHwnd != 0 && w.ttShown {
		ti := toolInfoW{
			cbSize: uint32(unsafe.Sizeof(toolInfoW{})),
			uFlags: ttfIdIsHwnd | ttfTrack | ttfAbsolute,
			hwnd:   w.hwnd,
			uId:    w.hwnd,
		}
		procSendMessageW.Call(w.ttHwnd, ttmTrackActivate, 0, uintptr(unsafe.Pointer(&ti)))
		w.ttShown = false
	}
}

func (w *Window) cleanupGDI() {
	for _, f := range []*uintptr{&w.fontTitle, &w.fontPrompt, &w.fontSmall, &w.promptBrush} {
		if *f != 0 {
			procDeleteObject.Call(*f)
			*f = 0
		}
	}
}

func (w *Window) onButton(hit int) {
	switch hit {
	case hitPin:
		w.SetPinned(!w.pinned)
	case hitClose:
		if w.picking {
			w.finishPick(false, "")
		}
		w.persistConfig()
		procShowWindow.Call(w.hwnd, swHide)
	case hitCapture:
		if w.actions.Capture != nil {
			w.actions.Capture()
		}
	case hitPinAll:
		// AI Chat과 열린 캡처·클립이 모두 고정되어 있으면 모두 풀고, 하나라도 풀려 있으면 모두 고정한다.
		if w.allWindowsPinned() {
			w.unpinAllWindows()
		} else {
			w.pinAllWindows()
		}
	case hitCloseAll:
		if w.attachCount > 0 && w.actions.CloseAll != nil {
			w.actions.CloseAll()
		}
	case hitReset:
		if w.actions.ResetNumbering != nil {
			w.actions.ResetNumbering()
			w.setStatus(statusInfo, "Numbering restarts at #1 in a new folder", "")
		}
	case hitAgent:
		w.showTargetMenu()
	case hitSend:
		w.handleSend()
	}
}

// pinAllWindows는 열린 캡처 창, 영상 클립 카드, 그리고 이 AI Chat 창까지 모두 항상 위에 고정해 앞으로 가져온다.
// 이 입력창을 마지막에 올려 방금 누른 창이 캡처 창에 가려지지 않게 한다.
func (w *Window) pinAllWindows() {
	n := 0
	if w.actions.PinAll != nil {
		n += w.actions.PinAll()
	}
	w.SetPinned(true)
	n++
	switch n {
	case 1:
		w.setStatus(statusInfo, "Pinned 1 window on top", "")
	default:
		w.setStatus(statusInfo, fmt.Sprintf("Pinned %d windows on top", n), "")
	}
}

// unpinAllWindows는 고정된 캡처 창, 영상 클립 카드, 그리고 이 AI Chat 창의 고정을 모두 푼다.
func (w *Window) unpinAllWindows() {
	n := 0
	if w.actions.UnpinAll != nil {
		n += w.actions.UnpinAll()
	}
	if w.pinned {
		w.SetPinned(false)
		n++
	}
	switch n {
	case 0:
		w.setStatus(statusWarn, "No pinned windows", "")
	case 1:
		w.setStatus(statusInfo, "Unpinned 1 window", "")
	default:
		w.setStatus(statusInfo, fmt.Sprintf("Unpinned %d windows", n), "")
	}
}

func ensureChatClass(appIcon uintptr) error {
	chatClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(chatClassName)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         csHRedraw | csVRedraw,
			lpfnWndProc:   syscall.NewCallback(chatWndProc),
			hInstance:     hInstance,
			hIcon:         appIcon,
			hIconSm:       appIcon,
			hCursor:       arrow,
			lpszClassName: clsPtr,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			chatClassErr = fmt.Errorf("RegisterClassExW(aichat) failed: %v", err)
		}
	})
	return chatClassErr
}

func applyDWMChrome(hwnd uintptr) {
	if procDwmSetWindowAttribute.Find() == nil {
		pref := uint32(dwmwcpRoundSmall)
		procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&pref)), 4)
	}
	if procDwmExtendFrameIntoClientArea.Find() == nil {
		margins := dwmMargins{cyBottomHeight: 1}
		procDwmExtendFrameIntoClientArea.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	}
}

func chatWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	chatRegMu.Lock()
	w := chatReg[hwnd]
	chatRegMu.Unlock()

	if w != nil {
		switch msg {
		case wmNcCalcSize:
			if wParam != 0 {
				return 0
			}

		case wmNcActivate:
			return 1

		case wmEraseBkgnd:
			return 1

		case wmActivate:
			w.focused = (wParam & 0xFFFF) != 0
			if w.focused {
				// DefWindowProc로 넘기지 않으므로 포커스를 직접 준다. 주지 않으면 창이 활성이어도 키 입력이
				// 아무 곳에도 가지 않는다(보낸 뒤 다시 앞으로 왔을 때 등).
				if minimized := (wParam >> 16) & 0xFFFF; minimized == 0 && w.editPrompt != 0 {
					procSetFocus.Call(w.editPrompt)
				}
				// 채팅 창이 닫혔거나, 다시 열렸거나, 다른 대화로 바뀌었을 수 있다.
				w.refreshTarget()
			} else {
				w.hideTooltip()
			}
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmMove:
			w.hideTooltip()
			return 0

		case wmGetMinMax:
			if lParam != 0 {
				mmi := (*minMaxInfo)(cPtr(lParam))
				mmi.ptMinTrackSize.x = win32.ScaleDPI(420, w.dpi)
				mmi.ptMinTrackSize.y = win32.ScaleDPI(210, w.dpi)
				return 0
			}

		case wmSize:
			w.hideTooltip()
			cw := int32(lParam & 0xFFFF)
			ch := int32((lParam >> 16) & 0xFFFF)
			w.layoutChildren(cw, ch)
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmDpiChanged:
			newDPI := int32(wParam & 0xFFFF)
			if newDPI > 0 {
				w.dpi = newDPI
				w.rebuildFonts()
				w.applyFonts()
			}
			if lParam != 0 {
				suggested := (*win32.Rect)(cPtr(lParam))
				procSetWindowPos.Call(
					hwnd, 0,
					uintptr(int64(suggested.Left)),
					uintptr(int64(suggested.Top)),
					uintptr(suggested.Width()),
					uintptr(suggested.Height()),
					swpNoZOrder|swpNoActivate,
				)
			}
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			w.layoutChildren(rc.Width(), rc.Height())
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmNcHitTest:
			sx := int32(int16(lParam & 0xFFFF))
			sy := int32(int16((lParam >> 16) & 0xFFFF))
			pt := point{x: sx, y: sy}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			cw, ch := rc.Width(), rc.Height()
			lay := computeComposerLayout(cw, ch, w.dpi)
			m := win32.ScaleDPI(6, w.dpi)
			cp := win32.ScaleDPI(3, w.dpi)

			// 캡션 버튼 묶음은 맨 왼쪽의 Capture 버튼부터 시작한다. 그 왼쪽만 제목줄(창 이동)로 판정한다.
			buttonsLeft := lay.btnCapture.Left
			inButtons := pt.y >= cp && pt.y < lay.capH && pt.x >= buttonsLeft && pt.x < cw-cp
			if !inButtons {
				onL, onR := pt.x < m, pt.x >= cw-m
				onT, onB := pt.y < m, pt.y >= ch-m
				switch {
				case onT && onL:
					return htTopLeft
				case onT && onR:
					return htTopRight
				case onB && onL:
					return htBottomLeft
				case onB && onR:
					return htBottomRight
				case onL:
					return htLeft
				case onR:
					return htRight
				case onT:
					return htTop
				case onB:
					return htBottom
				}
			}
			if pt.y < lay.capH {
				if pt.x >= buttonsLeft {
					return htClient
				}
				return htCaption
			}
			return htClient

		case wmCommand:
			id := int(wParam & 0xFFFF)
			notify := int((wParam >> 16) & 0xFFFF)
			if id == idEditPrompt && notify == enChange {
				w.updatePromptScrollBar()
				return 0
			}

		case wmCtlColorEdit:
			hdc := wParam
			procSetTextColor.Call(hdc, rgbColor(241, 245, 249))
			procSetBkColor.Call(hdc, rgbColor(28, 30, 38))
			return w.promptBrush

		case wmMouseMove:
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			hit := w.hitControl(x, y, rc.Width(), rc.Height())
			if hit != w.hoverHit {
				w.hoverHit = hit
				procKillTimer.Call(hwnd, timerTooltip)
				if hit == hitNone {
					w.hideTooltip()
				} else if w.ttShown {
					w.showTooltipNow()
				} else {
					procSetTimer.Call(hwnd, timerTooltip, 320, 0)
				}
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			if !w.trackingMouse {
				tme := trackMouseEventStruct{
					cbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
					dwFlags:   tmeLeave,
					hwndTrack: hwnd,
				}
				procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
				w.trackingMouse = true
			}
			return 0

		case wmMouseLeave:
			w.trackingMouse = false
			w.hideTooltip()
			if w.hoverHit != hitNone {
				w.hoverHit = hitNone
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0

		case wmLButtonDown:
			w.hideTooltip()
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			hit := w.hitControl(x, y, rc.Width(), rc.Height())
			if hit != hitNone && hit != hitStatus {
				w.pressedHit = hit
				procSetCapture.Call(hwnd)
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}
			procSetFocus.Call(w.editPrompt)
			return 0

		case wmLButtonUp:
			if w.pressedHit != hitNone {
				pressed := w.pressedHit
				w.pressedHit = hitNone
				procReleaseCapture.Call()
				x := int32(int16(lParam & 0xFFFF))
				y := int32(int16((lParam >> 16) & 0xFFFF))
				var rc win32.Rect
				procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
				hit := w.hitControl(x, y, rc.Width(), rc.Height())
				procInvalidateRect.Call(hwnd, 0, 0)
				if hit == pressed {
					w.onButton(pressed)
				}
				return 0
			}

		case wmCaptureChgd:
			if w.pressedHit != hitNone {
				w.pressedHit = hitNone
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0

		case wmTimer:
			switch wParam {
			case timerSentFlash:
				procKillTimer.Call(hwnd, timerSentFlash)
				w.sentFlash = false
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			case timerTooltip:
				procKillTimer.Call(hwnd, timerTooltip)
				w.showTooltipNow()
				return 0
			case timerPickTimeout:
				w.finishPick(false, "Input box picking timed out")
				return 0
			case timerTarget:
				w.onTargetTimer()
				return 0
			}

		case wmChatResult:
			w.onAsyncResult()
			return 0

		case wmPickResult:
			w.finishPick(wParam != 0, "Input box picking cancelled")
			return 0

		case wmPaint:
			var ps paintStruct
			hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			if hdc != 0 {
				w.paint(hdc)
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			}
			return 0

		case wmClose:
			if w.picking {
				w.finishPick(false, "")
			}
			w.persistConfig()
			procShowWindow.Call(hwnd, swHide)
			return 0

		case wmDestroy:
			procKillTimer.Call(hwnd, timerSentFlash)
			procKillTimer.Call(hwnd, timerTooltip)
			procKillTimer.Call(hwnd, timerPickTimeout)
			if w.picking {
				removePickHook()
				w.picking = false
			}
			w.hideTooltip()
			if w.ttHwnd != 0 {
				procDestroyWindow.Call(w.ttHwnd)
				w.ttHwnd = 0
			}
			w.persistConfig()
			promptSubMu.Lock()
			delete(promptSubOwner, w.editPrompt)
			delete(promptOrigProc, w.editPrompt)
			promptSubMu.Unlock()

			chatRegMu.Lock()
			delete(chatReg, hwnd)
			chatRegMu.Unlock()
			w.cleanupGDI()
			w.hwnd = 0
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func promptEditSubclassProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	promptSubMu.Lock()
	w := promptSubOwner[hwnd]
	orig := promptOrigProc[hwnd]
	promptSubMu.Unlock()

	if w != nil {
		if msg == wmKeyDown {
			ctrl := isKeyDown(vkControl)
			if ctrl && wParam == vkReturn {
				w.handleSend()
				return 0
			}
			if ctrl && wParam == vkKeyA {
				w.finishComposition()
				procSendMessageW.Call(hwnd, emSetSel, 0, ^uintptr(0))
				return 0
			}
		}
		// 한국어 조합 글자를 반전 대신 밑줄로 보이게 IME 메시지를 직접 처리한다(ime_windows.go).
		handled, lp := w.handlePromptIME(hwnd, msg, lParam)
		if handled {
			if msg == wmUndo || msg == emUndo || msg == emCanUndo {
				return lp // 되돌렸으면(또는 되돌릴 수 있으면) 1
			}
			return 0
		}
		lParam = lp
		if msg == wmPaint && orig != 0 {
			ret, _, _ := procCallWindowProcW.Call(orig, hwnd, uintptr(msg), wParam, lParam)
			w.drawIMEUnderline(hwnd)
			return ret
		}
		// Ctrl+Enter는 줄바꿈 문자도 만든다. 메모에 남지 않도록 버린다.
		if msg == wmChar && wParam == 10 {
			return 0
		}
		// Ctrl+Z는 IME 입력 기록이 있으면 그것으로 되돌린다. 아니면 EDIT가 처리한다.
		if msg == wmChar && wParam == 0x1A && w.undoIMEInput(hwnd) {
			return 0
		}
	}
	if orig != 0 {
		ret, _, _ := procCallWindowProcW.Call(orig, hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func createTopDownDIB(hdc uintptr, w, h int32) (uintptr, unsafe.Pointer, error) {
	bmi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       w,
		biHeight:      -h,
		biPlanes:      1,
		biBitCount:    32,
		biCompression: biRGB,
	}
	var bits unsafe.Pointer
	hbm, _, err := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		return 0, nil, fmt.Errorf("CreateDIBSection failed: %v", err)
	}
	return hbm, bits, nil
}

func drawTextLine(hdc uintptr, text string, rc win32.Rect) {
	if text == "" || rc.Width() <= 4 || rc.Height() <= 4 {
		return
	}
	u, _ := syscall.UTF16FromString(text)
	if len(u) > 1 {
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&rc)), dtLeft|dtSingleLine|dtVCenter|dtEndEllipsis|dtNoPrefix)
	}
}

func inRect(x, y int32, r win32.Rect) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

func setText(hwnd uintptr, s string) {
	if hwnd == 0 {
		return
	}
	ptr, _ := syscall.UTF16PtrFromString(s)
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(ptr)))
}

func getText(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := procGetWindowTextLenW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func isKeyDown(vk int32) bool {
	state, _, _ := procGetKeyState.Call(uintptr(vk))
	return (uint16(state) & 0x8000) != 0
}

func rgbColor(r, g, b uint8) uintptr {
	return uintptr(r) | (uintptr(g) << 8) | (uintptr(b) << 16)
}

func max32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func cPtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}
