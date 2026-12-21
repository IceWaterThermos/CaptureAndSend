// Package glyph는 여러 창이 함께 쓰는 벡터 아이콘의 모양을 정한다. 픽셀을 채우는 일은 각 패키지가 맡고,
// 이 패키지는 한 점이 모양 안에 드는지만 알려 준다. 같은 아이콘이 창마다 달라지지 않게 하려는 것이다.
package glyph

import "math"

// pushpinStrokes는 똑바로 선 압정의 선분이다. 단위는 g가 1일 때의 픽셀이고 아이콘 중심이 원점이다.
// 위에서부터 머리 막대, 몸통 양옆, 받침으로 벌어지는 선, 받침, 바늘이다.
var pushpinStrokes = [...][4]float64{
	{-4.6, -7.4, 4.6, -7.4},
	{-2.7, -7.4, -2.7, -1.4},
	{2.7, -7.4, 2.7, -1.4},
	{-2.7, -1.4, -5.2, 1.6},
	{2.7, -1.4, 5.2, 1.6},
	{-5.2, 1.6, 5.2, 1.6},
	{0, 1.6, 0, 8.2},
}

// pushpinBody는 채운 압정에서 안을 채우는 몸통 다각형이다.
var pushpinBody = [...][2]float64{
	{-2.7, -7.4}, {2.7, -7.4}, {2.7, -1.4}, {5.2, 1.6}, {-5.2, 1.6}, {-2.7, -1.4},
}

// pushpinReach는 원점에서 가장 먼 선분 끝까지의 거리다(g가 1일 때의 픽셀).
const pushpinReach = 8.72

// InsidePushpin은 아이콘 중심 기준 좌표 (x, y)가 똑바로 선 압정 안에 드는지 알려 준다.
// g는 모양 배율(96 DPI의 16px 아이콘에서 1), stroke는 선 굵기(픽셀)다. filled가 거짓이면 선으로만 그린
// 윤곽선이고, 참이면 몸통을 채운다. 고정되지 않은 상태는 45도 돌린 윤곽선, 고정된 상태는 똑바로 선 채운
// 압정으로 그린다.
func InsidePushpin(x, y, g, stroke float64, filled bool) bool {
	half := stroke * 0.5
	for _, s := range pushpinStrokes {
		if distSegment(x, y, s[0]*g, s[1]*g, s[2]*g, s[3]*g) <= half {
			return true
		}
	}
	return filled && insidePolygon(x/g, y/g, pushpinBody[:])
}

// PushpinBound는 압정을 어느 각도로 돌려도 들어가는 반지름(픽셀)이다. 그릴 영역을 정할 때 쓴다.
func PushpinBound(g, stroke float64) float64 {
	return pushpinReach*g + stroke
}

func distSegment(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/l2))
	}
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

func insidePolygon(x, y float64, pts [][2]float64) bool {
	in := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi, xj, yj := pts[i][0], pts[i][1], pts[j][0], pts[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			in = !in
		}
	}
	return in
}

// PushpinMetrics는 DPI 배율 s(96 DPI에서 1)에 맞는 압정 모양 배율과 선 굵기(픽셀)를 돌려준다.
// 선 굵기는 캡션의 다른 선 아이콘(복사, 사각형 등)과 같다.
func PushpinMetrics(s float64) (g, stroke float64) {
	return 0.85 * s, math.Max(1.3, 1.35*s)
}
