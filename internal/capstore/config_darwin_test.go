//go:build darwin

package capstore

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinValidConfigFolders(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")
	t.Setenv("HOME", dir)
	t.Setenv("CAPSTORE_TEST_DIR", dir)
	week := 7 * 24 * time.Hour
	want := Settings{Base: filepath.Join(dir, "Caps"), Retention: week}

	runValidCases(t, def, []validCase{
		{"home shortcut", `{"folder": "~/Caps"}`, want},
		{"dollar variable", `{"folder": "$CAPSTORE_TEST_DIR/Caps"}`, want},
		{"braced variable", `{"folder": "${CAPSTORE_TEST_DIR}/Caps"}`, want},
		{"trailing separator and dots", `{"folder": "` + dir + `/x/../Caps/"}`, want},
		{"folder on another disk", `{"folder": "/Volumes/Backup/Caps"}`, Settings{Base: "/Volumes/Backup/Caps", Retention: week}},
	})
}

func TestDarwinInvalidConfigFolders(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")
	t.Setenv("HOME", dir)
	// /Volumes/Macintosh HD처럼 시동 디스크의 최상위를 가리키는 링크다.
	if err := os.Symlink("/", filepath.Join(dir, "rootlink")); err != nil {
		t.Fatal(err)
	}

	runInvalidCases(t, def, []invalidCase{
		{"home of another user", `{"folder": "~other/Caps"}`, def, "full path"},
		{"tilde alone", `{"folder": "~"}`, def, "full path"},
		{"windows style path", `{"folder": "D:\\Captures"}`, def, "full path"},
		{"unknown variable", `{"folder": "$CAPSTORE_NO_SUCH_VAR/Caps"}`, def, "$CAPSTORE_NO_SUCH_VAR"},
		{"variable without a closing brace", `{"folder": "/Users/me/${Caps"}`, def, "incomplete ${NAME}"},
		{"variable without a name", `{"folder": "/Users/me/x${}/y"}`, def, "incomplete ${NAME}"},
		{"unclosed variable after a good one", `{"folder": "${HOME}/${Caps"}`, def, "incomplete ${NAME}"},
		{"NUL character", `{"folder": "/tmp/a\u0000b/Caps"}`, def, "invalid characters"},
		{"root", `{"folder": "/"}`, def, "top of the disk"},
		{"one level below the root", `{"folder": "/Users"}`, def, "top of the disk"},
		{"another top-level folder", `{"folder": "/tmp/"}`, def, "top of the disk"},
		{"dots climbing to the root", `{"folder": "/Users/me/../../"}`, def, "top of the disk"},
		{"top of another disk", `{"folder": "/Volumes/Backup"}`, def, "top of the disk"},
		{"real place of /tmp", `{"folder": "/private/tmp"}`, def, "top of the disk"},
		{"top of another disk in lower case", `{"folder": "/volumes/Backup"}`, def, "top of the disk"},
		{"real place of /tmp in upper case", `{"folder": "/PRIVATE/tmp"}`, def, "top of the disk"},
		{"data volume path of /tmp", `{"folder": "/System/Volumes/Data/private/tmp"}`, def, "top of the disk"},
		{"data volume path of /Users", `{"folder": "/System/Volumes/Data/Users"}`, def, "top of the disk"},
		{"link to the top of the startup disk", `{"folder": "` + dir + `/rootlink"}`, def, "top of the disk"},
		{"folder under a link to the top", `{"folder": "` + dir + `/rootlink/Users"}`, def, "top of the disk"},
		{"two problems share one prefix", `{"folder": "Caps", "retention_days": -1}`, def, `storage_config.json: folder must be a full path such as "/Users/me/Captures" or "~/Captures"; retention_days must be`},
	})
}

// 응답하지 않는 네트워크 디스크를 folder로 적어도 시작하는 메인 스레드가 오래 멈추지 않는다.
func TestDarwinFolderCheckGivesUpOnDeadDisk(t *testing.T) {
	release := make(chan struct{})
	finished := make(chan struct{})
	oldEval, oldTimeout := evalSymlinks, statTimeout
	evalSymlinks = func(string) (string, error) {
		<-release
		defer close(finished)
		return "/", nil // 늦게 온 답은 쓰지 않는다
	}
	statTimeout = 50 * time.Millisecond
	t.Cleanup(func() {
		close(release)
		<-finished
		evalSymlinks, statTimeout = oldEval, oldTimeout
	})

	type result struct {
		dir string
		err error
	}
	done := make(chan result, 1)
	go func() {
		dir, err := checkFolder("/Volumes/Dead/Caps")
		done <- result{dir, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.dir != "/Volumes/Dead/Caps" {
			t.Fatalf("checkFolder = %q, %v, want the folder as written", r.dir, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("checkFolder is still waiting for a disk that does not respond")
	}
}
