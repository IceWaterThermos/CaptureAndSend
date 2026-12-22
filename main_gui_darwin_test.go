//go:build darwin && guitest

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/capstore"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macapp"
	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macrecorder"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

// 이 파일은 appController가 메뉴 막대 앱, 캡처 창, 저장소를 잇는 흐름을 실제 로그인 세션에서 시험하는
// 화면 테스트다. build/macos/guitest.sh로 돌린다. 모든 테스트가 앱 하나와 임시 HOME 하나를 함께 쓴다.
//
// 화면 기록 권한 창이 뜨지 않도록 영역 선택 오버레이는 열지 않는다. 영역을 고른 결과는 onRegionSelected에 만든 그림을,
// onVideoRegionSelected에 영역을 직접 넣어 흉내 내고, 녹화할 장면도 테스트가 만들어 넣는다. Finder와 편집기를 여는 메뉴 명령도 부르지 않는다. 로그인
// 항목은 guitest 빌드의 가짜를 쓰므로 실제 로그인 항목은 바뀌지 않고 시스템 설정도 열리지 않는다.

const (
	viewerClass = "MVPanel"
	cardClass   = "MRCardPanel"
	recBarClass = "MRHUDPanel"
)

var (
	// testHome은 이 테스트가 HOME으로 쓰는 임시 폴더다. 설정 파일과 캡처 폴더가 이 아래에 생긴다.
	testHome string
	ctrl     *appController
)

func TestMain(m *testing.M) {
	// HOME을 다른 어떤 일보다 먼저 바꾼다. 설정 파일(~/Library/Application Support)과 캡처 폴더(~/Pictures)가
	// 사용자 파일이 아니라 임시 폴더에 생기게 한다.
	home, err := os.MkdirTemp("", "captureagent-guitest-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "guitest:", err)
		os.Exit(1)
	}
	testHome = home
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "guitest:", err)
		os.Exit(1)
	}

	// main()과 같이 연결하되 단축키는 오버레이(화면 기록 권한 요청)를 열지 않도록 아무것도 하지 않는다.
	ctrl = &appController{}
	ctrl.app = macapp.New(macapp.Callbacks{
		OnReady:       ctrl.onReady,
		OnHotkey:      func() {},
		GetMenuState:  ctrl.getMenuState,
		OnMenuCommand: ctrl.onMenuCommand,
		OnExit:        ctrl.onExit,
	}, menuBarIconPNG())

	macguitest.MainFunc(m, func() {
		if err := ctrl.app.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "guitest: menu bar app failed:", err)
		}
	}, func() {
		// Quit 뒤에는 프로세스가 곧 끝나므로 임시 폴더를 먼저 지운다.
		_ = os.RemoveAll(home)
		ctrl.app.Quit()
	})
}

// --- 도우미 ---

// patternShot은 위치와 방향이 색에 드러나는 그림을 만든다. seed가 다르면 그림도 달라 저장된 파일이 어느
// 캡처에서 왔는지 알 수 있다.
func patternShot(w, h int, scale, x, y float64, seed int) *maccapture.Shot {
	pix := make([]byte, w*h*4)
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			o := (py*w + px) * 4
			pix[o] = uint8(px*3 + seed)
			pix[o+1] = uint8(py*5 + seed*7)
			pix[o+2] = uint8(px + py*2 + seed*13)
			pix[o+3] = 255
		}
	}
	return &maccapture.Shot{X: x, Y: y, Scale: scale, Width: w, Height: h, Pixels: pix, CapturedAt: time.Now()}
}

func encodeShot(t *testing.T, s *maccapture.Shot) []byte {
	t.Helper()
	img := &image.NRGBA{Pix: s.Pixels, Stride: s.Width * 4, Rect: image.Rect(0, 0, s.Width, s.Height)}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return buf.Bytes()
}

func menuState() macapp.MenuState {
	var st macapp.MenuState
	macguitest.OnMain(func() { st = ctrl.getMenuState() })
	return st
}

func viewerWindows() []macguitest.Window {
	return macguitest.VisibleWindows(viewerClass)
}

func waitViewerWindows(t *testing.T, n int) {
	t.Helper()
	macguitest.WaitUntil(t, 3*time.Second, fmt.Sprintf("%d capture windows", n), func() bool {
		return len(viewerWindows()) == n
	})
}

// freshStart는 앞 테스트가 남긴 창과 번호를 지우고 처음 상태로 되돌린 뒤 확인한다.
func freshStart(t *testing.T) {
	t.Helper()
	macguitest.OnMain(ctrl.resetNumbering)
	waitViewerWindows(t, 0)
	waitRecordingEnd(t, 0)
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 1 {
		t.Fatalf("after resetNumbering: open=%d next=%d, want 0 and 1", st.OpenCount, st.NextNumber)
	}
}

// selectRegions는 영역 선택이 끝난 것처럼 그림을 차례로 넘긴다.
func selectRegions(shots ...*maccapture.Shot) {
	macguitest.OnMain(func() {
		for _, s := range shots {
			ctrl.onRegionSelected(s)
		}
	})
}

// videoRegion은 선택을 끝낸 녹화 영역이다.
func videoRegion(w, h int) maccapture.Region {
	return maccapture.Region{
		DisplayID: 1, X: 320, Y: 280, W: float64(w), H: float64(h),
		PixelX: 320, PixelY: 280, PixelW: w, PixelH: h, Scale: 1,
	}
}

// startRecording은 녹화할 영역을 고른 것처럼 넘겨 녹화를 시작하고 첫 장면이 올 때까지 기다린다.
func startRecording(t *testing.T) {
	t.Helper()
	const w, h = 160, 100
	img := &image.RGBA{Pix: patternShot(w, h, 1, 0, 0, 21).Pixels, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	macguitest.OnMain(func() {
		macrecorder.GTSetSource(img, 0)
		ctrl.onVideoRegionSelected(videoRegion(w, h))
	})
	macguitest.WaitUntil(t, 5*time.Second, "the first frame", func() bool {
		var started bool
		macguitest.OnMain(func() { started = ctrl.recMgr.GTStarted() })
		return started
	})
	if len(macguitest.VisibleWindows(recBarClass)) != 1 {
		t.Error("the recording bar is not shown")
	}
	if !menuState().Recording {
		t.Fatal("the menu state does not say that a recording is running")
	}
}

// waitRecordingEnd는 녹화가 끝나 멈춤 막대가 사라지고 영상 카드가 cards개가 될 때까지 기다린다.
func waitRecordingEnd(t *testing.T, cards int) {
	t.Helper()
	macguitest.WaitUntil(t, 10*time.Second, fmt.Sprintf("the recording to end with %d cards", cards), func() bool {
		return !menuState().Recording && len(macguitest.VisibleWindows(recBarClass)) == 0 &&
			len(macguitest.VisibleWindows(cardClass)) == cards
	})
}

// checkNoTempClips는 임시 녹화 폴더에 남은 파일이 없는지 본다.
func checkNoTempClips(t *testing.T) {
	t.Helper()
	dir := recorder.RecordingsDirPath()
	if !strings.HasPrefix(dir, testHome) {
		t.Fatalf("the temporary recordings folder %s is not in the test home", dir)
	}
	macguitest.WaitUntil(t, 3*time.Second, "temporary recordings to be removed", func() bool {
		return len(listDir(t, dir)) == 0
	})
}

func openMenuItem(t *testing.T, cmd int) macapp.MenuItem {
	t.Helper()
	var (
		item macapp.MenuItem
		ok   bool
	)
	macguitest.OnMain(func() { item, ok = macapp.GTOpenMenuItem(cmd, 300*time.Millisecond) })
	if !ok {
		t.Fatalf("the menu has no item with command %d", cmd)
	}
	return item
}

var sessionDirRe = regexp.MustCompile(`^\d{8}_\d{6}(_\d+)?$`)

// waitSaved는 지금 리프레쉬 폴더에 캡처 id의 파일이 생길 때까지 기다리고 그 폴더를 돌려준다.
func waitSaved(t *testing.T, id int) string {
	t.Helper()
	base := ctrl.store.Base()
	deadline := time.Now().Add(5 * time.Second)
	for {
		dir, err := ctrl.store.FolderToOpen()
		if err != nil {
			t.Fatalf("FolderToOpen: %v", err)
		}
		if dir != base {
			if _, err := os.Stat(filepath.Join(dir, capstore.ItemFileName(id, "png"))); err == nil {
				return dir
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("capture #%d was not saved within 5s (current folder %s)", id, dir)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// checkSessionDir는 폴더가 임시 HOME의 Pictures/CaptureAgent 바로 아래에 있고 이름이 첫 저장 시각인지 확인한다.
func checkSessionDir(t *testing.T, dir string) {
	t.Helper()
	wantBase := filepath.Join(testHome, "Pictures", "CaptureAgent")
	if filepath.Dir(dir) != wantBase {
		t.Errorf("refresh folder %s is not directly under %s", dir, wantBase)
	}
	name := filepath.Base(dir)
	if !sessionDirRe.MatchString(name) {
		t.Fatalf("refresh folder name %q does not look like YYYYMMDD_HHMMSS", name)
	}
	at, err := time.ParseInLocation("20060102_150405", name[:15], time.Local)
	if err != nil {
		t.Fatalf("refresh folder name %q: %v", name, err)
	}
	if d := time.Since(at); d < -time.Minute || d > time.Minute {
		t.Errorf("refresh folder %q is named %v away from now, want the time of the first save", name, d)
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func wantFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	got := listDir(t, dir)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("files in %s = %v, want %v", dir, got, want)
	}
}

// checkSavedPNG는 파일이 PNG이고 shot의 원본 픽셀과 한 픽셀도 다르지 않은지 확인한다.
func checkSavedPNG(t *testing.T, path string, shot *maccapture.Shot) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Errorf("%v", err)
		return
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Errorf("%s is not a PNG: %v", path, err)
		return
	}
	if b := img.Bounds(); b.Dx() != shot.Width || b.Dy() != shot.Height {
		t.Errorf("%s is %dx%d, want %dx%d", path, b.Dx(), b.Dy(), shot.Width, shot.Height)
		return
	}
	bad := 0
	for y := 0; y < shot.Height; y++ {
		for x := 0; x < shot.Width; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			o := (y*shot.Width + x) * 4
			p := shot.Pixels[o : o+4]
			if uint8(r>>8) != p[0] || uint8(g>>8) != p[1] || uint8(b>>8) != p[2] || uint8(a>>8) != p[3] {
				if bad < 3 {
					t.Errorf("%s pixel (%d,%d) = [%d %d %d %d], want %v", path, x, y, r>>8, g>>8, b>>8, a>>8, p)
				}
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d of %d pixels differ from the captured pixels", path, bad, shot.Width*shot.Height)
	}
}

// --- 테스트 ---

// 시작하면 설정 파일이 기본값으로 생기고, 단축키가 등록되며, 캡처 창 관리자와 저장소가 준비된다.
// 다른 테스트가 상태를 바꾸기 전에 도는 첫 테스트다.
func TestGUIAppIsReadyAfterStart(t *testing.T) {
	// 메인 스레드가 실행 루프를 돌기 시작하면 Run이 OnReady를 끝낸 것이다. 첫 OnMain은 그때까지 기다린다.
	macguitest.OnMain(func() {})
	home, err := os.UserHomeDir()
	if err != nil || home != testHome {
		t.Fatalf("UserHomeDir = %q, %v; want the temporary %q", home, err, testHome)
	}
	cfgPath := filepath.Join(testHome, "Library", "Application Support", "CaptureAgent", capstore.ConfigFileName)
	if got := capstore.ConfigPath(); got != cfgPath {
		t.Fatalf("ConfigPath = %q, want %q", got, cfgPath)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("settings file was not created: %v", err)
	}
	if !bytes.Contains(raw, []byte(`"retention_days": 7`)) || !bytes.Contains(raw, []byte(`"folder": ""`)) {
		t.Errorf("settings file is not the defaults:\n%s", raw)
	}
	wantBase := filepath.Join(testHome, "Pictures", "CaptureAgent")
	if got, err := capstore.LoadOrCreateConfig(cfgPath, capstore.DefaultBase()); err != nil ||
		got.Base != wantBase || got.Retention != 7*24*time.Hour {
		t.Errorf("settings = %+v, %v; want base %s and 7 days", got, err, wantBase)
	}

	var (
		hasMgr, hasStore, hotkey bool
		base                     string
		retention                time.Duration
		st                       macapp.MenuState
	)
	macguitest.OnMain(func() {
		hasMgr = ctrl.viewerMgr != nil
		hasStore = ctrl.store != nil
		hotkey = ctrl.hotkeyRegistered
		retention = ctrl.retention
		if hasStore {
			base = ctrl.store.Base()
		}
		st = ctrl.getMenuState()
	})
	if !hasMgr || !hasStore {
		t.Fatalf("viewer manager ready=%v, store ready=%v", hasMgr, hasStore)
	}
	if !hotkey {
		t.Errorf("hotkey %s was not registered; another app may already hold it", macapp.HotkeyLabel)
	}
	if base != wantBase {
		t.Errorf("store base = %q, want %q", base, wantBase)
	}
	if retention != 7*24*time.Hour {
		t.Errorf("retention = %v, want 7 days", retention)
	}
	if st != (macapp.MenuState{OpenCount: 0, NextNumber: 1, HotkeyRegistered: true, LoginItem: macapp.LoginItemOff}) {
		t.Errorf("menu state = %+v, want no open captures, next #1, hotkey registered", st)
	}
	if n := len(viewerWindows()); n != 0 {
		t.Errorf("%d capture windows at start, want none", n)
	}
	if _, err := os.Stat(wantBase); err == nil {
		t.Errorf("%s exists before the first capture; the folder is made on the first save", wantBase)
	}
}

// 영역을 고르면 캡처 창이 뜨고 리프레쉬 폴더에 원본 픽셀 그대로 PNG가 저장된다.
func TestGUIRegionSelectedOpensWindowsAndSavesPNGs(t *testing.T) {
	freshStart(t)
	a := patternShot(120, 80, 2, 300, 300, 1)
	b := patternShot(90, 60, 1, 520, 360, 2)
	selectRegions(a, b)
	waitViewerWindows(t, 2)

	st := menuState()
	if st.OpenCount != 2 || st.NextNumber != 3 {
		t.Errorf("menu state open=%d next=%d, want 2 and 3", st.OpenCount, st.NextNumber)
	}
	for _, w := range viewerWindows() {
		if img, err := macguitest.Snapshot(w.Number, true); err == nil {
			macguitest.SavePNG(t, fmt.Sprintf("window-%d", w.Number), img)
		}
	}

	dir := waitSaved(t, 2)
	waitSaved(t, 1)
	checkSessionDir(t, dir)
	wantFiles(t, dir, "01.png", "02.png")
	checkSavedPNG(t, filepath.Join(dir, "01.png"), a)
	checkSavedPNG(t, filepath.Join(dir, "02.png"), b)
}

// 메뉴의 Close All은 창만 닫고 번호와 폴더는 이어 간다. Reset Numbering은 번호를 1로 되돌려 새 폴더에 저장한다.
func TestGUIMenuCloseAllAndResetNumber(t *testing.T) {
	freshStart(t)
	a := patternShot(100, 70, 2, 200, 250, 3)
	b := patternShot(80, 80, 2, 420, 250, 4)
	selectRegions(a, b)
	waitViewerWindows(t, 2)
	dir1 := waitSaved(t, 2)
	waitSaved(t, 1)

	macguitest.OnMain(func() { ctrl.onMenuCommand(macapp.CmdCloseAll) })
	waitViewerWindows(t, 0)
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 3 {
		t.Errorf("after Close All: open=%d next=%d, want 0 and 3", st.OpenCount, st.NextNumber)
	}

	// 닫은 뒤의 캡처는 같은 리프레쉬 폴더의 03.png가 된다.
	c := patternShot(60, 60, 1, 300, 400, 5)
	selectRegions(c)
	waitViewerWindows(t, 1)
	if dir := waitSaved(t, 3); dir != dir1 {
		t.Errorf("capture #3 went to %s, want the same refresh folder %s", dir, dir1)
	}
	wantFiles(t, dir1, "01.png", "02.png", "03.png")
	checkSavedPNG(t, filepath.Join(dir1, "01.png"), a)
	checkSavedPNG(t, filepath.Join(dir1, "02.png"), b)
	checkSavedPNG(t, filepath.Join(dir1, "03.png"), c)

	macguitest.OnMain(func() { ctrl.onMenuCommand(macapp.CmdResetNumber) })
	waitViewerWindows(t, 0)
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 1 {
		t.Errorf("after Reset Numbering: open=%d next=%d, want 0 and 1", st.OpenCount, st.NextNumber)
	}
	d := patternShot(70, 50, 2, 350, 300, 6)
	selectRegions(d)
	waitViewerWindows(t, 1)
	dir2 := waitSaved(t, 1)
	if dir2 == dir1 {
		t.Fatalf("capture after the reset went to the old refresh folder %s", dir1)
	}
	checkSessionDir(t, dir2)
	wantFiles(t, dir2, "01.png")
	checkSavedPNG(t, filepath.Join(dir2, "01.png"), d)
	// 이전 리프레쉬의 파일은 그대로 남는다.
	wantFiles(t, dir1, "01.png", "02.png", "03.png")
}

// 캡처 창의 Reset #1 버튼을 가짜 마우스 클릭으로 누르면 메뉴의 Reset Numbering과 같은 결과가 난다.
func TestGUIResetButtonOnCaptureWindow(t *testing.T) {
	freshStart(t)
	a := patternShot(120, 90, 2, 300, 300, 7)
	b := patternShot(100, 70, 2, 520, 320, 8)
	selectRegions(a, b)
	waitViewerWindows(t, 2)
	dir1 := waitSaved(t, 2)
	waitSaved(t, 1)

	wins := viewerWindows()
	w := wins[0]
	// 캡션 막대에는 [Reset #1] | [Rect] [Ellipse] [Arrow] | [Copy] [Pin] [Close]가 오른쪽에 붙어 놓인다. Close 32,
	// Pin 32, Copy 28, 구분선 7, 도구 28씩 셋, 구분선 7, Reset 28pt이므로 Reset 버튼의 가운데는 오른쪽 가장자리에서
	// 204pt, 위에서 15pt 자리다.
	if w.Frame.W < 262 {
		t.Fatalf("capture window is %v wide, too narrow for the Reset #1 button", w.Frame.W)
	}
	if !macguitest.Click(w.Number, w.Frame.W-204, 15, 1) {
		t.Fatal("click on the Reset #1 button was not delivered")
	}
	waitViewerWindows(t, 0)
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 1 {
		t.Errorf("after Reset #1: open=%d next=%d, want 0 and 1", st.OpenCount, st.NextNumber)
	}

	c := patternShot(90, 60, 1, 400, 320, 9)
	selectRegions(c)
	waitViewerWindows(t, 1)
	dir2 := waitSaved(t, 1)
	if dir2 == dir1 {
		t.Fatalf("capture after Reset #1 went to the old refresh folder %s", dir1)
	}
	wantFiles(t, dir2, "01.png")
	checkSavedPNG(t, filepath.Join(dir2, "01.png"), c)
	wantFiles(t, dir1, "01.png", "02.png")
	checkSavedPNG(t, filepath.Join(dir1, "01.png"), a)
	checkSavedPNG(t, filepath.Join(dir1, "02.png"), b)
}

// 크기가 0이거나 픽셀이 모자란 그림은 창으로 뜨지 않고 번호도 쓰지 않는다. onRegionSelected는 이 실패를
// 알림으로 알린다. guitest 빌드의 알림은 알림 센터를 쓰지 않고 로그에만 남으므로 그 경로를 그대로 지난다.
func TestGUIInvalidShotsOpenNoWindow(t *testing.T) {
	freshStart(t)
	bad := []*maccapture.Shot{
		{Scale: 2, Width: 0, Height: 40, Pixels: make([]byte, 0)},
		{Scale: 2, Width: 40, Height: 0},
		{Scale: 2, Width: 40, Height: 30, Pixels: make([]byte, 40*30*4-1)},
	}
	for _, s := range bad {
		macguitest.OnMain(func() { ctrl.onRegionSelected(s) })
	}
	var err error
	macguitest.OnMain(func() { _, err = ctrl.viewerMgr.Open(nil) })
	if err == nil {
		t.Error("Open(nil) succeeded, want an error")
	}
	macguitest.Settle(100 * time.Millisecond)
	if n := len(viewerWindows()); n != 0 {
		t.Errorf("%d capture windows after invalid shots, want none", n)
	}
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 1 {
		t.Errorf("after invalid shots: open=%d next=%d, want 0 and 1", st.OpenCount, st.NextNumber)
	}
	if dir, err := ctrl.store.FolderToOpen(); err != nil || dir != ctrl.store.Base() {
		t.Errorf("a refresh folder %s exists after invalid shots", dir)
	}
}

// 캡처 창에 주석을 그리면 저장한 그림이 주석이 든 그림으로 바뀌고, 실행 취소하면 원본으로 돌아온다. 그린 직후 창을
// 닫아도 주석은 저장된다.
func TestGUIAnnotationsReachTheSavedImage(t *testing.T) {
	freshStart(t)
	a := patternShot(400, 240, 1, 300, 250, 13)
	selectRegions(a)
	waitViewerWindows(t, 1)
	path := filepath.Join(waitSaved(t, 1), "01.png")
	checkSavedPNG(t, path, a)
	win := viewerWindows()[0]

	// 그림은 창의 (2, 62)에서 시작한다(테두리 2, 캡션 30, 도구 막대 32pt). 새 창은 사각형 도구로 시작하고 처음 색은
	// 빨강이다.
	draw := func() {
		t.Helper()
		if !macguitest.Drag(win.Number, 2+60, 62+40, 2+200, 62+140, 4) {
			t.Fatal("the drag was not delivered")
		}
	}
	red := annotate.Palette[0]
	annotated := func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return false
		}
		r, g, b, _ := img.At(130, 40).RGBA() // 사각형 윗변
		return uint8(r>>8) == red.R && uint8(g>>8) == red.G && uint8(b>>8) == red.B
	}

	draw()
	macguitest.WaitUntil(t, 5*time.Second, "the note to reach the saved image", annotated)
	macguitest.Key(win.Number, macguitest.KeyZ, "z", macguitest.Command)
	macguitest.WaitUntil(t, 5*time.Second, "the undo to reach the saved image", func() bool { return !annotated() })
	checkSavedPNG(t, path, a)

	draw()
	macguitest.Key(win.Number, macguitest.KeyW, "w", macguitest.Command)
	waitViewerWindows(t, 0)
	macguitest.WaitUntil(t, 5*time.Second, "the note drawn just before closing to be saved", annotated)
}

// logBuffer는 테스트가 도는 동안의 로그를 모은다. 여러 고루틴이 로그를 쓰므로 잠근다.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// take는 모은 로그를 돌려주고 비운다.
func (b *logBuffer) take() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.buf.String()
	b.buf.Reset()
	return s
}

// collectLogs는 테스트가 끝날 때까지 로그를 함께 모은다.
func collectLogs(t *testing.T) *logBuffer {
	logs := &logBuffer{}
	old := log.Writer()
	log.SetOutput(io.MultiWriter(old, logs))
	t.Cleanup(func() { log.SetOutput(old) })
	return logs
}

// chooseOpenAtLogin은 메뉴에서 자동 시작 항목을 고르고, 가짜 로그인 항목이 want만큼 불릴 때까지 기다린다.
func chooseOpenAtLogin(t *testing.T, want macapp.GTLoginCalls) {
	t.Helper()
	var ok bool
	macguitest.OnMain(func() { ok = macapp.GTChooseMenuItem(macapp.CmdAutoStart) })
	if !ok {
		t.Fatal("could not choose the open at login item")
	}
	macguitest.WaitUntil(t, 3*time.Second, fmt.Sprintf("login item calls %+v", want), func() bool {
		return macapp.GTLoginItemCalls() == want
	})
}

// 메뉴의 자동 시작 항목을 고르면 켜지고 다시 고르면 꺼지며, 켜져 있을 때 체크가 보인다. 시스템 설정에서 허용해야
// 하면 알리고 시스템 설정을 열려고 하며, 실패하면 오류를 알린다.
func TestGUIMenuTogglesOpenAtLogin(t *testing.T) {
	const (
		title         = "Open at Login"
		approvalTitle = "Open at Login (Allow in System Settings…)"
		approval      = "[notify] warning: Allow Open at Login: Turn on CaptureAgent under Login Items in System Settings."
		failure       = "[notify] warning: Open at Login Error: "
	)
	logs := collectLogs(t)
	t.Cleanup(func() {
		macguitest.OnMain(func() { macapp.GTSetLoginItem(macapp.GTLoginItem{State: macapp.LoginItemOff}) })
	})
	set := func(f macapp.GTLoginItem) {
		macguitest.OnMain(func() { macapp.GTSetLoginItem(f) })
		logs.take()
	}
	checkItem := func(name, wantTitle string, checked bool) {
		t.Helper()
		want := macapp.MenuItem{Title: wantTitle, Cmd: macapp.CmdAutoStart, Enabled: true, Checked: checked}
		if got := openMenuItem(t, macapp.CmdAutoStart); got != want {
			t.Errorf("%s: menu item = %+v, want %+v", name, got, want)
		}
	}

	// 켜고 끄기. 알림과 시스템 설정 열기는 없다.
	set(macapp.GTLoginItem{State: macapp.LoginItemOff})
	checkItem("off", title, false)
	chooseOpenAtLogin(t, macapp.GTLoginCalls{Register: 1})
	checkItem("after turning on", title, true)
	chooseOpenAtLogin(t, macapp.GTLoginCalls{Register: 1, Unregister: 1})
	checkItem("after turning off", title, false)
	if got := logs.take(); strings.Contains(got, "[notify]") || strings.Contains(got, "[login]") {
		t.Errorf("turning on and off logged a notification or an error:\n%s", got)
	}

	cases := []struct {
		name         string
		fake         macapp.GTLoginItem
		title        string // 고르기 전 메뉴 문구
		checked      bool   // 고르기 전 체크
		calls        macapp.GTLoginCalls
		afterTitle   string
		afterChecked bool
		wantApproval bool
		wantFailure  string // 오류 알림 본문. 없으면 ""
	}{
		{
			name:  "turned off in System Settings",
			fake:  macapp.GTLoginItem{State: macapp.LoginItemNeedsApproval},
			title: approvalTitle, calls: macapp.GTLoginCalls{OpenSettings: 1},
			afterTitle: approvalTitle, wantApproval: true,
		},
		{
			name:  "needs approval after registering",
			fake:  macapp.GTLoginItem{State: macapp.LoginItemOff, After: macapp.LoginItemNeedsApproval},
			title: title, calls: macapp.GTLoginCalls{Register: 1, OpenSettings: 1},
			afterTitle: approvalTitle, wantApproval: true,
		},
		{
			name: "registering fails and needs approval",
			fake: macapp.GTLoginItem{
				State: macapp.LoginItemOff, After: macapp.LoginItemNeedsApproval, Err: "Operation not permitted",
			},
			title: title, calls: macapp.GTLoginCalls{Register: 1, OpenSettings: 1},
			afterTitle: approvalTitle, wantApproval: true,
		},
		{
			name:  "registering fails",
			fake:  macapp.GTLoginItem{State: macapp.LoginItemOff, Err: "Operation not permitted"},
			title: title, calls: macapp.GTLoginCalls{Register: 1},
			afterTitle:  title,
			wantFailure: "Couldn't turn on open at login: Operation not permitted",
		},
		{
			name:  "unregistering fails",
			fake:  macapp.GTLoginItem{State: macapp.LoginItemOn, Err: "Operation not permitted"},
			title: title, checked: true, calls: macapp.GTLoginCalls{Unregister: 1},
			afterTitle: title, afterChecked: true,
			wantFailure: "Couldn't turn off open at login: Operation not permitted",
		},
	}
	for _, tc := range cases {
		set(tc.fake)
		checkItem(tc.name+" (before)", tc.title, tc.checked)
		chooseOpenAtLogin(t, tc.calls)
		got := logs.take()
		if strings.Contains(got, approval) != tc.wantApproval {
			t.Errorf("%s: approval notification = %v, want %v; log:\n%s", tc.name, !tc.wantApproval, tc.wantApproval, got)
		}
		if tc.wantFailure == "" && strings.Contains(got, failure) {
			t.Errorf("%s: unexpected error notification; log:\n%s", tc.name, got)
		}
		if tc.wantFailure != "" && !strings.Contains(got, failure+tc.wantFailure) {
			t.Errorf("%s: no error notification %q; log:\n%s", tc.name, tc.wantFailure, got)
		}
		if tc.fake.Err != "" && !strings.Contains(got, "[login] ") {
			t.Errorf("%s: the error was not logged with [login]; log:\n%s", tc.name, got)
		}
		checkItem(tc.name+" (after)", tc.afterTitle, tc.afterChecked)
	}
}

// 녹화할 영역을 고르면 녹화가 시작되고, 메뉴에서 멈추면 카드가 뜨며 영상이 스크린샷과 같은 리프레쉬 폴더에 저장된다.
// 번호는 고른 순서를 따르고, 카드를 닫아도 영상은 남는다.
func TestGUIVideoIsRecordedAndSaved(t *testing.T) {
	freshStart(t)
	selectRegions(patternShot(100, 70, 2, 200, 250, 14))
	startRecording(t)
	selectRegions(patternShot(90, 60, 1, 620, 250, 15))
	waitViewerWindows(t, 2)

	var opts maccapture.Options
	macguitest.OnMain(func() { opts = ctrl.overlayOptions(maccapture.ModeScreenshot) })
	if opts.InitialMode != maccapture.ModeScreenshot || opts.VideoAvailable || opts.VideoLimit != 15*time.Second {
		t.Errorf("overlay options while recording = %+v, want screenshot mode without video", opts)
	}
	want := macapp.MenuItem{Title: "Stop Video Recording", Cmd: macapp.CmdRecordVideo, Enabled: true}
	if got := openMenuItem(t, macapp.CmdRecordVideo); got != want {
		t.Errorf("menu item while recording = %+v, want %+v", got, want)
	}
	macguitest.OnMain(func() { macapp.GTChooseMenuItem(macapp.CmdRecordVideo) })
	waitRecordingEnd(t, 1)

	if st := menuState(); st.OpenCount != 3 || st.NextNumber != 4 {
		t.Errorf("menu state open=%d next=%d, want 3 and 4", st.OpenCount, st.NextNumber)
	}
	want.Title = "Record Region Video (15s)"
	if got := openMenuItem(t, macapp.CmdRecordVideo); got != want {
		t.Errorf("menu item after recording = %+v, want %+v", got, want)
	}
	macguitest.OnMain(func() { opts = ctrl.overlayOptions(maccapture.ModeVideo) })
	if opts.InitialMode != maccapture.ModeVideo || !opts.VideoAvailable {
		t.Errorf("overlay options after recording = %+v, want video mode", opts)
	}
	dir := waitSaved(t, 3)
	waitSaved(t, 1)
	wantFiles(t, dir, "01.png", "02.mp4", "03.png")
	checkNoTempClips(t)

	// 카드의 닫기 단추는 오른쪽 위의 32×30pt 자리다.
	w := macguitest.VisibleWindows(cardClass)[0]
	if !macguitest.Click(w.Number, w.Frame.W-16, 15, 1) {
		t.Fatal("the click on the card's close button was not delivered")
	}
	waitRecordingEnd(t, 0)
	if st := menuState(); st.OpenCount != 2 {
		t.Errorf("%d windows are open after closing the card, want 2", st.OpenCount)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "02.mp4"))
	if err != nil || len(raw) < 12 || string(raw[4:8]) != "ftyp" {
		t.Errorf("the saved clip is not an MP4 after closing its card (%d bytes, %v)", len(raw), err)
	}
}

// Close All과 Reset Numbering은 진행 중인 녹화를 취소하고 영상 카드도 닫는다. 이미 저장한 영상은 남는다.
func TestGUICloseAllAndResetCancelRecording(t *testing.T) {
	freshStart(t)
	startRecording(t)
	macguitest.OnMain(ctrl.startVideoRecord) // 녹화 중에는 멈추기만 한다
	waitRecordingEnd(t, 1)
	dir := savedClipDir(t, 1)

	startRecording(t)
	macguitest.OnMain(func() { ctrl.onMenuCommand(macapp.CmdCloseAll) })
	waitRecordingEnd(t, 0)
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 3 {
		t.Errorf("after Close All: open=%d next=%d, want 0 and 3", st.OpenCount, st.NextNumber)
	}

	startRecording(t)
	macguitest.OnMain(func() { ctrl.onMenuCommand(macapp.CmdResetNumber) })
	waitRecordingEnd(t, 0)
	if st := menuState(); st.OpenCount != 0 || st.NextNumber != 1 {
		t.Errorf("after Reset Numbering: open=%d next=%d, want 0 and 1", st.OpenCount, st.NextNumber)
	}
	wantFiles(t, dir, "01.mp4")
	checkNoTempClips(t)
}

// savedClipDir은 지금 리프레쉬 폴더에 영상 id가 있는지 보고 그 폴더를 돌려준다. 영상은 카드가 뜨기 전에 저장된다.
func savedClipDir(t *testing.T, id int) string {
	t.Helper()
	dir, err := ctrl.store.FolderToOpen()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, capstore.ItemFileName(id, "mp4"))); err != nil {
		t.Fatalf("clip #%d was not saved: %v", id, err)
	}
	return dir
}

// 녹화를 시작하지 못하거나 도중에 실패하면 이유를 알리고 카드를 띄우지 않는다.
func TestGUIRecordingFailuresAreReported(t *testing.T) {
	freshStart(t)
	logs := collectLogs(t)
	macguitest.OnMain(func() { ctrl.onVideoRegionSelected(videoRegion(5120, 2880)) })
	const failed = "[notify] warning: Recording Failed: "
	if got := logs.take(); !strings.Contains(got, failed+"Recording area is too large. Select a smaller region.") {
		t.Errorf("no notification for a region that is too large; log:\n%s", got)
	}

	macguitest.OnMain(func() {
		macrecorder.GTSetSource(nil, 100*time.Millisecond)
		ctrl.onVideoRegionSelected(videoRegion(160, 100))
	})
	waitRecordingEnd(t, 0)
	const broke = "[notify] warning: Recording Error: "
	if got := logs.take(); strings.Count(got, broke) != 1 {
		t.Errorf("want one notification for a recording that failed; log:\n%s", got)
	}
	if st := menuState(); st.OpenCount != 0 {
		t.Errorf("%d windows are open after failures, want none", st.OpenCount)
	}
	checkNoTempClips(t)
}

// onExit는 진행 중인 녹화를 취소하고, 임시 파일을 지운 뒤에 돌아온다.
func TestGUIExitCancelsRecording(t *testing.T) {
	freshStart(t)
	startRecording(t)
	macguitest.Settle(200 * time.Millisecond)
	var left []string
	macguitest.OnMain(func() {
		ctrl.onExit()
		entries, _ := os.ReadDir(recorder.RecordingsDirPath())
		for _, e := range entries {
			left = append(left, e.Name())
		}
	})
	if len(left) != 0 {
		t.Errorf("onExit left temporary recordings: %v", left)
	}
	waitRecordingEnd(t, 0)
}

// onExit는 창을 모두 닫고 아직 쓰지 않은 그림을 마저 저장하며 리프레쉬를 끝낸다.
func TestGUIExitClosesWindowsAndFlushesPendingImage(t *testing.T) {
	freshStart(t)
	a := patternShot(100, 80, 2, 300, 300, 10)
	selectRegions(a)
	waitViewerWindows(t, 1)
	dir1 := waitSaved(t, 1)

	// 고친 그림을 한 시간 뒤에 쓰도록 예약해 둔다. 종료가 기다리지 않고 바로 쓰는지 확인하려는 것이다.
	edited := patternShot(100, 80, 2, 300, 300, 99)
	editedPNG := encodeShot(t, edited)
	macguitest.OnMain(func() {
		ctrl.store.SaveImage(1, func() ([]byte, error) { return editedPNG, nil }, time.Hour)
	})
	checkSavedPNG(t, filepath.Join(dir1, "01.png"), a)

	macguitest.OnMain(ctrl.onExit)
	if n := len(viewerWindows()); n != 0 {
		t.Errorf("%d capture windows after onExit, want none", n)
	}
	checkSavedPNG(t, filepath.Join(dir1, "01.png"), edited)
	wantFiles(t, dir1, "01.png")

	// 리프레쉬가 끝났으므로 이후 저장은 새 폴더로 간다.
	b := patternShot(60, 40, 1, 300, 300, 11)
	selectRegions(b)
	dir2 := waitSaved(t, 2)
	if dir2 == dir1 {
		t.Errorf("capture after onExit went to the finished refresh folder %s", dir1)
	}
	checkSavedPNG(t, filepath.Join(dir2, "02.png"), b)
}

// 메뉴의 Quit은 실행 루프를 멈추고 onExit를 지나며, 쓰지 않은 그림을 저장한다. 루프가 멈추므로 이 테스트는
// 마지막에 돌고 파일만 확인한다. 임시 HOME도 여기서 지운다.
func TestGUIZQuitFromMenuFlushesPendingImage(t *testing.T) {
	t.Cleanup(func() { _ = os.RemoveAll(testHome) })
	freshStart(t)
	a := patternShot(100, 80, 2, 300, 300, 12)
	selectRegions(a)
	waitViewerWindows(t, 1)
	dir := waitSaved(t, 1)

	editedPNG := encodeShot(t, patternShot(100, 80, 2, 300, 300, 98))
	macguitest.OnMain(func() {
		ctrl.store.SaveImage(1, func() ([]byte, error) { return editedPNG, nil }, time.Hour)
	})
	macguitest.OnMain(func() { ctrl.onMenuCommand(macapp.CmdExit) })

	// 실행 루프가 멈춘 뒤에는 OnMain을 쓸 수 없다. 파일이 고친 그림으로 바뀔 때까지 기다린다.
	path := filepath.Join(dir, "01.png")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if raw, err := os.ReadFile(path); err == nil && bytes.Equal(raw, editedPNG) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Quit did not save the pending image within 5s")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
