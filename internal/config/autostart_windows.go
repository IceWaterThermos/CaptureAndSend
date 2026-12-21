//go:build windows

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	hkeyCurrentUser = uintptr(0x80000001)
	keyQueryValue   = 0x0001
	keySetValue     = 0x0002
	regSZ           = 1
	regExpandSZ     = 2

	errorFileNotFound = 2

	defaultRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`

	runValueName = "CaptureAgent"
	// legacyRunValueName은 제품 이름을 바꾸기 전에 쓰던 값 이름이다. 이 실행 파일을 가리키면
	// 여전히 "켜짐"으로 보고, 설정을 쓸 때마다 지운다.
	legacyRunValueName = "MultiCaptureScreenShot"
)

// runKeyPath는 Run 값을 담은 HKCU 하위 키다. 테스트는 이 값을 전용 키로 바꾼다.
var runKeyPath = defaultRunKeyPath

var (
	modAdvapi32          = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW    = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegCloseKey      = modAdvapi32.NewProc("RegCloseKey")
	procRegQueryValueExW = modAdvapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW   = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW  = modAdvapi32.NewProc("RegDeleteValueW")
)

// runCommandPath는 Run 값에서 실행 파일 경로를 뽑는다. 값이 따옴표로 시작하면 따옴표 안쪽을,
// 아니면 값 전체를 쓴다. 닫는 따옴표 뒤의 인자는 무시한다.
func runCommandPath(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) {
		rest := value[1:]
		if end := strings.Index(rest, `"`); end >= 0 {
			return rest[:end]
		}
		return rest
	}
	return value
}

// runValueMatchesExecutable은 Run 값이 exePath를 실행하는지 판단한다. 비교할 때 따옴표,
// 대소문자, 불필요한 경로 요소는 무시한다.
func runValueMatchesExecutable(value, exePath string) bool {
	got := runCommandPath(value)
	if got == "" || exePath == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(got), filepath.Clean(exePath))
}

// IsAutoStartEnabled는 HKCU Run이 이 실행 파일을 실행하는지 돌려준다. 현재 값 이름과 이전 값 이름을
// 모두 본다. 다른 경로(예를 들어 예전 설치 위치)를 가리키는 값은 세지 않으며, 여기서는 아무것도
// 다시 쓰지 않는다.
func IsAutoStartEnabled() bool {
	exePath, err := os.Executable()
	if err != nil {
		return false
	}
	for _, name := range []string{runValueName, legacyRunValueName} {
		if value, ok := readRunValue(name); ok && runValueMatchesExecutable(value, exePath) {
			return true
		}
	}
	return false
}

// SetAutoStart는 Windows 로그인 때 CaptureAgent를 실행할지 정한다. 켜면 현재 값 이름 아래에
// 현재 실행 파일 경로를 쓰고 이전 값은 지우며, 끄면 둘 다 지운다.
func SetAutoStart(enable bool) error {
	var hKey uintptr
	subKey, err := syscall.UTF16PtrFromString(runKeyPath)
	if err != nil {
		return err
	}
	ret, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subKey)),
		0,
		keySetValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if ret != 0 {
		return fmt.Errorf("RegOpenKeyExW failed: code %d", ret)
	}
	defer procRegCloseKey.Call(hKey)

	if !enable {
		for _, name := range []string{runValueName, legacyRunValueName} {
			if err := deleteRunValue(hKey, name); err != nil {
				return err
			}
		}
		return nil
	}

	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	valName, err := syscall.UTF16PtrFromString(runValueName)
	if err != nil {
		return err
	}
	utf16Val, err := syscall.UTF16FromString(fmt.Sprintf(`"%s"`, exePath))
	if err != nil {
		return err
	}
	byteLen := uint32(len(utf16Val) * 2)
	ret, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&utf16Val[0])),
		uintptr(byteLen),
	)
	if ret != 0 {
		return fmt.Errorf("RegSetValueExW failed: code %d", ret)
	}
	return deleteRunValue(hKey, legacyRunValueName)
}

// deleteRunValue는 값 하나를 지운다. 값이 없어도 오류가 아니다.
func deleteRunValue(hKey uintptr, name string) error {
	valName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	ret, _, _ := procRegDeleteValueW.Call(hKey, uintptr(unsafe.Pointer(valName)))
	if ret != 0 && ret != errorFileNotFound {
		return fmt.Errorf("RegDeleteValueW(%s) failed: code %d", name, ret)
	}
	return nil
}

// readRunValue는 name 아래 저장된 문자열 값이 있으면 돌려준다.
func readRunValue(name string) (string, bool) {
	var hKey uintptr
	subKey, err := syscall.UTF16PtrFromString(runKeyPath)
	if err != nil {
		return "", false
	}
	ret, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subKey)),
		0,
		keyQueryValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if ret != 0 {
		return "", false
	}
	defer procRegCloseKey.Call(hKey)

	valName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var dataType, dataLen uint32
	ret, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&dataType)),
		0,
		uintptr(unsafe.Pointer(&dataLen)),
	)
	if ret != 0 || dataLen == 0 || (dataType != regSZ && dataType != regExpandSZ) {
		return "", false
	}
	buf := make([]uint16, dataLen/2+1)
	ret, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&dataType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&dataLen)),
	)
	if ret != 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}
