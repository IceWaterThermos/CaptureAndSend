// Package macviewer는 맥에서 캡처한 그림을 화면 위에 떠 있는 작은 창으로 보여 주고, 창들을 번호로 관리한다.
// Windows 판 internal/viewer의 캡처 창을 AppKit으로 옮긴 것이다. 공개 함수는 따로 적지 않았으면 메인
// 스레드에서 부른다.
package macviewer

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics -framework QuartzCore
#cgo guitest CFLAGS: -DMACVIEWER_GUITEST
#include <stdlib.h>
#include "window_darwin.h"
*/
import "C"

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"sort"
	"sync"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
)

// ImageSink는 캡처 그림을 저장할 곳이다. 창을 연 직후 edited=false로, 주석이 바뀔 때마다 edited=true로 불린다.
// export는 그때의 그림(주석 포함)을 원본 해상도의 PNG로 인코딩해 돌려주며, 어느 고루틴에서든 부를 수 있다.
type ImageSink func(id int, export func() ([]byte, error), edited bool)

// errClipboard는 클립보드에 그림을 넣지 못했을 때의 오류다.
var errClipboard = errors.New("macviewer: could not write the image to the clipboard")

// Manager는 열린 캡처 창을 모두 맡고 캡처 번호를 발급한다.
type Manager struct {
	onCountChanged func(count int)
	style          *annotate.Style // 마지막으로 고른 색과 두께

	mu        sync.Mutex
	nextID    int
	windows   map[uintptr]*window
	imageSink ImageSink
	onReset   func()
}

// stylePath는 마지막으로 고른 색과 두께를 저장하는 파일의 경로를 돌려준다. 테스트는 사용자 파일을 건드리지 않도록
// 빈 경로(저장하지 않음)로 바꾼다.
var stylePath = annotate.DefaultStylePath

// NewManager는 Manager를 만든다. onCountChanged는 창이 열리거나 닫혀 열린 창 수가 바뀔 때 불린다.
func NewManager(onCountChanged func(count int)) *Manager {
	return &Manager{
		onCountChanged: onCountChanged,
		style:          annotate.OpenStyle(stylePath()),
		windows:        make(map[uintptr]*window),
	}
}

// SetImageSink는 캡처 그림을 저장할 곳을 정한다.
func (m *Manager) SetImageSink(fn ImageSink) {
	m.mu.Lock()
	m.imageSink = fn
	m.mu.Unlock()
}

// SetResetHandler는 캡션의 번호 리셋 버튼이 부를 함수를 정한다. 함수는 모든 캡처 창을 닫고 번호를
// 처음으로 되돌려야 한다. 정하지 않으면 버튼이 ResetNumbering을 직접 부른다.
func (m *Manager) SetResetHandler(fn func()) {
	m.mu.Lock()
	m.onReset = fn
	m.mu.Unlock()
}

// Count는 열린 캡처 창 수를 돌려준다.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.windows)
}

// NextNumber는 다음에 발급할 캡처 번호를 돌려준다.
func (m *Manager) NextNumber() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nextID + 1
}

// AllocID는 캡처 창 없이 번호 하나를 발급한다. 영상 클립이 캡처 창과 같은 번호 순서를 쓰게 한다.
func (m *Manager) AllocID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	return m.nextID
}

// CloseAll은 열린 캡처 창을 모두 닫는다.
func (m *Manager) CloseAll() {
	for _, w := range m.sortedWindows() {
		w.close()
	}
}

// ResetNumbering은 모든 캡처 창을 닫고 다음 캡처가 #1이 되도록 번호를 처음으로 되돌린다.
func (m *Manager) ResetNumbering() {
	m.CloseAll()
	m.mu.Lock()
	m.nextID = 0
	m.mu.Unlock()
}

// Open은 번호를 발급하고 shot을 보여 주는 캡처 창을 띄운다. 띄운 직후 ImageSink에 그림을 넘긴다. 돌려주는
// 오류의 문구는 캡처 실패 알림의 본문에 그대로 보이므로 패키지 이름을 붙이지 않는다(Windows 판 viewer와 같다).
func (m *Manager) Open(shot *maccapture.Shot) (int, error) {
	if err := validateShot(shot); err != nil {
		return 0, err
	}
	capturedAt := shot.CapturedAt
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}

	pixels := make([]byte, shot.Width*shot.Height*4)
	copy(pixels, shot.Pixels)

	id := m.AllocID()

	colorIdx, strokeIdx := m.style.Get()
	w := &window{
		handle:     newHandle(),
		id:         id,
		mgr:        m,
		capturedAt: capturedAt,
		pixels:     pixels,
		pixW:       shot.Width,
		pixH:       shot.Height,
		ptW:        shot.PointWidth(),
		ptH:        shot.PointHeight(),
		// Shot.Scale이 0 이하이면 PointWidth가 배율 1로 계산하므로 같은 값을 얻는다.
		shotScale:  float64(shot.Width) / shot.PointWidth(),
		focused:    true,
		activeTool: annotate.ToolRect,
		colorIdx:   colorIdx,
		strokeIdx:  strokeIdx,
	}

	// 그림이 있던 화면의 visibleFrame에 맞춰 처음 자리를 정한다.
	work := visibleFrameFor(rect{Left: shot.X, Top: shot.Y, Right: shot.X + w.ptW, Bottom: shot.Y + w.ptH})
	frame := computeInitialRect(shot.X, shot.Y, w.ptW, w.ptH, work,
		headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)

	// 창을 만드는 동안 키 창 알림 같은 콜백이 올 수 있으므로 먼저 등록한다.
	register(w)
	m.mu.Lock()
	m.windows[w.handle] = w
	m.mu.Unlock()

	rc := C.mvCreateWindow(C.uintptr_t(w.handle), (*C.uint8_t)(unsafe.Pointer(&pixels[0])),
		C.int(shot.Width), C.int(shot.Height), toMVRect(frame))
	if rc != 0 {
		unregister(w.handle)
		m.mu.Lock()
		delete(m.windows, w.handle)
		if m.nextID == id {
			m.nextID--
		}
		m.mu.Unlock()
		return 0, fmt.Errorf("failed to create the capture window #%d", id)
	}

	// 리셋 버튼을 누를 수 있는지가 바뀌었을 수 있으므로 다른 창도 다시 그린다.
	m.invalidateAll()

	m.notifyImage(w, false)
	if m.onCountChanged != nil {
		m.onCountChanged(m.Count())
	}
	return id, nil
}

// notifyImage는 창의 지금 그림을 저장할 곳에 넘긴다.
func (m *Manager) notifyImage(w *window, edited bool) {
	m.mu.Lock()
	sink := m.imageSink
	m.mu.Unlock()
	if sink != nil {
		sink(w.id, w.exporter(), edited)
	}
}

// validateShot은 창으로 띄울 수 있는 그림인지 확인한다.
func validateShot(shot *maccapture.Shot) error {
	if shot == nil || shot.Width <= 0 || shot.Height <= 0 {
		return errors.New("invalid screenshot")
	}
	if len(shot.Pixels) < shot.Width*shot.Height*4 {
		return fmt.Errorf("screenshot has %d bytes of pixels, want %d", len(shot.Pixels), shot.Width*shot.Height*4)
	}
	return nil
}

// encodePNG는 pixels(위 줄부터 RGBA)를 PNG로 인코딩한다.
func encodePNG(pixels []byte, w, h int) ([]byte, error) {
	if w <= 0 || h <= 0 || len(pixels) < w*h*4 {
		return nil, errors.New("invalid image size")
	}
	img := &image.NRGBA{Pix: pixels[:w*h*4], Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// canResetNumbering은 리셋 버튼이 할 일이 있는지(열린 창이 있거나 다음 번호가 #1보다 큰지) 알려 준다.
func (m *Manager) canResetNumbering() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.windows) > 0 || m.nextID > 0
}

// runReset은 리셋 핸들러를, 없으면 ResetNumbering을 부른다. 버튼을 누른 창도 닫힐 수 있다.
func (m *Manager) runReset() {
	m.mu.Lock()
	fn := m.onReset
	m.mu.Unlock()
	if fn != nil {
		fn()
		return
	}
	m.ResetNumbering()
}

// sortedWindows는 열린 창을 번호 순서로 돌려준다.
func (m *Manager) sortedWindows() []*window {
	m.mu.Lock()
	list := make([]*window, 0, len(m.windows))
	for _, w := range m.windows {
		list = append(list, w)
	}
	m.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		if list[i].id != list[j].id {
			return list[i].id < list[j].id
		}
		return list[i].handle < list[j].handle
	})
	return list
}

func (m *Manager) invalidateAll() {
	for _, w := range m.sortedWindows() {
		w.invalidate()
	}
}

// removeWindow는 닫힌 창을 목록에서 빼고 창 수가 바뀌었음을 알린다.
func (m *Manager) removeWindow(w *window) {
	m.mu.Lock()
	_, existed := m.windows[w.handle]
	delete(m.windows, w.handle)
	count := len(m.windows)
	m.mu.Unlock()
	if existed && m.onCountChanged != nil {
		m.onCountChanged(count)
	}
}

func toMVRect(r rect) C.MVRect {
	return C.MVRect{x: C.double(r.Left), y: C.double(r.Top), w: C.double(r.width()), h: C.double(r.height())}
}

func fromMVRect(r C.MVRect) rect {
	x, y := float64(r.x), float64(r.y)
	return rect{Left: x, Top: y, Right: x + float64(r.w), Bottom: y + float64(r.h)}
}
