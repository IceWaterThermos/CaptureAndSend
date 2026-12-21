//go:build windows

package recorder

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

func TestMP4WriterEncodesValidH264MP4(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	outPath := filepath.Join(t.TempDir(), "test_clip.mp4")
	const (
		w   = 321 // intentionally odd to verify even-dimension rounding (320x240)
		h   = 241
		fps = 15
	)

	writer, err := NewMP4Writer(outPath, w, h, fps)
	if err != nil {
		t.Fatalf("NewMP4Writer failed: %v", err)
	}

	frameDur := int64(10_000_000 / fps)
	frame := make([]byte, w*h*4)
	for f := 0; f < 15; f++ {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := (y*w + x) * 4
				frame[i+0] = byte((x + f*10) % 256)
				frame[i+1] = byte((y + f*5) % 256)
				frame[i+2] = byte((f * 17) % 256)
				frame[i+3] = 255
			}
		}
		if err := writer.WriteFrameBGRA(frame, w, h, int64(f)*frameDur, frameDur); err != nil {
			_ = writer.Close()
			t.Fatalf("WriteFrameBGRA(%d) failed: %v", f, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close/Finalize failed: %v", err)
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if len(data) < 1024 {
		t.Fatalf("encoded MP4 unexpectedly small: %d bytes", len(data))
	}
	// ISO BMFF / MP4 container must contain an 'ftyp' box near the beginning and 'moov' atom
	if !bytes.Contains(data[:64], []byte("ftyp")) {
		t.Fatalf("encoded file missing MP4 'ftyp' header")
	}
	if !bytes.Contains(data, []byte("moov")) {
		t.Fatalf("encoded file missing finalized MP4 'moov' atom")
	}
	t.Logf("encoded valid H.264 MP4 (%d bytes) via native Windows Media Foundation", len(data))
}

func TestNewMP4WriterRemovesFileWhenSetupFails(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// 5120x2880은 H.264 인코더의 프레임 크기 한계를 넘으므로, sink writer가 출력 파일을
	// 이미 만든 뒤에 설정이 실패한다.
	outPath := filepath.Join(t.TempDir(), "too_big.mp4")
	if w, err := NewMP4Writer(outPath, 5120, 2880, 15); err == nil {
		_ = w.Close()
		t.Skip("encoder accepted 5120x2880; nothing to verify")
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("output file must be removed after a failed setup, stat err=%v", err)
	}

	// 이미 있던 파일은 우리 것이 아니므로 지우지 않는다.
	existing := filepath.Join(t.TempDir(), "existing.mp4")
	if err := os.WriteFile(existing, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w, err := NewMP4Writer(existing, 5120, 2880, 15); err == nil {
		_ = w.Close()
		t.Skip("encoder accepted 5120x2880; nothing to verify")
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatalf("pre-existing file must be kept: %v", err)
	}
}

func TestHUDAndClipMetricsScaleWithDPI(t *testing.T) {
	h96, h192 := newHUDMetrics(96), newHUDMetrics(192)
	if h96.w != 250 || h96.h != 36 || h96.stopLeft != 78 || h96.fontH != -13 {
		t.Fatalf("96 DPI HUD metrics changed: %+v", h96)
	}
	if h192.w != 2*h96.w || h192.h != 2*h96.h || h192.stopLeft != 2*h96.stopLeft || h192.fontH != 2*h96.fontH {
		t.Fatalf("192 DPI HUD metrics not doubled: %+v", h192)
	}

	c96, c192 := newClipMetrics(1280, 720, 96), newClipMetrics(1280, 720, 192)
	if c96.winW != 362 || c96.winH != 30+203+1 || c96.capH != 30 {
		t.Fatalf("96 DPI clip metrics changed: %+v", c96)
	}
	if c192.winW <= c96.winW*19/10 || c192.capH != 2*c96.capH || c192.btnW != 2*c96.btnW {
		t.Fatalf("192 DPI clip metrics not scaled: %+v", c192)
	}
	// 극단적인 가로세로 비율도 최소/최대 미리보기 상자 안에 들어온다.
	if tall := newClipMetrics(100, 4000, 96); tall.winH > 30+320+1 {
		t.Fatalf("tall clip too high: %+v", tall)
	}
}

func TestClipPlacementStaysInWorkAreaAndCascades(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH, step = int32(362), int32(234), int32(28)
	regions := []win32.Rect{
		{Left: 100, Top: 100, Right: 500, Bottom: 400},
		{Left: 1800, Top: 1000, Right: 1900, Bottom: 1030}, // 오른쪽 아래 모서리 근처
		{Left: -50, Top: -50, Right: 100, Bottom: 100},     // 일부가 작업 영역을 벗어남
	}
	for _, region := range regions {
		seen := map[[2]int32]int32{}
		for slot := int32(0); slot < 8; slot++ {
			x, y := clipPlacement(work, region, winW, winH, slot, step)
			if x < work.Left || y < work.Top || x+winW > work.Right || y+winH > work.Bottom {
				t.Fatalf("region %+v slot %d: card at (%d,%d) leaves the work area", region, slot, x, y)
			}
			if prev, dup := seen[[2]int32{x, y}]; dup {
				t.Fatalf("region %+v: slots %d and %d share position (%d,%d)", region, prev, slot, x, y)
			}
			seen[[2]int32{x, y}] = slot
		}
	}
	if x, y := clipPlacement(work, regions[0], winW, winH, 0, step); x != 100 || y != 100 {
		t.Fatalf("slot 0 should sit on the region's top-left, got (%d,%d)", x, y)
	}
}

type msgStruct struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	priv    uint32
}

// pumpUntil은 cond가 참이 되거나 timeout이 지날 때까지 이 스레드의 창 메시지를 처리한다.
func pumpUntil(cond func() bool, timeout time.Duration) bool {
	peek := modUser32.NewProc("PeekMessageW")
	translate := modUser32.NewProc("TranslateMessage")
	dispatch := modUser32.NewProc("DispatchMessageW")
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var msg msgStruct
		for {
			r, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if r == 0 {
				break
			}
			translate.Call(uintptr(unsafe.Pointer(&msg)))
			dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

func newTestManager(t *testing.T, ids *atomic.Int32) *Manager {
	t.Helper()
	recordingsDirOverride = t.TempDir()
	t.Cleanup(func() { recordingsDirOverride = "" })
	// 직접 만든다. NewManager를 쓰면 앱의 실제 녹화 폴더를 정리해 버리기 때문이다.
	return &Manager{
		allocID: func() int { return int(ids.Add(1)) },
		clips:   make(map[uintptr]*clipWindow),
	}
}

func dirFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestRecordingLifecycleStopCancelAndShutdown(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var ids atomic.Int32
	m := newTestManager(t, &ids)
	region := win32.Rect{Left: 0, Top: 0, Right: 320, Bottom: 240}
	// 녹화 종료 알림은 시작된 녹화마다 정확히 한 번 온다. 앱은 이 알림으로 캡처 제외를 푼다.
	ended := 0
	m.SetOnRecordingEnded(func() { ended++ })
	// 앱처럼 다 쓴 클립을 보관 폴더로 옮긴다. 녹화 중인 파일은 임시 폴더에 있어야 한다.
	archive := t.TempDir()
	m.SetClipArchiver(func(id int, tmp string) (string, error) {
		if filepath.Dir(tmp) != recordingsDirOverride || !isClipFileName(filepath.Base(tmp)) {
			t.Errorf("archiver got %q, want a temporary clip file", tmp)
		}
		dst := filepath.Join(archive, fmt.Sprintf("%02d.mp4", id))
		return dst, os.Rename(tmp, dst)
	})

	// 너무 큰 영역은 HUD가 뜨거나 번호를 쓰기 전에 거절한다.
	if err := m.StartRegion(win32.Rect{Left: 0, Top: 0, Right: 7680, Bottom: 4320}, time.Second, nil); err == nil || err != ErrRegionTooLarge {
		t.Fatalf("oversized region: err=%v", err)
	}
	if ids.Load() != 0 || m.IsRecording() || ended != 0 {
		t.Fatalf("rejected region must not allocate a number or start a recording (ended=%d)", ended)
	}

	// 1. 정상적으로 멈추면 녹화를 시작할 때 배정한 번호의 클립이 남는다.
	if err := m.StartRegion(region, 5*time.Second, func(err error) { t.Errorf("recording error: %v", err) }); err != nil {
		t.Skipf("recording unavailable in this session: %v", err)
	}
	if ids.Load() != 1 {
		t.Fatalf("number must be allocated at start, allocations=%d", ids.Load())
	}
	// 녹화하는 동안 영역 둘레에 빨간 테두리 창이 있고, 녹화가 끝나면 HUD와 함께 닫힌다.
	frame := activeFrame(m)
	checkRecFrame(t, frame, region)
	time.Sleep(700 * time.Millisecond)
	m.StopActive()
	if !pumpUntil(func() bool { return m.Count() == 1 && !m.IsRecording() }, 5*time.Second) {
		t.Fatalf("clip window did not appear after stop (count=%d)", m.Count())
	}
	if isWindow(frame) {
		t.Fatal("frame window must close when the recording stops")
	}
	if ended != 1 {
		t.Fatalf("recording-ended calls after stop = %d, want 1", ended)
	}
	clips := m.Clips()
	clip := clips[0]
	if clip.ID != 1 || clip.Region != region {
		t.Fatalf("unexpected clip: id=%d region=%+v", clip.ID, clip.Region)
	}
	// 아래 경계는 녹화가 실제로 프레임을 담았는지만 본다. 다른 패키지 테스트와 함께 돌면 캡처 루프가 늦게
	// 시작해 길이가 0.1초 안팎까지 줄 수 있다.
	if clip.Duration < 30*time.Millisecond || clip.Duration > 2*time.Second {
		t.Fatalf("clip duration %v does not match the sub-second recording", clip.Duration)
	}
	if !clip.Saved || clip.FilePath != filepath.Join(archive, "01.mp4") {
		t.Fatalf("finished clip must be moved to the archive: saved=%v path=%q", clip.Saved, clip.FilePath)
	}
	if st, err := os.Stat(clip.FilePath); err != nil || st.Size() < 1024 {
		t.Fatalf("clip file missing or tiny: %v", err)
	}

	// 2. 녹화 중 CloseAll은 녹화를 취소한다. 새 클립 창도 임시 파일도 남지 않는다. 열려 있던 클립 카드는 닫히지만
	// 보관 폴더로 옮긴 파일은 남는다.
	if err := m.StartRegion(region, 5*time.Second, nil); err != nil {
		t.Fatalf("second recording: %v", err)
	}
	if ids.Load() != 2 {
		t.Fatalf("allocations=%d, want 2", ids.Load())
	}
	frame = activeFrame(m)
	time.Sleep(300 * time.Millisecond)
	firstFile := clip.FilePath
	m.CloseAll()
	if !pumpUntil(func() bool { return !m.IsRecording() && m.Count() == 0 }, 5*time.Second) {
		t.Fatalf("CloseAll did not finish (recording=%v count=%d)", m.IsRecording(), m.Count())
	}
	if frame == 0 || isWindow(frame) {
		t.Fatalf("cancelled recording must close its frame window (hwnd=0x%x)", frame)
	}
	pumpUntil(func() bool { return false }, 200*time.Millisecond)
	if m.Count() != 0 {
		t.Fatalf("cancelled recording must not open a clip window, count=%d", m.Count())
	}
	if ended != 2 {
		t.Fatalf("recording-ended calls after cancel = %d, want 2", ended)
	}
	if left := dirFiles(t, recordingsDirOverride); len(left) != 0 {
		t.Fatalf("recording files left behind after CloseAll: %v (first clip was %s)", left, firstFile)
	}
	if _, err := os.Stat(firstFile); err != nil {
		t.Fatalf("closing the card of a saved clip must keep its file: %v", err)
	}

	// 3. 녹화 중 Shutdown은 writer를 기다리고, 파일을 지우고, 클립을 닫는다.
	if err := m.StartRegion(region, 5*time.Second, nil); err != nil {
		t.Fatalf("third recording: %v", err)
	}
	frame = activeFrame(m)
	time.Sleep(300 * time.Millisecond)
	begin := time.Now()
	m.Shutdown(3 * time.Second)
	if time.Since(begin) > 3*time.Second {
		t.Fatalf("Shutdown took %v", time.Since(begin))
	}
	if frame == 0 || isWindow(frame) {
		t.Fatalf("Shutdown must close the frame window (hwnd=0x%x)", frame)
	}
	if m.IsRecording() {
		t.Fatal("still recording after Shutdown")
	}
	if ended != 3 {
		t.Fatalf("recording-ended calls after Shutdown = %d, want 3", ended)
	}
	if left := dirFiles(t, recordingsDirOverride); len(left) != 0 {
		t.Fatalf("recording files left behind after Shutdown: %v", left)
	}
}
