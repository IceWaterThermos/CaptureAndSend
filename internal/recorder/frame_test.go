//go:build windows

package recorder

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

func TestRecFrameRects(t *testing.T) {
	// 모니터 두 대: 왼쪽 [-1920, 0)과 오른쪽 [0, 1920), 높이는 둘 다 1080.
	onScreen := func(x, y int32) bool { return x >= -1920 && x < 1920 && y >= 0 && y < 1080 }
	const th = int32(3)
	cases := []struct {
		name       string
		region     win32.Rect
		insideOK   bool
		outer      win32.Rect
		inner      win32.Rect
		wantDrawn  bool
		onScreenFn func(x, y int32) bool
	}{
		{
			// 화면 가운데 영역은 네 변 모두 영역 바깥에 그려 녹화 화면을 가리지 않는다.
			name: "middle", region: win32.Rect{Left: 100, Top: 200, Right: 500, Bottom: 400}, insideOK: true,
			outer: win32.Rect{Left: 97, Top: 197, Right: 503, Bottom: 403}, inner: win32.Rect{Left: 100, Top: 200, Right: 500, Bottom: 400}, wantDrawn: true,
		},
		{
			// 위쪽이 화면 밖이면 위 변만 안쪽에 그린다. 왼쪽은 옆 모니터에 그린다.
			name: "top edge", region: win32.Rect{Left: 0, Top: 0, Right: 400, Bottom: 300}, insideOK: true,
			outer: win32.Rect{Left: -3, Top: 0, Right: 403, Bottom: 303}, inner: win32.Rect{Left: 0, Top: 3, Right: 400, Bottom: 300}, wantDrawn: true,
		},
		{
			// 캡처 제외를 못 쓰면 안쪽 테두리가 녹화에 찍히므로 그 변은 그리지 않는다.
			name: "top edge without exclusion", region: win32.Rect{Left: 0, Top: 0, Right: 400, Bottom: 300}, insideOK: false,
			outer: win32.Rect{Left: -3, Top: 0, Right: 403, Bottom: 303}, inner: win32.Rect{Left: 0, Top: 0, Right: 400, Bottom: 300}, wantDrawn: true,
		},
		{
			// 오른쪽 모니터 전체를 녹화하면 왼쪽 변만 옆 모니터에 그리고 나머지는 안쪽에 그린다.
			name: "whole right monitor", region: win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, insideOK: true,
			outer: win32.Rect{Left: -3, Top: 0, Right: 1920, Bottom: 1080}, inner: win32.Rect{Left: 0, Top: 3, Right: 1917, Bottom: 1077}, wantDrawn: true,
		},
		{
			// 모니터 하나 전체를 녹화하는데 캡처 제외를 못 쓰면 그릴 변이 없다.
			name: "single monitor without exclusion", region: win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, insideOK: false,
			onScreenFn: func(x, y int32) bool { return x >= 0 && x < 1920 && y >= 0 && y < 1080 },
			outer:      win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, inner: win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, wantDrawn: false,
		},
		{
			// 안쪽 테두리가 영역을 다 덮을 만큼 영역이 작으면 안쪽에는 그리지 않는다.
			name: "tiny region off screen", region: win32.Rect{Left: 0, Top: 0, Right: 5, Bottom: 5}, insideOK: true,
			onScreenFn: func(x, y int32) bool { return false },
			outer:      win32.Rect{Left: 0, Top: 0, Right: 5, Bottom: 5}, inner: win32.Rect{Left: 0, Top: 0, Right: 5, Bottom: 5}, wantDrawn: false,
		},
	}
	for _, c := range cases {
		fn := onScreen
		if c.onScreenFn != nil {
			fn = c.onScreenFn
		}
		outer, inner, ok := recFrameRects(c.region, th, fn, c.insideOK)
		if outer != c.outer || inner != c.inner || ok != c.wantDrawn {
			t.Errorf("%s: got outer=%+v inner=%+v ok=%v, want outer=%+v inner=%+v ok=%v", c.name, outer, inner, ok, c.outer, c.inner, c.wantDrawn)
		}
		// 테두리 안쪽(inner)은 언제나 녹화 영역 안에 있어 녹화 화면을 넓게 가리지 않는다.
		if inner.Left < c.region.Left || inner.Top < c.region.Top || inner.Right > c.region.Right || inner.Bottom > c.region.Bottom {
			t.Errorf("%s: inner %+v leaves the region %+v", c.name, inner, c.region)
		}
	}
	if _, _, ok := recFrameRects(win32.Rect{Left: 0, Top: 0, Right: 100, Bottom: 100}, 0, onScreen, true); ok {
		t.Error("zero thickness must not draw a frame")
	}
}

var (
	procIsWindowT                 = modUser32.NewProc("IsWindow")
	procGetWindowRectT            = modUser32.NewProc("GetWindowRect")
	procGetWindowLongPtrT         = modUser32.NewProc("GetWindowLongPtrW")
	procGetWindowDisplayAffinityT = modUser32.NewProc("GetWindowDisplayAffinity")
	procGetWindowRgnT             = modUser32.NewProc("GetWindowRgn")
	procPtInRegionT               = modGdi32.NewProc("PtInRegion")
)

func isWindow(hwnd uintptr) bool {
	ok, _, _ := procIsWindowT.Call(hwnd)
	return ok != 0
}

// expectedFrameRects는 테두리 창 frame이 실제로 캡처에서 빠졌는지에 따라 기대하는 자리를 돌려준다.
// 캡처에서 빠지지 않은 창은 영역 안쪽에 그리지 않는다.
func expectedFrameRects(frame uintptr, region win32.Rect) (outer, inner win32.Rect, excluded bool) {
	var affinity uint32
	procGetWindowDisplayAffinityT.Call(frame, uintptr(unsafe.Pointer(&affinity)))
	excluded = affinity == wdaExcludeFromCapture
	dpi := win32.MonitorDPIAt(region.Left+region.Width()/2, region.Top+region.Height()/2)
	outer, inner, _ = recFrameRects(region, win32.ScaleDPI(baseRecFrameWidth, dpi), win32.PointOnMonitor, excluded && win32.ExcludeFromCaptureSupported())
	return outer, inner, excluded
}

// checkRecFrame은 녹화 중인 테두리 창이 영역 둘레에 있고, 클릭을 아래로 보내고, 녹화 영역 가운데를
// 덮지 않는지 확인한다. 녹화에 찍히지 않는지는 TestRecFrameIsDrawnButLeftOutOfCaptures가 확인한다.
func checkRecFrame(t *testing.T, frame uintptr, region win32.Rect) {
	t.Helper()
	if frame == 0 || !isWindow(frame) {
		t.Fatalf("recording must show a frame window around the region (hwnd=0x%x)", frame)
	}
	wantOuter, wantInner, excluded := expectedFrameRects(frame, region)
	t.Logf("frame window %+v, recording area left open %+v (region %+v, excluded from capture %v)", wantOuter, wantInner, region, excluded)
	var wr win32.Rect
	procGetWindowRectT.Call(frame, uintptr(unsafe.Pointer(&wr)))
	if wr != wantOuter {
		t.Fatalf("frame window rect = %+v, want %+v", wr, wantOuter)
	}
	gwlExStyle := int32(-20)
	ex, _, _ := procGetWindowLongPtrT.Call(frame, uintptr(gwlExStyle))
	const need = wsExTopmost | wsExNoActivate | wsExLayered | wsExTransparent
	if ex&need != need {
		t.Fatalf("frame ex style = 0x%x, want topmost, no-activate and click-through bits 0x%x", ex, need)
	}
	rgn, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	defer procDeleteObject.Call(rgn)
	if kind, _, _ := procGetWindowRgnT.Call(frame, rgn); kind == 0 {
		t.Fatal("frame window has no window region, so it would cover the whole recording area")
	}
	// 창 영역 좌표는 창 왼쪽 위 기준이다.
	cx := (wantInner.Left+wantInner.Right)/2 - wr.Left
	cy := (wantInner.Top+wantInner.Bottom)/2 - wr.Top
	if in, _, _ := procPtInRegionT.Call(rgn, uintptr(cx), uintptr(cy)); in != 0 {
		t.Fatal("frame window covers the middle of the recording area")
	}
	if in, _, _ := procPtInRegionT.Call(rgn, 0, 0); in == 0 && wantOuter.Left != wantInner.Left && wantOuter.Top != wantInner.Top {
		t.Fatal("frame window region misses its own corner")
	}
}

// activeFrame은 진행 중인 녹화의 테두리 창을 돌려준다. 녹화 중이 아니면 0이다.
func activeFrame(m *Manager) uintptr {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeHUD == nil {
		return 0
	}
	return m.activeHUD.frame
}

var procDwmFlushT = modDwmapi.NewProc("DwmFlush")

// waitForDWM은 이 스레드의 창 메시지를 처리해 창을 그리게 하고, DWM이 화면을 두 번 다시 합성할 때까지 기다린다.
func waitForDWM() {
	pumpUntil(func() bool { return false }, 100*time.Millisecond)
	if procDwmFlushT.Find() == nil {
		procDwmFlushT.Call()
		procDwmFlushT.Call()
	}
}

// screenIsFrameRed는 화면 캡처(BitBlt)에서 r의 픽셀이 모두 테두리 색인지 알려 준다.
func screenIsFrameRed(t *testing.T, r win32.Rect) bool {
	t.Helper()
	w, h := r.Width(), r.Height()
	screenDC, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screenDC)
	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	defer procDeleteDC.Call(memDC)
	bmi := bitmapInfoHeader{biSize: uint32(unsafe.Sizeof(bitmapInfoHeader{})), biWidth: w, biHeight: -h, biPlanes: 1, biBitCount: 32}
	var bits unsafe.Pointer
	hbm, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		t.Fatal("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(hbm)
	old, _, _ := procSelectObject.Call(memDC, hbm)
	defer procSelectObject.Call(memDC, old)
	if ok, _, _ := procBitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), screenDC, uintptr(int64(r.Left)), uintptr(int64(r.Top)), srcCopy); ok == 0 {
		t.Fatal("BitBlt from the screen failed")
	}
	procGdiFlush.Call()
	px := unsafe.Slice((*byte)(bits), int(w)*int(h)*4)
	for i := 0; i < len(px); i += 4 {
		// 색 관리로 값이 조금 달라질 수 있어 범위로 본다. 테두리 색은 (239, 68, 68)이다.
		if px[i+2] < 200 || px[i+1] > 110 || px[i] > 110 {
			return false
		}
	}
	return true
}

// frameBands는 테두리 창 안에서 변마다 모서리를 뺀 띠를 돌려준다. 그리지 않은 변은 빠진다.
func frameBands(outer, inner win32.Rect) []win32.Rect {
	bands := []win32.Rect{
		{Left: inner.Left, Top: outer.Top, Right: inner.Right, Bottom: inner.Top},
		{Left: inner.Left, Top: inner.Bottom, Right: inner.Right, Bottom: outer.Bottom},
		{Left: outer.Left, Top: inner.Top, Right: inner.Left, Bottom: inner.Bottom},
		{Left: inner.Right, Top: inner.Top, Right: outer.Right, Bottom: inner.Bottom},
	}
	var out []win32.Rect
	for _, b := range bands {
		if b.Width() > 0 && b.Height() > 0 {
			out = append(out, b)
		}
	}
	return out
}

// 테두리는 화면에 빨갛게 그려지지만 화면 캡처(녹화가 쓰는 BitBlt)에는 찍히지 않는다. 화면 가장자리라
// 영역 안쪽에 그린 변도 마찬가지다. 캡처 제외를 잠시 풀어 테두리가 실제로 그려졌는지도 확인한다.
func TestRecFrameIsDrawnButLeftOutOfCaptures(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !win32.ExcludeFromCaptureSupported() {
		t.Skip("capture exclusion needs Windows 10 2004 or later")
	}

	// 소유 창(HUD 대신)은 보이지 않게 만든다.
	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("STATIC")
	owner, _, err := procCreateWindowExW.Call(wsExToolWindow, uintptr(unsafe.Pointer(cls)), 0, wsPopup, 0, 0, 10, 10, 0, 0, hInst, 0)
	if owner == 0 {
		t.Fatalf("CreateWindowExW(owner): %v", err)
	}
	defer procDestroyWindow.Call(owner)

	// 주 모니터 왼쪽 위에 붙은 영역이다. 위·왼쪽 변은 (옆에 모니터가 없으면) 영역 안쪽에 그린다.
	region := win32.Rect{Left: 0, Top: 0, Right: 240, Bottom: 160}
	frame, err := openRecFrame(owner, region)
	if err != nil || frame == 0 {
		t.Fatalf("openRecFrame: hwnd=0x%x err=%v", frame, err)
	}
	outer, inner, excluded := expectedFrameRects(frame, region)
	if !excluded {
		t.Skip("this session can't exclude windows from capture")
	}
	bands := frameBands(outer, inner)
	t.Logf("frame %+v, open area %+v, bands %+v", outer, inner, bands)
	if len(bands) == 0 {
		t.Fatal("the frame must draw at least one side")
	}

	if ok, _, _ := procSetWindowDisplayAff.Call(frame, 0); ok == 0 {
		t.Skip("this session can't change the display affinity")
	}
	waitForDWM()
	for _, b := range bands {
		if !screenIsFrameRed(t, b) {
			t.Fatalf("with capture exclusion off, the frame side %+v must be red on screen", b)
		}
	}

	procSetWindowDisplayAff.Call(frame, wdaExcludeFromCapture)
	waitForDWM()
	for _, b := range bands {
		if screenIsFrameRed(t, b) {
			t.Fatalf("the frame side %+v appears in a screen capture", b)
		}
	}

	procDestroyWindow.Call(owner)
	if isWindow(frame) {
		t.Fatal("the frame must close with its owner")
	}
}
