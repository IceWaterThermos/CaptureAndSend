// macrecorder의 녹화 엔진(engine_darwin.m)과 Go 쪽(engine_darwin.go)이 함께 쓰는 선언이다. cgo가 읽으므로 순수 C로만
// 쓴다.
#ifndef MACRECORDER_ENGINE_DARWIN_H
#define MACRECORDER_ENGINE_DARWIN_H

#include <stdint.h>

#include "common_darwin.h"

// MRRecConfig는 녹화 한 번의 설정이다.
typedef struct {
	uint32_t displayID;
	MRRect source;     // 녹화 영역. 그 화면의 왼쪽 위가 원점이다(포인트)
	int width, height; // 영상의 픽셀 크기. 둘 다 짝수다
	int fps;
	int maxFrames; // 이만큼 쓰면 녹화를 끝낸다
	int bitrate;   // 평균 비트레이트(bit/s)
} MRRecConfig;

// 녹화가 끝난 까닭이다.
enum {
	MRRecSaved = 0,     // 파일을 다 썼다
	MRRecCancelled = 1, // 취소해서 파일을 버렸다
	MRRecFailed = 2,    // 오류가 나서 파일을 버렸다
};

// MRRecResult는 녹화 한 번의 결과다. thumb과 error는 콜백이 끝나면 없어지므로 복사해 둔다.
typedef struct {
	int status;
	int frames;           // 영상의 길이(1/fps초 단위)
	double startedAt;     // 첫 장면을 쓴 시각(1970년부터 센 초)
	const uint8_t *thumb; // 첫 장면. 위 줄부터 놓인 width×height RGBA(알파 255). 없으면 NULL이다
	// error는 MRRecFailed이면 실패한 까닭, MRRecSaved이면 macOS가 화면 전달을 일찍 끊은 까닭이다. 없으면 NULL이다.
	const char *error;
} MRRecResult;

// 두 함수는 메인 스레드에서 부른다. 녹화는 한 번에 하나만 한다.

// mrRecStart는 path에 MP4를 쓰는 녹화를 시작한다. 결과는 모두 콜백으로 알린다.
//   macrecorderGoRecStarted(handle)          첫 장면을 쓴 뒤 메인 스레드에서 한 번. 첫 장면이 없으면 부르지 않는다
//   macrecorderGoRecFinished(handle, result) 파일을 닫은 뒤 녹화 큐(백그라운드)에서 한 번
//   macrecorderGoRecDone(handle)             GoRecFinished가 돌아온 뒤 메인 스레드에서 한 번
void mrRecStart(uint64_t handle, const MRRecConfig *config, const char *path);
// mrRecStop은 녹화를 끝낸다. cancel이 0이면 그때까지 찍은 것을 저장하고, 아니면 버린다. 이미 끝나는 중이면 아무 일도
// 하지 않는다.
void mrRecStop(uint64_t handle, int cancel);

#ifdef MACRECORDER_GUITEST
// 화면 테스트(빌드 태그 guitest)에서만 있다. 화면 기록 권한 없이 녹화를 시험하도록, 화면 대신 테스트가 정한 장면을 녹화
// 엔진에 넣는다. 메인 스레드에서 부르고, 다음 mrRecStart부터 쓰인다.

// mrRecTestReset은 장면과 오류를 지우고 시간 제한을 되돌린다. 장면이 없으면 첫 장면이 오지 않는 화면을 흉내 낸다.
void mrRecTestReset(void);
// mrRecTestAddFrame은 녹화를 시작한 지 atMs 뒤에 화면이 rgba(위 줄부터, width×height)로 바뀌게 한다.
void mrRecTestAddFrame(const uint8_t *rgba, int width, int height, int atMs);
// mrRecTestFailAt은 atMs 뒤에 macOS가 화면 전달을 끊게 한다. userStopped이면 사용자가 메뉴 막대에서 멈춘 경우다.
void mrRecTestFailAt(int atMs, int userStopped);
// mrRecTestBreakWriter는 mrRecTestFailAt이 화면 전달을 끊기 직전에 파일 쓰기도 깨뜨린다.
void mrRecTestBreakWriter(void);
// mrRecTestUseOwnWindows는 넣은 장면 대신 ScreenCaptureKit으로 이 앱의 창만 찍게 한다. macOS 14.4부터는 화면 기록 권한
// 없이도 자기 창을 찍을 수 있어, 실제 화면 받기를 시험할 수 있다.
void mrRecTestUseOwnWindows(void);
// mrRecTestSetTimeout은 첫 장면을 기다리는 시간을 바꾼다.
void mrRecTestSetTimeout(double seconds);
#endif

#endif
