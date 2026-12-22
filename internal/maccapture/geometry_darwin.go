package maccapture

import (
	"fmt"
	"math"
)

// 영역 선택의 기하 계산이다. 창이나 AppKit 없이 계산만 하므로 단위 테스트한다.
// 좌표는 오버레이 뷰 좌표(화면 왼쪽 위가 원점, y는 아래로, 단위 포인트)다.

const (
	// minCapturePixels보다 가로나 세로가 작은 선택(픽셀 기준)은 취소로 본다.
	minCapturePixels = 4

	// 크기 배지는 선택 위쪽으로 badgeGap만큼 띄우고, 화면 가장자리에서 badgeMargin 안쪽에 둔다.
	badgeGap    = 8
	badgeMargin = 8
)

// rectF는 포인트 단위 사각형이다.
type rectF struct {
	X, Y, W, H float64
}

// pixelRect는 얼린 그림 안의 픽셀 사각형이다.
type pixelRect struct {
	X, Y, W, H int
}

// normalizeClamp는 드래그 시작점 (ax, ay)와 현재 점 (bx, by)를 왼쪽 위 기준 사각형으로 바꾸고,
// 너비 boundsW, 높이 boundsH인 화면 경계 안으로 자른다.
func normalizeClamp(ax, ay, bx, by, boundsW, boundsH float64) rectF {
	x0, x1 := math.Min(ax, bx), math.Max(ax, bx)
	y0, y1 := math.Min(ay, by), math.Max(ay, by)
	x0 = clampF(x0, 0, boundsW)
	x1 = clampF(x1, 0, boundsW)
	y0 = clampF(y0, 0, boundsH)
	y1 = clampF(y1, 0, boundsH)
	return rectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// toPixelRect는 포인트 사각형을 배율 scale의 픽셀 사각형으로 바꾼다. 모서리를 가장 가까운 픽셀로
// 맞추고 그림 크기(pixW × pixH) 안으로 자른다.
func toPixelRect(r rectF, scale float64, pixW, pixH int) pixelRect {
	s := normScale(scale)
	x0 := clampI(int(math.Round(r.X*s)), 0, pixW)
	x1 := clampI(int(math.Round((r.X+r.W)*s)), 0, pixW)
	y0 := clampI(int(math.Round(r.Y*s)), 0, pixH)
	y1 := clampI(int(math.Round((r.Y+r.H)*s)), 0, pixH)
	if x1 < x0 {
		x1 = x0
	}
	if y1 < y0 {
		y1 = y0
	}
	return pixelRect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// pixelToPoint는 픽셀 값 p를 배율 scale의 포인트 값으로 바꾼다.
func pixelToPoint(p int, scale float64) float64 {
	return float64(p) / normScale(scale)
}

// pixelRectToPoints는 픽셀 사각형을 포인트 사각형으로 바꾼다. 화면에 그리는 선택은 실제로 잘라 낼
// 픽셀 영역과 같아야 하므로 이 값을 그린다.
func pixelRectToPoints(p pixelRect, scale float64) rectF {
	return rectF{
		X: pixelToPoint(p.X, scale),
		Y: pixelToPoint(p.Y, scale),
		W: pixelToPoint(p.W, scale),
		H: pixelToPoint(p.H, scale),
	}
}

// largeEnough는 픽셀 선택이 캡처할 만큼 큰지 판정한다.
func largeEnough(p pixelRect) bool {
	return p.W >= minCapturePixels && p.H >= minCapturePixels
}

// badgeText는 크기 배지 문구다. 단위는 픽셀이다.
func badgeText(w, h int) string {
	return fmt.Sprintf("%d × %d", w, h)
}

// badgeOrigin은 너비 bw, 높이 bh인 크기 배지의 왼쪽 위 모서리를 정한다. 배지는 선택 위쪽에 두고,
// 공간이 없으면 선택 아래에, 아래에도 없으면 선택 안쪽 위에 둔다(Windows 판과 같다). 가로는 선택 왼쪽에 맞추되
// 화면 밖으로 나가지 않게 한다.
func badgeOrigin(sel rectF, bw, bh, boundsW, boundsH float64) (x, y float64) {
	y = sel.Y - bh - badgeGap
	if y < badgeMargin {
		y = sel.Y + sel.H + badgeGap
	}
	if y+bh > boundsH-badgeMargin {
		y = sel.Y + badgeGap
	}
	x = sel.X
	if x+bw > boundsW-badgeMargin {
		x = boundsW - bw - badgeMargin
	}
	if x < badgeMargin {
		x = badgeMargin
	}
	return x, y
}

// shotOrigin은 화면의 Quartz 전역 원점(originX, originY, 포인트)과 그 화면 그림 안의 픽셀 위치
// (px, py)로 잘라 낸 그림의 전역 좌표(포인트)를 구한다.
func shotOrigin(originX, originY float64, px, py int, scale float64) (x, y float64) {
	return originX + pixelToPoint(px, scale), originY + pixelToPoint(py, scale)
}

func normScale(scale float64) float64 {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return 1
	}
	return scale
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampI(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
