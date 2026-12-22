package macrecorder

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework AVFoundation -framework CoreGraphics -framework CoreMedia -framework CoreVideo -framework ScreenCaptureKit
#cgo guitest CFLAGS: -DMACRECORDER_GUITEST
#include "common_darwin.h"
*/
import "C"

// rect는 왼쪽 위가 원점이고 y가 아래로 커지는 사각형이다(포인트). 창과 녹화 영역은 Quartz 전역 좌표를 쓴다.
type rect struct {
	X, Y, W, H float64
}

func (r rect) right() float64  { return r.X + r.W }
func (r rect) bottom() float64 { return r.Y + r.H }

func (r rect) contains(x, y float64) bool {
	return x >= r.X && x < r.right() && y >= r.Y && y < r.bottom()
}

func toMRRect(r rect) C.MRRect {
	return C.MRRect{x: C.double(r.X), y: C.double(r.Y), w: C.double(r.W), h: C.double(r.H)}
}

func fromMRRect(r C.MRRect) rect {
	return rect{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)}
}

// visibleFrameFor는 r과 가장 많이 겹치는 화면에서 메뉴 막대와 Dock을 뺀 영역이다.
func visibleFrameFor(r rect) rect {
	return fromMRRect(C.mrVisibleFrame(toMRRect(r)))
}

// pointOnScreen은 점 (x, y)가 어느 화면 위에 있는지 알려 준다.
func pointOnScreen(x, y float64) bool {
	return C.mrPointOnScreen(C.double(x), C.double(y)) != 0
}
