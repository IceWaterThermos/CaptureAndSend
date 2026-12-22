package macrecorder

import (
	"errors"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

func region(pw, ph int, scale float64) maccapture.Region {
	return maccapture.Region{PixelW: pw, PixelH: ph, W: float64(pw) / scale, H: float64(ph) / scale, Scale: scale}
}

func TestEncodeSize(t *testing.T) {
	tests := []struct {
		name string
		r    maccapture.Region
		w, h int
		err  error
	}{
		{"as is", region(640, 480, 1), 640, 480, nil},
		{"odd size", region(641, 481, 1), 640, 480, nil},
		{"smallest", region(16, 16, 1), 16, 16, nil},
		{"4K", region(3840, 2160, 2), 3840, 2160, nil},
		{"largest", region(4096, 2304, 1), 4096, 2304, nil},
		// 5K 화면 전체는 인코더 한계를 넘으므로 포인트 크기로 줄인다.
		{"5K retina", region(5120, 2880, 2), 2560, 1440, nil},
		{"6K retina", region(6016, 3384, 2), 3008, 1692, nil},
		{"5K at 1x", region(5120, 2880, 1), 0, 0, recorder.ErrRegionTooLarge},
		{"too large even at points", region(10240, 5760, 2), 0, 0, recorder.ErrRegionTooLarge},
	}
	for _, tt := range tests {
		w, h, err := encodeSize(tt.r)
		if w != tt.w || h != tt.h || !errors.Is(err, tt.err) {
			t.Errorf("%s: got %dx%d, %v, want %dx%d, %v", tt.name, w, h, err, tt.w, tt.h, tt.err)
		}
	}
	for _, r := range []maccapture.Region{region(15, 200, 1), region(200, 15, 1), region(0, 0, 1), region(17, 14, 2)} {
		if w, h, err := encodeSize(r); err == nil {
			t.Errorf("%dx%d: got %dx%d, want an error", r.PixelW, r.PixelH, w, h)
		}
	}
}

func TestBitrateFor(t *testing.T) {
	tests := []struct{ w, h, want int }{
		{16, 16, 2_000_000},
		{1000, 1000, 2_000_000},
		{1920, 1080, 4_147_200},
		{3840, 2160, 16_000_000},
	}
	for _, tt := range tests {
		if got := bitrateFor(tt.w, tt.h); got != tt.want {
			t.Errorf("bitrateFor(%d, %d) = %d, want %d", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestMaxFramesFor(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want int
	}{
		{recorder.MaxDuration, 225},
		{time.Second, 15},
		{time.Millisecond, 1},
	}
	for _, tt := range tests {
		if got := maxFramesFor(tt.d); got != tt.want {
			t.Errorf("maxFramesFor(%v) = %d, want %d", tt.d, got, tt.want)
		}
	}
}
