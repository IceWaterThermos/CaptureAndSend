package aichat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// TargetConfig는 입력창이 붙여넣을 채팅 창("방")을 가리킨다.
// 창 핸들은 앱을 다시 시작하면 바뀌므로 저장하지 않고, 앱·실행 파일 경로·창 제목으로 같은 창을
// 다시 찾는다.
type TargetConfig struct {
	Provider Provider `json:"provider,omitempty"`
	ExePath  string   `json:"exe_path,omitempty"`
	Title    string   `json:"title,omitempty"`

	// 대상의 채팅 입력란에서 고른 클릭 지점이다. X는 창 너비에 견준 비율이고, Y는 창 아래쪽
	// 가장자리에서 떨어진 거리(96 DPI 단위)다. 창 크기를 바꿔도 채팅 입력란은 아래에 붙어 있기
	// 때문이다.
	HasPoint         bool    `json:"has_point,omitempty"`
	PointXRatio      float64 `json:"point_x_ratio,omitempty"`
	PointYFromBottom float64 `json:"point_y_from_bottom_dip,omitempty"`
}

// IsEmpty는 대상을 아직 고르지 않았는지 알려 준다.
func (t TargetConfig) IsEmpty() bool {
	return t.Provider == "" && strings.TrimSpace(t.ExePath) == ""
}

// AppLabel은 입력창에 쓰는 짧은 앱 이름("Antigravity", "Claude", "Codex")을 돌려준다.
func (t TargetConfig) AppLabel() string {
	if name := ProviderDisplayName(t.Provider); name != "" {
		return name
	}
	if t.ExePath != "" {
		return exeDisplayName(t.ExePath)
	}
	return ""
}

// InputPoint는 한 앱의 채팅 입력란이다. XRatio와 YFromBottom은 창 기준 위치로, 뜻은 TargetConfig의
// PointXRatio, PointYFromBottom과 같다. 나머지는 지정할 때 UI Automation으로 읽은 입력란의 정체와
// 그 칸 안에서 누른 위치(0~1)이며, 보낼 때 같은 칸을 다시 찾는 데 쓴다(uia_windows.go).
type InputPoint struct {
	XRatio      float64 `json:"x_ratio"`
	YFromBottom float64 `json:"y_from_bottom_dip"`
	ControlType int32   `json:"control_type,omitempty"`
	Name        string  `json:"name,omitempty"`
	ClassName   string  `json:"class_name,omitempty"`
	RelX        float64 `json:"rel_x,omitempty"`
	RelY        float64 `json:"rel_y,omitempty"`
}

// HasElement는 입력란의 정체를 알고 있어 창 안에서 다시 찾을 수 있는지 알려 준다.
func (p InputPoint) HasElement() bool {
	return p.ControlType != 0 && (p.Name != "" || p.ClassName != "")
}

// Config는 입력창에서 고른 대상 창과 앱별 입력란 위치를 저장한다. Target의 입력란 위치는 늘
// InputPoints에서 Target.Provider의 값을 옮긴 것이다(syncTargetPoint).
type Config struct {
	Target      TargetConfig            `json:"target"`
	InputPoints map[Provider]InputPoint `json:"input_points,omitempty"`
}

// configFile은 이전 빌드가 쓴 필드도 읽어서 저장해 둔 선택이 이어지게 한다.
type configFile struct {
	Target        *TargetConfig           `json:"target"`
	InputPoints   map[Provider]InputPoint `json:"input_points"`
	Provider      string                  `json:"provider"`
	ProviderIndex *int                    `json:"provider_index"`
}

// InputPointFor는 앱 p의 입력란 위치를 돌려준다.
func (c Config) InputPointFor(p Provider) (InputPoint, bool) {
	pt, ok := c.InputPoints[p]
	return pt, ok && p != ""
}

// setInputPoint는 앱 p의 입력란 위치를 저장하고, 지금 대상이 그 앱이면 대상에도 반영한다.
func (c *Config) setInputPoint(p Provider, pt InputPoint) {
	if p == "" {
		return
	}
	if c.InputPoints == nil {
		c.InputPoints = map[Provider]InputPoint{}
	}
	c.InputPoints[p] = pt
	c.syncTargetPoint()
}

// forgetInputPoint는 앱 p의 입력란 위치를 지운다.
func (c *Config) forgetInputPoint(p Provider) {
	delete(c.InputPoints, p)
	c.syncTargetPoint()
}

// syncTargetPoint는 대상의 입력란 위치를 대상 앱에 저장된 값으로 맞춘다.
func (c *Config) syncTargetPoint() {
	pt, ok := c.InputPointFor(c.Target.Provider)
	c.Target.HasPoint = ok
	c.Target.PointXRatio, c.Target.PointYFromBottom = 0, 0
	if ok {
		c.Target.PointXRatio, c.Target.PointYFromBottom = pt.XRatio, pt.YFromBottom
	}
}

func configPath() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "CaptureAgent", "aichat_config.json")
}

// LoadConfig는 %LOCALAPPDATA%\CaptureAgent\aichat_config.json에서 저장된 대상을 읽는다.
func LoadConfig() Config {
	return loadConfigFrom(configPath())
}

func loadConfigFrom(path string) Config {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}
	}
	return parseConfig(raw)
}

func parseConfig(raw []byte) Config {
	var f configFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return Config{}
	}
	if f.Target != nil {
		t := *f.Target
		if p, ok := normalizeProvider(string(t.Provider)); ok {
			t.Provider = p
		} else {
			t.Provider = ""
		}
		cfg := Config{Target: t}
		for p, pt := range f.InputPoints {
			if np, ok := normalizeProvider(string(p)); ok {
				cfg.setInputPoint(np, pt)
			}
		}
		// 앱별 위치가 없던 빌드는 대상의 입력란 위치 하나만 저장했다. 그 앱의 위치로 옮긴다.
		if _, ok := cfg.InputPointFor(t.Provider); !ok && t.HasPoint {
			cfg.setInputPoint(t.Provider, InputPoint{XRatio: t.PointXRatio, YFromBottom: t.PointYFromBottom})
		}
		cfg.syncTargetPoint()
		return cfg
	}
	// 이전 빌드는 앱/CLI 선택만 저장했다. 앱은 유지하고 창은 나중에 찾는다.
	if p, ok := normalizeProvider(f.Provider); ok {
		return Config{Target: TargetConfig{Provider: p}}
	}
	if f.Provider == "" && f.ProviderIndex != nil && *f.ProviderIndex >= 0 && *f.ProviderIndex < len(Providers) {
		return Config{Target: TargetConfig{Provider: Providers[*f.ProviderIndex].Provider}}
	}
	return Config{}
}

// SaveConfig는 입력창 대상을 %LOCALAPPDATA%\CaptureAgent\aichat_config.json에 저장한다.
func SaveConfig(cfg Config) error {
	return saveConfigTo(configPath(), cfg)
}

func saveConfigTo(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}
