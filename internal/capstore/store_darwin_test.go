//go:build darwin

package capstore

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// 맥은 다른 프로그램이 파일을 잡고 있어도 이름을 바꿀 수 있으므로 어떤 오류도 일시적인 잠금으로 보지 않는다.
func TestIsTransientIsAlwaysFalse(t *testing.T) {
	for _, err := range []error{syscall.Errno(5), syscall.Errno(32), syscall.Errno(33), syscall.EACCES, syscall.EBUSY, errors.New("x")} {
		if isTransient(err) {
			t.Fatalf("isTransient(%v) = true", err)
		}
	}
}

func TestDefaultBaseIsUnderHomePictures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, want := DefaultBase(), filepath.Join(home, "Pictures", "CaptureAgent"); got != want {
		t.Fatalf("DefaultBase = %q, want %q", got, want)
	}
}

// Finder로 연 리프레쉬 폴더에는 .DS_Store가 생기고, 다른 형식의 디스크에는 ._01.png 같은 짝 파일이 생긴다.
// 이 파일 때문에 오래된 폴더가 남지 않아야 한다. 사용자 파일과 그 짝 파일은 남긴다.
func TestCleanupRemovesFinderMetadata(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "CaptureAgent"))
	now := time.Now()
	s.now = func() time.Time { return now }
	old := now.Add(-30 * 24 * time.Hour)
	base := s.Base()

	finderDir := filepath.Join(base, "20200101_000000")
	setOld(t, old, makeFolder(t, finderDir, "01.png", ".DS_Store", "._01.png")...)
	setOld(t, old, finderDir)

	userDir := filepath.Join(base, "20200102_000000")
	setOld(t, old, makeFolder(t, userDir, "01.png", ".DS_Store", "notes.txt", "._notes.txt")...)
	setOld(t, old, userDir)

	if n := s.Cleanup(days(DefaultRetentionDays)); n != 1 {
		t.Fatalf("Cleanup removed %d folders, want 1", n)
	}
	if _, err := os.Stat(finderDir); !os.IsNotExist(err) {
		t.Fatalf("folder with only Finder metadata left must be removed: %v", err)
	}
	got := listDir(t, userDir)
	if len(got) != 2 || got[0] != "._notes.txt" || got[1] != "notes.txt" {
		t.Fatalf("folder with a user file = %v, want the user file and its ._ file", got)
	}
}

func TestIsFolderMetadata(t *testing.T) {
	for name, want := range map[string]bool{
		".DS_Store":    true,
		"._01.png":     true,
		"._12.mp4.tmp": true,
		"._notes.txt":  false,
		"01.png":       false,
		".DS_Store2":   false,
		"._":           false,
	} {
		if got := isFolderMetadata(name); got != want {
			t.Errorf("isFolderMetadata(%q) = %v, want %v", name, got, want)
		}
	}
}
