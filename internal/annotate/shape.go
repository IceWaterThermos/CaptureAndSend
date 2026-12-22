// Package annotate는 캡처 그림 위에 그리는 주석(번호가 붙는 사각형·타원·화살표)의 계산, 그리기, 실행 취소, 마지막
// 색·두께 저장을 맡는다. Windows 판(internal/viewer)과 맥 판(internal/macviewer)이 함께 쓰며, 창 시스템은 부르지
// 않는다.
package annotate

import (
	"image/color"
	"math"
)

// Tool은 캡처 창에서 고른 그리기 도구다.
type Tool int

const (
	ToolNone Tool = iota
	ToolRect
	ToolEllipse
	ToolArrow
)

// Kind는 도구가 그리는 도형 종류를 돌려준다. ToolNone이면 두 번째 값이 false다.
func (t Tool) Kind() (Kind, bool) {
	switch t {
	case ToolRect:
		return KindRect, true
	case ToolEllipse:
		return KindEllipse, true
	case ToolArrow:
		return KindArrow, true
	default:
		return KindRect, false
	}
}

// Kind는 도형 종류다.
type Kind int

const (
	KindRect Kind = iota
	KindEllipse
	KindArrow
)

// Shape는 주석 하나다. 좌표와 선 두께의 단위는 원본 그림의 픽셀이다. 화살표는 (X0, Y0)이 꼬리, (X1, Y1)이 촉이다.
type Shape struct {
	Kind   Kind
	X0, Y0 float64
	X1, Y1 float64
	Color  color.NRGBA
	Stroke float64
}

// Diagonal은 도형을 끌어 그린 거리(원본 그림의 픽셀)다.
func (s Shape) Diagonal() float64 {
	return math.Hypot(s.X1-s.X0, s.Y1-s.Y0)
}

// MinDrag는 도형으로 남길 최소 끌기 거리다. 이보다 짧으면 실수로 누른 것으로 보고 버린다.
const MinDrag = 3.0

// Palette는 고를 수 있는 색이다. 밝은 그림과 어두운 그림 모두에서 잘 보이는 색으로 골랐다.
var Palette = []color.NRGBA{
	{R: 239, G: 68, B: 68, A: 255},   // 빨강 #EF4444
	{R: 245, G: 158, B: 11, A: 255},  // 호박색 #F59E0B
	{R: 34, G: 197, B: 94, A: 255},   // 초록 #22C55E
	{R: 56, G: 189, B: 248, A: 255},  // 하늘색 #38BDF8
	{R: 248, G: 250, B: 252, A: 255}, // 흰색 #F8FAFC
}

// StrokeWidths는 고를 수 있는 선 두께(얇게, 중간, 굵게)다. 배율이 1인 화면에서 찍은 그림의 픽셀 단위다.
var StrokeWidths = []float64{2.0, 4.0, 6.5}

// ImagePoint는 그림을 (dstX, dstY)에 dstW×dstH 크기로 보여 주는 창에서 점 (x, y)에 해당하는 원본 그림의 좌표를
// 구한다. 그림 밖의 점은 그림 가장자리로 옮긴다.
func ImagePoint(x, y, dstX, dstY, dstW, dstH float64, imgW, imgH int) (float64, float64) {
	if dstW <= 0 || dstH <= 0 || imgW <= 0 || imgH <= 0 {
		return 0, 0
	}
	ix := (x - dstX) * float64(imgW) / dstW
	iy := (y - dstY) * float64(imgH) / dstH
	return clampFloat(ix, 0, float64(imgW)), clampFloat(iy, 0, float64(imgH))
}

// Dragged는 원본 그림의 (startX, startY)에서 (curX, curY)까지 끌어 그린 도형을 만든다. 사각형과 타원은 X0<=X1,
// Y0<=Y1이 되게 맞추고, 화살표는 끈 방향(꼬리에서 촉)을 지킨다. constrain(Shift)이 참이면 사각형과 타원은 가로와
// 세로를 같게, 화살표는 45도 단위로 맞춘다. 도형은 그림 밖으로 나가지 않는다.
func Dragged(kind Kind, startX, startY, curX, curY float64, constrain bool, imgW, imgH int, col color.NRGBA, stroke float64) Shape {
	if kind == KindArrow {
		endX, endY := curX, curY
		if constrain {
			dx := curX - startX
			dy := curY - startY
			length := math.Hypot(dx, dy)
			if length > 0 {
				const step = math.Pi / 4.0
				ang := math.Round(math.Atan2(dy, dx)/step) * step
				ux, uy := math.Cos(ang), math.Sin(ang)
				// 맞춘 화살촉이 그림 안에 남도록 길이를 줄인다.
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
			Kind:   KindArrow,
			X0:     clampFloat(startX, 0, float64(imgW)),
			Y0:     clampFloat(startY, 0, float64(imgH)),
			X1:     clampFloat(endX, 0, float64(imgW)),
			Y1:     clampFloat(endY, 0, float64(imgH)),
			Color:  col,
			Stroke: stroke,
		}
	}

	endX, endY := curX, curY
	if constrain {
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
		// 정사각형이 그림 안에 남도록 변의 길이를 줄인다.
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

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
