//go:build windows

package recorder

import (
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

func TestClipButtonLayoutLeavesRoomForTitle(t *testing.T) {
	m := newClipMetrics(640, 360, 96)
	cw := m.winW - 2*m.frame
	pin := clipButtonRect(clipBtnPin, cw, m)
	play := clipButtonRect(clipBtnPlay, cw, m)
	closeRC := clipButtonRect(clipBtnClose, cw, m)
	if closeRC.Right != cw || play.Right != closeRC.Left || pin.Right != play.Left {
		t.Fatalf("buttons must sit right to left without gaps: pin=%+v play=%+v close=%+v", pin, play, closeRC)
	}
	// 제목 글자는 고정 버튼 왼쪽에서 끝나야 한다.
	if titleEnd := cw - m.titleRight; titleEnd > pin.Left {
		t.Fatalf("title ends at %d, past the pin button at %d", titleEnd, pin.Left)
	}
	for _, c := range []struct {
		x, y int32
		want int
	}{
		{pin.Left + 2, 5, clipBtnPin},
		{play.Left + 2, 5, clipBtnPlay},
		{closeRC.Right - 2, 5, clipBtnClose},
		{pin.Left - 1, 5, 0},
		{pin.Left + 2, m.capH, 0},
	} {
		if got := clipButtonAt(c.x, c.y, cw, m); got != c.want {
			t.Fatalf("clipButtonAt(%d,%d) = %d, want %d", c.x, c.y, got, c.want)
		}
	}
}

func TestPinButtonPixelsShowPinnedState(t *testing.T) {
	const w, h = 32, 30
	countBlue := func(pix []byte) int {
		n := 0
		for i := 0; i < len(pix); i += 4 {
			if pix[i+0] == clipPinPillBg[2] && pix[i+1] == clipPinPillBg[1] && pix[i+2] == clipPinPillBg[0] {
				n++
			}
		}
		return n
	}
	countNear := func(pix []byte, c [3]byte) int {
		n := 0
		for i := 0; i < len(pix); i += 4 {
			if absDiff(pix[i+2], c[0]) < 8 && absDiff(pix[i+1], c[1]) < 8 && absDiff(pix[i+0], c[2]) < 8 {
				n++
			}
		}
		return n
	}
	on := buildPinButtonPixels(w, h, 1, true)
	off := buildPinButtonPixels(w, h, 1, false)
	if countBlue(on) < 200 || countBlue(off) != 0 {
		t.Fatalf("blue pill pixels: pinned=%d unpinned=%d", countBlue(on), countBlue(off))
	}
	if countNear(on, clipPinOnColor) < 20 || countNear(off, clipPinOff) < 20 {
		t.Fatalf("pin glyph pixels: pinned=%d unpinned=%d", countNear(on, clipPinOnColor), countNear(off, clipPinOff))
	}
	// 가장자리 픽셀은 캡션 바탕 그대로다.
	if on[0] != clipCaptionBg[2] || on[1] != clipCaptionBg[1] || on[2] != clipCaptionBg[0] {
		t.Fatal("pinned button corner must keep the caption background")
	}
}

// packScreenPoint는 WM_NCHITTEST의 lParam처럼 화면 좌표를 묶는다.
func packScreenPoint(x, y int32) uintptr {
	return uintptr(uint32(uint16(int16(x))) | uint32(uint16(int16(y)))<<16)
}

func absDiff(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// 실제 클립 카드에서 고정 버튼을 누르면 고정이 켜지고 꺼지며, Pin all은 모든 카드를 번호순으로 고정한다.
func TestClipCardPinButtonAndPinAll(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var ids atomic.Int32
	m := newTestManager(t, &ids)
	open := func(id int) *clipWindow {
		path := filepath.Join(recordingsDirOverride, ClipFileName(id, time.Now()))
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		cw, err := m.openClipWindow(&Clip{
			ID: id, FilePath: path, CapturedAt: time.Now(), Width: 320, Height: 180,
			Duration: time.Second, Region: win32.Rect{Left: 40, Top: 40, Right: 360, Bottom: 220},
		})
		if err != nil {
			t.Fatalf("openClipWindow(#%d): %v", id, err)
		}
		return cw
	}
	c1 := open(1)
	c2 := open(2)
	defer m.CloseAll()
	pumpUntil(func() bool { return false }, 100*time.Millisecond)

	var rc win32.Rect
	procGetClientRect.Call(c1.hwnd, uintptr(unsafe.Pointer(&rc)))
	pin := clipButtonRect(clipBtnPin, rc.Width(), c1.metrics)
	px, py := (pin.Left+pin.Right)/2, (pin.Top+pin.Bottom)/2

	// 고정 버튼 자리는 끌기 영역이 아니라 버튼이다.
	var origin win32.Rect
	modUser32.NewProc("GetWindowRect").Call(c1.hwnd, uintptr(unsafe.Pointer(&origin)))
	hit, _, _ := procSendMessageW.Call(c1.hwnd, wmNcHitTest, 0, packScreenPoint(origin.Left+px, origin.Top+py))
	if hit != htClient {
		t.Fatalf("pin button hit test = %d, want HTCLIENT", hit)
	}
	hit, _, _ = procSendMessageW.Call(c1.hwnd, wmNcHitTest, 0, packScreenPoint(origin.Left+pin.Left-4, origin.Top+py))
	if hit != htCaption {
		t.Fatalf("caption left of the buttons = %d, want HTCAPTION", hit)
	}

	click := func(c *clipWindow) {
		procSendMessageW.Call(c.hwnd, wmLButtonDown, 1, uintptr(uint32(uint16(px))|uint32(uint16(py))<<16))
	}
	click(c1)
	if !m.IsPinned(c1.hwnd) || c1.tooltipText(clipBtnPin) != clipTipUnpin {
		t.Fatalf("first click must pin #1 (pinned=%v tip=%q)", m.IsPinned(c1.hwnd), c1.tooltipText(clipBtnPin))
	}
	click(c1)
	if m.IsPinned(c1.hwnd) || c1.tooltipText(clipBtnPin) != clipTipPin {
		t.Fatal("second click must unpin #1")
	}

	if got := m.ClipWindows(); len(got) != 2 || got[0] != c1.hwnd || got[1] != c2.hwnd {
		t.Fatalf("ClipWindows order = %v", got)
	}
	if n := m.PinAll(); n != 2 {
		t.Fatalf("PinAll = %d, want 2", n)
	}
	if !m.IsPinned(c1.hwnd) || !m.IsPinned(c2.hwnd) {
		t.Fatal("PinAll must pin every clip card")
	}
	m.CloseAll()
	if m.Count() != 0 || m.PinAll() != 0 {
		t.Fatal("PinAll with no cards must pin nothing")
	}
}
