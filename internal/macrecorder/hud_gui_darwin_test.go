//go:build darwin && guitest

package macrecorder

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

const (
	hudBarClass   = "MRHUDPanel"
	hudFrameClass = "MRHUDFrameWindow"
)

var (
	hudRedColor = color.RGBA{239, 68, 68, 255}
	hudBgColor  = color.RGBA{24, 24, 27, 255}
	hudStopRGB  = color.RGBA{225, 29, 72, 255}
)

// hudStopCenter는 막대 안에서 Stop 단추의 가운데다.
func hudStopCenter() (x, y float64) {
	r := hudStopRect()
	return r.X + r.W/2, r.Y + r.H/2
}

// openTestHUD는 멈춤 막대를 연다. region은 주 화면의 쓸 수 있는 영역을 받아 녹화 영역을 돌려준다. stops는 onStop이 불린
// 횟수이고 메인 스레드에서만 읽고 쓴다.
func openTestHUD(t *testing.T, region func(work rect) rect) (h *hud, r rect, stops *int) {
	t.Helper()
	stops = new(int)
	var err error
	macguitest.OnMain(func() {
		r = region(visibleFrameFor(rect{X: 0, Y: 0, W: 10, H: 10}))
		h, err = openHUD(r, 15*time.Second, func() { *stops++ })
	})
	if err != nil {
		t.Fatalf("openHUD(%+v): %v", r, err)
	}
	t.Cleanup(func() { macguitest.OnMain(h.close) })
	return h, r, stops
}

func hudMiddleRegion(work rect) rect {
	return rect{X: work.X + 200, Y: work.Y + 200, W: 320, H: 200}
}

func hudOnlyWindow(t *testing.T, class string) macguitest.Window {
	t.Helper()
	ws := macguitest.VisibleWindows(class)
	if len(ws) != 1 {
		t.Fatalf("%d visible %s windows, want 1", len(ws), class)
	}
	return ws[0]
}

func hudQuartz(w macguitest.Window) rect {
	q := macguitest.QuartzRect(w.Frame)
	return rect{X: q.X, Y: q.Y, W: q.W, H: q.H}
}

func hudSnapshot(t *testing.T, num int, name string) *image.RGBA {
	t.Helper()
	img, err := macguitest.Snapshot(num, false)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, name, img)
	return img
}

// hudNear는 색 관리로 값이 조금 달라지는 것을 허용해 두 색을 비교한다.
func hudNear(a, b color.RGBA) bool {
	d := func(x, y uint8) bool { return max(x, y)-min(x, y) <= 6 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

func hudReadStops(stops *int) int {
	n := 0
	macguitest.OnMain(func() { n = *stops })
	return n
}

func TestHUDWindows(t *testing.T) {
	wasActive := macguitest.AppIsActive()
	_, region, _ := openTestHUD(t, hudMiddleRegion)
	bar, frame := hudOnlyWindow(t, hudBarClass), hudOnlyWindow(t, hudFrameClass)

	var wantBar rect
	macguitest.OnMain(func() { wantBar = hudBarRect(region, visibleFrameFor(region)) })
	if got := hudQuartz(bar); got != wantBar {
		t.Errorf("bar at %+v, want %+v", got, wantBar)
	}
	wantFrame := rect{region.X - 3, region.Y - 3, region.W + 6, region.H + 6}
	if got := hudQuartz(frame); got != wantFrame {
		t.Errorf("frame at %+v, want %+v", got, wantFrame)
	}
	if bar.Key || frame.Key {
		t.Error("the bar or the frame took the keyboard focus when it appeared")
	}
	if macguitest.AppIsActive() != wasActive {
		t.Error("showing the bar changed whether this app is active")
	}
	if frame.Level < gtHUDLevelStatus || bar.Level <= frame.Level {
		t.Errorf("levels: bar %d, frame %d; want bar above frame, both at or above %d", bar.Level, frame.Level, gtHUDLevelStatus)
	}

	for _, w := range []macguitest.Window{bar, frame} {
		var info gtHUDProps
		macguitest.OnMain(func() { info, _ = gtHUDWindowProps(w.Number) })
		if info.sharing != gtHUDSharingNone {
			t.Errorf("%s: sharing type %d, want none", w.Class, info.sharing)
		}
		if info.behavior&gtHUDBehaviorAlwaysShown != gtHUDBehaviorAlwaysShown {
			t.Errorf("%s: collection behavior %#x misses all spaces or full screen", w.Class, info.behavior)
		}
		if info.style&gtHUDStyleNonactivating == 0 {
			t.Errorf("%s: style mask %#x is not nonactivating", w.Class, info.style)
		}
		if isFrame := w.Class == hudFrameClass; info.ignoresMouse != isFrame || info.canBecomeKey == isFrame {
			t.Errorf("%s: ignores mouse %v, can become key %v", w.Class, info.ignoresMouse, info.canBecomeKey)
		}
	}
}

func TestHUDStopButtonDescription(t *testing.T) {
	openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	var s gtHUDStopProps
	var info gtHUDProps
	macguitest.OnMain(func() {
		s, _ = gtHUDStopInfo(bar.Number)
		info, _ = gtHUDWindowProps(bar.Number)
	})
	if s.role != "AXButton" || s.label != "Stop recording" || !s.element {
		t.Errorf("accessibility: %+v", s)
	}
	if s.toolTip != "Stop and save the recording" || !info.inactiveToolTips {
		t.Errorf("tooltip %q, shown while inactive %v", s.toolTip, info.inactiveToolTips)
	}
	if !s.firstMouse {
		t.Error("the stop button ignores the first click while the app is inactive")
	}
}

func TestHUDStopClickedOnce(t *testing.T) {
	_, _, stops := openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	x, y := hudStopCenter()

	macguitest.Mouse(bar.Number, macguitest.LeftDown, x, y, 1, 0)
	if n := hudReadStops(stops); n != 0 {
		t.Fatalf("onStop called %d times on mouse down, want on mouse up", n)
	}
	macguitest.Mouse(bar.Number, macguitest.LeftUp, x, y, 1, 0)
	if n := hudReadStops(stops); n != 1 {
		t.Fatalf("onStop called %d times after a click, want 1", n)
	}
	macguitest.Click(bar.Number, x, y, 1)
	macguitest.Key(bar.Number, macguitest.KeyEscape, "\x1b", 0)
	if n := hudReadStops(stops); n != 1 {
		t.Errorf("onStop called %d times after more clicks, want 1", n)
	}
}

func TestHUDStopReleasedOutside(t *testing.T) {
	_, _, stops := openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	x, y := hudStopCenter()
	macguitest.Drag(bar.Number, x, y, 60, y, 4)
	if n := hudReadStops(stops); n != 0 {
		t.Fatalf("onStop called %d times after releasing outside the button", n)
	}
	// 밖으로 나갔다가 돌아와서 떼면 눌린 것이다.
	macguitest.Mouse(bar.Number, macguitest.LeftDown, x, y, 1, 0)
	macguitest.Mouse(bar.Number, macguitest.LeftDragged, 60, y, 1, 0)
	macguitest.Mouse(bar.Number, macguitest.LeftDragged, x, y, 1, 0)
	macguitest.Mouse(bar.Number, macguitest.LeftUp, x, y, 1, 0)
	if n := hudReadStops(stops); n != 1 {
		t.Errorf("onStop called %d times after returning to the button, want 1", n)
	}
}

func TestHUDEmptyAreaDrags(t *testing.T) {
	_, _, stops := openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	count := func() (n int) {
		macguitest.OnMain(func() { n = gtHUDDragCount() })
		return n
	}
	before := count()
	// 시간 표시 위, 단추 왼쪽의 빈 곳, 단추 위쪽의 틈에서 끌기를 시작한다.
	for _, p := range [][2]float64{{30, 18}, {169, 18}, {200, 2}} {
		macguitest.Click(bar.Number, p[0], p[1], 1)
	}
	if n := count() - before; n != 3 {
		t.Errorf("%d drags started from the empty area, want 3", n)
	}
	x, y := hudStopCenter()
	macguitest.Mouse(bar.Number, macguitest.LeftDown, x, y, 1, 0)
	macguitest.Mouse(bar.Number, macguitest.LeftUp, 60, y, 1, 0)
	if n := count() - before; n != 3 {
		t.Error("pressing the stop button started a drag")
	}
	if n := hudReadStops(stops); n != 0 {
		t.Errorf("onStop called %d times", n)
	}
}

func TestHUDEscapeAndVoiceOverStop(t *testing.T) {
	for name, press := range map[string]func(num int){
		"escape":    func(num int) { macguitest.Key(num, macguitest.KeyEscape, "\x1b", 0) },
		"voiceover": func(num int) { macguitest.OnMain(func() { gtHUDPressStop(num) }) },
	} {
		t.Run(name, func(t *testing.T) {
			h, _, stops := openTestHUD(t, hudMiddleRegion)
			bar := hudOnlyWindow(t, hudBarClass)
			press(bar.Number)
			press(bar.Number)
			if n := hudReadStops(stops); n != 1 {
				t.Errorf("onStop called %d times, want 1", n)
			}
			macguitest.OnMain(h.close)
		})
	}
}

func TestHUDTimeAdvances(t *testing.T) {
	h, _, _ := openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	label := func() (s string) {
		macguitest.OnMain(func() { s = gtHUDLabelText(bar.Number) })
		return s
	}
	macguitest.Settle(250 * time.Millisecond)
	if got := label(); got != "● REC  0.0s / 15s" {
		t.Errorf("label before the first frame = %q", got)
	}
	idle := hudSnapshot(t, bar.Number, "before-start")

	macguitest.OnMain(func() { h.start(time.Now().Add(-3200 * time.Millisecond)) })
	first := label()
	macguitest.Settle(400 * time.Millisecond)
	second := label()
	if first == second || first == "● REC  0.0s / 15s" {
		t.Errorf("label did not advance: %q then %q", first, second)
	}
	running := hudSnapshot(t, bar.Number, "running")
	if string(idle.Pix) == string(running.Pix) {
		t.Error("the drawn time did not change")
	}

	macguitest.OnMain(func() { h.start(time.Now().Add(-time.Minute)) })
	if got := label(); got != "● REC  15.0s / 15s" {
		t.Errorf("label after the limit = %q", got)
	}
	hudSnapshot(t, bar.Number, "limit")
}

func TestHUDBarLooks(t *testing.T) {
	openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	normal := hudSnapshot(t, bar.Number, "normal")
	macguitest.OnMain(func() {
		macguitest.SavePNG(t, "normal-2x", gtHUDRenderAt(bar.Number, hudWidth, hudHeight, 2))
	})
	sc := float64(normal.Bounds().Dx()) / hudWidth
	at := func(img *image.RGBA, x, y float64) color.RGBA { return img.RGBAAt(int(x*sc), int(y*sc)) }

	for _, c := range []struct {
		name string
		x, y float64
		want color.RGBA
	}{
		{"top line", 125, 0.5, hudRedColor},
		{"top line bottom edge", 125, 1.5, hudRedColor},
		{"below the top line", 125, 2.5, hudBgColor},
		{"above the bottom line", 125, 33.5, hudBgColor},
		{"bottom line", 125, 34.5, hudRedColor},
		{"bottom line edge", 125, 35.5, hudRedColor},
		{"left of the button", 171.5, 18, hudBgColor},
		{"button left edge", 172.5, 18, hudStopRGB},
		{"button right edge", 243.5, 18, hudStopRGB},
		{"right of the button", 244.5, 18, hudBgColor},
		{"above the button", 208, 4.5, hudBgColor},
		{"button top edge", 208, 5.5, hudStopRGB},
		{"button bottom edge", 208, 30.5, hudStopRGB},
		{"below the button", 208, 31.5, hudBgColor},
	} {
		if got := at(normal, c.x, c.y); !hudNear(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}

	macguitest.OnMain(func() { gtHUDHoverStop(bar.Number, true) })
	hovered := hudSnapshot(t, bar.Number, "hovered")
	x, y := hudStopCenter()
	macguitest.Mouse(bar.Number, macguitest.LeftDown, x, y, 1, 0)
	pressed := hudSnapshot(t, bar.Number, "pressed")
	macguitest.Mouse(bar.Number, macguitest.LeftDragged, 60, y, 1, 0)
	macguitest.OnMain(func() { gtHUDHoverStop(bar.Number, false) })
	outside := hudSnapshot(t, bar.Number, "pressed-outside")
	macguitest.Mouse(bar.Number, macguitest.LeftUp, 60, y, 1, 0)

	n, o, p := at(normal, 173, 6), at(hovered, 173, 6), at(pressed, 173, 6)
	if hudNear(n, o) || hudNear(o, p) || hudNear(n, p) {
		t.Errorf("button colors are not distinct: normal %v, hovered %v, pressed %v", n, o, p)
	}
	if got := at(outside, 173, 6); !hudNear(got, n) {
		t.Errorf("button held outside = %v, want the normal color %v", got, n)
	}
}

func TestHUDCloseTwice(t *testing.T) {
	h, _, stops := openTestHUD(t, hudMiddleRegion)
	bar := hudOnlyWindow(t, hudBarClass)
	macguitest.OnMain(func() {
		h.close()
		h.close()
		h.start(time.Now())
		// 닫은 뒤 늦게 온 Stop은 무시한다. macOS는 닫은 창에 보낸 이벤트를 뷰로 보내지 않으므로 처리 함수를 직접 부른다.
		gtHUDLateStop(h)
	})
	x, y := hudStopCenter()
	macguitest.Click(bar.Number, x, y, 1)
	macguitest.Settle(250 * time.Millisecond)
	if n := hudReadStops(stops); n != 0 {
		t.Errorf("onStop called %d times after close", n)
	}
	noHUDWindows(t)
}

// Stop을 누르는 이벤트 안에서 바로 닫아도 된다.
func TestHUDCloseInsideStop(t *testing.T) {
	var h *hud
	var err error
	n := 0
	macguitest.OnMain(func() {
		h, err = openHUD(hudMiddleRegion(visibleFrameFor(rect{W: 10, H: 10})), 15*time.Second, func() {
			n++
			h.close()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	x, y := hudStopCenter()
	macguitest.Click(hudOnlyWindow(t, hudBarClass).Number, x, y, 1)
	macguitest.Settle(200 * time.Millisecond)
	if n := hudReadStops(&n); n != 1 {
		t.Errorf("onStop called %d times, want 1", n)
	}
	noHUDWindows(t)
}

func noHUDWindows(t *testing.T) {
	t.Helper()
	for _, class := range []string{hudBarClass, hudFrameClass} {
		if ws := macguitest.VisibleWindows(class); len(ws) != 0 {
			t.Errorf("%d %s windows are still visible", len(ws), class)
		}
	}
	hudRegMu.Lock()
	defer hudRegMu.Unlock()
	if len(hudReg) != 0 {
		t.Errorf("%d bars are still registered", len(hudReg))
	}
}

func TestHUDOpenFailureClosesEverything(t *testing.T) {
	var failed, invalid error
	macguitest.OnMain(func() {
		gtHUDSetFailFrame(true)
		defer gtHUDSetFailFrame(false)
		_, failed = openHUD(rect{X: 200, Y: 200, W: 100, H: 100}, time.Second, nil)
		_, invalid = openHUD(rect{X: 200, Y: 200}, time.Second, nil)
	})
	if failed == nil {
		t.Error("openHUD must fail when the frame cannot be created")
	}
	if invalid == nil {
		t.Error("openHUD must reject an empty region")
	}
	noHUDWindows(t)
}

// checkRecFrame은 테두리 그림에서 변마다 색과 두께를 확인한다. region과 창 자리는 Quartz 전역 좌표다.
func checkRecFrame(t *testing.T, region rect, name string) {
	t.Helper()
	win := hudOnlyWindow(t, hudFrameClass)
	wr := hudQuartz(win)
	var outer, inner rect
	var retina *image.RGBA
	macguitest.OnMain(func() {
		outer, inner, _ = recFrameRects(region, recFrameWidth, pointOnScreen)
		retina = gtHUDRenderAt(win.Number, wr.W, wr.H, 2)
	})
	t.Logf("%s: region %+v, window %+v, outer %+v, inner %+v", name, region, wr, outer, inner)
	if retina == nil {
		t.Fatalf("%s: cannot draw the frame at 2x", name)
	}
	macguitest.SavePNG(t, name+"-2x", retina)
	checkRecFramePixels(t, name+" at 2x", retina, wr, outer, inner)
	// 반 포인트는 1배율 화면의 픽셀에 맞지 않으므로 2배율에서만 본다.
	if img := hudSnapshot(t, win.Number, name); region == recFrameWindowRect(region) {
		checkRecFramePixels(t, name, img, wr, outer, inner)
	}
}

func checkRecFramePixels(t *testing.T, name string, img *image.RGBA, wr, outer, inner rect) {
	t.Helper()
	sc := float64(img.Bounds().Dx()) / wr.W
	bad := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px, py := wr.X+(float64(x)+0.5)/sc, wr.Y+(float64(y)+0.5)/sc
			want := color.RGBA{}
			if outer.contains(px, py) && !inner.contains(px, py) {
				want = hudRedColor
			}
			if got := img.RGBAAt(x, y); !hudNear(got, want) {
				if bad == 0 {
					t.Errorf("%s: pixel (%d, %d) at (%g, %g) = %v, want %v", name, x, y, px, py, got, want)
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d wrong pixels", name, bad)
	}
}

func TestRecFramePixels(t *testing.T) {
	screen := macguitest.QuartzRect(macguitest.Screens()[0].Frame)
	for _, c := range []struct {
		name   string
		region rect
	}{
		{"middle", rect{300, 300, 240, 160}},
		{"top-left", rect{screen.X, screen.Y, 240, 160}},
		{"bottom-right", rect{screen.X + screen.W - 240, screen.Y + screen.H - 160, 240, 160}},
		{"whole-screen", rect{screen.X, screen.Y, screen.W, screen.H}},
		// 레티나 화면의 영역은 반 포인트 자리에 놓일 수 있다.
		{"half-points", rect{300.5, 300.5, 240.5, 160}},
	} {
		h, r, _ := openTestHUD(t, func(rect) rect { return c.region })
		checkRecFrame(t, r, c.name)
		macguitest.OnMain(h.close)
	}
}

func TestRecFrameLetsClicksThrough(t *testing.T) {
	_, region, _ := openTestHUD(t, hudMiddleRegion)
	bar, frame := hudOnlyWindow(t, hudBarClass), hudOnlyWindow(t, hudFrameClass)
	macguitest.Settle(200 * time.Millisecond)
	b := hudQuartz(bar)
	// 화면이 잠겨 있으면 잠금 화면의 창이 맨 위에서 클릭을 받는다. 막대가 클릭을 받는 창으로 나올 때까지 위쪽 창을 건너뛴
	// 뒤, 같은 높이에서 테두리 자리를 본다.
	above, onBar, onLine, inMiddle := 0, 0, 0, 0
	macguitest.OnMain(func() {
		for range 20 {
			onBar = gtHUDHit(b.X+20, b.Y+18, above)
			if onBar == bar.Number || onBar == 0 {
				break
			}
			above = onBar
		}
		onLine = gtHUDHit(region.X-1.5, region.Y+region.H/2, above)
		inMiddle = gtHUDHit(region.X+region.W/2, region.Y+region.H/2, above)
	})
	t.Logf("below window %d: hit at the bar %d (bar is %d), at the frame line %d, in the middle %d (frame is %d)",
		above, onBar, bar.Number, onLine, inMiddle, frame.Number)
	if onBar != bar.Number {
		t.Error("the bar does not take clicks")
	}
	if onLine == frame.Number || inMiddle == frame.Number {
		t.Error("the frame window takes clicks")
	}
}
