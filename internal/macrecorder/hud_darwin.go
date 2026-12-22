package macrecorder

/*
#include "hud_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// 녹화하는 동안 영역 둘레에 빨간 테두리를 그려 어디가 찍히고 있는지 보여 주고, 영역 옆에 녹화 시간과 Stop 단추가 있는
// 멈춤 막대를 띄운다.

// 멈춤 막대와 테두리의 크기(포인트).
const (
	hudWidth      = 250.0
	hudHeight     = 36.0
	hudLine       = 2.0  // 막대 위아래 빨간 줄의 두께
	hudStopLeft   = 78.0 // 막대 오른쪽 끝에서 Stop 단추 왼쪽 끝까지의 거리
	hudStopRight  = 6.0  // 막대 오른쪽 끝에서 Stop 단추 오른쪽 끝까지의 거리
	hudStopInsetY = 5.0
	hudLabelLeft  = 12.0
	hudLabelRight = 82.0 // 막대 오른쪽 끝에서 시간 표시가 끝나는 곳까지의 거리
	hudGap        = 8.0  // 막대와 녹화 영역 사이의 간격
	hudMargin     = 4.0  // 쓸 수 있는 영역의 가장자리에서 떨어지는 최소 거리
	hudOffset     = 12.0 // 영역 위아래에 자리가 없을 때 쓸 수 있는 영역의 위쪽에서 떨어지는 거리

	recFrameWidth = 3.0 // 테두리 두께
	// recFrameProbe는 영역 바깥에 테두리를 그릴 자리가 있는지 살피는 거리다. 영역이 반 포인트 자리에 놓여도 위와 아래,
	// 왼쪽과 오른쪽을 똑같이 판단하도록 0.5와 1 사이의 값을 쓴다.
	recFrameProbe = 0.75
)

// hudBarRect는 멈춤 막대를 놓을 자리다. 녹화 영역 region 위 가운데에 놓고, 자리가 없으면 영역 아래, 그것도 안 되면
// 쓸 수 있는 영역 work의 위쪽에 놓는다.
func hudBarRect(region, work rect) rect {
	x := math.Round(region.X + (region.W-hudWidth)/2)
	y := math.Round(region.Y - hudHeight - hudGap)
	if y < work.Y+hudMargin {
		y = math.Round(region.bottom() + hudGap)
	}
	if y < work.Y+hudMargin || y+hudHeight > work.bottom()-hudMargin {
		y = work.Y + hudOffset
	}
	x = min(max(x, work.X+hudMargin), work.right()-hudWidth-hudMargin)
	return rect{X: x, Y: y, W: hudWidth, H: hudHeight}
}

// hudStopRect와 hudLabelRect는 막대 왼쪽 위를 기준으로 한 Stop 단추와 시간 표시의 자리다.
func hudStopRect() rect {
	return rect{X: hudWidth - hudStopLeft, Y: hudStopInsetY, W: hudStopLeft - hudStopRight, H: hudHeight - 2*hudStopInsetY}
}

func hudLabelRect() rect {
	return rect{X: hudLabelLeft, W: hudWidth - hudLabelLeft - hudLabelRight, H: hudHeight}
}

// hudLabelText는 녹화 시간 표시다. elapsed는 0과 maxDur 사이로 자른다.
func hudLabelText(elapsed, maxDur time.Duration) string {
	elapsed = min(max(elapsed, 0), maxDur)
	return fmt.Sprintf("● REC  %.1fs / %.0fs", elapsed.Seconds(), maxDur.Seconds())
}

// recFrameRects는 녹화 영역 region 둘레에 두께 t인 테두리를 놓을 자리를 정한다. 테두리는 outer에서 inner를 뺀 부분이다.
//
// 테두리는 녹화하는 화면을 가리지 않게 영역 바깥에 둔다. 바깥이 화면 밖인 변(화면 가장자리에 붙은 영역)만 영역 안쪽에
// 그린다. 이 앱의 창은 녹화 필터가 빼므로 안쪽에 그려도 녹화에 찍히지 않는다. 안쪽 테두리가 영역을 다 덮을 만큼 영역이
// 작으면 안쪽에는 그리지 않는다. 그릴 변이 없으면 ok가 거짓이다. onScreen은 점이 어느 화면 위에 있는지 알려 준다.
func recFrameRects(region rect, t float64, onScreen func(x, y float64) bool) (outer, inner rect, ok bool) {
	if !(t > 0 && region.W > 0 && region.H > 0) {
		return region, region, false
	}
	cx := region.X + region.W/2
	cy := region.Y + region.H/2
	// 변마다 영역 바깥으로 넓힐 두께(out)와 안쪽으로 좁힐 두께(in)를 정한다.
	side := func(x, y float64) (out, in float64) {
		if onScreen(x, y) {
			return t, 0
		}
		return 0, t
	}
	topOut, topIn := side(cx, region.Y-recFrameProbe)
	bottomOut, bottomIn := side(cx, region.bottom()+recFrameProbe)
	leftOut, leftIn := side(region.X-recFrameProbe, cy)
	rightOut, rightIn := side(region.right()+recFrameProbe, cy)

	outer = rect{X: region.X - leftOut, Y: region.Y - topOut, W: region.W + leftOut + rightOut, H: region.H + topOut + bottomOut}
	inner = rect{X: region.X + leftIn, Y: region.Y + topIn, W: region.W - leftIn - rightIn, H: region.H - topIn - bottomIn}
	if inner.W <= 0 || inner.H <= 0 {
		inner = region
	}
	return outer, inner, outer != inner
}

// recFrameWindowRect는 r을 포함하는 가장 작은 정수 좌표 사각형이다. AppKit이 창 자리를 정수 포인트로 맞춰도 테두리가 반 포인트
// 밀리지 않도록, 창은 이 자리에 놓고 테두리는 창 안에서 제자리에 그린다.
func recFrameWindowRect(r rect) rect {
	x, y := math.Floor(r.X), math.Floor(r.Y)
	return rect{X: x, Y: y, W: math.Ceil(r.right()) - x, H: math.Ceil(r.bottom()) - y}
}

// hud는 녹화 하나의 멈춤 막대와 테두리다. 메인 스레드에서만 읽고 쓴다.
type hud struct {
	handle    uintptr
	maxDur    time.Duration
	startedAt time.Time // 첫 장면이 온 시각. 그전에는 zero다
	onStop    func()    // 한 번 부르거나 닫으면 nil이 된다
}

var (
	hudRegMu      sync.Mutex
	hudReg        = make(map[uintptr]*hud)
	hudLastHandle uintptr
)

func hudFor(handle uintptr) *hud {
	hudRegMu.Lock()
	defer hudRegMu.Unlock()
	return hudReg[handle]
}

// openHUD는 녹화 영역 region 둘레의 빨간 테두리와 멈춤 막대를 띄운다. onStop은 Stop을 누르면 메인 스레드에서 한 번
// 불린다. region은 Quartz 전역 좌표다.
func openHUD(region rect, maxDur time.Duration, onStop func()) (*hud, error) {
	if !(region.W > 0 && region.H > 0) {
		return nil, fmt.Errorf("invalid recording region %+v", region)
	}
	h := &hud{maxDur: maxDur, onStop: onStop}
	hudRegMu.Lock()
	hudLastHandle++
	h.handle = hudLastHandle
	hudReg[h.handle] = h
	hudRegMu.Unlock()

	handle := C.uintptr_t(h.handle)
	bar := hudBarRect(region, visibleFrameFor(region))
	if C.mrHUDCreateBar(handle, toMRRect(bar), toMRRect(hudLabelRect()), toMRRect(hudStopRect()), hudLine) == 0 {
		h.close()
		return nil, errors.New("cannot create the recording bar")
	}
	if outer, inner, ok := recFrameRects(region, recFrameWidth, pointOnScreen); ok {
		if C.mrHUDCreateFrame(handle, toMRRect(recFrameWindowRect(outer)), toMRRect(outer), toMRRect(inner)) == 0 {
			h.close()
			return nil, errors.New("cannot create the recording frame")
		}
	}
	C.mrHUDShow(handle)
	return h, nil
}

// start는 첫 장면이 온 시각을 정한다. 그전에는 시간이 0.0s로 보인다.
func (h *hud) start(at time.Time) {
	h.startedAt = at
	C.mrHUDRefresh(C.uintptr_t(h.handle))
}

// close는 막대와 테두리를 닫는다. 여러 번 불러도 된다. 닫은 뒤에는 onStop을 부르지 않는다.
func (h *hud) close() {
	h.onStop = nil
	hudRegMu.Lock()
	delete(hudReg, h.handle)
	hudRegMu.Unlock()
	C.mrHUDClose(C.uintptr_t(h.handle))
}

// label은 지금 보일 녹화 시간 표시다.
func (h *hud) label() string {
	var elapsed time.Duration
	if !h.startedAt.IsZero() {
		elapsed = time.Since(h.startedAt)
	}
	return hudLabelText(elapsed, h.maxDur)
}

// macrecorderGoHUDLabel은 지금 보일 녹화 시간 표시를 malloc한 문자열로 돌려준다. 부른 쪽이 free한다. 닫은 막대면 NULL이다.
//
//export macrecorderGoHUDLabel
func macrecorderGoHUDLabel(handle C.uintptr_t) *C.char {
	h := hudFor(uintptr(handle))
	if h == nil {
		return nil
	}
	return C.CString(h.label())
}

// macrecorderGoHUDStop은 Stop 단추나 Esc를 눌렀을 때 불린다. onStop은 한 번만 부른다.
//
//export macrecorderGoHUDStop
func macrecorderGoHUDStop(handle C.uintptr_t) {
	h := hudFor(uintptr(handle))
	if h == nil || h.onStop == nil {
		return
	}
	fn := h.onStop
	h.onStop = nil
	fn()
}
