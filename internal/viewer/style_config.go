package viewer

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	defaultColorIndex  = 0 // 빨강
	defaultStrokeIndex = 1 // 중간 두께

	styleConfigDirName  = "CaptureAgent"
	styleConfigFileName = "viewer_config.json"
)

// styleConfig는 캡처 창의 마지막 색상·두께 선택을 설정 파일에 저장하는 형식이다.
// 필드가 없으면 nil이라 항목별로 기본값을 적용할 수 있다.
type styleConfig struct {
	ColorIndex  *int `json:"color_index"`
	StrokeIndex *int `json:"stroke_index"`
}

// defaultStyleConfigPath는 사용자 캐시 디렉터리 아래의 설정 파일 경로를 돌려준다.
// 캐시 디렉터리를 알 수 없으면 빈 문자열을 돌려주며, 이때는 저장하지 않는다.
func defaultStyleConfigPath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, styleConfigDirName, styleConfigFileName)
}

// loadStyleConfig는 path의 색상·두께 인덱스를 읽는다.
// 파일이 없거나 깨졌거나 범위를 벗어난 값은 항목별로 기본값으로 대체한다.
func loadStyleConfig(path string, colorCount, strokeCount int) (colorIdx, strokeIdx int) {
	colorIdx, strokeIdx = defaultColorIndex, defaultStrokeIndex
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var cfg styleConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return
	}
	if cfg.ColorIndex != nil && *cfg.ColorIndex >= 0 && *cfg.ColorIndex < colorCount {
		colorIdx = *cfg.ColorIndex
	}
	if cfg.StrokeIndex != nil && *cfg.StrokeIndex >= 0 && *cfg.StrokeIndex < strokeCount {
		strokeIdx = *cfg.StrokeIndex
	}
	return
}

// saveStyleConfig는 색상·두께 인덱스를 path에 저장한다. 임시 파일에 쓴 뒤 교체하여
// 쓰는 도중 중단되어도 기존 파일이 깨지지 않게 한다. path가 비어 있으면 저장하지 않는다.
func saveStyleConfig(path string, colorIdx, strokeIdx int) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(styleConfig{ColorIndex: &colorIdx, StrokeIndex: &strokeIdx}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
