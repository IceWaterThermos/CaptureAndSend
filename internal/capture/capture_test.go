//go:build windows

package capture

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

func TestNormalizeRect(t *testing.T) {
	r := NormalizeRect(300, 200, 100, 50)
	if r.Left != 100 || r.Top != 50 || r.Right != 300 || r.Bottom != 200 {
		t.Fatalf("unexpected normalized rect: %+v", r)
	}
}

func TestCropPreservesPixelsAndVirtualOrigin(t *testing.T) {
	// 4x4 synthetic BGRA image where pixel (x,y) has B=x, G=y, R=x+y, A=255
	const w, h = 4, 4
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			pix[i+0] = byte(x)
			pix[i+1] = byte(y)
			pix[i+2] = byte(x + y)
			pix[i+3] = 255
		}
	}
	src := &Shot{
		OriginX: -1920,
		OriginY: 100,
		Width:   w,
		Height:  h,
		Pixels:  pix,
	}

	// Dragged bottom-right to top-left (reversed coords) from (3,3) to (1,2)
	cropped, err := Crop(src, win32.Rect{Left: 3, Top: 3, Right: 1, Bottom: 2})
	if err != nil {
		t.Fatalf("Crop failed: %v", err)
	}
	if cropped.Width != 2 || cropped.Height != 1 {
		t.Fatalf("expected 2x1, got %dx%d", cropped.Width, cropped.Height)
	}
	if cropped.OriginX != -1919 || cropped.OriginY != 102 {
		t.Fatalf("expected origin (-1919, 102), got (%d, %d)", cropped.OriginX, cropped.OriginY)
	}
	// First pixel corresponds to (1,2), second to (2,2)
	if cropped.Pixels[0] != 1 || cropped.Pixels[1] != 2 || cropped.Pixels[2] != 3 || cropped.Pixels[3] != 255 {
		t.Fatalf("unexpected first cropped pixel: %v", cropped.Pixels[:4])
	}
	if cropped.Pixels[4] != 2 || cropped.Pixels[5] != 2 || cropped.Pixels[6] != 4 || cropped.Pixels[7] != 255 {
		t.Fatalf("unexpected second cropped pixel: %v", cropped.Pixels[4:8])
	}
}

func TestCropOutOfBoundsClamps(t *testing.T) {
	src := &Shot{
		OriginX: 0,
		OriginY: 0,
		Width:   10,
		Height:  10,
		Pixels:  make([]byte, 10*10*4),
	}
	cropped, err := Crop(src, win32.Rect{Left: -5, Top: 5, Right: 20, Bottom: 15})
	if err != nil {
		t.Fatalf("Crop failed: %v", err)
	}
	if cropped.Width != 10 || cropped.Height != 5 {
		t.Fatalf("expected clamped 10x5, got %dx%d", cropped.Width, cropped.Height)
	}
}

func TestDimPixels(t *testing.T) {
	src := []byte{100, 200, 50, 255}
	dim := DimPixels(src, 0.5)
	if dim[0] != 50 || dim[1] != 100 || dim[2] != 25 || dim[3] != 255 {
		t.Fatalf("unexpected dimmed pixel: %v", dim)
	}
}

func TestGDIDIBSectionBitBltRoundTrip(t *testing.T) {
	srcDC, _, _ := procCreateCompatibleDC.Call(0)
	if srcDC == 0 {
		t.Fatal("CreateCompatibleDC(src) failed")
	}
	defer procDeleteDC.Call(srcDC)

	dstDC, _, _ := procCreateCompatibleDC.Call(0)
	if dstDC == 0 {
		t.Fatal("CreateCompatibleDC(dst) failed")
	}
	defer procDeleteDC.Call(dstDC)

	const w, h = 8, 6
	srcBmp, srcBits, err := createTopDownDIB(srcDC, w, h)
	if err != nil {
		t.Fatalf("createTopDownDIB(src) failed: %v", err)
	}
	defer procDeleteObject.Call(srcBmp)
	oldSrc, _, _ := procSelectObject.Call(srcDC, srcBmp)
	defer procSelectObject.Call(srcDC, oldSrc)

	dstBmp, dstBits, err := createTopDownDIB(dstDC, w, h)
	if err != nil {
		t.Fatalf("createTopDownDIB(dst) failed: %v", err)
	}
	defer procDeleteObject.Call(dstBmp)
	oldDst, _, _ := procSelectObject.Call(dstDC, dstBmp)
	defer procSelectObject.Call(dstDC, oldDst)

	srcSlice := unsafe.Slice((*byte)(srcBits), w*h*4)
	for i := 0; i < len(srcSlice); i += 4 {
		srcSlice[i+0] = 0x11
		srcSlice[i+1] = 0x22
		srcSlice[i+2] = 0x33
		srcSlice[i+3] = 0xFF
	}

	ok, _, err := procBitBlt.Call(dstDC, 0, 0, w, h, srcDC, 0, 0, srcCopy)
	if ok == 0 {
		t.Fatalf("BitBlt(mem->mem) failed: %v", err)
	}

	dstSlice := unsafe.Slice((*byte)(dstBits), w*h*4)
	if dstSlice[0] != 0x11 || dstSlice[1] != 0x22 || dstSlice[2] != 0x33 {
		t.Fatalf("unexpected blitted pixel: %v", dstSlice[:4])
	}
}

func TestCaptureVirtualScreenSmoke(t *testing.T) {
	shot, err := CaptureVirtualScreen()
	if err != nil {
		if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "Access is denied") {
			t.Skipf("interactive desktop unavailable in this session: %v", err)
		}
		t.Fatalf("CaptureVirtualScreen failed: %v", err)
	}
	if shot.Width <= 0 || shot.Height <= 0 {
		t.Fatalf("unexpected screen dimensions: %dx%d", shot.Width, shot.Height)
	}
	if len(shot.Pixels) != int(shot.Width)*int(shot.Height)*4 {
		t.Fatalf("unexpected pixel buffer len=%d for %dx%d", len(shot.Pixels), shot.Width, shot.Height)
	}
	if shot.Pixels[3] != 0xFF {
		t.Fatalf("expected opaque alpha 0xFF, got 0x%x", shot.Pixels[3])
	}
}

func TestOverlayStartCancelDoesNotLeakGDIObjects(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer CancelActive() // 중간에 실패해도 전체 화면 오버레이를 남기지 않는다

	if shot, err := CaptureVirtualScreen(); err != nil || shot == nil {
		t.Skipf("interactive desktop unavailable in this session: %v", err)
	}

	modKernel32Local := syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess := modKernel32Local.NewProc("GetCurrentProcess")
	procGetGuiResources := modUser32.NewProc("GetGuiResources")
	gdiCount := func() uintptr {
		h, _, _ := procGetCurrentProcess.Call()
		n, _, _ := procGetGuiResources.Call(h, 0) // GR_GDIOBJECTS
		return n
	}

	cycle := func() {
		cancelled := 0
		if err := Start(Options{OnCancel: func() { cancelled++ }}); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		if !IsActive() {
			t.Fatal("overlay should be active after Start")
		}
		CancelActive()
		if IsActive() {
			t.Fatal("overlay should be inactive after CancelActive")
		}
		if cancelled != 1 {
			t.Fatalf("onCancel called %d times, want 1", cancelled)
		}
	}

	cycle() // 예열: DLL 지연 로딩과 창 클래스 등록이 개체를 한 번 할당한다
	before := gdiCount()
	const rounds = 8
	for i := 0; i < rounds; i++ {
		cycle()
	}
	after := gdiCount()

	// 누수된 세션 하나는 DIB 3개, DC 3개, 글꼴 1개, 펜 2개, 브러시 1개를 쥐고 있으므로,
	// 8회 반복에서 누수가 있으면 개체가 100개를 훨씬 넘게 늘어난다.
	if after > before+4 {
		t.Fatalf("GDI objects grew from %d to %d over %d overlay cycles", before, after, rounds)
	}
}

// testLabelWidths는 GDI 없이 배치를 계산할 때 쓰는 버튼 글자 너비(대략 Segoe UI 14px 기준)다.
func testLabelWidths(dpi int32) (int32, int32) {
	return win32.ScaleDPI(70, dpi), win32.ScaleDPI(36, dpi)
}

func TestModeBarLayoutAcrossDPI(t *testing.T) {
	monitors := []win32.Rect{
		{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		{Left: 1920, Top: 200, Right: 1920 + 2560, Bottom: 200 + 1440}, // 오버레이 원점이 왼쪽 모니터인 경우
		{Left: 0, Top: 0, Right: 1280, Bottom: 720},
	}
	for _, dpi := range []int32{96, 144, 192} {
		for _, mon := range monitors {
			sw, vw := testLabelWidths(dpi)
			l := computeModeBarLayout(mon, dpi, sw, vw)
			name := fmt.Sprintf("dpi=%d mon=%+v", dpi, mon)

			if l.bar.Left < mon.Left || l.bar.Right > mon.Right || l.bar.Top < mon.Top || l.bar.Bottom > mon.Bottom {
				t.Fatalf("%s: bar %+v outside monitor", name, l.bar)
			}
			if want := mon.Top + win32.ScaleDPI(16, dpi); l.bar.Top != want {
				t.Fatalf("%s: bar top %d, want %d", name, l.bar.Top, want)
			}
			barCX := l.bar.Left + l.bar.Width()/2
			monCX := mon.Left + mon.Width()/2
			if d := barCX - monCX; d < -1 || d > 1 {
				t.Fatalf("%s: bar not centered (bar cx %d, monitor cx %d)", name, barCX, monCX)
			}

			buttons := []win32.Rect{l.screenshot, l.video, l.close}
			for i, b := range buttons {
				if b.Left < l.bar.Left || b.Right > l.bar.Right || b.Top < l.bar.Top || b.Bottom > l.bar.Bottom {
					t.Fatalf("%s: button %d %+v outside bar %+v", name, i, b, l.bar)
				}
				if b.Height() < 24 || b.Width() < 24 {
					t.Fatalf("%s: button %d too small: %dx%d", name, i, b.Width(), b.Height())
				}
				if i > 0 && buttons[i-1].Right > b.Left {
					t.Fatalf("%s: button %d overlaps previous (%+v vs %+v)", name, i, buttons[i-1], b)
				}
			}
			if l.sep.Left < l.video.Right || l.sep.Right > l.close.Left {
				t.Fatalf("%s: separator %+v not between video and close", name, l.sep)
			}

			// 각 버튼 가운데를 누르면 그 버튼, 막대 여백은 partBar, 막대 밖은 partNone이다.
			center := func(r win32.Rect) (int32, int32) { return r.Left + r.Width()/2, r.Top + r.Height()/2 }
			for want, r := range map[modeBarPart]win32.Rect{partScreenshot: l.screenshot, partVideo: l.video, partClose: l.close} {
				if got := l.hitTest(center(r)); got != want {
					t.Fatalf("%s: hitTest(center of %v) = %v", name, want, got)
				}
			}
			if got := l.hitTest(l.bar.Left+1, l.bar.Top+1); got != partBar {
				t.Fatalf("%s: hitTest(bar padding) = %v, want partBar", name, got)
			}
			if got := l.hitTest(l.bar.Left, l.bar.Bottom+1); got != partNone {
				t.Fatalf("%s: hitTest(below bar) = %v, want partNone", name, got)
			}

			hint := l.hintRect(400, 32)
			if hint.Top <= l.bar.Bottom || hint.Left+hint.Width()/2 != barCX {
				t.Fatalf("%s: hint %+v not centered below bar %+v", name, hint, l.bar)
			}
		}
	}
}

// newBarTestSession은 창과 GDI 없이 모드 막대 동작만 확인하는 세션을 만든다.
func newBarTestSession(videoAvailable bool) *overlaySession {
	const w, h = 1920, 1080
	shot := &Shot{Width: w, Height: h, Pixels: make([]byte, w*h*4)}
	sw, vw := testLabelWidths(96)
	return &overlaySession{
		shot:           shot,
		dpi:            96,
		mode:           ModeScreenshot,
		videoAvailable: videoAvailable,
		videoLimit:     15 * time.Second,
		monitor:        win32.Rect{Right: w, Bottom: h},
		layout:         computeModeBarLayout(win32.Rect{Right: w, Bottom: h}, 96, sw, vw),
	}
}

func centerOf(r win32.Rect) (int32, int32) { return r.Left + r.Width()/2, r.Top + r.Height()/2 }

func TestModeBarClickChangesModeWithoutDragging(t *testing.T) {
	s := newBarTestSession(true)

	s.onLButtonDown(centerOf(s.layout.video))
	if s.dragging {
		t.Fatal("click on Video button started a drag")
	}
	if s.mode != ModeVideo {
		t.Fatalf("mode = %v after Video click, want ModeVideo", s.mode)
	}

	s.onLButtonDown(centerOf(s.layout.screenshot))
	if s.dragging || s.mode != ModeScreenshot {
		t.Fatalf("after Screenshot click: dragging=%v mode=%v", s.dragging, s.mode)
	}

	// 막대 여백과 구분선 위의 클릭도 드래그를 시작하지 않는다.
	s.onLButtonDown(s.layout.bar.Left+1, s.layout.bar.Top+1)
	s.onLButtonDown(centerOf(s.layout.sep))
	if s.dragging || s.finished {
		t.Fatalf("click on bar background changed state: dragging=%v finished=%v", s.dragging, s.finished)
	}

	// 마우스를 올리면 hover가 바뀌고, 막대 밖으로 나가면 지워진다.
	s.onMouseMove(centerOf(s.layout.video))
	if s.hover != partVideo {
		t.Fatalf("hover = %v, want partVideo", s.hover)
	}
	s.onMouseMove(10, 1000)
	if s.hover != partNone {
		t.Fatalf("hover = %v after leaving bar, want partNone", s.hover)
	}

	// 막대 밖의 클릭은 드래그를 시작하고, 드래그 중에는 막대를 무시한다.
	s.onLButtonDown(100, 500)
	if !s.dragging {
		t.Fatal("click outside the bar did not start a drag")
	}
	if c := s.cursorFor(centerOf(s.layout.video)); c != s.crossCursorAt(centerOf(s.layout.video)) || c == s.cursorArrow {
		t.Fatal("cursor over bar while dragging should stay the cross cursor")
	}
}

func TestModeBarVideoUnavailableIgnoresClick(t *testing.T) {
	s := newBarTestSession(false)
	s.onLButtonDown(centerOf(s.layout.video))
	if s.mode != ModeScreenshot || s.dragging || s.finished {
		t.Fatalf("disabled Video click changed state: mode=%v dragging=%v finished=%v", s.mode, s.dragging, s.finished)
	}
	s.onMouseMove(centerOf(s.layout.video))
	if s.hover != partNone {
		t.Fatalf("disabled Video button got hover %v", s.hover)
	}
}

func TestModeBarCloseCancels(t *testing.T) {
	s := newBarTestSession(true)
	cancelled, captured := 0, 0
	s.onCancel = func() { cancelled++ }
	s.onCaptured = func(*Shot, Mode) { captured++ }
	s.onLButtonDown(centerOf(s.layout.close))
	if cancelled != 1 || captured != 0 || !s.finished {
		t.Fatalf("close click: cancelled=%d captured=%d finished=%v", cancelled, captured, s.finished)
	}
}

func TestDragCompletionReportsSelectedMode(t *testing.T) {
	for _, mode := range []Mode{ModeScreenshot, ModeVideo} {
		s := newBarTestSession(true)
		var gotShot *Shot
		gotMode := Mode(-1)
		s.onCaptured = func(shot *Shot, m Mode) { gotShot, gotMode = shot, m }
		s.onCancel = func() { t.Fatal("unexpected cancel") }
		if mode == ModeVideo {
			s.onLButtonDown(centerOf(s.layout.video))
		}
		s.onLButtonDown(100, 300)
		s.onMouseMove(260, 400)
		s.onLButtonUp(260, 400)
		if gotShot == nil || gotShot.Width != 160 || gotShot.Height != 100 {
			t.Fatalf("mode %v: unexpected captured shot %+v", mode, gotShot)
		}
		if gotMode != mode {
			t.Fatalf("captured mode = %v, want %v", gotMode, mode)
		}
	}

	// 너무 작은 선택은 지금처럼 취소로 처리한다.
	s := newBarTestSession(true)
	cancelled := 0
	s.onCancel = func() { cancelled++ }
	s.onCaptured = func(*Shot, Mode) { t.Fatal("tiny selection should not be captured") }
	s.onLButtonDown(100, 300)
	s.onLButtonUp(102, 301)
	if cancelled != 1 {
		t.Fatalf("tiny selection: cancelled=%d, want 1", cancelled)
	}

	// Video 모드는 녹화할 수 있는 16px보다 작으면 취소한다. 스크린샷으로는 충분한 10x10도 해당한다.
	v := newBarTestSession(true)
	vCancelled := 0
	v.onCancel = func() { vCancelled++ }
	v.onCaptured = func(*Shot, Mode) { t.Fatal("selection smaller than 16px must not start a recording") }
	v.onLButtonDown(centerOf(v.layout.video))
	v.onLButtonDown(100, 300)
	v.onLButtonUp(110, 310)
	if vCancelled != 1 {
		t.Fatalf("tiny video selection: cancelled=%d, want 1", vCancelled)
	}

	shotOK := newBarTestSession(true)
	got := 0
	shotOK.onCaptured = func(*Shot, Mode) { got++ }
	shotOK.onLButtonDown(100, 300)
	shotOK.onLButtonUp(110, 310)
	if got != 1 {
		t.Fatal("a 10x10 screenshot selection must still be captured")
	}
}

func TestHintTextForMode(t *testing.T) {
	if got := hintTextFor(ModeScreenshot, 15*time.Second); got != "Drag to capture  •  Esc or Right-click to cancel" {
		t.Fatalf("screenshot hint = %q", got)
	}
	if got := hintTextFor(ModeVideo, 15*time.Second); got != "Drag to record up to 15s  •  Esc or Right-click to cancel" {
		t.Fatalf("video hint = %q", got)
	}
	if got := hintTextFor(ModeVideo, 30*time.Second); !strings.Contains(got, "up to 30s") {
		t.Fatalf("video hint does not follow VideoLimit: %q", got)
	}
}

func TestIconInfoLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(iconInfo{}) != 32 {
		t.Fatalf("ICONINFO size = %d, want 32 on 64-bit", unsafe.Sizeof(iconInfo{}))
	}
}

func TestCrossCursorPixels(t *testing.T) {
	for _, k := range []int{1, 2, 3} {
		pix, size, hot := buildCrossCursorPixels(k)
		if size != 32*k || len(pix) != size*size*4 {
			t.Fatalf("k=%d: size=%d len=%d", k, size, len(pix))
		}
		at := func(x, y int) [4]byte {
			i := (y*size + x) * 4
			return [4]byte{pix[i], pix[i+1], pix[i+2], pix[i+3]}
		}
		green := [4]byte{0x14, 0xFF, 0x39, 0xFF}
		if got := at(hot, hot); got != green {
			t.Fatalf("k=%d: hotspot pixel %v, want green %v", k, got, green)
		}
		// 가운데 점 바로 바깥은 외곽선, 그다음 칸은 투명한 틈, 그다음은 팔의 외곽선이다.
		if got := at(hot+k, hot); got[3] != crossOutlineAlpha || got[0]|got[1]|got[2] != 0 {
			t.Fatalf("k=%d: dot outline pixel %v", k, got)
		}
		if got := at(hot+2*k, hot); got[3] != 0 {
			t.Fatalf("k=%d: gap pixel should be transparent, got %v", k, got)
		}
		if got := at(hot+4*k, hot); got != green {
			t.Fatalf("k=%d: arm start pixel %v, want green", k, got)
		}
		if got := at(hot, hot-14*k); got != green {
			t.Fatalf("k=%d: top arm end pixel %v, want green", k, got)
		}
		if got := at(hot+k, hot+8*k); got[3] != crossOutlineAlpha {
			t.Fatalf("k=%d: vertical arm outline pixel %v", k, got)
		}
		if got := at(2*k, 2*k); got[3] != 0 {
			t.Fatalf("k=%d: corner should be transparent, got %v", k, got)
		}
	}
	if crossCursorScale(96) != 1 || crossCursorScale(120) != 1 || crossCursorScale(144) != 2 || crossCursorScale(192) != 2 || crossCursorScale(288) != 3 {
		t.Fatal("unexpected cursor scale for DPI")
	}
}

func TestGreenCrossCursorIsCached(t *testing.T) {
	a := greenCrossCursor(1)
	if a == 0 {
		t.Fatal("greenCrossCursor(1) returned 0")
	}
	if b := greenCrossCursor(1); b != a {
		t.Fatalf("second request returned a different handle: 0x%x vs 0x%x", b, a)
	}
	c := greenCrossCursor(2)
	if c == 0 || c == a {
		t.Fatalf("greenCrossCursor(2) = 0x%x (k=1 handle 0x%x)", c, a)
	}
}

// TestDumpModeBarPNG는 CAPTUREAGENT_DUMP_DIR가 있을 때만 모드 막대와 커서를 PNG로 저장한다.
// 전체 화면 창을 띄우지 않고 합성한 화면으로 백버퍼만 그린다.
func TestDumpModeBarPNG(t *testing.T) {
	dir := os.Getenv("CAPTUREAGENT_DUMP_DIR")
	if dir == "" {
		t.Skip("CAPTUREAGENT_DUMP_DIR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	type scene struct {
		name           string
		dpi            int32
		mode           Mode
		videoAvailable bool
		hover          modeBarPart
	}
	scenes := []scene{
		{"modebar_96_screenshot", 96, ModeScreenshot, true, partNone},
		{"modebar_96_video_hover_close", 96, ModeVideo, true, partClose},
		{"modebar_96_screenshot_hover_video", 96, ModeScreenshot, true, partVideo},
		{"modebar_96_video_unavailable", 96, ModeScreenshot, false, partNone},
		{"modebar_96_video_unavailable_hover", 96, ModeScreenshot, false, partVideo},
		{"modebar_144_screenshot", 144, ModeScreenshot, true, partNone},
		{"modebar_192_video", 192, ModeVideo, true, partNone},
	}
	for _, sc := range scenes {
		w := win32.ScaleDPI(760, sc.dpi)
		h := win32.ScaleDPI(150, sc.dpi)
		s := &overlaySession{
			shot:           syntheticDesktop(w, h),
			dpi:            sc.dpi,
			mode:           sc.mode,
			videoAvailable: sc.videoAvailable,
			videoLimit:     15 * time.Second,
			hover:          sc.hover,
			tipPart:        sc.hover,
			monitor:        win32.Rect{Right: w, Bottom: h},
		}
		if !sc.videoAvailable && s.hover == partVideo {
			s.hover = partNone
		}
		if err := s.initGDI(); err != nil {
			s.cleanupGDI()
			t.Fatalf("%s: initGDI: %v", sc.name, err)
		}
		s.layoutModeBar()
		s.render()
		procGdiFlush.Call()
		pix := unsafe.Slice((*byte)(s.backBits), int(w)*int(h)*4)
		writeBGRAPNG(t, filepath.Join(dir, sc.name+".png"), pix, int(w), int(h), 1)
		s.cleanupGDI()
	}

	// 커서: 흰 배경과 검은 배경 위에 얹어 8배(k=2는 4배)로 키운다.
	for _, k := range []int{1, 2} {
		cur, size, _ := buildCrossCursorPixels(k)
		cw, ch := size*2, size
		out := make([]byte, cw*ch*4)
		for y := 0; y < ch; y++ {
			for x := 0; x < cw; x++ {
				bg := byte(0xFF)
				if x >= size {
					bg = 0x10
				}
				src := cur[(y*size+x%size)*4:]
				a := float64(src[3]) / 255
				i := (y*cw + x) * 4
				for c := 0; c < 3; c++ {
					out[i+c] = byte(float64(src[c])*a + float64(bg)*(1-a) + 0.5)
				}
				out[i+3] = 0xFF
			}
		}
		zoom := 8 / k
		writeBGRAPNG(t, filepath.Join(dir, fmt.Sprintf("cursor_k%d_x%d.png", k, zoom)), out, cw, ch, zoom)
	}
}

// syntheticDesktop은 밝은 창과 어두운 창이 섞인 가짜 화면을 만든다.
func syntheticDesktop(w, h int32) *Shot {
	pix := make([]byte, int(w)*int(h)*4)
	for y := int32(0); y < h; y++ {
		for x := int32(0); x < w; x++ {
			i := (int(y)*int(w) + int(x)) * 4
			var r, g, b byte = 0xF8, 0xFA, 0xFC
			if x > w/2 {
				r, g, b = 0x1E, 0x29, 0x3B
			}
			if (y/12)%4 == 1 && x%(w/2) > 40 && x%(w/2) < w/2-60 {
				r, g, b = r/2+0x40, g/2+0x40, b/2+0x60
			}
			pix[i], pix[i+1], pix[i+2], pix[i+3] = b, g, r, 0xFF
		}
	}
	return &Shot{Width: w, Height: h, Pixels: pix}
}

func writeBGRAPNG(t *testing.T, path string, pix []byte, w, h, zoom int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w*zoom, h*zoom))
	for y := 0; y < h*zoom; y++ {
		for x := 0; x < w*zoom; x++ {
			i := ((y/zoom)*w + x/zoom) * 4
			img.SetNRGBA(x, y, color.NRGBA{R: pix[i+2], G: pix[i+1], B: pix[i], A: 0xFF})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", path)
}

// 막대 버튼 위에서는 안내 알약이 버튼 이름과 단축키를 보여 주고, 사용할 수 없는 Video는 이유를 글자로 알린다.
func TestModeBarHintNamesHoveredButton(t *testing.T) {
	s := newBarTestSession(false)
	cases := []struct {
		r    win32.Rect
		want string
	}{
		{s.layout.screenshot, "Screenshot mode  (S)"},
		{s.layout.video, "Video is unavailable while a recording is running"},
		{s.layout.close, "Cancel  (Esc)"},
	}
	for _, c := range cases {
		s.onMouseMove(centerOf(c.r))
		if got := hintTextForPart(s.tipPart, s.mode, s.videoLimit, s.videoAvailable); got != c.want {
			t.Fatalf("hint over %+v = %q, want %q", c.r, got, c.want)
		}
	}
	if s.hover == partVideo {
		t.Fatal("disabled Video must not get the hover highlight")
	}
	s.onMouseMove(10, 1000)
	if got := hintTextForPart(s.tipPart, s.mode, s.videoLimit, s.videoAvailable); got != hintScreenshot {
		t.Fatalf("hint away from the bar = %q", got)
	}

	on := newBarTestSession(true)
	on.onMouseMove(centerOf(on.layout.video))
	if got := hintTextForPart(on.tipPart, on.mode, on.videoLimit, on.videoAvailable); got != "Video mode  (V)" {
		t.Fatalf("hint over enabled Video = %q", got)
	}
}

// S와 V 키로 모드를 바꾼다. 사용할 수 없는 Video는 키로도 고를 수 없고, 드래그 중에는 모드를 바꾸지 않는다.
func TestModeBarKeyboardSwitchesMode(t *testing.T) {
	s := newBarTestSession(true)
	if !s.onKeyDown(vkV) || s.mode != ModeVideo {
		t.Fatalf("V: mode = %v", s.mode)
	}
	if !s.onKeyDown(vkS) || s.mode != ModeScreenshot {
		t.Fatalf("S: mode = %v", s.mode)
	}
	if s.onKeyDown(0x41) {
		t.Fatal("other keys must fall through to the default handler")
	}

	off := newBarTestSession(false)
	off.onKeyDown(vkV)
	if off.mode != ModeScreenshot {
		t.Fatal("V must not pick an unavailable Video mode")
	}

	s.dragging = true
	s.onKeyDown(vkV)
	if s.mode != ModeScreenshot {
		t.Fatal("mode must not change while dragging")
	}
}

// 오버레이는 입력기를 떼어 둔다. 그래야 한글 입력 상태에서도 S·V 키가 VK_PROCESSKEY로 바뀌지 않는다.
func TestOverlayDetachesInputMethod(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := Start(Options{}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer CancelActive()
	overlayMu.Lock()
	s := activeOverlay
	overlayMu.Unlock()
	if s == nil || s.hwnd == 0 {
		t.Fatal("overlay window must exist after Start")
	}
	procImmGetContext := modImm32.NewProc("ImmGetContext")
	if procImmGetContext.Find() != nil {
		t.Skip("imm32.dll is not available")
	}
	if himc, _, _ := procImmGetContext.Call(s.hwnd); himc != 0 {
		modImm32.NewProc("ImmReleaseContext").Call(s.hwnd, himc)
		t.Fatal("overlay window must not have an input method context")
	}
}

// 오버레이는 모드 막대가 놓일 모니터의 DPI를 쓰고, 커서는 마우스가 있는 모니터의 DPI에 맞춘다.
func TestOverlayUsesMonitorDPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := Start(Options{}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer CancelActive()
	overlayMu.Lock()
	s := activeOverlay
	overlayMu.Unlock()
	if s == nil {
		t.Fatal("overlay must be active after Start")
	}
	cx := s.shot.OriginX + (s.monitor.Left+s.monitor.Right)/2
	cy := s.shot.OriginY + (s.monitor.Top+s.monitor.Bottom)/2
	want := win32.MonitorDPIAt(cx, cy)
	if want <= 0 {
		t.Skip("monitor DPI is not available on this system")
	}
	if s.dpi != want {
		t.Fatalf("overlay DPI = %d, want the mode bar monitor's DPI %d", s.dpi, want)
	}
	if got := s.crossCursorAt(cx-s.shot.OriginX, cy-s.shot.OriginY); got != greenCrossCursor(crossCursorScale(want)) {
		t.Fatalf("cross cursor 0x%x does not match the monitor DPI %d", got, want)
	}
}

// Alt+F4(WM_CLOSE, SC_CLOSE)나 외부의 DestroyWindow로 닫혀도 호출한 쪽은 OnCancel을 정확히 한 번 받는다.
// 앱은 이 알림으로 화면 캡처에서 빼 둔 창을 되돌린다.
func TestOverlayCloseRequestReportsCancel(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSendMessageW := modUser32.NewProc("SendMessageW")
	const wmSysCommand, scClose = 0x0112, 0xF060
	closers := []struct {
		name  string
		close func(hwnd uintptr)
	}{
		{"WM_CLOSE", func(h uintptr) { procSendMessageW.Call(h, wmClose, 0, 0) }},
		{"SC_CLOSE", func(h uintptr) { procSendMessageW.Call(h, wmSysCommand, scClose, 0) }},
		{"DestroyWindow", func(h uintptr) { procDestroyWindow.Call(h) }},
	}
	for _, c := range closers {
		cancelled, captured := 0, 0
		if err := Start(Options{
			OnCancel:   func() { cancelled++ },
			OnCaptured: func(*Shot, Mode) { captured++ },
		}); err != nil {
			t.Fatalf("%s: Start failed: %v", c.name, err)
		}
		overlayMu.Lock()
		s := activeOverlay
		overlayMu.Unlock()
		if s == nil || s.hwnd == 0 {
			t.Fatalf("%s: overlay window must exist", c.name)
		}
		c.close(s.hwnd)
		if IsActive() {
			CancelActive()
			t.Fatalf("%s: overlay must be closed", c.name)
		}
		if cancelled != 1 || captured != 0 {
			t.Fatalf("%s: OnCancel=%d OnCaptured=%d, want 1 and 0", c.name, cancelled, captured)
		}
	}
}
