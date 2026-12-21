//go:build windows

package recorder

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	MaxDuration = 15 * time.Second
	DefaultFPS  = 15

	wdaExcludeFromCapture = 0x00000011

	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsThickFrame   = 0x00040000
	wsSysMenu      = 0x00080000
	wsClipChildren = 0x02000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000

	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmNcCalcSize  = 0x0083
	wmNcHitTest   = 0x0084
	wmNcActivate  = 0x0086
	wmDpiChanged  = 0x02E0
	wmKeyDown     = 0x0100
	wmTimer       = 0x0113
	wmLButtonDown = 0x0201
	wmLButtonDbl  = 0x0203
	wmApp         = 0x8000
	wmRecFinished = wmApp + 20

	htClient  = 1
	htCaption = 2

	vkEscape     = 0x1B
	swShowNormal = 1
	swShowNoAct  = 4
	srcCopy      = 0x00CC0020
	halftoneMode = 4
	dibRGBColors = 0
	biRGB        = 0
	transparent  = 1
	idcArrow     = 32512

	dtLeft        = 0x00000000
	dtCenter      = 0x00000001
	dtSingleLine  = 0x00000020
	dtVCenter     = 0x00000004
	dtEndEllipsis = 0x00008000
	dtNoPrefix    = 0x00000800

	dwmwaWindowCornerPreference = 33
	dwmwcpRoundSmall            = 3

	hudTimerTick = 1

	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
)

type point struct{ x, y int32 }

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

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	procGetModuleHandleW      = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW      = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW       = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow         = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW        = modUser32.NewProc("DefWindowProcW")
	procLoadCursorW           = modUser32.NewProc("LoadCursorW")
	procShowWindow            = modUser32.NewProc("ShowWindow")
	procSetWindowPos          = modUser32.NewProc("SetWindowPos")
	procSetWindowDisplayAff   = modUser32.NewProc("SetWindowDisplayAffinity")
	procGetClientRect         = modUser32.NewProc("GetClientRect")
	procScreenToClient        = modUser32.NewProc("ScreenToClient")
	procInvalidateRect        = modUser32.NewProc("InvalidateRect")
	procBeginPaint            = modUser32.NewProc("BeginPaint")
	procEndPaint              = modUser32.NewProc("EndPaint")
	procFillRect              = modUser32.NewProc("FillRect")
	procDrawTextW             = modUser32.NewProc("DrawTextW")
	procGetDC                 = modUser32.NewProc("GetDC")
	procReleaseDC             = modUser32.NewProc("ReleaseDC")
	procSetTimer              = modUser32.NewProc("SetTimer")
	procKillTimer             = modUser32.NewProc("KillTimer")
	procPostMessageW          = modUser32.NewProc("PostMessageW")
	procCreateCompatibleDC    = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC              = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection      = modGdi32.NewProc("CreateDIBSection")
	procSelectObject          = modGdi32.NewProc("SelectObject")
	procDeleteObject          = modGdi32.NewProc("DeleteObject")
	procBitBlt                = modGdi32.NewProc("BitBlt")
	procStretchBlt            = modGdi32.NewProc("StretchBlt")
	procSetStretchBltMode     = modGdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx         = modGdi32.NewProc("SetBrushOrgEx")
	procCreateSolidBrush      = modGdi32.NewProc("CreateSolidBrush")
	procCreateFontW           = modGdi32.NewProc("CreateFontW")
	procSetBkMode             = modGdi32.NewProc("SetBkMode")
	procSetTextColor          = modGdi32.NewProc("SetTextColor")
	procGdiFlush              = modGdi32.NewProc("GdiFlush")
	procShellExecuteW         = modShell32.NewProc("ShellExecuteW")
	procDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")
)

// Clip represents a completed <=15s region MP4 recording.
type Clip struct {
	ID         int
	FilePath   string
	CapturedAt time.Time
	Width      int32
	Height     int32
	Duration   time.Duration
	ThumbBGRA  []byte
	Region     win32.Rect // 녹화한 영역(가상 화면 좌표)
	// Saved는 파일을 캡처 폴더로 옮겨 보관했는지 알려 준다. 보관한 클립은 창을 닫아도 파일을 지우지 않는다.
	// 옮기지 못한 클립은 임시 녹화 폴더에 남아 창을 닫을 때 지운다.
	Saved bool
}

// ClipArchiver는 녹화를 마친 임시 파일을 보관할 곳으로 옮기고 새 경로를 돌려준다. 녹화 고루틴에서 불린다.
type ClipArchiver func(id int, tmpPath string) (string, error)

// Manager owns active recording state and all open Video Clip preview windows.
type Manager struct {
	appIcon        uintptr
	allocID        func() int
	onClipsChanged func()

	mu               sync.Mutex
	activeHUD        *hudWindow
	clips            map[uintptr]*clipWindow
	onRecordingEnded func()
	onPinChanged     func()
	archiver         ClipArchiver
}

// SetClipArchiver는 녹화를 마친 클립 파일을 옮겨 보관할 함수를 정한다. 정하지 않으면 클립은 임시 파일로
// 남고 창을 닫을 때 지운다.
func (m *Manager) SetClipArchiver(fn ClipArchiver) {
	m.mu.Lock()
	m.archiver = fn
	m.mu.Unlock()
}

// keepClip은 녹화를 마친 클립 파일을 보관할 곳으로 옮긴다. 옮기지 못하면 임시 파일을 그대로 쓴다.
func (m *Manager) keepClip(clip *Clip) {
	m.mu.Lock()
	fn := m.archiver
	m.mu.Unlock()
	if fn == nil {
		return
	}
	path, err := fn(clip.ID, clip.FilePath)
	if err != nil {
		log.Printf("[recorder] 캡처 폴더로 옮기지 못해 클립 #%d 파일을 임시 폴더에 둔다: %v", clip.ID, err)
		return
	}
	clip.FilePath = path
	clip.Saved = true
}

// discardClipFile은 보관하지 않은 임시 클립 파일을 지운다. 보관한 파일은 그대로 둔다.
func discardClipFile(clip *Clip) {
	if clip == nil || clip.Saved {
		return
	}
	removeRecording(clip.FilePath)
}

// SetOnRecordingEnded는 시작된 녹화가 어떤 식으로든(멈춤, 15초 끝, 취소, 오류, 종료 처리) 끝날 때
// UI 스레드에서 부를 함수를 정한다. 클립 창은 이 함수를 부른 뒤에 열린다.
func (m *Manager) SetOnRecordingEnded(fn func()) {
	m.mu.Lock()
	m.onRecordingEnded = fn
	m.mu.Unlock()
}

// NewManager는 영상 녹화 Manager를 만든다. 앱의 임시 녹화 폴더에 이전 실행이 남긴 녹화 파일은 지운다.
// 그 폴더에는 녹화 중인 파일과 캡처 폴더로 옮기지 못한 클립만 있고, 둘 다 실행이 끝나면 쓸모가 없다.
func NewManager(appIcon uintptr, allocID func() int, onClipsChanged func()) *Manager {
	if n := cleanupStaleClips(recordingsDirPath()); n > 0 {
		log.Printf("[recorder] 남은 녹화 파일 %d개를 지웠다", n)
	}
	return &Manager{
		appIcon:        appIcon,
		allocID:        allocID,
		onClipsChanged: onClipsChanged,
		clips:          make(map[uintptr]*clipWindow),
	}
}

// IsRecording reports whether a region recording session is currently active.
func (m *Manager) IsRecording() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeHUD != nil
}

// StopActive는 진행 중인 영역 녹화가 있으면 멈추고, 결과를 클립으로 남긴다.
func (m *Manager) StopActive() {
	m.mu.Lock()
	h := m.activeHUD
	m.mu.Unlock()
	if h != nil {
		h.requestStop()
	}
}

// Clips returns all currently open recorded video clips sorted by ID.
func (m *Manager) Clips() []*Clip {
	m.mu.Lock()
	out := make([]*Clip, 0, len(m.clips))
	for _, cw := range m.clips {
		out = append(out, cw.clip)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].CapturedAt.Before(out[j].CapturedAt)
	})
	return out
}

// Count returns the number of currently open video clip preview windows.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.clips)
}

// CloseAll은 진행 중인 녹화를 취소하고(클립 창은 뜨지 않으며, 녹화 파일은 writer를 닫은 뒤 지운다)
// 열려 있는 영상 클립 창을 모두 닫는다. UI 스레드에서 실행해야 한다.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	h := m.activeHUD
	m.mu.Unlock()
	if h != nil {
		h.requestCancel()
	}
	m.closeAllClips()
}

// Shutdown은 진행 중인 녹화를 취소하고, 녹화 고루틴이 writer를 닫을 때까지 최대 timeout만큼 기다린다.
// 끝나지 않은 파일은 지우고, 열려 있는 클립 창은 모두 닫는다. 캡처 폴더로 옮긴 클립 파일은 남기고,
// 옮기지 못한 임시 클립 파일만 지운다.
// UI 스레드에서 실행해야 한다. 녹화 고루틴은 UI 스레드에 PostMessage로 알리기만 하므로
// 여기서 기다려도 교착이 생기지 않는다.
func (m *Manager) Shutdown(timeout time.Duration) {
	m.mu.Lock()
	h := m.activeHUD
	m.mu.Unlock()
	if h != nil {
		h.requestCancel()
		select {
		case <-h.done:
		case <-time.After(timeout):
			log.Printf("[recorder] 종료 처리 중 녹화가 %v 안에 끝나지 않았다", timeout)
		}
		removeRecording(h.outPath)
		if h.hwnd != 0 {
			procDestroyWindow.Call(h.hwnd)
		}
	}
	m.closeAllClips()
}

func (m *Manager) closeAllClips() {
	m.mu.Lock()
	hwnds := make([]uintptr, 0, len(m.clips))
	for h := range m.clips {
		hwnds = append(hwnds, h)
	}
	m.mu.Unlock()
	for _, h := range hwnds {
		procDestroyWindow.Call(h)
	}
}

func recordingsDir() (string, error) {
	dir := recordingsDirPath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// StartRegion은 가상 화면 좌표의 사각형 region을 최대 maxDur(기본 15초) 동안 녹화한다.
// 클립 번호를 여기서 배정하므로, 녹화 중에 찍은 스크린샷보다 번호가 앞선다.
// UI 스레드에서 호출해야 한다.
func (m *Manager) StartRegion(region win32.Rect, maxDur time.Duration, onError func(error)) error {
	if maxDur <= 0 || maxDur > MaxDuration {
		maxDur = MaxDuration
	}
	ew, eh := EvenDimensions(region.Width(), region.Height())
	if ew < 16 || eh < 16 {
		return fmt.Errorf("recording region too small: %dx%d", region.Width(), region.Height())
	}
	if err := CheckEncodeSize(ew, eh); err != nil {
		return err
	}

	m.mu.Lock()
	if m.activeHUD != nil {
		m.mu.Unlock()
		return fmt.Errorf("a recording is already in progress")
	}
	m.mu.Unlock()

	dir, err := recordingsDir()
	if err != nil {
		return err
	}
	id := 0
	if m.allocID != nil {
		id = m.allocID()
	}
	outPath := filepath.Join(dir, clipFileName(id, time.Now()))

	hud, err := m.openHUD(region, ew, eh, maxDur, id, outPath, onError)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.activeHUD = hud
	m.mu.Unlock()

	hud.startCaptureLoop()
	return nil
}

// --- Floating Recording HUD Window ---

const hudClassName = "CaptureAgentRecHUDClass"

var (
	hudClassOnce sync.Once
	hudClassErr  error
	hudRegMu     sync.Mutex
	hudReg       = make(map[uintptr]*hudWindow)

	// errRecordingCancelled는 의도적으로 버린 녹화(CloseAll, Shutdown)를 나타내며, 오류로 알리지 않는다.
	errRecordingCancelled = errors.New("recording cancelled")
)

// hudMetrics는 한 DPI에서 HUD의 기하 값을 물리 픽셀로 담는다.
type hudMetrics struct {
	w, h       int32
	border     int32
	stopLeft   int32 // 클라이언트 오른쪽 가장자리에서 Stop 버튼 왼쪽 끝까지의 거리
	stopRight  int32 // 클라이언트 오른쪽 가장자리에서 Stop 버튼 오른쪽 끝까지의 거리
	stopInsetY int32
	labelLeft  int32
	labelRight int32 // 클라이언트 오른쪽 가장자리에서 라벨 글자가 끝나는 곳까지의 거리
	fontH      int32
	gap        int32 // HUD와 녹화 영역 사이의 간격
	margin     int32 // 작업 영역 가장자리에서 떨어져야 하는 최소 거리
	offset     int32 // 작업 영역 위쪽에서 떨어뜨리는 대체 거리
}

func newHUDMetrics(dpi int32) hudMetrics {
	sc := func(v int32) int32 { return win32.ScaleDPI(v, dpi) }
	return hudMetrics{
		w:          sc(250),
		h:          sc(36),
		border:     sc(2),
		stopLeft:   sc(78),
		stopRight:  sc(6),
		stopInsetY: sc(5),
		labelLeft:  sc(12),
		labelRight: sc(82),
		fontH:      -sc(13),
		gap:        sc(8),
		margin:     sc(4),
		offset:     sc(12),
	}
}

// hudPosition은 HUD를 영역 위 가운데에 놓는다. 자리가 없으면 영역 아래나
// 작업 영역 위쪽으로 옮긴다.
func hudPosition(region win32.Rect, m hudMetrics) (int32, int32) {
	x := region.Left + (region.Width()-m.w)/2
	y := region.Top - m.h - m.gap
	if work, ok := win32.WorkAreaForRect(region); ok {
		if y < work.Top+m.margin {
			y = region.Bottom + m.gap
		}
		if y+m.h > work.Bottom-m.margin {
			y = work.Top + m.offset
		}
		if x < work.Left+m.margin {
			x = work.Left + m.margin
		}
		if x+m.w > work.Right-m.margin {
			x = work.Right - m.w - m.margin
		}
	}
	return x, y
}

type hudWindow struct {
	mgr       *Manager
	hwnd      uintptr
	font      uintptr
	dpi       int32
	metrics   hudMetrics
	region    win32.Rect
	ew, eh    int32
	maxDur    time.Duration
	clipID    int
	outPath   string
	startedAt time.Time
	onError   func(error)
	// frame은 녹화 영역 둘레의 빨간 테두리 창이다. HUD가 소유하므로 HUD가 닫힐 때 함께 닫힌다. 없으면 0이다.
	frame uintptr

	stopFlag   atomic.Bool
	cancelFlag atomic.Bool
	done       chan struct{} // 녹화 고루틴이 writer를 닫으면 닫힌다

	resMu     sync.Mutex
	finalClip *Clip
	finalErr  error
}

func (h *hudWindow) requestStop() {
	h.stopFlag.Store(true)
}

// requestCancel은 녹화를 멈추고 결과물을 버린다.
func (h *hudWindow) requestCancel() {
	h.cancelFlag.Store(true)
	h.stopFlag.Store(true)
}

func newHUDFont(fontH int32) uintptr {
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	font, _, _ := procCreateFontW.Call(uintptr(int64(fontH)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	return font
}

func (m *Manager) openHUD(region win32.Rect, ew, eh int32, maxDur time.Duration, clipID int, outPath string, onError func(error)) (*hudWindow, error) {
	hudClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(hudClassName)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(hudWndProc),
			hInstance:     hInstance,
			hCursor:       arrow,
			lpszClassName: clsPtr,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			hudClassErr = fmt.Errorf("RegisterClassExW(hud) failed: %v", err)
		}
	})
	if hudClassErr != nil {
		return nil, hudClassErr
	}

	// 창 DPI는 창이 모니터에 놓여야 알 수 있다. 그래서 96 DPI 크기로 창을 만들고,
	// 실제 DPI로 크기를 바꾼 뒤에 보여 준다.
	metrics := newHUDMetrics(96)
	x, y := hudPosition(region, metrics)

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(hudClassName)
	titlePtr, _ := syscall.UTF16PtrFromString("Recording")
	hwnd, _, err := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow),
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsPopup),
		uintptr(int64(x)), uintptr(int64(y)), uintptr(metrics.w), uintptr(metrics.h),
		0, 0, hInstance, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW(hud) failed: %v", err)
	}

	dpi := win32.GetWindowDPI(hwnd)
	if dpi != 96 {
		metrics = newHUDMetrics(dpi)
		x, y = hudPosition(region, metrics)
		procSetWindowPos.Call(hwnd, 0, uintptr(int64(x)), uintptr(int64(y)), uintptr(metrics.w), uintptr(metrics.h), swpNoZOrder|swpNoActivate)
	}

	// Exclude the HUD itself from screen capture so it never appears inside the recorded MP4.
	if procSetWindowDisplayAff.Find() == nil {
		procSetWindowDisplayAff.Call(hwnd, wdaExcludeFromCapture)
	}
	if procDwmSetWindowAttribute.Find() == nil {
		pref := uint32(dwmwcpRoundSmall)
		procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&pref)), 4)
	}

	hud := &hudWindow{
		mgr:       m,
		hwnd:      hwnd,
		font:      newHUDFont(metrics.fontH),
		dpi:       dpi,
		metrics:   metrics,
		region:    region,
		ew:        ew,
		eh:        eh,
		maxDur:    maxDur,
		clipID:    clipID,
		outPath:   outPath,
		startedAt: time.Now(),
		onError:   onError,
		done:      make(chan struct{}),
	}

	hudRegMu.Lock()
	hudReg[hwnd] = hud
	hudRegMu.Unlock()

	// 녹화 영역 둘레의 빨간 테두리. 열지 못해도 녹화는 그대로 한다.
	frame, frameErr := openRecFrame(hwnd, region)
	if frameErr != nil {
		log.Printf("[recorder] 녹화 영역 테두리를 열지 못했다: %v", frameErr)
	}
	hud.frame = frame

	procShowWindow.Call(hwnd, swShowNoAct)
	procSetTimer.Call(hwnd, hudTimerTick, 100, 0)
	return hud, nil
}

func (h *hudWindow) startCaptureLoop() {
	go func() {
		defer close(h.done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		writer, err := NewMP4Writer(h.outPath, h.ew, h.eh, DefaultFPS)
		if err != nil {
			h.finish(nil, err)
			return
		}

		screenDC, _, err := procGetDC.Call(0)
		if screenDC == 0 {
			_ = writer.Close()
			removeRecording(h.outPath)
			h.finish(nil, fmt.Errorf("GetDC failed: %v", err))
			return
		}
		defer procReleaseDC.Call(0, screenDC)

		memDC, _, err := procCreateCompatibleDC.Call(screenDC)
		if memDC == 0 {
			_ = writer.Close()
			removeRecording(h.outPath)
			h.finish(nil, fmt.Errorf("CreateCompatibleDC failed: %v", err))
			return
		}
		defer procDeleteDC.Call(memDC)

		bmi := bitmapInfoHeader{
			biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			biWidth:    h.ew,
			biHeight:   -h.eh,
			biPlanes:   1,
			biBitCount: 32,
		}
		var bits unsafe.Pointer
		hbm, _, err := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if hbm == 0 || bits == nil {
			_ = writer.Close()
			removeRecording(h.outPath)
			h.finish(nil, fmt.Errorf("CreateDIBSection failed: %v", err))
			return
		}
		defer procDeleteObject.Call(hbm)
		old, _, _ := procSelectObject.Call(memDC, hbm)
		defer procSelectObject.Call(memDC, old)

		byteLen := int(h.ew) * int(h.eh) * 4
		frameBuf := unsafe.Slice((*byte)(bits), byteLen)
		var thumb []byte

		frameInterval := time.Second / time.Duration(DefaultFPS)
		frameDur100ns := int64(10_000_000 / DefaultFPS)
		timeline := newFrameTimeline(frameDur100ns)
		start := time.Now()
		ticker := time.NewTicker(frameInterval)
		defer ticker.Stop()

		// 프레임은 다음 프레임이 도착할 때 기록한다. 프레임의 길이가 다음 프레임까지의 간격이기 때문이다.
		// frameBuf는 다음 캡처가 덮어쓰므로, pending에 픽셀을 따로 보관한다.
		pending := make([]byte, byteLen)
		var pendingTime int64
		havePending := false
		var writeErr error

		for {
			elapsed := time.Since(start)
			if h.stopFlag.Load() || elapsed >= h.maxDur {
				break
			}

			ok, _, _ := procBitBlt.Call(
				memDC, 0, 0, uintptr(h.ew), uintptr(h.eh),
				screenDC, uintptr(int64(h.region.Left)), uintptr(int64(h.region.Top)),
				srcCopy,
			)
			if ok != 0 {
				procGdiFlush.Call()
				if thumb == nil {
					thumb = make([]byte, byteLen)
					copy(thumb, frameBuf)
					for i := 3; i < len(thumb); i += 4 {
						thumb[i] = 255
					}
				}
				sampleTime := timeline.Stamp(elapsed)
				if havePending {
					if werr := writer.WriteFrameBGRA(pending, h.ew, h.eh, pendingTime, sampleTime-pendingTime); werr != nil {
						writeErr = werr
						break
					}
				}
				copy(pending, frameBuf)
				pendingTime = sampleTime
				havePending = true
			}
			<-ticker.C
		}

		if writeErr == nil && havePending && !h.cancelFlag.Load() {
			writeErr = writer.WriteFrameBGRA(pending, h.ew, h.eh, pendingTime, frameDur100ns)
		}

		closeErr := writer.Close()
		switch {
		case h.cancelFlag.Load():
			removeRecording(h.outPath)
			log.Printf("[recorder] 녹화를 취소하고 파일을 지웠다")
			h.finish(nil, errRecordingCancelled)
		case writeErr != nil:
			removeRecording(h.outPath)
			h.finish(nil, writeErr)
		case timeline.Frames() == 0:
			removeRecording(h.outPath)
			h.finish(nil, fmt.Errorf("no video frames captured"))
		case closeErr != nil:
			removeRecording(h.outPath)
			h.finish(nil, closeErr)
		default:
			clip := &Clip{
				ID:         h.clipID,
				FilePath:   h.outPath,
				CapturedAt: start,
				Width:      h.ew,
				Height:     h.eh,
				Duration:   timeline.Length(),
				ThumbBGRA:  thumb,
				Region:     h.region,
			}
			// 다 쓴 파일만 캡처 폴더로 옮긴다. 녹화 중에는 임시 폴더에 써서 반쯤 쓴 파일이 남지 않게 한다.
			if h.mgr != nil {
				h.mgr.keepClip(clip)
			}
			h.finish(clip, nil)
		}
	}()
}

func (h *hudWindow) finish(clip *Clip, err error) {
	h.resMu.Lock()
	h.finalClip = clip
	h.finalErr = err
	h.resMu.Unlock()
	if h.hwnd != 0 {
		procPostMessageW.Call(h.hwnd, wmRecFinished, 0, 0)
	}
}

func (h *hudWindow) paint(hdc uintptr) {
	var rc win32.Rect
	procGetClientRect.Call(h.hwnd, uintptr(unsafe.Pointer(&rc)))
	cw, ch := rc.Width(), rc.Height()
	m := h.metrics

	bg, _, _ := procCreateSolidBrush.Call(rgbColor(24, 24, 27))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), bg)
	procDeleteObject.Call(bg)

	// Red border
	brd, _, _ := procCreateSolidBrush.Call(rgbColor(239, 68, 68))
	topR := win32.Rect{Left: 0, Top: 0, Right: cw, Bottom: m.border}
	botR := win32.Rect{Left: 0, Top: ch - m.border, Right: cw, Bottom: ch}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&topR)), brd)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&botR)), brd)
	procDeleteObject.Call(brd)

	// 오른쪽의 Stop 버튼
	stopRC := win32.Rect{Left: cw - m.stopLeft, Top: m.stopInsetY, Right: cw - m.stopRight, Bottom: ch - m.stopInsetY}
	stopBr, _, _ := procCreateSolidBrush.Call(rgbColor(225, 29, 72))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&stopRC)), stopBr)
	procDeleteObject.Call(stopBr)

	oldFont, _, _ := procSelectObject.Call(hdc, h.font)
	procSetBkMode.Call(hdc, transparent)

	elapsed := time.Since(h.startedAt)
	if elapsed > h.maxDur {
		elapsed = h.maxDur
	}
	label := fmt.Sprintf("● REC  %.1fs / %.0fs", elapsed.Seconds(), h.maxDur.Seconds())
	lblRC := win32.Rect{Left: m.labelLeft, Top: 0, Right: cw - m.labelRight, Bottom: ch}
	procSetTextColor.Call(hdc, rgbColor(248, 113, 113))
	uLbl, _ := syscall.UTF16FromString(label)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&uLbl[0])), uintptr(len(uLbl)-1), uintptr(unsafe.Pointer(&lblRC)), dtLeft|dtSingleLine|dtVCenter|dtNoPrefix)

	procSetTextColor.Call(hdc, rgbColor(255, 255, 255))
	uStop, _ := syscall.UTF16FromString("■ Stop")
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&uStop[0])), uintptr(len(uStop)-1), uintptr(unsafe.Pointer(&stopRC)), dtCenter|dtSingleLine|dtVCenter|dtNoPrefix)

	procSelectObject.Call(hdc, oldFont)
}

// applyDPI는 HUD를 새 DPI에 맞게 다시 계산하고, Windows가 제안한 사각형으로 옮긴다.
func (h *hudWindow) applyDPI(dpi int32, suggested *win32.Rect) {
	h.dpi = dpi
	h.metrics = newHUDMetrics(dpi)
	if h.font != 0 {
		procDeleteObject.Call(h.font)
	}
	h.font = newHUDFont(h.metrics.fontH)
	x, y := suggested.Left, suggested.Top
	procSetWindowPos.Call(h.hwnd, 0, uintptr(int64(x)), uintptr(int64(y)), uintptr(h.metrics.w), uintptr(h.metrics.h), swpNoZOrder|swpNoActivate)
	procInvalidateRect.Call(h.hwnd, 0, 0)
}

func hudWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	hudRegMu.Lock()
	h := hudReg[hwnd]
	hudRegMu.Unlock()

	if h != nil {
		switch msg {
		case wmEraseBkgnd:
			return 1
		case wmClose:
			// Alt+F4는 녹화를 멈추라고 요청할 뿐이다. 창은 녹화 고루틴이 끝난 뒤에 닫으므로
			// 클립은 그대로 저장된다.
			h.requestStop()
			return 0
		case wmDpiChanged:
			h.applyDPI(int32(wParam&0xFFFF), (*win32.Rect)(cPtr(lParam)))
			return 0
		case wmTimer:
			if wParam == hudTimerTick {
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}
		case wmKeyDown:
			if wParam == vkEscape {
				h.requestStop()
				return 0
			}
		case wmLButtonDown:
			x := int32(int16(lParam & 0xFFFF))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			if x >= rc.Width()-h.metrics.stopLeft {
				h.requestStop()
				return 0
			}
		case wmPaint:
			var ps paintStruct
			hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			if hdc != 0 {
				h.paint(hdc)
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			}
			return 0
		case wmRecFinished:
			h.resMu.Lock()
			clip := h.finalClip
			err := h.finalErr
			h.resMu.Unlock()

			mgr := h.mgr
			onErr := h.onError
			procDestroyWindow.Call(hwnd)

			if errors.Is(err, errRecordingCancelled) {
				return 0
			}
			if err != nil {
				if onErr != nil {
					onErr(err)
				}
				return 0
			}
			if clip != nil && mgr != nil {
				_, _ = mgr.openClipWindow(clip)
			}
			return 0
		case wmDestroy:
			procKillTimer.Call(hwnd, hudTimerTick)
			hudRegMu.Lock()
			delete(hudReg, hwnd)
			hudRegMu.Unlock()
			if h.font != 0 {
				procDeleteObject.Call(h.font)
				h.font = 0
			}
			if h.mgr != nil {
				var ended func()
				h.mgr.mu.Lock()
				// StartRegion이 녹화로 받아들인 HUD만 알린다. 시작하다 실패한 HUD는 StartRegion이 오류로 알린다.
				if h.mgr.activeHUD == h {
					h.mgr.activeHUD = nil
					ended = h.mgr.onRecordingEnded
				}
				h.mgr.mu.Unlock()
				if ended != nil {
					ended()
				}
			}
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

// --- Floating Video Clip Preview Card Window ---

const clipClassName = "CaptureAgentClipCardClass"

var (
	clipClassOnce sync.Once
	clipClassErr  error
	clipRegMu     sync.Mutex
	clipReg       = make(map[uintptr]*clipWindow)
)

// clipMetrics는 한 DPI에서 클립 카드의 기하 값을 물리 픽셀로 담는다.
type clipMetrics struct {
	winW, winH int32
	capH       int32 // 캡션 바 높이
	frame      int32 // 썸네일 둘레의 테두리
	btnW       int32 // 캡션 버튼(고정, 재생, 닫기) 하나의 너비
	titleLeft  int32
	titleRight int32 // 클라이언트 오른쪽 가장자리에서 제목 글자가 끝나는 곳까지의 거리
	badgeHalfW int32
	badgeHalfH int32
	fontH      int32
	cascade    int32 // 연이어 열리는 카드 사이의 어긋남 크기
}

// newClipMetrics는 클립의 가로세로 비율을 유지하는 너비 360px(96 DPI 기준) 미리보기에 맞춰 카드 크기를 정한다.
func newClipMetrics(clipW, clipH, dpi int32) clipMetrics {
	sc := func(v int32) int32 { return win32.ScaleDPI(v, dpi) }
	dispW := int32(360)
	aspect := float64(clipW) / math.Max(1, float64(clipH))
	dispH := int32(math.Round(float64(dispW) / aspect))
	if dispH > 320 {
		dispH = 320
		dispW = int32(math.Round(float64(dispH) * aspect))
	}
	if dispW < 260 {
		dispW = 260
	}
	if dispH < 120 {
		dispH = 120
	}
	m := clipMetrics{
		capH:       sc(30),
		frame:      sc(1),
		btnW:       sc(32),
		titleLeft:  sc(10),
		titleRight: sc(3*32 + 4),
		badgeHalfW: sc(58),
		badgeHalfH: sc(14),
		fontH:      -sc(12),
		cascade:    sc(28),
	}
	m.winW = sc(dispW) + 2*m.frame
	m.winH = m.capH + sc(dispH) + m.frame
	return m
}

// clipPlacement는 녹화 영역에서 시작하는 계단식 배치에서 slot번째 카드의 왼쪽 위 모서리를 돌려준다.
// 카드는 작업 영역 안에 두며, 0번 slot은 영역의 왼쪽 위에 놓는다.
// 다음 slot은 오른쪽 아래로 옮겨 가다가 작업 영역을 벗어나게 되면 반대 방향으로 옮긴다.
// 그래서 서로 다른 slot이 같은 위치에 놓이는 일은 없다.
func clipPlacement(work, region win32.Rect, winW, winH, slot, step int32) (int32, int32) {
	baseX, baseY := region.Left, region.Top
	if baseX+winW > work.Right {
		baseX = work.Right - winW
	}
	if baseY+winH > work.Bottom {
		baseY = work.Bottom - winH
	}
	if baseX < work.Left {
		baseX = work.Left
	}
	if baseY < work.Top {
		baseY = work.Top
	}
	off := slot * step
	x, y := baseX+off, baseY+off
	if x+winW > work.Right {
		x = baseX - off
	}
	if y+winH > work.Bottom {
		y = baseY - off
	}
	if x+winW > work.Right {
		x = work.Right - winW
	}
	if y+winH > work.Bottom {
		y = work.Bottom - winH
	}
	if x < work.Left {
		x = work.Left
	}
	if y < work.Top {
		y = work.Top
	}
	return x, y
}

type clipWindow struct {
	mgr      *Manager
	clip     *Clip
	hwnd     uintptr
	font     uintptr
	dpi      int32
	metrics  clipMetrics
	placedX  int32
	placedY  int32
	thumbDC  uintptr
	thumbBmp uintptr
	thumbOld uintptr
	pinned   bool    // 항상 위에 고정됨
	tooltip  uintptr // 캡션 버튼 툴팁 컨트롤. 만들지 못하면 0
}

func newClipFont(fontH int32) uintptr {
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	font, _, _ := procCreateFontW.Call(uintptr(int64(fontH)), 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	return font
}

// nextClipPosition은 열려 있는 카드가 쓰지 않는 첫 번째 배치 slot을 고른다.
func (m *Manager) nextClipPosition(clip *Clip, metrics clipMetrics) (int32, int32) {
	work, ok := win32.WorkAreaForRect(clip.Region)
	if !ok {
		work = win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var x, y int32
	for slot := int32(0); slot < 64; slot++ {
		x, y = clipPlacement(work, clip.Region, metrics.winW, metrics.winH, slot, metrics.cascade)
		used := false
		for _, other := range m.clips {
			if other.placedX == x && other.placedY == y {
				used = true
				break
			}
		}
		if !used {
			break
		}
	}
	return x, y
}

func (m *Manager) openClipWindow(clip *Clip) (*clipWindow, error) {
	clipClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(clipClassName)
		arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         0x0008, // CS_DBLCLKS
			lpfnWndProc:   syscall.NewCallback(clipWndProc),
			hInstance:     hInstance,
			hIcon:         m.appIcon,
			hIconSm:       m.appIcon,
			hCursor:       arrow,
			lpszClassName: clsPtr,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			clipClassErr = fmt.Errorf("RegisterClassExW(clip) failed: %v", err)
		}
	})
	if clipClassErr != nil {
		discardClipFile(clip)
		return nil, clipClassErr
	}

	// 창 DPI는 창이 모니터에 놓여야 알 수 있다. 그래서 카드를 96 DPI 크기로 숨긴 채 만들고,
	// 실제 DPI에 맞게 크기와 위치를 바꾼 뒤에 보여 준다.
	metrics := newClipMetrics(clip.Width, clip.Height, 96)
	x, y := m.nextClipPosition(clip, metrics)

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(clipClassName)
	titlePtr, _ := syscall.UTF16PtrFromString(clipTitle(clip))

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsPopup|wsThickFrame|wsSysMenu|wsClipChildren),
		uintptr(int64(x)), uintptr(int64(y)), uintptr(metrics.winW), uintptr(metrics.winH),
		0, 0, hInstance, 0,
	)
	if hwnd == 0 {
		discardClipFile(clip)
		return nil, fmt.Errorf("CreateWindowExW(clip) failed: %v", err)
	}

	dpi := win32.GetWindowDPI(hwnd)
	if dpi != 96 {
		metrics = newClipMetrics(clip.Width, clip.Height, dpi)
		x, y = m.nextClipPosition(clip, metrics)
		procSetWindowPos.Call(hwnd, 0, uintptr(int64(x)), uintptr(int64(y)), uintptr(metrics.winW), uintptr(metrics.winH), swpNoZOrder|swpNoActivate)
	}

	if procDwmSetWindowAttribute.Find() == nil {
		pref := uint32(dwmwcpRoundSmall)
		procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&pref)), 4)
	}

	cw := &clipWindow{
		mgr:     m,
		clip:    clip,
		hwnd:    hwnd,
		font:    newClipFont(metrics.fontH),
		dpi:     dpi,
		metrics: metrics,
		placedX: x,
		placedY: y,
	}
	cw.initThumb()

	clipRegMu.Lock()
	clipReg[hwnd] = cw
	clipRegMu.Unlock()

	m.mu.Lock()
	m.clips[hwnd] = cw
	m.mu.Unlock()

	cw.createTooltips()
	procShowWindow.Call(hwnd, swShowNormal)
	if m.onClipsChanged != nil {
		m.onClipsChanged()
	}
	return cw, nil
}

func clipTitle(clip *Clip) string {
	return fmt.Sprintf("#%d · %s · Video %.1fs", clip.ID, clip.CapturedAt.Format("15:04:05"), clip.Duration.Seconds())
}

func (c *clipWindow) initThumb() {
	if len(c.clip.ThumbBGRA) < int(c.clip.Width)*int(c.clip.Height)*4 {
		return
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)
	dc, _, _ := procCreateCompatibleDC.Call(screenDC)
	if dc == 0 {
		return
	}
	bmi := bitmapInfoHeader{
		biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:    c.clip.Width,
		biHeight:   -c.clip.Height,
		biPlanes:   1,
		biBitCount: 32,
	}
	var bits unsafe.Pointer
	hbm, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		procDeleteDC.Call(dc)
		return
	}
	copy(unsafe.Slice((*byte)(bits), len(c.clip.ThumbBGRA)), c.clip.ThumbBGRA)
	old, _, _ := procSelectObject.Call(dc, hbm)
	c.thumbDC, c.thumbBmp, c.thumbOld = dc, hbm, old
}

func (c *clipWindow) openExternalPlayer() {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(c.clip.FilePath)
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, swShowNormal)
}

// applyDPI는 카드를 새 DPI에 맞게 다시 계산하고, Windows가 제안한 위치로 옮긴다.
func (c *clipWindow) applyDPI(dpi int32, suggested *win32.Rect) {
	c.dpi = dpi
	c.metrics = newClipMetrics(c.clip.Width, c.clip.Height, dpi)
	if c.font != 0 {
		procDeleteObject.Call(c.font)
	}
	c.font = newClipFont(c.metrics.fontH)
	procSetWindowPos.Call(c.hwnd, 0, uintptr(int64(suggested.Left)), uintptr(int64(suggested.Top)), uintptr(c.metrics.winW), uintptr(c.metrics.winH), swpNoZOrder|swpNoActivate)
	c.updateTooltips()
	procInvalidateRect.Call(c.hwnd, 0, 0)
}

func (c *clipWindow) paint(hdc uintptr) {
	var rc win32.Rect
	procGetClientRect.Call(c.hwnd, uintptr(unsafe.Pointer(&rc)))
	cw, ch := rc.Width(), rc.Height()
	if cw <= 0 || ch <= 0 {
		return
	}
	m := c.metrics
	capH := m.capH

	bg, _, _ := procCreateSolidBrush.Call(rgbColor(24, 24, 27))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), bg)
	procDeleteObject.Call(bg)

	// Draw thumbnail below caption bar
	if c.thumbDC != 0 && ch > capH+m.frame {
		procSetStretchBltMode.Call(hdc, halftoneMode)
		procSetBrushOrgEx.Call(hdc, 0, 0, 0)
		procStretchBlt.Call(
			hdc,
			uintptr(m.frame), uintptr(capH), uintptr(cw-2*m.frame), uintptr(ch-capH-m.frame),
			c.thumbDC, 0, 0, uintptr(c.clip.Width), uintptr(c.clip.Height),
			srcCopy,
		)
	}

	// 캡션: 제목 + [고정] + [▶] + [×]
	oldFont, _, _ := procSelectObject.Call(hdc, c.font)
	procSetBkMode.Call(hdc, transparent)

	tRC := win32.Rect{Left: m.titleLeft, Top: 0, Right: cw - m.titleRight, Bottom: capH}
	procSetTextColor.Call(hdc, rgbColor(241, 245, 249))
	uTitle, _ := syscall.UTF16FromString(clipTitle(c.clip))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&uTitle[0])), uintptr(len(uTitle)-1), uintptr(unsafe.Pointer(&tRC)), dtLeft|dtSingleLine|dtVCenter|dtEndEllipsis|dtNoPrefix)

	c.drawPinButton(hdc, clipButtonRect(clipBtnPin, cw, m))

	playRC := clipButtonRect(clipBtnPlay, cw, m)
	uPlay, _ := syscall.UTF16FromString("▶")
	procSetTextColor.Call(hdc, rgbColor(56, 189, 248))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&uPlay[0])), uintptr(len(uPlay)-1), uintptr(unsafe.Pointer(&playRC)), dtCenter|dtSingleLine|dtVCenter|dtNoPrefix)

	closeRC := clipButtonRect(clipBtnClose, cw, m)
	uClose, _ := syscall.UTF16FromString("×")
	procSetTextColor.Call(hdc, rgbColor(203, 213, 225))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&uClose[0])), uintptr(len(uClose)-1), uintptr(unsafe.Pointer(&closeRC)), dtCenter|dtSingleLine|dtVCenter|dtNoPrefix)

	// Center MP4 badge overlay on thumbnail
	midY := capH + (ch-capH)/2
	badgeRC := win32.Rect{Left: cw/2 - m.badgeHalfW, Top: midY - m.badgeHalfH, Right: cw/2 + m.badgeHalfW, Bottom: midY + m.badgeHalfH}
	badgeBr, _, _ := procCreateSolidBrush.Call(rgbColor(15, 23, 42))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&badgeRC)), badgeBr)
	procDeleteObject.Call(badgeBr)
	uBadge, _ := syscall.UTF16FromString(fmt.Sprintf("▶ MP4 · %.1fs", c.clip.Duration.Seconds()))
	procSetTextColor.Call(hdc, rgbColor(248, 250, 252))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&uBadge[0])), uintptr(len(uBadge)-1), uintptr(unsafe.Pointer(&badgeRC)), dtCenter|dtSingleLine|dtVCenter|dtNoPrefix)

	procSelectObject.Call(hdc, oldFont)
}

func clipWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	clipRegMu.Lock()
	c := clipReg[hwnd]
	clipRegMu.Unlock()

	if c != nil {
		switch msg {
		case wmNcCalcSize:
			if wParam != 0 {
				return 0
			}
		case wmNcActivate:
			return 1
		case wmEraseBkgnd:
			return 1
		case wmDpiChanged:
			c.applyDPI(int32(wParam&0xFFFF), (*win32.Rect)(cPtr(lParam)))
			return 0
		case wmNcHitTest:
			sx := int32(int16(lParam & 0xFFFF))
			sy := int32(int16((lParam >> 16) & 0xFFFF))
			pt := point{x: sx, y: sy}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			if pt.y < c.metrics.capH && pt.x < clipButtonRect(clipBtnPin, rc.Width(), c.metrics).Left {
				return htCaption
			}
			return htClient
		case wmLButtonDown:
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			switch clipButtonAt(x, y, rc.Width(), c.metrics) {
			case clipBtnClose:
				procDestroyWindow.Call(hwnd)
				return 0
			case clipBtnPlay:
				c.openExternalPlayer()
				return 0
			case clipBtnPin:
				c.SetPinned(!c.pinned)
				return 0
			}
		case wmLButtonDbl:
			// 캡션 버튼을 빠르게 두 번 누르면 두 번째도 그 버튼을 누른 것으로 본다.
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			var rc win32.Rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			switch clipButtonAt(x, y, rc.Width(), c.metrics) {
			case clipBtnClose:
				procDestroyWindow.Call(hwnd)
			case clipBtnPin:
				c.SetPinned(!c.pinned)
			default:
				c.openExternalPlayer()
			}
			return 0
		case wmPaint:
			var ps paintStruct
			hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			if hdc != 0 {
				c.paint(hdc)
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			}
			return 0
		case wmClose:
			procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			clipRegMu.Lock()
			delete(clipReg, hwnd)
			clipRegMu.Unlock()
			if c.thumbDC != 0 && c.thumbOld != 0 {
				procSelectObject.Call(c.thumbDC, c.thumbOld)
			}
			if c.thumbBmp != 0 {
				procDeleteObject.Call(c.thumbBmp)
			}
			if c.thumbDC != 0 {
				procDeleteDC.Call(c.thumbDC)
			}
			if c.font != 0 {
				procDeleteObject.Call(c.font)
			}
			// 캡처 폴더로 옮기지 못한 임시 클립은 창이 열려 있는 동안만 둔다. 외부 플레이어가 파일을
			// 아직 잡고 있으면 삭제가 실패하며, 남은 파일은 다음 실행 때 지운다.
			discardClipFile(c.clip)
			if c.mgr != nil {
				c.mgr.mu.Lock()
				delete(c.mgr.clips, hwnd)
				c.mgr.mu.Unlock()
				if c.mgr.onClipsChanged != nil {
					c.mgr.onClipsChanged()
				}
			}
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func rgbColor(r, g, b uint8) uintptr {
	return uintptr(r) | (uintptr(g) << 8) | (uintptr(b) << 16)
}
