//go:build darwin && guitest

// Package macguitest는 맥 화면 테스트(빌드 태그 guitest)가 함께 쓰는 도구다.
//
// 화면 테스트는 창 서버에 붙어야 하므로 SSH에서 바로 돌릴 수 없다. build/macos/guitest.sh가 테스트 바이너리를
// 앱 번들로 감싸 로그인 세션에서 띄운다. 실제 키보드와 마우스는 쓰지 않고, 이 프로세스 안에서 이벤트를 만들어
// 창에 바로 보낸다. 그래서 다른 앱에는 입력이 가지 않고, 화면이 잠겨 있어도 돈다.
//
// TestMain에서 Main(또는 MainFunc)을 부르면 메인 스레드는 실행 루프를 돌리고 테스트는 다른 고루틴에서 돈다.
// 이 패키지의 함수는 테스트 고루틴에서 부르며, AppKit을 건드리는 일은 안에서 메인 스레드로 넘긴다.
//
// 사용자 클립보드를 건드리지 않도록, guitest 빌드의 캡처 창은 일반 클립보드 대신 이름 붙인 테스트 클립보드에
// 복사한다(ClearPasteboard, PasteboardPNG가 읽는 곳).
package macguitest

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
#include "guitest_darwin.h"
*/
import "C"

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// AppKit은 메인 스레드에서만 쓸 수 있다. init에서 고정하면 TestMain이 메인 스레드에서 돈다.
func init() {
	runtime.LockOSThread()
}

var (
	outDir     = flag.String("guitest.out", "", "directory to write window snapshots (PNG) to")
	statusFile = flag.String("guitest.status", "", "file to write the test exit code to")
)

// Main은 TestMain에서 부른다. NSApplication을 만들어 메인 스레드에서 돌리고, 테스트가 끝나면 그 결과로
// 프로세스를 끝낸다.
func Main(m *testing.M) {
	MainFunc(m, func() {
		C.mgtInitApp()
		C.mgtRunApp()
	}, func() {
		C.mgtStopApp()
	})
}

// MainFunc은 자체 실행 루프를 가진 코드(macapp.App.Run 등)를 시험할 때 쓴다. run은 메인 스레드에서
// NSApplication을 만들고 실행 루프를 돌리다가 stop이 불리면 돌아와야 한다. stop은 테스트가 끝난 뒤
// 테스트 고루틴에서 한 번 불린다. -guitest.status를 주면 끝낼 때 종료 코드를 그 파일에 쓴다. 테스트가 PASS를
// 출력한 뒤 비정상으로 끝나도 실행 스크립트가 알아챌 수 있다.
func MainFunc(m *testing.M, run, stop func()) {
	done := make(chan int, 1)
	go func() {
		code := m.Run()
		done <- code
		stop()
	}()
	run()
	code := <-done
	C.mgtReleasePasteboard()
	if *statusFile != "" {
		if err := os.WriteFile(*statusFile, []byte(fmt.Sprintf("%d\n", code)), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "macguitest: %v\n", err)
			code = 1
		}
	}
	os.Exit(code)
}

var (
	fnMu   sync.Mutex
	fns    = make(map[uintptr]func())
	lastFn uintptr
)

// OnMain은 fn을 메인 스레드에서 실행하고 끝날 때까지 기다린다. fn 안에서 난 패닉은 부른 고루틴에서 다시 낸다.
// fn 안에서 t.Fatal 같은 testing 함수를 부르지 않는다. 메인 스레드에서 runtime.Goexit가 불리면 프로세스가
// 멈추므로 값을 밖으로 꺼내 확인한다.
func OnMain(fn func()) {
	var panicked any
	wrapped := func() {
		defer func() {
			panicked = recover()
		}()
		fn()
	}
	fnMu.Lock()
	lastFn++
	h := lastFn
	fns[h] = wrapped
	fnMu.Unlock()
	C.mgtRunOnMain(C.uintptr_t(h))
	fnMu.Lock()
	delete(fns, h)
	fnMu.Unlock()
	if panicked != nil {
		panic(panicked)
	}
}

//export mgtGoRun
func mgtGoRun(h C.uintptr_t) {
	fnMu.Lock()
	fn := fns[uintptr(h)]
	fnMu.Unlock()
	if fn != nil {
		fn()
	}
}

// Rect는 Cocoa 전역 좌표(주 화면 왼쪽 아래가 원점, y는 위로, 포인트)의 사각형이다.
type Rect struct {
	X, Y, W, H float64
}

func (r Rect) String() string {
	return fmt.Sprintf("(%g, %g, %g×%g)", r.X, r.Y, r.W, r.H)
}

// Window는 이 앱의 창 하나다.
type Window struct {
	Number  int
	Frame   Rect
	Level   int
	Visible bool
	Key     bool
	Class   string // Objective-C 클래스 이름
}

// Screen은 화면 하나다. Screens()의 첫 화면이 주 화면이다.
type Screen struct {
	Frame   Rect
	Visible Rect // 메뉴 막대와 Dock을 뺀 영역
	Scale   float64
}

// 창 레벨. AppKit의 NSWindowLevel 값이다.
const (
	LevelNormal      = 0
	LevelFloating    = 3
	LevelScreenSaver = 1000
)

// Windows는 이 앱의 창을 모두 돌려준다. 닫혔지만 아직 놓아주지 않은 창은 Visible이 false다.
func Windows() []Window {
	var out []Window
	OnMain(func() {
		var buf [64]C.MGTWindow
		n := int(C.mgtWindows(&buf[0], C.int(len(buf))))
		for _, w := range buf[:n] {
			out = append(out, Window{
				Number:  int(w.number),
				Frame:   Rect{float64(w.x), float64(w.y), float64(w.w), float64(w.h)},
				Level:   int(w.level),
				Visible: w.visible != 0,
				Key:     w.key != 0,
				Class:   C.GoString(&w.cls[0]),
			})
		}
	})
	return out
}

// VisibleWindows는 화면에 떠 있는 창 가운데 클래스 이름이 class인 것만 돌려준다.
func VisibleWindows(class string) []Window {
	var out []Window
	for _, w := range Windows() {
		if w.Visible && w.Class == class {
			out = append(out, w)
		}
	}
	return out
}

// Screens는 화면을 NSScreen.screens 순서로 돌려준다.
func Screens() []Screen {
	var out []Screen
	OnMain(func() {
		var buf [16]C.MGTScreen
		n := int(C.mgtScreens(&buf[0], C.int(len(buf))))
		for _, s := range buf[:n] {
			out = append(out, Screen{
				Frame:   Rect{float64(s.x), float64(s.y), float64(s.w), float64(s.h)},
				Visible: Rect{float64(s.vx), float64(s.vy), float64(s.vw), float64(s.vh)},
				Scale:   float64(s.scale),
			})
		}
	})
	return out
}

// MouseKind는 Mouse가 만드는 이벤트 종류다.
type MouseKind int

const (
	LeftDown MouseKind = iota
	LeftUp
	LeftDragged
	RightDown
	RightUp
)

// Modifier는 키보드 보조 키다.
type Modifier int

const (
	Shift   Modifier = 1
	Option  Modifier = 4
	Command Modifier = 8
)

// Mouse는 창 num의 내용 영역 안의 점 (x, y)(내용 왼쪽 위가 원점, y는 아래로, 포인트)에 마우스 이벤트를
// 보낸다. 창이 없으면 false다. 이벤트는 창에 바로 가므로 추적 영역(마우스 진입·이동)은 거치지 않는다. 닫은 창은
// 창 객체가 남아 true를 돌려주어도 macOS가 이벤트를 뷰로 보내지 않는다.
func Mouse(num int, kind MouseKind, x, y float64, clicks int, mods Modifier) bool {
	ok := false
	OnMain(func() {
		ok = C.mgtMouse(C.int(num), C.int(kind), C.double(x), C.double(y), C.int(clicks), C.int(mods)) != 0
	})
	return ok
}

// Click은 왼쪽 버튼을 (x, y)에서 clicks번째로 눌렀다 뗀다. 더블클릭은 clicks 1, 2로 두 번 부른다.
func Click(num int, x, y float64, clicks int) bool {
	return Mouse(num, LeftDown, x, y, clicks, 0) && Mouse(num, LeftUp, x, y, clicks, 0)
}

// Drag는 (x0, y0)에서 눌러 steps번에 나눠 (x1, y1)까지 끈 뒤 뗀다.
func Drag(num int, x0, y0, x1, y1 float64, steps int) bool {
	if steps < 1 {
		steps = 1
	}
	if !Mouse(num, LeftDown, x0, y0, 1, 0) {
		return false
	}
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		if !Mouse(num, LeftDragged, x0+(x1-x0)*f, y0+(y1-y0)*f, 1, 0) {
			return false
		}
	}
	return Mouse(num, LeftUp, x1, y1, 1, 0)
}

// 자주 쓰는 가상 키 코드.
const (
	KeyEscape = 53
	KeyA      = 0
	KeyC      = 8
	KeyE      = 14
	KeyO      = 31
	KeyR      = 15
	KeyW      = 13
	KeyY      = 16
	KeyZ      = 6
	Key1      = 18
	Key2      = 19
	Key3      = 20
)

// Key는 키를 눌렀다 떼는 이벤트를 창 num에 보낸다. chars는 그 키가 내는 글자다(보조 키를 무시한 글자).
func Key(num int, keyCode int, chars string, mods Modifier) bool {
	return sendKey(num, keyCode, chars, mods, 0)
}

// RepeatKey는 키를 누르고 있을 때 오는 반복 입력을 창 num에 보낸다.
func RepeatKey(num int, keyCode int, chars string, mods Modifier) bool {
	return sendKey(num, keyCode, chars, mods, 1)
}

func sendKey(num int, keyCode int, chars string, mods Modifier, repeat C.int) bool {
	ok := false
	OnMain(func() {
		cs := C.CString(chars)
		defer C.free(unsafe.Pointer(cs))
		ok = C.mgtKey(C.int(num), C.int(keyCode), cs, C.int(mods), repeat) != 0
	})
	return ok
}

// Snapshot은 창 num의 내용 뷰를 그려 돌려준다. 픽셀 크기는 뷰 크기 × 화면 배율이고 알파는 미리 곱해져 있다.
// layer가 true이면 뷰의 레이어를 그린다(layer.contents로 그리는 뷰). 화면에 합성된 모습(창 그림자, 둥근
// 모서리 자르기)은 들어가지 않는다.
func Snapshot(num int, layer bool) (*image.RGBA, error) {
	var img *image.RGBA
	OnMain(func() {
		var pix *C.uint8_t
		var w, h C.int
		useLayer := 0
		if layer {
			useLayer = 1
		}
		if C.mgtSnapshot(C.int(num), C.int(useLayer), &pix, &w, &h) == 0 {
			return
		}
		defer C.free(unsafe.Pointer(pix))
		img = image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
		copy(img.Pix, unsafe.Slice((*byte)(unsafe.Pointer(pix)), int(w)*int(h)*4))
	})
	if img == nil {
		return nil, fmt.Errorf("macguitest: cannot snapshot window %d", num)
	}
	return img, nil
}

// SavePNG는 -guitest.out 폴더에 img를 <테스트 이름>-<name>.png로 저장한다. 폴더를 정하지 않았으면 저장하지 않는다.
func SavePNG(t testing.TB, name string, img image.Image) {
	t.Helper()
	if *outDir == "" || img == nil {
		return
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		t.Errorf("macguitest: %v", err)
		return
	}
	file := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name() + "-" + name + ".png")
	f, err := os.Create(filepath.Join(*outDir, file))
	if err != nil {
		t.Errorf("macguitest: %v", err)
		return
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Errorf("macguitest: encode %s: %v", file, err)
	}
}

// ClearPasteboard는 테스트 클립보드를 비운다.
func ClearPasteboard() {
	OnMain(func() {
		C.mgtClearPasteboard()
	})
}

// PasteboardPNG는 테스트 클립보드의 PNG 데이터를 돌려준다. 없으면 nil이다.
func PasteboardPNG() []byte {
	var out []byte
	OnMain(func() {
		var buf *C.uint8_t
		var n C.int
		if C.mgtPasteboardPNG(&buf, &n) == 0 {
			return
		}
		defer C.free(unsafe.Pointer(buf))
		out = C.GoBytes(unsafe.Pointer(buf), n)
	})
	return out
}

// AppIsActive는 이 앱이 맨 앞 앱인지 알려 준다. 화면이 잠겨 있으면 앱을 앞으로 가져와도 false일 수 있다.
func AppIsActive() bool {
	active := false
	OnMain(func() {
		active = C.mgtAppIsActive() != 0
	})
	return active
}

// Settle은 메인 스레드가 쌓인 일(비동기 블록, 타이머, 다시 그리기)을 처리하도록 d만큼 기다린다.
func Settle(d time.Duration) {
	time.Sleep(d)
	OnMain(func() {})
}

// WaitUntil은 cond가 참이 될 때까지 최대 timeout 동안 기다린다. cond는 메인 스레드에서 부른다.
// 시간 안에 참이 되지 않으면 what을 넣어 테스트를 실패시킨다.
func WaitUntil(t testing.TB, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok := false
		OnMain(func() {
			ok = cond()
		})
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("macguitest: timed out after %v waiting for %s", timeout, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// PrimaryHeight는 주 화면 높이다. Quartz 좌표(왼쪽 위 원점) y와 Cocoa 좌표 y를 바꿀 때 쓴다.
func PrimaryHeight() float64 {
	s := Screens()
	if len(s) == 0 {
		return 0
	}
	return s[0].Frame.H
}

// QuartzRect는 Cocoa 전역 사각형을 Quartz 전역 사각형(왼쪽 위 원점, y는 아래로)으로 바꾼다.
func QuartzRect(r Rect) Rect {
	return Rect{X: r.X, Y: PrimaryHeight() - r.Y - r.H, W: r.W, H: r.H}
}
