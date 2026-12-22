//go:build darwin && guitest

#ifndef MACGUITEST_GUITEST_DARWIN_H
#define MACGUITEST_GUITEST_DARWIN_H

#include <stdint.h>

// MGTWindow는 앱 창 하나의 상태다. 좌표는 Cocoa 전역 좌표(주 화면 왼쪽 아래가 원점, 포인트)다.
typedef struct {
	int number;
	double x, y, w, h;
	int level;
	int visible;
	int key;
	char cls[64];
} MGTWindow;

// MGTScreen은 화면 하나다. 좌표는 Cocoa 전역 좌표다.
typedef struct {
	double x, y, w, h;
	double vx, vy, vw, vh;
	double scale;
} MGTScreen;

// MGTTestPasteboard는 화면 테스트가 클립보드 대신 쓰는 이름 붙인 클립보드다. internal/macviewer의
// MVPasteboard(guitest 빌드)와 같은 이름이어야 한다.
#define MGTTestPasteboard "com.icewaterthermos.captureagent.guitest"

void mgtInitApp(void);
void mgtRunApp(void);
void mgtStopApp(void);
void mgtRunOnMain(uintptr_t h);

int mgtWindows(MGTWindow *out, int max);
int mgtScreens(MGTScreen *out, int max);
int mgtMouse(int num, int kind, double x, double y, int clicks, int mods);
int mgtKey(int num, int keyCode, const char *chars, int mods, int repeat);
int mgtSnapshot(int num, int useLayer, uint8_t **outPix, int *outW, int *outH);
void mgtClearPasteboard(void);
int mgtPasteboardPNG(uint8_t **out, int *outLen);
void mgtReleasePasteboard(void);
int mgtAppIsActive(void);

#endif
