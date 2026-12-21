package capstore

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
	"time"
)

var testStart = time.Date(2026, 12, 18, 14, 15, 30, 0, time.Local)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s := New(filepath.Join(t.TempDir(), "CaptureAgent"))
	s.now = func() time.Time { return testStart }
	return s
}

func constExport(data string, calls *atomic.Int32) func() ([]byte, error) {
	return func() ([]byte, error) {
		if calls != nil {
			calls.Add(1)
		}
		return []byte(data), nil
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// waitIdle은 예약과 쓰기가 모두 끝날 때까지 기다린다. 쓰는 도중의 파일을 읽지 않게 한다.
func waitIdle(t *testing.T, s *Store, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		idle := len(s.pending) == 0 && s.inflight == 0
		s.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("saves did not finish within %v", timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestItemFileNamesMatchCleanupPattern(t *testing.T) {
	cases := map[string]string{
		ItemFileName(1, "png"):   "01.png",
		ItemFileName(12, "mp4"):  "12.mp4",
		ItemFileName(100, "png"): "100.png",
	}
	for got, want := range cases {
		if got != want {
			t.Fatalf("ItemFileName = %q, want %q", got, want)
		}
		if !itemFileRe.MatchString(got) || !itemFileRe.MatchString(got+".tmp") {
			t.Fatalf("cleanup pattern must match %q and its .tmp", got)
		}
	}
	for _, name := range []string{"notes.txt", "01.jpg", "capture.png", "1.png"} {
		if itemFileRe.MatchString(name) {
			t.Fatalf("cleanup pattern must not match %q", name)
		}
	}
	if !sessionDirRe.MatchString("20261218_141530") || !sessionDirRe.MatchString("20261218_141530_2") ||
		sessionDirRe.MatchString("My captures") || sessionDirRe.MatchString("20261218") {
		t.Fatal("session folder pattern mismatch")
	}
}

// 리프레쉬 폴더는 첫 저장 때 만들고, 리셋 뒤에는 같은 초에 시작해도 새 폴더를 쓴다.
func TestSessionFolderPerRefresh(t *testing.T) {
	s := newTestStore(t)
	if _, err := os.Stat(s.Base()); !os.IsNotExist(err) {
		t.Fatalf("captures folder must not exist before the first save: %v", err)
	}

	s.SaveImage(1, constExport("first #1", nil), 0)
	src := filepath.Join(t.TempDir(), "clip_2.mp4")
	if err := os.WriteFile(src, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	clipPath, err := s.ImportClip(2, src)
	if err != nil {
		t.Fatalf("ImportClip: %v", err)
	}
	if !s.Flush(2 * time.Second) {
		t.Fatal("Flush timed out")
	}
	first := filepath.Join(s.Base(), "20261218_141530")
	if clipPath != filepath.Join(first, "02.mp4") {
		t.Fatalf("clip path = %s", clipPath)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("temporary clip must be moved away: %v", err)
	}
	if got := listDir(t, first); len(got) != 2 || got[0] != "01.png" || got[1] != "02.mp4" {
		t.Fatalf("first refresh folder = %v", got)
	}
	if dir, _ := s.FolderToOpen(); dir != first {
		t.Fatalf("FolderToOpen = %s, want the current refresh folder", dir)
	}

	s.NewSession()
	if dir, _ := s.FolderToOpen(); dir != s.Base() {
		t.Fatalf("FolderToOpen after reset = %s, want the captures folder", dir)
	}
	s.SaveImage(1, constExport("second #1", nil), 0)
	s.Flush(2 * time.Second)
	second := filepath.Join(s.Base(), "20261218_141530_2")
	if got := readFile(t, filepath.Join(second, "01.png")); got != "second #1" {
		t.Fatalf("second refresh #1 = %q", got)
	}
	if got := readFile(t, filepath.Join(first, "01.png")); got != "first #1" {
		t.Fatalf("first refresh #1 was overwritten: %q", got)
	}
}

// 연달아 고친 이미지는 마지막 상태만 쓰고, 늦게 끝난 이전 쓰기가 새 내용을 덮지 않는다.
func TestImageEditsCoalesceAndNeverGoBackwards(t *testing.T) {
	s := newTestStore(t)
	var aCalls, bCalls atomic.Int32
	s.SaveImage(3, constExport("A", &aCalls), time.Hour)
	s.SaveImage(3, constExport("B", &bCalls), time.Hour)
	s.Flush(2 * time.Second)
	path := filepath.Join(s.Base(), "20261218_141530", "03.png")
	if got := readFile(t, path); got != "B" || aCalls.Load() != 0 || bCalls.Load() != 1 {
		t.Fatalf("file=%q exportA=%d exportB=%d, want only the last edit", got, aCalls.Load(), bCalls.Load())
	}

	// 예약한 시간이 지나면 Flush 없이도 쓴다.
	s.SaveImage(3, constExport("C", nil), 20*time.Millisecond)
	waitIdle(t, s, 2*time.Second)
	if got := readFile(t, path); got != "C" {
		t.Fatalf("delayed save = %q, want C", got)
	}

	// 더 나중 gen을 이미 썼으면 이전 gen은 버린다.
	key := imageKey{sess: s.cur, id: 3}
	s.writeImage(key, s.gen+2, constExport("newer", nil))
	s.writeImage(key, s.gen+1, constExport("older", nil))
	if got := readFile(t, path); got != "newer" {
		t.Fatalf("an older write replaced a newer one: %q", got)
	}
	if left := listDir(t, filepath.Dir(path)); len(left) != 1 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

// 리셋 전에 고친 이미지는 리셋 뒤에 써도 원래 리프레쉬 폴더에 들어간다.
func TestPendingEditStaysInItsRefreshFolder(t *testing.T) {
	s := newTestStore(t)
	s.SaveImage(1, constExport("old", nil), 0)
	s.Flush(2 * time.Second)
	s.SaveImage(1, constExport("old edited", nil), time.Hour)
	s.NewSession()
	s.Flush(2 * time.Second)
	if got := readFile(t, filepath.Join(s.Base(), "20261218_141530", "01.png")); got != "old edited" {
		t.Fatalf("pending edit = %q", got)
	}
	if got := listDir(t, s.Base()); len(got) != 1 {
		t.Fatalf("no new refresh folder should exist before the next capture: %v", got)
	}
}

// 저장이 실패하면 처음 한 번만 알리고, 옮기지 못한 클립의 임시 파일은 그대로 둔다.
func TestSaveFailureReportsOnceAndKeepsClip(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "CaptureAgent")
	if err := os.WriteFile(blocker, []byte("not a folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(blocker)
	var reports atomic.Int32
	s.SetOnError(func(error) { reports.Add(1) })

	src := filepath.Join(root, "clip.mp4")
	if err := os.WriteFile(src, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportClip(1, src); err == nil {
		t.Fatal("ImportClip should fail when the captures folder can't be created")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("temporary clip must stay when it can't be moved: %v", err)
	}
	s.SaveImage(2, constExport("x", nil), 0)
	s.SaveImage(3, func() ([]byte, error) { return nil, errors.New("encode failed") }, 0)
	s.Flush(2 * time.Second)
	if reports.Load() != 1 {
		t.Fatalf("error reports = %d, want 1", reports.Load())
	}
}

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

// 잠긴 파일 때문에 두 수정본이 차례로 다시 예약되어도 더 새 수정본이 남는다. 더 오래된 예약이 새 수정본을
// 밀어내면 잠금이 풀린 뒤 이전 내용이 최종 파일이 된다.
func TestRequeueKeepsTheNewestEdit(t *testing.T) {
	s := newTestStore(t)
	s.retryDelay = time.Hour
	s.mu.Lock()
	key := imageKey{sess: s.currentLocked(), id: 1}
	s.mu.Unlock()

	older := &imageJob{gen: 5, export: constExport("v2", nil)}
	newer := &imageJob{gen: 6, export: constExport("v3", nil)}
	s.requeue(key, older) // 수정본 A가 먼저 실패해 다시 예약된다
	s.requeue(key, newer) // 수정본 B도 실패했다. A를 밀어내야 한다
	s.mu.Lock()
	got := s.pending[key].gen
	s.mu.Unlock()
	if got != 6 {
		t.Fatalf("pending gen after both retries = %d, want 6", got)
	}
	s.requeue(key, older) // 순서가 반대여도 더 새 예약은 그대로다
	s.mu.Lock()
	got = s.pending[key].gen
	s.mu.Unlock()
	if got != 6 {
		t.Fatalf("an older retry replaced a newer one, pending gen = %d", got)
	}
	s.Flush(2 * time.Second)
	if body := readFile(t, filepath.Join(s.Base(), "20261218_141530", "01.png")); body != "v3" {
		t.Fatalf("final file = %q, want v3", body)
	}
}

// 사용자가 지금 리프레쉬 폴더를 지우면 다음 저장 때 같은 이름으로 다시 만든다.
func TestDeletedRefreshFolderIsRecreated(t *testing.T) {
	s := newTestStore(t)
	s.SaveImage(1, constExport("one", nil), 0)
	waitIdle(t, s, 2*time.Second)
	dir := filepath.Join(s.Base(), "20261218_141530")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	s.SaveImage(2, constExport("two", nil), 0)
	src := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(src, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportClip(3, src); err != nil {
		t.Fatalf("ImportClip after the folder was deleted: %v", err)
	}
	waitIdle(t, s, 2*time.Second)
	if got := listDir(t, dir); len(got) != 2 || got[0] != "02.png" || got[1] != "03.mp4" {
		t.Fatalf("recreated folder = %v", got)
	}
}

// 리셋이나 리셋과 겹친 녹화가 같은 번호를 다시 가져와도 이미 있는 클립을 덮어쓰지 않는다.
func TestImportClipNeverOverwrites(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "a.mp4")
	second := filepath.Join(dir, "b.mp4")
	for p, body := range map[string]string{first: "A", second: "B"} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dst, err := s.ImportClip(2, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportClip(2, second); err == nil {
		t.Fatal("importing the same number twice must fail")
	}
	if got := readFile(t, dst); got != "A" {
		t.Fatalf("existing clip was replaced: %q", got)
	}
	if got := readFile(t, second); got != "B" {
		t.Fatalf("the clip that couldn't be saved must stay where it was: %q", got)
	}
}

// 오래 열어 둔 리프레쉬는 끝난 때부터 7일을 센다. 리셋이나 앱 종료 직후의 정리가 그 폴더를 지우지 않는다.
func TestEndedRefreshIsKeptFromItsEnd(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "CaptureAgent"))
	now := time.Now()
	s.now = func() time.Time { return now }
	old := now.Add(-8 * 24 * time.Hour)

	s.SaveImage(1, constExport("pinned for days", nil), 0)
	waitIdle(t, s, 2*time.Second)
	first := s.cur.dir
	setOld(t, old, filepath.Join(first, "01.png"), first)
	s.NewSession()
	if n := s.Cleanup(days(DefaultRetentionDays)); n != 0 {
		t.Fatalf("Cleanup right after a reset removed %d folders", n)
	}
	if got := listDir(t, first); len(got) != 1 {
		t.Fatalf("the refresh that just ended must be kept: %v", got)
	}

	s.SaveImage(1, constExport("second refresh", nil), 0)
	waitIdle(t, s, 2*time.Second)
	second := s.cur.dir
	setOld(t, old, filepath.Join(second, "01.png"), second)
	s.NewSession() // 앱을 끝낼 때처럼
	if !s.Flush(2 * time.Second) {
		t.Fatal("Flush timed out")
	}
	if st, err := os.Stat(second); err != nil || st.ModTime().Before(now.Add(-time.Minute)) {
		t.Fatalf("Flush at quit must mark the current refresh as ended: %v", err)
	}
}

func setOld(t *testing.T, when time.Time, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatalf("chtimes %s: %v", p, err)
		}
	}
}

func makeFolder(t *testing.T, dir string, files ...string) []string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.WriteFile(p, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

// 정리는 이 앱의 리프레쉬 폴더 가운데 7일 넘게 쓰지 않은 것만, 이 앱이 쓴 파일만 지운다.
func TestCleanupRemovesOnlyOldRefreshFolders(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "CaptureAgent"))
	now := time.Now()
	s.now = func() time.Time { return now }
	old := now.Add(-8 * 24 * time.Hour)
	base := s.Base()

	oldDir := filepath.Join(base, "20261201_090000")
	setOld(t, old, makeFolder(t, oldDir, "01.png", "02.mp4", "03.png.tmp")...)
	setOld(t, old, oldDir)

	userDir := filepath.Join(base, "20261202_090000")
	setOld(t, old, makeFolder(t, userDir, "01.png", "notes.txt")...)
	setOld(t, old, userDir)

	recentFileDir := filepath.Join(base, "20261203_090000")
	files := makeFolder(t, recentFileDir, "01.png", "02.png")
	setOld(t, old, files[0])
	setOld(t, old, recentFileDir)

	recentDir := filepath.Join(base, "20261217_090000")
	makeFolder(t, recentDir, "01.png")

	otherDir := filepath.Join(base, "My captures")
	setOld(t, old, makeFolder(t, otherDir, "01.png")...)
	setOld(t, old, otherDir)

	// 지금 리프레쉬 폴더는 오래되었어도 지우지 않는다.
	s.SaveImage(1, constExport("current", nil), 0)
	s.Flush(2 * time.Second)
	curDir := s.cur.dir
	setOld(t, old, filepath.Join(curDir, "01.png"), curDir)

	if n := s.Cleanup(days(DefaultRetentionDays)); n != 1 {
		t.Fatalf("Cleanup removed %d folders, want 1", n)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old refresh folder must be removed: %v", err)
	}
	if got := listDir(t, userDir); len(got) != 1 || got[0] != "notes.txt" {
		t.Fatalf("folder with a user file = %v, want only notes.txt", got)
	}
	for _, dir := range []string{recentFileDir, recentDir, otherDir, curDir} {
		if got := listDir(t, dir); len(got) == 0 {
			t.Fatalf("%s must be kept", dir)
		}
	}
	if n := New(filepath.Join(t.TempDir(), "missing")).Cleanup(days(DefaultRetentionDays)); n != 0 {
		t.Fatalf("Cleanup on a missing folder = %d", n)
	}
}

func TestDefaultBaseIsUnderPictures(t *testing.T) {
	base := DefaultBase()
	if filepath.Base(base) != "CaptureAgent" || !filepath.IsAbs(base) {
		t.Fatalf("DefaultBase = %q", base)
	}
	if st, err := os.Stat(filepath.Dir(base)); err != nil || !st.IsDir() {
		t.Fatalf("pictures folder %q is not a folder: %v", filepath.Dir(base), err)
	}
}

func TestMoveFileFallsBackToCopy(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	if err := os.WriteFile(src, []byte("clip"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "copy.mp4")
	if err := copyFile(src, dst); err != nil {
		t.Fatalf("copyFile: %v", err)
	}
	if got := readFile(t, dst); got != "clip" {
		t.Fatalf("copied content = %q", got)
	}
	if err := moveFile(filepath.Join(dir, "missing.mp4"), filepath.Join(dir, "x.mp4")); err == nil {
		t.Fatal("moving a missing file must fail")
	}
}
