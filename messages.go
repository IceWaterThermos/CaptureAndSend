//go:build windows || darwin

package main

import (
	"fmt"
	"strings"

	"github.com/IceWaterThermos/CaptureAndSend/internal/capstore"
)

// tooltipText는 트레이(메뉴 막대) 아이콘의 툴팁 문구를 만든다. hotkey는 단축키 표시다.
func tooltipText(openCount int, hotkey string) string {
	switch openCount {
	case 0:
		return "CaptureAgent (" + hotkey + ")"
	case 1:
		return "CaptureAgent — 1 capture open (" + hotkey + ")"
	default:
		return fmt.Sprintf("CaptureAgent — %d captures open (%s)", openCount, hotkey)
	}
}

// settingsErrorMessage는 캡처 폴더 설정 파일이 잘못되었을 때 보여 줄 알림 본문을 만든다.
// 알림 본문은 256자에서 잘리므로 중요한 내용을 앞에 둔다.
func settingsErrorMessage(err error, s capstore.Settings) string {
	msg := err.Error()
	if !strings.HasPrefix(msg, capstore.ConfigFileName) {
		msg = sentenceCase(msg) // 파일 이름으로 시작하는 문구는 이름을 그대로 둔다
	}
	if s.Retention == 0 {
		msg += "\nAutomatic deletion is off until this is fixed."
	}
	return msg + "\nSaving to " + s.Base
}

// sentenceCase는 오류 문구의 첫 글자를 대문자로 바꿔 알림 본문으로 쓸 수 있게 한다.
func sentenceCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
