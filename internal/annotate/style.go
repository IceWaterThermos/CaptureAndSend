package annotate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const (
	defaultColorIndex  = 0 // 빨강
	defaultStrokeIndex = 1 // 중간 두께

	styleDirName  = "CaptureAgent"
	styleFileName = "viewer_config.json"
)

// Style은 마지막으로 고른 색과 두께를 기억하고 설정 파일에 저장한다. 새 캡처 창은 이 값으로 시작한다.
type Style struct {
	mu     sync.Mutex
	path   string
	color  int // Palette의 순서
	stroke int // StrokeWidths의 순서
}

// styleFile은 설정 파일의 형식이다. 필드가 없으면 nil이라 항목별로 기본값을 적용할 수 있다.
type styleFile struct {
	ColorIndex  *int `json:"color_index"`
	StrokeIndex *int `json:"stroke_index"`
}

// DefaultStylePath는 설정 파일의 경로를 돌려준다. Windows는 %LOCALAPPDATA%\CaptureAgent\viewer_config.json,
// 맥은 ~/Library/Application Support/CaptureAgent/viewer_config.json이다. 폴더를 알 수 없으면 빈 문자열이다.
func DefaultStylePath() string {
	base := os.UserCacheDir
	if runtime.GOOS == "darwin" {
		// 맥의 캐시 폴더는 시스템이 비울 수 있다.
		base = os.UserConfigDir
	}
	dir, err := base()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, styleDirName, styleFileName)
}

// OpenStyle은 path에 저장한 색과 두께를 읽는다. 파일이 없거나 깨졌거나 범위를 벗어난 값은 항목별로 기본값(빨강,
// 중간 두께)으로 바꾼다. path가 비어 있으면 읽지도 저장하지도 않는다.
func OpenStyle(path string) *Style {
	s := &Style{path: path, color: defaultColorIndex, stroke: defaultStrokeIndex}
	if path == "" {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var f styleFile
	if err := json.Unmarshal(data, &f); err != nil {
		return s
	}
	if f.ColorIndex != nil && *f.ColorIndex >= 0 && *f.ColorIndex < len(Palette) {
		s.color = *f.ColorIndex
	}
	if f.StrokeIndex != nil && *f.StrokeIndex >= 0 && *f.StrokeIndex < len(StrokeWidths) {
		s.stroke = *f.StrokeIndex
	}
	return s
}

// Get은 마지막으로 고른 색과 두께의 순서를 돌려준다.
func (s *Style) Get() (color, stroke int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.color, s.stroke
}

// Set은 고른 색과 두께를 기억하고, 바뀐 것이 있으면 저장한다. 바꾸지 않을 값에는 -1을 넘긴다. 범위를 벗어난 값은
// 무시한다. 저장하지 못해도 기억한 값은 그대로 쓴다.
func (s *Style) Set(color, stroke int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	if color >= 0 && color < len(Palette) && color != s.color {
		s.color = color
		changed = true
	}
	if stroke >= 0 && stroke < len(StrokeWidths) && stroke != s.stroke {
		s.stroke = stroke
		changed = true
	}
	if !changed || s.path == "" {
		return nil
	}
	if err := s.save(); err != nil {
		return fmt.Errorf("failed to save %s: %w", styleFileName, err)
	}
	return nil
}

// save는 임시 파일에 쓴 뒤 바꿔 넣어, 쓰는 도중 끊겨도 기존 파일이 깨지지 않게 한다.
func (s *Style) save() error {
	data, err := json.MarshalIndent(styleFile{ColorIndex: &s.color, StrokeIndex: &s.stroke}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
