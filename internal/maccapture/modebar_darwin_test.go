package maccapture

import (
	"testing"
	"time"
)

func TestModeBarLayout(t *testing.T) {
	for _, c := range []struct {
		name             string
		boundsW, inset   float64
		shotW, videoW    float64
		wantBarX, wantY  float64
		wantBarW, wantBH float64
	}{
		// 4 + (12+16+8+75+12) + 4 + (12+16+8+38+12) + 8+1+8 + 32 + 4 = 270
		{"보통 화면", 1440, 0, 75, 38, 585, 16, 270, 40},
		{"홀수 너비는 왼쪽 정수 자리로 맞춘다", 1441, 0, 75, 38, 585, 16, 270, 40},
		{"노치가 있으면 그만큼 내린다", 1512, 32, 75, 38, 621, 48, 270, 40},
		{"막대보다 좁은 화면은 왼쪽 끝에 붙인다", 200, 0, 75, 38, 0, 16, 270, 40},
	} {
		l := computeModeBarLayout(c.boundsW, c.inset, c.shotW, c.videoW)
		if want := (rectF{c.wantBarX, c.wantY, c.wantBarW, c.wantBH}); l.bar != want {
			t.Errorf("%s: bar = %+v, want %+v", c.name, l.bar, want)
			continue
		}
		x, y := c.wantBarX+4, c.wantY+4
		if want := (rectF{x, y, 123, 32}); l.screenshot != want {
			t.Errorf("%s: screenshot = %+v, want %+v", c.name, l.screenshot, want)
		}
		if want := (rectF{x + 127, y, 86, 32}); l.video != want {
			t.Errorf("%s: video = %+v, want %+v", c.name, l.video, want)
		}
		if want := (rectF{x + 221, y + 6, 1, 20}); l.sep != want {
			t.Errorf("%s: sep = %+v, want %+v", c.name, l.sep, want)
		}
		if want := (rectF{x + 230, y, 32, 32}); l.close != want {
			t.Errorf("%s: close = %+v, want %+v", c.name, l.close, want)
		}
		if hx, hy := l.hintOrigin(100); hx != c.wantBarX+85 || hy != c.wantY+40+8 {
			t.Errorf("%s: hint origin = (%v, %v), want (%v, %v)", c.name, hx, hy, c.wantBarX+85, c.wantY+48)
		}
	}
}

func TestModeBarHitTest(t *testing.T) {
	l := computeModeBarLayout(1440, 0, 75, 38)
	mid := func(r rectF) (float64, float64) { return r.X + r.W/2, r.Y + r.H/2 }
	for _, c := range []struct {
		name string
		r    rectF
		want modeBarPart
	}{
		{"Screenshot", l.screenshot, partScreenshot},
		{"Video", l.video, partVideo},
		{"닫기", l.close, partClose},
		{"구분선", l.sep, partBar},
		{"안쪽 여백", rectF{l.bar.X, l.bar.Y, 4, 4}, partBar},
		{"막대 위쪽", rectF{l.bar.X, 0, l.bar.W, l.bar.Y}, partNone},
		{"안내 알약 자리", rectF{l.bar.X, l.bar.Y + l.bar.H + 8, l.bar.W, 32}, partNone},
	} {
		if got := l.hitTest(mid(c.r)); got != c.want {
			t.Errorf("%s: hitTest = %v, want %v", c.name, got, c.want)
		}
	}
	// 오른쪽과 아래쪽 끝은 막대 밖이다.
	if got := l.hitTest(l.bar.X+l.bar.W, l.bar.Y+1); got != partNone {
		t.Errorf("오른쪽 끝: hitTest = %v, want partNone", got)
	}
	if got := l.hitTest(l.bar.X, l.bar.Y+l.bar.H); got != partNone {
		t.Errorf("아래쪽 끝: hitTest = %v, want partNone", got)
	}
}

func TestStartMode(t *testing.T) {
	if got := startMode(Options{}); got != ModeScreenshot {
		t.Errorf("startMode(영값) = %v, want ModeScreenshot", got)
	}
	if got := startMode(Options{InitialMode: ModeVideo, VideoAvailable: true}); got != ModeVideo {
		t.Errorf("startMode(Video) = %v, want ModeVideo", got)
	}
	if got := startMode(Options{InitialMode: ModeVideo}); got != ModeScreenshot {
		t.Errorf("startMode(고를 수 없는 Video) = %v, want ModeScreenshot", got)
	}
}

func TestModeAfterKeysAndButtons(t *testing.T) {
	for _, c := range []struct {
		key       int
		part      modeBarPart
		available bool
		cur, want Mode
	}{
		{1, partScreenshot, true, ModeVideo, ModeScreenshot},
		{9, partVideo, true, ModeScreenshot, ModeVideo},
		{9, partVideo, false, ModeScreenshot, ModeScreenshot},
		{53, partClose, true, ModeVideo, ModeVideo},
		{0, partNone, true, ModeVideo, ModeVideo},
	} {
		part := partForKey(c.key)
		if part != c.part {
			t.Errorf("partForKey(%d) = %v, want %v", c.key, part, c.part)
		}
		if got := modeAfter(c.cur, part, c.available); got != c.want {
			t.Errorf("modeAfter(%v, %v, %v) = %v, want %v", c.cur, part, c.available, got, c.want)
		}
	}
	if got := modeAfter(ModeVideo, partBar, true); got != ModeVideo {
		t.Errorf("막대 여백을 누르면 모드가 %v로 바뀐다", got)
	}
}

func TestHintText(t *testing.T) {
	const video = "Drag to record up to 15s  •  Esc or Right-click to cancel"
	for _, c := range []struct {
		part      modeBarPart
		mode      Mode
		limit     time.Duration
		available bool
		want      string
	}{
		{partNone, ModeScreenshot, 15 * time.Second, true, "Drag to capture  •  Esc or Right-click to cancel"},
		{partNone, ModeVideo, 15 * time.Second, true, video},
		{partNone, ModeVideo, 0, true, "Drag to record  •  Esc or Right-click to cancel"},
		{partScreenshot, ModeVideo, 15 * time.Second, true, "Screenshot mode  (S)"},
		{partVideo, ModeScreenshot, 15 * time.Second, true, "Video mode  (V)"},
		{partVideo, ModeScreenshot, 15 * time.Second, false, "Video is unavailable while a recording is running"},
		{partClose, ModeScreenshot, 15 * time.Second, true, "Cancel  (Esc)"},
	} {
		got := hintTextForPart(c.part, c.mode, c.limit, c.available)
		if got != c.want {
			t.Errorf("hintTextForPart(%v, %v) = %q, want %q", c.part, c.mode, got, c.want)
		}
		// Objective-C 쪽 문구 버퍼(128바이트, NUL 포함)에 들어가야 한다.
		if len(got) >= 128 {
			t.Errorf("문구 %q의 길이 %d바이트가 버퍼보다 길다", got, len(got))
		}
	}
}

func TestSelectable(t *testing.T) {
	for _, c := range []struct {
		p           pixelRect
		shot, video bool
	}{
		{pixelRect{W: 3, H: 100}, false, false},
		{pixelRect{W: 4, H: 4}, true, false},
		{pixelRect{W: 15, H: 100}, true, false},
		{pixelRect{W: 100, H: 15}, true, false},
		{pixelRect{W: 16, H: 16}, true, true},
		{pixelRect{W: 17, H: 17}, true, true},
		{pixelRect{}, false, false},
	} {
		if got := selectable(c.p, ModeScreenshot); got != c.shot {
			t.Errorf("selectable(%+v, ModeScreenshot) = %v, want %v", c.p, got, c.shot)
		}
		if got := selectable(c.p, ModeVideo); got != c.video {
			t.Errorf("selectable(%+v, ModeVideo) = %v, want %v", c.p, got, c.video)
		}
	}
}

func TestNewRegion(t *testing.T) {
	// 주 화면 왼쪽에 놓인 레티나 화면이다. 홀수 픽셀 크기는 왼쪽 위를 그대로 두고 짝수로 내린다.
	got := newRegion(7, -1512, -200, 2, pixelRect{X: 301, Y: 100, W: 641, H: 483})
	want := Region{DisplayID: 7, X: -1361.5, Y: -150, W: 320, H: 241, PixelX: 301, PixelY: 100, PixelW: 640, PixelH: 482, Scale: 2}
	if got != want {
		t.Errorf("newRegion = %+v, want %+v", got, want)
	}
	got = newRegion(1, 0, 0, 1, pixelRect{X: 10, Y: 20, W: 100, H: 50})
	want = Region{DisplayID: 1, X: 10, Y: 20, W: 100, H: 50, PixelX: 10, PixelY: 20, PixelW: 100, PixelH: 50, Scale: 1}
	if got != want {
		t.Errorf("newRegion = %+v, want %+v", got, want)
	}
}
