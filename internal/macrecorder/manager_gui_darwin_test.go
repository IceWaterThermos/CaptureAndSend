//go:build darwin && guitest

package macrecorder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

// 녹화를 시작해 멈춤 막대, 영상 파일, 카드로 이어지는 흐름을 시험한다. 화면 대신 테스트가 만든 장면을 넣는다.

// managerEnv는 임시 HOME을 쓰는 관리자 하나와 그 콜백의 기록이다. 필드는 메인 스레드에서만 읽고 쓴다.
type managerEnv struct {
	t       *testing.T
	m       *Manager
	dir     string // 임시 녹화 폴더
	lastID  int
	changes int
	errs    []error
}

func newManagerEnv(t *testing.T) *managerEnv {
	t.Helper()
	// 실제 녹화 폴더(~/Library/Caches/CaptureAgent)를 건드리지 않는다.
	t.Setenv("HOME", t.TempDir())
	e := &managerEnv{t: t, dir: recorder.RecordingsDirPath()}
	macguitest.OnMain(func() {
		gtResetSource()
		gtAddFrame(quadrants(testW, testH, red, green, blue, gray), 0)
		e.m = NewManager(func() int { e.lastID++; return e.lastID }, func() { e.changes++ })
	})
	t.Cleanup(func() { macguitest.OnMain(func() { e.m.Shutdown(5 * time.Second) }) })
	return e
}

func managerRegion(w, h int) maccapture.Region {
	r := testRegion(w, h)
	r.X, r.Y, r.PixelX, r.PixelY = 300, 260, 300, 260
	return r
}

// start는 녹화를 시작하고 첫 장면이 와서 시간이 가기 시작할 때까지 기다린다.
func (e *managerEnv) start(maxDur time.Duration) *recording {
	e.t.Helper()
	rec, err := e.tryStart(managerRegion(testW, testH), maxDur)
	if err != nil {
		e.t.Fatalf("StartRegion: %v", err)
	}
	macguitest.WaitUntil(e.t, 5*time.Second, "the first frame", func() bool {
		var started bool
		macguitest.OnMain(func() { started = e.m.GTStarted() })
		return started
	})
	return rec
}

func (e *managerEnv) tryStart(r maccapture.Region, maxDur time.Duration) (rec *recording, err error) {
	macguitest.OnMain(func() {
		err = e.m.StartRegion(r, maxDur, func(err error) { e.errs = append(e.errs, err) })
		rec = e.m.active
	})
	return rec, err
}

// waitIdle은 녹화가 끝나고 멈춤 막대와 테두리가 사라질 때까지 기다린다.
func (e *managerEnv) waitIdle() {
	e.t.Helper()
	macguitest.WaitUntil(e.t, 10*time.Second, "the recording to end", func() bool {
		var recording bool
		macguitest.OnMain(func() { recording = e.m.IsRecording() })
		return !recording
	})
	if n := len(macguitest.VisibleWindows(hudBarClass)) + len(macguitest.VisibleWindows(hudFrameClass)); n != 0 {
		e.t.Errorf("%d recording bar and frame windows are left after the recording", n)
	}
}

// tempFiles는 임시 녹화 폴더의 영상 파일과, AVFoundation이 쓰는 동안 옆에 두는 중간 파일의 이름이다.
func (e *managerEnv) tempFiles() (clips, partial []string) {
	entries, _ := os.ReadDir(e.dir)
	for _, en := range entries {
		if strings.Contains(en.Name(), ".sb-") {
			partial = append(partial, en.Name())
		} else {
			clips = append(clips, en.Name())
		}
	}
	return clips, partial
}

// check는 열린 카드 수, 카드 수가 바뀌었다고 알린 횟수, 임시 녹화 폴더의 영상 수를 본다.
func (e *managerEnv) check(what string, count, changes, files int) {
	e.t.Helper()
	var gotCount, gotChanges int
	macguitest.OnMain(func() { gotCount, gotChanges = e.m.Count(), e.changes })
	if gotCount != count || gotChanges != changes {
		e.t.Errorf("%s: %d cards and %d change callbacks, want %d and %d", what, gotCount, gotChanges, count, changes)
	}
	if n := len(macguitest.VisibleWindows(cardPanelClass)); n != count {
		e.t.Errorf("%s: %d card windows are visible, want %d", what, n, count)
	}
	if clips, _ := e.tempFiles(); len(clips) != files {
		e.t.Errorf("%s: files in the temporary folder = %v, want %d", what, clips, files)
	}
}

func (e *managerEnv) checkErrors(what string, want int) {
	e.t.Helper()
	var errs []error
	macguitest.OnMain(func() { errs = append(errs, e.errs...) })
	if len(errs) != want {
		e.t.Errorf("%s: errors reported = %v, want %d", what, errs, want)
	}
}

// onlyCard는 하나뿐인 카드를 돌려준다.
func (e *managerEnv) onlyCard() *card {
	e.t.Helper()
	var out *card
	macguitest.OnMain(func() {
		for c := range e.m.cards {
			out = c
		}
	})
	if out == nil {
		e.t.Fatal("no card is open")
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Stop을 누르면 녹화한 영역 자리에 카드가 뜬다. 보관할 곳이 없으면 영상은 임시 폴더에 있다가 카드를 닫을 때 지운다.
func TestManagerRecordsAndOpensCard(t *testing.T) {
	e := newManagerEnv(t)
	rec := e.start(10 * time.Second)
	if rec.id != 1 {
		t.Errorf("clip number = %d, want 1", rec.id)
	}
	bar := hudOnlyWindow(t, hudBarClass)
	hudOnlyWindow(t, hudFrameClass)
	e.check("while recording", 0, 0, 1)
	macguitest.Settle(700 * time.Millisecond)

	x, y := hudStopCenter()
	macguitest.Click(bar.Number, x, y, 1)
	e.waitIdle()
	e.check("after stopping", 1, 1, 1)
	e.checkErrors("after stopping", 0)

	c := e.onlyCard()
	clip := c.clip
	if clip.ID != 1 || clip.Width != testW || clip.Height != testH || clip.Saved || clip.Thumb != nil {
		t.Errorf("clip = %+v", clip)
	}
	if clip.Duration < 600*time.Millisecond || clip.Duration > 3*time.Second {
		t.Errorf("duration = %v, want about 0.7s", clip.Duration)
	}
	if d := time.Since(clip.CapturedAt); d < clip.Duration-100*time.Millisecond || d > 10*time.Second {
		t.Errorf("CapturedAt is %v ago, want the time of the first frame", d)
	}
	v, err := gtReadVideo(clip.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if v.Codec != "avc1" || v.Width != testW || v.Height != testH || !near(v.Duration, clip.Duration, 20*time.Millisecond) {
		t.Errorf("video = %+v, want avc1 %dx%d %v", v, testW, testH, clip.Duration)
	}
	w := hudQuartz(hudOnlyWindow(t, cardPanelClass))
	if w.X != 300 || w.Y != 260 {
		t.Errorf("card is at (%v, %v), want the recorded region's corner (300, 260)", w.X, w.Y)
	}
	img, err := macguitest.Snapshot(hudOnlyWindow(t, cardPanelClass).Number, true)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, "card", img)

	macguitest.OnMain(c.close)
	e.check("after closing the card", 0, 2, 0)
}

// 보관할 곳으로 옮긴 영상은 카드를 닫아도 남고, 옮기지 못한 영상은 카드를 닫을 때 지운다.
func TestManagerArchivesClip(t *testing.T) {
	e := newManagerEnv(t)
	kept := filepath.Join(t.TempDir(), "01.mp4")
	macguitest.OnMain(func() {
		e.m.SetClipArchiver(func(id int, tmpPath string) (string, error) {
			if id == 2 {
				return "", errors.New("the disk is full")
			}
			return kept, os.Rename(tmpPath, kept)
		})
	})
	e.start(500 * time.Millisecond)
	e.waitIdle()
	e.check("after the first clip", 1, 1, 0)
	c := e.onlyCard()
	if !c.clip.Saved || c.clip.FilePath != kept {
		t.Errorf("clip = %+v, want it kept at %s", c.clip, kept)
	}
	macguitest.OnMain(c.close)
	if _, err := gtReadVideo(kept); err != nil {
		t.Errorf("the kept clip after closing its card: %v", err)
	}

	e.start(500 * time.Millisecond)
	e.waitIdle()
	e.check("after a clip that could not be moved", 1, 3, 1)
	e.checkErrors("after a clip that could not be moved", 0)
	c = e.onlyCard()
	if c.clip.Saved || filepath.Dir(c.clip.FilePath) != e.dir {
		t.Errorf("clip = %+v, want it left in the temporary folder", c.clip)
	}
	macguitest.OnMain(c.close)
	e.check("after closing it", 0, 4, 0)
}

// 연이어 녹화한 카드는 겹치지 않게 놓이고, CloseAll은 진행 중인 녹화를 취소하고 카드를 모두 닫는다.
func TestManagerCloseAllCancelsRecording(t *testing.T) {
	e := newManagerEnv(t)
	for i := 0; i < 2; i++ {
		e.start(300 * time.Millisecond)
		e.waitIdle()
	}
	e.check("after two clips", 2, 2, 2)
	ws := macguitest.VisibleWindows(cardPanelClass)
	if len(ws) == 2 && ws[0].Frame.X == ws[1].Frame.X {
		t.Errorf("both cards are at %v", ws[0].Frame)
	}

	e.start(10 * time.Second)
	macguitest.OnMain(e.m.CloseAll)
	e.waitIdle()
	e.check("after CloseAll", 0, 4, 0)
	e.checkErrors("after CloseAll", 0)

	// 취소한 뒤에도 다시 녹화할 수 있다.
	if rec := e.start(300 * time.Millisecond); rec.id != 4 {
		t.Errorf("next clip number = %d, want 4", rec.id)
	}
	e.waitIdle()
	e.check("after the next clip", 1, 5, 1)
}

// 영상을 옮기는 사이에 취소하면 카드를 띄우지 않는다. 이미 보관한 영상은 남긴다.
func TestManagerCancelWhileArchiving(t *testing.T) {
	e := newManagerEnv(t)
	kept := filepath.Join(t.TempDir(), "01.mp4")
	entered, release := make(chan struct{}), make(chan struct{})
	macguitest.OnMain(func() {
		e.m.SetClipArchiver(func(id int, tmpPath string) (string, error) {
			entered <- struct{}{}
			<-release
			if id == 2 {
				return "", errors.New("the disk is full")
			}
			return kept, os.Rename(tmpPath, kept)
		})
	})
	for id := 1; id <= 2; id++ {
		e.start(300 * time.Millisecond)
		<-entered
		var recording bool
		macguitest.OnMain(func() {
			recording = e.m.IsRecording()
			e.m.CloseAll()
		})
		if !recording {
			t.Error("IsRecording is false while the clip is being saved")
		}
		release <- struct{}{}
		e.waitIdle()
		e.check("after cancelling", 0, 0, 0)
		e.checkErrors("after cancelling", 0)
	}
	if !exists(kept) {
		t.Error("the clip that was already kept is gone")
	}
}

// 녹화 중에는 다시 시작할 수 없고, 시작하지 못하면 번호를 쓰거나 창을 남기지 않는다.
func TestManagerStartFailures(t *testing.T) {
	e := newManagerEnv(t)
	for _, r := range []maccapture.Region{managerRegion(14, 200), managerRegion(5120, 2880)} {
		if _, err := e.tryStart(r, time.Second); err == nil {
			t.Errorf("recording %dx%d started, want an error", r.PixelW, r.PixelH)
		}
	}
	e.check("after bad regions", 0, 0, 0)

	macguitest.OnMain(func() { gtHUDSetFailFrame(true) })
	_, err := e.tryStart(managerRegion(testW, testH), time.Second)
	macguitest.OnMain(func() { gtHUDSetFailFrame(false) })
	if err == nil {
		t.Error("recording started without its frame")
	}
	e.waitIdle()
	e.check("after a missing frame", 0, 0, 0)

	first := e.start(10 * time.Second)
	if first.id > 2 {
		t.Errorf("clip number = %d; bad regions used numbers", first.id)
	}
	if rec, err := e.tryStart(managerRegion(testW, testH), time.Second); err == nil || rec != first {
		t.Errorf("a second recording replaced the first one (err %v)", err)
	}
	macguitest.OnMain(e.m.StopActive)
	e.waitIdle()
	e.check("after stopping the first one", 1, 1, 1)
	e.checkErrors("after everything", 0)
}

// 녹화하다가 실패하면 오류를 한 번 알리고 아무것도 남기지 않는다.
func TestManagerReportsRecordingError(t *testing.T) {
	e := newManagerEnv(t)
	macguitest.OnMain(func() { GTSetSource(nil, 100*time.Millisecond) })
	if _, err := e.tryStart(managerRegion(testW, testH), time.Second); err != nil {
		t.Fatal(err)
	}
	e.waitIdle()
	e.checkErrors("after the capture failed", 1)
	e.check("after the capture failed", 0, 0, 0)
}

// 끝낼 때는 파일을 닫을 때까지 기다린 뒤 진행 중인 녹화와 옮기지 못한 영상을 지우고, 다음 실행은 남은 파일을 지운다.
func TestManagerShutdownAndCleanup(t *testing.T) {
	e := newManagerEnv(t)
	e.start(300 * time.Millisecond)
	e.waitIdle()
	rec := e.start(10 * time.Second)
	var took time.Duration
	var clips, partial []string
	macguitest.OnMain(func() {
		begin := time.Now()
		e.m.Shutdown(5 * time.Second)
		took = time.Since(begin)
		clips, partial = e.tempFiles() // 앱은 Shutdown이 돌아온 뒤 곧 끝난다
	})
	if len(clips) != 0 || len(partial) != 0 || exists(rec.path) {
		t.Errorf("Shutdown left temporary files: %v %v", clips, partial)
	}
	if took > 2*time.Second {
		t.Errorf("Shutdown took %v", took)
	}
	e.waitIdle()
	e.check("after Shutdown", 0, 2, 0)
	e.checkErrors("after Shutdown", 0)

	stale := filepath.Join(e.dir, recorder.ClipFileName(9, time.Now()))
	part := stale + ".sb-545379b8-M61ISM"
	other := filepath.Join(e.dir, "notes.txt")
	for _, p := range []string{stale, part, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	macguitest.OnMain(func() { NewManager(func() int { return 1 }, nil) })
	if clips, partial := e.tempFiles(); len(clips) != 1 || len(partial) != 0 || !exists(other) {
		t.Errorf("after the next start: files = %v %v, want only notes.txt", clips, partial)
	}
}
