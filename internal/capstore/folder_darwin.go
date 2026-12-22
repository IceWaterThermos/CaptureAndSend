//go:build darwin

package capstore

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// DefaultBase는 사용자 홈 폴더의 Pictures 아래 CaptureAgent 폴더의 경로를 돌려준다. 홈 폴더를 알 수
// 없으면 임시 폴더 아래 CaptureAgent를 쓴다.
func DefaultBase() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Pictures", "CaptureAgent")
	}
	return filepath.Join(os.TempDir(), "CaptureAgent")
}

// OpenConfigFile은 설정 파일 path를 .json 파일에 연결된 앱으로, 연결된 앱이 없으면 기본 텍스트 편집기로
// 연다. 앱을 켠 뒤 파일을 지웠으면 기본값으로 다시 만든다.
func OpenConfigFile(path string) error {
	if err := writeDefaultConfig(path); err != nil {
		return fmt.Errorf("couldn't create %s: %v", ConfigFileName, err)
	}
	if exec.Command("open", path).Run() == nil {
		return nil
	}
	if out, err := exec.Command("open", "-t", path).CombinedOutput(); err != nil {
		return fmt.Errorf("couldn't open %s: %v %s", ConfigFileName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// OpenFolder는 지금 리프레쉬 폴더를, 아직 없으면 보관 폴더를 Finder로 연다.
func (s *Store) OpenFolder() error {
	dir, err := s.FolderToOpen()
	if err != nil {
		return err
	}
	if out, err := exec.Command("open", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("couldn't open %s: %v %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}
