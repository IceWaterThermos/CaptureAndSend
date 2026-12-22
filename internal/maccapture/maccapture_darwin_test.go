package maccapture

import "testing"

func TestNormalizeClamp(t *testing.T) {
	cases := []struct {
		name           string
		ax, ay, bx, by float64
		want           rectF
	}{
		{"오른쪽 아래로 드래그", 10, 20, 110, 70, rectF{10, 20, 100, 50}},
		{"왼쪽 위로 드래그", 110, 70, 10, 20, rectF{10, 20, 100, 50}},
		{"왼쪽 아래로 드래그", 110, 20, 10, 70, rectF{10, 20, 100, 50}},
		{"화면 밖 왼쪽 위에서 자른다", 50, 50, -30, -40, rectF{0, 0, 50, 50}},
		{"화면 밖 오른쪽 아래에서 자른다", 1400, 800, 1600, 1000, rectF{1400, 800, 40, 100}},
		{"점 하나", 5, 5, 5, 5, rectF{5, 5, 0, 0}},
		{"화면 밖에서만 움직이면 빈 사각형", 2000, 10, 2100, 20, rectF{1440, 10, 0, 10}},
	}
	for _, c := range cases {
		got := normalizeClamp(c.ax, c.ay, c.bx, c.by, 1440, 900)
		if got != c.want {
			t.Errorf("%s: normalizeClamp = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestToPixelRect(t *testing.T) {
	cases := []struct {
		name  string
		r     rectF
		scale float64
		pw    int
		ph    int
		want  pixelRect
	}{
		{"1배", rectF{10, 20, 100, 50}, 1, 1440, 900, pixelRect{10, 20, 100, 50}},
		{"2배", rectF{10, 20, 100, 50}, 2, 2880, 1800, pixelRect{20, 40, 200, 100}},
		{"2배 반 포인트", rectF{10.5, 20.25, 1.5, 1.75}, 2, 2880, 1800, pixelRect{21, 41, 3, 3}},
		{"그림 크기에서 자른다", rectF{1430, 890, 20, 20}, 2, 2880, 1800, pixelRect{2860, 1780, 20, 20}},
		{"배율 0은 1로 본다", rectF{1, 2, 3, 4}, 0, 100, 100, pixelRect{1, 2, 3, 4}},
		{"빈 사각형", rectF{5, 5, 0, 0}, 2, 100, 100, pixelRect{10, 10, 0, 0}},
	}
	for _, c := range cases {
		got := toPixelRect(c.r, c.scale, c.pw, c.ph)
		if got != c.want {
			t.Errorf("%s: toPixelRect = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestPixelPointRoundTrip(t *testing.T) {
	if got := pixelToPoint(31, 2); got != 15.5 {
		t.Errorf("pixelToPoint(31, 2) = %v, want 15.5", got)
	}
	if got := pixelToPoint(7, 0); got != 7 {
		t.Errorf("pixelToPoint(7, 0) = %v, want 7", got)
	}
	p := pixelRect{X: 21, Y: 41, W: 3, H: 3}
	r := pixelRectToPoints(p, 2)
	if want := (rectF{10.5, 20.5, 1.5, 1.5}); r != want {
		t.Errorf("pixelRectToPoints = %+v, want %+v", r, want)
	}
	if back := toPixelRect(r, 2, 100, 100); back != p {
		t.Errorf("toPixelRect(pixelRectToPoints(p)) = %+v, want %+v", back, p)
	}
}

func TestLargeEnough(t *testing.T) {
	cases := []struct {
		p    pixelRect
		want bool
	}{
		{pixelRect{W: 4, H: 4}, true},
		{pixelRect{W: 3, H: 100}, false},
		{pixelRect{W: 100, H: 3}, false},
		{pixelRect{W: 0, H: 0}, false},
		{pixelRect{W: 1000, H: 800}, true},
	}
	for _, c := range cases {
		if got := largeEnough(c.p); got != c.want {
			t.Errorf("largeEnough(%+v) = %v, want %v", c.p, got, c.want)
		}
	}
	// 레티나에서 2pt 선택은 4px이므로 캡처한다.
	if !largeEnough(toPixelRect(rectF{0, 0, 2, 2}, 2, 100, 100)) {
		t.Error("2배 화면의 2pt 선택은 4px이므로 캡처해야 한다")
	}
	if largeEnough(toPixelRect(rectF{0, 0, 2, 2}, 1, 100, 100)) {
		t.Error("1배 화면의 2pt 선택은 2px이므로 취소해야 한다")
	}
}

func TestBadgeText(t *testing.T) {
	if got, want := badgeText(1920, 1080), "1920 × 1080"; got != want {
		t.Errorf("badgeText = %q, want %q", got, want)
	}
	if got, want := badgeText(0, 0), "0 × 0"; got != want {
		t.Errorf("badgeText = %q, want %q", got, want)
	}
	// Objective-C 쪽 배지 버퍼(32바이트, NUL 포함)에 들어가야 한다.
	if n := len(badgeText(99999, 99999)); n >= 32 {
		t.Errorf("badgeText 길이 %d바이트가 버퍼보다 길다", n)
	}
}

func TestBadgeOrigin(t *testing.T) {
	const bw, bh, W, H = 90, 26, 1440, 900
	// 위쪽에 공간이 있으면 선택 위에 둔다.
	if x, y := badgeOrigin(rectF{100, 200, 300, 100}, bw, bh, W, H); x != 100 || y != 200-bh-badgeGap {
		t.Errorf("위쪽 배지 = (%v, %v)", x, y)
	}
	// 위쪽에 공간이 없으면 선택 아래에 둔다.
	if x, y := badgeOrigin(rectF{100, 10, 300, 100}, bw, bh, W, H); x != 100 || y != 10+100+badgeGap {
		t.Errorf("아래쪽 배지 = (%v, %v)", x, y)
	}
	// 위아래 모두 공간이 없으면 선택 안쪽 위에 둔다.
	if x, y := badgeOrigin(rectF{100, 10, 300, H - 20}, bw, bh, W, H); x != 100 || y != 10+badgeGap {
		t.Errorf("안쪽 배지 = (%v, %v)", x, y)
	}
	// 오른쪽 끝에서는 화면 안으로 당긴다.
	if x, _ := badgeOrigin(rectF{1400, 200, 40, 100}, bw, bh, W, H); x != W-bw-badgeMargin {
		t.Errorf("오른쪽 끝 배지 x = %v", x)
	}
	// 왼쪽 끝에서는 여백만큼 띄운다.
	if x, _ := badgeOrigin(rectF{0, 200, 40, 100}, bw, bh, W, H); x != badgeMargin {
		t.Errorf("왼쪽 끝 배지 x = %v", x)
	}
}

func TestShotOrigin(t *testing.T) {
	// 주 화면 왼쪽에 놓인 레티나 화면(Quartz 원점 -1512, -200)에서 픽셀 (300, 100)은 (-1362, -150)이다.
	x, y := shotOrigin(-1512, -200, 300, 100, 2)
	if x != -1362 || y != -150 {
		t.Errorf("shotOrigin = (%v, %v), want (-1362, -150)", x, y)
	}
}

func TestCrossCursorRGBA(t *testing.T) {
	for _, k := range []int{1, 2} {
		pix, size, hot := crossCursorRGBA(k)
		if size != crossCursorUnits*k {
			t.Fatalf("k=%d: size = %d", k, size)
		}
		if len(pix) != size*size*4 {
			t.Fatalf("k=%d: len(pix) = %d", k, len(pix))
		}
		if want := crossCursorCenter*k + k/2; hot != want {
			t.Errorf("k=%d: hotspot = %d, want %d", k, hot, want)
		}
		at := func(ux, uy int) []byte {
			i := ((uy*k)*size + ux*k) * 4
			return pix[i : i+4]
		}
		c := crossCursorCenter
		isGreen := func(p []byte) bool {
			return p[0] == 0x39 && p[1] == 0xFF && p[2] == 0x14 && p[3] == 0xFF
		}
		isOutline := func(p []byte) bool {
			return p[0] == 0 && p[1] == 0 && p[2] == 0 && p[3] == crossOutlineAlpha
		}
		if !isGreen(at(c, c)) {
			t.Errorf("k=%d: 가운데 점이 초록이 아니다: %v", k, at(c, c))
		}
		for _, d := range []int{crossCursorArmGap, crossCursorArmEnd} {
			for _, p := range [][]byte{at(c+d, c), at(c-d, c), at(c, c+d), at(c, c-d)} {
				if !isGreen(p) {
					t.Errorf("k=%d: 팔 %d칸이 초록이 아니다: %v", k, d, p)
				}
			}
		}
		// 가운데 점과 팔 사이에는 투명한 칸이 남는다(외곽선 바로 바깥).
		if p := at(c+2, c); p[3] != 0 {
			t.Errorf("k=%d: 틈 칸이 투명하지 않다: %v", k, p)
		}
		if !isOutline(at(c+1, c)) || !isOutline(at(c+crossCursorArmEnd+1, c)) {
			t.Errorf("k=%d: 외곽선이 없다", k)
		}
		if p := at(0, 0); p[3] != 0 {
			t.Errorf("k=%d: 모서리가 투명하지 않다: %v", k, p)
		}
	}
}
