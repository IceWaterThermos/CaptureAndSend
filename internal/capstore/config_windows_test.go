//go:build windows

package capstore

import (
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsValidConfigFolders(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")
	t.Setenv("CAPSTORE_TEST_DIR", dir)
	week := 7 * 24 * time.Hour

	runValidCases(t, def, []validCase{
		{"slashes and trailing separator", `{"folder": "D:/Captures/", "retention_days": 30}`, Settings{Base: `D:\Captures`, Retention: 30 * 24 * time.Hour}},
		{"environment variable", `{"folder": "%CAPSTORE_TEST_DIR%\\Caps"}`, Settings{Base: filepath.Join(dir, "Caps"), Retention: week}},
	})
}

func TestWindowsInvalidConfigFolders(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default")

	runInvalidCases(t, def, []invalidCase{
		{"folder without drive", `{"folder": "\\Captures"}`, def, "full path"},
		{"unknown variable", `{"folder": "%CAPSTORE_NO_SUCH_VAR%\\Caps"}`, def, "%CAPSTORE_NO_SUCH_VAR%"},
		{"drive root", `{"folder": "C:\\"}`, def, "top of a drive"},
		{"share root", `{"folder": "\\\\nas\\share"}`, def, "top of a drive or network share"},
		{"single backslash escape", `{"folder": "D:/Data\temp"}`, def, "invalid characters"},
		{"colon inside path", `{"folder": "D:\\a:b"}`, def, "invalid characters"},
		{"two problems share one prefix", `{"folder": "Caps", "retention_days": -1}`, def, "storage_config.json: folder must be a full path such as \"D:\\\\Captures\"; retention_days must be"},
	})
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
