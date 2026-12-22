package annotate

import (
	"image"
	"image/color"
	"math"
	"strconv"
)

// Canvas는 위 줄부터 놓인 32비트 픽셀 버퍼다.
type Canvas struct {
	Pix  []byte
	W, H int
	// BGR이 참이면 픽셀이 B, G, R, A 순서(Windows DIB), 거짓이면 R, G, B, A 순서다.
	BGR bool
	// Layer가 참이면 투명한 바탕에 미리 곱한 알파로 그려, 나중에 그림 위에 겹칠 수 있게 한다. 거짓이면 바탕을
	// 불투명한 그림으로 보고 칠한 픽셀의 알파를 255로 둔다.
	Layer bool
}

// bounds는 clip 가운데 버퍼 안에 드는 영역이다.
func (cv Canvas) bounds(clip image.Rectangle) (left, top, right, bottom int) {
	return max(0, clip.Min.X), max(0, clip.Min.Y), min(cv.W, clip.Max.X), min(cv.H, clip.Max.Y)
}

// blend는 픽셀 (x, y)에 색 c를 덮인 비율 cov만큼 섞는다.
func (cv Canvas) blend(x, y int, c color.NRGBA, cov float64) {
	if x < 0 || x >= cv.W || y < 0 || y >= cv.H || cov <= 0 {
		return
	}
	if cov > 1 {
		cov = 1
	}
	if cv.BGR {
		c.R, c.B = c.B, c.R
	}
	alpha := cov * (float64(c.A) / 255.0)
	inv := 1.0 - alpha
	px := cv.Pix[(y*cv.W+x)*4:]
	px[0] = uint8(float64(c.R)*alpha + float64(px[0])*inv + 0.5)
	px[1] = uint8(float64(c.G)*alpha + float64(px[1])*inv + 0.5)
	px[2] = uint8(float64(c.B)*alpha + float64(px[2])*inv + 0.5)
	if cv.Layer {
		px[3] = uint8(255*alpha + float64(px[3])*inv + 0.5)
	} else {
		px[3] = 255
	}
}

// RectOutline은 [x0, x1]×[y0, y1]의 가장자리를 가운데로 하는 두께 stroke의 사각형 테두리를 clip 안에 그린다.
func (cv Canvas) RectOutline(clip image.Rectangle, x0, y0, x1, y1, stroke float64, c color.NRGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if stroke <= 0 {
		return
	}

	hs := stroke * 0.5
	ox0, oy0 := x0-hs, y0-hs
	ox1, oy1 := x1+hs, y1+hs
	ix0, iy0 := x0+hs, y0+hs
	ix1, iy1 := x1-hs, y1-hs
	hasHole := ix1 > ix0 && iy1 > iy0

	clipL, clipT, clipR, clipB := cv.bounds(clip)

	minX := max(clipL, int(math.Floor(ox0)))
	maxX := min(clipR-1, int(math.Ceil(ox1))-1)
	minY := max(clipT, int(math.Floor(oy0)))
	maxY := min(clipB-1, int(math.Ceil(oy1))-1)
	if minX > maxX || minY > maxY {
		return
	}

	holeFullMinX := int(math.Ceil(ix0))
	holeFullMaxX := int(math.Floor(ix1)) - 1
	holeFullMinY := int(math.Ceil(iy0))
	holeFullMaxY := int(math.Floor(iy1)) - 1

	for y := minY; y <= maxY; y++ {
		yOut := intervalOverlap(float64(y), float64(y+1), oy0, oy1)
		if yOut <= 0 {
			continue
		}
		yIn := 0.0
		if hasHole {
			yIn = intervalOverlap(float64(y), float64(y+1), iy0, iy1)
		}
		inHoleYBand := hasHole && y >= holeFullMinY && y <= holeFullMaxY

		for x := minX; x <= maxX; x++ {
			if inHoleYBand && x >= holeFullMinX && x <= holeFullMaxX {
				x = holeFullMaxX
				continue
			}
			xOut := intervalOverlap(float64(x), float64(x+1), ox0, ox1)
			outerCov := xOut * yOut
			if outerCov <= 0 {
				continue
			}
			innerCov := 0.0
			if hasHole && yIn > 0 {
				xIn := intervalOverlap(float64(x), float64(x+1), ix0, ix1)
				innerCov = xIn * yIn
			}
			cov := outerCov - innerCov
			if cov > 0 {
				cv.blend(x, y, c, cov)
			}
		}
	}
}

// EllipseOutline은 [x0, x1]×[y0, y1]에 꼭 맞는 타원의 테두리를 고른 두께 stroke로 clip 안에 그린다.
func (cv Canvas) EllipseOutline(clip image.Rectangle, x0, y0, x1, y1, stroke float64, c color.NRGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if stroke <= 0 {
		return
	}

	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	rx := (x1 - x0) * 0.5
	ry := (y1 - y0) * 0.5
	hs := stroke * 0.5
	pad := hs + 1.25

	clipL, clipT, clipR, clipB := cv.bounds(clip)

	minX := max(clipL, int(math.Floor(cx-rx-pad)))
	maxX := min(clipR-1, int(math.Ceil(cx+rx+pad)))
	minY := max(clipT, int(math.Floor(cy-ry-pad)))
	maxY := min(clipB-1, int(math.Ceil(cy+ry+pad)))
	if minX > maxX || minY > maxY {
		return
	}

	canRejectOuter := rx > 0.5 && ry > 0.5
	canRejectInner := rx > pad && ry > pad
	var invRx2, invRy2 float64
	if canRejectOuter {
		invRx2 = 1.0 / (rx * rx)
		invRy2 = 1.0 / (ry * ry)
	}

	for y := minY; y <= maxY; y++ {
		ay := math.Abs(float64(y) + 0.5 - cy)
		// holeEnd는 이 줄에서 타원 안쪽 빈 곳이 확실히 이어지는 마지막 x다. 큰 타원의 속을 픽셀마다 검사하지 않고 건너뛴다.
		holeEnd := minX
		if canRejectInner {
			if q := 1.0 - (ay+pad)*(ay+pad)*invRy2; q > 0 {
				holeEnd = int(math.Floor(cx+rx*math.Sqrt(q)-pad-0.5)) - 1
			}
		}
		for x := minX; x <= maxX; x++ {
			ax := math.Abs(float64(x) + 0.5 - cx)

			if canRejectOuter {
				ox := ax - pad
				oy := ay - pad
				if ox < 0 {
					ox = 0
				}
				if oy < 0 {
					oy = 0
				}
				if ox*ox*invRx2+oy*oy*invRy2 > 1.0 {
					continue
				}
			}
			if canRejectInner {
				ix := ax + pad
				iy := ay + pad
				if ix*ix*invRx2+iy*iy*invRy2 < 1.0 {
					x = max(x, holeEnd)
					continue
				}
			}

			d := distToEllipsePerimeter(ax, ay, rx, ry) - hs
			cov := clamp01(0.5 - d)
			if cov > 0 {
				cv.blend(x, y, c, cov)
			}
		}
	}
}

// distToEllipsePerimeter는 점 (px, py)에서 반지름이 a, b인 타원 둘레까지의 거리를 구한다. 축마다 대칭이므로 첫
// 사분면에서, 곡률 중심으로 네 번 다가가 구한다.
func distToEllipsePerimeter(px, py, a, b float64) float64 {
	px = math.Abs(px)
	py = math.Abs(py)
	if a < 0.5 && b < 0.5 {
		return math.Hypot(px, py)
	}
	if a < 0.5 {
		if py <= b {
			return px
		}
		return math.Hypot(px, py-b)
	}
	if b < 0.5 {
		if px <= a {
			return py
		}
		return math.Hypot(px-a, py)
	}

	tx := 0.7071067811865476
	ty := 0.7071067811865476
	if px > 0 || py > 0 {
		nx := px / a
		ny := py / b
		inv := 1.0 / math.Hypot(nx, ny)
		tx = nx * inv
		ty = ny * inv
	}

	a2b2 := a*a - b*b
	for i := 0; i < 4; i++ {
		x := a * tx
		y := b * ty
		ex := a2b2 * tx * tx * tx / a
		ey := -a2b2 * ty * ty * ty / b
		rx := x - ex
		ry := y - ey
		qx := px - ex
		qy := py - ey
		r := math.Hypot(rx, ry)
		q := math.Hypot(qx, qy)
		if q < 1e-12 {
			break
		}
		tx = clamp01((qx*r/q + ex) / a)
		ty = clamp01((qy*r/q + ey) / b)
		t := math.Hypot(tx, ty)
		if t < 1e-12 {
			tx, ty = 1, 0
		} else {
			tx /= t
			ty /= t
		}
	}
	return math.Hypot(px-a*tx, py-b*ty)
}

// intervalOverlap은 구간 [a0, a1]과 [b0, b1]이 겹치는 길이다.
func intervalOverlap(a0, a1, b0, b1 float64) float64 {
	lo := math.Max(a0, b0)
	hi := math.Min(a1, b1)
	if hi <= lo {
		return 0
	}
	return hi - lo
}

// Arrow는 꼬리 (x0, y0)에서 촉 (x1, y1)까지, 자루와 속을 채운 삼각형 촉이 이어진 화살표를 clip 안에 그린다.
func (cv Canvas) Arrow(clip image.Rectangle, x0, y0, x1, y1, stroke float64, c color.NRGBA) {
	dx := x1 - x0
	dy := y1 - y0
	length := math.Hypot(dx, dy)
	if length < 1.0 || stroke <= 0 {
		return
	}

	ux := dx / length
	uy := dy / length
	nx := -uy
	ny := ux

	headLen := clampFloat(stroke*3.8, 10.0, length*0.60)
	headHalfW := headLen * 0.52
	shaftRetract := headLen * 0.72
	shaftEndX := x1 - ux*shaftRetract
	shaftEndY := y1 - uy*shaftRetract
	hasShaft := length > shaftRetract

	baseX := x1 - ux*headLen
	baseY := y1 - uy*headLen
	a := arrowShape{
		x0: x0, y0: y0, shaftEndX: shaftEndX, shaftEndY: shaftEndY, hasShaft: hasShaft, hs: stroke * 0.5,
		p0x: x1, p0y: y1,
		p1x: baseX + nx*headHalfW, p1y: baseY + ny*headHalfW,
		p2x: baseX - nx*headHalfW, p2y: baseY - ny*headHalfW,
	}

	pad := a.hs + 1.5
	bMinX := math.Min(math.Min(x0, a.p0x), math.Min(a.p1x, a.p2x)) - pad
	bMaxX := math.Max(math.Max(x0, a.p0x), math.Max(a.p1x, a.p2x)) + pad
	bMinY := math.Min(math.Min(y0, a.p0y), math.Min(a.p1y, a.p2y)) - pad
	bMaxY := math.Max(math.Max(y0, a.p0y), math.Max(a.p1y, a.p2y)) + pad

	clipL, clipT, clipR, clipB := cv.bounds(clip)

	minX := max(clipL, int(math.Floor(bMinX)))
	maxX := min(clipR-1, int(math.Ceil(bMaxX)))
	minY := max(clipT, int(math.Floor(bMinY)))
	maxY := min(clipB-1, int(math.Ceil(bMaxY)))
	if minX > maxX || minY > maxY {
		return
	}

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		lo, hi := a.span(py)
		if lo > hi {
			continue
		}
		for x := max(minX, int(math.Floor(lo-0.5))); x <= min(maxX, int(math.Ceil(hi-0.5))); x++ {
			cov := clamp01(0.5 - a.dist(float64(x)+0.5, py))
			if cov > 0 {
				cv.blend(x, y, c, cov)
			}
		}
	}
}

// arrowShape는 화살표의 모양이다. (x0, y0)에서 (shaftEndX, shaftEndY)까지가 두께가 hs의 두 배인 자루이고, 촉은 끝이
// p0, 밑변의 양 끝이 p1과 p2인 삼각형이다.
type arrowShape struct {
	x0, y0, shaftEndX, shaftEndY float64
	hasShaft                     bool
	hs                           float64
	p0x, p0y, p1x, p1y, p2x, p2y float64
}

// dist는 점 (px, py)에서 화살표까지의 거리다. 안쪽은 음수다.
func (a arrowShape) dist(px, py float64) float64 {
	d := sdTriangle(px, py, a.p0x, a.p0y, a.p1x, a.p1y, a.p2x, a.p2y)
	if a.hasShaft {
		d = math.Min(d, distSegment(px, py, a.x0, a.y0, a.shaftEndX, a.shaftEndY)-a.hs)
	}
	return d
}

// span은 높이 py인 가로줄에서 화살표까지의 거리가 0.5보다 작을 수 있는 x의 범위다. 그런 점이 없으면 lo가 hi보다 크다.
// 긴 화살표를 감싸는 사각형 전체를 훑지 않으려고 쓰며, 실제보다 조금 넓게 잡는다.
func (a arrowShape) span(py float64) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	// 선분에서 거리 r 안에 드는 점은, 선분 가운데 높이가 py에서 r 안인 부분의 x에서도 r 안에 있다.
	add := func(ax, ay, bx, by, r float64) {
		t0, t1 := 0.0, 1.0
		if dy := by - ay; dy != 0 {
			ta, tb := (py-r-ay)/dy, (py+r-ay)/dy
			t0, t1 = math.Max(t0, math.Min(ta, tb)), math.Min(t1, math.Max(ta, tb))
		} else if math.Abs(py-ay) > r {
			return
		}
		if t0 > t1 {
			return
		}
		xa, xb := ax+(bx-ax)*t0, ax+(bx-ax)*t1
		lo = math.Min(lo, math.Min(xa, xb)-r)
		hi = math.Max(hi, math.Max(xa, xb)+r)
	}
	if a.hasShaft {
		add(a.x0, a.y0, a.shaftEndX, a.shaftEndY, a.hs+1)
	}
	add(a.p0x, a.p0y, a.p1x, a.p1y, 1)
	add(a.p1x, a.p1y, a.p2x, a.p2y, 1)
	add(a.p2x, a.p2y, a.p0x, a.p0y, 1)
	return lo, hi
}

// sdTriangle은 점 (px, py)에서 삼각형 (a, b, c)까지의 거리다. 안쪽은 음수, 바깥쪽은 양수다.
func sdTriangle(px, py, ax, ay, bx, by, cx, cy float64) float64 {
	e0x, e0y := bx-ax, by-ay
	e1x, e1y := cx-bx, cy-by
	e2x, e2y := ax-cx, ay-cy

	v0x, v0y := px-ax, py-ay
	v1x, v1y := px-bx, py-by
	v2x, v2y := px-cx, py-cy

	d0 := distSegment(px, py, ax, ay, bx, by)
	d1 := distSegment(px, py, bx, by, cx, cy)
	d2 := distSegment(px, py, cx, cy, ax, ay)
	dist := math.Min(d0, math.Min(d1, d2))

	// 꼭짓점이 시계 방향이든 반대 방향이든 안쪽을 가려낸다.
	s := 1.0
	if e0x*e2y-e0y*e2x < 0 {
		s = -1.0
	}
	c0 := s * (v0x*e0y - v0y*e0x)
	c1 := s * (v1x*e1y - v1y*e1x)
	c2 := s * (v2x*e2y - v2y*e2x)
	if c0 >= 0 && c1 >= 0 && c2 >= 0 {
		return -dist
	}
	return dist
}

// badgeTextColor는 배지 바탕색 위에서 잘 보이는 숫자 색(짙은 남색 또는 흰색)을 고른다.
func badgeTextColor(fill color.NRGBA) color.NRGBA {
	// 사람 눈이 느끼는 밝기(Rec. 709)
	lum := 0.2126*float64(fill.R) + 0.7152*float64(fill.G) + 0.0722*float64(fill.B)
	if lum > 165 {
		return color.NRGBA{R: 15, G: 23, B: 42, A: 255} // #0F172A, 호박색과 흰색 위
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
}

// badge는 버퍼 좌표로 옮긴 도형 s에 번호 배지를 그린다. 사각형은 왼쪽 위 모서리, 타원은 왼쪽 위 둘레, 화살표는 꼬리에 붙이고,
// 두 자리 이상이면 옆으로 늘인 알약 모양이다. r은 배지 반지름(버퍼 픽셀)이다.
func (cv Canvas) badge(clip image.Rectangle, s Shape, num int, r float64) {
	if num <= 0 {
		return
	}
	digits := strconv.Itoa(num)
	digitStep := r * 0.84
	halfW := r
	if len(digits) > 1 {
		halfW = r + float64(len(digits)-1)*digitStep*0.5
	}

	var bx, by float64
	switch s.Kind {
	case KindRect:
		bx = math.Min(s.X0, s.X1)
		by = math.Min(s.Y0, s.Y1)
	case KindEllipse:
		cx := (s.X0 + s.X1) * 0.5
		cy := (s.Y0 + s.Y1) * 0.5
		rx := math.Abs(s.X1-s.X0) * 0.5
		ry := math.Abs(s.Y1-s.Y0) * 0.5
		bx = cx - rx*0.70710678
		by = cy - ry*0.70710678
	case KindArrow:
		bx = s.X0
		by = s.Y0
	}

	// 그림 가장자리에서 배지가 잘리지 않도록 가운데를 clip 안쪽으로 옮긴다.
	margin := 2.0
	minCx := float64(clip.Min.X) + halfW + margin
	maxCx := float64(clip.Max.X) - halfW - margin
	minCy := float64(clip.Min.Y) + r + margin
	maxCy := float64(clip.Max.Y) - r - margin
	if minCx <= maxCx {
		bx = clampFloat(bx, minCx, maxCx)
	} else {
		bx = float64(clip.Min.X+clip.Max.X) * 0.5
	}
	if minCy <= maxCy {
		by = clampFloat(by, minCy, maxCy)
	} else {
		by = float64(clip.Min.Y+clip.Max.Y) * 0.5
	}

	// 어두운 외곽선을 먼저 깔고 그 위에 색을 채운다.
	borderT := math.Max(1.25, r*0.14)
	outerCol := color.NRGBA{R: 15, G: 23, B: 42, A: 240}
	cv.fillRoundRect(clip, bx-halfW-borderT, by-r-borderT, bx+halfW+borderT, by+r+borderT, r+borderT, outerCol)
	cv.fillRoundRect(clip, bx-halfW, by-r, bx+halfW, by+r, r, s.Color)

	fg := badgeTextColor(s.Color)
	glyphH := r * 1.05
	glyphW := glyphH * 0.62
	stroke := math.Max(1.45, r*0.19)
	totalW := float64(len(digits)-1) * digitStep
	startX := bx - totalW*0.5
	for i := 0; i < len(digits); i++ {
		cv.digit(clip, digits[i], startX+float64(i)*digitStep, by, glyphW, glyphH, stroke, fg)
	}
}

func (cv Canvas) fillRoundRect(clip image.Rectangle, x0, y0, x1, y1, radius float64, c color.NRGBA) {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hw := (x1 - x0) * 0.5
	hh := (y1 - y0) * 0.5
	if radius > hw {
		radius = hw
	}
	if radius > hh {
		radius = hh
	}

	clipL, clipT, clipR, clipB := cv.bounds(clip)

	minX := max(clipL, int(math.Floor(x0-1)))
	maxX := min(clipR-1, int(math.Ceil(x1+1)))
	minY := max(clipT, int(math.Floor(y0-1)))
	maxY := min(clipB-1, int(math.Ceil(y1+1)))

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dx := math.Abs(px-cx) - (hw - radius)
			dy := math.Abs(py-cy) - (hh - radius)
			dist := math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - radius
			cov := clamp01(0.5 - dist)
			if cov > 0 {
				cv.blend(x, y, c, cov)
			}
		}
	}
}

// digit은 숫자 ch('0'~'9')를 (cx, cy) 가운데에 선으로 그린다. 글꼴을 쓰지 않으므로 어느 배율에서나 모양이 같다.
func (cv Canvas) digit(clip image.Rectangle, ch byte, cx, cy, gw, gh, stroke float64, c color.NRGBA) {
	// 숫자마다 [-0.5, 0.5]×[-0.5, 0.5] 안의 꺾은선으로 모양을 정한다.
	type seg struct{ x0, y0, x1, y1 float64 }
	var segs []seg
	switch ch {
	case '0':
		segs = []seg{
			{-0.38, -0.50, 0.38, -0.50}, {0.38, -0.50, 0.48, -0.34}, {0.48, -0.34, 0.48, 0.34},
			{0.48, 0.34, 0.38, 0.50}, {0.38, 0.50, -0.38, 0.50}, {-0.38, 0.50, -0.48, 0.34},
			{-0.48, 0.34, -0.48, -0.34}, {-0.48, -0.34, -0.38, -0.50},
		}
	case '1':
		segs = []seg{
			{-0.32, -0.26, 0.06, -0.50}, {0.06, -0.50, 0.06, 0.50}, {-0.34, 0.50, 0.42, 0.50},
		}
	case '2':
		segs = []seg{
			{-0.44, -0.30, -0.26, -0.50}, {-0.26, -0.50, 0.26, -0.50}, {0.26, -0.50, 0.46, -0.30},
			{0.46, -0.30, 0.46, -0.10}, {0.46, -0.10, -0.46, 0.50}, {-0.46, 0.50, 0.48, 0.50},
		}
	case '3':
		segs = []seg{
			{-0.42, -0.42, -0.18, -0.50}, {-0.18, -0.50, 0.28, -0.50}, {0.28, -0.50, 0.46, -0.30},
			{0.46, -0.30, 0.46, -0.16}, {0.46, -0.16, 0.22, -0.02}, {-0.12, -0.02, 0.22, -0.02},
			{0.22, -0.02, 0.48, 0.14}, {0.48, 0.14, 0.48, 0.32}, {0.48, 0.32, 0.28, 0.50},
			{0.28, 0.50, -0.22, 0.50}, {-0.22, 0.50, -0.44, 0.38},
		}
	case '4':
		segs = []seg{
			{0.24, 0.50, 0.24, -0.50}, {0.24, -0.50, -0.48, 0.18}, {-0.48, 0.18, 0.50, 0.18},
		}
	case '5':
		segs = []seg{
			{0.44, -0.50, -0.38, -0.50}, {-0.38, -0.50, -0.42, -0.06}, {-0.42, -0.06, 0.22, -0.06},
			{0.22, -0.06, 0.46, 0.10}, {0.46, 0.10, 0.46, 0.32}, {0.46, 0.32, 0.24, 0.50},
			{0.24, 0.50, -0.24, 0.50}, {-0.24, 0.50, -0.44, 0.38},
		}
	case '6':
		segs = []seg{
			{0.34, -0.46, 0.12, -0.50}, {0.12, -0.50, -0.24, -0.44}, {-0.24, -0.44, -0.46, -0.12},
			{-0.46, -0.12, -0.46, 0.30}, {-0.46, 0.30, -0.24, 0.50}, {-0.24, 0.50, 0.24, 0.50},
			{0.24, 0.50, 0.46, 0.30}, {0.46, 0.30, 0.46, 0.08}, {0.46, 0.08, 0.24, -0.06},
			{0.24, -0.06, -0.24, -0.06}, {-0.24, -0.06, -0.46, 0.08},
		}
	case '7':
		segs = []seg{
			{-0.46, -0.50, 0.48, -0.50}, {0.48, -0.50, -0.14, 0.50},
		}
	case '8':
		segs = []seg{
			{-0.26, -0.50, 0.26, -0.50}, {0.26, -0.50, 0.44, -0.32}, {0.44, -0.32, 0.44, -0.16},
			{0.44, -0.16, 0.24, -0.02}, {0.24, -0.02, -0.24, -0.02}, {-0.24, -0.02, -0.44, -0.16},
			{-0.44, -0.16, -0.44, -0.32}, {-0.44, -0.32, -0.26, -0.50},
			{0.24, -0.02, 0.48, 0.14}, {0.48, 0.14, 0.48, 0.32}, {0.48, 0.32, 0.26, 0.50},
			{0.26, 0.50, -0.26, 0.50}, {-0.26, 0.50, -0.48, 0.32}, {-0.48, 0.32, -0.48, 0.14},
			{-0.48, 0.14, -0.24, -0.02},
		}
	case '9':
		segs = []seg{
			{-0.34, 0.46, -0.12, 0.50}, {-0.12, 0.50, 0.24, 0.44}, {0.24, 0.44, 0.46, 0.12},
			{0.46, 0.12, 0.46, -0.30}, {0.46, -0.30, 0.24, -0.50}, {0.24, -0.50, -0.24, -0.50},
			{-0.24, -0.50, -0.46, -0.30}, {-0.46, -0.30, -0.46, -0.08}, {-0.46, -0.08, -0.24, 0.06},
			{-0.24, 0.06, 0.24, 0.06}, {0.24, 0.06, 0.46, -0.08},
		}
	default:
		return
	}

	hs := stroke * 0.5
	pad := hs + 1.5
	clipL, clipT, clipR, clipB := cv.bounds(clip)

	minX := max(clipL, int(math.Floor(cx-gw*0.5-pad)))
	maxX := min(clipR-1, int(math.Ceil(cx+gw*0.5+pad)))
	minY := max(clipT, int(math.Floor(cy-gh*0.5-pad)))
	maxY := min(clipB-1, int(math.Ceil(cy+gh*0.5+pad)))

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			d := 1e9
			for _, sg := range segs {
				sd := distSegment(px, py, cx+sg.x0*gw, cy+sg.y0*gh, cx+sg.x1*gw, cy+sg.y1*gh)
				if sd < d {
					d = sd
				}
			}
			cov := clamp01(0.5 - (d - hs))
			if cov > 0 {
				cv.blend(x, y, c, cov)
			}
		}
	}
}

// distSegment는 점 (px, py)에서 선분 (ax, ay)-(bx, by)까지의 거리다.
func distSegment(px, py, ax, ay, bx, by float64) float64 {
	dx := bx - ax
	dy := by - ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := clamp01(((px-ax)*dx + (py-ay)*dy) / l2)
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

func clamp01(v float64) float64 {
	return clampFloat(v, 0, 1)
}
