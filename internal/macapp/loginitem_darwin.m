#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>

#include <stdio.h>
#include <string.h>

#include "app_darwin.h"

// 앱 번들이 아닐 때 이 함수들을 부르지 않는 것은 Go 쪽(loginitem_darwin.go)이 맡는다.

#ifndef MACAPP_GUITEST

int macappLoginItemStatus(void) {
	@autoreleasepool {
		switch (SMAppService.mainAppService.status) {
		case SMAppServiceStatusEnabled:
			return kMacappLoginItemOn;
		case SMAppServiceStatusRequiresApproval:
			return kMacappLoginItemNeedsApproval;
		case SMAppServiceStatusNotRegistered:
		case SMAppServiceStatusNotFound: // 한 번도 등록하지 않은 앱은 NotFound일 수 있다.
			break;
		}
		return kMacappLoginItemOff;
	}
}

char *macappSetLoginItem(bool on) {
	@autoreleasepool {
		SMAppService *service = SMAppService.mainAppService;
		NSError *error = nil;
		BOOL ok = on ? [service registerAndReturnError:&error] : [service unregisterAndReturnError:&error];
		if (ok) {
			return NULL;
		}
		return strdup(error.localizedDescription.UTF8String ?: "unknown error");
	}
}

void macappOpenLoginItemsSettings(void) {
	@autoreleasepool {
		[SMAppService openSystemSettingsLoginItems];
	}
}

#else

// 화면 테스트(빌드 태그 guitest)는 실제 로그인 항목을 등록·해제하지 않고 시스템 설정도 열지 않는다. 대신
// 아래 메모리 안의 가짜를 쓰며, SMAppService를 부르는 코드는 이 빌드에 들어가지 않는다.

static int gFakeStatus = kMacappLoginItemOff;
static int gFakeAfter; // 0이면 성공은 켜짐·꺼짐, 실패는 그대로다.
static char gFakeError[256];
static int gFakeRegisters, gFakeUnregisters, gFakeSettingsOpens;

int macappLoginItemStatus(void) {
	return gFakeStatus;
}

char *macappSetLoginItem(bool on) {
	if (on) {
		gFakeRegisters++;
	} else {
		gFakeUnregisters++;
	}
	bool failed = gFakeError[0] != '\0';
	if (gFakeAfter != 0) {
		gFakeStatus = gFakeAfter;
	} else if (!failed) {
		gFakeStatus = on ? kMacappLoginItemOn : kMacappLoginItemOff;
	}
	return failed ? strdup(gFakeError) : NULL;
}

void macappOpenLoginItemsSettings(void) {
	gFakeSettingsOpens++;
}

void macappGTSetLoginItem(int status, int after, const char *error) {
	gFakeStatus = status;
	gFakeAfter = after;
	strlcpy(gFakeError, error, sizeof(gFakeError));
	gFakeRegisters = gFakeUnregisters = gFakeSettingsOpens = 0;
}

void macappGTLoginItemCalls(int *registers, int *unregisters, int *settingsOpens) {
	*registers = gFakeRegisters;
	*unregisters = gFakeUnregisters;
	*settingsOpens = gFakeSettingsOpens;
}

#endif
