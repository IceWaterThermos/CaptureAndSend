package main

import (
	"bytes"
	"errors"
	"flag"
	"image/png"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/appicon"
	"github.com/IceWaterThermos/CaptureAndSend/internal/capstore"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macapp"
	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macrecorder"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macviewer"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

func init() {
	// AppKit은 프로세스의 첫 스레드에서만 돈다. main 고루틴을 그 스레드에 묶어 둔다.
	runtime.LockOSThread()
}

// settingsOpenedMessage는 설정 파일을 연 뒤 보여 줄 알림 본문이다. 설정은 시작할 때만 읽는다.
const settingsOpenedMessage = "Save the file, then restart CaptureAgent (Quit from the menu bar icon, then open it again) to apply the changes."

// screenPermissionMessage는 화면 기록 권한이 없을 때 보여 줄 알림 본문이다. 권한은 앱을 다시 열어야 적용된다.
const screenPermissionMessage = "Turn on CaptureAgent for screen recording in System Settings > Privacy & Security, then quit and reopen CaptureAgent."

// loginApprovalMessage는 로그인 항목을 시스템 설정에서 허용해야 할 때 보여 줄 알림 본문이다.
const loginApprovalMessage = "Turn on CaptureAgent under Login Items in System Settings."

// menuCaptureDelay는 메뉴에서 캡처나 녹화를 고른 뒤 메뉴가 사라질 때까지 기다리는 시간이다.
// 기다리지 않으면 사라지는 중인 메뉴가 얼린 화면에 찍힌다.
const menuCaptureDelay = 200 * time.Millisecond

// errAlreadyRunning은 다른 CaptureAgent가 이미 실행 중이라는 뜻이다.
var errAlreadyRunning = errors.New("another CaptureAgent is already running")

// appController는 메뉴 막대 앱, 캡처 창, 영상 녹화, 저장소를 잇는다. 모든 메서드는 메인 스레드에서 불린다.
type appController struct {
	app       *macapp.App
	viewerMgr *macviewer.Manager
	recMgr    *macrecorder.Manager
	// store는 캡처 이미지와 영상을 리프레쉬(번호 리셋) 단위 폴더에 보관한다.
	store *capstore.Store
	// retention은 설정 파일에서 읽은 리프레쉬 폴더 보관 기간이다. 0이면 자동으로 지우지 않는다.
	retention        time.Duration
	hotkeyRegistered bool
}

// startCapture는 화면을 얼리고 영역 선택 오버레이를 Screenshot 모드로 연다.
func (c *appController) startCapture() {
	c.openOverlay(maccapture.ModeScreenshot)
}

// startVideoRecord는 녹화 중이면 녹화를 멈추고, 아니면 영역 선택 오버레이를 Video 모드로 연다.
func (c *appController) startVideoRecord() {
	if c.recMgr != nil && c.recMgr.IsRecording() {
		c.recMgr.StopActive()
		return
	}
	c.openOverlay(maccapture.ModeVideo)
}

// openOverlay는 화면을 얼리고 영역 선택 오버레이를 연다. 녹화 중에는 Video를 고를 수 없다.
func (c *appController) openOverlay(mode maccapture.Mode) {
	if maccapture.IsActive() {
		return
	}
	err := maccapture.Start(c.overlayOptions(mode))
	switch {
	case errors.Is(err, maccapture.ErrPermissionDenied):
		log.Printf("[capture] screen recording permission is not granted")
		c.app.ShowNotification("Screen Recording Permission Needed", screenPermissionMessage, true)
	case err != nil:
		log.Printf("[capture] failed to start overlay: %v", err)
		c.app.ShowNotification("Capture Error", sentenceCase(err.Error()), true)
	}
}

// overlayOptions는 영역 선택 오버레이에 넘길 설정이다.
func (c *appController) overlayOptions(mode maccapture.Mode) maccapture.Options {
	return maccapture.Options{
		InitialMode:    mode,
		VideoAvailable: c.recMgr != nil && !c.recMgr.IsRecording(),
		VideoLimit:     recorder.MaxDuration,

		OnCaptured: c.onRegionSelected,
		OnRegion:   c.onVideoRegionSelected,
		OnCancel: func() {
			log.Printf("[capture] cancelled")
		},
		OnError: func(err error) {
			log.Printf("[capture] %v", err)
			c.app.ShowNotification("Capture Error", sentenceCase(err.Error()), true)
		},
	}
}

// requestCapture는 메뉴가 사라진 뒤에 캡처를 시작한다.
func (c *appController) requestCapture() {
	time.AfterFunc(menuCaptureDelay, func() {
		c.app.Invoke(c.startCapture)
	})
}

// onRegionSelected는 오버레이에서 고른 영역을 캡처 창으로 연다.
func (c *appController) onRegionSelected(shot *maccapture.Shot) {
	if c.viewerMgr == nil {
		return
	}
	id, err := c.viewerMgr.Open(shot)
	if err != nil {
		log.Printf("[capture] failed to open capture window: %v", err)
		c.app.ShowNotification("Capture Failed", sentenceCase(err.Error()), true)
		return
	}
	log.Printf("[capture] opened #%d size=%dx%d origin=(%.0f,%.0f) scale=%.2f",
		id, shot.Width, shot.Height, shot.X, shot.Y, shot.Scale)
}

// requestVideoRecord는 녹화 중이면 바로 멈추고, 아니면 메뉴가 사라진 뒤에 녹화할 영역을 고르게 한다.
func (c *appController) requestVideoRecord() {
	if c.recMgr != nil && c.recMgr.IsRecording() {
		c.recMgr.StopActive()
		return
	}
	time.AfterFunc(menuCaptureDelay, func() {
		c.app.Invoke(c.startVideoRecord)
	})
}

// onVideoRegionSelected는 오버레이에서 고른 영역을 녹화하기 시작한다.
func (c *appController) onVideoRegionSelected(r maccapture.Region) {
	if c.recMgr == nil {
		return
	}
	err := c.recMgr.StartRegion(r, recorder.MaxDuration, func(err error) {
		log.Printf("[recorder] error: %v", err)
		c.app.ShowNotification("Recording Error", sentenceCase(err.Error()), true)
	})
	if err != nil {
		log.Printf("[recorder] start failed: %v", err)
		c.app.ShowNotification("Recording Failed", sentenceCase(err.Error()), true)
	}
}

// closeAllCaptures는 열린 캡처 창과 영상 카드를 모두 닫는다. 녹화 중이면 취소한다. 번호는 이어진다.
func (c *appController) closeAllCaptures() {
	if c.recMgr != nil {
		c.recMgr.CloseAll()
	}
	if c.viewerMgr != nil {
		c.viewerMgr.CloseAll()
	}
	c.updateTooltip()
}

// resetNumbering은 모든 캡처 창과 영상 카드를 닫고 다음 캡처를 #1로 되돌린다. 녹화 중이면 취소한다. 메뉴와 캡처 창의
// Reset#1 버튼이 함께 쓴다. 다음 캡처부터는 새 리프레쉬 폴더에 저장한다.
func (c *appController) resetNumbering() {
	if c.recMgr != nil {
		c.recMgr.CloseAll()
	}
	if c.viewerMgr != nil {
		c.viewerMgr.ResetNumbering()
	}
	if c.store != nil {
		c.store.NewSession()
		go c.store.Cleanup(c.retention)
	}
	c.updateTooltip()
}

// saveCaptureImage는 캡처 창의 이미지를 리프레쉬 폴더에 쓰도록 예약한다. 새 캡처는 바로 쓰고,
// 고친 이미지는 잠시 기다렸다가 마지막 상태만 쓴다.
func (c *appController) saveCaptureImage(id int, export func() ([]byte, error), edited bool) {
	if c.store == nil {
		return
	}
	var delay time.Duration
	if edited {
		delay = capstore.EditDelay
	}
	c.store.SaveImage(id, export, delay)
}

// openCaptureFolder는 지금 리프레쉬 폴더를, 아직 없으면 보관 폴더를 Finder로 연다.
func (c *appController) openCaptureFolder() {
	if c.store == nil {
		return
	}
	if err := c.store.OpenFolder(); err != nil {
		log.Printf("[capstore] %v", err)
		c.app.ShowNotification("Captures Folder Error", sentenceCase(err.Error()), true)
	}
}

// openSettingsFile은 캡처 폴더 설정 파일을 편집기로 열고, 바꾼 값은 다시 시작해야 적용된다고 알린다.
func (c *appController) openSettingsFile() {
	if err := capstore.OpenConfigFile(capstore.ConfigPath()); err != nil {
		log.Printf("[capstore] %v", err)
		c.app.ShowNotification("Settings File Error", sentenceCase(err.Error()), true)
		return
	}
	c.app.ShowNotification("Capture Settings", settingsOpenedMessage, false)
}

// toggleLoginItem은 로그인할 때 자동 시작을 켜거나 끈다. 시스템 설정에서 허용해야 하는 상태면(사용자가 거기서
// 꺼 둔 경우 등) 그렇게 알리고 로그인 항목 화면을 연다.
func (c *appController) toggleLoginItem() {
	state := c.app.LoginItem()
	var err error
	switch state {
	case macapp.LoginItemOff:
		err = c.app.SetLoginItem(true)
		state = c.app.LoginItem()
	case macapp.LoginItemOn:
		err = c.app.SetLoginItem(false)
	}
	if err != nil {
		log.Printf("[login] %v", err)
	}
	// 등록을 부른 결과가 오류여도 승인이 필요한 상태가 되었으면 오류 대신 승인 안내를 보인다.
	switch {
	case state == macapp.LoginItemNeedsApproval:
		c.app.ShowNotification("Allow Open at Login", loginApprovalMessage, true)
		c.app.OpenLoginItemsSettings()
	case err != nil:
		c.app.ShowNotification("Open at Login Error", sentenceCase(err.Error()), true)
	}
}

// openCount는 열려 있는 캡처 창과 영상 카드 수다.
func (c *appController) openCount() int {
	n := 0
	if c.viewerMgr != nil {
		n += c.viewerMgr.Count()
	}
	if c.recMgr != nil {
		n += c.recMgr.Count()
	}
	return n
}

func (c *appController) updateTooltip() {
	c.app.SetTooltip(tooltipText(c.openCount(), macapp.HotkeyLabel))
}

func (c *appController) onViewerCountChanged(_ int) {
	c.updateTooltip()
}

func (c *appController) getMenuState() macapp.MenuState {
	s := macapp.MenuState{
		OpenCount:        c.openCount(),
		NextNumber:       1,
		Recording:        c.recMgr != nil && c.recMgr.IsRecording(),
		HotkeyRegistered: c.hotkeyRegistered,
		LoginItem:        c.app.LoginItem(),
	}
	if c.viewerMgr != nil {
		s.NextNumber = c.viewerMgr.NextNumber()
	}
	return s
}

func (c *appController) onMenuCommand(cmd int) {
	switch cmd {
	case macapp.CmdCapture:
		c.requestCapture()
	case macapp.CmdRecordVideo:
		c.requestVideoRecord()
	case macapp.CmdOpenFolder:
		c.openCaptureFolder()
	case macapp.CmdOpenConfig:
		c.openSettingsFile()
	case macapp.CmdCloseAll:
		c.closeAllCaptures()
	case macapp.CmdResetNumber:
		c.resetNumbering()
	case macapp.CmdAutoStart:
		c.toggleLoginItem()
	case macapp.CmdExit:
		c.app.Quit()
	}
}

// onExit는 열린 오버레이와 캡처 창, 영상 카드를 닫고 진행 중인 녹화를 취소한다. 그다음 지금 리프레쉬를 끝내고 아직 쓰지
// 않은 이미지를 마저 쓴다. 메뉴의 Quit과 로그아웃처럼 시스템이 앱을 끝내는 경우 모두 여기를 한 번 지난다.
func (c *appController) onExit() {
	log.Printf("CaptureAgent shutting down")
	maccapture.CancelActive()
	if c.recMgr != nil {
		c.recMgr.Shutdown(3 * time.Second)
	}
	if c.viewerMgr != nil {
		c.viewerMgr.CloseAll()
	}
	if c.store != nil {
		c.store.NewSession()
		c.store.Flush(3 * time.Second)
	}
}

// onReady는 메뉴 막대 아이콘과 단축키가 준비된 뒤 캡처 창 관리자, 녹화 관리자, 저장소를 만든다.
func (c *appController) onReady(hotkeyErr error) {
	c.viewerMgr = macviewer.NewManager(c.onViewerCountChanged)
	c.viewerMgr.SetResetHandler(c.resetNumbering)
	c.recMgr = macrecorder.NewManager(c.viewerMgr.AllocID, c.updateTooltip)

	// 캡처를 리프레쉬 단위 폴더에 보관한다. 보관 폴더와 보관 기간은 설정 파일에서 읽는다.
	// 저장이 처음 실패하면 한 번만 알린다.
	settings, cfgErr := capstore.LoadOrCreateConfig(capstore.ConfigPath(), capstore.DefaultBase())
	c.store = capstore.New(settings.Base)
	c.retention = settings.Retention
	c.store.SetOnError(func(err error) {
		c.app.ShowNotification("Capture Not Saved", sentenceCase(err.Error()), true)
	})
	if cfgErr != nil {
		log.Printf("[capstore] %v", cfgErr)
		c.app.ShowNotification("Capture Settings Error", settingsErrorMessage(cfgErr, settings), true)
	}
	go c.store.Cleanup(c.retention)
	c.viewerMgr.SetImageSink(c.saveCaptureImage)
	c.recMgr.SetClipArchiver(c.store.ImportClip)

	c.hotkeyRegistered = hotkeyErr == nil
	c.updateTooltip()
	if hotkeyErr != nil {
		log.Printf("[hotkey] %v", hotkeyErr)
		c.app.ShowNotification(
			"Hotkey Unavailable",
			macapp.HotkeyLabel+" couldn't be registered. You can still capture from the menu bar icon.",
			true,
		)
	} else {
		log.Printf("CaptureAgent started: hotkey %s registered", macapp.HotkeyLabel)
	}
}

// logDir은 ~/Library/Logs/CaptureAgent를 쓴다. 만들 수 없으면 임시 폴더를 쓴다.
func logDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dir := filepath.Join(home, "Library", "Logs", "CaptureAgent")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	return os.TempDir()
}

// acquireSingleInstance는 데이터 폴더의 잠금 파일을 잡는다. 다른 CaptureAgent가 잡고 있으면
// errAlreadyRunning을 돌려준다. 돌려받은 파일을 닫으면 잠금이 풀린다.
func acquireSingleInstance() (*os.File, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, "CaptureAgent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "captureagent.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errAlreadyRunning
		}
		return nil, err
	}
	return f, nil
}

// menuBarIconPNG는 메뉴 막대 아이콘으로 쓸 36px PNG를 만든다. 메뉴 막대에는 18pt로 보인다.
func menuBarIconPNG() []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, appicon.Render(36)); err != nil {
		log.Printf("[ui] menu bar icon: %v", err)
		return nil
	}
	return buf.Bytes()
}

func main() {
	// Finder에서 열 때 알 수 없는 인자가 붙어도 멈추지 않도록 오류를 무시한다.
	flags := flag.NewFlagSet(filepath.Base(os.Args[0]), flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	consoleLog := flags.Bool("console", false, "Mirror logs to stderr")
	_ = flags.Parse(os.Args[1:])

	// 잠금을 먼저 잡는다. 맥은 열린 파일도 지울 수 있어서, 로그 설정이 먼저 돌면 두 번째 실행이 실행 중인
	// 앱의 로그 파일을 지울 수 있다.
	lock, lockErr := acquireSingleInstance()
	if errors.Is(lockErr, errAlreadyRunning) {
		return
	}
	if lock != nil {
		defer lock.Close()
	}

	closeLog := setupLogging(*consoleLog)
	defer closeLog()
	if lockErr != nil {
		// 잠금 파일을 쓸 수 없어도 앱은 쓸 수 있게 둔다.
		log.Printf("[instance] %v", lockErr)
	}

	ctrl := &appController{}
	ctrl.app = macapp.New(macapp.Callbacks{
		OnReady:       ctrl.onReady,
		OnHotkey:      ctrl.startCapture,
		GetMenuState:  ctrl.getMenuState,
		OnMenuCommand: ctrl.onMenuCommand,
		OnExit:        ctrl.onExit,
	}, menuBarIconPNG())

	quitOnSignal(func() { ctrl.app.Invoke(ctrl.app.Quit) })

	if err := ctrl.app.Run(); err != nil {
		log.Printf("menu bar app failed: %v", err)
	}
}

// quitOnSignal은 종료 신호(kill, 터미널의 Ctrl+C, 터미널 닫기)를 받으면 quit을 한 번 부른다. main은 메뉴의
// Quit과 같은 길로 끝내는 함수를 넘긴다. 신호를 받지 않으면 프로세스가 정리 없이 바로 끝나, 아직 쓰지 않은
// 캡처를 잃는다. 두 번째 신호는 기본 동작대로 바로 끝낸다.
func quitOnSignal(quit func()) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		sig := <-sigs
		signal.Stop(sigs)
		log.Printf("received %v, quitting", sig)
		quit()
	}()
}
