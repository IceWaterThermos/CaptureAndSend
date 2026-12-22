//go:build windows

package main

import (
	"os"
	"testing"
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
