package maccapture

import "time"

// Shot은 화면에서 잘라 낸 그림 한 장이다.
//
// 좌표는 Quartz 전역 화면 좌표다. 주 화면의 왼쪽 위가 원점이고 y는 아래로 커지며 단위는
// 포인트다. Cocoa 창 좌표(왼쪽 아래 원점)로 바꿀 때는 주 화면 높이에서 뺀다.
type Shot struct {
	// X, Y는 잘라 낸 영역의 왼쪽 위 모서리다(포인트).
	X, Y float64
	// Scale은 영역이 있던 화면의 배율(포인트당 픽셀 수)이다. 레티나 화면은 2다.
	Scale float64
	// Width, Height는 그림의 픽셀 크기다.
	Width, Height int
	// Pixels는 위 줄부터 놓인 sRGB RGBA 픽셀이다. 알파는 늘 255이고 길이는 Width*Height*4다.
	Pixels []byte
	// CapturedAt은 화면을 얼린 시각이다.
	CapturedAt time.Time
}

// PointWidth는 그림이 화면에서 차지하던 너비(포인트)다.
func (s *Shot) PointWidth() float64 { return float64(s.Width) / s.scale() }

// PointHeight는 그림이 화면에서 차지하던 높이(포인트)다.
func (s *Shot) PointHeight() float64 { return float64(s.Height) / s.scale() }

func (s *Shot) scale() float64 {
	if s.Scale <= 0 {
		return 1
	}
	return s.Scale
}
