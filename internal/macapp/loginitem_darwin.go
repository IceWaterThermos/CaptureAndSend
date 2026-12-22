package macapp

/*
#include <stdlib.h>
#include "app_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// LoginItemState는 로그인할 때 자동 시작(로그인 항목)의 상태다. 설정 파일에 따로 저장하지 않고 늘 시스템에서
// 읽으므로, 사용자가 시스템 설정에서 바꾼 것도 반영된다.
type LoginItemState int

const (
	// LoginItemUnavailable은 앱 번들로 실행하지 않아 로그인 항목을 쓸 수 없는 상태다.
	LoginItemUnavailable LoginItemState = 0
	LoginItemOff         LoginItemState = C.kMacappLoginItemOff
	LoginItemOn          LoginItemState = C.kMacappLoginItemOn
	// LoginItemNeedsApproval은 등록되어 있지만 사용자가 시스템 설정에서 허용해야 로그인 때 실행되는 상태다.
	LoginItemNeedsApproval LoginItemState = C.kMacappLoginItemNeedsApproval
)

// LoginItem은 로그인 항목의 지금 상태를 시스템에서 읽는다. 메인 스레드에서 부른다.
func (a *App) LoginItem() LoginItemState {
	if !bool(C.macappHasBundleID()) {
		return LoginItemUnavailable
	}
	return LoginItemState(C.macappLoginItemStatus())
}

// SetLoginItem은 이 앱을 로그인 항목에 등록하거나(on) 해제한다. 등록한 뒤의 상태가 LoginItemNeedsApproval일 수
// 있으므로 부른 쪽은 LoginItem으로 확인한다. 메인 스레드에서 부른다.
func (a *App) SetLoginItem(on bool) error {
	if !bool(C.macappHasBundleID()) {
		return errors.New("open at login needs CaptureAgent to run from its app bundle")
	}
	msg := C.macappSetLoginItem(C.bool(on))
	if msg == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(msg))
	to := "on"
	if !on {
		to = "off"
	}
	return fmt.Errorf("couldn't turn %s open at login: %s", to, C.GoString(msg))
}

// OpenLoginItemsSettings는 시스템 설정의 로그인 항목 화면을 연다. 앱 번들이 아니면 아무 일도 하지 않는다.
// 메인 스레드에서 부른다.
func (a *App) OpenLoginItemsSettings() {
	if !bool(C.macappHasBundleID()) {
		return
	}
	C.macappOpenLoginItemsSettings()
}
