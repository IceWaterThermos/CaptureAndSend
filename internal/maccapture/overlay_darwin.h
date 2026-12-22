// maccapture의 Objective-C 쪽(overlay_darwin.m)과 Go 쪽(capture_darwin.go)이 함께 쓰는 선언이다.
// Go 전처리부에서도 읽으므로 순수 C로만 쓴다.
#ifndef MACCAPTURE_OVERLAY_DARWIN_H
#define MACCAPTURE_OVERLAY_DARWIN_H

#include <stdint.h>

// 오버레이의 모드다.
enum { MCModeScreenshot = 0, MCModeVideo = 1 };

// 모드 막대 안의 위치다. MCPartBar는 막대 위지만 단추가 아닌 곳이다.
enum { MCPartNone = 0, MCPartBar, MCPartScreenshot, MCPartVideo, MCPartClose };

// 막대 단추 안의 좌우 여백, 아이콘 크기, 아이콘과 글자 사이의 간격이다(포인트). 배치와 그리기가 함께 쓴다.
enum { MCBarBtnPadX = 12, MCBarIconSize = 16, MCBarIconGap = 8 };

// MCRect는 뷰 좌표(왼쪽 위 원점, y는 아래로, 포인트)의 사각형이다.
typedef struct {
	double x, y, w, h;
} MCRect;

// MCModeBarLayout은 모드 막대의 배치다(Go의 maccaptureGoModeBarLayout이 채운다).
typedef struct {
	MCRect bar, screenshot, video, close, sep;
} MCModeBarLayout;

// MCBarState는 막대 하나를 그리는 데 필요한 상태다(Go의 maccaptureGoBarState가 채운다).
typedef struct {
	int mode;
	int videoAvailable;
	// hint는 안내 알약 문구(UTF-8, NUL로 끝남)다.
	char hint[128];
} MCBarState;

// MCSelection은 드래그 중인 선택 한 개의 계산 결과다(Go의 maccaptureGoSelection이 채운다).
typedef struct {
	// x, y, w, h는 화면에 그릴 선택이다(뷰 좌표, 포인트). 잘라 낼 픽셀 영역과 같은 자리다.
	double x, y, w, h;
	// px, py, pw, ph는 얼린 그림 안에서 잘라 낼 픽셀 영역이다.
	int px, py, pw, ph;
	// mode는 선택을 계산할 때의 모드다.
	int mode;
	// valid는 선택이 그 모드의 최소 크기 이상이면 1이다.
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
// 앞에 있던 앱을 다시 앞으로 가져온다(취소하거나 실패할 때, 녹화할 영역을 골랐을 때). 메인 스레드에서 부른다.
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
// maccapture_guitest_restore_focus는 오버레이를 마지막으로 닫을 때 이전 앱을 앞으로 가져오라고 했는지(1 또는 0)
// 돌려준다. 아직 닫은 적이 없으면 -1이다.
int maccapture_guitest_restore_focus(void);
// 아래 함수의 index는 열린 오버레이의 화면 번호(NSScreen.screens 순서)이고, 점은 뷰 좌표다.
// maccapture_guitest_layout은 막대 배치를 채우고, maccapture_guitest_pointer는 마우스가 그 점으로 움직인 것처럼
// 처리한 뒤 그 점에서 쓰는 커서가 화살표면 1, 십자면 0을 돌려준다.
void maccapture_guitest_layout(int index, MCModeBarLayout *out);
int maccapture_guitest_pointer(int index, double x, double y);

// MCAXInfo는 VoiceOver가 읽는 막대 단추 하나다. frame은 Cocoa 전역 좌표다.
typedef struct {
	char role[64];
	char label[64];
	char help[128];
	int value; // 값이 없으면 -1이다.
	int enabled;
	MCRect frame;
} MCAXInfo;
// maccapture_guitest_ax는 막대 단추를 최대 max개 채우고 그 수를 돌려준다. maccapture_guitest_ax_press는 VoiceOver로
// child번째 단추를 누르고, 눌렸으면 1을 돌려준다.
int maccapture_guitest_ax(int index, MCAXInfo *out, int max);
int maccapture_guitest_ax_press(int index, int child);
#endif

#endif
