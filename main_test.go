//go:build windows

package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/IceWaterThermos/CaptureAndSend/internal/capstore"
)

// 캡처 제외는 오버레이와 녹화가 각각 잡고 풀며, 마지막 것이 풀릴 때만 창을 되돌린다.
func TestCaptureExclusionHoldsAreCounted(t *testing.T) {
	c := &appController{}
	if c.captureExclusionActive() {
		t.Fatal("no hold at start")
	}
	c.holdCaptureExclusion() // 오버레이
	c.holdCaptureExclusion() // 오버레이에서 넘겨받은 녹화가 아직 진행 중인 동안 연 두 번째 오버레이
	c.releaseCaptureExclusion()
	if !c.captureExclusionActive() {
		t.Fatal("one hold is still active")
	}
	c.releaseCaptureExclusion()
	if c.captureExclusionActive() {
		t.Fatal("all holds released")
	}
	// 짝이 없는 풀기는 무시한다.
	c.releaseCaptureExclusion()
	if c.captureHolds != 0 {
		t.Fatalf("captureHolds = %d after an unmatched release", c.captureHolds)
	}
}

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

// 알림 본문은 255자에서 잘린다. 설정 문제가 둘이어도 문제와 자동 삭제가 꺼졌다는 내용, 저장 위치가 들어가야 한다.
func TestSettingsErrorMessageFitsNotification(t *testing.T) {
	path := t.TempDir() + `\storage_config.json`
	if err := os.WriteFile(path, []byte(`{"folder": "D:/Data\temp", "retention_days": -1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := capstore.LoadOrCreateConfig(path, `C:\Users\someone.longname\Pictures\CaptureAgent`)
	if err == nil {
		t.Fatal("expected a settings error")
	}
	msg := settingsErrorMessage(err, s)
	if n := len(utf16.Encode([]rune(msg))); n > 255 {
		t.Fatalf("notification body is %d UTF-16 units, over 255: %q", n, msg)
	}
}
