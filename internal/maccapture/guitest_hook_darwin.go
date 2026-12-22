//go:build darwin && guitest

package maccapture

/*
#include <stdlib.h>
#include "overlay_darwin.h"
*/
import "C"

import (
	"fmt"
	"image"
	"time"
	"unsafe"
)

// startWithFrames는 화면 테스트용 Start다. 화면 기록 권한을 확인하지 않고, frames[i]를 i번째 화면
// (NSScreen.screens 순서)을 얼린 그림으로 쓴다. frames[i]의 크기는 그 화면의 포인트 크기 × 배율이어야 한다.
// 그림이 없는 화면이 있으면 화면 얼리기가 실패한다. 메인 스레드에서 부른다.
func startWithFrames(opts Options, frames []*image.RGBA) error {
	return startTestFreeze(opts, frames, time.Minute, false)
}

// startTestFreeze는 startWithFrames와 같되 화면 얼리기의 시간 제한을 정하고, noReply이면 macOS가 결과를 주지 않는
// 경우를 흉내 낸다.
func startTestFreeze(opts Options, frames []*image.RGBA, timeout time.Duration, noReply bool) error {
	if IsActive() {
		return errAlreadyActive
	}
	C.maccapture_guitest_clear_frozen()
	for i, f := range frames {
		b := f.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 || f.Stride != b.Dx()*4 {
			return fmt.Errorf("maccapture: test frame %d must be a packed RGBA image", i)
		}
		C.maccapture_guitest_set_frozen(C.int(i), (*C.uint8_t)(unsafe.Pointer(&f.Pix[0])), C.int(b.Dx()), C.int(b.Dy()))
	}
	s := begin(opts)
	never := C.int(0)
	if noReply {
		never = 1
	}
	C.maccapture_guitest_freeze(C.uint64_t(s.gen), C.double(timeout.Seconds()), never)
	return nil
}

// gtScreensChanged는 화면 구성이 바뀌었다는 알림을 보낸다. changed이면 열린 오버레이가 기억하는 화면을 실제와
// 다르게 만든 뒤 보낸다. 메인 스레드에서 부른다.
func gtScreensChanged(changed bool) {
	c := C.int(0)
	if changed {
		c = 1
	}
	C.maccapture_guitest_screens_changed(c)
}

// gtRestoredFocus는 오버레이를 마지막으로 닫을 때 이전 앱을 앞으로 가져오게 했는지 알려 준다. 메인 스레드에서 부른다.
func gtRestoredFocus() bool {
	return C.maccapture_guitest_restore_focus() == 1
}

// activeGen은 열린 세션의 번호다. 열린 세션이 없으면 0이다.
func activeGen() uint64 {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return 0
	}
	return active.gen
}

// gtLateCallbacks는 세션 gen에 대해 Objective-C가 부르는 콜백을 모두 부른다. macOS는 닫은 창에 보낸 이벤트를
// 뷰로 보내지 않으므로, 끝난 세션의 콜백이 무시되는지는 콜백을 직접 불러 시험한다. 화면 얼리기 완료 콜백이
// 오버레이를 띄우라고(1) 답했는지 돌려준다. 메인 스레드에서 부른다.
func gtLateCallbacks(gen uint64) (freezeShows bool) {
	g := C.uint64_t(gen)
	msg := C.CString("late callback")
	defer C.free(unsafe.Pointer(msg))
	freezeShows = maccaptureGoFreezeDone(g, 1, nil) != 0
	maccaptureGoFreezeDone(g, 0, msg)
	pix := make([]byte, 4*4*4)
	maccaptureGoCaptured(g, unsafe.Pointer(&pix[0]), 4, 4, 0, 0, 1, 0, 0)
	maccaptureGoRegion(g, 1, 0, 0, 1, 0, 0, 16, 16)
	maccaptureGoPress(g, C.MCPartVideo)
	maccaptureGoPress(g, C.MCPartClose)
	maccaptureGoFail(g, msg)
	maccaptureGoCancel(g)
	return freezeShows
}

// activeMode는 열린 세션의 모드다.
func activeMode() Mode {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return -1
	}
	return active.mode
}

// gtLayout은 screen번째 화면(NSScreen.screens 순서)의 막대 배치다. 메인 스레드에서 부른다.
func gtLayout(screen int) modeBarLayout {
	var l C.MCModeBarLayout
	C.maccapture_guitest_layout(C.int(screen), &l)
	return layoutFromC(&l)
}

// gtPointer는 마우스가 screen번째 화면의 점 (x, y)로 움직인 것처럼 처리하고, 그 점의 커서가 화살표인지 돌려준다.
// 메인 스레드에서 부른다.
func gtPointer(screen int, x, y float64) (arrow bool) {
	return C.maccapture_guitest_pointer(C.int(screen), C.double(x), C.double(y)) != 0
}

// gtAXButton은 VoiceOver가 읽는 막대 단추 하나다. Frame은 Cocoa 전역 좌표다.
type gtAXButton struct {
	Role, Label, Help string
	Value             int // 값이 없으면 -1이다.
	Enabled           bool
	Frame             rectF
}

// gtAXButtons는 screen번째 화면에서 VoiceOver가 읽는 막대 단추를 돌려준다. 메인 스레드에서 부른다.
func gtAXButtons(screen int) []gtAXButton {
	var buf [8]C.MCAXInfo
	n := int(C.maccapture_guitest_ax(C.int(screen), &buf[0], C.int(len(buf))))
	var out []gtAXButton
	for _, b := range buf[:n] {
		out = append(out, gtAXButton{
			Role:    C.GoString(&b.role[0]),
			Label:   C.GoString(&b.label[0]),
			Help:    C.GoString(&b.help[0]),
			Value:   int(b.value),
			Enabled: b.enabled != 0,
			Frame:   rectFromC(b.frame),
		})
	}
	return out
}

// gtAXPress는 VoiceOver로 child번째 단추를 누른 것처럼 처리한다. 메인 스레드에서 부른다.
func gtAXPress(screen, child int) bool {
	return C.maccapture_guitest_ax_press(C.int(screen), C.int(child)) != 0
}
