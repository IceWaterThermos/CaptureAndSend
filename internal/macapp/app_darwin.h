#ifndef MACAPP_APP_DARWIN_H
#define MACAPP_APP_DARWIN_H

#include <stdbool.h>
#include <stdint.h>

// 아래 함수는 따로 적지 않았으면 메인 스레드에서 부른다.

// macappInit은 NSApplication을 준비하고 활성화 정책을 accessory로 둔다. 메인 스레드가 아니면 false다.
bool macappInit(void);
// macappCreateStatusItem은 PNG 이미지로 메뉴 막대 아이콘과 메뉴를 만든다. 이미지를 읽지 못하면 false다.
bool macappCreateStatusItem(const void *png, int pngLen);
// macappRegisterHotkey는 Carbon 전역 단축키 ⌘⇧A를 등록한다. 실패하면 OSStatus를 돌려주고
// failedStep에 실패한 단계(1: InstallEventHandler, 2: RegisterEventHotKey)를 적는다.
int32_t macappRegisterHotkey(int *failedStep);
// macappRunLoop는 [NSApp run]을 돌린다. macappStop이 불리면 돌아온다.
void macappRunLoop(void);
// macappStop은 실행 루프를 멈춘다. 어느 스레드에서나 부를 수 있다.
void macappStop(void);
// macappShutdown은 단축키와 메뉴 막대 아이콘을 거둔다.
void macappShutdown(void);

// macappMenuClear는 메뉴의 항목을 모두 지운다.
void macappMenuClear(void);
// macappMenuAddItem은 메뉴 끝에 항목 하나를 붙인다.
void macappMenuAddItem(const char *title, int cmd, bool enabled, bool checked, bool separator,
                       const char *keyEquivalent, bool shift);

// macappDispatch는 핸들 h의 Go 함수를 메인 스레드에서 비동기로 실행한다. 어느 스레드에서나 부를 수 있다.
void macappDispatch(uintptr_t h);
// macappSetTooltip은 메뉴 막대 아이콘의 툴팁을 바꾼다. 어느 스레드에서나 부를 수 있다.
void macappSetTooltip(const char *text);

// macappHasBundleID는 앱 번들로 실행 중인지(번들 ID가 있는지) 알려 준다.
bool macappHasBundleID(void);
// macappNotify는 알림 센터에 알림을 올린다. 처음 부를 때 알림 권한을 요청한다.
void macappNotify(const char *title, const char *body);

// 로그인 항목의 상태다. Go의 LoginItemState가 이 값을 그대로 쓴다. 앱 번들이 아닐 때의 값(0)은 Go 쪽이 정한다.
enum {
	kMacappLoginItemOff = 1,
	kMacappLoginItemOn = 2,
	kMacappLoginItemNeedsApproval = 3,
};

// 아래 세 함수는 앱 번들로 실행 중일 때만 부른다. guitest 빌드에서는 실제 로그인 항목 대신 가짜를 쓴다.

// macappLoginItemStatus는 이 앱의 로그인 항목 상태(kMacappLoginItem...)를 읽는다.
int macappLoginItemStatus(void);
// macappSetLoginItem은 로그인 항목을 등록하거나 해제한다. 성공하면 NULL이고, 실패하면 오류 설명을 돌려주며
// 부른 쪽이 free한다.
char *macappSetLoginItem(bool on);
// macappOpenLoginItemsSettings는 시스템 설정의 로그인 항목 화면을 연다.
void macappOpenLoginItemsSettings(void);

#ifdef MACAPP_GUITEST
// 화면 테스트(빌드 태그 guitest)에서만 있다. 실행 루프가 도는 동안에는 메인 스레드에서 부른다. 실행 루프가
// 멈춘 뒤에는 메인 스레드가 AppKit을 쓰지 않으므로 테스트 고루틴에서 읽기 함수(macappGTStatusItem,
// macappGTHotkeyRegistered)를 부를 수 있다. macappGTIsMainThread는 어디서나 부른다. guitest 빌드의
// macappNotify는 알림 센터를 쓰지 않는다.

// MacappGTStatus는 메뉴 막대 아이콘의 지금 모습이다.
typedef struct {
	bool visible, hasMenu, hasImage, isTemplate, hasWindow;
	double iconW, iconH;
	int pixelsW, pixelsH;
	double winX, winY, winW, winH;
	char tooltip[256];
} MacappGTStatus;

// MacappGTItem은 메뉴 항목 하나다.
typedef struct {
	bool separator, enabled, checked, hasAction, targetIsController;
	int tag;
	unsigned long mods;
	char title[256];
	char key[16];
} MacappGTItem;

bool macappGTIsMainThread(void);
// macappGTStatusItem은 메뉴 막대 아이콘을 읽는다. 아이콘이 없으면 false다.
bool macappGTStatusItem(MacappGTStatus *out);
// macappGTOpenMenu는 메뉴 막대 아이콘 단추를 눌러 메뉴를 열고, seconds초 뒤에 닫힐 때까지 기다린 뒤 항목 수를 돌려준다.
// 아이콘이 없으면 -1이다.
int macappGTOpenMenu(double seconds);
// macappGTMenuItems는 메뉴 항목을 위에서부터 cap개까지 읽고 읽은 수를 돌려준다. 메뉴가 없으면 -1이다.
int macappGTMenuItems(MacappGTItem *out, int cap);
// macappGTPerform은 메뉴의 index번째 항목을 고른 것처럼 동작을 보낸다.
bool macappGTPerform(int index);
// macappGTPostHotkey는 Carbon 단축키 이벤트를 앱 이벤트 대상에 보내고 OSStatus를 돌려준다. valid가 false면
// 등록하지 않은 단축키 식별자로 보낸다.
int32_t macappGTPostHotkey(bool valid);
bool macappGTHotkeyRegistered(void);
// macappGTShouldTerminate는 시스템이 앱을 끝내려 할 때 부르는 applicationShouldTerminate:를 부르고 답을 돌려준다.
int macappGTShouldTerminate(void);
// macappGTSetLoginItem은 가짜 로그인 항목의 지금 상태를 정하고 호출 횟수를 0으로 되돌린다. after가 0이 아니면
// 다음 등록·해제 뒤의 상태가 after이고, error가 비어 있지 않으면 등록·해제가 이 설명으로 실패한다.
void macappGTSetLoginItem(int status, int after, const char *error);
// macappGTLoginItemCalls는 등록, 해제, 시스템 설정 열기를 부른 횟수를 알려 준다.
void macappGTLoginItemCalls(int *registers, int *unregisters, int *settingsOpens);
#endif

#endif
