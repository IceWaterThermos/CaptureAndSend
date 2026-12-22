// maccapture의 Objective-C 쪽(overlay_darwin.m)과 Go 쪽(capture_darwin.go)이 함께 쓰는 선언이다.
// Go 전처리부에서도 읽으므로 순수 C로만 쓴다.
#ifndef MACCAPTURE_OVERLAY_DARWIN_H
#define MACCAPTURE_OVERLAY_DARWIN_H

#include <stdint.h>

// MCSelection은 드래그 중인 선택 한 개의 계산 결과다(Go의 maccaptureGoSelection이 채운다).
typedef struct {
	// x, y, w, h는 화면에 그릴 선택이다(뷰 좌표, 포인트). 잘라 낼 픽셀 영역과 같은 자리다.
	double x, y, w, h;
	// px, py, pw, ph는 얼린 그림 안에서 잘라 낼 픽셀 영역이다.
	int px, py, pw, ph;
	// valid는 선택이 최소 크기 이상이면 1이다.
	int valid;
	// badge는 크기 배지 문구(UTF-8, NUL로 끝남)다.
	char badge[32];
} MCSelection;

// maccapture_preflight는 화면 기록 권한이 있으면 1을 돌려준다.
int maccapture_preflight(void);
// maccapture_request_access는 화면 기록 권한을 요청한다.
void maccapture_request_access(void);
// maccapture_set_cursor는 십자 커서를 만든다. pix1x는 size1x 픽셀, pix2x는 size2x 픽셀 정사각형의
// RGBA 그림이고, hotspot은 포인트 단위다. 메인 스레드에서 부른다.
void maccapture_set_cursor(const unsigned char *pix1x, int size1x, const unsigned char *pix2x, int size2x,
                           double hotspot);
// maccapture_cursor는 maccapture_set_cursor로 만든 커서(NSCursor *)를 돌려준다. 없으면 0이다.
uintptr_t maccapture_cursor(void);
// maccapture_freeze는 모든 디스플레이를 비동기로 찍고, 끝나면 메인 스레드에서
// maccaptureGoFreezeDone(gen, ...)을 부른다. Go가 1을 돌려주면 오버레이를 띄운다. macOS가 10초 안에 결과를 주지
// 않으면 실패로 끝낸다.
void maccapture_freeze(uint64_t gen);
// maccapture_close_overlays는 열린 오버레이를 모두 닫는다. restoreFocus가 0이 아니면 오버레이를 띄우기 전에
// 앞에 있던 앱을 다시 앞으로 가져온다(취소·실패할 때). 메인 스레드에서 부른다.
void maccapture_close_overlays(int restoreFocus);

#ifdef MACCAPTURE_GUITEST
// 화면 테스트(빌드 태그 guitest)에서만 있다. maccapture_guitest_set_frozen은 index번째 화면(NSScreen.screens
// 순서)을 얼린 그림으로 쓸 RGBA(위 줄부터, 그 화면의 픽셀 크기)를 복사해 두고, maccapture_guitest_clear_frozen은
// 그 그림을 모두 버린다. maccapture_guitest_freeze는 그 그림으로 maccapture_freeze와 같은 흐름을 밟는다. 화면을
// timeoutSec 안에 얼리지 못하면 실패로 끝내고, noReply가 0이 아니면 macOS가 결과를 주지 않는 경우를 흉내 낸다.
void maccapture_guitest_set_frozen(int index, const uint8_t *rgba, int width, int height);
void maccapture_guitest_clear_frozen(void);
void maccapture_guitest_freeze(uint64_t gen, double timeoutSec, int noReply);
// maccapture_guitest_screens_changed는 화면 구성이 바뀌었다는 알림을 보낸다. changed가 0이 아니면 열린 오버레이가
// 기억하는 화면 크기를 실제와 다르게 바꾼 뒤 보낸다.
void maccapture_guitest_screens_changed(int changed);
#endif

#endif
