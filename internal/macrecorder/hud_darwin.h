// 녹화 멈춤 막대와 녹화 영역 테두리의 Go 코드와 Objective-C 코드가 함께 쓰는 선언이다. cgo가 읽으므로 순수 C로만 쓴다.
#ifndef MACRECORDER_HUD_DARWIN_H
#define MACRECORDER_HUD_DARWIN_H

#include <stdint.h>

#include "common_darwin.h"

// 아래 함수는 모두 메인 스레드에서 부른다. handle은 Go가 막대마다 정한 번호다.

// mrHUDCreateBar는 멈춤 막대 창을 숨긴 채로 만든다. bar는 Quartz 전역 좌표, label과 stop은 막대 왼쪽 위 기준이다.
// lineH는 막대 위아래 빨간 줄의 두께다. 성공하면 1을 돌려준다.
int mrHUDCreateBar(uintptr_t handle, MRRect bar, MRRect label, MRRect stop, double lineH);
// mrHUDCreateFrame은 테두리 창을 숨긴 채로 만든다. outer에서 inner를 뺀 부분만 빨갛게 칠한다. window는 outer를 포함하는
// 창의 자리다. 모두 Quartz 전역 좌표다. 성공하면 1을 돌려준다.
int mrHUDCreateFrame(uintptr_t handle, MRRect window, MRRect outer, MRRect inner);
// mrHUDShow는 만들어 둔 창을 띄우고 시간 표시를 다시 그리는 타이머를 시작한다. 다른 앱의 포커스는 그대로 둔다.
void mrHUDShow(uintptr_t handle);
// mrHUDRefresh는 시간 표시를 다시 그리게 한다.
void mrHUDRefresh(uintptr_t handle);
// mrHUDClose는 타이머를 멈추고 두 창을 닫는다. 일부만 만들었거나 이미 닫았어도 부를 수 있다.
void mrHUDClose(uintptr_t handle);

#ifdef MACRECORDER_GUITEST
// 화면 테스트용이다. mrHUDFailFrame이 0이 아니면 mrHUDCreateFrame이 실패한다. mrHUDDragCount는 막대 끌기를 시작한
// 횟수다. 창 서버가 맡는 실제 끌기는 진짜 마우스가 있어야 하므로 테스트에서는 횟수만 센다.
extern int mrHUDFailFrame;
extern int mrHUDDragCount;
#endif

#endif
