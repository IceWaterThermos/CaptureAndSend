// Package maccapture는 macOS에서 화면을 얼리고 오버레이로 영역을 고르게 한다. Screenshot 모드에서는 고른 영역을
// Shot으로, Video 모드에서는 녹화할 영역을 Region으로 돌려준다.
//
// 화면 얼리기는 ScreenCaptureKit으로 디스플레이마다 한 장씩 찍는다. 이때 이 앱의 창은 빼므로 이미 떠 있는
// 캡처 창은 얼린 그림에 들어가지 않는다. 공개 함수는 메인 스레드에서 부르고, 콜백도 메인 스레드에서 부른다.
package maccapture

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework ScreenCaptureKit -framework CoreGraphics -framework Foundation
#cgo guitest CFLAGS: -DMACCAPTURE_GUITEST
#include "overlay_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"
)

// 이 패키지가 돌려주거나 OnError로 넘기는 오류의 문구는 알림 본문에 그대로 보이므로 패키지 이름을 붙이지 않는다.

// ErrPermissionDenied는 화면 기록 권한이 없을 때 Start가 돌려준다.
var ErrPermissionDenied = errors.New("screen recording permission is not granted")

// errAlreadyActive는 오버레이가 이미 열려 있을 때 Start가 돌려준다.
var errAlreadyActive = errors.New("capture overlay is already open")

// Options는 Start에 넘기는 설정과 콜백이다. 한 번의 Start에 대해 네 콜백 가운데 하나만 정확히 한 번 불린다.
type Options struct {
	InitialMode    Mode          // 오버레이를 열 때의 모드
	VideoAvailable bool          // false면 Video를 고를 수 없다(이미 녹화 중). InitialMode가 ModeVideo여도 Screenshot으로 연다
	VideoLimit     time.Duration // 안내 문구에 쓰는 최대 녹화 시간

	OnCaptured func(shot *Shot) // 메인 스레드. Screenshot 모드에서 영역을 고르면 오버레이를 닫은 뒤 부른다.
	OnRegion   func(Region)     // 메인 스레드. Video 모드에서 영역을 고르면 오버레이를 닫은 뒤 OnCaptured 대신 부른다.
	OnCancel   func()           // 메인 스레드. Esc, 오른쪽 클릭, 닫기 단추, 너무 작은 영역, 화면 구성 변경, CancelActive.
	OnError    func(err error)  // 메인 스레드. Start가 nil을 돌려준 뒤 화면을 얼리거나 고른 영역을 잘라 내지 못했을 때.
}

// session은 Start 한 번이다. gen은 Objective-C 쪽과 주고받는 세션 번호로, 끝난 세션의 늦은 결과를 가려낸다.
type session struct {
	gen      uint64
	opts     Options
	mode     Mode // 지금 고른 모드. mu로 보호한다.
	frozenAt time.Time
}

var (
	mu      sync.Mutex
	active  *session
	lastGen uint64

	cursorOnce sync.Once
)

// HasScreenCaptureAccess는 화면 기록 권한이 있는지 알려 준다(CGPreflightScreenCaptureAccess).
func HasScreenCaptureAccess() bool {
	return C.maccapture_preflight() != 0
}

// IsActive는 화면 얼리기가 진행 중이거나 오버레이가 열려 있으면 true다.
func IsActive() bool {
	mu.Lock()
	defer mu.Unlock()
	return active != nil
}

// Start는 화면을 비동기로 얼리고, 다 얼리면 오버레이를 띄운다. 얼리기를 시작하면 곧바로 nil을 돌려준다.
// 이미 열려 있으면 오류를 돌려준다. 화면 기록 권한이 없으면 권한을 요청하고 ErrPermissionDenied를 돌려준다.
func Start(opts Options) error {
	if IsActive() {
		return errAlreadyActive
	}
	if !HasScreenCaptureAccess() {
		C.maccapture_request_access()
		return ErrPermissionDenied
	}
	s := begin(opts)
	C.maccapture_freeze(C.uint64_t(s.gen))
	return nil
}

// begin은 새 세션을 열어 돌려준다. 메인 스레드에서 부른다.
func begin(opts Options) *session {
	cursorOnce.Do(installCursor)
	mu.Lock()
	defer mu.Unlock()
	lastGen++
	s := &session{gen: lastGen, opts: opts, mode: startMode(opts), frozenAt: time.Now()}
	active = s
	return s
}

// CancelActive는 열린 오버레이를 닫고 OnCancel을 부른다. 화면 얼리기가 진행 중이면 그 결과를 버린다.
func CancelActive() {
	mu.Lock()
	s := active
	active = nil
	mu.Unlock()
	if s == nil {
		return
	}
	C.maccapture_close_overlays(1)
	if s.opts.OnCancel != nil {
		s.opts.OnCancel()
	}
}

// take는 gen 세션이 아직 열려 있으면 떼어 내 돌려준다. 이미 끝난 세션이면 nil이다.
// 콜백을 정확히 한 번 부르기 위해, 세션을 끝내는 길은 모두 이 함수를 거친다.
func take(gen uint64) *session {
	mu.Lock()
	defer mu.Unlock()
	if active == nil || active.gen != gen {
		return nil
	}
	s := active
	active = nil
	return s
}

// CrossCursor는 오버레이에서 쓰는 형광 초록 십자 커서(NSCursor *)를 돌려준다. 커서는 앱이 끝날 때까지 남아 있다.
// 만들지 못했으면 0이다. 메인 스레드에서 부른다.
func CrossCursor() uintptr {
	cursorOnce.Do(installCursor)
	return uintptr(C.maccapture_cursor())
}

// installCursor는 1배와 2배 그림으로 십자 커서를 만든다.
func installCursor() {
	pix1, size1, hot := crossCursorRGBA(1)
	pix2, size2, _ := crossCursorRGBA(2)
	C.maccapture_set_cursor(
		(*C.uchar)(unsafe.Pointer(&pix1[0])), C.int(size1),
		(*C.uchar)(unsafe.Pointer(&pix2[0])), C.int(size2),
		C.double(hot),
	)
}

// maccaptureGoFreezeDone은 화면 얼리기가 끝나면 메인 스레드에서 불린다. 오버레이를 띄워야 하면 1을 돌려준다.
// 실패했으면 세션을 끝내고 OnError를 부른다. 세션이 이미 끝났으면(CancelActive) 결과를 버리게 0을 돌려준다.
//
//export maccaptureGoFreezeDone
func maccaptureGoFreezeDone(gen C.uint64_t, ok C.int, msg *C.char) C.int {
	if ok != 0 {
		mu.Lock()
		defer mu.Unlock()
		if active != nil && active.gen == uint64(gen) {
			return 1
		}
		return 0
	}
	s := take(uint64(gen))
	if s == nil {
		return 0
	}
	text := "unknown error"
	if msg != nil {
		text = C.GoString(msg)
	}
	if s.opts.OnError != nil {
		s.opts.OnError(fmt.Errorf("failed to capture the screen: %s", text))
	}
	return 0
}

// maccaptureGoCancel은 Esc, 오른쪽 클릭, 닫기 단추, 너무 작은 선택, 화면 구성 변경에서 메인 스레드에서 불린다.
//
//export maccaptureGoCancel
func maccaptureGoCancel(gen C.uint64_t) {
	s := take(uint64(gen))
	if s == nil {
		return
	}
	C.maccapture_close_overlays(1)
	if s.opts.OnCancel != nil {
		s.opts.OnCancel()
	}
}

// maccaptureGoFail은 고른 영역을 잘라 내지 못했을 때 메인 스레드에서 불린다.
//
//export maccaptureGoFail
func maccaptureGoFail(gen C.uint64_t, msg *C.char) {
	s := take(uint64(gen))
	if s == nil {
		return
	}
	C.maccapture_close_overlays(1)
	if s.opts.OnError != nil {
		s.opts.OnError(fmt.Errorf("failed to cut out the selected area: %s", C.GoString(msg)))
	}
}

// maccaptureGoCaptured는 고른 영역을 잘라 낸 뒤 메인 스레드에서 불린다. pix는 width×height의 RGBA
// (위 줄부터, 알파 255)이고 이 호출이 끝나면 Objective-C 쪽이 해제하므로 복사해 둔다.
// (originX, originY)는 그 화면의 Quartz 전역 원점, (px, py)는 그 화면 그림 안의 픽셀 위치다.
//
//export maccaptureGoCaptured
func maccaptureGoCaptured(gen C.uint64_t, pix unsafe.Pointer, width, height C.int,
	originX, originY, scale C.double, px, py C.int) {
	s := take(uint64(gen))
	if s == nil {
		return
	}
	w, h := int(width), int(height)
	shot := &Shot{
		Scale:      float64(scale),
		Width:      w,
		Height:     h,
		Pixels:     C.GoBytes(pix, C.int(w*h*4)),
		CapturedAt: s.frozenAt,
	}
	shot.X, shot.Y = shotOrigin(float64(originX), float64(originY), int(px), int(py), float64(scale))
	// 캡처 창이 곧 열려 포커스를 받으므로 이전 앱을 앞으로 가져오지 않는다.
	C.maccapture_close_overlays(0)
	if s.opts.OnCaptured != nil {
		s.opts.OnCaptured(shot)
	}
}

// maccaptureGoSelection은 드래그 시작점 (ax, ay)와 현재 점 (bx, by)로 선택을 계산해 out에 채운다.
// 좌표는 드래그를 시작한 화면의 뷰 좌표(포인트)이고, 선택은 그 화면(boundsW × boundsH) 안으로 자른다.
// pixW, pixH는 그 화면을 얼린 그림의 픽셀 크기다. 최소 크기는 세션 gen의 모드에 따라 다르다.
//
//export maccaptureGoSelection
func maccaptureGoSelection(gen C.uint64_t, ax, ay, bx, by, boundsW, boundsH, scale C.double, pixW, pixH C.int, out *C.MCSelection) {
	r := normalizeClamp(float64(ax), float64(ay), float64(bx), float64(by), float64(boundsW), float64(boundsH))
	p := toPixelRect(r, float64(scale), int(pixW), int(pixH))
	pr := pixelRectToPoints(p, float64(scale))

	out.x, out.y, out.w, out.h = C.double(pr.X), C.double(pr.Y), C.double(pr.W), C.double(pr.H)
	out.px, out.py, out.pw, out.ph = C.int(p.X), C.int(p.Y), C.int(p.W), C.int(p.H)
	mu.Lock()
	mode := ModeScreenshot
	if active != nil && active.gen == uint64(gen) {
		mode = active.mode
	}
	mu.Unlock()
	out.mode = C.MCModeScreenshot
	if mode == ModeVideo {
		out.mode = C.MCModeVideo
	}
	out.valid = 0
	if selectable(p, mode) {
		out.valid = 1
	}
	copyCString(out.badge[:], badgeText(p.W, p.H))
}

// maccaptureGoBadgeOrigin은 크기 배지(bw × bh)의 왼쪽 위 모서리를 정해 outX, outY에 채운다.
//
//export maccaptureGoBadgeOrigin
func maccaptureGoBadgeOrigin(selX, selY, selW, selH, bw, bh, boundsW, boundsH C.double, outX, outY *C.double) {
	sel := rectF{X: float64(selX), Y: float64(selY), W: float64(selW), H: float64(selH)}
	x, y := badgeOrigin(sel, float64(bw), float64(bh), float64(boundsW), float64(boundsH))
	*outX, *outY = C.double(x), C.double(y)
}
