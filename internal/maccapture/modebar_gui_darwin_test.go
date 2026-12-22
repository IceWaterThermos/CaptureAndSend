//go:build darwin && guitest

package maccapture

import (
	"image"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 모드 막대의 화면 테스트다. 도우미는 overlay_gui_darwin_test.go에 있다.

const (
	keyS = 1
	keyV = 9
)

// videoOptions는 Video를 고를 수 있는 설정이다.
func (r *callbackLog) videoOptions(mode Mode) Options {
	o := r.options()
	o.InitialMode, o.VideoAvailable, o.VideoLimit = mode, true, 15*time.Second
	return o
}

func layoutOf(screen int) modeBarLayout {
	var l modeBarLayout
	macguitest.OnMain(func() { l = gtLayout(screen) })
	return l
}

func movePointer(screen int, x, y float64) (arrow bool) {
	macguitest.OnMain(func() { arrow = gtPointer(screen, x, y) })
	return arrow
}

func center(r rectF) (x, y float64) { return r.X + r.W/2, r.Y + r.H/2 }

func clickOn(t *testing.T, win macguitest.Window, r rectF) {
	t.Helper()
	x, y := center(r)
	if !macguitest.Click(win.Number, x, y, 1) {
		t.Fatal("click failed")
	}
}

func snapshot(t *testing.T, win macguitest.Window, name string) *image.RGBA {
	t.Helper()
	img, err := macguitest.Snapshot(win.Number, false)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, name, img)
	// 막대가 있는 위쪽 가운데만 따로 저장해 눈으로 보기 쉽게 한다.
	b := img.Bounds()
	macguitest.SavePNG(t, name+"-bar", img.SubImage(image.Rect(b.Dx()/2-b.Dx()/6, 0, b.Dx()/2+b.Dx()/6, b.Dy()/7)))
	return img
}

// wantColor는 뷰 좌표 (x, y)의 색이 rgb에 가까운지 본다.
func wantColor(t *testing.T, img *image.RGBA, scale, x, y float64, rgb uint32, what string) {
	t.Helper()
	c := img.RGBAAt(int(x*scale), int(y*scale))
	if absDiff(c.R, uint8(rgb>>16)) > 3 || absDiff(c.G, uint8(rgb>>8)) > 3 || absDiff(c.B, uint8(rgb)) > 3 {
		t.Errorf("%s: color at (%v, %v) = %v, want about #%06X", what, x, y, c, rgb)
	}
}

// buttonEdge는 단추 안에서 아이콘과 글자가 없는 점이다.
func buttonEdge(r rectF) (x, y float64) { return r.X + 5, r.Y + r.H/2 }

// wantMode는 세션의 모드와 모든 화면의 막대가 함께 want를 보이는지 확인한다.
func wantMode(t *testing.T, screens []macguitest.Screen, wins []macguitest.Window, want Mode, name string) {
	t.Helper()
	if got := activeMode(); got != want {
		t.Fatalf("%s: mode = %v, want %v", name, got, want)
	}
	for i, w := range wins {
		l := layoutOf(i)
		img := snapshot(t, w, name)
		on, off := l.screenshot, l.video
		if want == ModeVideo {
			on, off = off, on
		}
		x, y := buttonEdge(on)
		wantColor(t, img, screens[i].Scale, x, y, 0x2563EB, name+" selected button")
		x, y = buttonEdge(off)
		wantColor(t, img, screens[i].Scale, x, y, 0x18181B, name+" other button")
	}
}

func wantStillOpen(t *testing.T, rec *callbackLog, wins []macguitest.Window) {
	t.Helper()
	macguitest.Settle(100 * time.Millisecond)
	if n := rec.pending(); n != 0 {
		t.Fatalf("%d callbacks, want none", n)
	}
	if n := len(macguitest.VisibleWindows(overlayClass)); n != len(wins) || !IsActive() {
		t.Fatalf("%d overlay windows, active=%v; want %d windows of an open session", n, IsActive(), len(wins))
	}
}

func TestGUIModeBarClickAndKeysChangeMode(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlayWith(t, rec.videoOptions(ModeScreenshot))
	win := wins[0]
	wantMode(t, screens, wins, ModeScreenshot, "opened")
	clickOn(t, win, layoutOf(0).video)
	wantMode(t, screens, wins, ModeVideo, "clicked-video")
	clickOn(t, win, layoutOf(0).screenshot)
	wantMode(t, screens, wins, ModeScreenshot, "clicked-screenshot")

	// 한글 자판에서는 같은 키가 다른 글자를 낸다.
	macguitest.Key(win.Number, keyV, "ㅍ", 0)
	wantMode(t, screens, wins, ModeVideo, "key-v")
	macguitest.Key(win.Number, keyS, "ㄴ", 0)
	wantMode(t, screens, wins, ModeScreenshot, "key-s")

	macguitest.Key(win.Number, keyV, "v", macguitest.Command)
	macguitest.Key(win.Number, keyV, "v", macguitest.Option)
	macguitest.Key(win.Number, macguitest.KeyEscape, "\x1b", macguitest.Option)
	wantMode(t, screens, wins, ModeScreenshot, "modified-keys")
	wantStillOpen(t, rec, wins)
}

func TestGUIModeBarOpensInVideoMode(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlayWith(t, rec.videoOptions(ModeVideo))
	wantMode(t, screens, wins, ModeVideo, "opened")
	macguitest.Key(wins[0].Number, macguitest.KeyEscape, "\x1b", 0)
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIModeBarUnavailableVideo(t *testing.T) {
	rec := newCallbackLog()
	opts := rec.videoOptions(ModeVideo)
	opts.VideoAvailable = false
	screens, _, wins := openOverlayWith(t, opts)
	wantMode(t, screens, wins, ModeScreenshot, "opened")
	l := layoutOf(0)
	clickOn(t, wins[0], l.video)
	macguitest.Key(wins[0].Number, keyV, "v", 0)
	wantMode(t, screens, wins, ModeScreenshot, "pressed")

	// 마우스를 올려도 단추 바탕은 그대로이고, 고를 수 없는 이유가 안내에 나온다(그림으로 확인).
	x, y := center(l.video)
	if !movePointer(0, x, y) {
		t.Error("the cursor over the unavailable Video button is not an arrow")
	}
	img := snapshot(t, wins[0], "hover-video")
	x, y = buttonEdge(l.video)
	wantColor(t, img, screens[0].Scale, x, y, 0x18181B, "hovered unavailable Video button")

	// 스크린샷은 그대로 찍을 수 있다.
	if !macguitest.Drag(wins[0].Number, 100, 200, 200, 300, 2) {
		t.Fatal("drag failed")
	}
	rec.waitOne(t, "captured")
	waitOverlaysClosed(t)
}

func TestGUIModeBarHoverAndCursor(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlayWith(t, rec.videoOptions(ModeScreenshot))
	l, scale := layoutOf(0), screens[0].Scale
	for _, c := range []struct {
		name string
		r    rectF
	}{{"hover-screenshot", l.screenshot}, {"hover-video", l.video}, {"hover-close", l.close}} {
		x, y := center(c.r)
		if !movePointer(0, x, y) {
			t.Errorf("%s: the cursor is not an arrow", c.name)
		}
		img := snapshot(t, wins[0], c.name)
		want := uint32(0x334155)
		if c.r == l.screenshot {
			want = 0x2563EB // 고른 단추는 마우스를 올려도 색이 같다.
		}
		x, y = buttonEdge(c.r)
		wantColor(t, img, scale, x, y, want, c.name)
	}
	if x, y := center(l.sep); !movePointer(0, x, y) {
		t.Error("the cursor over the separator is not an arrow")
	}
	if movePointer(0, l.bar.X-5, l.bar.Y+5) || movePointer(0, 100, 300) {
		t.Error("the cursor outside the bar is an arrow, want the cross")
	}
	img := snapshot(t, wins[0], "left-bar")
	x, y := buttonEdge(l.close)
	wantColor(t, img, scale, x, y, 0x18181B, "close button after the pointer left")
}

func TestGUIModeBarPressDoesNotStartSelection(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlayWith(t, rec.videoOptions(ModeScreenshot))
	l := layoutOf(0)
	// 구분선과 Video 단추를 누른 채로 막대 밖까지 끌어도 선택이 시작되지 않는다.
	for _, r := range []rectF{l.sep, l.video} {
		x, y := center(r)
		if !macguitest.Drag(wins[0].Number, x, y, 300, 400, 3) {
			t.Fatal("drag failed")
		}
		wantStillOpen(t, rec, wins)
	}
	wantMode(t, screens, wins, ModeVideo, "after-drag")
}

func TestGUIModeBarHiddenWhileDragging(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlayWith(t, rec.videoOptions(ModeVideo))
	macguitest.Mouse(wins[0].Number, macguitest.LeftDown, 100, 200, 1, 0)
	macguitest.Mouse(wins[0].Number, macguitest.LeftDragged, 301, 351, 1, 0)
	// 드래그하는 동안에는 S 키로 모드가 바뀌지 않는다.
	macguitest.Key(wins[0].Number, keyS, "s", 0)
	if got := activeMode(); got != ModeVideo {
		t.Errorf("mode = %v after S while dragging, want ModeVideo", got)
	}
	for i, w := range wins {
		img, scale, l := snapshot(t, w, "dragging"), screens[i].Scale, layoutOf(i)
		hx, hy := l.hintOrigin(0)
		for _, p := range [][2]float64{{l.screenshot.X + 5, l.screenshot.Y + 5}, {l.close.X + 5, l.close.Y + 5}, {hx, hy + 5}} {
			px, py := int(p[0]*scale), int(p[1]*scale)
			c := img.RGBAAt(px, py)
			r, g, b := pattern(px, py)
			if absDiff(c.R, r/2) > 3 || absDiff(c.G, g/2) > 3 || absDiff(c.B, b/2) > 3 {
				t.Errorf("screen %d: pixel (%d, %d) = %v while dragging, want only the dimmed screen", i, px, py, c)
			}
		}
	}
	x, y := center(layoutOf(0).video)
	if movePointer(0, x, y) {
		t.Error("the cursor at the hidden bar is an arrow while dragging, want the cross")
	}
	// 숨은 막대 자리에서 놓아도 단추가 눌리지 않고 선택이 끝난다.
	macguitest.Mouse(wins[0].Number, macguitest.LeftUp, x, y, 1, 0)
	rec.waitOne(t, "region")
	waitOverlaysClosed(t)
}

func TestGUIModeBarCloseCancels(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlayWith(t, rec.videoOptions(ModeVideo))
	clickOn(t, wins[0], layoutOf(0).close)
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIVideoSelectionReturnsRegion(t *testing.T) {
	for i, s := range macguitest.Screens() {
		rec := newCallbackLog()
		_, _, wins := openOverlayWith(t, rec.videoOptions(ModeVideo))
		// 어느 배율에서나 픽셀 크기가 홀수가 되는 드래그다.
		w, h := 200+1/s.Scale, 150+1/s.Scale
		if !macguitest.Drag(wins[i].Number, 100, 200, 100+w, 200+h, 3) {
			t.Fatal("drag failed")
		}
		rec.waitOne(t, "region")
		waitOverlaysClosed(t)
		checkFocusReturn(t, true) // 녹화할 앱이 앞으로 와야 한다
		if rec.windowsAtRegion != 0 {
			t.Errorf("%d overlay windows were visible when OnRegion was called, want none", rec.windowsAtRegion)
		}
		g, q := rec.region, macguitest.QuartzRect(s.Frame)
		if g.DisplayID == 0 {
			t.Error("region.DisplayID is 0")
		}
		want := Region{
			DisplayID: g.DisplayID,
			X:         q.X + 100, Y: q.Y + 200, W: 200, H: 150,
			PixelX: int(100 * s.Scale), PixelY: int(200 * s.Scale),
			PixelW: int(200 * s.Scale), PixelH: int(150 * s.Scale),
			Scale: s.Scale,
		}
		if g != want {
			t.Errorf("screen %d: region = %+v, want %+v", i, g, want)
		}
	}
}

func TestGUIVideoSelectionPastTheEdgeStaysOnScreen(t *testing.T) {
	rec := newCallbackLog()
	screens, frames, wins := openOverlayWith(t, rec.videoOptions(ModeVideo))
	s, b := screens[0], frames[0].Bounds()
	if !macguitest.Drag(wins[0].Number, s.Frame.W-101, s.Frame.H-81, s.Frame.W+300, s.Frame.H+300, 3) {
		t.Fatal("drag failed")
	}
	rec.waitOne(t, "region")
	g := rec.region
	if g.PixelW%2 != 0 || g.PixelH%2 != 0 || g.PixelX+g.PixelW > b.Dx() || g.PixelY+g.PixelH > b.Dy() {
		t.Errorf("region = %+v, want an even size inside the %v screen", g, b)
	}
}

func TestGUIVideoTinySelectionCancels(t *testing.T) {
	scale := macguitest.Screens()[0].Scale
	for _, c := range []struct {
		px   float64
		want string
	}{{15, "cancel"}, {16, "region"}} {
		rec := newCallbackLog()
		_, _, wins := openOverlayWith(t, rec.videoOptions(ModeVideo))
		if !macguitest.Drag(wins[0].Number, 300, 300, 300+c.px/scale, 400, 2) {
			t.Fatal("drag failed")
		}
		rec.waitOne(t, c.want)
		waitOverlaysClosed(t)
	}
}

func TestGUIModeBarAccessibility(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlayWith(t, rec.videoOptions(ModeScreenshot))
	var got []gtAXButton
	macguitest.OnMain(func() { got = gtAXButtons(0) })
	l, f := layoutOf(0), screens[0].Frame
	cocoa := func(r rectF) rectF { return rectF{X: f.X + r.X, Y: f.Y + f.H - r.Y - r.H, W: r.W, H: r.H} }
	want := []gtAXButton{
		{"AXRadioButton", "Screenshot", tipScreenshot, 1, true, cocoa(l.screenshot)},
		{"AXRadioButton", "Video", tipVideo, 0, true, cocoa(l.video)},
		{"AXButton", "Cancel", tipClose, -1, true, cocoa(l.close)},
	}
	if len(got) != len(want) {
		t.Fatalf("%d accessibility buttons %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("accessibility button %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	pressed := false
	macguitest.OnMain(func() { pressed = gtAXPress(0, 1) })
	if !pressed {
		t.Error("VoiceOver could not press Video")
	}
	wantMode(t, screens, wins, ModeVideo, "voiceover-video")
	macguitest.OnMain(func() { got = gtAXButtons(0) })
	if got[0].Value != 0 || got[1].Value != 1 {
		t.Errorf("selection values = %d, %d after pressing Video, want 0, 1", got[0].Value, got[1].Value)
	}
	macguitest.OnMain(func() { pressed = gtAXPress(0, 2) })
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)

	// 고를 수 없는 Video는 눌리지 않는다.
	rec = newCallbackLog()
	openOverlay(t, rec)
	macguitest.OnMain(func() {
		got = gtAXButtons(0)
		pressed = gtAXPress(0, 1)
	})
	if got[1].Enabled || got[1].Help != tipVideoUnavailable || pressed || activeMode() != ModeScreenshot {
		t.Errorf("unavailable Video = %+v, pressed=%v, mode=%v; want a disabled button", got[1], pressed, activeMode())
	}
}
