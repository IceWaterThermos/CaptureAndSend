package capstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ConfigFileName)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// 설정 파일이 없으면 기본값을 담은 파일을 만들어 사용자가 찾아 고칠 수 있게 한다. 이미 있는 파일은 덮지 않는다.
func TestMissingConfigIsCreatedWithDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CaptureAgent", ConfigFileName)
	def := filepath.Join(t.TempDir(), "Pictures", "CaptureAgent")
	got, err := LoadOrCreateConfig(path, def)
	if err != nil {
		t.Fatalf("LoadOrCreateConfig: %v", err)
	}
	if got.Base != def || got.Retention != 7*24*time.Hour {
		t.Fatalf("settings = %+v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("default config file was not created: %v", err)
	}
	var f map[string]any
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("created file is not JSON: %v\n%s", err, raw)
	}
	// folder는 비워 둔다. 경로를 적으면 사진 폴더를 옮겨도 예전 위치에 계속 저장한다.
	if f["folder"] != "" || f["retention_days"] != float64(7) || len(f) != 2 {
		t.Fatalf("created file = %s", raw)
	}
	// 만든 파일을 다시 읽어도 같은 설정이다.
	again, err := LoadOrCreateConfig(path, def)
	if err != nil || again != got {
		t.Fatalf("reloading the created file = %+v, %v", again, err)
	}

	if err := os.WriteFile(path, []byte(`{"retention_days": 30}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeDefaultConfig(path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"retention_days": 30}` {
		t.Fatalf("an existing config file was overwritten: %s", b)
	}
}

func TestValidConfigValues(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")
	t.Setenv("CAPSTORE_TEST_DIR", dir)

	cases := []struct {
		name, body string
		want       Settings
	}{
		{"custom", `{"folder": "D:/Captures/", "retention_days": 30}`, Settings{Base: `D:\Captures`, Retention: 30 * 24 * time.Hour}},
		{"never delete", `{"retention_days": 0}`, Settings{Base: def, Retention: 0}},
		{"empty folder means default", `{"folder": "  ", "retention_days": 7}`, Settings{Base: def, Retention: 7 * 24 * time.Hour}},
		{"null values mean default", `{"folder": null, "retention_days": null}`, Settings{Base: def, Retention: 7 * 24 * time.Hour}},
		{"empty object", `{}`, Settings{Base: def, Retention: 7 * 24 * time.Hour}},
		{"environment variable", `{"folder": "%CAPSTORE_TEST_DIR%\\Caps"}`, Settings{Base: filepath.Join(dir, "Caps"), Retention: 7 * 24 * time.Hour}},
		{"largest retention", `{"retention_days": 3650}`, Settings{Base: def, Retention: 3650 * 24 * time.Hour}},
		{"saved with BOM", "\xef\xbb\xbf{\"retention_days\": 14}", Settings{Base: def, Retention: 14 * 24 * time.Hour}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LoadOrCreateConfig(writeConfig(t, c.body), def)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != c.want {
				t.Fatalf("settings = %+v, want %+v", got, c.want)
			}
		})
	}
}

// 잘못된 설정은 고칠 곳을 알려 주고, 자동 삭제를 끈다. 쓸 수 있는 folder 값은 그대로 쓴다.
func TestInvalidConfigDisablesCleanup(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")
	aFile := filepath.Join(dir, "a-file.txt")
	if err := os.WriteFile(aFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileJSON, _ := json.Marshal(aFile)

	cases := []struct {
		name, body, wantBase, wantMsg string
	}{
		{"broken JSON", "{\n  \"retention_days\": 30,\n}", def, "line 3"},
		{"typo in key", `{"folder": "D:\\Caps", "retention_day": 30}`, def, `unknown setting "retention_day"`},
		{"retention as text", `{"retention_days": "30"}`, def, "retention_days must be a whole number"},
		{"retention with fraction", `{"retention_days": 1.5}`, def, "retention_days must be a whole number"},
		{"negative retention", `{"folder": "D:\\Caps", "retention_days": -1}`, `D:\Caps`, "from 0 to 3650"},
		{"too long retention", `{"retention_days": 3651}`, def, "from 0 to 3650"},
		{"relative folder", `{"folder": "Captures"}`, def, "full path"},
		{"folder without drive", `{"folder": "\\Captures"}`, def, "full path"},
		{"folder is a file", `{"folder": ` + string(fileJSON) + `}`, def, "points to a file"},
		{"unknown variable", `{"folder": "%CAPSTORE_NO_SUCH_VAR%\\Caps"}`, def, "%CAPSTORE_NO_SUCH_VAR%"},
		{"folder as number", `{"folder": 5}`, def, "folder must be text"},
		{"not an object", `[1, 2]`, def, "one object"},
		{"empty file", ``, def, "is empty"},
		{"two objects", `{} {}`, def, "extra text"},
		{"drive root", `{"folder": "C:\\"}`, def, "top of a drive"},
		{"share root", `{"folder": "\\\\nas\\share"}`, def, "top of a drive or network share"},
		{"single backslash escape", `{"folder": "D:/Data\temp"}`, def, "invalid characters"},
		{"colon inside path", `{"folder": "D:\\a:b"}`, def, "invalid characters"},
		{"two problems share one prefix", `{"folder": "Caps", "retention_days": -1}`, def, "storage_config.json: folder must be a full path such as \"D:\\\\Captures\"; retention_days must be"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LoadOrCreateConfig(writeConfig(t, c.body), def)
			if err == nil {
				t.Fatalf("expected an error, got %+v", got)
			}
			if !strings.Contains(err.Error(), c.wantMsg) || !strings.Contains(err.Error(), ConfigFileName) {
				t.Fatalf("error %q should name the file and contain %q", err, c.wantMsg)
			}
			if got.Retention != 0 {
				t.Fatalf("an invalid config must turn off cleanup, retention = %v", got.Retention)
			}
			if got.Base != c.wantBase {
				t.Fatalf("base = %q, want %q", got.Base, c.wantBase)
			}
		})
	}
}

func TestExpandEnv(t *testing.T) {
	t.Setenv("CAPSTORE_A", `C:\A`)
	cases := map[string]string{
		`%CAPSTORE_A%\x`: `C:\A\x`,
		`D:\100%%\x`:     `D:\100%\x`,
		`D:\50% off`:     `D:\50% off`,
		`D:\plain`:       `D:\plain`,
		`%CAPSTORE_A%%%`: `C:\A%`,
	}
	for in, want := range cases {
		got, err := expandEnv(in)
		if err != nil || got != want {
			t.Fatalf("expandEnv(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// 보관 기간이 0이면 정리는 끝난 리프레쉬의 폴더 시각만 갱신하고 아무것도 지우지 않는다.
func TestCleanupWithZeroRetentionDeletesNothing(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "CaptureAgent"))
	old := time.Now().Add(-400 * 24 * time.Hour)
	dir := filepath.Join(s.Base(), "20251101_090000")
	setOld(t, old, makeFolder(t, dir, "01.png")...)
	setOld(t, old, dir)

	s.SaveImage(1, constExport("x", nil), 0)
	waitIdle(t, s, 2*time.Second)
	cur := s.cur.dir
	setOld(t, old, filepath.Join(cur, "01.png"), cur)
	s.NewSession()
	if n := s.Cleanup(0); n != 0 {
		t.Fatalf("Cleanup(0) removed %d folders", n)
	}
	if got := listDir(t, dir); len(got) != 1 {
		t.Fatalf("old folder must be kept: %v", got)
	}
	if st, err := os.Stat(cur); err != nil || time.Since(st.ModTime()) > time.Minute {
		t.Fatalf("the refresh that just ended must still be marked as ended: %v", err)
	}
}
