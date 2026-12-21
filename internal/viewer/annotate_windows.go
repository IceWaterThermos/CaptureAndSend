//go:build windows

package viewer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"strconv"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// Tool identifies the currently selected annotation tool in a viewer window.
type Tool int

const (
	toolNone Tool = iota
	toolRect
	toolEllipse
	toolArrow
)

// ShapeKind identifies the geometric primitive of a drawn annotation.
type ShapeKind int

const (
	shapeRect ShapeKind = iota
	shapeEllipse
	shapeArrow
)

// Shape stores a single vector annotation in original image pixel coordinates.
type Shape struct {
	Kind   ShapeKind
	X0, Y0 float64
	X1, Y1 float64
	Color  rgba
	Stroke float64
}

var (
	// paletteColors are high-contrast annotation colors visible on both light and dark screenshots.
	paletteColors = []rgba{
		{239, 68, 68, 255},   // Red (#EF4444)
		{245, 158, 11, 255},  // Amber (#F59E0B)
		{34, 197, 94, 255},   // Green (#22C55E)
		{56, 189, 248, 255},  // Sky Blue (#38BDF8)
		{248, 250, 252, 255}, // White (#F8FAFC)
	}

	// strokeWidths are stroke thickness presets in original image pixels.
	strokeWidths = []float64{
		2.0, // Thin
		4.0, // Medium (default)
		6.5, // Thick
	}
)

const (
	cfDIB        = 8
	gmemMoveable = 0x0002

	// 다른 프로세스가 클립보드를 잡고 있을 때를 위한 OpenClipboard 재시도 횟수와 간격.
	clipboardOpenAttempts = 10
	clipboardOpenInterval = 15 * time.Millisecond

	// 번호 배지 반지름(화면 픽셀)의 기준값과 한계. 화면에 보이는 배지는 표시 배율에 비례하되 이 범위로 제한된다.
	badgeBaseRadius = 9.5
	badgeMinRadius  = 8.5
	badgeMaxRadius  = 16.0
)

var (
	procOpenClipboard    = modUser32.NewProc("OpenClipboard")
	procCloseClipboard   = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard   = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData = modUser32.NewProc("SetClipboardData")

	procGlobalAlloc  = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock   = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock = modKernel32.NewProc("GlobalUnlock")
	procGlobalFree   = modKernel32.NewProc("GlobalFree")
)

func toolToShapeKind(t Tool) (ShapeKind, bool) {
	switch t {
	case toolRect:
		return shapeRect, true
	case toolEllipse:
		return shapeEllipse, true
	case toolArrow:
		return shapeArrow, true
	default:
		return shapeRect, false
	}
}

// ClientToImagePoint converts a window client coordinate to clamped original image coordinates.
func ClientToImagePoint(cx, cy int32, dstRect win32.Rect, imgW, imgH int32) (float64, float64) {
	dw := dstRect.Width()
	dh := dstRect.Height()
	if dw <= 0 || dh <= 0 || imgW <= 0 || imgH <= 0 {
		return 0, 0
	}
	ix := (float64(cx) - float64(dstRect.Left)) * float64(imgW) / float64(dw)
	iy := (float64(cy) - float64(dstRect.Top)) * float64(imgH) / float64(dh)
	if ix < 0 {
		ix = 0
	} else if ix > float64(imgW) {
		ix = float64(imgW)
	}
	if iy < 0 {
		iy = 0
	} else if iy > float64(imgH) {
		iy = float64(imgH)
	}
	return ix, iy
}

// MakeDraggedShape builds a Shape from drag start/current coordinates in image space.
// For rectangles and ellipses, X0<=X1 and Y0<=Y1 are normalized, and shiftConstrained locks 1:1 aspect ratio.
// For arrows, (X0,Y0) is the tail and (X1,Y1) is the tip, and shiftConstrained snaps to 45-degree angles.
func MakeDraggedShape(kind ShapeKind, startX, startY, curX, curY float64, shiftConstrained bool, imgW, imgH int32, col rgba, stroke float64) Shape {
	if kind == shapeArrow {
		endX, endY := curX, curY
		if shiftConstrained {
			dx := curX - startX
			dy := curY - startY
			length := math.Hypot(dx, dy)
			if length > 0 {
				const step = math.Pi / 4.0
				ang := math.Round(math.Atan2(dy, dx)/step) * step
				ux, uy := math.Cos(ang), math.Sin(ang)
				// Clamp ray length so the snapped tip stays inside [0, imgW] x [0, imgH]
				maxLen := length
				if ux > 1e-9 {
					maxLen = math.Min(maxLen, (float64(imgW)-startX)/ux)
				} else if ux < -1e-9 {
					maxLen = math.Min(maxLen, (0-startX)/ux)
				}
				if uy > 1e-9 {
					maxLen = math.Min(maxLen, (float64(imgH)-startY)/uy)
				} else if uy < -1e-9 {
					maxLen = math.Min(maxLen, (0-startY)/uy)
				}
				if maxLen < 0 {
					maxLen = 0
				}
				endX = startX + ux*maxLen
				endY = startY + uy*maxLen
			}
		}
		return Shape{
			Kind:   shapeArrow,
			X0:     clampFloat(startX, 0, float64(imgW)),
			Y0:     clampFloat(startY, 0, float64(imgH)),
			X1:     clampFloat(endX, 0, float64(imgW)),
			Y1:     clampFloat(endY, 0, float64(imgH)),
			Color:  col,
			Stroke: stroke,
		}
	}

	endX, endY := curX, curY
	if shiftConstrained {
		dx := curX - startX
		dy := curY - startY
		side := math.Max(math.Abs(dx), math.Abs(dy))
		sx := 1.0
		if dx < 0 {
			sx = -1.0
		}
		sy := 1.0
		if dy < 0 {
			sy = -1.0
		}
		// Limit side so the square stays strictly inside image bounds.
		var maxX, maxY float64
		if sx > 0 {
			maxX = float64(imgW) - startX
		} else {
			maxX = startX
		}
		if sy > 0 {
			maxY = float64(imgH) - startY
		} else {
			maxY = startY
		}
		maxSide := math.Min(maxX, maxY)
		if maxSide < 0 {
			maxSide = 0
		}
		if side > maxSide {
			side = maxSide
		}
		endX = startX + sx*side
		endY = startY + sy*side
	}

	x0, x1 := startX, endX
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	y0, y1 := startY, endY
	if y0 > y1 {
		y0, y1 = y1, y0
	}

	return Shape{
		Kind:   kind,
		X0:     clampFloat(x0, 0, float64(imgW)),
		Y0:     clampFloat(y0, 0, float64(imgH)),
		X1:     clampFloat(x1, 0, float64(imgW)),
		Y1:     clampFloat(y1, 0, float64(imgH)),
		Color:  col,
		Stroke: stroke,
	}
}

// screenBadgeRadius는 화면 표시 배율(표시 폭 / 원본 폭)에서 화면에 보이는 배지 반지름(픽셀)을 돌려준다.
// 배율에 비례하되 [8.5, 16] 범위로 제한된다.
func screenBadgeRadius(displayScale float64) float64 {
	return clampFloat(badgeBaseRadius*displayScale, badgeMinRadius, badgeMaxRadius)
}

// exportBadgeRadius는 내보내거나 복사하는 이미지에서 쓸 배지 반지름(원본 픽셀)을 돌려준다.
// 내보낸 이미지에서 배지가 차지하는 비율이 displayScale로 화면에서 보던 것과 같아진다.
// displayScale이 0 이하이거나 유효하지 않으면 1로 본다.
func exportBadgeRadius(displayScale float64) float64 {
	if displayScale <= 0 || math.IsNaN(displayScale) || math.IsInf(displayScale, 0) {
		displayScale = 1
	}
	return screenBadgeRadius(displayScale) / displayScale
}

// renderShapesBGRA composites committed shapes, an optional in-progress preview shape,
// and crisp sequential numbered identifier badges (1, 2, 3...) onto dst, clipped to dstRect.
// badgeR은 dst 픽셀 단위의 배지 반지름이며, 0이면 dstRect 배율에서 구한다(화면 그리기).
func renderShapesBGRA(dst []byte, bufW, bufH int, dstRect win32.Rect, imgW, imgH int32, shapes []Shape, preview *Shape, badgeR float64) {
	dw := dstRect.Width()
	dh := dstRect.Height()
	if dw <= 0 || dh <= 0 || imgW <= 0 || imgH <= 0 || len(dst) < bufW*bufH*4 {
		return
	}

	scaleX := float64(dw) / float64(imgW)
	scaleY := float64(dh) / float64(imgH)
	strokeScale := math.Min(scaleX, scaleY)

	type badgeSpec struct {
		num   int
		shape Shape
		x0    float64
		y0    float64
		x1    float64
		y1    float64
	}
	badges := make([]badgeSpec, 0, len(shapes)+1)

	drawOne := func(s Shape, num int) {
		x0 := float64(dstRect.Left) + s.X0*scaleX
		y0 := float64(dstRect.Top) + s.Y0*scaleY
		x1 := float64(dstRect.Left) + s.X1*scaleX
		y1 := float64(dstRect.Top) + s.Y1*scaleY
		st := s.Stroke * strokeScale
		if st < 1.25 {
			st = 1.25
		}
		switch s.Kind {
		case shapeRect:
			drawRectOutlineAA(dst, bufW, bufH, dstRect, x0, y0, x1, y1, st, s.Color)
		case shapeEllipse:
			drawEllipseOutlineAA(dst, bufW, bufH, dstRect, x0, y0, x1, y1, st, s.Color)
		case shapeArrow:
			drawArrowAA(dst, bufW, bufH, dstRect, x0, y0, x1, y1, st, s.Color)
		}
		if num > 0 {
			badges = append(badges, badgeSpec{num: num, shape: s, x0: x0, y0: y0, x1: x1, y1: y1})
		}
	}

	for i, s := range shapes {
		drawOne(s, i+1)
	}
	if preview != nil {
		num := 0
		if math.Hypot(preview.X1-preview.X0, preview.Y1-preview.Y0)*strokeScale >= 18.0 {
			num = len(shapes) + 1
		}
		drawOne(*preview, num)
	}

	// Render badges on top of all shape strokes so identifiers stay crisp and unobstructed.
	if badgeR <= 0 {
		badgeR = screenBadgeRadius(strokeScale)
	}
	for _, b := range badges {
		drawShapeBadgeAA(dst, bufW, bufH, dstRect, b.shape, b.x0, b.y0, b.x1, b.y1, b.num, badgeR)
	}
}

// encodeAnnotatedPNG encodes the full-resolution image with all shapes and numbered badges as PNG.
// displayScale은 내보내는 시점의 화면 표시 배율이며 배지 크기를 정한다(exportBadgeRadius 참고).
func encodeAnnotatedPNG(origPixels []byte, imgW, imgH int32, shapes []Shape, displayScale float64) ([]byte, error) {
	if imgW <= 0 || imgH <= 0 || len(origPixels) < int(imgW)*int(imgH)*4 {
		return nil, errors.New("invalid image buffer")
	}
	bgra := composeAnnotatedPixels(origPixels, imgW, imgH, shapes, displayScale)
	img := image.NewRGBA(image.Rect(0, 0, int(imgW), int(imgH)))
	for y := 0; y < int(imgH); y++ {
		for x := 0; x < int(imgW); x++ {
			si := (y*int(imgW) + x) * 4
			di := img.PixOffset(x, y)
			img.Pix[di+0] = bgra[si+2]
			img.Pix[di+1] = bgra[si+1]
			img.Pix[di+2] = bgra[si+0]
			img.Pix[di+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// composeAnnotatedPixels returns a new 32-bit BGRA image buffer at 1:1 original resolution
// with all committed annotations rendered on top.
// 선 두께와 도형은 1:1 배율이고, 번호 배지만 displayScale로 크기를 정한다(exportBadgeRadius 참고).
func composeAnnotatedPixels(origPixels []byte, imgW, imgH int32, shapes []Shape, displayScale float64) []byte {
	out := make([]byte, len(origPixels))
	copy(out, origPixels)
	if len(shapes) == 0 || imgW <= 0 || imgH <= 0 {
		return out
	}
	fullRect := win32.Rect{Left: 0, Top: 0, Right: imgW, Bottom: imgH}
	renderShapesBGRA(out, int(imgW), int(imgH), fullRect, imgW, imgH, shapes, nil, exportBadgeRadius(displayScale))
	return out
}

// drawRectOutlineAA draws an exact analytical anti-aliased axis-aligned rectangle outline
// centered on [x0, y0, x1, y1] with thickness stroke, clipped to clip.
func drawRectOutlineAA(dst []byte, w, h int, clip win32.Rect, x0, y0, x1, y1, stroke float64, c rgba) {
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

	clipL := maxInt(0, int(clip.Left))
	clipT := maxInt(0, int(clip.Top))
	clipR := minInt(w, int(clip.Right))
	clipB := minInt(h, int(clip.Bottom))

	minX := maxInt(clipL, int(math.Floor(ox0)))
	maxX := minInt(clipR-1, int(math.Ceil(ox1))-1)
	minY := maxInt(clipT, int(math.Floor(oy0)))
	maxY := minInt(clipB-1, int(math.Ceil(oy1))-1)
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
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawEllipseOutlineAA draws a uniform-thickness anti-aliased ellipse outline inscribed in
// [x0, y0, x1, y1] with thickness stroke, clipped to clip.
func drawEllipseOutlineAA(dst []byte, w, h int, clip win32.Rect, x0, y0, x1, y1, stroke float64, c rgba) {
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

	clipL := maxInt(0, int(clip.Left))
	clipT := maxInt(0, int(clip.Top))
	clipR := minInt(w, int(clip.Right))
	clipB := minInt(h, int(clip.Bottom))

	minX := maxInt(clipL, int(math.Floor(cx-rx-pad)))
	maxX := minInt(clipR-1, int(math.Ceil(cx+rx+pad)))
	minY := maxInt(clipT, int(math.Floor(cy-ry-pad)))
	maxY := minInt(clipB-1, int(math.Ceil(cy+ry+pad)))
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
					continue
				}
			}

			d := distToEllipsePerimeter(ax, ay, rx, ry) - hs
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// distToEllipsePerimeter computes the exact Euclidean distance from (px, py) (in the first quadrant)
// to the perimeter of an axis-aligned ellipse with semi-axes (a, b) via 4 iterations of evolute projection.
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

func intervalOverlap(a0, a1, b0, b1 float64) float64 {
	lo := math.Max(a0, b0)
	hi := math.Min(a1, b1)
	if hi <= lo {
		return 0
	}
	return hi - lo
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// drawArrowAA draws an anti-aliased directional arrow from tail (x0, y0) to tip (x1, y1)
// with a unified shaft + solid triangular arrowhead SDF, clipped to clip.
func drawArrowAA(dst []byte, w, h int, clip win32.Rect, x0, y0, x1, y1, stroke float64, c rgba) {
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

	// Triangle vertices: P0 = tip, P1 = left base, P2 = right base
	p0x, p0y := x1, y1
	baseX := x1 - ux*headLen
	baseY := y1 - uy*headLen
	p1x, p1y := baseX+nx*headHalfW, baseY+ny*headHalfW
	p2x, p2y := baseX-nx*headHalfW, baseY-ny*headHalfW

	hs := stroke * 0.5
	pad := hs + 1.5
	bMinX := math.Min(math.Min(x0, p0x), math.Min(p1x, p2x)) - pad
	bMaxX := math.Max(math.Max(x0, p0x), math.Max(p1x, p2x)) + pad
	bMinY := math.Min(math.Min(y0, p0y), math.Min(p1y, p2y)) - pad
	bMaxY := math.Max(math.Max(y0, p0y), math.Max(p1y, p2y)) + pad

	clipL := maxInt(0, int(clip.Left))
	clipT := maxInt(0, int(clip.Top))
	clipR := minInt(w, int(clip.Right))
	clipB := minInt(h, int(clip.Bottom))

	minX := maxInt(clipL, int(math.Floor(bMinX)))
	maxX := minInt(clipR-1, int(math.Ceil(bMaxX)))
	minY := maxInt(clipT, int(math.Floor(bMinY)))
	maxY := minInt(clipB-1, int(math.Ceil(bMaxY)))
	if minX > maxX || minY > maxY {
		return
	}

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			d := sdTriangle(px, py, p0x, p0y, p1x, p1y, p2x, p2y)
			if hasShaft {
				dShaft := distSegment(px, py, x0, y0, shaftEndX, shaftEndY) - hs
				if dShaft < d {
					d = dShaft
				}
			}
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// sdTriangle returns the exact signed Euclidean distance from (px, py) to the triangle (a, b, c).
// Negative inside, positive outside, 0 on the boundary.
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

	// Winding sign test (handles both CW and CCW triangles)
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

// badgeTextColor chooses a high-contrast foreground color (dark slate or pure white) for the badge fill.
func badgeTextColor(fill rgba) rgba {
	// Relative perceived luminance (Rec. 709)
	lum := 0.2126*float64(fill.r) + 0.7152*float64(fill.g) + 0.0722*float64(fill.b)
	if lum > 165 {
		return rgba{15, 23, 42, 255} // #0F172A on Amber / White
	}
	return rgba{255, 255, 255, 255}
}

// drawShapeBadgeAA draws a crisp circular (or pill for 2+ digits) sequential identifier badge
// anchored cleanly to the shape (top-left of Rect, upper-left arc of Ellipse, tail of Arrow).
func drawShapeBadgeAA(dst []byte, w, h int, clip win32.Rect, s Shape, x0, y0, x1, y1 float64, num int, r float64) {
	if num <= 0 {
		return
	}
	digits := strconv.Itoa(num)
	digitStep := r * 0.84
	halfW := r
	if len(digits) > 1 {
		halfW = r + float64(len(digits)-1)*digitStep*0.5
	}

	// Choose natural anchor coordinate per shape kind
	var bx, by float64
	switch s.Kind {
	case shapeRect:
		bx = math.Min(x0, x1)
		by = math.Min(y0, y1)
	case shapeEllipse:
		cx := (x0 + x1) * 0.5
		cy := (y0 + y1) * 0.5
		rx := math.Abs(x1-x0) * 0.5
		ry := math.Abs(y1-y0) * 0.5
		bx = cx - rx*0.70710678
		by = cy - ry*0.70710678
	case shapeArrow:
		bx = x0
		by = y0
	}

	// Clamp badge center inside clip so the badge is never cut off at image borders
	margin := 2.0
	minCx := float64(clip.Left) + halfW + margin
	maxCx := float64(clip.Right) - halfW - margin
	minCy := float64(clip.Top) + r + margin
	maxCy := float64(clip.Bottom) - r - margin
	if minCx <= maxCx {
		bx = clampFloat(bx, minCx, maxCx)
	} else {
		bx = float64(clip.Left+clip.Right) * 0.5
	}
	if minCy <= maxCy {
		by = clampFloat(by, minCy, maxCy)
	} else {
		by = float64(clip.Top+clip.Bottom) * 0.5
	}

	// Draw crisp dark outer border halo + colored pill fill
	borderT := math.Max(1.25, r*0.14)
	outerCol := rgba{15, 23, 42, 240}
	fillRoundRectClippedAA(dst, w, h, clip, bx-halfW-borderT, by-r-borderT, bx+halfW+borderT, by+r+borderT, r+borderT, outerCol)
	fillRoundRectClippedAA(dst, w, h, clip, bx-halfW, by-r, bx+halfW, by+r, r, s.Color)

	// Render centered crisp vector digits
	fg := badgeTextColor(s.Color)
	glyphH := r * 1.05
	glyphW := glyphH * 0.62
	stroke := math.Max(1.45, r*0.19)
	totalW := float64(len(digits)-1) * digitStep
	startX := bx - totalW*0.5
	for i := 0; i < len(digits); i++ {
		drawVectorDigitAA(dst, w, h, clip, digits[i], startX+float64(i)*digitStep, by, glyphW, glyphH, stroke, fg)
	}
}

func fillRoundRectClippedAA(dst []byte, w, h int, clip win32.Rect, x0, y0, x1, y1, radius float64, c rgba) {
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

	clipL := maxInt(0, int(clip.Left))
	clipT := maxInt(0, int(clip.Top))
	clipR := minInt(w, int(clip.Right))
	clipB := minInt(h, int(clip.Bottom))

	minX := maxInt(clipL, int(math.Floor(x0-1)))
	maxX := minInt(clipR-1, int(math.Ceil(x1+1)))
	minY := maxInt(clipT, int(math.Floor(y0-1)))
	maxY := minInt(clipB-1, int(math.Ceil(y1+1)))

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			dx := math.Abs(px-cx) - (hw - radius)
			dy := math.Abs(py-cy) - (hh - radius)
			dist := math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - radius
			cov := clamp01(0.5 - dist)
			if cov > 0 {
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// drawVectorDigitAA draws a clean geometric sans-serif digit ('0'-'9') centered at (cx, cy)
// using unified polyline SDF rendering so digits stay crisp at every scale and DPI.
func drawVectorDigitAA(dst []byte, w, h int, clip win32.Rect, ch byte, cx, cy, gw, gh, stroke float64, c rgba) {
	// Normalized polylines in [-0.5, +0.5] x [-0.5, +0.5]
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
	clipL := maxInt(0, int(clip.Left))
	clipT := maxInt(0, int(clip.Top))
	clipR := minInt(w, int(clip.Right))
	clipB := minInt(h, int(clip.Bottom))

	minX := maxInt(clipL, int(math.Floor(cx-gw*0.5-pad)))
	maxX := minInt(clipR-1, int(math.Ceil(cx+gw*0.5+pad)))
	minY := maxInt(clipT, int(math.Floor(cy-gh*0.5-pad)))
	maxY := minInt(clipB-1, int(math.Ceil(cy+gh*0.5+pad)))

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
				blendPixel(dst, w, h, x, y, c, cov)
			}
		}
	}
}

// copyBGRAAsClipboardDIB copies a 32-bit top-down BGRA image to the Windows clipboard
// as a universally compatible 24-bit bottom-up CF_DIB.
func copyBGRAAsClipboardDIB(hwnd uintptr, pixels []byte, w, h int32) error {
	if w <= 0 || h <= 0 || len(pixels) < int(w)*int(h)*4 {
		return errors.New("invalid image buffer for clipboard")
	}

	rowStride := (int(w)*3 + 3) &^ 3
	imgBytes := rowStride * int(h)
	headerSize := int(unsafe.Sizeof(bitmapInfoHeader{}))
	totalSize := headerSize + imgBytes

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(totalSize))
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc(%d) failed: %v", totalSize, err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock failed: %v", err)
	}

	dst := unsafe.Slice((*byte)(cPtr(ptr)), totalSize)
	binary.LittleEndian.PutUint32(dst[0:4], uint32(headerSize))
	binary.LittleEndian.PutUint32(dst[4:8], uint32(w))
	binary.LittleEndian.PutUint32(dst[8:12], uint32(h)) // positive = bottom-up DIB
	binary.LittleEndian.PutUint16(dst[12:14], 1)        // biPlanes
	binary.LittleEndian.PutUint16(dst[14:16], 24)       // biBitCount
	binary.LittleEndian.PutUint32(dst[16:20], biRGB)    // biCompression
	binary.LittleEndian.PutUint32(dst[20:24], uint32(imgBytes))
	for i := 24; i < headerSize; i++ {
		dst[i] = 0
	}

	pixDst := dst[headerSize:]
	srcStride := int(w) * 4
	for y := 0; y < int(h); y++ {
		srcRow := (int(h) - 1 - y) * srcStride
		dstRow := y * rowStride
		for x := 0; x < int(w); x++ {
			si := srcRow + x*4
			di := dstRow + x*3
			pixDst[di+0] = pixels[si+0] // B
			pixDst[di+1] = pixels[si+1] // G
			pixDst[di+2] = pixels[si+2] // R
		}
		for pad := int(w) * 3; pad < rowStride; pad++ {
			pixDst[dstRow+pad] = 0
		}
	}

	procGlobalUnlock.Call(hMem)

	var openErr error
	opened := retryUntil(clipboardOpenAttempts, clipboardOpenInterval, time.Sleep, func() bool {
		ok, _, err := procOpenClipboard.Call(hwnd)
		if ok == 0 {
			openErr = err
			return false
		}
		return true
	})
	if !opened {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("OpenClipboard failed after %d attempts: %v", clipboardOpenAttempts, openErr)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	res, _, err := procSetClipboardData.Call(cfDIB, hMem)
	if res == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData(CF_DIB) failed: %v", err)
	}
	// Ownership of hMem now belongs to the Windows clipboard; do not free it.
	return nil
}

// retryUntil은 try를 최대 attempts번 호출하고, 실패할 때마다 interval만큼 sleep으로 기다린다.
// try가 성공했는지 돌려주며, 마지막 실패 뒤에는 기다리지 않는다.
func retryUntil(attempts int, interval time.Duration, sleep func(time.Duration), try func() bool) bool {
	for i := 0; i < attempts; i++ {
		if try() {
			return true
		}
		if i < attempts-1 {
			sleep(interval)
		}
	}
	return false
}
