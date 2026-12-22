//go:build windows

package capstore

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// 다른 프로그램이 PNG를 잡고 있어 덮어쓰지 못하면 다시 시도해, 놓아준 뒤에 마지막 내용을 쓴다.
func TestLockedImageIsRetried(t *testing.T) {
	s := newTestStore(t)
	s.retryDelay = 50 * time.Millisecond
	var reports atomic.Int32
	s.SetOnError(func(error) { reports.Add(1) })

	s.SaveImage(1, constExport("v1", nil), 0)
	waitIdle(t, s, 2*time.Second)
	path := filepath.Join(s.Base(), "20261218_141530", "01.png")
	f, err := os.Open(path) // FILE_SHARE_DELETE 없이 열려 있어 덮어쓰는 이름 바꾸기가 실패한다
	if err != nil {
		t.Fatal(err)
	}
	s.SaveImage(1, constExport("v2", nil), 0)
	// 그 자리 재시도(약 0.6초)가 끝나 다시 예약될 만큼 잡고 있다가 놓는다.
	time.Sleep(900 * time.Millisecond)
	f.Close()
	waitIdle(t, s, 10*time.Second)
	if got := readFile(t, path); got != "v2" {
		t.Fatalf("file after the lock was released = %q, want v2", got)
	}
	if left := listDir(t, filepath.Dir(path)); len(left) != 1 {
		t.Fatalf("temporary files left behind: %v", left)
	}
	if reports.Load() != 0 {
		t.Fatalf("a save that succeeded on retry must not be reported, reports=%d", reports.Load())
	}
}

func TestDefaultBaseParentIsAFolder(t *testing.T) {
	base := DefaultBase()
	if st, err := os.Stat(filepath.Dir(base)); err != nil || !st.IsDir() {
		t.Fatalf("pictures folder %q is not a folder: %v", filepath.Dir(base), err)
	}
}
