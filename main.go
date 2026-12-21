//go:build windows

package main

// 실행 파일 아이콘(assets/CaptureAgent.ico, rsrc_windows_amd64.syso)을 다시 만든다.
//go:generate go run ./internal/appicon/genicon

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/aichat"
	"github.com/IceWaterThermos/CaptureAndSend/internal/capstore"
	"github.com/IceWaterThermos/CaptureAndSend/internal/capture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/config"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
	"github.com/IceWaterThermos/CaptureAndSend/internal/tray"
	"github.com/IceWaterThermos/CaptureAndSend/internal/viewer"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const singleInstanceMutex = `Local\CaptureAgent_SingleInstance_v1`

type appController struct {
	trayApp   *tray.App
	viewerMgr *viewer.Manager
	recMgr    *recorder.Manager
	aiChat    *aichat.Window
	// store는 캡처 이미지와 클립을 리프레쉬(번호 리셋) 단위 폴더에 보관한다.
	store *capstore.Store
	// retention은 설정 파일에서 읽은 리프레쉬 폴더 보관 기간이다. 0이면 자동으로 지우지 않는다.
	retention time.Duration

	mu               sync.Mutex
	hotkeyRegistered bool
	// captureHolds는 이 앱의 창을 화면 캡처에서 빼 두어야 하는 일(영역 선택 오버레이, 영상 녹화)의 수다.
	captureHolds int
}

// holdCaptureExclusion은 이 앱의 창(캡처 창, 영상 클립 카드, AI Chat 등)을 화면 캡처에서 뺀다. 창은 화면에
// 그대로 보이지만 얼린 화면과 녹화에는 찍히지 않는다. releaseCaptureExclusion과 짝을 이루며, 마지막 짝이
// 풀리면 되돌린다. 이미 빼 둔 동안 다시 부르면 그사이 새로 생긴 창도 뺀다. UI 스레드에서 부른다.
func (c *appController) holdCaptureExclusion() {
	c.mu.Lock()
	c.captureHolds++
	c.mu.Unlock()
	win32.ExcludeAppWindowsFromCapture()
}

// releaseCaptureExclusion은 holdCaptureExclusion 하나를 푼다.
func (c *appController) releaseCaptureExclusion() {
	c.mu.Lock()
	if c.captureHolds == 0 {
		c.mu.Unlock()
		return
	}
	c.captureHolds--
	last := c.captureHolds == 0
	c.mu.Unlock()
	if last {
		win32.RestoreAppWindowsForCapture()
	}
}

// captureExclusionActive는 이 앱의 창을 화면 캡처에서 빼 두고 있는지 알려 준다.
func (c *appController) captureExclusionActive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.captureHolds > 0
}

// startCapture는 Screenshot 모드로 영역 선택 오버레이를 연다. 사용자는 위쪽 모드 막대에서
// Video로 바꿀 수 있다.
func (c *appController) startCapture() {
	if capture.IsActive() {
		return
	}
	// 화면을 얼리기 전에 이 앱의 창을 캡처에서 뺀다. 오버레이가 끝나면(또는 녹화가 끝나면) 되돌린다.
	c.holdCaptureExclusion()
	err := capture.Start(capture.Options{
		InitialMode:    capture.ModeScreenshot,
		VideoAvailable: c.recMgr != nil && !c.recMgr.IsRecording(),
		VideoLimit:     recorder.MaxDuration,
		OnCaptured:     c.onRegionSelected,
		OnCancel: func() {
			log.Printf("[capture] cancelled")
			c.releaseCaptureExclusion()
		},
	})
	if err != nil {
		c.releaseCaptureExclusion()
		log.Printf("[capture] failed to start overlay: %v", err)
		c.trayApp.ShowNotification("Capture Error", err.Error(), true)
	}
}

// startVideoRecord는 녹화 중이면 녹화를 멈추고, 아니면 Video 모드로 영역 선택 오버레이를 연다.
func (c *appController) startVideoRecord() {
	if c.recMgr != nil && c.recMgr.IsRecording() {
		c.recMgr.StopActive()
		return
	}
	if capture.IsActive() {
		return
	}
	c.holdCaptureExclusion()
	err := capture.Start(capture.Options{
		InitialMode:    capture.ModeVideo,
		VideoAvailable: c.recMgr != nil,
		VideoLimit:     recorder.MaxDuration,
		OnCaptured:     c.onRegionSelected,
		OnCancel: func() {
			log.Printf("[recorder] region selection cancelled")
			c.releaseCaptureExclusion()
		},
	})
	if err != nil {
		c.releaseCaptureExclusion()
		log.Printf("[recorder] failed to start region selector: %v", err)
		c.trayApp.ShowNotification("Recording Error", err.Error(), true)
	}
}

// onRegionSelected는 오버레이에서 고른 영역을 모드에 따라 뷰어 창으로 열거나 녹화를 시작한다.
// 오버레이를 열 때 잡아 둔 캡처 제외는 스크린샷이면 여기서 풀고, 녹화면 녹화가 끝날 때 푼다.
func (c *appController) onRegionSelected(shot *capture.Shot, mode capture.Mode) {
	if mode == capture.ModeVideo {
		if c.recMgr == nil {
			c.releaseCaptureExclusion()
			return
		}
		region := win32.Rect{
			Left:   shot.OriginX,
			Top:    shot.OriginY,
			Right:  shot.OriginX + shot.Width,
			Bottom: shot.OriginY + shot.Height,
		}
		err := c.recMgr.StartRegion(region, recorder.MaxDuration, func(recErr error) {
			log.Printf("[recorder] error: %v", recErr)
			c.trayApp.ShowNotification("Recording Error", recErr.Error(), true)
		})
		if err != nil {
			// 녹화가 시작되지 않았으므로 녹화 종료 알림도 오지 않는다. 여기서 푼다.
			c.releaseCaptureExclusion()
			log.Printf("[recorder] start failed: %v", err)
			c.trayApp.ShowNotification("Recording Failed", err.Error(), true)
		}
		return
	}

	c.releaseCaptureExclusion()
	if c.viewerMgr == nil {
		return
	}
	w, err := c.viewerMgr.Open(shot)
	if err != nil {
		log.Printf("[capture] failed to open viewer window: %v", err)
		c.trayApp.ShowNotification("Capture Failed", err.Error(), true)
		return
	}
	log.Printf("[capture] opened #%d hwnd=0x%x size=%dx%d origin=(%d,%d)",
		w.ID(), w.HWND(), shot.Width, shot.Height, shot.OriginX, shot.OriginY)
	if c.captureExclusionActive() {
		// 녹화 중에 찍은 캡처 창도 그 녹화에 찍히지 않게 한다.
		win32.ExcludeAppWindowsFromCapture()
	}
	c.syncAIChat(true)
}

func (c *appController) openAIChat() {
	if c.aiChat == nil {
		return
	}
	if err := c.aiChat.Show(); err != nil {
		log.Printf("[aichat] failed to open window: %v", err)
		c.trayApp.ShowNotification("AI Chat Error", err.Error(), true)
	}
}

func (c *appController) syncAIChat(mergeTemplate bool) {
	if c.aiChat != nil && c.aiChat.HWND() != 0 {
		c.aiChat.RefreshAttachments(mergeTemplate)
	}
}

func (c *appController) collectAttachments() []aichat.Attachment {
	var items []aichat.Attachment
	if c.viewerMgr != nil {
		for _, s := range c.viewerMgr.Snapshots() {
			items = append(items, aichat.Attachment{
				ID:         s.ID,
				Kind:       "image",
				CapturedAt: s.CapturedAt,
				Width:      s.Width,
				Height:     s.Height,
				ShapeCount: s.ShapeCount,
				ExportPNG:  s.ExportPNG, // 여기서 만든 스냅샷을 그리므로 창이 닫힌 뒤에도 안전하다
			})
		}
	}
	if c.recMgr != nil {
		for _, clip := range c.recMgr.Clips() {
			items = append(items, aichat.Attachment{
				ID:         clip.ID,
				Kind:       "video",
				CapturedAt: clip.CapturedAt,
				Width:      clip.Width,
				Height:     clip.Height,
				Duration:   clip.Duration,
				FilePath:   clip.FilePath,
			})
		}
	}
	return items
}

// requestCapture는 잠시 기다렸다가 UI 스레드에서 영역 캡처를 시작한다. 트레이 메뉴가 닫히고
// 누른 버튼이 다시 그려진 뒤에 화면을 얼려야 메뉴나 눌린 버튼이 캡처에 찍히지 않는다.
func (c *appController) requestCapture() {
	time.AfterFunc(150*time.Millisecond, func() {
		c.trayApp.Invoke(c.startCapture)
	})
}

// pinAllCaptures는 열린 캡처 창과 영상 클립 카드를 모두 항상 위에 고정해 앞으로 가져오고, 고정한 창 수를
// 돌려준다. 클립 카드는 캡처 창 다음에 올리므로 캡처 창보다 앞에 놓인다.
func (c *appController) pinAllCaptures() int {
	n := 0
	if c.viewerMgr != nil {
		n += c.viewerMgr.PinAll()
	}
	if c.recMgr != nil {
		n += c.recMgr.PinAll()
	}
	return n
}

// unpinAllCaptures는 고정된 캡처 창과 영상 클립 카드를 모두 풀고, 푼 창 수를 돌려준다.
func (c *appController) unpinAllCaptures() int {
	n := 0
	if c.viewerMgr != nil {
		n += c.viewerMgr.UnpinAll()
	}
	if c.recMgr != nil {
		n += c.recMgr.UnpinAll()
	}
	return n
}

// capturePinCounts는 열린 캡처 창과 영상 클립 카드 가운데 고정된 수와 전체 수를 돌려준다.
func (c *appController) capturePinCounts() (pinned, total int) {
	if c.viewerMgr != nil {
		p, t := c.viewerMgr.PinCounts()
		pinned, total = pinned+p, total+t
	}
	if c.recMgr != nil {
		p, t := c.recMgr.PinCounts()
		pinned, total = pinned+p, total+t
	}
	return pinned, total
}

// refreshAIChatPins는 캡처 창이나 클립 카드의 고정 상태가 바뀌면 AI Chat의 Pin all 버튼을 다시 그린다.
func (c *appController) refreshAIChatPins() {
	if c.aiChat != nil {
		c.aiChat.RefreshPinState()
	}
}

// closeAllCaptures는 모든 캡처 창과 영상 클립을 닫는다. 녹화 중이면 취소한다.
func (c *appController) closeAllCaptures() {
	if c.recMgr != nil {
		c.recMgr.CloseAll()
	}
	if c.viewerMgr != nil {
		c.viewerMgr.CloseAll()
	}
	c.updateTrayTooltip()
	c.syncAIChat(true)
}

// resetNumbering은 모든 캡처와 클립을 닫고 다음 캡처를 #1로 되돌린다. 캡처 창 버튼, 트레이 메뉴,
// AI Chat 캡션 버튼이 모두 이 함수를 쓰므로 이전 #1이 열려 있는 동안 번호가 겹치지 않는다.
// 다음 캡처부터는 새 리프레쉬 폴더에 저장한다.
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
	c.updateTrayTooltip()
	c.syncAIChat(true)
}

// saveCaptureImage는 캡처 창의 이미지를 리프레쉬 폴더에 쓰도록 예약한다. 새 캡처는 바로 쓰고,
// 주석을 고친 이미지는 잠시 기다렸다가 마지막 상태만 쓴다.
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

// openCaptureFolder는 지금 리프레쉬 폴더를, 아직 없으면 보관 폴더를 탐색기로 연다.
func (c *appController) openCaptureFolder() {
	if c.store == nil {
		return
	}
	if err := c.store.OpenFolder(); err != nil {
		log.Printf("[capstore] %v", err)
		c.trayApp.ShowNotification("Captures Folder Error", sentenceCase(err.Error()), true)
	}
}

// openSettingsFile은 캡처 폴더 설정 파일을 편집기로 열고, 바꾼 값은 다시 시작해야 적용된다고 알린다.
func (c *appController) openSettingsFile() {
	if err := capstore.OpenConfigFile(capstore.ConfigPath()); err != nil {
		log.Printf("[capstore] %v", err)
		c.trayApp.ShowNotification("Settings File Error", sentenceCase(err.Error()), true)
		return
	}
	c.trayApp.ShowNotification("Capture Settings", settingsOpenedMessage, false)
}

// settingsOpenedMessage는 설정 파일을 연 뒤 보여 줄 알림 본문이다. 설정은 시작할 때만 읽는다.
const settingsOpenedMessage = "Save the file, then restart CaptureAgent (Quit in the tray menu, then start it again) to apply the changes."

// settingsErrorMessage는 캡처 폴더 설정 파일이 잘못되었을 때 보여 줄 알림 본문을 만든다.
// 알림 본문은 256자에서 잘리므로 중요한 내용을 앞에 둔다.
func settingsErrorMessage(err error, s capstore.Settings) string {
	msg := err.Error()
	if !strings.HasPrefix(msg, capstore.ConfigFileName) {
		msg = sentenceCase(msg) // 파일 이름으로 시작하는 문구는 이름을 그대로 둔다
	}
	if s.Retention == 0 {
		msg += "\nAutomatic deletion is off until this is fixed."
	}
	return msg + "\nSaving to " + s.Base
}

// sentenceCase는 오류 문구의 첫 글자를 대문자로 바꿔 알림 본문으로 쓸 수 있게 한다.
func sentenceCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (c *appController) updateTrayTooltip() {
	if c.trayApp == nil {
		return
	}
	count := 0
	if c.viewerMgr != nil {
		count += c.viewerMgr.Count()
	}
	if c.recMgr != nil {
		count += c.recMgr.Count()
	}
	var tip string
	switch count {
	case 0:
		tip = "CaptureAgent (Win + Shift + A)"
	case 1:
		tip = "CaptureAgent — 1 capture open (Win + Shift + A)"
	default:
		tip = fmt.Sprintf("CaptureAgent — %d captures open (Win + Shift + A)", count)
	}
	c.trayApp.SetTooltip(tip)
}

func (c *appController) onViewerCountChanged(_ int) {
	c.updateTrayTooltip()
	c.syncAIChat(true)
}

func (c *appController) getMenuState() tray.MenuState {
	c.mu.Lock()
	hk := c.hotkeyRegistered
	c.mu.Unlock()

	count := 0
	nextNum := 1
	if c.viewerMgr != nil {
		count += c.viewerMgr.Count()
		nextNum = c.viewerMgr.NextNumber()
	}
	recording := false
	if c.recMgr != nil {
		count += c.recMgr.Count()
		recording = c.recMgr.IsRecording()
	}
	return tray.MenuState{
		OpenCount:        count,
		NextNumber:       nextNum,
		Recording:        recording,
		HotkeyRegistered: hk,
		AutoStart:        config.IsAutoStartEnabled(),
	}
}

func (c *appController) onMenuCommand(cmdID int) {
	switch cmdID {
	case tray.CmdCapture:
		c.requestCapture()

	case tray.CmdRecordVideo:
		if c.recMgr != nil && c.recMgr.IsRecording() {
			c.recMgr.StopActive()
			return
		}
		time.AfterFunc(150*time.Millisecond, func() {
			c.trayApp.Invoke(c.startVideoRecord)
		})

	case tray.CmdOpenAIChat:
		c.openAIChat()

	case tray.CmdOpenFolder:
		c.openCaptureFolder()

	case tray.CmdOpenConfig:
		c.openSettingsFile()

	case tray.CmdCloseAll:
		c.closeAllCaptures()

	case tray.CmdResetNumber:
		c.resetNumbering()

	case tray.CmdAutoStart:
		next := !config.IsAutoStartEnabled()
		if err := config.SetAutoStart(next); err != nil {
			log.Printf("[ui] SetAutoStart(%v) failed: %v", next, err)
			c.trayApp.ShowNotification("Startup Setting Failed", err.Error(), true)
		}

	case tray.CmdExit:
		capture.CancelActive()
		if c.recMgr != nil {
			// 진행 중인 녹화를 취소하고 쓰기가 끝날 때까지 기다린 뒤 임시 클립 파일을 지운다.
			c.recMgr.Shutdown(3 * time.Second)
		}
		if c.aiChat != nil {
			c.aiChat.Destroy()
		}
		if c.viewerMgr != nil {
			c.viewerMgr.CloseAll()
		}
		if c.store != nil {
			// 지금 리프레쉬를 끝내고, 주석을 고친 뒤 아직 쓰지 않은 이미지를 마저 쓴다.
			c.store.NewSession()
			c.store.Flush(3 * time.Second)
		}
		c.trayApp.Quit()
	}
}

func logDir() string {
	if base, err := os.UserCacheDir(); err == nil && base != "" {
		dir := filepath.Join(base, "CaptureAgent")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	return os.TempDir()
}

// bestEffortWriter는 쓰기를 그대로 전달하고 오류를 보고하지 않는다.
type bestEffortWriter struct{ w io.Writer }

func (b bestEffortWriter) Write(p []byte) (int, error) {
	_, _ = b.w.Write(p)
	return len(p), nil
}

func setupLogging(console bool) func() {
	logPath := filepath.Join(logDir(), "captureagent.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() > 2*1024*1024 {
		_ = os.Remove(logPath)
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return func() {}
	}
	if console {
		// 파일을 먼저 두고 stderr 오류는 무시한다. GUI 서브시스템 빌드에는 유효한 stderr가 없고,
		// io.MultiWriter는 처음 실패한 writer에서 멈추기 때문이다.
		log.SetOutput(io.MultiWriter(f, bestEffortWriter{os.Stderr}))
	} else {
		log.SetOutput(f)
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	return func() { _ = f.Close() }
}

func main() {
	consoleLog := flag.Bool("console", false, "Mirror logs to stderr")
	flag.Parse()

	win32.EnablePerMonitorDPIAwareness()

	closeLog := setupLogging(*consoleLog)
	defer closeLog()

	mutexHandle, err := tray.AcquireSingleInstance(singleInstanceMutex)
	if err != nil {
		log.Printf("CaptureAgent is already running: %v", err)
		if !tray.NotifyRunningInstance() {
			log.Printf("실행 중인 CaptureAgent 인스턴스에 연결하지 못했다")
		}
		return
	}
	defer tray.ReleaseHandle(mutexHandle)

	ctrl := &appController{}

	ctrl.trayApp = tray.New(tray.Callbacks{
		OnReady: func(hwnd uintptr, appIcon uintptr, hotkeyErr error) {
			ctrl.viewerMgr = viewer.NewManager(appIcon, ctrl.onViewerCountChanged)
			ctrl.viewerMgr.SetAICallbacks(ctrl.openAIChat, func() {
				ctrl.syncAIChat(true)
			})
			ctrl.viewerMgr.SetResetHandler(ctrl.resetNumbering)
			ctrl.recMgr = recorder.NewManager(appIcon, ctrl.viewerMgr.AllocID, func() {
				ctrl.updateTrayTooltip()
				ctrl.syncAIChat(true)
			})

			// 캡처와 클립을 리프레쉬 단위 폴더에 보관한다. 보관 폴더와 보관 기간은 설정 파일에서 읽는다.
			// 저장이 처음 실패하면 한 번만 알린다.
			settings, cfgErr := capstore.LoadOrCreateConfig(capstore.ConfigPath(), capstore.DefaultBase())
			ctrl.store = capstore.New(settings.Base)
			ctrl.retention = settings.Retention
			ctrl.store.SetOnError(func(err error) {
				ctrl.trayApp.ShowNotification("Capture Not Saved", sentenceCase(err.Error()), true)
			})
			if cfgErr != nil {
				log.Printf("[capstore] %v", cfgErr)
				ctrl.trayApp.ShowNotification("Capture Settings Error", settingsErrorMessage(cfgErr, settings), true)
			}
			go ctrl.store.Cleanup(ctrl.retention)
			ctrl.viewerMgr.SetImageSink(ctrl.saveCaptureImage)
			ctrl.recMgr.SetClipArchiver(ctrl.store.ImportClip)
			// 녹화가 끝나면 녹화를 시작할 때 잡아 둔 캡처 제외를 푼다.
			ctrl.recMgr.SetOnRecordingEnded(ctrl.releaseCaptureExclusion)
			ctrl.viewerMgr.SetOnPinChanged(ctrl.refreshAIChatPins)
			ctrl.recMgr.SetOnPinChanged(ctrl.refreshAIChatPins)
			ctrl.aiChat = aichat.NewWindow(appIcon, ctrl.collectAttachments)
			ctrl.aiChat.SetCaptureActions(aichat.CaptureActions{
				Capture:        ctrl.requestCapture,
				PinAll:         ctrl.pinAllCaptures,
				UnpinAll:       ctrl.unpinAllCaptures,
				PinCounts:      ctrl.capturePinCounts,
				CloseAll:       ctrl.closeAllCaptures,
				ResetNumbering: ctrl.resetNumbering,
			})

			ctrl.mu.Lock()
			ctrl.hotkeyRegistered = (hotkeyErr == nil)
			ctrl.mu.Unlock()

			if hotkeyErr != nil {
				log.Printf("[hotkey] %v", hotkeyErr)
				ctrl.trayApp.ShowNotification(
					"Hotkey Unavailable",
					"Win + Shift + A is already used by another app. You can still capture from the tray menu.",
					true,
				)
			} else {
				log.Printf("CaptureAgent started: hotkey Win+Shift+A registered")
			}
		},
		OnHotkey:      ctrl.startCapture,
		GetMenuState:  ctrl.getMenuState,
		OnMenuCommand: ctrl.onMenuCommand,
		OnExit: func() {
			log.Printf("CaptureAgent shutting down")
		},
	})

	if err := ctrl.trayApp.Run(); err != nil {
		log.Fatalf("tray run failed: %v", err)
	}
}
