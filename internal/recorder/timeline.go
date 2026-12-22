package recorder

import (
	"errors"
	"time"
)

const (
	// MaxDuration은 녹화 한 번의 최대 길이다.
	MaxDuration = 15 * time.Second
	// DefaultFPS는 1초에 찍는 화면 수다.
	DefaultFPS = 15
)

// maxEncodeMacroblocks는 H.264 인코더에 요청하는 프레임의 최대 크기이며, 16x16 매크로블록 수로 잰다.
// 36864는 H.264 Level 5.1의 MaxFS 한계(4096x2304 = 256x144 매크로블록)이고, Microsoft H.264
// 인코더 MFT가 지원하는 가장 높은 레벨이다. DefaultFPS에서는 매크로블록 속도(552960/s)도
// Level 5.1의 MaxMBPS인 983040보다 낮다.
const maxEncodeMacroblocks = 36864

// ErrRegionTooLarge는 영역을 H.264로 인코딩할 수 없을 때 돌려준다.
var ErrRegionTooLarge = errors.New("Recording area is too large. Select a smaller region.")

// EvenDimensions는 너비와 높이를 H.264가 요구하는 2 이상의 짝수로 내린다.
func EvenDimensions(w, h int32) (int32, int32) {
	ew := w &^ 1
	eh := h &^ 1
	if ew < 2 {
		ew = 2
	}
	if eh < 2 {
		eh = 2
	}
	return ew, eh
}

// CheckEncodeSize는 인코더 한계를 넘는 프레임 크기(이미 짝수로 맞춘 값)를 거절한다.
func CheckEncodeSize(ew, eh int32) error {
	mbW := (int64(ew) + 15) / 16
	mbH := (int64(eh) + 15) / 16
	if mbW*mbH > maxEncodeMacroblocks {
		return ErrRegionTooLarge
	}
	return nil
}

// frameTimeline은 실제 캡처 시각을 단조 증가하는 MP4 샘플 시간(100ns 단위)으로 바꾼다.
// 늦게 도착한 프레임은 실제 간격만큼 이전 화면을 유지하므로, 캡처 루프가 프레임을 놓치거나
// 지연해도 재생 속도가 실제 시간과 맞는다.
type frameTimeline struct {
	defaultDur int64 // 마지막 프레임의 길이. 뒤에 간격을 잴 프레임이 없어서 기본값을 쓴다
	count      int
	last       int64
}

func newFrameTimeline(defaultDur100ns int64) *frameTimeline {
	if defaultDur100ns <= 0 {
		defaultDur100ns = 1
	}
	return &frameTimeline{defaultDur: defaultDur100ns}
}

// Stamp는 녹화를 시작하고 `elapsed`가 지난 시점에 캡처한 프레임의 샘플 시간을 돌려준다.
// 첫 프레임은 0으로 고정하고, 이후 프레임은 반드시 앞 프레임보다 커진다.
func (t *frameTimeline) Stamp(elapsed time.Duration) int64 {
	ts := elapsed.Nanoseconds() / 100
	switch {
	case t.count == 0:
		ts = 0
	case ts <= t.last:
		ts = t.last + 1
	}
	t.last = ts
	t.count++
	return ts
}

// Frames는 시간을 매긴 프레임 수를 돌려준다.
func (t *frameTimeline) Frames() int { return t.count }

// Length는 재생 길이를 돌려준다. 마지막 샘플 시간에 기본 프레임 길이를 더한 값이다.
func (t *frameTimeline) Length() time.Duration {
	if t.count == 0 {
		return 0
	}
	return time.Duration((t.last + t.defaultDur) * 100)
}
