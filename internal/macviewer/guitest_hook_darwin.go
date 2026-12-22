//go:build darwin && guitest

package macviewer

/*
#include "window_darwin.h"
*/
import "C"

// gtLateInput은 창 handle에 대해 Objective-C가 부르는 입력·타이머·포커스 처리 함수를 차례로 부르고, (x, y)를
// 누르고 뗀다. macOS는 닫은 창에 보낸 이벤트를 뷰로 보내지 않으므로, 닫힌 창의 처리 함수가 아무 일도 하지 않는지는
// 처리 함수를 직접 불러 시험한다. 메인 스레드에서 부른다.
func gtLateInput(handle uintptr, x, y float64) {
	h := C.uintptr_t(handle)
	macviewerGoMouseMoved(h, C.double(x), C.double(y))
	macviewerGoMouseDown(h, C.double(x), C.double(y), 1, C.double(x), C.double(y))
	macviewerGoMouseDragged(h, C.double(x+40), C.double(y+40))
	macviewerGoMouseUp(h, C.double(x), C.double(y))
	macviewerGoMouseDown(h, C.double(x), C.double(y), 2, C.double(x), C.double(y))
	macviewerGoMouseUp(h, C.double(x), C.double(y))
	macviewerGoMouseExited(h)
	macviewerGoKey(h, C.MVKeyCopy)
	macviewerGoKey(h, C.MVKeyClose)
	macviewerGoFocus(h, 0)
	macviewerGoTimer(h, timerCopyFeedback)
	macviewerGoClosed(h)
}
