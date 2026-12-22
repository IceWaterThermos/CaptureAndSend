//go:build windows

package capstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// folderExampleJSON은 folder 값의 예시를 JSON 안에 적은 모양이다(\는 \\로 쓴다).
const folderExampleJSON = `D:\\Captures`

// configBaseDir는 설정 파일을 둘 데이터 폴더(%LOCALAPPDATA%)를 돌려준다.
func configBaseDir() (string, error) {
	return os.UserCacheDir()
}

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
