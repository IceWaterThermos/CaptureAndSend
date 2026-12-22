package macrecorder

import (
	"testing"
	"time"
)

func TestHUDBarRect(t *testing.T) {
	// 메뉴 막대 25pt와 Dock 55pt를 뺀 1440×900 화면이다.
	work := rect{X: 0, Y: 25, W: 1440, H: 820}
	cases := []struct {
		name   string
		region rect
		work   rect
		x, y   float64
	}{
		{"above the region", rect{400, 300, 400, 200}, work, 475, 256},
		{"exactly enough room above", rect{400, 73, 400, 200}, work, 475, 29},
		{"no room above", rect{400, 72, 400, 200}, work, 475, 280},
		{"exactly enough room below", rect{400, 30, 400, 767}, work, 475, 805},
		{"no room below", rect{400, 30, 400, 768}, work, 475, 37},
		{"whole screen", rect{0, 0, 1440, 900}, work, 595, 37},
		{"inside the menu bar", rect{400, 0, 400, 10}, work, 475, 37},
		{"left edge", rect{0, 300, 40, 40}, work, 4, 256},
		{"right edge", rect{1400, 300, 40, 40}, work, 1186, 256},
		{"half points", rect{400.5, 300.5, 400.5, 200}, work, 476, 257},
		{"screen on the left", rect{-1000, 300, 400, 200}, rect{-1920, 0, 1920, 1080}, -925, 256},
		{"screen above", rect{400, -1080, 400, 200}, rect{0, -1080, 1920, 1080}, 475, -872},
	}
	for _, c := range cases {
		got := hudBarRect(c.region, c.work)
		if want := (rect{c.x, c.y, hudWidth, hudHeight}); got != want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, want)
		}
		if got.X < c.work.X+hudMargin || got.right() > c.work.right()-hudMargin ||
			got.Y < c.work.Y+hudMargin || got.bottom() > c.work.bottom()-hudMargin {
			t.Errorf("%s: bar %+v leaves the usable area %+v", c.name, got, c.work)
		}
	}
}

func TestHUDInnerRects(t *testing.T) {
	stop, label := hudStopRect(), hudLabelRect()
	if want := (rect{172, 5, 72, 26}); stop != want {
		t.Errorf("stop button = %+v, want %+v", stop, want)
	}
	if want := (rect{12, 0, 156, 36}); label != want {
		t.Errorf("label = %+v, want %+v", label, want)
	}
	if label.right() > stop.X {
		t.Errorf("label %+v overlaps the stop button %+v", label, stop)
	}
}

func TestHUDLabelText(t *testing.T) {
	const limit = 15 * time.Second
	cases := []struct {
		elapsed time.Duration
		want    string
	}{
		{-time.Second, "● REC  0.0s / 15s"},
		{0, "● REC  0.0s / 15s"},
		{3200 * time.Millisecond, "● REC  3.2s / 15s"},
		{limit, "● REC  15.0s / 15s"},
		{limit + 3*time.Second, "● REC  15.0s / 15s"},
	}
	for _, c := range cases {
		if got := hudLabelText(c.elapsed, limit); got != c.want {
			t.Errorf("hudLabelText(%v) = %q, want %q", c.elapsed, got, c.want)
		}
	}
}

func TestHUDLabelBeforeStart(t *testing.T) {
	h := &hud{maxDur: 15 * time.Second}
	if got := h.label(); got != "● REC  0.0s / 15s" {
		t.Errorf("label before the first frame = %q", got)
	}
	h.startedAt = time.Now().Add(-time.Minute)
	if got := h.label(); got != "● REC  15.0s / 15s" {
		t.Errorf("label after the limit = %q", got)
	}
}

func TestRecFrameRects(t *testing.T) {
	// 화면 두 대: 왼쪽 [-1920, 0)과 오른쪽 [0, 1920), 높이는 둘 다 1080.
	two := func(x, y float64) bool { return x >= -1920 && x < 1920 && y >= 0 && y < 1080 }
	one := func(x, y float64) bool { return x >= 0 && x < 1920 && y >= 0 && y < 1080 }
	none := func(x, y float64) bool { return false }
	cases := []struct {
		name         string
		region       rect
		onScreen     func(x, y float64) bool
		outer, inner rect
		drawn        bool
	}{
		// 화면 가운데 영역은 네 변 모두 바깥에 그려 녹화 화면을 가리지 않는다.
		{"middle", rect{100, 200, 400, 200}, two, rect{97, 197, 406, 206}, rect{100, 200, 400, 200}, true},
		// 위쪽이 화면 밖이면 위 변만 안쪽에 그린다. 왼쪽 변은 옆 화면에 그린다.
		{"top edge", rect{0, 0, 400, 300}, two, rect{-3, 0, 406, 303}, rect{0, 3, 400, 297}, true},
		{"whole right screen", rect{0, 0, 1920, 1080}, two, rect{-3, 0, 1923, 1080}, rect{0, 3, 1917, 1074}, true},
		{"whole single screen", rect{0, 0, 1920, 1080}, one, rect{0, 0, 1920, 1080}, rect{3, 3, 1914, 1074}, true},
		// 바깥에 1pt만 남아도 바깥에 그리고, 반 포인트만 남으면 안쪽에 그린다. 위와 아래의 판단이 같다.
		{"one point left", rect{100, 1, 400, 1078}, one, rect{97, -2, 406, 1084}, rect{100, 1, 400, 1078}, true},
		{"half a point left", rect{100, 0.5, 400, 1079}, one, rect{97, 0.5, 406, 1079}, rect{100, 3.5, 400, 1073}, true},
		// 안쪽 테두리가 영역을 다 덮을 만큼 영역이 작으면 안쪽에는 그리지 않는다.
		{"tiny region off screen", rect{0, 0, 5, 5}, none, rect{0, 0, 5, 5}, rect{0, 0, 5, 5}, false},
		{"tiny region in a corner", rect{0, 0, 3, 3}, one, rect{0, 0, 6, 6}, rect{0, 0, 3, 3}, true},
		{"empty region", rect{0, 0, 0, 100}, one, rect{0, 0, 0, 100}, rect{0, 0, 0, 100}, false},
	}
	for _, c := range cases {
		outer, inner, ok := recFrameRects(c.region, recFrameWidth, c.onScreen)
		if outer != c.outer || inner != c.inner || ok != c.drawn {
			t.Errorf("%s: got outer=%+v inner=%+v ok=%v, want outer=%+v inner=%+v ok=%v",
				c.name, outer, inner, ok, c.outer, c.inner, c.drawn)
		}
	}
	if _, _, ok := recFrameRects(rect{0, 0, 100, 100}, 0, one); ok {
		t.Error("zero thickness must not draw a frame")
	}
}

func TestRecFrameWindowRect(t *testing.T) {
	cases := []struct{ in, want rect }{
		{rect{97, 197, 406, 206}, rect{97, 197, 406, 206}},
		{rect{97.5, 197.5, 406, 206.5}, rect{97, 197, 407, 207}},
		{rect{-3.5, -0.5, 10, 10}, rect{-4, -1, 11, 11}},
	}
	for _, c := range cases {
		if got := recFrameWindowRect(c.in); got != c.want {
			t.Errorf("recFrameWindowRect(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
}
