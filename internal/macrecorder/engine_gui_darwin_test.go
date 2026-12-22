//go:build darwin && guitest

package macrecorder

import (
	"bytes"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 녹화 엔진을 시험한다. 화면 대신 테스트가 만든 장면을 넣고, 만들어진 MP4를 다시 읽어 확인한다.

const testW, testH = 320, 200

type rgb [3]uint8

var (
	red   = rgb{220, 40, 40}
	green = rgb{30, 180, 60}
	blue  = rgb{40, 70, 210}
	gray  = rgb{128, 128, 128}
	white = rgb{255, 255, 255}
	black = rgb{0, 0, 0}
)

// quadrants는 네 귀퉁이의 색이 다른 그림을 만든다. 뒤집히거나 돌아가면 색의 자리가 바뀐다.
func quadrants(w, h int, tl, tr, bl, br rgb) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := tl
			switch {
			case y < h/2 && x >= w/2:
				c = tr
			case y >= h/2 && x < w/2:
				c = bl
			case y >= h/2:
				c = br
			}
			o := y*img.Stride + x*4
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = c[0], c[1], c[2], 255
		}
	}
	return img
}

func solid(w, h int, c rgb) *image.RGBA {
	return quadrants(w, h, c, c, c, c)
}

// checkQuadrants는 영상 장면의 네 귀퉁이 색이 기대와 같은지 본다. H.264로 줄인 색이라 조금 다를 수 있다.
func checkQuadrants(t *testing.T, what string, img *image.RGBA, want [4]rgb) {
	t.Helper()
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for i, p := range []image.Point{{w / 4, h / 4}, {w * 3 / 4, h / 4}, {w / 4, h * 3 / 4}, {w * 3 / 4, h * 3 / 4}} {
		c := img.RGBAAt(p.X, p.Y)
		got := rgb{c.R, c.G, c.B}
		for k := range got {
			if d := int(got[k]) - int(want[i][k]); d < -8 || d > 8 {
				t.Errorf("%s: color at %v = %v, want about %v", what, p, got, want[i])
				break
			}
		}
	}
}

// engineRun은 엔진 하나를 돌리며 받은 콜백을 모은다.
type engineRun struct {
	path     string
	e        *engine
	started  chan time.Time
	finished chan result
	done     chan struct{}
}

func testRegion(w, h int) maccapture.Region {
	return maccapture.Region{DisplayID: 1, W: float64(w), H: float64(h), PixelW: w, PixelH: h, Scale: 1}
}

// runEngine은 setup이 정한 장면으로 녹화를 시작한다.
func runEngine(t *testing.T, w, h int, maxDur time.Duration, setup func()) *engineRun {
	t.Helper()
	r := &engineRun{
		path:     filepath.Join(t.TempDir(), "clip.mp4"),
		started:  make(chan time.Time, 4),
		finished: make(chan result, 4),
		done:     make(chan struct{}, 4),
	}
	r.e = &engine{
		w: w, h: h,
		onStarted:  func() { r.started <- time.Now() },
		onFinished: func(res result) { r.finished <- res },
		onDone:     func() { r.done <- struct{}{} },
	}
	macguitest.OnMain(func() {
		gtResetSource()
		if setup != nil {
			setup()
		}
		startEngine(r.e, testRegion(w, h), maxDur, r.path)
	})
	return r
}

func (r *engineRun) waitStarted(t *testing.T) time.Time {
	t.Helper()
	select {
	case at := <-r.started:
		return at
	case <-time.After(5 * time.Second):
		t.Fatal("the recording did not start")
		return time.Time{}
	}
}

func (r *engineRun) stop(cancel bool) {
	macguitest.OnMain(func() { r.e.stop(cancel) })
}

// wait는 녹화가 끝날 때까지 기다리고, 콜백이 한 번씩만 불렸는지 본다.
func (r *engineRun) wait(t *testing.T) result {
	t.Helper()
	var res result
	select {
	case res = <-r.finished:
	case <-time.After(10 * time.Second):
		t.Fatal("the recording did not finish")
	}
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		t.Fatal("onDone was not called")
	}
	// 끝난 녹화를 다시 멈추거나 취소해도 아무 일이 없어야 한다.
	r.stop(false)
	r.stop(true)
	macguitest.Settle(50 * time.Millisecond)
	if len(r.finished) != 0 || len(r.done) != 0 {
		t.Error("a callback was called more than once")
	}
	return res
}

func (r *engineRun) checkNoFile(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(r.path); !os.IsNotExist(err) {
		t.Errorf("the video file was left behind (stat: %v)", err)
	}
}

func near(got, want, tolerance time.Duration) bool {
	d := got - want
	return d >= -tolerance && d <= tolerance
}

// 장면이 바뀐 때와 색, 방향이 영상에 그대로 남고, 멈춘 때까지 길이가 이어진다.
func TestEngineRecordsFrames(t *testing.T) {
	first := quadrants(testW, testH, red, green, blue, gray)
	second := quadrants(testW, testH, white, black, green, red)
	before := time.Now()
	r := runEngine(t, testW, testH, 5*time.Second, func() {
		gtAddFrame(first, 50*time.Millisecond)
		gtAddFrame(second, 1050*time.Millisecond)
	})
	started := r.waitStarted(t)
	time.Sleep(1800 * time.Millisecond)
	stopped := time.Since(started)
	r.stop(false)
	res := r.wait(t)
	if res.err != nil {
		t.Fatalf("recording failed: %v", res.err)
	}
	if !near(res.duration, stopped, 150*time.Millisecond) {
		t.Errorf("duration = %v, stopped after %v", res.duration, stopped)
	}
	if res.startedAt.Before(before.Add(-time.Second)) || res.startedAt.After(started.Add(time.Second)) {
		t.Errorf("startedAt = %v, want about %v", res.startedAt, started)
	}
	if !bytes.Equal(res.thumb, first.Pix) {
		t.Error("thumb is not the first frame")
	}
	if res.early != "" {
		t.Errorf("early = %q, want none", res.early)
	}

	v, err := gtReadVideo(r.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("video: %+v", v)
	if v.Codec != "avc1" || v.Width != testW || v.Height != testH {
		t.Errorf("video is %s %dx%d, want avc1 %dx%d", v.Codec, v.Width, v.Height, testW, testH)
	}
	if !near(v.Duration, res.duration, 20*time.Millisecond) {
		t.Errorf("file duration = %v, reported %v", v.Duration, res.duration)
	}
	if want := int(math.Round(res.duration.Seconds() * 15)); v.Samples < want-3 || v.Samples > want {
		t.Errorf("file has %d frames, want about %d", v.Samples, want)
	}
	for _, c := range []struct {
		at   time.Duration
		want [4]rgb
	}{
		{0, [4]rgb{red, green, blue, gray}},
		{800 * time.Millisecond, [4]rgb{red, green, blue, gray}},
		{1300 * time.Millisecond, [4]rgb{white, black, green, red}},
		{res.duration - 40*time.Millisecond, [4]rgb{white, black, green, red}},
	} {
		img, err := gtVideoFrame(r.path, c.at, testW, testH)
		if err != nil {
			t.Error(err)
			continue
		}
		checkQuadrants(t, c.at.String(), img, c.want)
	}

	// 재생 정보(moov)가 영상 자료(mdat)보다 앞에 있어야 다 받기 전에 재생할 수 있다.
	data, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	if moov, mdat := bytes.Index(data, []byte("moov")), bytes.Index(data, []byte("mdat")); moov < 0 || mdat < 0 || moov > mdat {
		t.Errorf("moov at %d, mdat at %d, want moov first", moov, mdat)
	}
}

// 화면이 한 번도 바뀌지 않아도 실제 시간만큼 길어지고, 최대 길이에 이르면 스스로 끝난다.
func TestEngineStopsAtMaxDuration(t *testing.T) {
	r := runEngine(t, testW, testH, time.Second, func() {
		gtAddFrame(solid(testW, testH, green), 0)
	})
	started := r.waitStarted(t)
	res := r.wait(t)
	if res.err != nil {
		t.Fatalf("recording failed: %v", res.err)
	}
	if took := time.Since(started); took < 900*time.Millisecond || took > 2*time.Second {
		t.Errorf("the recording ended after %v, want about 1s", took)
	}
	if res.duration != time.Second {
		t.Errorf("duration = %v, want 1s", res.duration)
	}
	v, err := gtReadVideo(r.path)
	if err != nil {
		t.Fatal(err)
	}
	if !near(v.Duration, time.Second, 20*time.Millisecond) || v.Samples < 13 || v.Samples > 15 {
		t.Errorf("video = %+v, want 1s and about 15 frames", v)
	}
}

func TestEngineCancel(t *testing.T) {
	r := runEngine(t, testW, testH, 5*time.Second, func() {
		gtAddFrame(solid(testW, testH, red), 0)
	})
	r.waitStarted(t)
	time.Sleep(200 * time.Millisecond)
	r.stop(true)
	if res := r.wait(t); !errors.Is(res.err, errCancelled) {
		t.Errorf("err = %v, want errCancelled", res.err)
	}
	r.checkNoFile(t)

	// 시작하자마자 취소해도 끝난다.
	r = runEngine(t, testW, testH, 5*time.Second, nil)
	r.stop(true)
	if res := r.wait(t); !errors.Is(res.err, errCancelled) {
		t.Errorf("cancel right after the start: err = %v, want errCancelled", res.err)
	}
	r.checkNoFile(t)
}

func TestEngineWithoutFrames(t *testing.T) {
	r := runEngine(t, testW, testH, 5*time.Second, func() {
		gtSetStartTimeout(300 * time.Millisecond)
	})
	if res := r.wait(t); res.err == nil || !strings.Contains(res.err.Error(), "did not respond in time") {
		t.Errorf("err = %v, want a timeout", res.err)
	}
	r.checkNoFile(t)

	r = runEngine(t, testW, testH, 5*time.Second, nil)
	macguitest.Settle(100 * time.Millisecond)
	r.stop(false)
	if res := r.wait(t); res.err == nil || !strings.Contains(res.err.Error(), "no video frames captured") {
		t.Errorf("stopped before the first frame: err = %v", res.err)
	}
	r.checkNoFile(t)
	if len(r.started) != 0 {
		t.Error("onStarted was called without a frame")
	}
}

// macOS가 화면 전달을 끊으면 그때까지 찍은 것을 저장하고, 찍은 것이 없으면 오류로 끝낸다.
func TestEngineSourceStopped(t *testing.T) {
	r := runEngine(t, testW, testH, 5*time.Second, func() {
		gtAddFrame(solid(testW, testH, blue), 0)
		gtFailAt(600*time.Millisecond, true)
	})
	res := r.wait(t)
	if res.err != nil || res.early == "" {
		t.Fatalf("err = %v, early = %q, want a saved clip and a reason", res.err, res.early)
	}
	if !near(res.duration, 600*time.Millisecond, 150*time.Millisecond) {
		t.Errorf("duration = %v, want about 0.6s", res.duration)
	}
	if _, err := gtReadVideo(r.path); err != nil {
		t.Error(err)
	}

	r = runEngine(t, testW, testH, 5*time.Second, func() {
		gtFailAt(100*time.Millisecond, false)
	})
	if res := r.wait(t); res.err == nil || !strings.Contains(res.err.Error(), "the test stopped the capture") {
		t.Errorf("err = %v, want the reason macOS gave", res.err)
	}
	r.checkNoFile(t)
}

// 파일 쓰기가 깨진 뒤에 녹화를 끝내면 AVAssetWriter가 예외를 던진다. 앱이 죽지 않고 실패로 끝나야 한다.
func TestEngineWriterFailsBeforeFinish(t *testing.T) {
	r := runEngine(t, testW, testH, 5*time.Second, func() {
		gtAddFrame(solid(testW, testH, blue), 0)
		gtFailAt(400*time.Millisecond, false)
		gtBreakWriter()
	})
	if res := r.wait(t); res.err == nil || !strings.Contains(res.err.Error(), "cannot write the video file") {
		t.Errorf("err = %v, want a write error", res.err)
	}
	r.checkNoFile(t)
}

func TestEngineCannotWrite(t *testing.T) {
	r := &engineRun{
		path:     filepath.Join(t.TempDir(), "missing", "clip.mp4"),
		started:  make(chan time.Time, 1),
		finished: make(chan result, 4),
		done:     make(chan struct{}, 4),
	}
	r.e = &engine{
		w: testW, h: testH,
		onStarted:  func() { r.started <- time.Now() },
		onFinished: func(res result) { r.finished <- res },
		onDone:     func() { r.done <- struct{}{} },
	}
	macguitest.OnMain(func() {
		gtResetSource()
		gtAddFrame(solid(testW, testH, red), 0)
		startEngine(r.e, testRegion(testW, testH), time.Second, r.path)
	})
	if res := r.wait(t); res.err == nil {
		t.Error("recording into a missing folder did not fail")
	}
}

// 인코더가 받는 가장 큰 크기와 가장 작은 크기, 아주 넓거나 높은 크기도 쓸 수 있다.
func TestEngineSizeLimits(t *testing.T) {
	for _, s := range []image.Point{{minEncodeSize, minEncodeSize}, {4096, 2304}, {18, 1000}, {5120, 1440}, {7680, 1080}, {1440, 5120}} {
		r := runEngine(t, s.X, s.Y, 400*time.Millisecond, func() {
			gtAddFrame(solid(s.X, s.Y, green), 0)
		})
		res := r.wait(t)
		if res.err != nil {
			t.Errorf("%v: %v", s, res.err)
			continue
		}
		v, err := gtReadVideo(r.path)
		if err != nil {
			t.Errorf("%v: %v", s, err)
			continue
		}
		if v.Width != s.X || v.Height != s.Y {
			t.Errorf("%v: video is %dx%d", s, v.Width, v.Height)
		}
	}
}

// 실제 ScreenCaptureKit으로 이 앱의 창을 찍어, 고른 자리의 장면이 고른 크기로 들어오는지 본다.
func TestEngineCapturesScreen(t *testing.T) {
	const x, y = 300, 260
	r := &engineRun{
		path:     filepath.Join(t.TempDir(), "clip.mp4"),
		started:  make(chan time.Time, 4),
		finished: make(chan result, 4),
		done:     make(chan struct{}, 4),
	}
	r.e = &engine{
		w: testW, h: testH,
		onStarted:  func() { r.started <- time.Now() },
		onFinished: func(res result) { r.finished <- res },
		onDone:     func() { r.done <- struct{}{} },
	}
	var closers []func()
	macguitest.OnMain(func() {
		gtResetSource()
		gtUseOwnWindows()
		for i, c := range []uint32{0xDC2828, 0x1EB43C, 0x2846D2, 0x808080} {
			closers = append(closers, gtShowWindow(rect{
				X: x + float64(i%2)*testW/2, Y: y + float64(i/2)*testH/2, W: testW / 2, H: testH / 2,
			}, c))
		}
	})
	defer macguitest.OnMain(func() {
		for _, c := range closers {
			c()
		}
	})
	macguitest.Settle(300 * time.Millisecond)
	macguitest.OnMain(func() {
		reg := testRegion(testW, testH)
		reg.DisplayID = gtMainDisplay()
		reg.X, reg.Y, reg.PixelX, reg.PixelY = x, y, x, y
		startEngine(r.e, reg, 5*time.Second, r.path)
	})
	r.waitStarted(t)
	time.Sleep(time.Second)
	r.stop(false)
	res := r.wait(t)
	if res.err != nil {
		t.Fatal(res.err)
	}
	v, err := gtReadVideo(r.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("video: %+v", v)
	img, err := gtVideoFrame(r.path, 500*time.Millisecond, testW, testH)
	if err != nil {
		t.Fatal(err)
	}
	macguitest.SavePNG(t, "frame", img)
	checkQuadrants(t, "screen", img, [4]rgb{red, green, blue, gray})
}
