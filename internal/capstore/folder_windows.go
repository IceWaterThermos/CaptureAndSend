//go:build windows

package capstore

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	modShell32 = syscall.NewLazyDLL("shell32.dll")
	modOle32   = syscall.NewLazyDLL("ole32.dll")
	modShlwapi = syscall.NewLazyDLL("shlwapi.dll")

	procSHGetKnownFolderPath = modShell32.NewProc("SHGetKnownFolderPath")
	procShellExecuteW        = modShell32.NewProc("ShellExecuteW")
	procCoTaskMemFree        = modOle32.NewProc("CoTaskMemFree")
	procAssocQueryStringW    = modShlwapi.NewProc("AssocQueryStringW")
)

// folderIDPictures는 FOLDERID_Pictures {33E28130-4E1E-4676-835A-98395C3BC3BB}이다.
var folderIDPictures = syscall.GUID{
	Data1: 0x33E28130,
	Data2: 0x4E1E,
	Data3: 0x4676,
	Data4: [8]byte{0x83, 0x5A, 0x98, 0x39, 0x5C, 0x3B, 0xC3, 0xBB},
}

const swShowNormal = 1

// DefaultBase는 사용자 사진 폴더 아래 CaptureAgent 폴더의 경로를 돌려준다. 사진 폴더를 다른 곳으로
// 옮겼으면 옮긴 위치를 따른다.
func DefaultBase() string {
	return filepath.Join(picturesDir(), "CaptureAgent")
}

func picturesDir() string {
	var p *uint16
	hr, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&folderIDPictures)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if p != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	}
	if hr == 0 && p != nil {
		if dir := utf16PtrToString(p); dir != "" {
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Pictures")
	}
	return os.TempDir()
}

func utf16PtrToString(p *uint16) string {
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

const (
	assocfInitIgnoreUnknown = 0x00000400 // 연결이 없을 때 셸이 쓰는 "앱 선택" 클래스(HKCR\Unknown)를 연결로 치지 않는다
	assocstrExecutable      = 2
	assocstrDelegateExecute = 18 // 실행 파일 대신 COM 개체로 여는 앱(사진 앱 같은 Store 앱)
)

// OpenConfigFile은 설정 파일 path를 .json 파일에 연결된 앱으로 연다. 연결된 앱이 없거나 그 앱으로 열지
// 못하면 메모장으로 연다. 앱을 켠 뒤 파일을 지웠으면 기본값으로 다시 만든다.
func OpenConfigFile(path string) error {
	if err := writeDefaultConfig(path); err != nil {
		return fmt.Errorf("couldn't create %s: %v", ConfigFileName, err)
	}
	// 연결이 없는 확장자도 ShellExecute는 실패하지 않고 "앱 선택" 창을 띄운다. 그래서 먼저 연결을 확인한다.
	if hasOpenApp(filepath.Ext(path)) {
		err := shellOpen(path, "")
		if err == nil {
			return nil
		}
		log.Printf("[capstore] %s 파일을 연결된 앱으로 열지 못해 메모장으로 연다: %v", ConfigFileName, err)
	}
	if err := shellOpen("notepad.exe", syscall.EscapeArg(path)); err != nil {
		return fmt.Errorf("couldn't open %s: %v", ConfigFileName, err)
	}
	return nil
}

// hasOpenApp은 확장자 ext의 파일을 "open" 동작으로 여는 앱이 연결되어 있는지 알려 준다. 실행 파일로 여는 앱과
// COM 개체(DelegateExecute)로 여는 Store 앱을 모두 연결로 본다.
func hasOpenApp(ext string) bool {
	e, err := syscall.UTF16PtrFromString(ext)
	if err != nil {
		return false
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	for _, kind := range []uintptr{assocstrExecutable, assocstrDelegateExecute} {
		var buf [1024]uint16
		n := uint32(len(buf))
		hr, _, _ := procAssocQueryStringW.Call(assocfInitIgnoreUnknown, kind,
			uintptr(unsafe.Pointer(e)), uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if uint32(hr) == 0 && buf[0] != 0 {
			return true
		}
	}
	return false
}

// shellOpen은 file을 "open" 동작으로 연다. params는 file이 프로그램일 때 넘길 인자다.
func shellOpen(file, params string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	f, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	var p *uint16
	if params != "" {
		if p, err = syscall.UTF16PtrFromString(params); err != nil {
			return err
		}
	}
	ret, _, callErr := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(p)), 0, swShowNormal)
	if ret <= 32 {
		if errno, ok := callErr.(syscall.Errno); ok && errno != 0 {
			return errno
		}
		return fmt.Errorf("shell error %d", ret)
	}
	return nil
}

// OpenFolder는 지금 리프레쉬 폴더를, 아직 없으면 보관 폴더를 탐색기로 연다.
func (s *Store) OpenFolder() error {
	dir, err := s.FolderToOpen()
	if err != nil {
		return err
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(path)), 0, 0, swShowNormal)
	if ret <= 32 {
		return fmt.Errorf("couldn't open %s: %v", dir, callErr)
	}
	return nil
}
