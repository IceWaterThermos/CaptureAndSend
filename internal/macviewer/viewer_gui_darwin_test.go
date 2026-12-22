//go:build darwin && guitest

package macviewer

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 이 파일은 화면 테스트다. build/macos/guitest.sh로 로그인 세션에서 돌린다. 화면이 잠겨 있으면 이 앱이 맨 앞
// 앱이 되지 못해 키 창이 생기지 않으므로, 키 창에서만 도는 경로(performKeyEquivalent:)는 시험하지 않고 키
// 이벤트를 창에 바로 보내 keyDown: 경로를 시험한다. 가장자리 크기 조절은 실제 마우스 위치를 읽으므로 Go 처리
// 함수에 화면 좌표를 직접 넣어 시험한다. 캡션 끌기는 창 서버가 맡으므로 시험하지 않는다.

func TestMain(m *testing.M) {
	macguitest.Main(m)
}

const (
	panelClass   = "MVPanel"
	tooltipLevel = 101 // NSPopUpMenuWindowLevel
)

// srcColor는 w×h 그림의 픽셀 (x, y) 색이다. 빨강은 가로, 초록은 세로로 커져 위치가 색에 드러나고, 파랑은
// 바둑판무늬다.
func srcColor(x, y, w, h int) (r, g, b uint8) {
	r = uint8(x * 255 / (w - 1))
	g = uint8(y * 255 / (h - 1))
	b = 70
	if (x/40+y/40)%2 == 1 {
		b = 200
	}
	return
}

type sinkCall struct {
	id     int
	export func() ([]byte, error)
	edited bool
}

// env는 테스트 하나가 쓰는 Manager와 그 콜백 기록이다. 콜백은 메인 스레드에서 불린다.
type env struct {
	t      *testing.T
	mgr    *Manager
	screen macguitest.Screen

	mu     sync.Mutex
	counts []int
	sunk   []sinkCall
}

func newEnv(t *testing.T) *env {
	t.Helper()
	screens := macguitest.Screens()
	if len(screens) == 0 {
		t.Fatal("no screen")
	}
	e := &env{t: t, screen: screens[0]}
	e.mgr = NewManager(func(n int) {
		e.mu.Lock()
		e.counts = append(e.counts, n)
		e.mu.Unlock()
	})
	e.mgr.SetImageSink(func(id int, export func() ([]byte, error), edited bool) {
		e.mu.Lock()
		e.sunk = append(e.sunk, sinkCall{id, export, edited})
		e.mu.Unlock()
	})
	t.Cleanup(func() {
		macguitest.OnMain(e.mgr.CloseAll)
	})
	return e
}

func (e *env) countHistory() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]int(nil), e.counts...)
}

func (e *env) sinkCalls() []sinkCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]sinkCall(nil), e.sunk...)
}

// shot은 주 화면의 보이는 영역 왼쪽 위에서 (offX, offY)만큼 떨어진 자리에 ptW×ptH 포인트 크기의 그림을 만든다.
func (e *env) shot(ptW, ptH int, offX, offY float64) *maccapture.Shot {
	sc := e.screen.Scale
	if sc <= 0 {
		sc = 1
	}
	w := int(math.Round(float64(ptW) * sc))
	h := int(math.Round(float64(ptH) * sc))
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := srcColor(x, y, w, h)
			i := (y*w + x) * 4
			pix[i], pix[i+1], pix[i+2], pix[i+3] = r, g, b, 255
		}
	}
	qv := macguitest.QuartzRect(e.screen.Visible)
	return &maccapture.Shot{
		X: qv.X + offX, Y: qv.Y + offY, Scale: sc, Width: w, Height: h, Pixels: pix,
		CapturedAt: time.Date(2026, 12, 21, 15, 4, 5, 0, time.Local),
	}
}

// expectedFrame은 shot을 열었을 때 처음 배치 규칙이 정하는 창 틀(Quartz 좌표)이다.
func (e *env) expectedFrame(shot *maccapture.Shot) rect {
	qv := macguitest.QuartzRect(e.screen.Visible)
	work := rect{Left: qv.X, Top: qv.Y, Right: qv.X + qv.W, Bottom: qv.Y + qv.H}
	return computeInitialRect(shot.X, shot.Y, shot.PointWidth(), shot.PointHeight(), work,
		headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
}

// open은 Manager.Open으로 창을 띄우고, 새로 뜬 캡처 창을 돌려준다.
func (e *env) open(shot *maccapture.Shot) (int, macguitest.Window) {
	e.t.Helper()
	before := map[int]bool{}
	for _, w := range macguitest.VisibleWindows(panelClass) {
		before[w.Number] = true
	}
	var id int
	var err error
	macguitest.OnMain(func() {
		id, err = e.mgr.Open(shot)
	})
	if err != nil {
		e.t.Fatalf("Open: %v", err)
	}
	for _, w := range macguitest.VisibleWindows(panelClass) {
		if !before[w.Number] {
			return id, w
		}
	}
	e.t.Fatalf("Open returned #%d but no new %s window is visible", id, panelClass)
	return 0, macguitest.Window{}
}

func liveWindow(t *testing.T, num int) macguitest.Window {
	t.Helper()
	for _, w := range macguitest.Windows() {
		if w.Number == num {
			return w
		}
	}
	t.Fatalf("window %d does not exist", num)
	return macguitest.Window{}
}

// quartzFrame은 창 틀을 Quartz 좌표의 rect로 돌려준다.
func quartzFrame(w macguitest.Window) rect {
	q := macguitest.QuartzRect(w.Frame)
	return rect{Left: q.X, Top: q.Y, Right: q.X + q.W, Bottom: q.Y + q.H}
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func sameRect(a, b rect) bool {
	return near(a.Left, b.Left) && near(a.Top, b.Top) && near(a.Right, b.Right) && near(a.Bottom, b.Bottom)
}

// windowByID는 번호가 id인 열린 창을 돌려준다. 메인 스레드에서 부른다.
func windowByID(m *Manager, id int) *window {
	for _, w := range m.sortedWindows() {
		if w.id == id {
			return w
		}
	}
	return nil
}

func visiblePanels() int {
	return len(macguitest.VisibleWindows(panelClass))
}

func waitPanels(t *testing.T, want int) {
	t.Helper()
	macguitest.WaitUntil(t, 2*time.Second, fmt.Sprintf("%d capture windows to be visible", want), func() bool {
		return visiblePanels() == want
	})
}

// buttonCenter는 창 너비가 frameW일 때 캡션·도구 막대 버튼 id의 가운데(창 왼쪽 위 기준 포인트)다.
func buttonCenter(t *testing.T, frameW float64, id int) (float64, float64) {
	t.Helper()
	items := append(computeCaptionLayout(frameW, true).items, computeToolbarLayout(frameW, true, true, true).items...)
	for _, it := range items {
		if it.id == id {
			return (it.r.Left + it.r.Right) / 2, (it.r.Top + it.r.Bottom) / 2
		}
	}
	t.Fatalf("no button %d at width %v", id, frameW)
	return 0, 0
}

func clickButton(t *testing.T, win macguitest.Window, id int) {
	t.Helper()
	x, y := buttonCenter(t, win.Frame.W, id)
	if !macguitest.Click(win.Number, x, y, 1) {
		t.Fatalf("click on button %d failed", id)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func lum(c rgba) int { return (int(c.R) + int(c.G) + int(c.B)) / 3 }

// closeColor는 두 색이 각 채널 tol 안으로 같은지 본다.
func closeColor(c [4]uint8, want rgba, tol int) bool {
	return absInt(int(c[0])-int(want.R)) <= tol && absInt(int(c[1])-int(want.G)) <= tol && absInt(int(c[2])-int(want.B)) <= tol
}

func snapPixel(img *image.RGBA, x, y int) [4]uint8 {
	c := img.RGBAAt(x, y)
	return [4]uint8{c.R, c.G, c.B, c.A}
}

// countColor는 픽셀 사각형 [x0,x1)×[y0,y1) 안에서 색이 want와 tol 안으로 같은 픽셀 수를 센다.
func countColor(img *image.RGBA, x0, y0, x1, y1 int, want rgba, tol int) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if closeColor(snapPixel(img, x, y), want, tol) {
				n++
			}
		}
	}
	return n
}

// countDiffer는 사각형 안에서 바탕 bg보다 밝기가 minDiff 넘게 다른 픽셀 수를 센다.
func countDiffer(img *image.RGBA, x0, y0, x1, y1 int, bg rgba, minDiff int) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := snapPixel(img, x, y)
			if absInt((int(c[0])+int(c[1])+int(c[2]))/3-lum(bg)) >= minDiff {
				n++
			}
		}
	}
	return n
}

// paintFor는 창 그림(snap)에 맞는 그리기 배치를 계산한다. 창 크기는 win.Frame이다.
func paintFor(win macguitest.Window, snap *image.RGBA, shot *maccapture.Shot, id int) (paintLayout, float64) {
	backing := float64(snap.Bounds().Dx()) / win.Frame.W
	return computePaintLayout(paintInput{
		viewW: win.Frame.W, viewH: win.Frame.H, backingScale: backing, id: id, capturedAt: shot.CapturedAt,
		pixW: shot.Width, pixH: shot.Height, ptW: shot.PointWidth(), ptH: shot.PointHeight(),
		shotScale: float64(shot.Width) / shot.PointWidth(), canReset: true,
	}), backing
}

// checkImageArea는 창 그림의 그림 영역이 원본 픽셀과 맞는지 본다. 원래 크기로 그려진 창은 픽셀이 같아야
// 하고, 늘리거나 줄인 창은 가로·세로 위치를 나타내는 빨강·초록이 원본 위치에서 기대한 값이어야 한다.
func checkImageArea(t *testing.T, snap *image.RGBA, shot *maccapture.Shot, lay paintLayout, backing float64) {
	t.Helper()
	x0, y0 := lay.image.Left*backing, lay.image.Top*backing
	dw, dh := lay.image.width()*backing, lay.image.height()*backing
	if dw < 10 || dh < 10 {
		t.Fatalf("image area %v is too small to check", lay.image)
	}
	exact := math.Abs(dw-float64(shot.Width)) < 0.5 && math.Abs(dh-float64(shot.Height)) < 0.5
	tol := 8
	if exact {
		tol = 3
	}
	bad, checked := 0, 0
	for py := int(y0) + 3; py < int(y0+dh)-3; py += 3 {
		for px := int(x0) + 3; px < int(x0+dw)-3; px += 3 {
			sx := (float64(px)-x0+0.5)/dw*float64(shot.Width) - 0.5
			sy := (float64(py)-y0+0.5)/dh*float64(shot.Height) - 0.5
			wantR := sx * 255 / float64(shot.Width-1)
			wantG := sy * 255 / float64(shot.Height-1)
			c := snapPixel(snap, px, py)
			ok := math.Abs(float64(c[0])-wantR) <= float64(tol) && math.Abs(float64(c[1])-wantG) <= float64(tol)
			if exact {
				r, g, b := srcColor(px-int(x0), py-int(y0), shot.Width, shot.Height)
				ok = ok && closeColor(c, rgba{r, g, b, 255}, tol)
			}
			checked++
			if !ok {
				if bad < 4 {
					t.Errorf("image pixel (%d, %d) = %v, want about r=%.0f g=%.0f", px, py, c, wantR, wantG)
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d of %d sampled image pixels differ from the source (exact=%v)", bad, checked, exact)
	}
}

// checkChrome은 캡션 막대, 도구 막대, 맨 위 강조선, 테두리, 제목 글자, 버튼 그림이 있는지 본다.
func checkChrome(t *testing.T, snap *image.RGBA, win macguitest.Window, lay paintLayout, backing float64, pinned bool) {
	t.Helper()
	px := func(v float64) int { return int(math.Round(v * backing)) }
	w, h := win.Frame.W, win.Frame.H
	accent := colorBorder
	if pinned {
		accent = colorBorderPinned
	}
	for _, s := range []struct {
		name string
		x, y float64
	}{
		{"top accent line", w / 2, 0.5},
		{"left border", 0.5, h / 2},
		{"right border", w - 0.5, h / 2},
		{"bottom border", w / 2, h - 0.5},
	} {
		if c := snapPixel(snap, int(s.x*backing), int(s.y*backing)); !closeColor(c, accent, 3) {
			t.Errorf("%s pixel = %v, want %v", s.name, c, accent)
		}
	}
	bgPx := snapPixel(snap, px(5), px(captionHeight/2))
	var bg rgba
	switch {
	case closeColor(bgPx, colorCaptionFocused, 3):
		bg = colorCaptionFocused
	case closeColor(bgPx, colorCaptionUnfocused, 3):
		bg = colorCaptionUnfocused
	default:
		t.Errorf("caption background pixel = %v, want %v (focused) or %v (unfocused)", bgPx, colorCaptionFocused, colorCaptionUnfocused)
		return
	}
	if sep := snapPixel(snap, px(w/2), px(captionHeight)-1); !closeColor(sep, colorCaptionSep, 4) {
		t.Errorf("caption bottom separator pixel = %v, want %v", sep, colorCaptionSep)
	}
	// 캡션 아래는 그림 또는 바탕이어야 하고 캡션 색이 아니다.
	if lay.title == "" {
		t.Error("window has no title")
	} else {
		tr := lay.titleRect
		if n := countDiffer(snap, px(tr.Left), px(tr.Top), px(tr.Right), px(tr.Bottom), bg, 80); n < 15 {
			t.Errorf("title area %v has %d text pixels, want the title %q drawn", tr, n, lay.title)
		}
	}
	for _, it := range computeCaptionLayout(w, true).items {
		n := countDiffer(snap, px(it.r.Left)+1, px(captionHeight/4), px(it.r.Right)-1, px(captionHeight)-2, bg, 25)
		if n < 8 {
			t.Errorf("caption button %d at %v shows %d icon pixels, want its icon drawn", it.id, it.r, n)
		}
	}
	if sep := snapPixel(snap, px(w/2), px(headerHeight)-1); !closeColor(sep, colorCaptionSep, 4) {
		t.Errorf("toolbar bottom separator pixel = %v, want %v", sep, colorCaptionSep)
	}
	for _, it := range computeToolbarLayout(w, true, true, true).items {
		n := countDiffer(snap, px(it.r.Left)+1, px(it.r.Top)+2, px(it.r.Right)-1, px(it.r.Bottom)-3, colorToolbar, 25)
		if n < 8 {
			t.Errorf("toolbar button %d at %v shows %d icon pixels, want its icon drawn", it.id, it.r, n)
		}
	}
}

// snapshotWindow는 창 그림을 PNG로 남기고, 그림 영역과 캡션이 맞는지 확인한 뒤 돌려준다.
func snapshotWindow(t *testing.T, name string, win macguitest.Window, shot *maccapture.Shot, id int, pinned bool) *image.RGBA {
	t.Helper()
	snap, err := macguitest.Snapshot(win.Number, false)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, name, snap)
	lay, backing := paintFor(win, snap, shot, id)
	wantW, wantH := int(math.Round(win.Frame.W*backing)), int(math.Round(win.Frame.H*backing))
	if snap.Bounds().Dx() != wantW || snap.Bounds().Dy() != wantH {
		t.Fatalf("snapshot is %v, want %d×%d", snap.Bounds(), wantW, wantH)
	}
	checkImageArea(t, snap, shot, lay, backing)
	checkChrome(t, snap, win, lay, backing, pinned)
	return snap
}

// pngMismatch는 PNG 데이터를 풀어 shot의 원본 픽셀과 다른 픽셀 수를 센다.
func pngMismatch(data []byte, shot *maccapture.Shot, tol int) (int, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	if b := img.Bounds(); b.Dx() != shot.Width || b.Dy() != shot.Height {
		return 0, fmt.Errorf("png is %dx%d, want %dx%d", b.Dx(), b.Dy(), shot.Width, shot.Height)
	}
	bad := 0
	for y := 0; y < shot.Height; y++ {
		for x := 0; x < shot.Width; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			i := (y*shot.Width + x) * 4
			if absInt(int(r>>8)-int(shot.Pixels[i])) > tol || absInt(int(g>>8)-int(shot.Pixels[i+1])) > tol ||
				absInt(int(b>>8)-int(shot.Pixels[i+2])) > tol || a>>8 != 255 {
				bad++
			}
		}
	}
	return bad, nil
}

func logWindowState(t *testing.T, win macguitest.Window) {
	t.Helper()
	t.Logf("window %d frame=%v level=%d key=%v; app active=%v", win.Number, win.Frame, win.Level, win.Key, macguitest.AppIsActive())
}

// 1. Manager.Open이 띄운 창의 자리, 레벨, 창 수 콜백, ImageSink.
func TestGUIOpenPlacesWindowAndReportsImage(t *testing.T) {
	e := newEnv(t)
	t.Logf("screen=%+v", e.screen)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	logWindowState(t, win)
	if id != 1 {
		t.Errorf("first window got #%d, want #1", id)
	}
	if want := e.expectedFrame(shot); !sameRect(quartzFrame(win), want) {
		t.Errorf("window frame (Quartz) = %v, want computeInitialRect's %v", quartzFrame(win), want)
	}
	if win.Level != macguitest.LevelNormal {
		t.Errorf("window level = %d, want %d (normal)", win.Level, macguitest.LevelNormal)
	}
	var joins bool
	macguitest.OnMain(func() { joins = gtJoinsFullScreen(win.Number) })
	if !joins {
		t.Error("the window is not shown over full-screen apps")
	}
	if got := e.countHistory(); len(got) != 1 || got[0] != 1 {
		t.Errorf("window count callbacks = %v, want [1]", got)
	}
	if e.mgr.Count() != 1 || e.mgr.NextNumber() != 2 {
		t.Errorf("Count=%d NextNumber=%d, want 1 and 2", e.mgr.Count(), e.mgr.NextNumber())
	}
	calls := e.sinkCalls()
	if len(calls) != 1 || calls[0].id != 1 || calls[0].edited {
		t.Fatalf("ImageSink calls = %+v, want one call for #1 with edited=false", calls)
	}
	data, err := calls[0].export()
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	bad, err := pngMismatch(data, shot, 0)
	if err != nil {
		t.Fatalf("exported PNG: %v", err)
	}
	if bad != 0 {
		t.Errorf("exported PNG differs from the source in %d pixels", bad)
	}
}

// 2. 창 그림: 그림 영역이 원본과 맞고 캡션과 테두리가 그려진다.
func TestGUISnapshotShowsImageCaptionAndBorder(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	snapshotWindow(t, "natural", win, shot, id, false)

	// 작은 그림은 키워서 보이므로 보간으로 그려지고 캡션 제목에 배율이 붙는다.
	small := e.shot(120, 80, 700, 200)
	id2, win2 := e.open(small)
	snapshotWindow(t, "upscaled", win2, small, id2, false)
}

// 3a. 고정 버튼: 레벨이 3으로 바뀌고 강조선 색이 바뀌며, 다시 누르면 보통으로 돌아온다.
func TestGUIPinButtonTogglesLevel(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)

	clickButton(t, win, btnPin)
	if got := liveWindow(t, win.Number); got.Level != macguitest.LevelFloating {
		t.Fatalf("level after pin = %d, want %d", got.Level, macguitest.LevelFloating)
	}
	snap := snapshotWindow(t, "pinned", win, shot, id, true)
	px, py := buttonCenter(t, win.Frame.W, btnPin)
	backing := float64(snap.Bounds().Dx()) / win.Frame.W
	if n := countColor(snap, int((px-12)*backing), int(3*backing), int((px+12)*backing), int(27*backing), colorActivePill, 3); n < 40 {
		t.Errorf("pin button has %d pixels of the pinned pill color %v, want the pill drawn (button center %v,%v)", n, colorActivePill, px, py)
	}
	var tip string
	macguitest.OnMain(func() { tip = tooltipText(btnPin, true, windowByID(e.mgr, id).pinned, false) })
	if tip != "Unpin window" {
		t.Errorf("tooltip after pinning = %q, want %q", tip, "Unpin window")
	}

	clickButton(t, win, btnPin)
	if got := liveWindow(t, win.Number); got.Level != macguitest.LevelNormal {
		t.Fatalf("level after unpin = %d, want %d", got.Level, macguitest.LevelNormal)
	}
	snapshotWindow(t, "unpinned", win, shot, id, false)
}

// 3b. 복사 버튼: 클립보드에 원본과 같은 PNG가 들어가고, 성공 표시가 1.2초 뒤 사라진다. guitest 빌드의 복사는
// 사용자 클립보드가 아니라 테스트 클립보드에 들어간다(macguitest.PasteboardPNG가 읽는 곳).
func TestGUICopyButtonPutsImageOnPasteboard(t *testing.T) {
	macguitest.ClearPasteboard()
	t.Cleanup(macguitest.ClearPasteboard)
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	_, win := e.open(shot)

	clickButton(t, win, btnCopy)
	data := macguitest.PasteboardPNG()
	if data == nil {
		t.Fatal("clipboard has no PNG after the copy button")
	}
	bad, err := pngMismatch(data, shot, 2)
	if err != nil {
		t.Fatalf("clipboard PNG: %v", err)
	}
	if bad != 0 {
		t.Errorf("clipboard PNG differs from the source in %d of %d pixels", bad, shot.Width*shot.Height)
	}

	greenCount := func(name string) int {
		snap, err := macguitest.Snapshot(win.Number, false)
		if err != nil {
			t.Fatal(err)
		}
		macguitest.SavePNG(t, name, snap)
		x, _ := buttonCenter(t, win.Frame.W, btnCopy)
		b := float64(snap.Bounds().Dx()) / win.Frame.W
		return countColor(snap, int((x-12)*b), int(3*b), int((x+12)*b), int(27*b), colorSuccess, 3)
	}
	if n := greenCount("copied"); n < 40 {
		t.Errorf("copy button has %d pixels of the success color after copying, want the green check pill", n)
	}
	macguitest.Settle(1600 * time.Millisecond)
	if n := greenCount("copied-after-1.6s"); n != 0 {
		t.Errorf("copy button still has %d success-colored pixels 1.6s after copying, want the feedback gone", n)
	}
}

// pngPixelsPerMeter는 PNG의 pHYs 청크에 적힌 가로 해상도(미터당 픽셀)를 돌려준다. 없으면 0이다.
func pngPixelsPerMeter(data []byte) uint32 {
	for off := 8; off+12 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[off:]))
		if string(data[off+4:off+8]) == "pHYs" && n >= 4 && off+12 <= len(data) {
			return binary.BigEndian.Uint32(data[off+8:])
		}
		off += 12 + n
	}
	return 0
}

// 3b-2. 배율 2인 화면에서 찍은 그림을 복사하면 144dpi로 들어가, 문서에 붙여도 화면에서 본 크기가 된다.
func TestGUICopyKeepsRetinaResolution(t *testing.T) {
	macguitest.ClearPasteboard()
	t.Cleanup(macguitest.ClearPasteboard)
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	shot.Scale = 2 // 픽셀은 그대로 두고 배율만 바꾼다. 원래 크기는 픽셀 크기의 절반이 된다.
	_, win := e.open(shot)

	clickButton(t, win, btnCopy)
	data := macguitest.PasteboardPNG()
	if data == nil {
		t.Fatal("clipboard has no PNG after the copy button")
	}
	if bad, err := pngMismatch(data, shot, 2); err != nil || bad != 0 {
		t.Errorf("clipboard PNG: mismatch=%d err=%v, want every source pixel kept", bad, err)
	}
	// 144dpi는 미터당 5669픽셀이다.
	if ppm := pngPixelsPerMeter(data); ppm < 5668 || ppm > 5670 {
		t.Errorf("clipboard PNG has %d pixels per meter, want 5669 (144 dpi)", ppm)
	}
}

// 3c. 닫기 버튼: 창이 사라지고 창 수가 0이 되며 번호는 다시 쓰지 않는다. 닫힌 창에 늦게 온 입력은 무시된다.
// macOS는 닫은 창에 이벤트를 보내지 않으므로 늦은 입력은 처리 함수를 직접 불러 넣는다. Objective-C 쪽 창 표는
// 다음 실행 루프 차례에 비워지므로, 닫기 클릭과 늦은 입력을 같은 메인 스레드 차례에 넣어 복사할 그림이 아직
// 남아 있을 때 부른다.
func TestGUICloseButtonClosesWindow(t *testing.T) {
	macguitest.ClearPasteboard()
	t.Cleanup(macguitest.ClearPasteboard)
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)

	var handle uintptr
	macguitest.OnMain(func() {
		if w := windowByID(e.mgr, id); w != nil {
			handle = w.handle
		}
	})
	if handle == 0 {
		t.Fatalf("no window #%d", id)
	}
	x, y := buttonCenter(t, win.Frame.W, btnClose)
	clicked, closedByClick := false, false
	macguitest.OnMain(func() {
		clicked = macguitest.Click(win.Number, x, y, 1)
		// 늦은 입력도 닫기 버튼을 누르므로, 그 전에 클릭만으로 창이 닫혔는지 적어 둔다.
		closedByClick = windowByID(e.mgr, id) == nil && e.mgr.Count() == 0
		gtLateInput(handle, x, y)
		gtLateInput(handle, 100, 100)
	})
	if !clicked {
		t.Fatal("click on the close button failed")
	}
	if !closedByClick {
		t.Fatal("clicking the close button did not close the window")
	}
	waitPanels(t, 0)
	if got := e.countHistory(); len(got) != 2 || got[0] != 1 || got[1] != 0 {
		t.Errorf("window count callbacks = %v, want [1 0]", got)
	}
	if e.mgr.Count() != 0 || e.mgr.NextNumber() != 2 {
		t.Errorf("Count=%d NextNumber=%d, want 0 and 2", e.mgr.Count(), e.mgr.NextNumber())
	}
	// 닫힌 창에 온 입력으로는 아무 일도 없어야 한다.
	macguitest.Settle(150 * time.Millisecond)
	if macguitest.PasteboardPNG() != nil {
		t.Error("a closed window copied to the clipboard")
	}
	if got := e.countHistory(); len(got) != 2 {
		t.Errorf("window count callbacks after late input = %v, want no more calls", got)
	}
}

// 3d. 번호 리셋 버튼: 모든 창이 닫히고 다음 번호가 1이며 리셋 핸들러가 불린다. 핸들러가 없으면 직접 리셋한다.
func TestGUIResetButtonClosesAllAndRestartsNumbering(t *testing.T) {
	e := newEnv(t)
	var called atomic.Int32
	e.mgr.SetResetHandler(func() {
		called.Add(1)
		e.mgr.ResetNumbering()
	})
	shot := e.shot(400, 240, 100, 120)
	e.open(shot)
	_, win2 := e.open(e.shot(300, 200, 700, 300))
	if e.mgr.NextNumber() != 3 {
		t.Fatalf("NextNumber = %d, want 3", e.mgr.NextNumber())
	}

	clickButton(t, win2, btnReset)
	waitPanels(t, 0)
	if called.Load() != 1 {
		t.Errorf("reset handler called %d times, want 1", called.Load())
	}
	if e.mgr.Count() != 0 || e.mgr.NextNumber() != 1 {
		t.Errorf("Count=%d NextNumber=%d after reset, want 0 and 1", e.mgr.Count(), e.mgr.NextNumber())
	}
	if got := e.countHistory(); got[len(got)-1] != 0 {
		t.Errorf("last window count callback = %v, want 0", got)
	}
	if id, _ := e.open(shot); id != 1 {
		t.Errorf("window opened after the reset got #%d, want #1", id)
	}

	// 핸들러를 빼면 버튼이 ResetNumbering을 직접 부른다.
	e.mgr.SetResetHandler(nil)
	_, win := e.open(shot)
	clickButton(t, win, btnReset)
	waitPanels(t, 0)
	if called.Load() != 1 {
		t.Errorf("removed handler was called again (%d)", called.Load())
	}
	if e.mgr.NextNumber() != 1 {
		t.Errorf("NextNumber = %d after the default reset, want 1", e.mgr.NextNumber())
	}
}

// 4. ⌘C, ⌘W를 keyDown: 경로로 보낸다. 한글 자판으로 눌러도 자판 위치로 같은 명령이 된다.
func TestGUIKeyboardShortcuts(t *testing.T) {
	macguitest.ClearPasteboard()
	t.Cleanup(macguitest.ClearPasteboard)
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	_, win := e.open(shot)
	t.Logf("key window=%v (a locked screen never gives this app a key window, so performKeyEquivalent: is not exercised)", win.Key)

	// 명령 키가 아니거나 보조 키가 더 붙은 조합은 무시한다.
	macguitest.Key(win.Number, macguitest.KeyC, "c", 0)
	macguitest.Key(win.Number, macguitest.KeyC, "c", macguitest.Command|macguitest.Shift)
	macguitest.Key(win.Number, macguitest.KeyW, "w", macguitest.Command|macguitest.Option)
	macguitest.Key(win.Number, macguitest.KeyA, "a", macguitest.Command)
	macguitest.Settle(100 * time.Millisecond)
	if macguitest.PasteboardPNG() != nil {
		t.Error("clipboard got an image from a key other than ⌘C")
	}
	if visiblePanels() != 1 {
		t.Fatal("window closed by a key other than ⌘W")
	}

	if !macguitest.Key(win.Number, macguitest.KeyC, "c", macguitest.Command) {
		t.Fatal("key event failed")
	}
	data := macguitest.PasteboardPNG()
	if data == nil {
		t.Fatal("⌘C did not put a PNG on the clipboard (keyDown: did not reach the capture view)")
	}
	if bad, err := pngMismatch(data, shot, 2); err != nil || bad != 0 {
		t.Errorf("⌘C clipboard PNG: mismatch=%d err=%v", bad, err)
	}

	macguitest.ClearPasteboard()
	macguitest.Key(win.Number, macguitest.KeyC, "ㅊ", macguitest.Command)
	if macguitest.PasteboardPNG() == nil {
		t.Error("⌘C with a Korean layout (keyCode 8, character ㅊ) did not copy")
	}

	macguitest.Key(win.Number, macguitest.KeyW, "ㅈ", macguitest.Command)
	waitPanels(t, 0)

	_, win2 := e.open(shot)
	macguitest.Key(win2.Number, macguitest.KeyW, "w", macguitest.Command)
	waitPanels(t, 0)
	if e.mgr.Count() != 0 {
		t.Errorf("Count = %d after ⌘W, want 0", e.mgr.Count())
	}
}

// edgeCase는 가장자리 끌기 한 가지다. press는 누르는 점의 위치를 창 크기에서 구한다.
type edgeCase struct {
	name   string
	edge   int
	press  func(w, h float64) (float64, float64)
	dx, dy float64
}

var edgeCases = []edgeCase{
	{"right grow", edgeRight, func(w, h float64) (float64, float64) { return w - 2, h / 2 }, 100, 0},
	{"right shrink", edgeRight, func(w, h float64) (float64, float64) { return w - 2, h / 2 }, -1000, 0},
	{"left grow", edgeLeft, func(w, h float64) (float64, float64) { return 1, h / 2 }, -80, 0},
	{"left shrink", edgeLeft, func(w, h float64) (float64, float64) { return 1, h / 2 }, 1000, 0},
	{"bottom grow", edgeBottom, func(w, h float64) (float64, float64) { return w / 2, h - 2 }, 0, 80},
	{"bottom shrink", edgeBottom, func(w, h float64) (float64, float64) { return w / 2, h - 2 }, 0, -1000},
	{"top grow", edgeTop, func(w, h float64) (float64, float64) { return w / 3, 1 }, 0, -40},
	{"top shrink", edgeTop, func(w, h float64) (float64, float64) { return w / 3, 1 }, 0, 1000},
	{"bottom-right grow", edgeBottomRight, func(w, h float64) (float64, float64) { return w - 2, h - 2 }, 60, 60},
	{"bottom-right shrink", edgeBottomRight, func(w, h float64) (float64, float64) { return w - 2, h - 2 }, -1000, -1000},
	{"top-left grow", edgeTopLeft, func(w, h float64) (float64, float64) { return 1, 1 }, -50, -30},
	{"top-left shrink", edgeTopLeft, func(w, h float64) (float64, float64) { return 1, 1 }, 1000, 1000},
	{"top-right grow", edgeTopRight, func(w, h float64) (float64, float64) { return w - 2, 1 }, 50, -30},
	{"bottom-left grow", edgeBottomLeft, func(w, h float64) (float64, float64) { return 1, h - 2 }, -50, 40},
}

// dragEdge는 Go 처리 함수에 화면 좌표를 직접 넣어 가장자리를 끈다. 눌렀을 때 크기 조절이 시작됐는지를 돌려준다.
func dragEdge(e *env, id int, c edgeCase) (started int, ended bool) {
	macguitest.OnMain(func() {
		w := windowByID(e.mgr, id)
		if w == nil {
			started = -1
			return
		}
		fr := w.frame()
		x, y := c.press(fr.width(), fr.height())
		sx, sy := fr.Left+x, fr.Top+y
		w.mouseDown(x, y, 1, sx, sy, false)
		started = w.sizingEdge
		const steps = 5
		for i := 1; i <= steps; i++ {
			f := float64(i) / steps
			w.mouseDragged(x+c.dx*f, y+c.dy*f, sx+c.dx*f, sy+c.dy*f, false)
		}
		w.mouseUp(x+c.dx, y+c.dy, false)
		ended = w.sizingEdge == edgeNone
	})
	return started, ended
}

// dirSign은 가장자리를 바깥쪽으로 끄는 방향의 가로 부호다(왼쪽 가장자리는 왼쪽이 바깥이다).
func dirSign(edge int) float64 {
	if edge == edgeLeft {
		return -1
	}
	return 1
}

func (c edgeCase) fixedLeft() bool {
	switch c.edge {
	case edgeRight, edgeTop, edgeBottom, edgeTopRight, edgeBottomRight:
		return true
	}
	return false
}

func (c edgeCase) fixedRight() bool {
	switch c.edge {
	case edgeLeft, edgeTopLeft, edgeBottomLeft:
		return true
	}
	return false
}

func (c edgeCase) fixedTop() bool {
	switch c.edge {
	case edgeLeft, edgeRight, edgeBottom, edgeBottomLeft, edgeBottomRight:
		return true
	}
	return false
}

func (c edgeCase) fixedBottom() bool {
	switch c.edge {
	case edgeTop, edgeTopLeft, edgeTopRight:
		return true
	}
	return false
}

// 5a. 가장자리 크기 조절은 그림 비율과 최소 크기를 지키고 반대쪽 가장자리를 고정한다.
func TestGUIEdgeResizeKeepsAspectAndMinimum(t *testing.T) {
	for _, img := range []struct {
		name string
		w, h int
	}{{"standard", 400, 240}, {"wide", 600, 50}, {"tall", 60, 500}} {
		for _, c := range edgeCases {
			t.Run(img.name+"/"+c.name, func(t *testing.T) {
				e := newEnv(t)
				shot := e.shot(img.w, img.h, 260, 220)
				id, win := e.open(shot)
				before := quartzFrame(win)
				started, ended := dragEdge(e, id, c)
				if started != c.edge {
					t.Fatalf("pressing the %s point started sizing edge %d, want %d", c.name, started, c.edge)
				}
				if !ended {
					t.Fatal("sizing did not end after the mouse went up")
				}
				after := quartzFrame(liveWindow(t, win.Number))
				t.Logf("%v -> %v (image %v pt)", before, after, shot.PointWidth())

				if after.width() < minWinWidth-0.01 || after.height() < headerHeight+minImageHeight+borderWidth-0.01 {
					t.Errorf("frame %v is smaller than the minimum %v×%v", after, minWinWidth, headerHeight+minImageHeight+borderWidth)
				}
				if c.fixedLeft() && !near(after.Left, before.Left) {
					t.Errorf("left edge moved: %v -> %v", before.Left, after.Left)
				}
				if c.fixedRight() && !near(after.Right, before.Right) {
					t.Errorf("right edge moved: %v -> %v", before.Right, after.Right)
				}
				if c.fixedTop() && !near(after.Top, before.Top) {
					t.Errorf("top edge moved: %v -> %v", before.Top, after.Top)
				}
				if c.fixedBottom() && !near(after.Bottom, before.Bottom) {
					t.Errorf("bottom edge moved: %v -> %v", before.Bottom, after.Bottom)
				}

				// 그림이 최소 창 너비를 채울 만큼 넓고 최소 창 크기에 묶이지 않았다면 그림 영역의 비율이 원본과 같아야 한다.
				// 좁은 그림은 최소 창 너비 때문에 양옆에 여백이 생기므로 아래에서 따로 본다.
				availW := after.width() - 2*borderWidth
				availH := after.height() - headerHeight - borderWidth
				atMinW := after.width() <= minWinWidth+0.01
				atMinH := after.height() <= headerHeight+minImageHeight+borderWidth+0.01
				narrow := shot.PointWidth()+2*borderWidth < minWinWidth
				if !narrow && !atMinW && !atMinH {
					wantH := availW * shot.PointHeight() / shot.PointWidth()
					if math.Abs(availH-wantH) > 1.01 {
						t.Errorf("image area %v×%v has aspect off from %v×%v (want height %.2f)", availW, availH, shot.PointWidth(), shot.PointHeight(), wantH)
					}
				}
				if narrow && (c.edge == edgeLeft || c.edge == edgeRight) && c.dx*dirSign(c.edge) > 0 {
					// 양옆 여백만 늘어나고 그림 크기는 그대로다.
					dst := computeImageDestRect(after.width(), after.height(), shot.PointWidth(), shot.PointHeight(), headerHeight, borderWidth)
					if !near(dst.height(), shot.PointHeight()) {
						t.Errorf("widening a narrow window changed the image height to %v, want %v", dst.height(), shot.PointHeight())
					}
				}

				snap, err := macguitest.Snapshot(win.Number, false)
				if err != nil {
					t.Fatal(err)
				}
				if img.name == "standard" && (c.name == "bottom-right grow" || c.name == "bottom-right shrink" || c.name == "top-left grow") {
					macguitest.SavePNG(t, "resized", snap)
				}
				lay, backing := paintFor(liveWindow(t, win.Number), snap, shot, id)
				if lay.image.width()*backing < 10 || lay.image.height()*backing < 10 {
					t.Logf("image area %v is too small to compare pixels", lay.image)
					return
				}
				checkImageArea(t, snap, shot, lay, backing)
			})
		}
	}
}

// 5a-2. 위쪽 가장자리나 모서리를 끌어 창이 화면 위로 넘치게 키워도, 마우스를 떼면 캡션이 메뉴 막대 아래에 있다.
func TestGUIResizePastTheTopKeepsCaptionReachable(t *testing.T) {
	for _, c := range []edgeCase{
		{"top-right wide", edgeTopRight, func(w, h float64) (float64, float64) { return w - 2, 1 }, 700, 0},
		{"top up", edgeTop, func(w, h float64) (float64, float64) { return w / 3, 1 }, 0, -600},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			shot := e.shot(400, 400, 260, 120)
			id, win := e.open(shot)
			before := quartzFrame(win)
			var dragged rect
			macguitest.OnMain(func() {
				w := windowByID(e.mgr, id)
				x, y := c.press(before.width(), before.height())
				sx, sy := before.Left+x, before.Top+y
				w.mouseDown(x, y, 1, sx, sy, false)
				w.mouseDragged(x+c.dx, y+c.dy, sx+c.dx, sy+c.dy, false)
				dragged = w.frame()
				w.mouseUp(x+c.dx, y+c.dy, false)
			})
			top := macguitest.QuartzRect(e.screen.Visible).Y
			// 창이 커진 만큼 위로 갔다면 화면 위로 넘쳤어야 시험이 된다.
			if grown := dragged.height() - before.height(); before.Top-grown >= top {
				t.Fatalf("the drag grew the window by only %v; this test must push the caption past the top (%v)", grown, top)
			}
			after := quartzFrame(liveWindow(t, win.Number))
			if !near(after.Top, top) {
				t.Errorf("window top = %v after the drag, want %v (just below the menu bar)", after.Top, top)
			}
			if !near(after.width(), dragged.width()) || !near(after.height(), dragged.height()) || !near(after.Left, dragged.Left) {
				t.Errorf("window = %v after the drag, want %v moved down without resizing", after, dragged)
			}
		})
	}
}

// 5b. 캡션 빈자리를 더블클릭하면 처음 크기로 돌아간다.
func TestGUICaptionDoubleClickRestoresInitialSize(t *testing.T) {
	for _, img := range []struct {
		name string
		w, h int
	}{{"natural", 400, 240}, {"small", 100, 60}} {
		t.Run(img.name, func(t *testing.T) {
			e := newEnv(t)
			shot := e.shot(img.w, img.h, 260, 220)
			id, win := e.open(shot)
			initial := quartzFrame(win)

			grow := edgeCase{"grow", edgeBottomRight, func(w, h float64) (float64, float64) { return w - 2, h - 2 }, 120, 70}
			if started, _ := dragEdge(e, id, grow); started != edgeBottomRight {
				t.Fatalf("sizing did not start (%d)", started)
			}
			grown := quartzFrame(liveWindow(t, win.Number))
			if sameRect(grown, initial) {
				t.Fatalf("the drag did not change the window size: %v", grown)
			}

			// 두 번째 누름(clickCount 2)만 보낸다. 첫 누름은 창 서버에 창 옮기기를 맡기므로 보내지 않는다.
			doubleClick := func() {
				if !macguitest.Mouse(win.Number, macguitest.LeftDown, 20, 15, 2, 0) || !macguitest.Mouse(win.Number, macguitest.LeftUp, 20, 15, 2, 0) {
					t.Fatal("double click failed")
				}
			}
			doubleClick()
			restored := quartzFrame(liveWindow(t, win.Number))
			if !near(restored.width(), initial.width()) || !near(restored.height(), initial.height()) {
				t.Errorf("size after the double click = %v×%v, want the initial %v×%v", restored.width(), restored.height(), initial.width(), initial.height())
			}
			macguitest.SavePNG(t, "restored", mustSnapshot(t, win.Number))

			// 한 번 더 더블클릭해도 창이 옮겨지지 않는다.
			doubleClick()
			again := quartzFrame(liveWindow(t, win.Number))
			if !sameRect(again, restored) {
				t.Errorf("a second double click moved the window: %v -> %v", restored, again)
			}
		})
	}
}

func mustSnapshot(t *testing.T, num int) *image.RGBA {
	t.Helper()
	snap, err := macguitest.Snapshot(num, false)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// 6. 창 두 개를 열면 번호가 #1, #2이고 제목에 들어간다. 먼저 연 창을 닫아도 번호는 다시 쓰지 않는다.
func TestGUITwoWindowsAreNumbered(t *testing.T) {
	e := newEnv(t)
	shot1 := e.shot(400, 240, 80, 120)
	shot2 := e.shot(400, 240, 560, 380)
	id1, win1 := e.open(shot1)
	id2, win2 := e.open(shot2)
	if id1 != 1 || id2 != 2 {
		t.Fatalf("numbers = #%d, #%d, want #1, #2", id1, id2)
	}
	if got := e.countHistory(); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("window count callbacks = %v, want [1 2]", got)
	}
	if calls := e.sinkCalls(); len(calls) != 2 || calls[0].id != 1 || calls[1].id != 2 {
		t.Errorf("ImageSink calls = %+v, want #1 then #2", calls)
	}

	// 창이 가진 번호가 제목에 쓰이는지, 그리고 그려진 제목이 서로 다른지 본다.
	var titles [2]string
	macguitest.OnMain(func() {
		for i, id := range []int{id1, id2} {
			if w := windowByID(e.mgr, id); w != nil {
				lay := computePaintLayout(paintInput{
					viewW: 404, viewH: 304, backingScale: 2, id: w.id, capturedAt: w.capturedAt, pixW: w.pixW, pixH: w.pixH,
					ptW: w.ptW, ptH: w.ptH, shotScale: w.shotScale, canReset: true,
				})
				titles[i] = lay.title
			}
		}
	})
	t.Logf("titles: %q, %q", titles[0], titles[1])
	if titles[0] == "" || titles[1] == "" || titles[0][:2] != "#1" || titles[1][:2] != "#2" {
		t.Errorf("titles = %q, %q, want them to start with #1 and #2", titles[0], titles[1])
	}

	// 화면이 잠기지 않은 맥에서는 뒤에 연 창이 키 창이 되어 두 창의 포커스 색이 다르다. 번호가 다르게 그려졌는지만
	// 보도록 두 창을 같은 포커스 상태로 맞춘다.
	macguitest.OnMain(func() {
		for _, id := range []int{id1, id2} {
			if w := windowByID(e.mgr, id); w != nil {
				w.focused = true
				w.invalidate()
			}
		}
	})
	snap1 := snapshotWindow(t, "window-1", win1, shot1, id1, false)
	snap2 := snapshotWindow(t, "window-2", win2, shot2, id2, false)
	lay, backing := paintFor(win1, snap1, shot1, id1)
	tr := lay.titleRect
	diff := 0
	for y := int(tr.Top * backing); y < int(tr.Bottom*backing); y++ {
		for x := int(tr.Left * backing); x < int(tr.Right*backing); x++ {
			if snapPixel(snap1, x, y) != snapPixel(snap2, x, y) {
				diff++
			}
		}
	}
	if diff < 10 {
		t.Errorf("only %d title pixels differ between window #1 and #2, want different numbers drawn", diff)
	}

	// 먼저 연 창을 닫아도 번호는 이어진다.
	clickButton(t, win1, btnClose)
	waitPanels(t, 1)
	if id3, _ := e.open(e.shot(300, 200, 200, 500)); id3 != 3 {
		t.Errorf("window opened after closing #1 got #%d, want #3", id3)
	}
	if e.mgr.Count() != 2 {
		t.Errorf("Count = %d, want 2", e.mgr.Count())
	}
}

// 호버: 버튼 위로 마우스가 올라가면 알약이 그려지고, 잠시 뒤 툴팁 창이 뜨며, 버튼 밖으로 나가면 사라진다.
func TestGUIHoverShowsPillAndTooltip(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	_, win := e.open(shot)

	// 합성한 mouseMoved 이벤트는 추적 영역을 거치지 않아 뷰에 닿지 않으므로, 추적 영역이 부르는 Go 처리 함수를 바로 부른다.
	moveTo := func(x, y float64) {
		macguitest.OnMain(func() {
			if w := windowByID(e.mgr, 1); w != nil {
				w.mouseMoved(x, y)
			}
		})
	}
	x, y := buttonCenter(t, win.Frame.W, btnCopy)
	moveTo(x, y)
	snap := mustSnapshot(t, win.Number)
	macguitest.SavePNG(t, "hover-copy", snap)
	b := float64(snap.Bounds().Dx()) / win.Frame.W
	if n := countColor(snap, int((x-12)*b), int(3*b), int((x+12)*b), int(27*b), colorPillHover, 2); n < 40 {
		t.Errorf("hovered copy button has %d pixels of the hover pill color, want the pill drawn", n)
	}

	var tipNum int
	macguitest.WaitUntil(t, 3*time.Second, "the tooltip window", func() bool {
		for _, w := range macguitest.Windows() {
			if w.Visible && w.Level == tooltipLevel {
				tipNum = w.Number
				return true
			}
		}
		return false
	})
	if tip, err := macguitest.Snapshot(tipNum, false); err == nil {
		macguitest.SavePNG(t, "tooltip", tip)
	}

	// 버튼이 없는 제목 자리로 옮기면 툴팁이 사라지고 알약도 없어진다.
	moveTo(30, 15)
	macguitest.WaitUntil(t, 2*time.Second, "the tooltip to hide", func() bool {
		for _, w := range macguitest.Windows() {
			if w.Number == tipNum && w.Visible {
				return false
			}
		}
		return true
	})
	snap = mustSnapshot(t, win.Number)
	if n := countColor(snap, int((x-12)*b), int(3*b), int((x+12)*b), int(27*b), colorPillHover, 2); n != 0 {
		t.Errorf("copy button still has %d hover pill pixels after the mouse left it", n)
	}
}

// 키 창을 잃은 창은 캡션이 덜 진한 색과 흐린 제목으로 바뀐다.
func TestGUIUnfocusedWindowDimsCaption(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	_, win := e.open(shot)
	macguitest.OnMain(func() {
		if w := windowByID(e.mgr, 1); w != nil {
			w.focused = false
			w.invalidate()
		}
	})
	snap := mustSnapshot(t, win.Number)
	macguitest.SavePNG(t, "unfocused", snap)
	b := float64(snap.Bounds().Dx()) / win.Frame.W
	if c := snapPixel(snap, int(5*b), int(15*b)); !closeColor(c, colorCaptionUnfocused, 3) {
		t.Errorf("caption background = %v, want the unfocused color %v", c, colorCaptionUnfocused)
	}
	lay, _ := paintFor(win, snap, shot, 1)
	tr := lay.titleRect
	if n := countColor(snap, int(tr.Left*b), int(tr.Top*b), int(tr.Right*b), int(tr.Bottom*b), colorTitleUnfocused, 40); n < 15 {
		t.Errorf("title area has %d pixels near the unfocused title color %v, want the dimmed title", n, colorTitleUnfocused)
	}
	if n := countColor(snap, int(tr.Left*b), int(tr.Top*b), int(tr.Right*b), int(tr.Bottom*b), colorTitleFocused, 3); n != 0 {
		t.Errorf("title area has %d pixels of the focused title color after losing focus", n)
	}
}

// 툴팁이 떠 있는 동안 창이 닫혀도 툴팁이 남지 않는다.
func TestGUIClosingWindowHidesItsTooltip(t *testing.T) {
	e := newEnv(t)
	_, win := e.open(e.shot(400, 240, 120, 160))
	x, y := buttonCenter(t, win.Frame.W, btnClose)
	macguitest.OnMain(func() {
		if w := windowByID(e.mgr, 1); w != nil {
			w.mouseMoved(x, y)
		}
	})
	tooltipVisible := func() bool {
		for _, w := range macguitest.Windows() {
			if w.Visible && w.Level == tooltipLevel {
				return true
			}
		}
		return false
	}
	macguitest.WaitUntil(t, 3*time.Second, "the tooltip window", tooltipVisible)
	macguitest.Key(win.Number, macguitest.KeyW, "w", macguitest.Command)
	waitPanels(t, 0)
	if tooltipVisible() {
		t.Error("the tooltip stayed on screen after its window closed")
	}
}
