// Package macrecorder는 맥에서 화면 영역을 짧은 H.264 MP4로 녹화하고, 녹화한 영상을 카드 창으로 보여 준다.
// Windows 판 internal/recorder를 ScreenCaptureKit, AVFoundation, AppKit으로 옮긴 것이다. 공개 함수는 따로 적지 않았으면
// 메인 스레드에서 부르고, 돌려주는 오류의 문구는 알림 본문에 그대로 보이므로 패키지 이름을 붙이지 않는다.
package macrecorder

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

// ClipArchiver는 녹화를 마친 임시 파일을 보관할 곳으로 옮기고 새 경로를 돌려준다. 백그라운드 스레드에서 불린다.
type ClipArchiver func(id int, tmpPath string) (string, error)

// Manager는 진행 중인 녹화와 열려 있는 영상 카드를 맡는다.
type Manager struct {
	allocID        func() int
	onClipsChanged func()
	archiver       ClipArchiver

	active *recording
	cards  map[*card]struct{}
}

// recording은 진행 중인 녹화 하나다.
type recording struct {
	id        int
	path      string
	region    rect
	engine    *engine
	hud       *hud
	onError   func(error)
	archiver  ClipArchiver
	cancelled atomic.Bool

	done chan struct{} // 파일을 다 쓰고 옮겼거나 지웠으면 닫힌다
	clip *Clip         // done이 닫힌 뒤에 읽는다
	err  error         // done이 닫힌 뒤에 읽는다
}

// NewManager는 Manager를 만든다. allocID는 클립 번호를 발급하고, onClipsChanged는 열린 카드 수가 바뀔 때 불린다. 임시
// 녹화 폴더에 이전 실행이 남긴 파일은 지운다. 그 폴더에는 녹화 중인 파일과 캡처 폴더로 옮기지 못한 클립만 있고, 둘 다
// 실행이 끝나면 쓸모가 없다.
func NewManager(allocID func() int, onClipsChanged func()) *Manager {
	if n := recorder.CleanupStaleClips(recorder.RecordingsDirPath()); n > 0 {
		log.Printf("[recorder] 남은 녹화 파일 %d개를 지웠다", n)
	}
	return &Manager{allocID: allocID, onClipsChanged: onClipsChanged, cards: make(map[*card]struct{})}
}

// SetClipArchiver는 녹화를 마친 클립 파일을 옮겨 보관할 함수를 정한다. 다음 녹화부터 쓴다. 정하지 않으면 클립은 임시
// 파일로 남고 카드를 닫을 때 지운다.
func (m *Manager) SetClipArchiver(fn ClipArchiver) {
	m.archiver = fn
}

// IsRecording은 녹화가 진행 중인지 알려 준다. 멈춘 뒤 파일을 마저 쓰는 동안도 진행 중이다.
func (m *Manager) IsRecording() bool {
	return m.active != nil
}

// Count는 열려 있는 영상 카드 수를 돌려준다.
func (m *Manager) Count() int {
	return len(m.cards)
}

// StopActive는 진행 중인 녹화가 있으면 멈추고, 결과를 클립으로 남긴다.
func (m *Manager) StopActive() {
	if m.active != nil {
		m.active.engine.stop(false)
	}
}

// CloseAll은 진행 중인 녹화를 취소하고 열려 있는 영상 카드를 모두 닫는다. 취소한 녹화는 카드가 뜨지 않고 임시 파일도
// 지운다. 취소하기 전에 이미 캡처 폴더로 옮긴 파일은 남긴다.
func (m *Manager) CloseAll() {
	if m.active != nil {
		m.active.cancel()
	}
	m.closeCards()
}

// Shutdown은 앱을 끝낼 때 부른다. 진행 중인 녹화를 취소하고 파일을 닫을 때까지 최대 timeout만큼 기다린 뒤, 카드를 모두
// 닫는다. 캡처 폴더로 옮긴 클립은 남기고 옮기지 못한 임시 클립만 지운다. 녹화 엔진은 메인 스레드를 기다리지 않으므로
// 여기서 기다려도 교착이 생기지 않는다.
func (m *Manager) Shutdown(timeout time.Duration) {
	if rec := m.active; rec != nil {
		rec.cancel()
		select {
		case <-rec.done:
		case <-time.After(timeout):
			log.Printf("[recorder] 종료 처리 중 녹화가 %v 안에 끝나지 않았다", timeout)
		}
		removeTempRecording(rec.path)
		rec.hud.close()
	}
	m.closeCards()
}

func (m *Manager) closeCards() {
	open := make([]*card, 0, len(m.cards))
	for c := range m.cards {
		open = append(open, c)
	}
	for _, c := range open {
		c.close()
	}
}

// StartRegion은 영역 r을 최대 maxDur(기본값이자 최댓값은 recorder.MaxDuration) 동안 녹화하기 시작한다. 녹화가 끝나면
// 영상 카드를 띄운다. 시작한 뒤에 난 오류는 onError로 알린다. 클립 번호를 여기서 발급하므로, 녹화 중에 찍은 스크린샷보다
// 번호가 앞선다.
func (m *Manager) StartRegion(r maccapture.Region, maxDur time.Duration, onError func(error)) error {
	if m.active != nil {
		return errors.New("a recording is already in progress")
	}
	if maxDur <= 0 || maxDur > recorder.MaxDuration {
		maxDur = recorder.MaxDuration
	}
	w, h, err := encodeSize(r)
	if err != nil {
		return err
	}
	dir := recorder.RecordingsDirPath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	rec := &recording{
		id:       m.allocID(),
		region:   rect{X: r.X, Y: r.Y, W: r.W, H: r.H},
		onError:  onError,
		archiver: m.archiver,
		done:     make(chan struct{}),
	}
	rec.path = filepath.Join(dir, recorder.ClipFileName(rec.id, time.Now()))
	rec.hud, err = openHUD(rec.region, maxDur, m.StopActive)
	if err != nil {
		return fmt.Errorf("failed to show the recording bar: %w", err)
	}
	rec.engine = &engine{
		w:          w,
		h:          h,
		onStarted:  func() { rec.hud.start(time.Now()) },
		onFinished: rec.finished,
		onDone:     func() { m.finishActive(rec) },
	}
	m.active = rec
	startEngine(rec.engine, r, maxDur, rec.path)
	log.Printf("[recorder] recording #%d size=%dx%d origin=(%.0f,%.0f)", rec.id, w, h, r.X, r.Y)
	return nil
}

// cancel은 녹화를 멈추고 결과를 버린다.
func (rec *recording) cancel() {
	rec.cancelled.Store(true)
	rec.engine.stop(true)
}

// finished는 녹화 파일이 닫힌 뒤 백그라운드에서 불린다. 다 쓴 파일만 캡처 폴더로 옮긴다. 녹화 중에는 임시 폴더에 써서
// 반쯤 쓴 파일이 캡처 폴더에 남지 않게 한다.
func (rec *recording) finished(res result) {
	defer close(rec.done)
	if res.err == nil && rec.cancelled.Load() {
		res.err = errCancelled // 저장하는 사이에 취소했다
	}
	if res.err != nil {
		removeTempRecording(rec.path)
		rec.err = res.err
		return
	}
	if res.early != "" {
		log.Printf("[recorder] macOS stopped the screen capture for #%d early: %s", rec.id, res.early)
	}
	rec.clip = &Clip{
		ID:         rec.id,
		FilePath:   rec.path,
		CapturedAt: res.startedAt,
		Width:      rec.engine.w,
		Height:     rec.engine.h,
		Duration:   res.duration,
		Thumb:      res.thumb,
		Region:     rec.region,
	}
	if rec.archiver == nil {
		return
	}
	path, err := rec.archiver(rec.id, rec.path)
	if err != nil {
		log.Printf("[recorder] 캡처 폴더로 옮기지 못해 클립 #%d 파일을 임시 폴더에 둔다: %v", rec.id, err)
		return
	}
	rec.clip.FilePath = path
	rec.clip.Saved = true
}

// finishActive는 녹화가 끝난 뒤 메인 스레드에서 멈춤 막대를 닫고 결과를 보여 준다.
func (m *Manager) finishActive(rec *recording) {
	if m.active != rec {
		return
	}
	m.active = nil
	rec.hud.close()
	switch {
	case rec.err == nil && !rec.cancelled.Load():
		m.openClip(rec.clip)
	case rec.err == nil:
		rec.clip.discardFile() // 파일을 옮기는 사이에 취소했다
	case errors.Is(rec.err, errCancelled):
		log.Printf("[recorder] recording #%d cancelled", rec.id)
	case rec.onError != nil:
		rec.onError(rec.err)
	}
}

// openClip은 clip의 카드를 띄운다.
func (m *Manager) openClip(clip *Clip) {
	used := make([]point, 0, len(m.cards))
	for c := range m.cards {
		used = append(used, c.origin)
	}
	c, err := openCard(clip, used, m.cardClosed)
	clip.Thumb = nil // 카드가 줄인 그림을 따로 가진다
	if err != nil {
		log.Printf("[recorder] failed to open the card for #%d: %v", clip.ID, err)
		clip.discardFile()
		return
	}
	m.cards[c] = struct{}{}
	log.Printf("[recorder] saved #%d size=%dx%d duration=%.1fs kept=%v",
		clip.ID, clip.Width, clip.Height, clip.Duration.Seconds(), clip.Saved)
	if m.onClipsChanged != nil {
		m.onClipsChanged()
	}
}

// cardClosed는 카드가 닫힌 뒤 불린다. 보관하지 않은 클립 파일은 여기서 지운다.
func (m *Manager) cardClosed(c *card) {
	if _, ok := m.cards[c]; !ok {
		return
	}
	delete(m.cards, c)
	c.clip.discardFile()
	if m.onClipsChanged != nil {
		m.onClipsChanged()
	}
}
