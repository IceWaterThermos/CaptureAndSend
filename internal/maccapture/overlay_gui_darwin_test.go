//go:build darwin && guitest

package maccapture

import (
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 이 파일은 화면 테스트다. build/macos/guitest.sh로 로그인 세션에서 돌린다. 화면 기록 권한이 없어도 되도록
// startWithFrames로 테스트가 만든 그림을 얼린 화면으로 쓴다.

func TestMain(m *testing.M) {
	macguitest.Main(m)
}

const overlayClass = "MCOverlayWindow"

// pattern은 화면 그림의 픽셀 (x, y) 색이다. 잘라 낸 그림이 어느 자리에서 왔는지 색으로 알 수 있다.
func pattern(x, y int) (r, g, b uint8) {
	return uint8(x), uint8(y), uint8((x>>8)&0x0F | ((y>>8)&0x0F)<<4)
}

// patternFrames는 화면마다 그 화면의 픽셀 크기로 pattern 그림을 만든다.
func patternFrames(screens []macguitest.Screen) []*image.RGBA {
	frames := make([]*image.RGBA, len(screens))
	for i, s := range screens {
		w := int(math.Round(s.Frame.W * s.Scale))
		h := int(math.Round(s.Frame.H * s.Scale))
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, b := pattern(x, y)
				o := y*img.Stride + x*4
				img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = r, g, b, 255
			}
		}
		frames[i] = img
	}
	return frames
}

// callbackLog는 Options의 네 콜백이 몇 번, 무엇으로 불렸는지 모은다. 콜백은 메인 스레드에서 불린다.
type callbackLog struct {
	shots   chan *Shot
	regions chan Region
	cancels chan struct{}
	errs    chan error
	lastErr error  // waitOne이 받은 오류
	region  Region // waitOne이 받은 녹화 영역

	windowsAtRegion int // OnRegion이 불렸을 때 떠 있던 오버레이 창의 수
}

func newCallbackLog() *callbackLog {
	return &callbackLog{shots: make(chan *Shot, 4), regions: make(chan Region, 4), cancels: make(chan struct{}, 4), errs: make(chan error, 4)}
}

func (r *callbackLog) options() Options {
	return Options{
		OnCaptured: func(s *Shot) { r.shots <- s },
		OnRegion: func(g Region) {
			r.windowsAtRegion = len(macguitest.VisibleWindows(overlayClass))
			r.regions <- g
		},
		OnCancel: func() { r.cancels <- struct{}{} },
		OnError:  func(err error) { r.errs <- err },
	}
}

// pending은 불렸지만 waitOne이 아직 받지 않은 콜백의 수다.
func (r *callbackLog) pending() int {
	return len(r.shots) + len(r.regions) + len(r.cancels) + len(r.errs)
}

// waitOne은 콜백 하나가 불릴 때까지 기다린 뒤, 다른 콜백이 더 불리지 않았는지 확인한다.
func (r *callbackLog) waitOne(t *testing.T, want string) *Shot {
	t.Helper()
	var shot *Shot
	select {
	case shot = <-r.shots:
		if want != "captured" {
			t.Fatalf("OnCaptured was called, want %s", want)
		}
	case r.region = <-r.regions:
		if want != "region" {
			t.Fatalf("OnRegion(%+v) was called, want %s", r.region, want)
		}
	case <-r.cancels:
		if want != "cancel" {
			t.Fatalf("OnCancel was called, want %s", want)
		}
	case r.lastErr = <-r.errs:
		if want != "error" {
			t.Fatalf("OnError(%v) was called, want %s", r.lastErr, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("no callback within 3s, want %s", want)
	}
	macguitest.Settle(100 * time.Millisecond)
	if n := r.pending(); n != 0 {
		t.Fatalf("%d more callbacks after %s; each Start must end with exactly one", n, want)
	}
	return shot
}

// openOverlay는 pattern 그림으로 오버레이를 띄우고 화면마다 하나씩 뜬 오버레이 창을 화면 순서로 돌려준다.
func openOverlay(t *testing.T, rec *callbackLog) ([]macguitest.Screen, []*image.RGBA, []macguitest.Window) {
	t.Helper()
	return openOverlayWith(t, rec.options())
}

func openOverlayWith(t *testing.T, opts Options) ([]macguitest.Screen, []*image.RGBA, []macguitest.Window) {
	t.Helper()
	screens := macguitest.Screens()
	if len(screens) == 0 {
		t.Fatal("no screen")
	}
	frames := patternFrames(screens)
	var err error
	macguitest.OnMain(func() {
		err = startWithFrames(opts, frames)
	})
	if err != nil {
		t.Fatalf("startWithFrames: %v", err)
	}
	// 정리는 바로 등록한다. 아래 확인이 실패해도 오버레이가 열린 채 남아 뒤 테스트가 errAlreadyActive로 줄줄이
	// 실패하지 않게 한다. 정리에서 부른 취소 콜백은 이 테스트의 기록에 남겨 두지 않는다.
	t.Cleanup(func() {
		macguitest.OnMain(func() {
			if IsActive() {
				CancelActive()
			}
		})
	})
	macguitest.WaitUntil(t, 3*time.Second, "an overlay window on every screen", func() bool {
		return len(macguitest.VisibleWindows(overlayClass)) == len(screens)
	})
	wins := macguitest.VisibleWindows(overlayClass)
	ordered := make([]macguitest.Window, len(screens))
	for i, s := range screens {
		found := false
		for _, w := range wins {
			if w.Frame == s.Frame {
				ordered[i] = w
				found = true
			}
		}
		if !found {
			t.Fatalf("no overlay window covers screen %d %v; overlay windows: %+v", i, s.Frame, wins)
		}
	}
	return screens, frames, ordered
}

func waitOverlaysClosed(t *testing.T) {
	t.Helper()
	macguitest.WaitUntil(t, 2*time.Second, "overlay windows to close", func() bool {
		return len(macguitest.VisibleWindows(overlayClass)) == 0
	})
	if IsActive() {
		t.Fatal("IsActive is true after the overlay closed")
	}
}

// checkFocusReturn은 오버레이를 닫을 때 이전 앱을 앞으로 가져오게 했는지 본다. 캡처 창이 이어서 열리는 스크린샷에서는
// 가져오지 않는다.
func checkFocusReturn(t *testing.T, want bool) {
	t.Helper()
	var got bool
	macguitest.OnMain(func() { got = gtRestoredFocus() })
	if got != want {
		t.Errorf("the overlay brought the previous app back = %v, want %v", got, want)
	}
}

func TestGUIOverlayCoversEveryScreen(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlay(t, rec)
	for i, w := range wins {
		if w.Level != macguitest.LevelScreenSaver {
			t.Errorf("overlay on screen %d has level %d, want %d (above the menu bar and the Dock)", i, w.Level, macguitest.LevelScreenSaver)
		}
	}
	t.Logf("screens=%+v app active=%v key overlay=%v", screens, macguitest.AppIsActive(), keyWindows(wins))
	if !IsActive() {
		t.Fatal("IsActive is false while the overlay is open")
	}
	macguitest.OnMain(CancelActive)
	rec.waitOne(t, "cancel")
	checkFocusReturn(t, true)
	waitOverlaysClosed(t)
}

func keyWindows(wins []macguitest.Window) []int {
	var out []int
	for _, w := range wins {
		if w.Key {
			out = append(out, w.Number)
		}
	}
	return out
}

func TestGUIOverlayDragCapturesSelection(t *testing.T) {
	rec := newCallbackLog()
	screens, frames, wins := openOverlay(t, rec)
	s, frame, win := screens[0], frames[0], wins[0]

	before, err := macguitest.Snapshot(win.Number, false)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, "before-drag", before)

	const x0, y0, x1, y1 = 100.0, 80.0, 420.5, 330.25
	if !macguitest.Mouse(win.Number, macguitest.LeftDown, x0, y0, 1, 0) {
		t.Fatal("mouse down failed")
	}
	for i := 1; i <= 4; i++ {
		f := float64(i) / 4
		macguitest.Mouse(win.Number, macguitest.LeftDragged, x0+(x1-x0)*f, y0+(y1-y0)*f, 1, 0)
	}
	during, err := macguitest.Snapshot(win.Number, false)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, "during-drag", during)
	checkDragSnapshot(t, during, frame, s.Scale, x0, y0, x1, y1)

	macguitest.Mouse(win.Number, macguitest.LeftUp, x1, y1, 1, 0)
	shot := rec.waitOne(t, "captured")
	checkFocusReturn(t, false)
	waitOverlaysClosed(t)

	pw, ph := frame.Bounds().Dx(), frame.Bounds().Dy()
	want := toPixelRect(normalizeClamp(x0, y0, x1, y1, s.Frame.W, s.Frame.H), s.Scale, pw, ph)
	if shot.Width != want.W || shot.Height != want.H {
		t.Fatalf("shot is %d×%d px, want %d×%d", shot.Width, shot.Height, want.W, want.H)
	}
	if shot.Scale != s.Scale {
		t.Errorf("shot.Scale = %v, want %v", shot.Scale, s.Scale)
	}
	q := macguitest.QuartzRect(s.Frame)
	wantX, wantY := shotOrigin(q.X, q.Y, want.X, want.Y, s.Scale)
	if shot.X != wantX || shot.Y != wantY {
		t.Errorf("shot origin = (%v, %v), want (%v, %v)", shot.X, shot.Y, wantX, wantY)
	}
	if time.Since(shot.CapturedAt) > time.Minute {
		t.Errorf("shot.CapturedAt = %v, want the time the overlay opened", shot.CapturedAt)
	}
	if len(shot.Pixels) != shot.Width*shot.Height*4 {
		t.Fatalf("shot has %d bytes of pixels, want %d", len(shot.Pixels), shot.Width*shot.Height*4)
	}
	bad := 0
	for y := 0; y < shot.Height; y++ {
		for x := 0; x < shot.Width; x++ {
			r, g, b := pattern(want.X+x, want.Y+y)
			o := (y*shot.Width + x) * 4
			p := shot.Pixels[o : o+4]
			if p[0] != r || p[1] != g || p[2] != b || p[3] != 255 {
				if bad < 5 {
					t.Errorf("pixel (%d, %d) = %v, want the frozen screen's pixel (%d, %d) = [%d %d %d 255]",
						x, y, p, want.X+x, want.Y+y, r, g, b)
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d of %d pixels differ from the frozen screen", bad, shot.Width*shot.Height)
	}
}

// checkDragSnapshot은 드래그 중인 오버레이 그림을 확인한다. 선택 안쪽은 얼린 화면 그대로, 바깥은 어둡게,
// 선택 둘레에는 하늘색 테두리가 있어야 한다.
func checkDragSnapshot(t *testing.T, img *image.RGBA, frame *image.RGBA, scale, x0, y0, x1, y1 float64) {
	t.Helper()
	if img.Bounds().Dx() != frame.Bounds().Dx() || img.Bounds().Dy() != frame.Bounds().Dy() {
		t.Fatalf("overlay snapshot is %v, want the frozen screen's size %v", img.Bounds(), frame.Bounds())
	}
	at := func(x, y float64) (int, int) { return int(x * scale), int(y * scale) }
	inside := func(px, py int) {
		c := img.RGBAAt(px, py)
		r, g, b := pattern(px, py)
		if absDiff(c.R, r) > 2 || absDiff(c.G, g) > 2 || absDiff(c.B, b) > 2 {
			t.Errorf("pixel (%d, %d) inside the selection = %v, want the frozen screen's [%d %d %d]", px, py, c, r, g, b)
		}
	}
	outside := func(px, py int) {
		c := img.RGBAAt(px, py)
		r, g, b := pattern(px, py)
		if absDiff(c.R, r/2) > 3 || absDiff(c.G, g/2) > 3 || absDiff(c.B, b/2) > 3 {
			t.Errorf("pixel (%d, %d) outside the selection = %v, want the frozen screen's [%d %d %d] at half brightness", px, py, c, r, g, b)
		}
	}
	cx, cy := at((x0+x1)/2, (y0+y1)/2)
	inside(cx, cy)
	inside(at(x0+3, y0+3))
	outside(at(x0-20, y0+20))
	outside(at(x1+20, y1-20))

	// 안쪽 고리(2pt, #38BDF8)는 선택 바로 바깥 1pt 자리에 있다.
	rx, ry := at((x0+x1)/2, y0-1)
	if c := img.RGBAAt(rx, ry); absDiff(c.R, 0x38) > 24 || absDiff(c.G, 0xBD) > 24 || absDiff(c.B, 0xF8) > 24 {
		t.Errorf("pixel (%d, %d) on the selection border = %v, want about #38BDF8", rx, ry, c)
	}

	// 크기 배지(#0F172A 알약)가 어딘가에 있어야 한다. 선택 둘레의 바깥 고리(1pt)도 같은 색이므로, 고리가 지나는
	// 띠(선택에서 2~3pt 바깥, 앤티에일리어싱을 생각해 1~4pt로 넓게 잡는다)는 세지 않는다.
	inRect := func(px, py int, pad float64) bool {
		x, y := float64(px)/scale, float64(py)/scale
		return x >= x0-pad && x < x1+pad && y >= y0-pad && y < y1+pad
	}
	badge := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R == 0x0F && c.G == 0x17 && c.B == 0x2A && !(inRect(x, y, 4) && !inRect(x, y, 1)) {
				badge++
			}
		}
	}
	if badge < int(40*scale*scale) {
		t.Errorf("found %d pixels of the size badge color #0F172A, want a badge", badge)
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestGUIOverlayEscapeCancels(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlay(t, rec)
	if !macguitest.Key(wins[0].Number, macguitest.KeyEscape, "\x1b", 0) {
		t.Fatal("key event failed")
	}
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIOverlayOtherKeysDoNothing(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlay(t, rec)
	if !macguitest.Key(wins[0].Number, macguitest.KeyA, "a", 0) ||
		!macguitest.Key(wins[0].Number, macguitest.KeyC, "c", macguitest.Command) {
		t.Fatal("key event failed")
	}
	macguitest.Settle(150 * time.Millisecond)
	if n := rec.pending(); n != 0 {
		t.Fatalf("%d callbacks after keys other than Esc, want none", n)
	}
	if len(macguitest.VisibleWindows(overlayClass)) != len(wins) {
		t.Fatal("overlay closed after a key other than Esc")
	}
	macguitest.OnMain(CancelActive)
	rec.waitOne(t, "cancel")
}

func TestGUIOverlayRightClickCancels(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlay(t, rec)
	macguitest.Mouse(wins[0].Number, macguitest.RightDown, 200, 200, 1, 0)
	macguitest.Mouse(wins[0].Number, macguitest.RightUp, 200, 200, 1, 0)
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIOverlayTinySelectionCancels(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlay(t, rec)
	if !macguitest.Drag(wins[0].Number, 300, 300, 302, 302, 2) {
		t.Fatal("drag failed")
	}
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIOverlayClickWithoutDragCancels(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlay(t, rec)
	if !macguitest.Click(wins[0].Number, 300, 300, 1) {
		t.Fatal("click failed")
	}
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIOverlayDragPastTheEdgeIsClamped(t *testing.T) {
	rec := newCallbackLog()
	screens, _, wins := openOverlay(t, rec)
	s := screens[0]
	// 화면 오른쪽 아래 바깥까지 끌어도 선택은 화면 안으로 잘린다.
	if !macguitest.Drag(wins[0].Number, s.Frame.W-150, s.Frame.H-120, s.Frame.W+300, s.Frame.H+300, 3) {
		t.Fatal("drag failed")
	}
	shot := rec.waitOne(t, "captured")
	wantW := int(math.Round(150 * s.Scale))
	wantH := int(math.Round(120 * s.Scale))
	if shot.Width != wantW || shot.Height != wantH {
		t.Fatalf("shot is %d×%d px, want %d×%d (clamped to the screen)", shot.Width, shot.Height, wantW, wantH)
	}
}

func TestGUIOverlaySecondStartIsRejected(t *testing.T) {
	rec := newCallbackLog()
	screens, _, _ := openOverlay(t, rec)
	var err error
	macguitest.OnMain(func() {
		err = startWithFrames(rec.options(), patternFrames(screens))
	})
	if !errors.Is(err, errAlreadyActive) {
		t.Fatalf("second start = %v, want errAlreadyActive", err)
	}
	if n := len(macguitest.VisibleWindows(overlayClass)); n != len(screens) {
		t.Fatalf("%d overlay windows after a rejected start, want %d", n, len(screens))
	}
	macguitest.OnMain(CancelActive)
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

// 끝난 캡처의 콜백이 늦게 와도 무시되고, 그 뒤에 연 캡처를 끝내지 않는다. macOS는 닫은 창에 보낸 이벤트를 뷰로
// 보내지 않으므로, 늦은 콜백은 Objective-C가 부르는 콜백을 직접 불러 넣는다.
func TestGUIOverlayIgnoresLateCallbacks(t *testing.T) {
	first := newCallbackLog()
	openOverlay(t, first)
	gen := activeGen()
	if gen == 0 {
		t.Fatal("no active session after the overlay opened")
	}
	macguitest.OnMain(CancelActive)
	first.waitOne(t, "cancel")
	waitOverlaysClosed(t)

	second := newCallbackLog()
	screens, _, _ := openOverlay(t, second)
	var freezeShows bool
	macguitest.OnMain(func() { freezeShows = gtLateCallbacks(gen) })
	if freezeShows {
		t.Error("the finished session's freeze callback asked to show the overlay again")
	}
	macguitest.Settle(150 * time.Millisecond)
	if n := first.pending(); n != 0 {
		t.Errorf("%d callbacks reached the finished session, want none", n)
	}
	if n := second.pending(); n != 0 {
		t.Errorf("%d callbacks reached the open session from the finished session's callbacks, want none", n)
	}
	if got := activeGen(); got == 0 || got == gen {
		t.Errorf("active session = %d after late callbacks of session %d, want the second session still open", got, gen)
	}
	if n := len(macguitest.VisibleWindows(overlayClass)); n != len(screens) {
		t.Errorf("%d overlay windows after late callbacks, want %d", n, len(screens))
	}
}

// wantFreezeError는 화면 얼리기가 실패한 캡처가 OnError를 한 번 부르고, 오버레이 없이 끝나 다음 캡처를 막지 않는지
// 본다. 문구는 알림 본문에 그대로 보이므로 패키지 이름이 없어야 한다.
func wantFreezeError(t *testing.T, rec *callbackLog, reason string) {
	t.Helper()
	rec.waitOne(t, "error")
	if msg := rec.lastErr.Error(); !strings.HasPrefix(msg, "failed to capture the screen: ") ||
		!strings.Contains(msg, reason) || strings.Contains(msg, "maccapture") {
		t.Errorf("OnError(%q), want \"failed to capture the screen: …%s…\" without the package name", msg, reason)
	}
	waitOverlaysClosed(t)
	next := newCallbackLog()
	openOverlay(t, next)
	macguitest.OnMain(CancelActive)
	next.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

func TestGUIFreezeFailureReportsError(t *testing.T) {
	rec := newCallbackLog()
	var err error
	macguitest.OnMain(func() { err = startWithFrames(rec.options(), nil) })
	if err != nil {
		t.Fatalf("startWithFrames: %v", err)
	}
	wantFreezeError(t, rec, "no test image")
}

// macOS가 화면 그림을 돌려주지 않아도 시간 제한 뒤에 실패로 끝나, 앱을 다시 켜지 않고 다시 찍을 수 있다.
func TestGUIFreezeWithoutReplyTimesOut(t *testing.T) {
	rec := newCallbackLog()
	var err error
	macguitest.OnMain(func() { err = startTestFreeze(rec.options(), nil, 200*time.Millisecond, true) })
	if err != nil {
		t.Fatalf("startTestFreeze: %v", err)
	}
	if !IsActive() {
		t.Fatal("IsActive is false while the freeze is waiting for macOS")
	}
	wantFreezeError(t, rec, "did not respond in time")
}

// 오버레이가 뜬 뒤에 지나간 시간 제한은 아무 일도 하지 않는다. 세션만 끝나고 창이 남으면 사용자가 닫을 수 없다.
func TestGUIFreezeTimeoutLeavesOpenOverlayAlone(t *testing.T) {
	rec := newCallbackLog()
	screens := macguitest.Screens()
	var err error
	macguitest.OnMain(func() { err = startTestFreeze(rec.options(), patternFrames(screens), 300*time.Millisecond, false) })
	if err != nil {
		t.Fatalf("startTestFreeze: %v", err)
	}
	t.Cleanup(func() { macguitest.OnMain(CancelActive) })
	macguitest.Settle(700 * time.Millisecond)
	if n := rec.pending(); n != 0 {
		t.Fatalf("%d callbacks after the freeze timeout passed with the overlay open, want none", n)
	}
	wins := macguitest.VisibleWindows(overlayClass)
	if len(wins) != len(screens) || !IsActive() {
		t.Fatalf("%d overlay windows, active=%v after the freeze timeout, want %d windows of an open session", len(wins), IsActive(), len(screens))
	}
	if !macguitest.Key(wins[0].Number, macguitest.KeyEscape, "\x1b", 0) {
		t.Fatal("key event failed")
	}
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

// 화면을 얼리는 도중에 취소하면 오버레이가 뜨지 않는다.
func TestGUICancelWhileFreezingShowsNoOverlay(t *testing.T) {
	rec := newCallbackLog()
	frames := patternFrames(macguitest.Screens())
	var err error
	macguitest.OnMain(func() {
		if err = startWithFrames(rec.options(), frames); err == nil {
			CancelActive()
		}
	})
	if err != nil {
		t.Fatalf("startWithFrames: %v", err)
	}
	rec.waitOne(t, "cancel")
	macguitest.Settle(200 * time.Millisecond)
	if n := len(macguitest.VisibleWindows(overlayClass)); n != 0 {
		t.Fatalf("%d overlay windows after cancelling the freeze, want none", n)
	}
}

// 오버레이가 열린 동안 화면 구성이 바뀌면 취소하고, 구성이 같은 알림(Dock 크기 변경 등)은 무시한다.
func TestGUIOverlayCancelsWhenDisplaysChange(t *testing.T) {
	rec := newCallbackLog()
	_, _, wins := openOverlay(t, rec)
	macguitest.OnMain(func() { gtScreensChanged(false) })
	macguitest.Settle(100 * time.Millisecond)
	if n := len(macguitest.VisibleWindows(overlayClass)); n != len(wins) || len(rec.cancels) != 0 {
		t.Fatalf("%d overlay windows and %d cancels after a notification without a change, want %d and 0", n, len(rec.cancels), len(wins))
	}
	macguitest.OnMain(func() { gtScreensChanged(true) })
	rec.waitOne(t, "cancel")
	waitOverlaysClosed(t)
}

// 연달아 여는 캡처마다 새 오버레이가 뜨고 결과도 따로 온다.
func TestGUIOverlayCanOpenAgain(t *testing.T) {
	for i := 0; i < 3; i++ {
		rec := newCallbackLog()
		_, _, wins := openOverlay(t, rec)
		if !macguitest.Drag(wins[0].Number, 50, 60, 250, 200, 2) {
			t.Fatalf("round %d: drag failed", i)
		}
		rec.waitOne(t, "captured")
		waitOverlaysClosed(t)
	}
}
