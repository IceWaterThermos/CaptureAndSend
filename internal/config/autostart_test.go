//go:build windows

package config

import (
	"os"
	"syscall"
	"testing"
	"unsafe"
)

func TestRunCommandPath(t *testing.T) {
	cases := map[string]string{
		`"C:\Apps\CaptureAgent.exe"`:           `C:\Apps\CaptureAgent.exe`,
		`  "C:\Apps\CaptureAgent.exe"  `:       `C:\Apps\CaptureAgent.exe`,
		`"C:\Program Files\X\a.exe" --console`: `C:\Program Files\X\a.exe`,
		`C:\Apps\CaptureAgent.exe`:             `C:\Apps\CaptureAgent.exe`,
		`"C:\Apps\unterminated.exe`:            `C:\Apps\unterminated.exe`,
		``:                                     ``,
	}
	for in, want := range cases {
		if got := runCommandPath(in); got != want {
			t.Errorf("runCommandPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunValueMatchesExecutable(t *testing.T) {
	exe := `C:\Users\Me\Apps\CaptureAgent\CaptureAgent.exe`
	match := []string{
		`"C:\Users\Me\Apps\CaptureAgent\CaptureAgent.exe"`,
		`"c:\users\me\apps\captureagent\CAPTUREAGENT.EXE"`,
		`C:\Users\Me\Apps\CaptureAgent\CaptureAgent.exe`,
		`"C:\Users\Me\Apps\CaptureAgent\.\CaptureAgent.exe"`,
		`"C:\Users\Me\Apps\CaptureAgent\CaptureAgent.exe" --console`,
	}
	for _, v := range match {
		if !runValueMatchesExecutable(v, exe) {
			t.Errorf("%q should match %q", v, exe)
		}
	}
	mismatch := []string{
		``,
		`""`,
		`"D:\Old\CaptureAgent.exe"`,
		`"C:\Users\Me\Apps\CaptureAgent\Other.exe"`,
		`"C:\Users\Me\Apps\CaptureAgent2\CaptureAgent.exe"`,
	}
	for _, v := range mismatch {
		if runValueMatchesExecutable(v, exe) {
			t.Errorf("%q must not match %q", v, exe)
		}
	}
	if runValueMatchesExecutable(`"C:\a.exe"`, "") {
		t.Error("an empty executable path must never match")
	}
}

// useTestRunKey는 Run 키 함수들이 전용 HKCU 하위 키를 보게 한다. 그래서 실제 Run 키와
// 설치된 CaptureAgent의 자동 시작 설정은 건드리지 않는다.
func useTestRunKey(t *testing.T) {
	t.Helper()
	const testKey = `Software\CaptureAgentConfigTest\Run`
	modAdv := syscall.NewLazyDLL("advapi32.dll")
	create := modAdv.NewProc("RegCreateKeyExW")
	deleteKey := modAdv.NewProc("RegDeleteKeyW")

	subKey, _ := syscall.UTF16PtrFromString(testKey)
	var hKey uintptr
	if ret, _, _ := create.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subKey)), 0, 0, 0, keySetValue|keyQueryValue, 0, uintptr(unsafe.Pointer(&hKey)), 0); ret != 0 {
		t.Skipf("cannot create test registry key: code %d", ret)
	}
	procRegCloseKey.Call(hKey)

	runKeyPath = testKey
	t.Cleanup(func() {
		runKeyPath = defaultRunKeyPath
		deleteKey.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subKey)))
		parent, _ := syscall.UTF16PtrFromString(`Software\CaptureAgentConfigTest`)
		deleteKey.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(parent)))
	})
}

func writeTestValue(t *testing.T, name, value string) {
	t.Helper()
	var hKey uintptr
	subKey, _ := syscall.UTF16PtrFromString(runKeyPath)
	if ret, _, _ := procRegOpenKeyExW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subKey)), 0, keySetValue, uintptr(unsafe.Pointer(&hKey))); ret != 0 {
		t.Fatalf("open test key: %d", ret)
	}
	defer procRegCloseKey.Call(hKey)
	valName, _ := syscall.UTF16PtrFromString(name)
	data, _ := syscall.UTF16FromString(value)
	if ret, _, _ := procRegSetValueExW.Call(hKey, uintptr(unsafe.Pointer(valName)), 0, regSZ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2)); ret != 0 {
		t.Fatalf("write %s: %d", name, ret)
	}
}

func TestAutoStartRegistryBehaviour(t *testing.T) {
	useTestRunKey(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	if IsAutoStartEnabled() {
		t.Fatal("empty key must report disabled")
	}

	// 이 실행 파일을 가리키는 이전 값은 켜진 것으로 본다. 다른 곳을 가리키는 값은 그렇지 않다.
	writeTestValue(t, legacyRunValueName, `"`+exe+`"`)
	if !IsAutoStartEnabled() {
		t.Fatal("legacy value with the current path should count as enabled")
	}
	writeTestValue(t, legacyRunValueName, `"D:\Elsewhere\old.exe"`)
	if IsAutoStartEnabled() {
		t.Fatal("legacy value with another path must not count as enabled")
	}
	writeTestValue(t, runValueName, `"D:\Elsewhere\new.exe"`)
	if IsAutoStartEnabled() {
		t.Fatal("current value with another path must not count as enabled")
	}

	// 켜면 현재 경로를 새 이름으로 쓰고 이전 값은 지운다.
	if err := SetAutoStart(true); err != nil {
		t.Fatalf("SetAutoStart(true): %v", err)
	}
	if v, ok := readRunValue(runValueName); !ok || !runValueMatchesExecutable(v, exe) {
		t.Fatalf("value %q not written for current exe", v)
	}
	if _, ok := readRunValue(legacyRunValueName); ok {
		t.Fatal("legacy value must be removed when enabling")
	}
	if !IsAutoStartEnabled() {
		t.Fatal("expected enabled after SetAutoStart(true)")
	}

	// 끄면 두 이름을 모두 지운다. 한쪽만 있어도 마찬가지다.
	writeTestValue(t, legacyRunValueName, `"`+exe+`"`)
	if err := SetAutoStart(false); err != nil {
		t.Fatalf("SetAutoStart(false): %v", err)
	}
	if _, ok := readRunValue(runValueName); ok {
		t.Fatal("current value must be removed when disabling")
	}
	if _, ok := readRunValue(legacyRunValueName); ok {
		t.Fatal("legacy value must be removed when disabling")
	}
	if err := SetAutoStart(false); err != nil {
		t.Fatalf("disabling twice must not fail: %v", err)
	}
}
