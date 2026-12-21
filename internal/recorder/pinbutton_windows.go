//go:build windows

package recorder

import (
	"math"
	"syscall"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/glyph"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 클립 카드 캡션의 고정 버튼과 버튼 툴팁을 다룬다. 압정 모양과 색은 캡처 창의 고정 버튼과 같다.

const (
	clipBtnPin   = 1
	clipBtnPlay  = 2
	clipBtnClose = 3

	clipTipPin   = "Pin always on top"
	clipTipUnpin = "Unpin window"
	clipTipPlay  = "Play in the default video player"
	clipTipClose = "Close and delete this clip"
	// clipTipCloseKept는 파일을 캡처 폴더에 보관한 클립의 닫기 버튼 문구다. 닫아도 파일은 남는다.
	clipTipCloseKept = "Close this card (the clip file is kept)"

	hwndTopmost   = ^uintptr(0) // (HWND)-1
	hwndNoTopmost = ^uintptr(1) // (HWND)-2
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002

	ttsAlwaysTip       = 0x01
	ttsNoPrefix        = 0x02
	ttfSubclass        = 0x0010
	ttmAddToolW        = 0x0400 + 50
	ttmNewToolRectW    = 0x0400 + 52
	ttmUpdateTipText   = 0x0400 + 57
	iccBarClasses      = 0x00000004 // 툴팁 컨트롤 클래스를 포함한다
	iccStandardClasses = 0x00004000
)

var (
	// 캡션 바탕(#18181B)과 압정 색. 캡처 창 고정 버튼과 같은 값이다.
	clipCaptionBg  = [3]byte{24, 24, 27}
	clipPinPillBg  = [3]byte{37, 99, 235}   // #2563EB
	clipPinOnColor = [3]byte{255, 255, 255} // 고정됨
	clipPinOff     = [3]byte{148, 163, 184} // #94A3B8

	modComctl32            = syscall.NewLazyDLL("comctl32.dll")
	procInitCommonControls = modComctl32.NewProc("InitCommonControlsEx")
	procSendMessageW       = modUser32.NewProc("SendMessageW")
	procIsIconic           = modUser32.NewProc("IsIconic")
)

// clipButtonRect는 클라이언트 너비 cw에서 캡션 버튼 하나의 자리를 돌려준다. 오른쪽부터 닫기, 재생, 고정이다.
func clipButtonRect(btn int, cw int32, m clipMetrics) win32.Rect {
	right := cw - int32(clipBtnClose-btn)*m.btnW
	return win32.Rect{Left: right - m.btnW, Top: 0, Right: right, Bottom: m.capH}
}

// clipButtonAt는 클라이언트 좌표의 캡션 버튼을 돌려준다. 버튼 밖이면 0이다.
func clipButtonAt(x, y, cw int32, m clipMetrics) int {
	if y < 0 || y >= m.capH {
		return 0
	}
	for _, b := range []int{clipBtnPin, clipBtnPlay, clipBtnClose} {
		r := clipButtonRect(b, cw, m)
		if x >= r.Left && x < r.Right {
			return b
		}
	}
	return 0
}

// clipPinTooltip은 고정 상태에 맞는 고정 버튼 툴팁 문구다.
func clipPinTooltip(pinned bool) string {
	if pinned {
		return clipTipUnpin
	}
	return clipTipPin
}

// buildPinButtonPixels는 w×h 고정 버튼을 위에서 아래 순서의 BGRA로 그린다. 고정되면 파란 알약 위에
// 똑바로 선 흰 채운 압정을, 아니면 캡션 바탕 위에 45도 기운 회색 윤곽선 압정을 그린다. scale은 DPI/96이다.
func buildPinButtonPixels(w, h int, scale float64, pinned bool) []byte {
	pix := make([]byte, w*h*4)
	for i := 0; i < w*h; i++ {
		pix[i*4+0] = clipCaptionBg[2]
		pix[i*4+1] = clipCaptionBg[1]
		pix[i*4+2] = clipCaptionBg[0]
		pix[i*4+3] = 0xFF
	}
	blend := func(x, y int, c [3]byte, a float64) {
		if x < 0 || y < 0 || x >= w || y >= h || a <= 0 {
			return
		}
		i := (y*w + x) * 4
		pix[i+0] = byte(float64(pix[i+0])*(1-a) + float64(c[2])*a + 0.5)
		pix[i+1] = byte(float64(pix[i+1])*(1-a) + float64(c[1])*a + 0.5)
		pix[i+2] = byte(float64(pix[i+2])*(1-a) + float64(c[0])*a + 0.5)
	}
	const sub = 4
	coverage := func(inside func(px, py float64) bool, x, y int) float64 {
		hits := 0
		for sy := 0; sy < sub; sy++ {
			for sx := 0; sx < sub; sx++ {
				if inside(float64(x)+(float64(sx)+0.5)/sub, float64(y)+(float64(sy)+0.5)/sub) {
					hits++
				}
			}
		}
		return float64(hits) / (sub * sub)
	}

	if pinned {
		// 캡처 창과 같은 둥근 알약: 버튼 안쪽 여백 4px, 반지름 6px(96 DPI 기준)
		pad := 4 * scale
		r := 6 * scale
		x0, y0, x1, y1 := pad, pad, float64(w)-pad, float64(h)-pad
		inPill := func(px, py float64) bool {
			if px < x0 || px > x1 || py < y0 || py > y1 {
				return false
			}
			cx := math.Max(x0+r, math.Min(px, x1-r))
			cy := math.Max(y0+r, math.Min(py, y1-r))
			dx, dy := px-cx, py-cy
			return dx*dx+dy*dy <= r*r
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				blend(x, y, clipPinPillBg, coverage(inPill, x, y))
			}
		}
	}

	// 고정되면 똑바로 선 채운 압정, 아니면 45도 기운 윤곽선 압정이다. 모양은 캡처 창과 같다(glyph 패키지).
	g, stroke := glyph.PushpinMetrics(scale)
	angle := math.Pi / 4
	col := clipPinOff
	if pinned {
		angle = 0
		col = clipPinOnColor
	}
	cosA, sinA := math.Cos(-angle), math.Sin(-angle)
	cx, cy := float64(w)/2, float64(h)/2
	inPin := func(px, py float64) bool {
		dx, dy := px-cx, py-cy
		return glyph.InsidePushpin(dx*cosA-dy*sinA, dx*sinA+dy*cosA, g, stroke, pinned)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			blend(x, y, col, coverage(inPin, x, y))
		}
	}
	return pix
}

// drawPinButton은 고정 버튼을 hdc의 rc 자리에 그린다.
func (c *clipWindow) drawPinButton(hdc uintptr, rc win32.Rect) {
	w, h := int(rc.Width()), int(rc.Height())
	if w <= 0 || h <= 0 {
		return
	}
	pix := buildPinButtonPixels(w, h, float64(c.dpi)/96, c.pinned)
	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)
	bmi := bitmapInfoHeader{
		biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:    int32(w),
		biHeight:   -int32(h),
		biPlanes:   1,
		biBitCount: 32,
	}
	var bits unsafe.Pointer
	hbm, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		return
	}
	defer procDeleteObject.Call(hbm)
	copy(unsafe.Slice((*byte)(bits), len(pix)), pix)
	old, _, _ := procSelectObject.Call(memDC, hbm)
	procBitBlt.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(w), uintptr(h), memDC, 0, 0, srcCopy)
	procSelectObject.Call(memDC, old)
}

// SetPinned는 클립 카드를 항상 위에 고정하거나 푼다. 고정하면 다른 항상 위 창보다 앞으로 올린다.
func (c *clipWindow) SetPinned(pinned bool) {
	c.pinned = pinned
	insertAfter := hwndNoTopmost
	if pinned {
		insertAfter = hwndTopmost
	}
	procSetWindowPos.Call(c.hwnd, insertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	c.updateTooltips()
	procInvalidateRect.Call(c.hwnd, 0, 0)
	if c.mgr != nil {
		c.mgr.notifyPinChanged()
	}
}

// SetOnPinChanged는 클립 카드의 고정 상태가 바뀔 때 UI 스레드에서 부를 함수를 정한다.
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

// UnpinAll은 고정된 클립 카드를 모두 풀고 푼 카드 수를 돌려준다. UI 스레드에서 실행해야 한다.
func (m *Manager) UnpinAll() int {
	m.mu.Lock()
	list := make([]*clipWindow, 0, len(m.clips))
	for _, cw := range m.clips {
		list = append(list, cw)
	}
	m.mu.Unlock()
	n := 0
	for _, cw := range list {
		if cw.pinned {
			cw.SetPinned(false)
			n++
		}
	}
	return n
}

// PinCounts는 열린 클립 카드 가운데 고정된 수와 전체 수를 돌려준다.
func (m *Manager) PinCounts() (pinned, total int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, cw := range m.clips {
		total++
		if cw.pinned {
			pinned++
		}
	}
	return pinned, total
}

// PinAll은 열린 영상 클립 카드를 번호순으로 모두 항상 위에 고정해 앞으로 가져오고, 고정한 카드 수를 돌려준다.
// 최소화된 카드는 활성 창을 바꾸지 않고 되살린다. UI 스레드에서 실행해야 한다.
func (m *Manager) PinAll() int {
	m.mu.Lock()
	list := make([]*clipWindow, 0, len(m.clips))
	for _, cw := range m.clips {
		list = append(list, cw)
	}
	m.mu.Unlock()
	sortClipWindows(list)
	for _, cw := range list {
		if iconic, _, _ := procIsIconic.Call(cw.hwnd); iconic != 0 {
			procShowWindow.Call(cw.hwnd, swShowNoAct)
		}
		// 이미 고정된 카드도 HWND_TOPMOST로 다시 올려 다른 항상 위 창보다 앞에 둔다.
		cw.SetPinned(true)
	}
	return len(list)
}

// IsPinned는 hwnd의 클립 카드가 항상 위에 고정되어 있는지 알려 준다. 테스트와 진단용이다.
func (m *Manager) IsPinned(hwnd uintptr) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	cw := m.clips[hwnd]
	return cw != nil && cw.pinned
}

// ClipWindows는 열린 클립 카드의 창 핸들을 번호순으로 돌려준다.
func (m *Manager) ClipWindows() []uintptr {
	m.mu.Lock()
	list := make([]*clipWindow, 0, len(m.clips))
	for _, cw := range m.clips {
		list = append(list, cw)
	}
	m.mu.Unlock()
	sortClipWindows(list)
	out := make([]uintptr, len(list))
	for i, cw := range list {
		out[i] = cw.hwnd
	}
	return out
}

func sortClipWindows(list []*clipWindow) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && clipBefore(list[j].clip, list[j-1].clip); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func clipBefore(a, b *Clip) bool {
	if a.ID != b.ID {
		return a.ID < b.ID
	}
	return a.CapturedAt.Before(b.CapturedAt)
}

// toolInfoW은 TTTOOLINFOW에서 comctl32 v6 전용 lpReserved를 뺀 크기다. 매니페스트가 없어
// comctl32 v5가 로드되어도 받아들이는 크기다.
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

type initCommonControlsEx struct {
	dwSize uint32
	dwICC  uint32
}

// createTooltips는 캡션 버튼 세 개에 툴팁을 붙인다. 툴팁 컨트롤이 카드 창의 마우스 메시지를
// 스스로 받아(TTF_SUBCLASS) 버튼 위에 머무르면 문구를 띄운다. 만들지 못하면 툴팁 없이 동작한다.
func (c *clipWindow) createTooltips() {
	if procInitCommonControls.Find() == nil {
		icc := initCommonControlsEx{dwSize: uint32(unsafe.Sizeof(initCommonControlsEx{})), dwICC: iccBarClasses | iccStandardClasses}
		procInitCommonControls.Call(uintptr(unsafe.Pointer(&icc)))
	}
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("tooltips_class32")
	tt, _, _ := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow|wsExNoActivate),
		uintptr(unsafe.Pointer(cls)), 0,
		uintptr(wsPopup|ttsNoPrefix|ttsAlwaysTip),
		0, 0, 0, 0, c.hwnd, 0, hInstance, 0,
	)
	if tt == 0 {
		return
	}
	c.tooltip = tt
	var rc win32.Rect
	procGetClientRect.Call(c.hwnd, uintptr(unsafe.Pointer(&rc)))
	for _, b := range []int{clipBtnPin, clipBtnPlay, clipBtnClose} {
		text, _ := syscall.UTF16PtrFromString(c.tooltipText(b))
		ti := toolInfoW{
			cbSize:   uint32(unsafe.Sizeof(toolInfoW{})),
			uFlags:   ttfSubclass,
			hwnd:     c.hwnd,
			uId:      uintptr(b),
			rect:     clipButtonRect(b, rc.Width(), c.metrics),
			hinst:    hInstance,
			lpszText: text,
		}
		procSendMessageW.Call(tt, ttmAddToolW, 0, uintptr(unsafe.Pointer(&ti)))
	}
}

func (c *clipWindow) tooltipText(btn int) string {
	switch btn {
	case clipBtnPin:
		return clipPinTooltip(c.pinned)
	case clipBtnPlay:
		return clipTipPlay
	case clipBtnClose:
		if c.clip != nil && c.clip.Saved {
			return clipTipCloseKept
		}
		return clipTipClose
	}
	return ""
}

// updateTooltips는 버튼 자리(크기·DPI가 바뀐 뒤)와 고정 버튼 문구를 지금 상태에 맞춘다.
func (c *clipWindow) updateTooltips() {
	if c.tooltip == 0 {
		return
	}
	var rc win32.Rect
	procGetClientRect.Call(c.hwnd, uintptr(unsafe.Pointer(&rc)))
	for _, b := range []int{clipBtnPin, clipBtnPlay, clipBtnClose} {
		text, _ := syscall.UTF16PtrFromString(c.tooltipText(b))
		ti := toolInfoW{
			cbSize:   uint32(unsafe.Sizeof(toolInfoW{})),
			hwnd:     c.hwnd,
			uId:      uintptr(b),
			rect:     clipButtonRect(b, rc.Width(), c.metrics),
			lpszText: text,
		}
		procSendMessageW.Call(c.tooltip, ttmNewToolRectW, 0, uintptr(unsafe.Pointer(&ti)))
		procSendMessageW.Call(c.tooltip, ttmUpdateTipText, 0, uintptr(unsafe.Pointer(&ti)))
	}
}
