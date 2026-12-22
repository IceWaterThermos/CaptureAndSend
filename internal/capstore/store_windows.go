//go:build windows

package capstore

import (
	"errors"
	"syscall"
)

// Windows 오류 번호. 다른 프로그램이 파일을 잡고 있을 때 이름 바꾸기와 덮어쓰기가 이 오류로 실패한다.
const (
	errAccessDenied     = syscall.Errno(5)
	errSharingViolation = syscall.Errno(32)
	errLockViolation    = syscall.Errno(33)
)

// isTransient는 err가 다른 프로그램이 파일을 잠깐 잡고 있어서 난 오류인지 알려 준다.
func isTransient(err error) bool {
	return errors.Is(err, errAccessDenied) || errors.Is(err, errSharingViolation) || errors.Is(err, errLockViolation)
}

// isFolderMetadata는 폴더를 지울 때 앱 파일과 함께 지울 시스템 정보 파일인지 알려 준다. Windows 판은 앱 파일만
// 지우므로 늘 false다.
func isFolderMetadata(string) bool {
	return false
}
