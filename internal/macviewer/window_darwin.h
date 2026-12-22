// macviewer 패키지의 Go 코드와 Objective-C 코드가 함께 쓰는 선언이다.
// 창마다 Go가 정한 정수 핸들을 쓰며, Go 함수 값이나 Go 포인터는 넘기지 않는다.
#ifndef MACVIEWER_WINDOW_DARWIN_H
#define MACVIEWER_WINDOW_DARWIN_H

#include <stdint.h>

// MVRect는 왼쪽 위가 원점이고 y가 아래로 커지는 사각형이다(포인트).
// 창 틀은 Quartz 전역 좌표(주 화면 왼쪽 위 원점), 창 안의 요소는 창 왼쪽 위 기준이다.
typedef struct {
	double x, y, w, h;
} MVRect;

// MVPaint는 drawRect:가 Go에게서 받는 그리기 정보다. 색은 0xRRGGBB다.
typedef struct {
	double headerH;     // 캡션 막대와 도구 막대를 더한 높이
	double border;      // 왼쪽·오른쪽·아래 테두리 두께
	MVRect image;       // 그림을 그릴 사각형
	int smooth;         // 1이면 고품질 보간, 0이면 보간 없이 그린다
	uint32_t backdrop;  // 그림 밖 바탕색
	uint32_t borderColor;
	uint32_t titleColor;
	MVRect titleRect;   // 제목을 그릴 자리. title이 NULL이면 쓰지 않는다
	char *title;        // UTF-8 제목. Go가 malloc으로 만들고 Objective-C가 free한다
	// notes는 그림 위에 겹칠 주석 그림(notesW×notesH 픽셀, 위 줄부터, 미리 곱한 알파)이고 notesRect에 그린다. 주석이
	// 없으면 NULL이다. Go가 malloc으로 만들고 Objective-C가 free한다.
	uint8_t *notes;
	int notesW, notesH;
	MVRect notesRect;
} MVPaint;

// 크기 조절 방향과 커서 종류. Go의 edge* 상수와 같은 값이다. 0은 화살표 커서다.
enum {
	MVEdgeNone = 0,
	MVEdgeLeft = 1,
	MVEdgeRight = 2,
	MVEdgeTop = 3,
	MVEdgeTopLeft = 4,
	MVEdgeTopRight = 5,
	MVEdgeBottom = 6,
	MVEdgeBottomLeft = 7,
	MVEdgeBottomRight = 8,
};

// macviewerGoMouseDown이 돌려주는 값.
enum {
	MVMouseNone = 0,       // Go가 처리했다
	MVMouseDragWindow = 1, // 이 마우스 누름으로 창 옮기기를 시작한다
};

// macviewerGoKey에 넘기는 명령.
enum {
	MVKeyNone = 0,
	MVKeyCopy,  // ⌘C
	MVKeyClose, // ⌘W
	MVKeyUndo,  // ⌘Z
	MVKeyRedo,  // ⇧⌘Z, ⌘Y
	// 아래는 누르고 있어도 한 번만 처리하는 명령이다.
	MVKeyRect,    // R, 1
	MVKeyEllipse, // O, E, 2
	MVKeyArrow,   // A, 3
	MVKeyEscape,  // Esc
};

// 아래 함수는 모두 메인 스레드에서 부른다.

// mvCreateWindow는 캡처 창을 만들어 앞으로 띄우고 키 창으로 만든다. rgba는 위 줄부터 놓인 sRGB RGBA
// 픽셀이고 복사해 둔다. 성공하면 0을 돌려준다.
int mvCreateWindow(uintptr_t handle, const uint8_t *rgba, int pixW, int pixH, MVRect frame);
// mvCloseWindow는 창을 닫는다. 닫히면 macviewerGoClosed가 불린다.
void mvCloseWindow(uintptr_t handle);
// mvInvalidate는 창을 다시 그리게 한다.
void mvInvalidate(uintptr_t handle);
// mvGetFrame은 창 틀을 Quartz 전역 좌표로 돌려준다. 창이 없으면 모두 0이다.
MVRect mvGetFrame(uintptr_t handle);
// mvSetFrame은 창 틀을 Quartz 전역 좌표로 정한다.
void mvSetFrame(uintptr_t handle, MVRect frame);
// mvVisibleFrameForRect는 r과 가장 많이 겹치는 화면의 visibleFrame을 Quartz 전역 좌표로 돌려준다.
MVRect mvVisibleFrameForRect(MVRect r);
// mvSetPinned는 고정하면 NSFloatingWindowLevel, 풀면 NSNormalWindowLevel로 둔다.
void mvSetPinned(uintptr_t handle, int pinned);
// mvCopyImage는 rgba(위 줄부터 놓인 sRGB RGBA 픽셀)를 PNG와 TIFF로 클립보드에 넣는다. ptW, ptH는 그림의 원래 포인트
// 크기로, 레티나 캡처를 문서에 붙여도 화면에서 본 크기로 들어가도록 해상도 정보에 쓴다. 성공하면 1을 돌려준다.
int mvCopyImage(const uint8_t *rgba, int pixW, int pixH, double ptW, double ptH);
// mvStartTimer는 seconds 뒤에 macviewerGoTimer(handle, timerID)를 한 번 부른다. 같은 번호의 타이머는 바꾼다.
void mvStartTimer(uintptr_t handle, int timerID, double seconds);
void mvStopTimer(uintptr_t handle, int timerID);
// mvShowTooltip은 창 안의 점 (x, y)(창 왼쪽 위 기준 포인트)에 툴팁의 왼쪽 위를 맞춰 띄운다.
void mvShowTooltip(uintptr_t handle, const char *text, double x, double y);
// mvHideTooltip은 handle 창이 띄운 툴팁을 숨긴다.
void mvHideTooltip(uintptr_t handle);
// mvSetCursor는 MVEdge* 값에 맞는 크기 조절 커서를, 0이면 화살표 커서를 쓴다.
void mvSetCursor(int kind);
// mvSetDrawCursor는 cursor(NSCursor *)를 쓴다. 0이면 시스템 십자 커서를 쓴다.
void mvSetDrawCursor(uintptr_t cursor);
// mvOpenMenu는 캡처 창의 ⋮ 메뉴를 frame(Quartz 전역 좌표)에 연다. 메뉴는 키 창이 되지 않으며, 그림과 마우스 처리는
// Go가 맡는다. 성공하면 1을 돌려준다.
int mvOpenMenu(uintptr_t handle, MVRect frame);
void mvCloseMenu(uintptr_t handle);
void mvInvalidateMenu(uintptr_t handle);

#endif
