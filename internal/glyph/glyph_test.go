package glyph

import (
	"math"
	"testing"
)

// 윤곽선은 몸통 안이 비어 있고 채운 압정은 차 있다. 바늘과 머리 막대는 둘 다 그린다.
func TestPushpinOutlineAndFilled(t *testing.T) {
	const g, st = 1.0, 1.4
	cases := []struct {
		name         string
		x, y         float64
		outline, fil bool
	}{
		{"head bar", 0, -7.4, true, true},
		{"needle tip", 0, 8.0, true, true},
		{"inside body", 0, -4.0, false, true},
		{"inside flare", 0, 0.5, false, true},
		{"flange end", 5.0, 1.6, true, true},
		{"beside needle", 2.0, 5.0, false, false},
		{"outside head", 6.0, -7.4, false, false},
	}
	for _, c := range cases {
		if got := InsidePushpin(c.x, c.y, g, st, false); got != c.outline {
			t.Errorf("%s: outline=%v, want %v", c.name, got, c.outline)
		}
		if got := InsidePushpin(c.x, c.y, g, st, true); got != c.fil {
			t.Errorf("%s: filled=%v, want %v", c.name, got, c.fil)
		}
	}
}

// 모양 배율을 두 배로 하면 같은 점도 두 배 떨어진 곳에 있다.
func TestPushpinScalesWithG(t *testing.T) {
	if !InsidePushpin(0, 16.0, 2, 2.8, false) || InsidePushpin(0, 16.0, 1, 1.4, false) {
		t.Fatal("the needle must reach twice as far at g=2")
	}
}

// PushpinBound 밖에는 어느 각도로 돌려도 압정이 없다.
func TestPushpinBoundCoversEveryAngle(t *testing.T) {
	const g, st = 1.5, 2.0
	r := PushpinBound(g, st)
	for a := 0.0; a < 2*math.Pi; a += math.Pi / 90 {
		x, y := (r+0.01)*math.Cos(a), (r+0.01)*math.Sin(a)
		for _, filled := range []bool{false, true} {
			if InsidePushpin(x, y, g, st, filled) {
				t.Fatalf("point at angle %.2f outside the bound is inside the pushpin", a)
			}
		}
	}
}
