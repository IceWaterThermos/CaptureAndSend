//go:build windows

package capture

import (
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	minCapturePixels = 4
	// 녹화는 짝수로 내린 크기가 16px 이상이어야 한다(recorder.StartRegion). 그보다 작은 선택은
	// 오류 알림 대신 스크린샷의 작은 선택처럼 취소로 처리한다.
	minVideoPixels = 16

	wsPopup   = 0x80000000
	wsVisible = 0x10000000

	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080

	csHRedraw = 0x0002
	csVRedraw = 0x0001

	idcCross = 32515
	idcArrow = 32512

	hwndTopmost   = ^uintptr(0)
	swpShowWindow = 0x0040

	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmPaint       = 0x000F
	wmEraseBkgnd  = 0x0014
	wmSetCursor   = 0x0020
	wmKeyDown     = 0x0100
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204

	vkEscape = 0x1B
	vkS      = 0x53
	vkV      = 0x56

	psSolid     = 0
	nullBrush   = 5
	transparent = 1

	dtSingleLine = 0x00000020
	dtCenter     = 0x00000001
	dtVCenter    = 0x00000004
	dtCalcRect   = 0x00000400
	dtNoPrefix   = 0x00000800

	fwSemiBold         = 600
	defaultCharset     = 1
	outDefaultPrecis   = 0
	clipDefaultPrecis  = 0
	clearTypeQuality   = 5
	defaultPitch       = 0
	logPixelsY         = 90
	smCXScreen         = 0
	smCYScreen         = 1

	// wdaExcludeFromCapture는 창을 화면 캡처 API에서 숨긴다(Windows 10 2004 이상).
	// 그래서 오버레이가 화면 녹화에 찍히지 않는다.
	wdaExcludeFromCapture = 0x00000011
)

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

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modImm32    = syscall.NewLazyDLL("imm32.dll")

	procImmAssociateContext = modImm32.NewProc("ImmAssociateContext")

	procGetModuleHandleW    = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow       = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	procLoadCursorW         = modUser32.NewProc("LoadCursorW")
	procSetCursor           = modUser32.NewProc("SetCursor")
	procSetWindowPos        = modUser32.NewProc("SetWindowPos")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procSetFocus            = modUser32.NewProc("SetFocus")
	procSetCapture          = modUser32.NewProc("SetCapture")
	procReleaseCapture      = modUser32.NewProc("ReleaseCapture")
	procInvalidateRect      = modUser32.NewProc("InvalidateRect")
	procUpdateWindow        = modUser32.NewProc("UpdateWindow")
	procBeginPaint          = modUser32.NewProc("BeginPaint")
	procEndPaint            = modUser32.NewProc("EndPaint")
	procFillRect            = modUser32.NewProc("FillRect")
	procDrawTextW           = modUser32.NewProc("DrawTextW")

	procSetWindowDisplayAffinity = modUser32.NewProc("SetWindowDisplayAffinity")

	procCreatePen        = modGdi32.NewProc("CreatePen")
	procCreateSolidBrush = modGdi32.NewProc("CreateSolidBrush")
	procGetStockObject   = modGdi32.NewProc("GetStockObject")
	procRectangle        = modGdi32.NewProc("Rectangle")
	procRoundRect        = modGdi32.NewProc("RoundRect")
	procCreateFontW      = modGdi32.NewProc("CreateFontW")
	procSetBkMode        = modGdi32.NewProc("SetBkMode")
	procSetTextColor     = modGdi32.NewProc("SetTextColor")
	procGetDeviceCaps    = modGdi32.NewProc("GetDeviceCaps")
)

var (
	overlayClassOnce sync.Once
	overlayClassErr  error
	overlayClassName = "MultiCaptureScreenShotOverlayClass"

	overlayMu     sync.Mutex
	activeOverlay *overlaySession
)

type overlaySession struct {
	hwnd uintptr
	shot *Shot

	fullDC, fullBmp, fullOld uintptr
	dimDC, dimBmp, dimOld    uintptr
	backDC, backBmp, backOld uintptr
	backBits                 unsafe.Pointer

	dpi         int32
	cursorCross uintptr
	cursorArrow uintptr
	badgeFont   uintptr
	penBorder   uintptr
	penOuter    uintptr
	brushBadge  uintptr
	penBadge    uintptr

	dragging bool
	startX   int32
	startY   int32
	curX     int32
	curY     int32
	finished bool

	// 모드 막대 상태. monitor와 layout은 오버레이 클라이언트 좌표다.
	mode           Mode
	videoAvailable bool
	videoLimit     time.Duration
	monitor        win32.Rect
	layout         modeBarLayout
	hover          modeBarPart
	tipPart        modeBarPart // 안내 알약에 이름을 보여 줄 막대 버튼. 사용할 수 없는 Video도 포함한다

	onCaptured func(*Shot, Mode)
	onCancel   func()
}

// Mode는 오버레이에서 고른 영역을 어떻게 처리할지 나타낸다.
type Mode int

const (
	// ModeScreenshot은 고른 영역을 정지 화면으로 잘라 낸다.
	ModeScreenshot Mode = iota
	// ModeVideo는 고른 영역을 화면 녹화 대상으로 쓴다.
	ModeVideo
)

// Options는 Start에 넘기는 오버레이 설정이다.
type Options struct {
	// InitialMode는 오버레이를 열 때 선택되어 있는 모드다.
	InitialMode Mode
	// VideoAvailable이 false면(이미 녹화 중) Video 버튼을 흐리게 그리고 누르지 못하게 한다.
	VideoAvailable bool
	// VideoLimit은 Video 모드 안내 문구에 보여 줄 최대 녹화 시간이다.
	VideoLimit time.Duration
	// OnCaptured는 드래그로 고른 영역(얼린 화면에서 잘라 낸 것)과 그때의 모드를 받는다.
	OnCaptured func(shot *Shot, mode Mode)
	// OnCancel은 Esc, 오른쪽 클릭, 닫기 버튼, 너무 작은 선택일 때 불린다.
	OnCancel func()
}

// IsActive reports whether a snipping capture overlay is currently open.
func IsActive() bool {
	overlayMu.Lock()
	defer overlayMu.Unlock()
	return activeOverlay != nil
}

// CancelActive cancels any active capture overlay session.
func CancelActive() {
	overlayMu.Lock()
	s := activeOverlay
	overlayMu.Unlock()
	if s != nil {
		s.cancel()
	}
}

// Start freezes the entire virtual screen and displays a Snipping-Tool-style drag selector.
// Must be called on the Win32 UI thread.
func Start(opts Options) error {
	overlayMu.Lock()
	if activeOverlay != nil {
		overlayMu.Unlock()
		return nil
	}
	overlayMu.Unlock()

	if err := ensureOverlayClass(); err != nil {
		return err
	}

	shot, err := CaptureVirtualScreen()
	if err != nil {
		return err
	}

	mode := opts.InitialMode
	if mode == ModeVideo && !opts.VideoAvailable {
		mode = ModeScreenshot
	}
	mon := monitorRectAtCursor()
	s := &overlaySession{
		shot:           shot,
		mode:           mode,
		videoAvailable: opts.VideoAvailable,
		videoLimit:     opts.VideoLimit,
		monitor: win32.Rect{
			Left:   mon.Left - shot.OriginX,
			Top:    mon.Top - shot.OriginY,
			Right:  mon.Right - shot.OriginX,
			Bottom: mon.Bottom - shot.OriginY,
		},
		onCaptured: opts.OnCaptured,
		onCancel:   opts.OnCancel,
	}
	if err := s.initGDI(); err != nil {
		s.cleanupGDI()
		return err
	}
	s.layoutModeBar()

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(overlayClassName)
	titlePtr, _ := syscall.UTF16PtrFromString("MultiCaptureScreenShot Overlay")

	overlayMu.Lock()
	activeOverlay = s
	overlayMu.Unlock()

	hwnd, _, err := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWindow,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsPopup|wsVisible,
		uintptr(int64(shot.OriginX)),
		uintptr(int64(shot.OriginY)),
		uintptr(shot.Width),
		uintptr(shot.Height),
		0, 0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		overlayMu.Lock()
		if activeOverlay == s {
			activeOverlay = nil
		}
		overlayMu.Unlock()
		s.cleanupGDI()
		return fmt.Errorf("CreateWindowExW(overlay) failed: %v", err)
	}
	s.hwnd = hwnd

	// 오버레이는 글자를 입력받지 않는다. 입력기를 떼어 두면 한글 입력 상태에서도 S·V 키가
	// VK_PROCESSKEY가 아닌 원래 키로 오고, 조합 창이 화면 위에 뜨지 않는다.
	if procImmAssociateContext.Find() == nil {
		procImmAssociateContext.Call(hwnd, 0)
	}

	// 오래된 Windows 빌드는 지원하지 않는다. 그래도 오버레이는 동작하며, 캡처에 찍힐 뿐이다.
	if procSetWindowDisplayAffinity.Find() == nil {
		procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture)
	}

	procSetWindowPos.Call(
		hwnd,
		hwndTopmost,
		uintptr(int64(shot.OriginX)),
		uintptr(int64(shot.OriginY)),
		uintptr(shot.Width),
		uintptr(shot.Height),
		swpShowWindow,
	)
	procSetForegroundWindow.Call(hwnd)
	procSetFocus.Call(hwnd)
	// 마우스를 움직이기 전에도 오버레이 커서가 보이게 한다.
	if cur := s.cursorAtScreen(); cur != 0 {
		procSetCursor.Call(cur)
	}
	procInvalidateRect.Call(hwnd, 0, 0)
	procUpdateWindow.Call(hwnd)
	return nil
}

func ensureOverlayClass() error {
	overlayClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		clsPtr, _ := syscall.UTF16PtrFromString(overlayClassName)
		cross, _, _ := procLoadCursorW.Call(0, idcCross)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         csHRedraw | csVRedraw,
			lpfnWndProc:   syscall.NewCallback(overlayWndProc),
			hInstance:     hInstance,
			hCursor:       cross,
			lpszClassName: clsPtr,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			overlayClassErr = fmt.Errorf("RegisterClassExW(overlay) failed: %v", err)
		}
	})
	return overlayClassErr
}

func (s *overlaySession) initGDI() error {
	screenDC, _, err := procGetDC.Call(0)
	if screenDC == 0 {
		return fmt.Errorf("GetDC failed: %v", err)
	}
	defer procReleaseDC.Call(0, screenDC)

	w, h := s.shot.Width, s.shot.Height

	// Original screenshot DC/bitmap
	s.fullDC, _, _ = procCreateCompatibleDC.Call(screenDC)
	var fullBits unsafe.Pointer
	s.fullBmp, fullBits, err = createTopDownDIB(s.fullDC, w, h)
	if err != nil {
		return err
	}
	copy(unsafe.Slice((*byte)(fullBits), len(s.shot.Pixels)), s.shot.Pixels)
	s.fullOld, _, _ = procSelectObject.Call(s.fullDC, s.fullBmp)

	// Dimmed background DC/bitmap
	dimmed := DimPixels(s.shot.Pixels, 0.50)
	s.dimDC, _, _ = procCreateCompatibleDC.Call(screenDC)
	var dimBits unsafe.Pointer
	s.dimBmp, dimBits, err = createTopDownDIB(s.dimDC, w, h)
	if err != nil {
		return err
	}
	copy(unsafe.Slice((*byte)(dimBits), len(dimmed)), dimmed)
	s.dimOld, _, _ = procSelectObject.Call(s.dimDC, s.dimBmp)

	// Offscreen double-buffer DC/bitmap
	s.backDC, _, _ = procCreateCompatibleDC.Call(screenDC)
	s.backBmp, s.backBits, err = createTopDownDIB(s.backDC, w, h)
	if err != nil {
		return err
	}
	s.backOld, _, _ = procSelectObject.Call(s.backDC, s.backBmp)

	// dpi를 미리 정해 두지 않았으면 모드 막대가 놓일 모니터(시작할 때 마우스가 있던 모니터)의 DPI를 쓴다.
	// 그래서 배율이 다른 보조 모니터에서도 막대와 글자가 그 모니터에 맞는 크기로 나온다. 알 수 없으면
	// 시스템 DPI를 쓴다(테스트는 DPI를 정해 두고 부른다).
	dpi := s.dpi
	if dpi <= 0 {
		dpi = win32.MonitorDPIAt(
			s.shot.OriginX+(s.monitor.Left+s.monitor.Right)/2,
			s.shot.OriginY+(s.monitor.Top+s.monitor.Bottom)/2,
		)
		if dpi <= 0 {
			dpi = 96
			if v, _, _ := procGetDeviceCaps.Call(screenDC, logPixelsY); v >= 96 {
				dpi = int32(v)
			}
		}
		s.dpi = dpi
	}

	// 형광 초록 십자 커서는 캐시된 공유 핸들이므로 세션이 지우지 않는다. 만들지 못하면 IDC_CROSS를 쓴다.
	s.cursorCross = greenCrossCursor(crossCursorScale(dpi))
	if s.cursorCross == 0 {
		s.cursorCross, _, _ = procLoadCursorW.Call(0, idcCross)
	}
	s.cursorArrow, _, _ = procLoadCursorW.Call(0, idcArrow)

	fontFace, _ := syscall.UTF16PtrFromString("Segoe UI")
	fontHeight := -win32.ScaleDPI(14, dpi)
	s.badgeFont, _, _ = procCreateFontW.Call(
		uintptr(fontHeight), // height
		0, 0, 0,
		fwSemiBold,
		0, 0, 0,
		defaultCharset,
		outDefaultPrecis,
		clipDefaultPrecis,
		clearTypeQuality,
		defaultPitch,
		uintptr(unsafe.Pointer(fontFace)),
	)

	// COLORREF is 0x00BBGGRR
	s.penBorder, _, _ = procCreatePen.Call(psSolid, 2, rgbColor(56, 189, 248))  // Sky blue #38BDF8
	s.penOuter, _, _ = procCreatePen.Call(psSolid, 1, rgbColor(15, 23, 42))     // Dark contrast #0F172A
	s.brushBadge, _, _ = procCreateSolidBrush.Call(rgbColor(15, 23, 42))        // Slate 900
	s.penBadge, _, _ = procCreatePen.Call(psSolid, 1, rgbColor(51, 65, 85))     // Slate 700
	return nil
}

func (s *overlaySession) cleanupGDI() {
	deleteSelected := func(dc, bmp, old uintptr) {
		if dc != 0 && old != 0 {
			procSelectObject.Call(dc, old)
		}
		if bmp != 0 {
			procDeleteObject.Call(bmp)
		}
		if dc != 0 {
			procDeleteDC.Call(dc)
		}
	}
	deleteSelected(s.fullDC, s.fullBmp, s.fullOld)
	deleteSelected(s.dimDC, s.dimBmp, s.dimOld)
	deleteSelected(s.backDC, s.backBmp, s.backOld)
	s.fullDC, s.fullBmp, s.fullOld = 0, 0, 0
	s.dimDC, s.dimBmp, s.dimOld = 0, 0, 0
	s.backDC, s.backBmp, s.backOld = 0, 0, 0
	s.backBits = nil

	for _, obj := range []*uintptr{&s.badgeFont, &s.penBorder, &s.penOuter, &s.brushBadge, &s.penBadge} {
		if *obj != 0 {
			procDeleteObject.Call(*obj)
			*obj = 0
		}
	}
}

func (s *overlaySession) cancel() {
	if s.finished {
		return
	}
	s.finished = true
	if s.dragging {
		s.dragging = false
		procReleaseCapture.Call()
	}
	hwnd := s.hwnd
	cb := s.onCancel
	s.close(hwnd)
	if cb != nil {
		cb()
	}
}

func (s *overlaySession) complete(sel win32.Rect) {
	if s.finished {
		return
	}
	s.finished = true
	s.dragging = false
	procReleaseCapture.Call()

	sel = NormalizeRect(sel.Left, sel.Top, sel.Right, sel.Bottom)
	minPixels := int32(minCapturePixels)
	if s.mode == ModeVideo {
		minPixels = minVideoPixels
	}
	var cropped *Shot
	if sel.Width() >= minPixels && sel.Height() >= minPixels {
		if c, err := Crop(s.shot, sel); err == nil {
			cropped = c
		}
	}

	hwnd := s.hwnd
	onCaptured := s.onCaptured
	onCancel := s.onCancel
	mode := s.mode
	s.close(hwnd)

	if cropped != nil {
		if onCaptured != nil {
			onCaptured(cropped, mode)
		}
	} else if onCancel != nil {
		onCancel()
	}
}

// close는 세션을 떼어 내고 창을 없앤 뒤, GDI 개체를 모두 정확히 한 번씩 해제한다.
// detachActive 뒤에는 창 프로시저가 세션을 보지 못하므로, 이 경로에서는 WM_DESTROY가
// 개체를 직접 해제할 수 없다. cleanupGDI가 핸들마다 0으로 되돌려 두므로
// WM_DESTROY의 호출과 이 호출을 함께 써도 안전하다.
func (s *overlaySession) close(hwnd uintptr) {
	s.detachActive()
	if hwnd != 0 {
		procDestroyWindow.Call(hwnd)
	}
	s.cleanupGDI()
}

func (s *overlaySession) detachActive() {
	overlayMu.Lock()
	if activeOverlay == s {
		activeOverlay = nil
	}
	overlayMu.Unlock()
}

func (s *overlaySession) paint(hdc uintptr) {
	w, h := s.shot.Width, s.shot.Height
	s.render()
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), s.backDC, 0, 0, srcCopy)
}

// render는 오버레이 한 장면을 백버퍼(backDC)에 그린다.
func (s *overlaySession) render() {
	w, h := s.shot.Width, s.shot.Height

	// 1. Fill backbuffer with dimmed screenshot
	procBitBlt.Call(s.backDC, 0, 0, uintptr(w), uintptr(h), s.dimDC, 0, 0, srcCopy)

	if s.dragging {
		r := NormalizeRect(s.startX, s.startY, s.curX, s.curY)
		rw, rh := r.Width(), r.Height()
		if rw > 0 && rh > 0 {
			// 2. Restore original bright pixels inside selection
			procBitBlt.Call(
				s.backDC,
				uintptr(r.Left), uintptr(r.Top),
				uintptr(rw), uintptr(rh),
				s.fullDC,
				uintptr(r.Left), uintptr(r.Top),
				srcCopy,
			)

			// 3. Draw crisp dual-contrast selection rectangle
			nullBr, _, _ := procGetStockObject.Call(nullBrush)
			oldBr, _, _ := procSelectObject.Call(s.backDC, nullBr)

			oldPen, _, _ := procSelectObject.Call(s.backDC, s.penOuter)
			procRectangle.Call(
				s.backDC,
				uintptr(r.Left-2), uintptr(r.Top-2),
				uintptr(r.Right+2), uintptr(r.Bottom+2),
			)
			procSelectObject.Call(s.backDC, s.penBorder)
			procRectangle.Call(
				s.backDC,
				uintptr(r.Left), uintptr(r.Top),
				uintptr(r.Right), uintptr(r.Bottom),
			)
			procSelectObject.Call(s.backDC, oldPen)
			procSelectObject.Call(s.backDC, oldBr)

			// 4. Draw floating dimension badge (W x H)
			s.drawBadge(s.backDC, fmt.Sprintf("%d × %d", rw, rh), r)
		}
	} else {
		// 드래그하지 않을 때만 마우스가 있던 모니터 위쪽 가운데에 모드 막대와 안내 알약을 그린다.
		s.drawModeBar()
		s.drawHint()
	}
}

// redraw는 창이 있을 때만 다시 그린다. 창 없이 세션 메서드를 부르는 테스트에서
// InvalidateRect(NULL)이 모든 창을 무효화하지 않게 한다.
func (s *overlaySession) redraw() {
	if s.hwnd == 0 {
		return
	}
	procInvalidateRect.Call(s.hwnd, 0, 0)
	procUpdateWindow.Call(s.hwnd)
}

// onLButtonDown은 모드 막대 위의 클릭이면 버튼 동작만 하고, 막대 밖이면 드래그를 시작한다.
func (s *overlaySession) onLButtonDown(x, y int32) {
	if s.finished || s.dragging {
		return
	}
	switch s.layout.hitTest(x, y) {
	case partNone:
		s.dragging = true
		s.hover = partNone
		s.tipPart = partNone
		s.startX, s.startY = x, y
		s.curX, s.curY = x, y
		if s.hwnd != 0 {
			procSetCapture.Call(s.hwnd)
		}
		s.redraw()
	case partScreenshot:
		s.setMode(ModeScreenshot)
	case partVideo:
		if s.videoAvailable {
			s.setMode(ModeVideo)
		}
	case partClose:
		s.cancel()
	}
}

func (s *overlaySession) onMouseMove(x, y int32) {
	if s.dragging {
		if x != s.curX || y != s.curY {
			s.curX, s.curY = x, y
			s.redraw()
		}
		return
	}
	tip := s.layout.hitTest(x, y)
	if tip == partBar {
		tip = partNone
	}
	hover := tip
	if hover == partVideo && !s.videoAvailable {
		hover = partNone
	}
	if hover != s.hover || tip != s.tipPart {
		s.hover = hover
		s.tipPart = tip
		s.redraw()
	}
}

// onKeyDown은 모드 막대를 키보드로 다룬다. S는 Screenshot, V는 Video를 고르고 Esc는 취소한다.
// 처리한 키면 true를 돌려준다.
func (s *overlaySession) onKeyDown(vk uintptr) bool {
	switch vk {
	case vkEscape:
		s.cancel()
		return true
	case vkS:
		if !s.dragging {
			s.setMode(ModeScreenshot)
		}
		return true
	case vkV:
		if !s.dragging && s.videoAvailable {
			s.setMode(ModeVideo)
		}
		return true
	}
	return false
}

func (s *overlaySession) onLButtonUp(x, y int32) {
	if !s.dragging {
		return
	}
	s.curX, s.curY = x, y
	s.complete(win32.Rect{Left: s.startX, Top: s.startY, Right: x, Bottom: y})
}

func (s *overlaySession) setMode(m Mode) {
	if s.mode == m {
		return
	}
	s.mode = m
	s.redraw()
}

// cursorFor는 클라이언트 좌표 (x, y)에서 쓸 커서를 고른다. 모드 막대 위에서는 화살표를 쓴다.
func (s *overlaySession) cursorFor(x, y int32) uintptr {
	if !s.dragging && s.cursorArrow != 0 && s.layout.hitTest(x, y) != partNone {
		return s.cursorArrow
	}
	return s.crossCursorAt(x, y)
}

// crossCursorAt은 클라이언트 좌표 (x, y)가 있는 모니터의 DPI에 맞는 크기의 초록 십자 커서를 돌려준다.
// 직접 만든 커서는 Windows가 모니터마다 키워 주지 않으므로, 배율이 다른 모니터로 옮기면 커서를 바꾼다.
// 모니터 DPI를 알 수 없으면 세션을 시작할 때 고른 커서를 쓴다.
func (s *overlaySession) crossCursorAt(x, y int32) uintptr {
	if s.shot != nil {
		if dpi := win32.MonitorDPIAt(x+s.shot.OriginX, y+s.shot.OriginY); dpi > 0 {
			if h := greenCrossCursor(crossCursorScale(dpi)); h != 0 {
				return h
			}
		}
	}
	return s.cursorCross
}

// cursorAtScreen은 지금 마우스 위치에서 쓸 커서를 고른다. 오버레이 창은 가상 화면 원점에 놓이므로
// 화면 좌표에서 원점을 빼면 클라이언트 좌표가 된다.
func (s *overlaySession) cursorAtScreen() uintptr {
	var pt point
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return s.cursorCross
	}
	return s.cursorFor(pt.X-s.shot.OriginX, pt.Y-s.shot.OriginY)
}

func (s *overlaySession) drawBadge(dc uintptr, text string, sel win32.Rect) {
	tw, th := s.measureText(dc, text)
	badgeW := tw + 22
	if badgeW < 84 {
		badgeW = 84
	}
	badgeH := th + 10
	if badgeH < 26 {
		badgeH = 26
	}
	bx := sel.Left
	by := sel.Top - badgeH - 8
	if by < 8 {
		by = sel.Bottom + 8
	}
	if by+badgeH > s.shot.Height-8 {
		by = sel.Top + 8
	}
	if bx+badgeW > s.shot.Width-8 {
		bx = s.shot.Width - badgeW - 8
	}
	if bx < 8 {
		bx = 8
	}
	s.drawPill(dc, text, bx, by, badgeW, badgeH)
}

func (s *overlaySession) measureText(dc uintptr, text string) (int32, int32) {
	utf16Text, _ := syscall.UTF16FromString(text)
	if len(utf16Text) <= 1 {
		return 0, 0
	}
	oldFont, _, _ := procSelectObject.Call(dc, s.badgeFont)
	var rc win32.Rect
	procDrawTextW.Call(
		dc,
		uintptr(unsafe.Pointer(&utf16Text[0])),
		uintptr(len(utf16Text)-1),
		uintptr(unsafe.Pointer(&rc)),
		dtSingleLine|dtCalcRect|dtNoPrefix,
	)
	procSelectObject.Call(dc, oldFont)
	return rc.Width(), rc.Height()
}

func (s *overlaySession) drawPill(dc uintptr, text string, x, y, w, h int32) {
	oldBr, _, _ := procSelectObject.Call(dc, s.brushBadge)
	oldPen, _, _ := procSelectObject.Call(dc, s.penBadge)
	procRoundRect.Call(dc, uintptr(x), uintptr(y), uintptr(x+w), uintptr(y+h), 10, 10)
	procSelectObject.Call(dc, oldPen)
	procSelectObject.Call(dc, oldBr)

	oldFont, _, _ := procSelectObject.Call(dc, s.badgeFont)
	procSetBkMode.Call(dc, transparent)
	procSetTextColor.Call(dc, rgbColor(241, 245, 249))

	rc := win32.Rect{Left: x, Top: y, Right: x + w, Bottom: y + h}
	utf16Text, _ := syscall.UTF16FromString(text)
	if len(utf16Text) > 1 {
		procDrawTextW.Call(
			dc,
			uintptr(unsafe.Pointer(&utf16Text[0])),
			uintptr(len(utf16Text)-1),
			uintptr(unsafe.Pointer(&rc)),
			dtSingleLine|dtCenter|dtVCenter|dtNoPrefix,
		)
	}
	procSelectObject.Call(dc, oldFont)
}

func overlayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	overlayMu.Lock()
	s := activeOverlay
	overlayMu.Unlock()

	if s != nil && (s.hwnd == 0 || s.hwnd == hwnd) {
		switch msg {
		case wmEraseBkgnd:
			return 1

		case wmSetCursor:
			if cur := s.cursorAtScreen(); cur != 0 {
				procSetCursor.Call(cur)
				return 1
			}

		case wmPaint:
			var ps paintStruct
			hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			if hdc != 0 {
				s.paint(hdc)
				procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			}
			return 0

		case wmLButtonDown:
			x, y := unpackPoint(lParam)
			s.onLButtonDown(x, y)
			return 0

		case wmMouseMove:
			x, y := unpackPoint(lParam)
			s.onMouseMove(x, y)
			return 0

		case wmLButtonUp:
			x, y := unpackPoint(lParam)
			s.onLButtonUp(x, y)
			return 0

		case wmRButtonDown:
			s.cancel()
			return 0

		case wmKeyDown:
			if s.onKeyDown(wParam) {
				return 0
			}

		case wmClose:
			// Alt+F4 같은 닫기 요청도 취소로 처리해, 호출한 쪽이 반드시 OnCancel을 받게 한다.
			s.cancel()
			return 0

		case wmDestroy:
			// cancel·complete를 거치지 않고 파괴되면(다른 코드가 DestroyWindow를 부른 경우) 취소로 알린다.
			// 호출한 쪽은 OnCaptured나 OnCancel 중 하나를 꼭 한 번 받아야 잡아 둔 상태를 풀 수 있다.
			// CreateWindowExW 도중에 실패해 파괴되는 경우(s.hwnd가 아직 0)는 Start가 오류로 알리므로 부르지 않는다.
			notify := !s.finished && s.hwnd != 0
			s.finished = true
			s.detachActive()
			s.cleanupGDI()
			if notify && s.onCancel != nil {
				s.onCancel()
			}
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func unpackPoint(lParam uintptr) (int32, int32) {
	x := int32(int16(lParam & 0xFFFF))
	y := int32(int16((lParam >> 16) & 0xFFFF))
	return x, y
}

func rgbColor(r, g, b uint8) uintptr {
	return uintptr(r) | (uintptr(g) << 8) | (uintptr(b) << 16)
}
