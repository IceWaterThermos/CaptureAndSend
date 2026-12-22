package macrecorder

/*
#include <stdlib.h>
#include "engine_darwin.h"
*/
import "C"

import (
	"errors"
	"math"
	"sync"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

// errCancelled는 의도적으로 버린 녹화를 나타내며, 오류로 알리지 않는다.
var errCancelled = errors.New("recording cancelled")

const (
	// minEncodeSize보다 가로나 세로가 작은 영상은 만들지 않는다(픽셀).
	minEncodeSize = 16

	// 평균 비트레이트(bit/s)는 픽셀 수에 맞추되 이 범위 안에 둔다. 1920×1080이면 약 4 Mbit/s로 Windows 판과 같다.
	minBitrate = 2_000_000
	maxBitrate = 16_000_000
)

// encodeSize는 녹화 영역 r을 담을 영상의 픽셀 크기를 정한다. 보통은 화면의 픽셀 그대로다. 인코더가 받는 크기를 넘으면
// 화면의 포인트 크기로 줄인다(레티나 화면에서 5K 화면 전체를 고른 경우 등). 그래도 넘으면 오류다.
func encodeSize(r maccapture.Region) (w, h int, err error) {
	ew, eh := recorder.EvenDimensions(int32(r.PixelW), int32(r.PixelH))
	if ew < minEncodeSize || eh < minEncodeSize {
		return 0, 0, errors.New("recording area is too small")
	}
	err = recorder.CheckEncodeSize(ew, eh)
	if err != nil && r.Scale > 1 {
		ew, eh = recorder.EvenDimensions(int32(math.Round(r.W)), int32(math.Round(r.H)))
		err = recorder.CheckEncodeSize(ew, eh)
	}
	if err != nil {
		return 0, 0, err
	}
	return int(ew), int(eh), nil
}

// bitrateFor는 w×h 영상의 평균 비트레이트(bit/s)를 정한다.
func bitrateFor(w, h int) int {
	return min(max(w*h*2, minBitrate), maxBitrate)
}

// maxFramesFor는 최대 길이 d를 장면 수로 바꾼다.
func maxFramesFor(d time.Duration) int {
	return max(int(d*recorder.DefaultFPS/time.Second), 1)
}

// result는 녹화 한 번의 결과다.
type result struct {
	err       error // 저장했으면 nil, 취소했으면 errCancelled
	duration  time.Duration
	startedAt time.Time
	thumb     []byte // 첫 장면(RGBA). 없을 수 있다
	early     string // macOS가 화면 전달을 일찍 끊었으면 그 까닭
}

// engine은 진행 중인 녹화 엔진 하나다.
type engine struct {
	handle     uint64
	w, h       int
	onStarted  func()       // 메인 스레드. 첫 장면을 쓴 뒤 한 번
	onFinished func(result) // 백그라운드. 파일을 닫은 뒤 한 번
	onDone     func()       // 메인 스레드. onFinished가 돌아온 뒤 한 번
}

var (
	engineMu   sync.Mutex
	engines    = make(map[uint64]*engine)
	lastEngine uint64
)

func lookupEngine(h C.uint64_t) *engine {
	engineMu.Lock()
	defer engineMu.Unlock()
	return engines[uint64(h)]
}

// startEngine은 영역 r을 path에 녹화하기 시작한다. e의 콜백을 채워 넘긴다. 메인 스레드에서 부른다.
func startEngine(e *engine, r maccapture.Region, maxDur time.Duration, path string) {
	engineMu.Lock()
	lastEngine++
	e.handle = lastEngine
	engines[e.handle] = e
	engineMu.Unlock()

	scale := r.Scale
	if scale <= 0 {
		scale = 1
	}
	config := C.MRRecConfig{
		displayID: C.uint32_t(r.DisplayID),
		source: toMRRect(rect{
			X: float64(r.PixelX) / scale, Y: float64(r.PixelY) / scale,
			W: float64(r.PixelW) / scale, H: float64(r.PixelH) / scale,
		}),
		width:     C.int(e.w),
		height:    C.int(e.h),
		fps:       recorder.DefaultFPS,
		maxFrames: C.int(maxFramesFor(maxDur)),
		bitrate:   C.int(bitrateFor(e.w, e.h)),
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	C.mrRecStart(C.uint64_t(e.handle), &config, cpath)
}

// stop은 녹화를 끝낸다. cancel이면 찍은 것을 버린다. 메인 스레드에서 부른다.
func (e *engine) stop(cancel bool) {
	c := C.int(0)
	if cancel {
		c = 1
	}
	C.mrRecStop(C.uint64_t(e.handle), c)
}

//export macrecorderGoRecStarted
func macrecorderGoRecStarted(handle C.uint64_t) {
	if e := lookupEngine(handle); e != nil {
		e.onStarted()
	}
}

//export macrecorderGoRecFinished
func macrecorderGoRecFinished(handle C.uint64_t, r *C.MRRecResult) {
	e := lookupEngine(handle)
	if e == nil {
		return
	}
	res := result{duration: time.Duration(r.frames) * time.Second / recorder.DefaultFPS}
	msg := ""
	if r.error != nil {
		msg = C.GoString(r.error)
	}
	switch r.status {
	case C.MRRecSaved:
		res.startedAt = time.UnixMilli(int64(math.Round(float64(r.startedAt) * 1000)))
		if r.thumb != nil {
			res.thumb = C.GoBytes(unsafe.Pointer(r.thumb), C.int(e.w*e.h*4))
		}
		res.early = msg
	case C.MRRecCancelled:
		res.err = errCancelled
	default:
		if msg == "" {
			msg = "unknown error"
		}
		res.err = errors.New(msg)
	}
	e.onFinished(res)
}

//export macrecorderGoRecDone
func macrecorderGoRecDone(handle C.uint64_t) {
	engineMu.Lock()
	e := engines[uint64(handle)]
	delete(engines, uint64(handle))
	engineMu.Unlock()
	if e != nil {
		e.onDone()
	}
}
