//go:build darwin && guitest

package macapp

/*
#include <stdlib.h>
#include "app_darwin.h"
*/
import "C"

import (
	"time"
	"unsafe"
)

// 이 파일은 화면 테스트(빌드 태그 guitest)가 메뉴 막대 아이콘과 메뉴를 들여다보고, 사람이 하는 일을 앱 안에서
// 대신하는 연결점이다. 이름이 GT로 시작하는 것은 main 패키지의 화면 테스트도 쓴다.

// statusInfo는 메뉴 막대 아이콘의 지금 모습이다.
type statusInfo struct {
	Visible, HasMenu, HasImage, IsTemplate, HasWindow bool
	IconW, IconH                                      float64 // 포인트
	PixelsW, PixelsH                                  int     // 이미지 원본 픽셀
	WinX, WinY, WinW, WinH                            float64 // 아이콘 창의 전역 사각형(Cocoa 좌표)
	Tooltip                                           string
}

// gtStatusItem은 메뉴 막대 아이콘을 읽는다. 아이콘이 없으면 ok가 false다. 메인 스레드에서 부른다.
func gtStatusItem() (info statusInfo, ok bool) {
	var s C.MacappGTStatus
	if !bool(C.macappGTStatusItem(&s)) {
		return statusInfo{}, false
	}
	return statusInfo{
		Visible: bool(s.visible), HasMenu: bool(s.hasMenu), HasImage: bool(s.hasImage),
		IsTemplate: bool(s.isTemplate), HasWindow: bool(s.hasWindow),
		IconW: float64(s.iconW), IconH: float64(s.iconH),
		PixelsW: int(s.pixelsW), PixelsH: int(s.pixelsH),
		WinX: float64(s.winX), WinY: float64(s.winY), WinW: float64(s.winW), WinH: float64(s.winH),
		Tooltip: C.GoString(&s.tooltip[0]),
	}, true
}

// gtMenuItem은 화면에 놓인 메뉴 항목 하나다.
type gtMenuItem struct {
	Separator, Enabled, Checked, HasAction, TargetIsController bool
	Tag                                                        int
	Mods                                                       uint
	Title, Key                                                 string
}

// gtOpenMenu는 메뉴를 실제로 열었다가 d 뒤에 닫는다. 메인 스레드에서 부른다.
func gtOpenMenu(d time.Duration) int { return int(C.macappGTOpenMenu(C.double(d.Seconds()))) }

// gtMenuItems는 메뉴 항목을 위에서부터 읽는다. 메인 스레드에서 부른다.
func gtMenuItems() []gtMenuItem {
	var buf [64]C.MacappGTItem
	n := int(C.macappGTMenuItems(&buf[0], C.int(len(buf))))
	if n < 0 {
		return nil
	}
	out := make([]gtMenuItem, 0, n)
	for _, it := range buf[:n] {
		out = append(out, gtMenuItem{
			Separator: bool(it.separator), Enabled: bool(it.enabled), Checked: bool(it.checked),
			HasAction:          bool(it.hasAction),
			TargetIsController: bool(it.targetIsController),
			Tag:                int(it.tag), Mods: uint(it.mods),
			Title: C.GoString(&it.title[0]), Key: C.GoString(&it.key[0]),
		})
	}
	return out
}

// gtPerform은 메뉴의 index번째 항목을 고른 것처럼 동작을 보낸다. 메인 스레드에서 부른다.
func gtPerform(index int) bool { return bool(C.macappGTPerform(C.int(index))) }

// gtPostHotkey는 Carbon 단축키 이벤트를 앱 이벤트 대상에 보낸다. valid가 false면 등록하지 않은 식별자로 보낸다.
// 메인 스레드에서 부른다.
func gtPostHotkey(valid bool) int32 { return int32(C.macappGTPostHotkey(C.bool(valid))) }

func gtHotkeyRegistered() bool { return bool(C.macappGTHotkeyRegistered()) }

// gtIsMainThread는 지금 코드가 메인 스레드에서 도는지 알려 준다. 어느 스레드에서나 부를 수 있다.
func gtIsMainThread() bool { return bool(C.macappGTIsMainThread()) }

// gtShouldTerminate는 시스템 종료 때 AppKit이 부르는 applicationShouldTerminate:를 부르고 답(NSTerminateNow는
// 1)을 돌려준다. 메인 스레드에서 부른다.
func gtShouldTerminate() int { return int(C.macappGTShouldTerminate()) }

// gtMenuIndex는 화면의 메뉴에서 명령 번호가 cmd인 항목을 찾는다. 메인 스레드에서 부른다.
func gtMenuIndex(cmd int) (int, gtMenuItem, bool) {
	for i, it := range gtMenuItems() {
		if !it.Separator && it.Tag == cmd {
			return i, it, true
		}
	}
	return 0, gtMenuItem{}, false
}

// GTOpenMenuItem은 메뉴를 실제로 열었다가 d 뒤에 닫고(열 때 GetMenuState로 항목을 새로 만든다), 명령 번호가
// cmd인 항목을 화면의 NSMenuItem에서 읽는다. 메인 스레드에서 부른다.
func GTOpenMenuItem(cmd int, d time.Duration) (MenuItem, bool) {
	if gtOpenMenu(d) < 0 {
		return MenuItem{}, false
	}
	_, it, ok := gtMenuIndex(cmd)
	return MenuItem{Title: it.Title, Cmd: it.Tag, Enabled: it.Enabled, Checked: it.Checked}, ok
}

// GTChooseMenuItem은 화면의 메뉴에서 명령 번호가 cmd인 항목을 고른 것처럼 동작을 보낸다. 항목이 없거나 누를 수
// 없으면 false다. OnMenuCommand는 다음 실행 루프 차례에 불린다. 메인 스레드에서 부른다.
func GTChooseMenuItem(cmd int) bool {
	i, it, ok := gtMenuIndex(cmd)
	return ok && it.Enabled && gtPerform(i)
}

// GTLoginItem은 화면 테스트 빌드가 실제 로그인 항목 대신 쓰는 가짜의 설정이다.
type GTLoginItem struct {
	State LoginItemState // 지금 상태
	// After는 다음 등록·해제 뒤의 상태다. 0이면 성공했을 때는 켜짐·꺼짐이 되고 실패했을 때는 그대로다.
	After LoginItemState
	Err   string // 비어 있지 않으면 등록·해제가 이 설명으로 실패한다.
}

// GTLoginCalls는 가짜 로그인 항목이 불린 횟수다.
type GTLoginCalls struct{ Register, Unregister, OpenSettings int }

// GTSetLoginItem은 가짜 로그인 항목을 f로 바꾸고 호출 횟수를 0으로 되돌린다. 메인 스레드에서 부른다.
func GTSetLoginItem(f GTLoginItem) {
	msg := C.CString(f.Err)
	defer C.free(unsafe.Pointer(msg))
	C.macappGTSetLoginItem(C.int(f.State), C.int(f.After), msg)
}

// GTLoginItemCalls는 GTSetLoginItem 뒤로 등록, 해제, 시스템 설정 열기를 부른 횟수다. 메인 스레드에서 부른다.
func GTLoginItemCalls() GTLoginCalls {
	var r, u, s C.int
	C.macappGTLoginItemCalls(&r, &u, &s)
	return GTLoginCalls{Register: int(r), Unregister: int(u), OpenSettings: int(s)}
}
