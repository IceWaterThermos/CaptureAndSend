// macrecorder의 Go 코드와 Objective-C 코드가 함께 쓰는 좌표와 화면 정보다. cgo가 읽으므로 순수 C로만 쓴다.
#ifndef MACRECORDER_COMMON_DARWIN_H
#define MACRECORDER_COMMON_DARWIN_H

#include <stdint.h>

// MRRect는 왼쪽 위가 원점이고 y가 아래로 커지는 사각형이다(포인트). 창과 녹화 영역은 Quartz 전역 좌표(주 화면 왼쪽
// 위 원점), 창 안의 요소는 창 왼쪽 위 기준이다.
typedef struct {
	double x, y, w, h;
} MRRect;

// 아래 함수는 메인 스레드에서 부른다.

// mrVisibleFrame은 r과 가장 많이 겹치는 화면에서 메뉴 막대와 Dock을 뺀 영역을 돌려준다. 겹치는 화면이 없으면 주 화면을
// 쓴다.
MRRect mrVisibleFrame(MRRect r);
// mrPointOnScreen은 점 (x, y)가 어느 화면 위에 있으면 1을 돌려준다.
int mrPointOnScreen(double x, double y);

#endif
