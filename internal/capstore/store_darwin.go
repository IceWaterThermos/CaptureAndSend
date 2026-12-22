//go:build darwin

package capstore

import "strings"

// isTransient는 err가 다른 프로그램이 파일을 잠깐 잡고 있어서 난 오류인지 알려 준다. 맥은 다른 프로그램이
// 연 파일도 이름을 바꾸거나 덮어쓸 수 있어 이런 오류가 없으므로 늘 false다.
func isTransient(error) bool {
	return false
}

// isFolderMetadata는 Finder가 폴더에 남기는 정보 파일인지 알려 준다. Finder로 연 리프레쉬 폴더에는 .DS_Store가
// 생기고, 다른 형식의 디스크에는 앱 파일마다 ._01.png 같은 짝 파일이 생긴다. 이 파일이 남으면 오래된 폴더를
// 지울 수 없으므로 앱 파일과 함께 지운다. 사용자 파일의 짝 파일은 남긴다.
func isFolderMetadata(name string) bool {
	if name == ".DS_Store" {
		return true
	}
	rest, ok := strings.CutPrefix(name, "._")
	return ok && itemFileRe.MatchString(rest)
}
