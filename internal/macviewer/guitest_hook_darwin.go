//go:build darwin && guitest

package macviewer

/*
#import <AppKit/AppKit.h>
#include "window_darwin.h"

static uintptr_t gtCurrentCursor(void) {
	return (uintptr_t)(__bridge void *)[NSCursor currentCursor];
}

static int gtWindowJoinsFullScreen(int num) {
	return ([NSApp windowWithWindowNumber:num].collectionBehavior & NSWindowCollectionBehaviorFullScreenAuxiliary) != 0;
}
*/
import "C"

// 화면 테스트는 사용자가 고른 색과 두께를 읽지도 바꾸지도 않는다.
func init() {
	stylePath = func() string { return "" }
}

// gtCursor는 이 앱이 마지막으로 정한 커서(NSCursor *)다. 메인 스레드에서 부른다.
func gtCursor() uintptr {
	return uintptr(C.gtCurrentCursor())
}

// gtJoinsFullScreen은 번호가 num인 창이 전체 화면 앱 위에도 함께 보이는 설정인지 알려 준다. 메인 스레드에서 부른다.
func gtJoinsFullScreen(num int) bool {
	return C.gtWindowJoinsFullScreen(C.int(num)) != 0
}

// gtLateInput은 창 handle에 대해 Objective-C가 부르는 입력·타이머·포커스 처리 함수를 차례로 부르고, (x, y)를
// 누르고 뗀다. macOS는 닫은 창에 보낸 이벤트를 뷰로 보내지 않으므로, 닫힌 창의 처리 함수가 아무 일도 하지 않는지는
// 처리 함수를 직접 불러 시험한다. 메인 스레드에서 부른다.
func gtLateInput(handle uintptr, x, y float64) {
	h := C.uintptr_t(handle)
	macviewerGoMouseMoved(h, C.double(x), C.double(y))
	macviewerGoMouseDown(h, C.double(x), C.double(y), 1, C.double(x), C.double(y), 0)
	macviewerGoMouseDragged(h, C.double(x+40), C.double(y+40), C.double(x+40), C.double(y+40), 0)
	macviewerGoMouseUp(h, C.double(x), C.double(y), 0)
	macviewerGoMouseDown(h, C.double(x), C.double(y), 2, C.double(x), C.double(y), 0)
	macviewerGoMouseUp(h, C.double(x), C.double(y), 0)
	macviewerGoMouseExited(h)
	macviewerGoKey(h, C.MVKeyCopy)
	macviewerGoKey(h, C.MVKeyClose)
	macviewerGoKey(h, C.MVKeyUndo)
	macviewerGoKey(h, C.MVKeyEscape)
	macviewerGoRightMouseDown(h)
	macviewerGoMenuMouseMoved(h, 5, 10)
	macviewerGoMenuMouseDown(h, 5, 10)
	macviewerGoMenuMouseExited(h)
	macviewerGoFrameChanged(h)
	macviewerGoFocus(h, 0)
	macviewerGoTimer(h, timerCopyFeedback)
	macviewerGoClosed(h)
}
