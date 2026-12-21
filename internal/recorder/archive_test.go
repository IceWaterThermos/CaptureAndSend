//go:build windows

package recorder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 녹화를 마친 클립은 보관 함수가 옮긴 곳을 쓰고, 보관한 클립은 창을 닫아도 파일을 지우지 않는다.
// 옮기지 못한 클립은 임시 파일로 남아 닫을 때 지운다.
func TestKeepClipArchivesAndCloseKeepsSavedFile(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "archive")
	if err := os.MkdirAll(archive, 0o755); err != nil {
		t.Fatal(err)
	}
	newTemp := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	m := &Manager{clips: make(map[uintptr]*clipWindow)}
	m.SetClipArchiver(func(id int, tmp string) (string, error) {
		dst := filepath.Join(archive, "07.mp4")
		return dst, os.Rename(tmp, dst)
	})
	src := newTemp("clip_7.mp4")
	clip := &Clip{ID: 7, FilePath: src}
	m.keepClip(clip)
	if !clip.Saved || clip.FilePath != filepath.Join(archive, "07.mp4") {
		t.Fatalf("archived clip = %+v", clip)
	}
	discardClipFile(clip)
	if _, err := os.Stat(clip.FilePath); err != nil {
		t.Fatalf("closing a saved clip must keep its file: %v", err)
	}
	if got := (&clipWindow{clip: clip}).tooltipText(clipBtnClose); got != clipTipCloseKept {
		t.Fatalf("close tooltip for a saved clip = %q", got)
	}

	m.SetClipArchiver(func(int, string) (string, error) { return "", errors.New("disk full") })
	src = newTemp("clip_8.mp4")
	clip = &Clip{ID: 8, FilePath: src}
	m.keepClip(clip)
	if clip.Saved || clip.FilePath != src {
		t.Fatalf("clip that couldn't be moved = %+v", clip)
	}
	if got := (&clipWindow{clip: clip}).tooltipText(clipBtnClose); got != clipTipClose {
		t.Fatalf("close tooltip for a temporary clip = %q", got)
	}
	discardClipFile(clip)
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("closing a temporary clip must delete its file: %v", err)
	}

	m.SetClipArchiver(nil)
	src = newTemp("clip_9.mp4")
	clip = &Clip{ID: 9, FilePath: src}
	m.keepClip(clip)
	if clip.Saved || clip.FilePath != src {
		t.Fatalf("without an archiver the clip stays temporary: %+v", clip)
	}
}
