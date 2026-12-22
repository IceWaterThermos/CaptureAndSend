// 영상 카드 창의 Go 코드와 Objective-C 코드가 함께 쓰는 선언이다. cgo가 읽으므로 순수 C로만 쓴다.
// 카드마다 Go가 정한 정수 핸들을 쓰며, Go 함수 값이나 Go 포인터는 간직하지 않는다.
#ifndef MACRECORDER_CARD_DARWIN_H
#define MACRECORDER_CARD_DARWIN_H

#include <stdint.h>

#include "common_darwin.h"

enum { MRCardButtonCount = 3 };

// MRCardButton은 캡션 단추 하나다. label은 VoiceOver가 읽는 이름이다.
typedef struct {
	int button; // Go의 cardBtn* 값
	MRRect rect;
	const char *label;
} MRCardButton;

// MRCardSpec은 카드를 만들 때 한 번 넘기는 내용이다. 문자열은 UTF-8이고 mrCardCreate가 복사한다. frame은 Quartz 전역
// 좌표, 나머지 사각형은 창 왼쪽 위 기준이고 색은 0xRRGGBB다.
typedef struct {
	MRRect frame;
	const char *windowTitle;
	double captionH;
	MRRect image; // 첫 장면을 채워 그릴 자리
	uint32_t backdrop;
	const char *title;
	MRRect titleRect;
	uint32_t titleColor;
	const char *badge;
	MRRect badgeRect;
	uint32_t badgeBack, badgeColor;
	MRCardButton buttons[MRCardButtonCount];
} MRCardSpec;

// macrecorderGoCardMouseDown이 돌려주는 값.
enum {
	MRCardMouseNone = 0,       // Go가 처리했다
	MRCardMouseDragWindow = 1, // 이 마우스 누름으로 창 옮기기를 시작한다
};

// 아래 함수는 모두 메인 스레드에서 부른다.

// mrCardCreate는 카드 창을 만들어, 지금 쓰는 앱의 포커스를 뺏지 않고 앞에 띄운다. thumb은 위 줄부터 놓인
// thumbW×thumbH RGBA(알파 무시)이고 NULL이면 바탕만 그린다. 카드에 필요한 크기로 줄인 그림만 간직한다. 성공하면 0을
// 돌려주고, 실패하면 만든 것을 모두 놓아준다.
int mrCardCreate(uintptr_t handle, const MRCardSpec *spec, const uint8_t *thumb, int thumbW, int thumbH);
// mrCardClose는 카드를 닫는다. 닫힌 뒤 macrecorderGoCardClosed가 한 번 불린다.
void mrCardClose(uintptr_t handle);
void mrCardInvalidate(uintptr_t handle);
// mrCardSetPinned는 고정하면 NSFloatingWindowLevel, 풀면 NSNormalWindowLevel로 둔다.
void mrCardSetPinned(uintptr_t handle, int pinned);
void mrCardSetButtonLabel(uintptr_t handle, int button, const char *label);
// mrCardStartTipTimer는 seconds 뒤에 macrecorderGoCardTipTimer를 한 번 부른다. 앞서 건 타이머는 취소한다.
void mrCardStartTipTimer(uintptr_t handle, double seconds);
void mrCardStopTipTimer(uintptr_t handle);
// mrCardShowTip은 창 안의 점 (x, y)에 툴팁의 왼쪽 위를 맞춰 띄운다.
void mrCardShowTip(uintptr_t handle, const char *text, double x, double y);
// mrCardHideTip은 handle 카드가 띄운 툴팁을 숨긴다.
void mrCardHideTip(uintptr_t handle);
// mrCardOpenFile은 path를 기본 앱으로 연다. 열지 못하면 나중에 macrecorderGoCardOpenFailed가 불린다.
void mrCardOpenFile(int clipID, const char *path);
void mrCardBeep(void);

#ifdef MACRECORDER_GUITEST
// mrCardDragCount는 카드의 창 옮기기를 창 서버에 맡긴 횟수다. 화면 테스트에서는 실제로 맡기지 않고 세기만 한다.
int mrCardDragCount(uintptr_t handle);
#endif

#endif
