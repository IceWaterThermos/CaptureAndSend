//go:build windows

package viewer

import (
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/capture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	baseCaptionHeight   = 30
	baseToolbarHeight   = 32
	baseButtonWidth     = 32
	baseToolBtnWidth    = 28
	baseCaptionSepWidth = 7
	baseResizeMargin    = 6
	baseCornerPriority  = 3
	baseMinWinWidth     = 172 // 툴바를 ⋮로 접었을 때 필요한 너비(fullToolbarWidth 참고)
	baseMinImageHeight  = 36
	baseUpscaleTarget   = 330 // 작은 캡처를 키울 때 긴 변의 목표 길이(ComputeInitialRect 참고)
	baseCaptionTitleMin = 44  // 캡션 제목에 남겨 둘 최소 너비(캡처 번호가 보일 만큼)
	baseBorderWidth     = 2   // 창 둘레 테두리(베젤) 두께. 96 DPI에서 2픽셀은 약 0.5mm다.

	wsPopup        = 0x80000000
	wsThickFrame   = 0x00040000
	wsMinimizeBox  = 0x00020000
	wsSysMenu      = 0x00080000
	wsClipChildren = 0x02000000

	wsExTopmost = 0x00000008

	csHRedraw = 0x0002
	csVRedraw = 0x0001
	csDblClks = 0x0008

	idcArrow = 32512
	idcCross = 32515

	hwndTopmost   = ^uintptr(0)
	hwndNoTopmost = ^uintptr(1)

	swShowNormal     = 1
	swShowNoActivate = 4
	swpNoSize        = 0x0001
	swpNoMove        = 0x0002
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpFrameChgd     = 0x0020

	wmDestroy       = 0x0002
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmActivate      = 0x0006
	wmPaint         = 0x000F
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmSetCursor     = 0x0020
	wmGetMinMax     = 0x0024
	wmNcCalcSize    = 0x0083
	wmNcHitTest     = 0x0084
	wmNcActivate    = 0x0086
	wmNcLBtnDblClk  = 0x00A3
	wmKeyDown       = 0x0100
	wmTimer         = 0x0113
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmRButtonDown   = 0x0204
	wmSizing        = 0x0214
	wmCaptureChgd   = 0x0215
	wmEnterSizeMove = 0x0231
	wmExitSizeMove  = 0x0232
	wmMouseLeave    = 0x02A3
	wmDpiChanged    = 0x02E0

	mkShift = 0x0004

	vkShift   = 0x10
	vkControl = 0x11
	vkEscape  = 0x1B

	timerCopyFeedback  = 1
	timerResetFeedback = 2
	timerTooltip       = 3
	timerCopyFailed    = 4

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

	wmszLeft        = 1
	wmszRight       = 2
	wmszTop         = 3
	wmszTopLeft     = 4
	wmszTopRight    = 5
	wmszBottom      = 6
	wmszBottomLeft  = 7
	wmszBottomRight = 8

	tmeLeave = 0x00000002

	srcCopy      = 0x00CC0020
	halftoneMode = 4
	dibRGBColors = 0
	biRGB        = 0
	transparent  = 1

	dtLeft        = 0x00000000
	dtSingleLine  = 0x00000020
	dtVCenter     = 0x00000004
	dtEndEllipsis = 0x00008000
	dtNoPrefix    = 0x00000800

	fwMedium          = 500
	defaultCharset    = 1
	outDefaultPrecis  = 0
	clipDefaultPrecis = 0
	clearTypeQuality  = 5
	defaultPitch      = 0

	dwmwaWindowCornerPreference = 33
	dwmwcpRoundSmall            = 3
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

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     win32.Rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type minMaxInfo struct {
	ptReserved     point
	ptMaxSize      point
	ptMaxPosition  point
	ptMinTrackSize point
	ptMaxTrackSize point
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

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	procGetModuleHandleW    = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow       = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	procLoadCursorW         = modUser32.NewProc("LoadCursorW")
	procSetCursor           = modUser32.NewProc("SetCursor")
	procGetCursorPos        = modUser32.NewProc("GetCursorPos")
	procGetKeyState         = modUser32.NewProc("GetKeyState")
	procShowWindow          = modUser32.NewProc("ShowWindow")
	procIsIconic            = modUser32.NewProc("IsIconic")
	procUpdateWindow        = modUser32.NewProc("UpdateWindow")
	procSetWindowPos        = modUser32.NewProc("SetWindowPos")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procGetWindowRect       = modUser32.NewProc("GetWindowRect")
	procGetClientRect       = modUser32.NewProc("GetClientRect")
	procScreenToClient      = modUser32.NewProc("ScreenToClient")
	procInvalidateRect      = modUser32.NewProc("InvalidateRect")
	procBeginPaint          = modUser32.NewProc("BeginPaint")
	procEndPaint            = modUser32.NewProc("EndPaint")
	procFillRect            = modUser32.NewProc("FillRect")
	procDrawTextW           = modUser32.NewProc("DrawTextW")
	procSetCapture          = modUser32.NewProc("SetCapture")
	procReleaseCapture      = modUser32.NewProc("ReleaseCapture")
	procTrackMouseEvent     = modUser32.NewProc("TrackMouseEvent")
	procGetDC               = modUser32.NewProc("GetDC")
	procReleaseDC           = modUser32.NewProc("ReleaseDC")
	procSetTimer            = modUser32.NewProc("SetTimer")
	procKillTimer           = modUser32.NewProc("KillTimer")

	procCreateCompatibleDC = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection   = modGdi32.NewProc("CreateDIBSection")
	procSelectObject       = modGdi32.NewProc("SelectObject")
	procDeleteObject       = modGdi32.NewProc("DeleteObject")
	procBitBlt             = modGdi32.NewProc("BitBlt")
	procStretchBlt         = modGdi32.NewProc("StretchBlt")
	procSetStretchBltMode  = modGdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx      = modGdi32.NewProc("SetBrushOrgEx")
	procCreateSolidBrush   = modGdi32.NewProc("CreateSolidBrush")
	procCreateFontW        = modGdi32.NewProc("CreateFontW")
	procSetBkMode          = modGdi32.NewProc("SetBkMode")
	procSetTextColor       = modGdi32.NewProc("SetTextColor")
	procGdiFlush           = modGdi32.NewProc("GdiFlush")

	procDwmSetWindowAttribute        = modDwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClientArea = modDwmapi.NewProc("DwmExtendFrameIntoClientArea")
)

const viewerClassName = "MultiCaptureScreenShotViewerClass"

var (
	viewerClassOnce sync.Once
	viewerClassErr  error

	windowRegistryMu sync.Mutex
	windowRegistry   = make(map[uintptr]*Window)
)

// Manager owns all active floating capture viewer windows.
type Manager struct {
	appIcon        uintptr
	onCountChanged func(count int)
	onOpenAIChat   func()
	onChanged      func()
	onPinChanged   func()
	imageSink      ImageSink

	mu      sync.Mutex
	nextID  int
	windows map[uintptr]*Window

	// 마지막으로 고른 색상·두께. 새 캡처 창이 이 값으로 시작하며 configPath에 저장된다.
	// configPath가 비어 있으면 저장하지 않는다.
	colorIdx    int
	strokeIdx   int
	configPath  string
	onResetFunc func()
}

// SetResetHandler는 캡처 창 제목줄의 번호 리셋 버튼이 실행할 핸들러를 정한다.
// 핸들러는 모든 캡처 창을 닫고 번호를 처음으로 되돌려야 한다(보통 ResetNumbering을 부른다).
// 핸들러가 없으면 버튼이 ResetNumbering을 직접 실행한다.
func (m *Manager) SetResetHandler(fn func()) {
	m.mu.Lock()
	m.onResetFunc = fn
	m.mu.Unlock()
}

// ImageSink는 캡처 이미지를 저장할 곳이다. 창을 연 직후(edited=false)와 주석이 바뀔 때마다(edited=true)
// UI 스레드에서 불린다. export는 그때의 주석으로 고정된 PNG를 만들며, 어느 스레드에서든 부를 수 있다.
type ImageSink func(id int, export func() ([]byte, error), edited bool)

// SetImageSink는 캡처 이미지를 저장할 곳을 정한다.
func (m *Manager) SetImageSink(fn ImageSink) {
	m.mu.Lock()
	m.imageSink = fn
	m.mu.Unlock()
}

// notifyImage는 창의 지금 이미지를 저장할 곳에 넘긴다. UI 스레드에서 부른다.
func (m *Manager) notifyImage(w *Window, edited bool) {
	m.mu.Lock()
	fn := m.imageSink
	m.mu.Unlock()
	if fn != nil {
		fn(w.id, w.frozenPNGExporter(), edited)
	}
}

// runReset은 리셋 핸들러를, 없으면 ResetNumbering을 실행한다.
// 버튼을 누른 창도 닫히므로 돌아온 뒤에는 그 창의 상태를 쓰면 안 된다.
func (m *Manager) runReset() {
	m.mu.Lock()
	fn := m.onResetFunc
	m.mu.Unlock()
	if fn != nil {
		fn()
		return
	}
	m.ResetNumbering()
}

// rememberStyle은 어느 창에서든 고른 색상·두께를 기억하고 설정 파일에 저장한다.
// 바꾸지 않을 값에는 -1을 넘긴다. 저장에 실패하면 log만 남긴다.
func (m *Manager) rememberStyle(colorIdx, strokeIdx int) {
	m.mu.Lock()
	changed := false
	if colorIdx >= 0 && colorIdx < len(paletteColors) && colorIdx != m.colorIdx {
		m.colorIdx = colorIdx
		changed = true
	}
	if strokeIdx >= 0 && strokeIdx < len(strokeWidths) && strokeIdx != m.strokeIdx {
		m.strokeIdx = strokeIdx
		changed = true
	}
	path, c, s := m.configPath, m.colorIdx, m.strokeIdx
	m.mu.Unlock()

	if !changed {
		return
	}
	if err := saveStyleConfig(path, c, s); err != nil {
		log.Printf("[viewer] failed to save %s: %v", styleConfigFileName, err)
	}
}

// SetAICallbacks hooks the shared AI Chat window launcher and live annotation-change sync.
func (m *Manager) SetAICallbacks(onOpenAIChat func(), onChanged func()) {
	m.mu.Lock()
	m.onOpenAIChat = onOpenAIChat
	m.onChanged = onChanged
	m.mu.Unlock()
}

// AllocID increments and returns the next 1-based capture number (shared across screenshots & videos).
func (m *Manager) AllocID() int {
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	hwnds := make([]uintptr, 0, len(m.windows))
	for hwnd := range m.windows {
		hwnds = append(hwnds, hwnd)
	}
	m.mu.Unlock()
	for _, hwnd := range hwnds {
		procInvalidateRect.Call(hwnd, 0, 0)
	}
	return id
}

// SetOnPinChanged는 캡처 창의 고정 상태가 바뀔 때 UI 스레드에서 부를 함수를 정한다.
func (m *Manager) SetOnPinChanged(fn func()) {
	m.mu.Lock()
	m.onPinChanged = fn
	m.mu.Unlock()
}

func (m *Manager) notifyPinChanged() {
	m.mu.Lock()
	fn := m.onPinChanged
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (m *Manager) notifyChanged() {
	m.mu.Lock()
	fn := m.onChanged
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (m *Manager) triggerOpenAIChat() {
	m.mu.Lock()
	fn := m.onOpenAIChat
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// NewManager creates a viewer Manager.
// 사용자 캐시 디렉터리의 설정 파일에서 마지막 색상·두께 선택을 읽어 새 창의 시작 값으로 쓴다.
func NewManager(appIcon uintptr, onCountChanged func(count int)) *Manager {
	return newManager(appIcon, onCountChanged, defaultStyleConfigPath())
}

// newManager는 색상·두께 선택을 configPath에 저장하는 Manager를 만든다.
// configPath가 비어 있으면 읽지도 저장하지도 않는다(테스트용).
func newManager(appIcon uintptr, onCountChanged func(count int), configPath string) *Manager {
	colorIdx, strokeIdx := loadStyleConfig(configPath, len(paletteColors), len(strokeWidths))
	return &Manager{
		appIcon:        appIcon,
		onCountChanged: onCountChanged,
		windows:        make(map[uintptr]*Window),
		colorIdx:       colorIdx,
		strokeIdx:      strokeIdx,
		configPath:     configPath,
	}
}

// Count returns the number of currently open capture windows.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.windows)
}

// NextNumber returns the capture number (1-based) that will be assigned to the next screenshot.
func (m *Manager) NextNumber() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nextID + 1
}

// ResetNumbering은 모든 캡처 창을 닫고 다음 캡처가 #1이 되도록 번호를 처음으로 되돌린다.
// UI 스레드에서 호출해야 한다.
func (m *Manager) ResetNumbering() {
	m.CloseAll()
	m.mu.Lock()
	m.nextID = 0
	m.mu.Unlock()
}

// canResetNumbering는 리셋 버튼이 할 일이 있는지(열린 캡처 창이 있거나 다음 번호가 #1보다 큰지) 알려 준다.
func (m *Manager) canResetNumbering() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.windows) > 0 || m.nextID > 0
}

// CloseAll destroys all currently open capture windows. Must be called on the UI thread.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	hwnds := make([]uintptr, 0, len(m.windows))
	for hwnd := range m.windows {
		hwnds = append(hwnds, hwnd)
	}
	m.mu.Unlock()

	for _, hwnd := range hwnds {
		procDestroyWindow.Call(hwnd)
	}
}

// PinAll은 열린 캡처 창을 모두 항상 위에 고정하고 앞으로 가져온다. 최소화된 창은 활성화하지 않고
// 원래 크기로 되돌린다. 번호 순서대로 올리므로 번호가 가장 큰 창이 맨 위에 온다.
// 고정한 창 수를 돌려준다. UI 스레드에서 호출해야 한다.
func (m *Manager) PinAll() int {
	m.mu.Lock()
	list := make([]*Window, 0, len(m.windows))
	for _, w := range m.windows {
		list = append(list, w)
	}
	m.mu.Unlock()

	sort.Slice(list, func(i, j int) bool {
		if list[i].id != list[j].id {
			return list[i].id < list[j].id
		}
		return list[i].capturedAt.Before(list[j].capturedAt)
	})
	n := 0
	for _, w := range list {
		if w.destroyed || w.hwnd == 0 {
			continue
		}
		if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
			procShowWindow.Call(w.hwnd, swShowNoActivate)
		}
		// 이미 고정된 창도 HWND_TOPMOST로 다시 올려 다른 항상 위 창보다 앞에 둔다.
		w.SetPinned(true)
		n++
	}
	return n
}

// UnpinAll은 고정된 캡처 창을 모두 풀고 푼 창 수를 돌려준다. 창의 위치와 최소화 상태는 그대로 둔다.
// UI 스레드에서 호출해야 한다.
func (m *Manager) UnpinAll() int {
	n := 0
	for _, w := range m.openWindows() {
		if w.pinned {
			w.SetPinned(false)
			n++
		}
	}
	return n
}

// PinCounts는 열린 캡처 창 가운데 고정된 수와 전체 수를 돌려준다.
func (m *Manager) PinCounts() (pinned, total int) {
	for _, w := range m.openWindows() {
		total++
		if w.pinned {
			pinned++
		}
	}
	return pinned, total
}

// openWindows는 아직 파괴되지 않은 캡처 창을 돌려준다.
func (m *Manager) openWindows() []*Window {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]*Window, 0, len(m.windows))
	for _, w := range m.windows {
		if !w.destroyed && w.hwnd != 0 {
			list = append(list, w)
		}
	}
	return list
}

// CaptureSnapshot is a lightweight summary of an open capture window for the AI Chat aggregator.
type CaptureSnapshot struct {
	HWND       uintptr
	ID         int
	CapturedAt time.Time
	Width      int32
	Height     int32
	ShapeCount int
	Window     *Window

	// ExportPNG는 Snapshots()를 부른 시점의 주석 상태로 만든 PNG를 돌려준다.
	// 창 상태를 읽지 않으므로 창이 닫히거나 주석이 바뀐 뒤에도, 어느 스레드에서든 호출할 수 있다.
	ExportPNG func() ([]byte, error)
}

// Snapshots returns all currently open capture windows ordered by capture ID and creation time.
// UI 스레드에서 호출해야 한다. 각 ExportPNG는 호출 시점의 주석과 화면 표시 배율을 고정해 둔다.
func (m *Manager) Snapshots() []CaptureSnapshot {
	m.mu.Lock()
	list := make([]CaptureSnapshot, 0, len(m.windows))
	for hwnd, w := range m.windows {
		list = append(list, CaptureSnapshot{
			HWND:       hwnd,
			ID:         w.id,
			CapturedAt: w.capturedAt,
			Width:      w.imgW,
			Height:     w.imgH,
			ShapeCount: len(w.shapes),
			Window:     w,
			ExportPNG:  w.frozenPNGExporter(),
		})
	}
	m.mu.Unlock()

	sort.Slice(list, func(i, j int) bool {
		if list[i].ID != list[j].ID {
			return list[i].ID < list[j].ID
		}
		return list[i].CapturedAt.Before(list[j].CapturedAt)
	})
	return list
}

// Open spawns a new independent capture viewer window for shot. Must be called on the UI thread.
func (m *Manager) Open(shot *capture.Shot) (*Window, error) {
	if shot == nil || shot.Width <= 0 || shot.Height <= 0 {
		return nil, errors.New("invalid screenshot")
	}
	if err := ensureViewerClass(m.appIcon); err != nil {
		return nil, err
	}

	capturedAt := shot.CapturedAt
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}

	m.mu.Lock()
	m.nextID++
	id := m.nextID
	startColorIdx, startStrokeIdx := m.colorIdx, m.strokeIdx
	existingHWNDs := make([]uintptr, 0, len(m.windows))
	for hwnd := range m.windows {
		existingHWNDs = append(existingHWNDs, hwnd)
	}
	m.mu.Unlock()

	origCopy := make([]byte, len(shot.Pixels))
	copy(origCopy, shot.Pixels)

	w := &Window{
		id:         id,
		capturedAt: capturedAt,
		mgr:        m,
		imgW:       shot.Width,
		imgH:       shot.Height,
		origPixels: origCopy,
		pinned:     false,
		focused:    true,
		dpi:        96,
		activeTool: toolRect,
		colorIdx:   startColorIdx,
		strokeIdx:  startStrokeIdx,
	}

	if err := w.initImageBitmap(shot); err != nil {
		return nil, err
	}

	// Determine target monitor work area for initial placement
	shotRect := win32.Rect{
		Left:   shot.OriginX,
		Top:    shot.OriginY,
		Right:  shot.OriginX + shot.Width,
		Bottom: shot.OriginY + shot.Height,
	}
	workArea, _ := win32.WorkAreaForRect(shotRect)

	// Start with system 96 DPI metrics, then refine once HWND knows its exact per-monitor DPI
	initRect := ComputeInitialRect(
		shot.OriginX, shot.OriginY, shot.Width, shot.Height,
		workArea,
		w.headerHeight(), w.borderWidth(), w.minWinWidth(), w.minImageHeight(), w.upscaleTarget(),
	)

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(viewerClassName)
	title := fmt.Sprintf("#%d · %s (%dx%d)", id, capturedAt.Format("15:04:05"), shot.Width, shot.Height)
	titlePtr, _ := syscall.UTF16PtrFromString(title)

	style := uintptr(wsPopup | wsThickFrame | wsMinimizeBox | wsSysMenu | wsClipChildren)
	exStyle := uintptr(0)

	hwnd, _, err := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		style,
		uintptr(int64(initRect.Left)),
		uintptr(int64(initRect.Top)),
		uintptr(initRect.Width()),
		uintptr(initRect.Height()),
		0, 0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		w.cleanupGDI()
		return nil, fmt.Errorf("CreateWindowExW(viewer) failed: %v", err)
	}
	w.hwnd = hwnd
	w.dpi = win32.GetWindowDPI(hwnd)
	w.rebuildFont()
	w.tooltip = newHoverTooltip(hwnd)

	// Register window before showing/triggering further messages
	windowRegistryMu.Lock()
	windowRegistry[hwnd] = w
	windowRegistryMu.Unlock()

	m.mu.Lock()
	m.windows[hwnd] = w
	count := len(m.windows)
	m.mu.Unlock()

	// Recompute rect with exact monitor DPI so caption bar height matches monitor scaling
	dpiRect := ComputeInitialRect(
		shot.OriginX, shot.OriginY, shot.Width, shot.Height,
		workArea,
		w.headerHeight(), w.borderWidth(), w.minWinWidth(), w.minImageHeight(), w.upscaleTarget(),
	)

	applyDWMChrome(hwnd)

	procSetWindowPos.Call(
		hwnd,
		hwndNoTopmost,
		uintptr(int64(dpiRect.Left)),
		uintptr(int64(dpiRect.Top)),
		uintptr(dpiRect.Width()),
		uintptr(dpiRect.Height()),
		swpFrameChgd,
	)
	procShowWindow.Call(hwnd, swShowNormal)
	procSetForegroundWindow.Call(hwnd)
	procUpdateWindow.Call(hwnd)

	// Refresh existing windows so their reset button state reflects the new capture count.
	for _, eh := range existingHWNDs {
		procInvalidateRect.Call(eh, 0, 0)
	}

	// 창의 표시 배율이 정해진 뒤에 넘겨야 번호 배지가 화면과 같은 크기로 저장된다.
	m.notifyImage(w, false)

	if m.onCountChanged != nil {
		m.onCountChanged(count)
	}
	return w, nil
}

func (m *Manager) unregister(hwnd uintptr) {
	m.mu.Lock()
	_, existed := m.windows[hwnd]
	delete(m.windows, hwnd)
	count := len(m.windows)
	m.mu.Unlock()

	if existed && m.onCountChanged != nil {
		m.onCountChanged(count)
	}
}

// Window represents a single floating captured image window.
type Window struct {
	id         int
	capturedAt time.Time
	hwnd       uintptr
	mgr        *Manager

	imgW       int32
	imgH       int32
	origPixels []byte

	imgDC, imgBmp, imgOld uintptr
	titleFont             uintptr

	dpi           int32
	pinned        bool
	focused       bool
	hoverBtn      int
	hoverTipBtn   int
	hoverTipRect  win32.Rect
	pressedBtn    int
	trackingMouse bool
	tooltip       *hoverTooltip

	// Annotation state
	activeTool     Tool
	colorIdx       int
	strokeIdx      int
	shapes         []Shape
	undoStack      []historyOp
	redoStack      []historyOp
	drawing        bool
	dragStartX     float64
	dragStartY     float64
	dragCurX       float64
	dragCurY       float64
	dragShift      bool
	copiedFeedback bool
	copyFailed     bool
	resetFeedback  bool
	destroyed      bool

	// 좁은 창에서 ⋮ 버튼이 여는 세로 팝업(stylepopup_windows.go)
	stylePopup    uintptr
	popupHover    int
	popupTracking bool
	popupTools    bool // 캡션에 없는 그리기 도구를 팝업 맨 위에 넣었는지

	// 마우스로 크기를 조절하는 동안 시작할 때의 창 사각형
	sizing      bool
	sizingStart win32.Rect
}

// historyOp은 실행 취소·다시 실행의 한 단계다. 도형 하나를 추가한 동작이거나(clear=false),
// 모든 주석을 한 번에 지운 동작(clear=true)이다.
type historyOp struct {
	clear   bool
	shape   Shape   // clear=false: 추가된 도형
	cleared []Shape // clear=true: 지워진 도형 전체(지우기 직전 순서 그대로)
}

// ID returns the 1-based capture number assigned when this window was opened.
func (w *Window) ID() int { return w.id }

// HWND returns the native Win32 handle.
func (w *Window) HWND() uintptr { return w.hwnd }

// IsPinned reports whether this capture window is pinned always-on-top.
func (w *Window) IsPinned() bool { return w.pinned }

// ActiveTool returns the currently active annotation tool.
func (w *Window) ActiveTool() Tool { return w.activeTool }

// Shapes returns a copy of the committed annotation shapes.
func (w *Window) Shapes() []Shape {
	out := make([]Shape, len(w.shapes))
	copy(out, w.shapes)
	return out
}

// SetPinned toggles always-on-top state for this capture window.
func (w *Window) SetPinned(pinned bool) {
	w.pinned = pinned
	insertAfter := hwndNoTopmost
	if pinned {
		insertAfter = hwndTopmost
	}
	procSetWindowPos.Call(w.hwnd, insertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	procInvalidateRect.Call(w.hwnd, 0, 0)
	if w.mgr != nil {
		w.mgr.notifyPinChanged()
	}
}

// drawCursor는 그림 위에서 도형을 그릴 때 쓰는 커서다. 영역 선택 화면과 같은 형광 초록 십자를 창의 DPI에
// 맞는 크기로 쓰고, 만들지 못하면 시스템 십자 커서를 쓴다.
func drawCursor(dpi int32) uintptr {
	if h := capture.GreenCrossCursor(dpi); h != 0 {
		return h
	}
	cross, _, _ := procLoadCursorW.Call(0, idcCross)
	return cross
}

// ExportPNGBytes encodes the full-resolution screenshot with all annotations and numbered badges as PNG.
// 배지 크기는 창의 현재 화면 표시 배율을 따른다(exportBadgeRadius 참고).
func (w *Window) ExportPNGBytes() ([]byte, error) {
	return encodeAnnotatedPNG(w.origPixels, w.imgW, w.imgH, w.shapes, w.displayScale())
}

// frozenPNGExporter는 호출 시점의 주석 복사본과 표시 배율로 묶인 PNG 내보내기 함수를 돌려준다.
// 돌려준 함수는 창 상태를 다시 읽지 않는다(origPixels는 Open 이후 바뀌지 않는다).
func (w *Window) frozenPNGExporter() func() ([]byte, error) {
	pixels := w.origPixels
	imgW, imgH := w.imgW, w.imgH
	shapes := w.Shapes()
	scale := w.displayScale()
	return func() ([]byte, error) {
		return encodeAnnotatedPNG(pixels, imgW, imgH, shapes, scale)
	}
}

// displayScale은 이미지의 현재 화면 표시 배율(표시 폭 / 원본 폭)을 돌려준다.
// 창이 없거나 닫혔거나 최소화되어 클라이언트 영역이 없으면 1을 돌려준다.
func (w *Window) displayScale() float64 {
	if w.hwnd == 0 || w.imgW <= 0 || w.imgH <= 0 {
		return 1
	}
	var rc win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	dst := ComputeImageDestRect(rc.Width(), rc.Height(), w.imgW, w.imgH, w.headerHeight(), w.borderWidth())
	if dst.Width() <= 0 {
		return 1
	}
	return float64(dst.Width()) / float64(w.imgW)
}

// addShape는 새 주석을 확정하고 다시 실행 기록을 비운다.
func (w *Window) addShape(s Shape) {
	w.shapes = append(w.shapes, s)
	w.undoStack = append(w.undoStack, historyOp{shape: s})
	w.redoStack = nil
	w.historyChanged()
}

// historyChanged는 주석이 바뀐 뒤 창을 다시 그리고 Manager에 알린다. 저장한 이미지도 다시 쓰게 한다.
func (w *Window) historyChanged() {
	if w.hwnd != 0 {
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
	if w.mgr != nil {
		w.mgr.notifyChanged()
		w.mgr.notifyImage(w, true)
	}
}

// SetTool activates next (or deactivates it to toolNone if next is already active).
func (w *Window) SetTool(next Tool) {
	if next == w.activeTool {
		next = toolNone
	}
	if w.drawing {
		w.drawing = false
		procReleaseCapture.Call()
	}
	w.activeTool = next
	if w.hwnd != 0 {
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
}

// CanUndo는 되돌릴 동작(도형 추가 또는 전체 지우기)이 있는지 알려 준다.
func (w *Window) CanUndo() bool { return len(w.undoStack) > 0 }

// CanRedo는 다시 실행할 취소된 동작이 있는지 알려 준다.
func (w *Window) CanRedo() bool { return len(w.redoStack) > 0 }

// Undo는 가장 최근 동작을 되돌린다. 마지막으로 추가한 도형을 지우거나,
// 마지막 전체 지우기로 지워진 주석을 모두 되살린다.
func (w *Window) Undo() bool {
	n := len(w.undoStack)
	if n == 0 {
		return false
	}
	op := w.undoStack[n-1]
	w.undoStack = w.undoStack[:n-1]
	if op.clear {
		w.shapes = append([]Shape(nil), op.cleared...)
	} else if len(w.shapes) > 0 {
		w.shapes = w.shapes[:len(w.shapes)-1]
	}
	w.redoStack = append(w.redoStack, op)
	w.historyChanged()
	return true
}

// Redo는 가장 최근에 취소한 동작을 다시 적용한다.
func (w *Window) Redo() bool {
	n := len(w.redoStack)
	if n == 0 {
		return false
	}
	op := w.redoStack[n-1]
	w.redoStack = w.redoStack[:n-1]
	if op.clear {
		w.shapes = nil
	} else {
		w.shapes = append(w.shapes, op.shape)
	}
	w.undoStack = append(w.undoStack, op)
	w.historyChanged()
	return true
}

// ClearShapes는 이 창의 모든 주석을 하나의 실행 취소 가능한 동작으로 지운다.
func (w *Window) ClearShapes() bool {
	if len(w.shapes) == 0 {
		return false
	}
	w.undoStack = append(w.undoStack, historyOp{clear: true, cleared: append([]Shape(nil), w.shapes...)})
	w.shapes = nil
	w.redoStack = nil
	w.historyChanged()
	return true
}

// CopyToClipboard copies the full-resolution image with all committed annotations to the Windows clipboard.
// 성공하면 복사 버튼에 1.2초 동안 체크를, 실패하면 빨간 X를 표시한다.
func (w *Window) CopyToClipboard() error {
	composed := composeAnnotatedPixels(w.origPixels, w.imgW, w.imgH, w.shapes, w.displayScale())
	err := copyBGRAAsClipboardDIB(w.hwnd, composed, w.imgW, w.imgH)
	w.copiedFeedback = err == nil
	w.copyFailed = err != nil
	if w.hwnd != 0 {
		if err == nil {
			procKillTimer.Call(w.hwnd, timerCopyFailed)
			procSetTimer.Call(w.hwnd, timerCopyFeedback, 1200, 0)
		} else {
			procKillTimer.Call(w.hwnd, timerCopyFeedback)
			procSetTimer.Call(w.hwnd, timerCopyFailed, 1200, 0)
		}
		procInvalidateRect.Call(w.hwnd, 0, 0)
	}
	return err
}

func (w *Window) captionHeight() int32  { return win32.ScaleDPI(baseCaptionHeight, w.dpi) }
func (w *Window) toolbarHeight() int32  { return win32.ScaleDPI(baseToolbarHeight, w.dpi) }
func (w *Window) headerHeight() int32   { return w.captionHeight() + w.toolbarHeight() }
func (w *Window) borderWidth() int32    { return win32.ScaleDPI(baseBorderWidth, w.dpi) }
func (w *Window) buttonWidth() int32    { return win32.ScaleDPI(baseButtonWidth, w.dpi) }
func (w *Window) toolBtnWidth() int32   { return win32.ScaleDPI(baseToolBtnWidth, w.dpi) }
func (w *Window) captionSepW() int32    { return win32.ScaleDPI(baseCaptionSepWidth, w.dpi) }
func (w *Window) resizeMargin() int32   { return win32.ScaleDPI(baseResizeMargin, w.dpi) }
func (w *Window) minImageHeight() int32 { return win32.ScaleDPI(baseMinImageHeight, w.dpi) }
func (w *Window) minWinWidth() int32    { return win32.ScaleDPI(baseMinWinWidth, w.dpi) }
func (w *Window) upscaleTarget() int32  { return win32.ScaleDPI(baseUpscaleTarget, w.dpi) }

func (w *Window) activeColor() rgba {
	if w.colorIdx < 0 || w.colorIdx >= len(paletteColors) {
		return paletteColors[0]
	}
	return paletteColors[w.colorIdx]
}

func (w *Window) activeStroke() float64 {
	if w.strokeIdx < 0 || w.strokeIdx >= len(strokeWidths) {
		return strokeWidths[1]
	}
	return strokeWidths[w.strokeIdx]
}

func (w *Window) currentPreviewShape() *Shape {
	if !w.drawing {
		return nil
	}
	kind, ok := toolToShapeKind(w.activeTool)
	if !ok {
		return nil
	}
	s := MakeDraggedShape(
		kind,
		w.dragStartX, w.dragStartY,
		w.dragCurX, w.dragCurY,
		w.dragShift,
		w.imgW, w.imgH,
		w.activeColor(),
		w.activeStroke(),
	)
	return &s
}

func (w *Window) initImageBitmap(shot *capture.Shot) error {
	screenDC, _, err := procGetDC.Call(0)
	if screenDC == 0 {
		return fmt.Errorf("GetDC failed: %v", err)
	}
	defer procReleaseDC.Call(0, screenDC)

	dc, _, err := procCreateCompatibleDC.Call(screenDC)
	if dc == 0 {
		return fmt.Errorf("CreateCompatibleDC failed: %v", err)
	}

	hbm, bits, err := createTopDownDIB(dc, shot.Width, shot.Height)
	if err != nil {
		procDeleteDC.Call(dc)
		return err
	}
	copy(unsafe.Slice((*byte)(bits), len(shot.Pixels)), shot.Pixels)
	old, _, _ := procSelectObject.Call(dc, hbm)

	w.imgDC = dc
	w.imgBmp = hbm
	w.imgOld = old
	return nil
}

func (w *Window) rebuildFont() {
	if w.titleFont != 0 {
		procDeleteObject.Call(w.titleFont)
		w.titleFont = 0
	}
	fontH := -win32.ScaleDPI(12, w.dpi)
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	w.titleFont, _, _ = procCreateFontW.Call(
		uintptr(int64(fontH)),
		0, 0, 0,
		fwMedium,
		0, 0, 0,
		defaultCharset,
		outDefaultPrecis,
		clipDefaultPrecis,
		clearTypeQuality,
		defaultPitch,
		uintptr(unsafe.Pointer(face)),
	)
}

func (w *Window) cleanupGDI() {
	if w.imgDC != 0 && w.imgOld != 0 {
		procSelectObject.Call(w.imgDC, w.imgOld)
	}
	if w.imgBmp != 0 {
		procDeleteObject.Call(w.imgBmp)
	}
	if w.imgDC != 0 {
		procDeleteDC.Call(w.imgDC)
	}
	if w.titleFont != 0 {
		procDeleteObject.Call(w.titleFont)
	}
	w.imgDC, w.imgBmp, w.imgOld, w.titleFont = 0, 0, 0, 0
}

func (w *Window) resetToActualSize() {
	var rc win32.Rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	workArea, _ := win32.WorkAreaForRect(rc)
	// 지금 보이는 그림의 가운데를 그대로 둔다. 창 왼쪽 위를 캡처 위치로 넘기면, 확대되었거나 양옆
	// 여백이 있는 창은 ComputeInitialRect가 다시 가운데로 맞추느라 더블클릭할 때마다 옮겨진다.
	originX := rc.Left + w.borderWidth()
	originY := rc.Top + w.headerHeight()
	var cr win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&cr)))
	if dst := ComputeImageDestRect(cr.Width(), cr.Height(), w.imgW, w.imgH, w.headerHeight(), w.borderWidth()); dst.Width() > 0 && dst.Height() > 0 {
		originX = rc.Left + (dst.Left+dst.Right)/2 - w.imgW/2
		originY = rc.Top + (dst.Top+dst.Bottom)/2 - w.imgH/2
	}
	target := ComputeInitialRect(
		originX,
		originY,
		w.imgW,
		w.imgH,
		workArea,
		w.headerHeight(),
		w.borderWidth(),
		w.minWinWidth(),
		w.minImageHeight(),
		w.upscaleTarget(),
	)
	procSetWindowPos.Call(
		w.hwnd,
		0,
		uintptr(int64(target.Left)),
		uintptr(int64(target.Top)),
		uintptr(target.Width()),
		uintptr(target.Height()),
		swpNoZOrder|swpNoActivate,
	)
}

func (w *Window) canResetNumbering() bool {
	return w.mgr != nil && w.mgr.canResetNumbering()
}

func (w *Window) buttonAt(x, y, clientW int32) int {
	id, _, enabled := w.controlAt(x, y, clientW)
	if !enabled {
		return btnNone
	}
	return id
}

func (w *Window) controlAt(x, y, clientW int32) (int, win32.Rect, bool) {
	capH := w.captionHeight()
	if y >= 0 && y < capH {
		lay := computeCaptionLayout(clientW, capH, w.buttonWidth(), w.toolBtnWidth(), w.captionSepW(), w.canResetNumbering())
		for _, item := range lay.items {
			if x >= item.rect.Left && x < item.rect.Right && y >= item.rect.Top && y < item.rect.Bottom {
				return item.id, item.rect, item.enabled
			}
		}
		return btnNone, win32.Rect{}, false
	}
	tbH := w.toolbarHeight()
	if tbH > 0 && y >= capH && y < capH+tbH {
		lay := computeToolbarLayout(clientW, capH, tbH, w.dpi, w.CanUndo(), w.CanRedo(), len(w.shapes) > 0)
		for _, item := range lay.items {
			if x >= item.rect.Left && x < item.rect.Right && y >= item.rect.Top && y < item.rect.Bottom {
				return item.id, item.rect, item.enabled
			}
		}
	}
	return btnNone, win32.Rect{}, false
}

func (w *Window) showHoverTooltipNow() {
	if w.tooltip == nil || w.hoverTipBtn == btnNone || w.hwnd == 0 {
		return
	}
	if w.hoverTipBtn == btnStyleMenu && w.styleMenuOpen() {
		// 툴팁이 바로 아래에 열린 ⋮ 팝업의 첫 항목을 가리므로 띄우지 않는다. 이웃 버튼의 툴팁도 지운다.
		w.tooltip.Hide()
		return
	}
	text := TooltipTextForButton(w.hoverTipBtn, w.pinned, w.canResetNumbering(), w.copyFailed)
	if text == "" {
		w.tooltip.Hide()
		return
	}
	pt := point{
		x: w.hoverTipRect.Left,
		y: w.hoverTipRect.Bottom + win32.ScaleDPI(5, w.dpi),
	}
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))
	w.tooltip.Show(text, pt.x, pt.y, w.hoverTipBtn)
}

func (w *Window) hideTooltip() {
	if w.hwnd != 0 {
		procKillTimer.Call(w.hwnd, timerTooltip)
	}
	w.hoverTipBtn = btnNone
	if w.tooltip != nil {
		w.tooltip.Hide()
	}
}

func (w *Window) executeButton(btn int) {
	switch {
	case btn == btnPin:
		w.SetPinned(!w.pinned)
	case btn == btnClose:
		procDestroyWindow.Call(w.hwnd)
	case btn == btnRect:
		w.SetTool(toolRect)
	case btn == btnEllipse:
		w.SetTool(toolEllipse)
	case btn == btnArrow:
		w.SetTool(toolArrow)
	case btn == btnResetNum:
		if w.mgr != nil {
			// 핸들러(또는 ResetNumbering)가 이 창을 포함한 모든 캡처 창을 닫는다.
			// 닫힌 뒤에는 hwnd·타이머·피드백 상태를 건드리지 않는다.
			w.mgr.runReset()
			if !w.destroyed && w.hwnd != 0 {
				w.resetFeedback = true
				procSetTimer.Call(w.hwnd, timerResetFeedback, 1200, 0)
				procInvalidateRect.Call(w.hwnd, 0, 0)
			}
		}
	case btn >= btnColorBase && btn < btnColorBase+len(paletteColors):
		w.colorIdx = btn - btnColorBase
		if w.mgr != nil {
			w.mgr.rememberStyle(w.colorIdx, -1)
		}
		procInvalidateRect.Call(w.hwnd, 0, 0)
	case btn >= btnStrokeBase && btn < btnStrokeBase+len(strokeWidths):
		w.strokeIdx = btn - btnStrokeBase
		if w.mgr != nil {
			w.mgr.rememberStyle(-1, w.strokeIdx)
		}
		procInvalidateRect.Call(w.hwnd, 0, 0)
	case btn == btnUndo:
		w.Undo()
	case btn == btnRedo:
		w.Redo()
	case btn == btnClear:
		w.ClearShapes()
	case btn == btnCopy:
		if err := w.CopyToClipboard(); err != nil {
			log.Printf("[viewer] #%d copy to clipboard failed: %v", w.id, err)
		}
	case btn == btnAIChat:
		if w.mgr != nil {
			w.mgr.triggerOpenAIChat()
		}
	case btn == btnStyleMenu:
		w.toggleStyleMenu()
	}
}

func (w *Window) paint(hdc uintptr) {
	var rc win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	cw, ch := rc.Width(), rc.Height()
	if cw <= 0 || ch <= 0 {
		return
	}
	w.paintSized(hdc, cw, ch)
}

func (w *Window) paintSized(hdc uintptr, cw, ch int32) {
	if cw <= 0 || ch <= 0 {
		return
	}
	rc := win32.Rect{Left: 0, Top: 0, Right: cw, Bottom: ch}

	// Double-buffer into an offscreen 32-bit DIB so resizing, hover & drawing never flicker.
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

	capH := w.captionHeight()
	if capH > ch {
		capH = ch
	}
	tbH := w.toolbarHeight()
	if capH+tbH > ch {
		tbH = ch - capH
		if tbH < 0 {
			tbH = 0
		}
	}
	headerH := capH + tbH

	// 1. Fill full background with dark slate backdrop (visible only if letterboxed)
	bgBrush, _, _ := procCreateSolidBrush.Call(rgbColor(15, 23, 42))
	procFillRect.Call(backDC, uintptr(unsafe.Pointer(&rc)), bgBrush)
	procDeleteObject.Call(bgBrush)
	procGdiFlush.Call()

	// 2. Render crisp anti-aliased caption bar pixels directly into the top rows of backBits
	backSlice := unsafe.Slice((*byte)(backBits), int(cw)*int(ch)*4)
	canReset := w.canResetNumbering()
	renderCaptionBarBGRA(backSlice[:int(cw)*int(capH)*4], captionStyle{
		width:          cw,
		height:         capH,
		btnWidth:       w.buttonWidth(),
		toolBtnW:       w.toolBtnWidth(),
		sepWidth:       w.captionSepW(),
		dpi:            w.dpi,
		pinned:         w.pinned,
		focused:        w.focused,
		activeTool:     w.activeTool,
		canResetNum:    canReset,
		resetFeedback:  w.resetFeedback,
		copiedFeedback: w.copiedFeedback,
		copyFailed:     w.copyFailed,
		hoverBtn:       w.hoverBtn,
		pressedBtn:     w.pressedBtn,
		accentW:        w.borderWidth(),
	})

	// 3. Draw caption title text (#N + capture timestamp + dimensions or zoom %)
	dstRect := ComputeImageDestRect(cw, ch, w.imgW, w.imgH, headerH, w.borderWidth())
	capLay := computeCaptionLayout(cw, capH, w.buttonWidth(), w.toolBtnWidth(), w.captionSepW(), canReset)
	titlePadL := win32.ScaleDPI(10, w.dpi)
	titleRight := capLay.buttonsLeft - win32.ScaleDPI(6, w.dpi)
	titleText := formatCaptionTitle(w.id, w.capturedAt, w.imgW, w.imgH, dstRect.Width(), dstRect.Height())
	if titleRight-titlePadL < win32.ScaleDPI(142, w.dpi) {
		titleText = formatCompactCaptionTitle(w.id, w.capturedAt)
	}
	if titleRight > titlePadL+16 {
		textRC := win32.Rect{
			Left:   titlePadL,
			Top:    1,
			Right:  titleRight,
			Bottom: capH - 1,
		}
		oldFont, _, _ := procSelectObject.Call(backDC, w.titleFont)
		procSetBkMode.Call(backDC, transparent)
		if w.focused {
			procSetTextColor.Call(backDC, rgbColor(241, 245, 249))
		} else {
			procSetTextColor.Call(backDC, rgbColor(148, 163, 184))
		}
		utf16Title, _ := syscall.UTF16FromString(titleText)
		if len(utf16Title) > 1 {
			procDrawTextW.Call(
				backDC,
				uintptr(unsafe.Pointer(&utf16Title[0])),
				uintptr(len(utf16Title)-1),
				uintptr(unsafe.Pointer(&textRC)),
				dtLeft|dtSingleLine|dtVCenter|dtEndEllipsis|dtNoPrefix,
			)
		}
		procSelectObject.Call(backDC, oldFont)
	}

	// 4. Draw captured image (exact 1:1 BitBlt or high-quality HALFTONE StretchBlt)
	if w.imgDC != 0 && dstRect.Width() > 0 && dstRect.Height() > 0 {
		if dstRect.Width() == w.imgW && dstRect.Height() == w.imgH {
			procBitBlt.Call(
				backDC,
				uintptr(dstRect.Left), uintptr(dstRect.Top),
				uintptr(dstRect.Width()), uintptr(dstRect.Height()),
				w.imgDC,
				0, 0,
				srcCopy,
			)
		} else {
			procSetStretchBltMode.Call(backDC, halftoneMode)
			procSetBrushOrgEx.Call(backDC, 0, 0, 0)
			procStretchBlt.Call(
				backDC,
				uintptr(dstRect.Left), uintptr(dstRect.Top),
				uintptr(dstRect.Width()), uintptr(dstRect.Height()),
				w.imgDC,
				0, 0,
				uintptr(w.imgW), uintptr(w.imgH),
				srcCopy,
			)
		}
	}

	// Flush batched GDI operations before blending direct pixel UI & annotations onto backSlice
	procGdiFlush.Call()

	// 5. Render the annotation toolbar below the caption bar (always drawn, whichever tool is active)
	if tbH > 0 {
		tbOff := int(cw) * int(capH) * 4
		tbEnd := int(cw) * int(capH+tbH) * 4
		renderToolbarBGRA(backSlice[tbOff:tbEnd], toolbarStyle{
			width:      cw,
			capH:       capH,
			height:     tbH,
			dpi:        w.dpi,
			colorIdx:   w.colorIdx,
			strokeIdx:  w.strokeIdx,
			canUndo:    w.CanUndo(),
			canRedo:    w.CanRedo(),
			canClear:   len(w.shapes) > 0,
			hoverBtn:   w.hoverBtn,
			pressedBtn: w.pressedBtn,
			menuOpen:   w.styleMenuOpen(),
		})
	}
	// 단축키 등으로 도구·색상·두께가 바뀌었을 수 있으므로 열린 ⋮ 팝업도 함께 다시 그린다.
	w.refreshStyleMenu()

	// 6. Composite anti-aliased vector shapes + live drag preview clipped to dstRect
	if (len(w.shapes) > 0 || w.drawing) && dstRect.Width() > 0 && dstRect.Height() > 0 {
		renderShapesBGRA(backSlice, int(cw), int(ch), dstRect, w.imgW, w.imgH, w.shapes, w.currentPreviewShape(), 0)
	}

	// 7. 왼쪽·오른쪽·아래에 테두리(베젤)를 그려 밝은 그림도 경계가 또렷하게 보이게 한다. 위쪽은 캡션 막대 맨 위의
	// 같은 두께 강조선이 맡는다.
	borderCol := rgbColor(71, 85, 105) // slate-600
	if w.pinned {
		borderCol = rgbColor(56, 189, 248) // sky-400
	}
	bw := w.borderWidth()
	brBorder, _, _ := procCreateSolidBrush.Call(borderCol)
	leftR := win32.Rect{Left: 0, Top: 0, Right: bw, Bottom: ch}
	rightR := win32.Rect{Left: cw - bw, Top: 0, Right: cw, Bottom: ch}
	botR := win32.Rect{Left: 0, Top: ch - bw, Right: cw, Bottom: ch}
	procFillRect.Call(backDC, uintptr(unsafe.Pointer(&leftR)), brBorder)
	procFillRect.Call(backDC, uintptr(unsafe.Pointer(&rightR)), brBorder)
	procFillRect.Call(backDC, uintptr(unsafe.Pointer(&botR)), brBorder)
	procDeleteObject.Call(brBorder)
	procGdiFlush.Call()

	// Ensure opaque alpha on all rows (including DWM shadow margin)
	for i := 3; i < len(backSlice); i += 4 {
		backSlice[i] = 0xFF
	}

	// 8. Blit composited backbuffer to screen DC
	procBitBlt.Call(hdc, 0, 0, uintptr(cw), uintptr(ch), backDC, 0, 0, srcCopy)
}

func formatCompactCaptionTitle(id int, capturedAt time.Time) string {
	ts := capturedAt.Format("15:04:05")
	if id > 0 {
		return fmt.Sprintf("#%d · %s", id, ts)
	}
	return ts
}

func formatCaptionTitle(id int, capturedAt time.Time, imgW, imgH, curW, curH int32) string {
	prefix := formatCompactCaptionTitle(id, capturedAt)
	if curW <= 0 || imgW <= 0 || (curW == imgW && curH == imgH) {
		return fmt.Sprintf("%s · %d×%d", prefix, imgW, imgH)
	}
	pct := int(math.Round(float64(curW) * 100.0 / float64(imgW)))
	if pct < 1 {
		pct = 1
	}
	return fmt.Sprintf("%s · %d%%", prefix, pct)
}

// ComputeInitialRect places a newly captured window directly over its captured region
// (shifted up by captionHeight so the image aligns cleanly), scales small captures up
// proportionally, and clamps inside workArea.
// 작은 캡처는 긴 변이 upscaleTarget이 될 때까지만 같은 비율로 키운다. 짧은 변이나 최소 창 너비에
// 맞춰 키우면 세로로 좁은 캡처(예: 40×300)가 화면 높이만큼 커지기 때문이다. 그림이 최소 창
// 너비보다 좁으면 양옆에 여백을 두고 가운데에 놓는다.
func ComputeInitialRect(originX, originY, imgW, imgH int32, workArea win32.Rect, capH, border, minWinW, minImgH, upscaleTarget int32) win32.Rect {
	dispW := imgW
	dispH := imgH

	if dispW > 0 && dispH > 0 && upscaleTarget > 0 {
		long := dispW
		if dispH > long {
			long = dispH
		}
		if long < upscaleTarget {
			scaleUp := float64(upscaleTarget) / float64(long)
			dispW = int32(math.Round(float64(dispW) * scaleUp))
			dispH = int32(math.Round(float64(dispH) * scaleUp))
		}
	}

	// If capture (or scaled-up tall strip) exceeds work area, scale down proportionally to fit cleanly
	if workArea.Width() > 0 && workArea.Height() > 0 {
		maxImgW := workArea.Width() - 2*border - 16
		maxImgH := workArea.Height() - capH - border - 16
		if maxImgW > minWinW && maxImgH > minImgH && (dispW > maxImgW || dispH > maxImgH) {
			scaleW := float64(maxImgW) / float64(dispW)
			scaleH := float64(maxImgH) / float64(dispH)
			scale := math.Min(scaleW, scaleH)
			dispW = int32(math.Round(float64(dispW) * scale))
			dispH = int32(math.Round(float64(dispH) * scale))
		}
	}

	winW := dispW + 2*border
	if winW < minWinW {
		winW = minWinW
	}
	winH := capH + dispH + border
	if dispH < minImgH {
		winH = capH + minImgH + border
	}

	// Center small scaled-up captures around the original captured region center so the window
	// stays right where the user dragged.
	// 그림은 창의 그림 영역 가운데에 놓이므로, 최소 너비·높이 때문에 생긴 여백까지 넣어 맞춘다.
	x := originX - border
	y := originY - capH
	if availW := winW - 2*border; availW > imgW {
		x -= (availW - imgW) / 2
	}
	if availH := winH - capH - border; availH > imgH {
		y -= (availH - imgH) / 2
	}

	if workArea.Width() > 0 && workArea.Height() > 0 {
		if x+winW > workArea.Right {
			x = workArea.Right - winW
		}
		if y+winH > workArea.Bottom {
			y = workArea.Bottom - winH
		}
		if x < workArea.Left {
			x = workArea.Left
		}
		if y < workArea.Top {
			y = workArea.Top
		}
	}

	return win32.Rect{Left: x, Top: y, Right: x + winW, Bottom: y + winH}
}

// ComputeImageDestRect calculates the aspect-fit centered destination rectangle for the image
// inside the viewer's client area below the header (caption bar + optional toolbar).
func ComputeImageDestRect(clientW, clientH, imgW, imgH, headerH, border int32) win32.Rect {
	availW := clientW - 2*border
	availH := clientH - headerH - border
	if availW <= 0 || availH <= 0 || imgW <= 0 || imgH <= 0 {
		return win32.Rect{}
	}

	// Preserve exact aspect ratio without ever distorting pixels
	aspect := float64(imgW) / float64(imgH)
	fitW := availW
	fitH := int32(math.Round(float64(fitW) / aspect))
	if fitH > availH {
		fitH = availH
		fitW = int32(math.Round(float64(fitH) * aspect))
	}
	if fitW < 1 {
		fitW = 1
	}
	if fitH < 1 {
		fitH = 1
	}
	// Avoid 1px rounding jitter when already very close to full fit
	if abs32(fitW-availW) <= 1 && abs32(fitH-availH) <= 1 {
		fitW = availW
		fitH = availH
	}

	left := border + (availW-fitW)/2
	top := headerH + (availH-fitH)/2
	return win32.Rect{
		Left:   left,
		Top:    top,
		Right:  left + fitW,
		Bottom: top + fitH,
	}
}

// AdjustSizingRect enforces aspect-ratio-preserving resizing on WM_SIZING while keeping
// the opposite edge/corner anchored and respecting minimum window dimensions.
// r은 Windows가 제안한 사각형으로, 끄는 가장자리는 마우스 위치를 따른다. start는 이번 크기 조절을
// 시작할 때의 창 사각형이고, prev는 이번 WM_SIZING 직전의 창 사각형이다.
//
// 결과 크기는 마우스 위치에 대해 끊김 없이 변해야 한다. 그림이 최소 창 너비보다 좁으면 창은
// 최소 너비에 묶이고 마우스는 창 가장자리에서 멀어지므로, 창 너비로 배율을 정하면 여백이 생기거나
// 사라지는 순간 크기가 크게 뛴다. 그래서 다음과 같이 정한다.
//   - 모서리: start의 배율에서, 마우스가 움직인 거리를 그림 대각선 방향으로 투영한 만큼 바꾼다.
//     마우스가 대각선을 따라가면 그림 모서리가 마우스를 그대로 따른다. start에 여백이 있던 축은
//     창 길이가 마우스를 따른다(그림보다 작아지지는 않는다).
//   - 왼쪽·오른쪽 가장자리: 직전 창에 그림 양옆 여백이 있으면 여백만 바꾸고 그림은 그대로 둔다.
//     그림 가장자리를 넘어 안쪽으로 끌면 마우스 위치까지 그림을 줄인다. 단, 그림이 최소 창 너비보다
//     좁으면 그림을 줄이지 않는다. 여백이 없으면 너비로 배율을 정하고, 위아래 여백은 그대로 둔다.
//     위·아래 가장자리도 축만 바꾸어 같다.
//   - 배율은 창 길이를 최소값으로 자른 뒤 구한다. 그래서 최소 크기에 걸린 뒤 더 끌어도 결과가
//     끄는 속도와 관계없이 같다.
func AdjustSizingRect(start, prev, r win32.Rect, edge uint32, imgW, imgH, headerH, border, minWinW, minImgH int32) win32.Rect {
	if imgW <= 0 || imgH <= 0 {
		return r
	}
	minTotalH := headerH + minImgH + border
	fw, fh := float64(imgW), float64(imgH)

	// 직전 창의 그림 배율과 여백. 반올림 오차(±0.5px)보다 클 때만 여백으로 본다.
	prevAvailW := float64(prev.Width() - 2*border)
	prevAvailH := float64(prev.Height() - headerH - border)
	spareW := prevAvailH > 0 && prevAvailW > fw*(prevAvailH+1)/fh+1
	spareH := prevAvailW > 0 && prevAvailH > fh*(prevAvailW+1)/fw+1
	prevScale := math.Max(0, math.Min(prevAvailW/fw, prevAvailH/fh))

	clampedW := r.Width()
	if clampedW < minWinW {
		clampedW = minWinW
	}
	clampedH := r.Height()
	if clampedH < minTotalH {
		clampedH = minTotalH
	}
	scaleW := float64(clampedW-2*border) / fw
	scaleH := float64(clampedH-headerH-border) / fh

	var newW, newH int32
	sized := func(s float64) {
		if s < 0 {
			s = 0
		}
		newW = int32(math.Round(fw*s)) + 2*border
		newH = headerH + int32(math.Round(fh*s)) + border
	}
	// 여백이 있는 축에서 지금 그림이 차지하는 창 길이
	imgWinW := int32(math.Round(fw*prevScale)) + 2*border
	imgWinH := headerH + int32(math.Round(fh*prevScale)) + border
	switch edge {
	case wmszLeft, wmszRight:
		switch {
		case spareW && (r.Width() >= imgWinW || imgWinW <= minWinW):
			// 여백만 바꾼다. 그림이 최소 너비보다 좁으면 창이 최소 너비에 묶이므로 그림은 그대로 둔다.
			newW, newH = r.Width(), r.Height()
			if newW < imgWinW {
				newW = imgWinW
			}
		case spareW:
			// 그림 가장자리를 넘어 안쪽으로 끌면 마우스 위치까지 그림을 줄인다. 직전 창이 아니라 최소값으로
			// 자른 마우스 위치로 정하므로, 이벤트가 몇 번에 나뉘어 와도(윤곽선만 끄는 설정 포함) 결과가 같다.
			sized(scaleW)
		default:
			// 너비로 배율을 정한다. 사용자가 만든 위아래 여백은 그대로 둔다.
			sized(scaleW)
			if spareH && newH < r.Height() {
				newH = r.Height()
			}
		}
	case wmszTop, wmszBottom:
		switch {
		case spareH && (r.Height() >= imgWinH || imgWinH <= minTotalH):
			newW, newH = r.Width(), r.Height()
			if newH < imgWinH {
				newH = imgWinH
			}
		case spareH:
			sized(scaleH)
		default:
			sized(scaleH)
			if spareW && newW < r.Width() {
				newW = r.Width()
			}
		}
	default:
		if start.Width() <= 0 || start.Height() <= 0 {
			start = prev
		}
		startAvailW := float64(start.Width() - 2*border)
		startAvailH := float64(start.Height() - headerH - border)
		s0 := math.Max(0, math.Min(startAvailW/fw, startAvailH/fh))
		dx := float64(r.Width() - start.Width())
		dy := float64(r.Height() - start.Height())
		sized(s0 + (dx*fw+dy*fh)/(fw*fw+fh*fh))
		// 시작할 때 여백이 있던 축은 창 길이가 마우스를 따르고, 그림보다 작아지지만 않게 한다.
		// 그래야 넓혀 둔 여백이 첫 이벤트에서 사라지며 창이 튀지 않는다.
		if startAvailH > 0 && startAvailW > fw*(startAvailH+1)/fh+1 && newW < r.Width() {
			newW = r.Width()
		}
		if startAvailW > 0 && startAvailH > fh*(startAvailW+1)/fw+1 && newH < r.Height() {
			newH = r.Height()
		}
	}

	if newW < minWinW {
		newW = minWinW
	}
	if newH < minTotalH {
		newH = minTotalH
	}

	// Anchor opposite edge/corner depending on drag direction
	switch edge {
	case wmszLeft:
		r.Left = r.Right - newW
		r.Bottom = r.Top + newH
	case wmszRight:
		r.Right = r.Left + newW
		r.Bottom = r.Top + newH
	case wmszTop:
		r.Top = r.Bottom - newH
		r.Right = r.Left + newW
	case wmszBottom:
		r.Bottom = r.Top + newH
		r.Right = r.Left + newW
	case wmszTopLeft:
		r.Left = r.Right - newW
		r.Top = r.Bottom - newH
	case wmszTopRight:
		r.Right = r.Left + newW
		r.Top = r.Bottom - newH
	case wmszBottomLeft:
		r.Left = r.Right - newW
		r.Bottom = r.Top + newH
	case wmszBottomRight:
		r.Right = r.Left + newW
		r.Bottom = r.Top + newH
	}
	return r
}

// HitTest classifies a window-local coordinate for resizing, caption dragging, or client buttons
// assuming a two-button right cluster of width 2*btnW.
func HitTest(x, y, w, h, capH, btnW, resizeMargin, cornerPriority int32) uintptr {
	return HitTestWithButtons(x, y, w, h, capH, w-btnW*2, resizeMargin, cornerPriority)
}

// HitTestWithButtons classifies a window-local coordinate given the left edge of the caption button cluster.
func HitTestWithButtons(x, y, w, h, capH, buttonsLeft, resizeMargin, cornerPriority int32) uintptr {
	inButtons := y >= cornerPriority && y < capH && x >= buttonsLeft && x < w-cornerPriority

	onLeft := x < resizeMargin
	onRight := x >= w-resizeMargin
	onTop := y < resizeMargin
	onBottom := y >= h-resizeMargin

	if !inButtons {
		if onTop && onLeft {
			return htTopLeft
		}
		if onTop && onRight {
			return htTopRight
		}
		if onBottom && onLeft {
			return htBottomLeft
		}
		if onBottom && onRight {
			return htBottomRight
		}
		if onLeft {
			return htLeft
		}
		if onRight {
			return htRight
		}
		if onTop {
			return htTop
		}
		if onBottom {
			return htBottom
		}
	}

	if y < capH {
		if x >= buttonsLeft {
			return htClient
		}
		return htCaption
	}
	return htClient
}

func ensureViewerClass(appIcon uintptr) error {
	viewerClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(viewerClassName)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         csHRedraw | csVRedraw | csDblClks,
			lpfnWndProc:   syscall.NewCallback(viewerWndProc),
			hInstance:     hInstance,
			hIcon:         appIcon,
			hIconSm:       appIcon,
			hCursor:       arrow,
			lpszClassName: clsPtr,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			viewerClassErr = fmt.Errorf("RegisterClassExW(viewer) failed: %v", err)
		}
	})
	return viewerClassErr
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

func isKeyDown(vk int32) bool {
	state, _, _ := procGetKeyState.Call(uintptr(vk))
	return (uint16(state) & 0x8000) != 0
}

func pointInRect(x, y int32, r win32.Rect) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

func viewerWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	windowRegistryMu.Lock()
	w := windowRegistry[hwnd]
	windowRegistryMu.Unlock()

	if w != nil {
		switch msg {
		case wmNcCalcSize:
			if wParam != 0 {
				return 0
			}

		case wmNcActivate:
			return 1

		case wmActivate:
			w.focused = (wParam & 0xFFFF) != 0
			if !w.focused {
				w.closeStyleMenu()
				w.hideTooltip()
			}
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmMove:
			w.closeStyleMenu()
			w.hideTooltip()
			return 0

		case wmEraseBkgnd:
			return 1

		case wmGetMinMax:
			if lParam != 0 {
				mmi := (*minMaxInfo)(cPtr(lParam))
				mmi.ptMinTrackSize.x = w.minWinWidth()
				mmi.ptMinTrackSize.y = w.headerHeight() + w.minImageHeight() + w.borderWidth()
				return 0
			}

		case wmEnterSizeMove:
			// 모서리 크기 조절은 시작 크기를 기준으로 계산한다(AdjustSizingRect 참고).
			procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&w.sizingStart)))
			w.sizing = true

		case wmExitSizeMove:
			w.sizing = false

		case wmSizing:
			if lParam != 0 {
				rectPtr := (*win32.Rect)(cPtr(lParam))
				var prev win32.Rect
				procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&prev)))
				if !w.sizing {
					// WM_ENTERSIZEMOVE 없이 온 크기 조절이면 직전 창을 시작 크기로 삼는다.
					w.sizing = true
					w.sizingStart = prev
				}
				*rectPtr = AdjustSizingRect(
					w.sizingStart,
					prev,
					*rectPtr,
					uint32(wParam),
					w.imgW, w.imgH,
					w.headerHeight(), w.borderWidth(),
					w.minWinWidth(), w.minImageHeight(),
				)
				return 1
			}

		case wmSize:
			w.closeStyleMenu()
			w.hideTooltip()
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmDpiChanged:
			w.closeStyleMenu()
			// 크기 조절 중에 배율이 바뀌면 이후 모서리 계산은 새 크기에서 다시 시작한다.
			w.sizing = false
			newDPI := int32(wParam & 0xFFFF)
			if newDPI > 0 {
				w.dpi = newDPI
				w.rebuildFont()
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
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0

		case wmNcHitTest:
			sx, sy := unpackPoint(lParam)
			pt := point{x: sx, y: sy}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			capH := w.captionHeight()
			capLay := computeCaptionLayout(rc.Width(), capH, w.buttonWidth(), w.toolBtnWidth(), w.captionSepW(), w.canResetNumbering())
			return HitTestWithButtons(
				pt.x, pt.y,
				rc.Width(), rc.Height(),
				capH,
				capLay.buttonsLeft,
				w.resizeMargin(),
				win32.ScaleDPI(baseCornerPriority, w.dpi),
			)

		case wmSetCursor:
			hit := lParam & 0xFFFF
			if hit == htClient {
				if w.activeTool != toolNone {
					var pt point
					procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
					procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
					var rc win32.Rect
					procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
					dstRect := ComputeImageDestRect(rc.Width(), rc.Height(), w.imgW, w.imgH, w.headerHeight(), w.borderWidth())
					if w.drawing || pointInRect(pt.x, pt.y, dstRect) {
						procSetCursor.Call(drawCursor(w.dpi))
						return 1
					}
				}
				arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
				procSetCursor.Call(arrow)
				return 1
			}

		case wmNcLButtonDown:
			// 제목줄을 잡아 옮기기 시작할 때도 팝업을 닫는다. 기본 처리는 그대로 이어 간다.
			w.closeStyleMenu()

		case wmNcLBtnDblClk:
			if wParam == htCaption {
				w.resetToActualSize()
				return 0
			}

		case wmKeyDown:
			vk := int32(wParam)
			ctrl := isKeyDown(vkControl)
			shift := isKeyDown(vkShift)

			switch {
			case vk == vkEscape:
				if w.styleMenuOpen() {
					w.closeStyleMenu()
					return 0
				}
				if w.drawing {
					w.drawing = false
					procReleaseCapture.Call()
					procInvalidateRect.Call(hwnd, 0, 0)
					return 0
				}
				if w.activeTool != toolNone {
					w.SetTool(toolNone)
					return 0
				}
			case ctrl && vk == 'Z':
				if shift {
					w.Redo()
				} else {
					w.Undo()
				}
				return 0
			case ctrl && vk == 'Y':
				w.Redo()
				return 0
			case ctrl && vk == 'C':
				if err := w.CopyToClipboard(); err != nil {
					log.Printf("[viewer] #%d copy to clipboard failed: %v", w.id, err)
				}
				return 0
			case !ctrl && (vk == 'R' || vk == '1'):
				w.SetTool(toolRect)
				return 0
			case !ctrl && (vk == 'O' || vk == 'E' || vk == '2'):
				w.SetTool(toolEllipse)
				return 0
			case !ctrl && (vk == 'A' || vk == '3'):
				w.SetTool(toolArrow)
				return 0
			}

		case wmTimer:
			switch wParam {
			case timerCopyFeedback:
				procKillTimer.Call(hwnd, timerCopyFeedback)
				w.copiedFeedback = false
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			case timerCopyFailed:
				procKillTimer.Call(hwnd, timerCopyFailed)
				w.copyFailed = false
				if w.tooltip != nil && w.tooltip.visible && w.hoverTipBtn == btnCopy {
					w.showHoverTooltipNow()
				}
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			case timerResetFeedback:
				procKillTimer.Call(hwnd, timerResetFeedback)
				w.resetFeedback = false
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			case timerTooltip:
				procKillTimer.Call(hwnd, timerTooltip)
				w.showHoverTooltipNow()
				return 0
			}

		case wmMouseMove:
			x, y := unpackPoint(lParam)
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

			if w.drawing {
				dstRect := ComputeImageDestRect(rc.Width(), rc.Height(), w.imgW, w.imgH, w.headerHeight(), w.borderWidth())
				w.dragCurX, w.dragCurY = ClientToImagePoint(x, y, dstRect, w.imgW, w.imgH)
				w.dragShift = (wParam & mkShift) != 0
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}

			ctrlID, ctrlRect, ctrlEnabled := w.controlAt(x, y, rc.Width())
			btn := btnNone
			if ctrlEnabled {
				btn = ctrlID
			}
			if btn != w.hoverBtn {
				w.hoverBtn = btn
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			if ctrlID != w.hoverTipBtn {
				w.hoverTipBtn = ctrlID
				w.hoverTipRect = ctrlRect
				procKillTimer.Call(hwnd, timerTooltip)
				if ctrlID == btnNone {
					if w.tooltip != nil {
						w.tooltip.Hide()
					}
				} else if w.tooltip != nil && w.tooltip.visible {
					w.showHoverTooltipNow()
				} else {
					procSetTimer.Call(hwnd, timerTooltip, 320, 0)
				}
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
			if w.hoverBtn != btnNone {
				w.hoverBtn = btnNone
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0

		case wmLButtonDown:
			w.hideTooltip()
			x, y := unpackPoint(lParam)
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			btn := w.buttonAt(x, y, rc.Width())
			if btn != btnStyleMenu {
				// ⋮ 버튼은 손을 뗄 때 팝업을 여닫으므로, 그 밖을 누를 때만 여기서 닫는다.
				w.closeStyleMenu()
			}
			if btn != btnNone {
				w.pressedBtn = btn
				procSetCapture.Call(hwnd)
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}

			if w.activeTool != toolNone {
				dstRect := ComputeImageDestRect(rc.Width(), rc.Height(), w.imgW, w.imgH, w.headerHeight(), w.borderWidth())
				if pointInRect(x, y, dstRect) {
					ix, iy := ClientToImagePoint(x, y, dstRect, w.imgW, w.imgH)
					w.drawing = true
					w.dragStartX, w.dragStartY = ix, iy
					w.dragCurX, w.dragCurY = ix, iy
					w.dragShift = (wParam & mkShift) != 0
					procSetCapture.Call(hwnd)
					procInvalidateRect.Call(hwnd, 0, 0)
					return 0
				}
			}

		case wmLButtonUp:
			if w.drawing {
				x, y := unpackPoint(lParam)
				var rc win32.Rect
				procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
				dstRect := ComputeImageDestRect(rc.Width(), rc.Height(), w.imgW, w.imgH, w.headerHeight(), w.borderWidth())
				w.dragCurX, w.dragCurY = ClientToImagePoint(x, y, dstRect, w.imgW, w.imgH)
				w.dragShift = (wParam & mkShift) != 0

				if preview := w.currentPreviewShape(); preview != nil {
					if math.Hypot(preview.X1-preview.X0, preview.Y1-preview.Y0) >= 3.0 {
						w.addShape(*preview)
					}
				}
				w.drawing = false
				procReleaseCapture.Call()
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}

			if w.pressedBtn != btnNone {
				pressed := w.pressedBtn
				w.pressedBtn = btnNone
				procReleaseCapture.Call()

				x, y := unpackPoint(lParam)
				var rc win32.Rect
				procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
				btn := w.buttonAt(x, y, rc.Width())
				procInvalidateRect.Call(hwnd, 0, 0)

				if btn == pressed {
					w.executeButton(pressed)
				}
				return 0
			}

		case wmRButtonDown:
			if w.drawing {
				w.drawing = false
				procReleaseCapture.Call()
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}

		case wmCaptureChgd:
			changed := false
			if w.pressedBtn != btnNone {
				w.pressedBtn = btnNone
				changed = true
			}
			if w.drawing {
				w.drawing = false
				changed = true
			}
			if changed {
				procInvalidateRect.Call(hwnd, 0, 0)
			}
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
			procDestroyWindow.Call(hwnd)
			return 0

		case wmDestroy:
			procKillTimer.Call(hwnd, timerCopyFeedback)
			procKillTimer.Call(hwnd, timerCopyFailed)
			procKillTimer.Call(hwnd, timerResetFeedback)
			procKillTimer.Call(hwnd, timerTooltip)
			if w.tooltip != nil {
				w.tooltip.Destroy()
				w.tooltip = nil
			}
			windowRegistryMu.Lock()
			delete(windowRegistry, hwnd)
			windowRegistryMu.Unlock()
			w.cleanupGDI()
			if w.mgr != nil {
				w.mgr.unregister(hwnd)
			}
			// 이후 이 창을 가리키는 값(스냅샷의 Window 등)이 남아 있어도 파괴된 hwnd를 쓰지 않게 한다.
			w.destroyed = true
			w.hwnd = 0
			return 0
		}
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
	hbm, _, err := procCreateDIBSection.Call(
		hdc,
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbm == 0 || bits == nil {
		return 0, nil, fmt.Errorf("CreateDIBSection(%dx%d) failed: %v", w, h, err)
	}
	return hbm, bits, nil
}

func unpackPoint(lParam uintptr) (int32, int32) {
	x := int32(int16(lParam & 0xFFFF))
	y := int32(int16((lParam >> 16) & 0xFFFF))
	return x, y
}

func rgbColor(r, g, b uint8) uintptr {
	return uintptr(r) | (uintptr(g) << 8) | (uintptr(b) << 16)
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// cPtr converts a Windows-owned C struct address passed via WndProc lParam into an unsafe.Pointer.
func cPtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}
