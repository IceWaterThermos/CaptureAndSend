//go:build darwin

package capstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// folderExampleJSON은 folder 값의 예시를 JSON 안에 적은 모양이다.
const folderExampleJSON = `/Users/me/Captures`

// configBaseDir는 설정 파일을 둘 데이터 폴더(~/Library/Application Support)를 돌려준다.
func configBaseDir() (string, error) {
	return os.UserConfigDir()
}

// checkFolder는 folder 값의 ~/와 환경 변수($이름, ${이름})를 풀고, 쓸 수 있는 절대 경로인지 확인한다.
// 폴더가 아직 없어도 된다. 처음 저장할 때 만든다. 디스크의 최상위 가까운 폴더(isTopLevelDir)는 받지
// 않는다. 정리가 그 아래에서 리프레쉬 형식의 폴더를 찾아 지우므로 다른 데이터와 섞이기 쉽기 때문이다.
// 심볼릭 링크를 풀면 그런 폴더가 되는 경로(/Volumes/Macintosh HD 등)도 받지 않는다. 디스크가 statTimeout 안에
// 응답하지 않으면 링크를 풀지 않고 적힌 경로만 본다.
func checkFolder(value string) (string, error) {
	v := strings.TrimSpace(value)
	if strings.ContainsRune(v, 0) {
		return "", errors.New("folder has invalid characters")
	}
	home := ""
	if strings.HasPrefix(v, "~/") {
		h, err := os.UserHomeDir()
		if err != nil || h == "" {
			return "", errors.New("folder starts with ~/ but your home folder couldn't be found")
		}
		home, v = h, v[2:]
	}
	if hasIncompleteVar(v) {
		return "", errors.New("folder has an incomplete ${NAME}")
	}
	var missing string
	expanded := os.Expand(v, func(name string) string {
		val := os.Getenv(name)
		if val == "" && missing == "" {
			missing = name
		}
		return val
	})
	if missing != "" {
		return "", fmt.Errorf("folder uses an unknown environment variable $%s", missing)
	}
	if home != "" {
		expanded = filepath.Join(home, expanded)
	}
	if !filepath.IsAbs(expanded) {
		return "", errors.New(`folder must be a full path such as "/Users/me/Captures" or "~/Captures"`)
	}
	dir := filepath.Clean(expanded)
	real := withinStatTimeout(dir, func() string { return resolveExisting(dir) })
	if isTopLevelDir(dir) || isTopLevelDir(real) {
		return "", errors.New("folder can't be the top of the disk or a folder right under it, such as /Users; use a folder inside it")
	}
	if isFile(dir) {
		return "", errors.New("folder points to a file, not a folder")
	}
	return dir, nil
}

// hasIncompleteVar는 닫는 괄호나 이름이 없는 ${가 있는지 알려 준다. os.Expand는 이런 글자를 조용히 지워,
// 적은 것과 다른 폴더에 저장하게 만든다.
func hasIncompleteVar(v string) bool {
	for {
		_, rest, found := strings.Cut(v, "${")
		if !found {
			return false
		}
		end := strings.IndexByte(rest, '}')
		if end <= 0 {
			return true
		}
		v = rest[end+1:]
	}
}

// isTopLevelDir는 dir이 시동 디스크의 최상위나 그 바로 아래 폴더, 또는 다른 디스크의 최상위인지 알려 준다. 시동
// 디스크는 /와 /System/Volumes/Data(데이터 볼륨), 그 아래의 private(/tmp, /var의 실제 위치)를 최상위로 본다. 다른
// 디스크는 /Volumes/<디스크 이름>이 최상위이고, 그 아래 폴더는 받는다(Windows의 D:\Captures와 같다). 맥의 기본
// 디스크는 대소문자를 구분하지 않으므로 여기서도 구분하지 않는다.
func isTopLevelDir(dir string) bool {
	parent := filepath.Dir(dir)
	for _, root := range []string{"/", "/private", "/System/Volumes/Data", "/System/Volumes/Data/private"} {
		if strings.EqualFold(dir, root) || strings.EqualFold(parent, root) {
			return true
		}
	}
	return strings.EqualFold(parent, "/Volumes")
}

// evalSymlinks는 경로의 심볼릭 링크를 푼다. 응답하지 않는 디스크를 흉내 내는 테스트가 바꾼다.
var evalSymlinks = filepath.EvalSymlinks

// resolveExisting은 dir 가운데 이미 있는 앞부분의 심볼릭 링크를 풀고 나머지를 붙여 돌려준다.
func resolveExisting(dir string) string {
	rest := ""
	for p := dir; ; {
		if real, err := evalSymlinks(p); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return dir
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}
