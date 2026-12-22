//go:build windows || darwin

package main

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/IceWaterThermos/CaptureAndSend/internal/capstore"
)

// 설정 파일이 잘못되면 알림이 무엇이 잘못됐는지, 자동 삭제가 꺼졌는지, 어디에 저장하는지 알려 준다.
func TestSettingsErrorMessage(t *testing.T) {
	err := errors.New("storage_config.json: retention_days must be a whole number from 0 to 3650")
	msg := settingsErrorMessage(err, capstore.Settings{Base: `C:\Pics\CaptureAgent`})
	want := "storage_config.json: retention_days must be a whole number from 0 to 3650\n" +
		"Automatic deletion is off until this is fixed.\n" +
		`Saving to C:\Pics\CaptureAgent`
	if msg != want {
		t.Fatalf("message = %q", msg)
	}
	msg = settingsErrorMessage(errors.New("couldn't create storage_config.json: denied"), capstore.Settings{Base: `C:\P`, Retention: time.Hour})
	if strings.Contains(msg, "deletion is off") || !strings.HasPrefix(msg, "Couldn't create") {
		t.Fatalf("cleanup is still on, so the message must not say it is off (and starts with a capital): %q", msg)
	}
}

// 설정 파일을 연 뒤의 알림 본문도 255자 안에 들어가야 한다.
func TestSettingsOpenedMessageFitsNotification(t *testing.T) {
	if n := len(utf16.Encode([]rune(settingsOpenedMessage))); n > 255 {
		t.Fatalf("notification body is %d UTF-16 units, over 255", n)
	}
}

// 툴팁은 열린 캡처 수에 맞는 단수·복수 문구와 단축키를 보여 준다.
func TestTooltipText(t *testing.T) {
	cases := []struct {
		count int
		want  string
	}{
		{0, "CaptureAgent (⌘⇧A)"},
		{1, "CaptureAgent — 1 capture open (⌘⇧A)"},
		{12, "CaptureAgent — 12 captures open (⌘⇧A)"},
	}
	for _, c := range cases {
		if got := tooltipText(c.count, "⌘⇧A"); got != c.want {
			t.Errorf("tooltipText(%d) = %q, want %q", c.count, got, c.want)
		}
	}
}
