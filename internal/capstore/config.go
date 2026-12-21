package capstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// ConfigFileName은 캡처 폴더 설정 파일의 이름이다. %LOCALAPPDATA%\CaptureAgent 아래에 둔다.
	ConfigFileName = "storage_config.json"
	// DefaultRetentionDays는 설정 파일에 retention_days가 없을 때 쓰는 보관 일수다.
	DefaultRetentionDays = 7
	// MaxRetentionDays는 retention_days에 넣을 수 있는 가장 큰 값이다(약 10년).
	MaxRetentionDays = 3650
)

// Settings는 설정 파일을 읽어 정한 캡처 폴더 설정이다.
type Settings struct {
	// Base는 리프레쉬 폴더들을 담는 보관 폴더의 절대 경로다.
	Base string
	// Retention은 리프레쉬 폴더를 마지막으로 쓰거나 그 리프레쉬가 끝난 뒤 남겨 두는 기간이다.
	// 0이면 자동으로 지우지 않는다.
	Retention time.Duration
}

// configFile은 설정 파일의 형식이다. 항목이 없으면 nil이라 기본값을 쓴다.
type configFile struct {
	// Folder는 보관 폴더의 절대 경로다. %USERPROFILE% 같은 환경 변수를 쓸 수 있다. 비면 기본 폴더다.
	Folder *string `json:"folder"`
	// RetentionDays는 보관 일수다. 0이면 자동으로 지우지 않는다.
	RetentionDays *int `json:"retention_days"`
}

// ConfigPath는 설정 파일의 경로(%LOCALAPPDATA%\CaptureAgent\storage_config.json)를 돌려준다.
func ConfigPath() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "CaptureAgent", ConfigFileName)
}

// LoadOrCreateConfig는 path의 설정을 읽는다. 파일이 없으면 기본값(folder 빈 값, 7일)을 담은 파일을 만들어
// 사용자가 찾아 고칠 수 있게 한다. folder가 비어 있으면 defaultBase를 쓴다.
//
// 설정이 잘못되었으면 오류를 함께 돌려준다. 이때 자동 삭제는 끈다(Retention 0). 오타로 보관 일수가 빠져
// 기본값으로 지우면 사용자가 남기려던 폴더가 사라질 수 있기 때문이다. folder 값이 쓸 수 있으면 그 폴더를,
// 아니면 defaultBase를 쓴다.
func LoadOrCreateConfig(path, defaultBase string) (Settings, error) {
	defaults := Settings{Base: defaultBase, Retention: days(DefaultRetentionDays)}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if werr := writeDefaultConfig(path); werr != nil {
			return defaults, fmt.Errorf("couldn't create %s: %w", ConfigFileName, werr)
		}
		return defaults, nil
	}
	if err != nil {
		return Settings{Base: defaultBase}, fmt.Errorf("couldn't read %s: %w", ConfigFileName, err)
	}
	return parseConfig(raw, defaultBase)
}

// parseConfig는 설정 파일 내용을 검사해 Settings로 바꾼다. 규칙은 LoadOrCreateConfig와 같다.
func parseConfig(raw []byte, defaultBase string) (Settings, error) {
	// 메모장 등에서 "UTF-8 (BOM)"으로 저장해도 읽을 수 있게 BOM을 뗀다.
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var f configFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return Settings{Base: defaultBase}, describeDecodeError(raw, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Settings{Base: defaultBase}, fmt.Errorf("%s has extra text after the settings", ConfigFileName)
	}

	// 문제가 여럿이면 알림 본문(256자)에 들어가도록 파일 이름 머리말을 한 번만 붙인다.
	var problems []string
	base := defaultBase
	if f.Folder != nil && strings.TrimSpace(*f.Folder) != "" {
		if dir, err := checkFolder(*f.Folder); err != nil {
			problems = append(problems, err.Error())
		} else {
			base = dir
		}
	}
	retention := days(DefaultRetentionDays)
	if f.RetentionDays != nil {
		n := *f.RetentionDays
		if n < 0 || n > MaxRetentionDays {
			problems = append(problems, fmt.Sprintf("retention_days must be a whole number from 0 to %d", MaxRetentionDays))
		} else {
			retention = days(n)
		}
	}
	if len(problems) > 0 {
		return Settings{Base: base}, fmt.Errorf("%s: %s", ConfigFileName, strings.Join(problems, "; "))
	}
	return Settings{Base: base, Retention: retention}, nil
}

func days(n int) time.Duration {
	return time.Duration(n) * 24 * time.Hour
}

// describeDecodeError는 JSON 해석 오류를 사용자가 고칠 수 있는 문장으로 바꾼다.
func describeDecodeError(raw []byte, err error) error {
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return fmt.Errorf("%s line %d: the file isn't valid JSON (%v)", ConfigFileName, lineAt(raw, syntax.Offset), syntax)
	case errors.As(err, &typeErr) && typeErr.Field == "retention_days":
		return fmt.Errorf("%s: retention_days must be a whole number from 0 to %d", ConfigFileName, MaxRetentionDays)
	case errors.As(err, &typeErr) && typeErr.Field == "folder":
		return fmt.Errorf("%s: folder must be text, such as \"D:\\\\Captures\"", ConfigFileName)
	case errors.As(err, &typeErr):
		return fmt.Errorf("%s: the file must hold one object with \"folder\" and \"retention_days\"", ConfigFileName)
	case errors.Is(err, io.EOF):
		return fmt.Errorf("%s is empty", ConfigFileName)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		name := strings.TrimPrefix(err.Error(), "json: unknown field ")
		return fmt.Errorf("%s: unknown setting %s (use \"folder\" or \"retention_days\")", ConfigFileName, name)
	}
	return fmt.Errorf("%s: %v", ConfigFileName, err)
}

// lineAt은 raw에서 바이트 위치 offset이 몇째 줄인지 돌려준다.
func lineAt(raw []byte, offset int64) int {
	if offset > int64(len(raw)) {
		offset = int64(len(raw))
	}
	return bytes.Count(raw[:offset], []byte("\n")) + 1
}

// statTimeout은 folder가 파일을 가리키는지 확인할 때 기다리는 최대 시간이다. 꺼진 네트워크 공유는 Stat이
// 오래 걸려, 앱을 시작하는 UI 스레드가 멈추지 않게 이 시간이 지나면 확인을 건너뛴다.
var statTimeout = time.Second

// checkFolder는 folder 값의 환경 변수를 풀고, 쓸 수 있는 절대 경로인지 확인한다. 폴더가 아직 없어도 된다.
// 처음 저장할 때 만든다. 드라이브나 공유의 최상위는 받지 않는다. 정리가 그 아래에서 리프레쉬 형식의
// 폴더를 찾아 지우므로 다른 데이터와 섞이기 쉽기 때문이다.
func checkFolder(value string) (string, error) {
	expanded, err := expandEnv(strings.TrimSpace(value))
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(expanded) {
		return "", errors.New(`folder must be a full path such as "D:\\Captures"`)
	}
	dir := filepath.Clean(expanded)
	vol := filepath.VolumeName(dir)
	if strings.ContainsAny(dir[len(vol):], `<>"|?*:`) || strings.IndexFunc(dir, func(r rune) bool { return r < 0x20 }) >= 0 {
		return "", errors.New(`folder has invalid characters (in JSON, write \ as \\ or use /)`)
	}
	if filepath.Dir(dir) == dir {
		return "", errors.New("folder can't be the top of a drive or network share; use a folder inside it")
	}
	if isFile(dir) {
		return "", errors.New("folder points to a file, not a folder")
	}
	return dir, nil
}

// isFile은 path가 파일이면 true다. statTimeout 안에 알 수 없으면 false로 보고, 저장할 때의 오류 알림에 맡긴다.
func isFile(path string) bool {
	done := make(chan bool, 1)
	go func() {
		st, err := os.Stat(path)
		done <- err == nil && !st.IsDir()
	}()
	select {
	case v := <-done:
		return v
	case <-time.After(statTimeout):
		return false
	}
}

// expandEnv는 Windows 방식의 %이름% 환경 변수를 값으로 바꾼다. %%는 % 하나다. 없는 변수는 오류다.
func expandEnv(s string) (string, error) {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			b.WriteString(s)
			return b.String(), nil
		}
		b.WriteString(s[:i])
		rest := s[i+1:]
		j := strings.IndexByte(rest, '%')
		if j < 0 {
			b.WriteString(s[i:]) // 닫는 %가 없으면 글자 그대로 둔다
			return b.String(), nil
		}
		name := rest[:j]
		if name == "" {
			b.WriteByte('%')
		} else {
			val, ok := os.LookupEnv(name)
			if !ok || val == "" {
				return "", fmt.Errorf("folder uses an unknown environment variable %%%s%%", name)
			}
			b.WriteString(val)
		}
		s = rest[j+1:]
	}
}

// writeDefaultConfig는 기본값을 담은 설정 파일을 만든다. 이미 있는 파일은 덮어쓰지 않는다.
// folder는 빈 값으로 둔다. 그때의 경로를 적으면 나중에 사진 폴더를 옮겨도 예전 위치에 계속 저장하기 때문이다.
func writeDefaultConfig(path string) error {
	folder := ""
	retention := DefaultRetentionDays
	data, err := json.MarshalIndent(configFile{Folder: &folder, RetentionDays: &retention}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}
