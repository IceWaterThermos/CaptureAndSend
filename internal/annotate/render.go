package annotate

import (
	"image"
	"math"
)

const (
	// 번호 배지 반지름의 기준값과 한계(배율이 1인 화면의 픽셀). 화면에 보이는 배지는 표시 배율에 비례하되 이
	// 범위로 제한된다.
	badgeBaseRadius = 9.5
	badgeMinRadius  = 8.5
	badgeMaxRadius  = 16.0

	// previewBadgeMin은 그리는 중인 도형에 번호를 보이기 시작하는 끌기 거리(배율이 1인 화면의 픽셀)다.
	previewBadgeMin = 18.0

	// minRenderStroke는 줄여 보여도 선이 사라지지 않게 하는 최소 두께(버퍼 픽셀)다.
	minRenderStroke = 1.25
)

// ScreenBadgeRadius는 표시 배율(보이는 너비 / 원래 너비)에서 화면에 보이는 배지 반지름을 돌려준다.
// 배율에 비례하되 [8.5, 16] 범위로 제한된다.
func ScreenBadgeRadius(displayScale float64) float64 {
	return clampFloat(badgeBaseRadius*displayScale, badgeMinRadius, badgeMaxRadius)
}

// ExportBadgeRadius는 내보내거나 복사하는 그림에서 쓸 배지 반지름을 돌려준다. 내보낸 그림에서 배지가 차지하는
// 비율이 displayScale로 화면에서 보던 것과 같아진다. displayScale이 0 이하이거나 유효하지 않으면 1로 본다.
func ExportBadgeRadius(displayScale float64) float64 {
	if displayScale <= 0 || math.IsNaN(displayScale) || math.IsInf(displayScale, 0) {
		displayScale = 1
	}
	return ScreenBadgeRadius(displayScale) / displayScale
}

// Options는 Render의 선택 값이다.
type Options struct {
	// Preview는 그리는 중인 도형이다. 어느 정도 커지면 다음 번호를 붙인다.
	Preview *Shape
	// BadgeRadius는 배지 반지름(버퍼 픽셀)이다. 0이면 dst의 배율에서 구한다.
	BadgeRadius float64
	// PixelScale은 버퍼가 화면일 때 그 화면의 포인트당 픽셀 수다. 0이면 1로 본다.
	PixelScale float64
}

// Render는 원본 크기가 imgW×imgH인 그림을 dst에 맞춰 보여 줄 때의 주석을 그린다. 확정한 도형, 그리는 중인 도형을
// 차례로 그리고, 번호 배지는 다른 도형에 가리지 않도록 맨 위에 그린다. dst 밖에는 그리지 않는다.
func Render(cv Canvas, dst image.Rectangle, imgW, imgH int, shapes []Shape, opt Options) {
	if dst.Dx() <= 0 || dst.Dy() <= 0 || imgW <= 0 || imgH <= 0 || len(cv.Pix) < cv.W*cv.H*4 {
		return
	}
	pixelScale := opt.PixelScale
	if pixelScale <= 0 {
		pixelScale = 1
	}

	scaleX := float64(dst.Dx()) / float64(imgW)
	scaleY := float64(dst.Dy()) / float64(imgH)
	strokeScale := math.Min(scaleX, scaleY)

	// scaled는 버퍼 좌표로 옮긴 도형이다.
	scaled := func(s Shape) Shape {
		s.X0 = float64(dst.Min.X) + s.X0*scaleX
		s.Y0 = float64(dst.Min.Y) + s.Y0*scaleY
		s.X1 = float64(dst.Min.X) + s.X1*scaleX
		s.Y1 = float64(dst.Min.Y) + s.Y1*scaleY
		s.Stroke = math.Max(s.Stroke*strokeScale, minRenderStroke)
		return s
	}

	badges := make([]Shape, 0, len(shapes)+1)
	for _, s := range shapes {
		s = scaled(s)
		cv.shape(dst, s)
		badges = append(badges, s)
	}
	if opt.Preview != nil {
		s := scaled(*opt.Preview)
		cv.shape(dst, s)
		if opt.Preview.Diagonal()*strokeScale >= previewBadgeMin*pixelScale {
			badges = append(badges, s)
		}
	}

	badgeR := opt.BadgeRadius
	if badgeR <= 0 {
		badgeR = ScreenBadgeRadius(strokeScale)
	}
	for i, s := range badges {
		cv.badge(dst, s, i+1, badgeR)
	}
}

// shape는 버퍼 좌표로 옮긴 도형 하나를 그린다.
func (cv Canvas) shape(clip image.Rectangle, s Shape) {
	switch s.Kind {
	case KindRect:
		cv.RectOutline(clip, s.X0, s.Y0, s.X1, s.Y1, s.Stroke, s.Color)
	case KindEllipse:
		cv.EllipseOutline(clip, s.X0, s.Y0, s.X1, s.Y1, s.Stroke, s.Color)
	case KindArrow:
		cv.Arrow(clip, s.X0, s.Y0, s.X1, s.Y1, s.Stroke, s.Color)
	}
}

// Compose는 imgW×imgH 크기의 원본 픽셀 pix를 복사해 모든 주석을 원본 해상도로 그려 돌려준다. bgr은 pix의 픽셀
// 순서(Canvas.BGR 참고), badgeRadius는 배지 반지름(원본 픽셀, ExportBadgeRadius 참고)이다.
func Compose(pix []byte, bgr bool, imgW, imgH int, shapes []Shape, badgeRadius float64) []byte {
	out := append([]byte(nil), pix...)
	if len(shapes) == 0 {
		return out
	}
	Render(Canvas{Pix: out, W: imgW, H: imgH, BGR: bgr}, image.Rect(0, 0, imgW, imgH), imgW, imgH, shapes,
		Options{BadgeRadius: badgeRadius})
	return out
}
