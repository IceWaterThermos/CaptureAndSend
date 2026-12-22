//go:build darwin && guitest

package macrecorder

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 이 파일은 카드 창의 화면 테스트다. build/macos/guitest.sh로 로그인 세션에서 돌린다. 창을 실제로 끄는 일은 창 서버가
// 눌린 마우스 단추를 보고 맡으므로, 캡션을 누르면 맡기고 다른 곳을 누르면 맡기지 않는지만 시험한다. 키 창에서만 도는
// performKeyEquivalent: 대신 keyDown: 경로로 키를 시험한다. 호버는 추적 영역이 부르는 처리 함수를 바로 부른다.

const cardPanelClass = "MRCardPanel"

// cardThumbColor는 w×h 첫 장면의 픽셀 (x, y) 색이다. 빨강은 오른쪽으로, 초록은 아래로 갈수록 커지고 파랑은 일정하다.
func cardThumbColor(x, y, w, h float64) (r, g, b float64) {
	return x * 255 / w, y * 255 / h, 90
}

func newCardThumb(w, h int) []byte {
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := cardThumbColor(float64(x)+0.5, float64(y)+0.5, float64(w), float64(h))
			i := (y*w + x) * 4
			pix[i], pix[i+1], pix[i+2], pix[i+3] = byte(r), byte(g), byte(b), 255
		}
	}
	return pix
}

// cardVisibleArea는 주 화면에서 메뉴 막대와 Dock을 뺀 영역(Quartz 좌표)이다.
func cardVisibleArea(t *testing.T) rect {
	t.Helper()
	screens := macguitest.Screens()
	if len(screens) == 0 {
		t.Fatal("no screen")
	}
	q := macguitest.QuartzRect(screens[0].Visible)
	return rect{q.X, q.Y, q.W, q.H}
}

// newTestClip은 임시 폴더에 빈 영상 파일이 있는 w×h 클립을 만든다.
func newTestClip(t *testing.T, id, w, h int) *Clip {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	vis := cardVisibleArea(t)
	return &Clip{
		ID: id, FilePath: path, CapturedAt: time.Date(2026, 12, 22, 15, 4, 5, 0, time.Local), Width: w, Height: h,
		Duration: 3200 * time.Millisecond, Thumb: newCardThumb(w, h),
		Region: rect{vis.X + 60, vis.Y + 40, float64(w) / 2, float64(h) / 2},
	}
}

// cardEnv는 화면에 뜬 카드 하나와 그 카드가 닫힌 횟수다.
type cardEnv struct {
	t      *testing.T
	card   *card
	num    int // 창 번호
	closed int // 메인 스레드에서만 읽고 쓴다
}

func showCard(t *testing.T, clip *Clip, used []point) *cardEnv {
	t.Helper()
	e := &cardEnv{t: t}
	before := map[int]bool{}
	for _, w := range macguitest.VisibleWindows(cardPanelClass) {
		before[w.Number] = true
	}
	var err error
	macguitest.OnMain(func() {
		gtCardOpened, gtCardBeeps = nil, 0
		e.card, err = openCard(clip, used, func(c *card) {
			if c == e.card {
				e.closed++
			}
		})
	})
	if err != nil {
		t.Fatalf("openCard: %v", err)
	}
	t.Cleanup(func() { macguitest.OnMain(e.card.close) })
	for _, w := range macguitest.VisibleWindows(cardPanelClass) {
		if !before[w.Number] {
			e.num = w.Number
			return e
		}
	}
	t.Fatal("no new card window is visible")
	return nil
}

func (e *cardEnv) window() macguitest.Window {
	e.t.Helper()
	for _, w := range macguitest.Windows() {
		if w.Number == e.num {
			return w
		}
	}
	e.t.Fatalf("window %d does not exist", e.num)
	return macguitest.Window{}
}

func (e *cardEnv) frame() rect {
	q := macguitest.QuartzRect(e.window().Frame)
	return rect{q.X, q.Y, q.W, q.H}
}

func (e *cardEnv) center(btn int) (float64, float64) {
	r := e.card.metrics.buttonRect(btn)
	return r.X + r.W/2, r.Y + r.H/2
}

func (e *cardEnv) click(btn int) {
	x, y := e.center(btn)
	macguitest.Click(e.num, x, y, 1)
}

func (e *cardEnv) snapshot(name string) (*image.RGBA, float64) {
	e.t.Helper()
	img, err := macguitest.Snapshot(e.num, false)
	if err != nil {
		e.t.Fatal(err)
	}
	macguitest.SavePNG(e.t, name, img)
	return img, float64(img.Bounds().Dx()) / e.card.metrics.winW
}

func (e *cardEnv) expectOpened(what string, want int) {
	e.t.Helper()
	var got []string
	macguitest.OnMain(func() { got = append(got, gtCardOpened...) })
	if len(got) != want {
		e.t.Fatalf("%s: opened %d files, want %d", what, len(got), want)
	}
	for _, path := range got {
		if path != e.card.clip.FilePath {
			e.t.Fatalf("%s: opened %q, want %q", what, path, e.card.clip.FilePath)
		}
	}
}

// expectClosed는 카드가 닫혔고 onClosed가 한 번만 불렸으며 파일이 남아 있는지 본다.
func (e *cardEnv) expectClosed(what string) {
	e.t.Helper()
	macguitest.OnMain(e.card.close) // 닫힌 카드를 다시 닫아도 onClosed는 늘지 않는다
	macguitest.Settle(100 * time.Millisecond)
	closed, state, open := 0, false, true
	macguitest.OnMain(func() { closed, state, open = e.closed, e.card.closed, cards[e.card.handle] != nil })
	if closed != 1 || !state || open {
		e.t.Fatalf("%s: onClosed ran %d times, closed=%v, still registered=%v; want 1, true, false", what, closed, state, open)
	}
	for _, w := range macguitest.VisibleWindows(cardPanelClass) {
		if w.Number == e.num {
			e.t.Fatalf("%s: the card window is still visible", what)
		}
	}
	if _, err := os.Stat(e.card.clip.FilePath); err != nil {
		e.t.Fatalf("%s: the card must not delete the clip file: %v", what, err)
	}
}

func cardPixel(img *image.RGBA, x, y float64) cardColor {
	c := img.RGBAAt(int(x), int(y))
	return cardColor(c.R)<<16 | cardColor(c.G)<<8 | cardColor(c.B)
}

func cardColorNear(a, b cardColor, tol float64) bool {
	for shift := 0; shift <= 16; shift += 8 {
		if math.Abs(float64(a>>shift&0xFF)-float64(b>>shift&0xFF)) > tol {
			return false
		}
	}
	return true
}

func countCardPixels(img *image.RGBA, r rect, scale float64, c cardColor, tol float64) int {
	n := 0
	for y := math.Round(r.Y * scale); y < math.Round(r.bottom()*scale); y++ {
		for x := math.Round(r.X * scale); x < math.Round(r.right()*scale); x++ {
			if cardColorNear(cardPixel(img, x, y), c, tol) {
				n++
			}
		}
	}
	return n
}

// checkCardThumb은 첫 장면이 그림 자리를 위아래와 좌우가 바뀌지 않게, 같은 색으로 채우는지 본다.
func checkCardThumb(t *testing.T, img *image.RGBA, m cardMetrics, scale float64) {
	t.Helper()
	area, badge := m.imageRect(), m.badgeRect()
	checked := 0
	for y := area.Y + 2; y < area.bottom()-2; y += 7 {
		for x := area.X + 2; x < area.right()-2; x += 7 {
			if x > badge.X-2 && x < badge.right()+2 && y > badge.Y-2 && y < badge.bottom()+2 {
				continue
			}
			px, py := math.Floor(x*scale), math.Floor(y*scale)
			r, g, b := cardThumbColor((px+0.5)/scale-area.X, (py+0.5)/scale-area.Y, area.W, area.H)
			want := cardColor(r)<<16 | cardColor(g)<<8 | cardColor(b)
			if got := cardPixel(img, px, py); !cardColorNear(got, want, 5) {
				t.Fatalf("picture pixel at (%g, %g) = %06X, want about %06X", x, y, uint32(got), uint32(want))
			}
			checked++
		}
	}
	if checked < 100 {
		t.Fatalf("only %d picture pixels were checked", checked)
	}
}

func TestGUICardShowsFirstFrameAtRegion(t *testing.T) {
	clip := newTestClip(t, 7, 1280, 720)
	before := macguitest.AppIsActive()
	e := showCard(t, clip, nil)
	// 카드는 줄인 그림만 간직하므로 원본을 바꾸어도 모습이 그대로다.
	clear(clip.Thumb)

	w := e.window()
	if w.Key || macguitest.AppIsActive() != before {
		t.Errorf("the card took the focus: key=%v, app active=%v (before %v)", w.Key, macguitest.AppIsActive(), before)
	}
	if w.Level != macguitest.LevelNormal {
		t.Errorf("a new card has level %d, want %d", w.Level, macguitest.LevelNormal)
	}
	want := rect{clip.Region.X, clip.Region.Y, 362, 234}
	if fr := e.frame(); fr != want || e.card.origin != (point{want.X, want.Y}) {
		t.Errorf("card frame = %+v, origin = %+v, want %+v", fr, e.card.origin, want)
	}

	img, scale := e.snapshot("unpinned")
	m := e.card.metrics
	checkCardThumb(t, img, m, scale)
	if n := countCardPixels(img, m.titleRect(), scale, cardColorTitle, 40); n < 100 {
		t.Errorf("the title has %d bright pixels, want its text", n)
	}
	badge := m.badgeRect()
	if n := countCardPixels(img, badge, scale, cardColorBadgeBack, 2); float64(n) < 0.6*badge.W*badge.H*scale*scale {
		t.Errorf("the badge has %d background pixels, want most of %gx%g", n, badge.W, badge.H)
	}
	if n := countCardPixels(img, badge, scale, cardColorBadgeText, 40); n < 80 {
		t.Errorf("the badge has %d text pixels, want its text", n)
	}
	for _, p := range []point{{0.5, 120}, {m.winW - 0.5, 120}, {100, m.winH - 0.5}, {5, 5}} {
		if c := cardPixel(img, p.X*scale, p.Y*scale); c != cardColorBack {
			t.Errorf("border or caption pixel at %+v = %06X, want %06X", p, uint32(c), uint32(cardColorBack))
		}
	}
	for btn, c := range map[int]cardColor{cardBtnPin: cardColorPin, cardBtnPlay: cardColorPlay, cardBtnClose: cardColorClose} {
		if n := countCardPixels(img, m.buttonRect(btn), scale, c, 12); n < 10 {
			t.Errorf("button %d shows %d pixels of %06X, want its icon", btn, n, uint32(c))
		}
	}
}

func TestGUICardWithoutFirstFrame(t *testing.T) {
	clip := newTestClip(t, 123456, 100, 4000)
	clip.Thumb = nil
	clip.Duration = 15 * time.Second
	e := showCard(t, clip, nil)
	img, scale := e.snapshot("no-thumb")
	m := e.card.metrics
	if m.winW != 262 || m.winH != 351 {
		t.Fatalf("narrow card is %g×%g, want 262×351", m.winW, m.winH)
	}
	area := m.imageRect()
	above := rect{area.X, area.Y, area.W, m.badgeRect().Y - area.Y}
	if n, want := countCardPixels(img, above, scale, cardColorBack, 1), int(math.Round(above.W*scale)*math.Round(above.H*scale)); n != want {
		t.Errorf("%d of %d picture pixels are the plain background", n, want)
	}
	// 긴 제목은 고정 단추 앞에서 말줄임표로 끝난다.
	gap := rect{m.titleRect().right(), 0, cardTitleGap, cardCaptionHeight}
	if n, want := countCardPixels(img, gap, scale, cardColorBack, 1), int(gap.W*gap.H*scale*scale); n != want {
		t.Errorf("the title runs into the gap before the pin button (%d of %d pixels are background)", n, want)
	}
}

// 화면 전체를 녹화한 큰 첫 장면과, 카드보다 작은 첫 장면도 위아래가 맞게 자리를 채운다.
func TestGUICardScalesFirstFrame(t *testing.T) {
	for name, size := range map[string][2]int{"large": {5120, 2880}, "small": {64, 36}, "strip": {2400, 100}} {
		clip := newTestClip(t, 1, size[0], size[1])
		clip.Region = rect{clip.Region.X, clip.Region.Y, 300, 200}
		started := time.Now()
		e := showCard(t, clip, nil)
		t.Logf("%s: the card opened in %v", name, time.Since(started))
		img, scale := e.snapshot(name)
		if name == "small" {
			// 크게 늘인 그림은 가장자리 색이 고르므로 가운데 부근의 방향만 본다.
			top, bottom := cardPixel(img, 40*scale, 50*scale), cardPixel(img, 40*scale, 210*scale)
			left, right := cardPixel(img, 40*scale, 60*scale), cardPixel(img, 320*scale, 60*scale)
			if top>>8&0xFF >= bottom>>8&0xFF || left>>16 >= right>>16 {
				t.Errorf("small picture is flipped: top %06X bottom %06X left %06X right %06X", uint32(top), uint32(bottom), uint32(left), uint32(right))
			}
			continue
		}
		checkCardThumb(t, img, e.card.metrics, scale)
	}
}

func TestGUICardCascadesFromUsedPositions(t *testing.T) {
	first := showCard(t, newTestClip(t, 1, 640, 360), nil)
	second := showCard(t, newTestClip(t, 2, 640, 360), []point{first.card.origin})
	a, b := first.frame(), second.frame()
	if b.X != a.X+28 || b.Y != a.Y+28 {
		t.Fatalf("second card at (%g, %g), want 28 points right and down of (%g, %g)", b.X, b.Y, a.X, a.Y)
	}
	// 화면 오른쪽 아래 구석을 녹화해도 카드는 보이는 영역 안에 놓인다.
	clip := newTestClip(t, 3, 640, 360)
	vis := cardVisibleArea(t)
	clip.Region = rect{vis.right() - 50, vis.bottom() - 30, 50, 30}
	fr := showCard(t, clip, nil).frame()
	if fr.X < vis.X || fr.Y < vis.Y || fr.right() > vis.right() || fr.bottom() > vis.bottom() {
		t.Fatalf("card %+v leaves the visible area %+v", fr, vis)
	}
}

func TestGUICardPinAndUnpin(t *testing.T) {
	e := showCard(t, newTestClip(t, 1, 1280, 720), nil)
	// 누른 직후에는 마우스가 단추 위에 있어 호버 색이므로, 마우스를 내보낸 뒤 센다.
	pill := func(name string) int {
		macguitest.OnMain(e.card.mouseExited)
		img, scale := e.snapshot(name)
		return countCardPixels(img, e.card.metrics.buttonRect(cardBtnPin), scale, cardColorPinned, 2)
	}
	var joins bool
	macguitest.OnMain(func() { joins = gtCardJoinsFullScreen(e.num) })
	if !joins {
		t.Error("the card must be allowed to show over full-screen apps")
	}

	e.click(cardBtnPin)
	if n := pill("pinned"); !e.card.pinned || e.window().Level != macguitest.LevelFloating || n < 200 {
		t.Fatalf("after clicking pin: pinned=%v level=%d blue pixels=%d", e.card.pinned, e.window().Level, n)
	}
	e.click(cardBtnPin)
	if n := pill("unpinned"); e.card.pinned || e.window().Level != macguitest.LevelNormal || n != 0 {
		t.Fatalf("after clicking unpin: pinned=%v level=%d blue pixels=%d", e.card.pinned, e.window().Level, n)
	}
	macguitest.OnMain(func() { e.card.setPinned(true) })
	if !e.card.pinned || e.window().Level != macguitest.LevelFloating {
		t.Fatal("setPinned(true) must keep the card on top")
	}
	macguitest.OnMain(func() { e.card.setPinned(false) })
	if e.card.pinned || e.window().Level != macguitest.LevelNormal {
		t.Fatal("setPinned(false) must return the card to the normal level")
	}
}

func TestGUICardPlays(t *testing.T) {
	e := showCard(t, newTestClip(t, 1, 1280, 720), nil)
	var first bool
	macguitest.OnMain(func() { first = gtCardAcceptsFirstMouse(e.num) })
	if !first {
		t.Error("the first click on an inactive card must press its buttons")
	}
	e.click(cardBtnPlay)
	e.expectOpened("play button", 1)

	macguitest.Click(e.num, 60, 200, 1)
	e.expectOpened("single click on the picture", 1)
	macguitest.Click(e.num, 60, 200, 2)
	e.expectOpened("double-click on the picture", 2)
	macguitest.Click(e.num, 180, 131, 2)
	e.expectOpened("double-click on the badge", 3)
	macguitest.Click(e.num, 60, 15, 2)
	e.expectOpened("double-click on the title", 4)

	// 고정 단추를 빠르게 두 번 누르면 영상을 열지 않고 고정했다가 푼다.
	x, y := e.center(cardBtnPin)
	macguitest.Click(e.num, x, y, 1)
	macguitest.Click(e.num, x, y, 2)
	e.expectOpened("double-click on the pin button", 4)
	if e.card.pinned {
		t.Error("two clicks on the pin button must leave the card unpinned")
	}
}

func TestGUICardReportsUnplayableFile(t *testing.T) {
	e := showCard(t, newTestClip(t, 1, 1280, 720), nil)
	beeps := func() (n int) {
		macguitest.OnMain(func() { n = gtCardBeeps })
		return n
	}
	if err := os.Remove(e.card.clip.FilePath); err != nil {
		t.Fatal(err)
	}
	e.click(cardBtnPlay)
	e.expectOpened("missing file", 0)
	if n := beeps(); n != 1 {
		t.Fatalf("a missing file beeped %d times, want 1", n)
	}

	// 여는 앱이 없는 파일은 실제 경로로 열어 보아도 앱이 뜨지 않고 실패만 돌아온다.
	path := filepath.Join(t.TempDir(), "clip.mrcard-no-such-type")
	if err := os.WriteFile(path, []byte{0, 1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	macguitest.OnMain(func() { openInDefaultPlayer(1, path) })
	macguitest.WaitUntil(t, 10*time.Second, "the failure to open the file", func() bool { return gtCardBeeps == 2 })
	if e.card.closed || !e.window().Visible {
		t.Fatal("the card must stay open when the file cannot be played")
	}
}

func TestGUICardClosesOnce(t *testing.T) {
	x := 0
	for _, tc := range []struct {
		name  string
		close func(e *cardEnv)
	}{
		{"close button", func(e *cardEnv) { e.click(cardBtnClose) }},
		{"Esc", func(e *cardEnv) { macguitest.Key(e.num, macguitest.KeyEscape, "\x1b", 0) }},
		{"Command+W", func(e *cardEnv) { macguitest.Key(e.num, macguitest.KeyW, "w", macguitest.Command) }},
		{"Command+W with a Korean layout", func(e *cardEnv) { macguitest.Key(e.num, macguitest.KeyW, "ㅈ", macguitest.Command) }},
		{"close()", func(e *cardEnv) { macguitest.OnMain(e.card.close) }},
		{"AppKit", func(e *cardEnv) { macguitest.OnMain(func() { gtCardCloseByAppKit(e.num) }) }},
	} {
		x++
		e := showCard(t, newTestClip(t, x, 640, 360), nil)
		tc.close(e)
		e.expectClosed(tc.name)
		// 닫힌 카드에 늦게 온 호출은 아무 일도 하지 않는다.
		macguitest.OnMain(func() { e.card.setPinned(true) })
		if e.card.pinned {
			t.Errorf("%s: a closed card was pinned", tc.name)
		}
	}
	e := showCard(t, newTestClip(t, 9, 640, 360), nil)
	macguitest.Key(e.num, macguitest.KeyW, "w", 0)
	macguitest.Key(e.num, macguitest.KeyEscape, "\x1b", macguitest.Shift)
	if e.card.closed {
		t.Fatal("W without Command or Shift+Esc must not close the card")
	}
	macguitest.RepeatKey(e.num, macguitest.KeyEscape, "\x1b", 0)
	macguitest.RepeatKey(e.num, macguitest.KeyW, "w", macguitest.Command)
	if e.card.closed {
		t.Error("holding Esc or Command+W down must not close the card")
	}
}

func TestGUICardOpenFailureLeavesNothing(t *testing.T) {
	called := false
	var err error
	open := 0
	macguitest.OnMain(func() {
		_, err = openCard(nil, nil, func(*card) { called = true })
		open = len(cards)
	})
	if err == nil || called || open != 0 {
		t.Fatalf("openCard(nil): err=%v, onClosed called=%v, open cards=%d", err, called, open)
	}
}

func TestGUICardDragAndReleaseOutside(t *testing.T) {
	e := showCard(t, newTestClip(t, 1, 1280, 720), nil)
	drags := func() (n int) {
		macguitest.OnMain(func() { n = gtCardDragCount(e.card) })
		return n
	}
	macguitest.Click(e.num, 60, 15, 1)
	if n := drags(); n != 1 {
		t.Fatalf("pressing the title started %d window drags, want 1", n)
	}
	macguitest.Click(e.num, 60, 120, 1)
	if n := drags(); n != 1 {
		t.Fatal("pressing the picture must not drag the window")
	}

	// 단추를 누른 채 밖으로 나가 놓으면 아무 일도 없다.
	for _, btn := range []int{cardBtnPin, cardBtnPlay, cardBtnClose} {
		x, y := e.center(btn)
		macguitest.Drag(e.num, x, y, x, y+80, 3)
		macguitest.Drag(e.num, x, y, x-120, y, 3)
	}
	px, py := e.center(cardBtnPin)
	cx, cy := e.center(cardBtnClose)
	macguitest.Drag(e.num, px, py, cx, cy, 3)
	if n := drags(); n != 1 || e.card.pinned || e.card.closed || e.card.pressedBtn != cardBtnNone {
		t.Fatalf("releasing outside a button: drags=%d pinned=%v closed=%v pressed=%d", n, e.card.pinned, e.card.closed, e.card.pressedBtn)
	}
	e.expectOpened("releasing outside the play button", 0)

	// 옮긴 카드는 옮긴 자리에서 그대로 동작하고 처음 자리는 바뀌지 않는다.
	before, origin := e.frame(), e.card.origin
	macguitest.OnMain(func() { gtCardMoveWindow(e.num, 90, 50) })
	if fr := e.frame(); fr.X != before.X+90 || fr.Y != before.Y+50 || e.card.origin != origin {
		t.Fatalf("moved card at %+v (origin %+v), want 90 right and 50 down of %+v", fr, e.card.origin, before)
	}
	e.click(cardBtnPin)
	if !e.card.pinned {
		t.Error("the pin button must work after the card moved")
	}
}

func TestGUICardHoverAndTooltips(t *testing.T) {
	clip := newTestClip(t, 1, 1280, 720)
	e := showCard(t, clip, nil)
	move := func(x, y float64) { macguitest.OnMain(func() { e.card.mouseMoved(x, y) }) }
	expectTip := func(want string) {
		t.Helper()
		macguitest.WaitUntil(t, 3*time.Second, "tooltip "+want, func() bool { return gtCardTip() == want })
	}
	over := func(btn int) { move(e.center(btn)) }

	over(cardBtnPin)
	expectTip("Pin always on top")
	for _, w := range macguitest.Windows() {
		if w.Visible && w.Level == 101 { // NSPopUpMenuWindowLevel
			if img, err := macguitest.Snapshot(w.Number, false); err == nil {
				macguitest.SavePNG(t, "tooltip", img)
			}
			q := macguitest.QuartzRect(w.Frame)
			if top := e.frame().Y + cardCaptionHeight + cardTipGap; q.Y != top {
				t.Errorf("tooltip top = %g, want %g (just below the button)", q.Y, top)
			}
		}
	}
	img, scale := e.snapshot("hover-pin")
	if n := countCardPixels(img, e.card.metrics.buttonRect(cardBtnPin), scale, cardColorPill, 2); n < 200 {
		t.Errorf("the hovered pin button has %d pill pixels", n)
	}
	macguitest.OnMain(func() { e.card.setPinned(true) })
	expectTip("Unpin window")
	over(cardBtnPlay)
	expectTip("Play in the default video player")
	e.snapshot("hover-play")
	over(cardBtnClose)
	expectTip("Close and delete this clip")
	e.snapshot("hover-close")
	macguitest.OnMain(func() { e.card.mouseExited() })
	expectTip("")
	img, scale = e.snapshot("left")
	if n := countCardPixels(img, e.card.metrics.buttonRect(cardBtnClose), scale, cardColorCloseOver, 2); n != 0 {
		t.Errorf("the close button still shows %d hover pixels after the mouse left", n)
	}

	x, y := e.center(cardBtnPlay)
	macguitest.Mouse(e.num, macguitest.LeftDown, x, y, 1, 0)
	img, scale = e.snapshot("press-play")
	if n := countCardPixels(img, e.card.metrics.buttonRect(cardBtnPlay), scale, cardColorPillPress, 2); n < 200 {
		t.Errorf("the pressed play button has %d pill pixels", n)
	}
	macguitest.Mouse(e.num, macguitest.LeftUp, 60, 120, 1, 0)

	// 보관한 클립은 닫기 문구가 다르고, 카드를 닫으면 툴팁도 사라진다.
	macguitest.OnMain(func() { clip.Saved = true })
	over(cardBtnClose)
	expectTip("Close this card (the clip file is kept)")
	macguitest.OnMain(e.card.close)
	expectTip("")
}

func TestGUICardAccessibility(t *testing.T) {
	e := showCard(t, newTestClip(t, 12, 1280, 720), nil)
	read := func() (title string, buttons []gtCardAX) {
		macguitest.OnMain(func() { title, buttons = gtCardWindowTitle(e.num), gtCardButtons(e.num) })
		return title, buttons
	}
	press := func(index int) {
		macguitest.OnMain(func() { gtCardPress(e.num, index) })
	}
	title, buttons := read()
	if title != "CaptureAgent #12" {
		t.Errorf("window title = %q, want %q", title, "CaptureAgent #12")
	}
	if len(buttons) != 3 {
		t.Fatalf("the card exposes %d buttons, want 3", len(buttons))
	}
	for i, label := range []string{"Pin always on top", "Play video", "Close"} {
		b := buttons[i]
		if b.label != label || b.role != "AXButton" || b.frame != e.card.metrics.buttonRect(cardBtnPin+i) {
			t.Errorf("button %d = %+v, want %q (AXButton) at %+v", i, b, label, e.card.metrics.buttonRect(cardBtnPin+i))
		}
	}
	press(0)
	if _, buttons = read(); !e.card.pinned || buttons[0].label != "Unpin window" {
		t.Errorf("pressing the pin button: pinned=%v label=%q", e.card.pinned, buttons[0].label)
	}
	press(1)
	e.expectOpened("pressing the play button", 1)
	press(2)
	e.expectClosed("pressing the close button")
}
