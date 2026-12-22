//go:build windows

package viewer

import (
	"testing"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
)

// renderWindowPixels는 캡처 창을 화면에 띄우지 않고 메모리 DC에 그려 BGRA 픽셀을 돌려준다.
func renderWindowPixels(t *testing.T, w *Window, cw, ch int32) []byte {
	t.Helper()
	screenDC, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screenDC)
	dc, _, _ := procCreateCompatibleDC.Call(screenDC)
	defer procDeleteDC.Call(dc)
	bmp, bits, err := createTopDownDIB(dc, cw, ch)
	if err != nil {
		t.Fatalf("createTopDownDIB: %v", err)
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(dc, bmp)
	defer procSelectObject.Call(dc, old)
	w.paintSized(dc, cw, ch)
	procGdiFlush.Call()
	out := make([]byte, int(cw)*int(ch)*4)
	copy(out, unsafe.Slice((*byte)(bits), len(out)))
	return out
}

// 캡처 창 둘레의 테두리(베젤)는 네 변 모두 2 DIP(96 DPI에서 약 0.5mm) 두께로 그려지고(위쪽은 캡션 막대의
// 강조선), 그림은 테두리 바로 안쪽부터 1:1로 보인다. 고정한 창은 테두리가 하늘색이다.
func TestBezelIsTwoDIPWide(t *testing.T) {
	slate := [3]byte{71, 85, 105}
	sky := [3]byte{56, 189, 248}
	gray := [3]byte{0x40, 0x40, 0x40}
	for _, tc := range []struct {
		dpi    int32
		pinned bool
		wantBW int32
		col    [3]byte
	}{
		{96, false, 2, slate},
		{144, false, 3, slate},
		{192, true, 4, sky},
	} {
		w := &Window{imgW: 300, imgH: 200, dpi: tc.dpi, pinned: tc.pinned, focused: true, activeTool: annotate.ToolRect}
		if err := w.initImageBitmap(makeTestShot(0, 0, 300, 200)); err != nil {
			t.Fatalf("initImageBitmap: %v", err)
		}
		w.rebuildFont()
		bw := w.borderWidth()
		if bw != tc.wantBW {
			w.cleanupGDI()
			t.Fatalf("dpi %d: border width = %d, want %d", tc.dpi, bw, tc.wantBW)
		}
		// 그림이 1:1로 들어가는 창 크기(ComputeInitialRect가 여는 크기)
		cw := w.imgW + 2*bw
		ch := w.headerHeight() + w.imgH + bw
		px := renderWindowPixels(t, w, cw, ch)
		w.cleanupGDI()

		at := func(x, y int32) [3]byte {
			i := (int(y)*int(cw) + int(x)) * 4
			return [3]byte{px[i+2], px[i+1], px[i]}
		}
		midY := w.headerHeight() + w.imgH/2
		for i := int32(0); i < bw; i++ {
			if got := at(i, midY); got != tc.col {
				t.Fatalf("dpi %d: left bezel pixel %d = %v, want %v", tc.dpi, i, got, tc.col)
			}
			if got := at(cw-1-i, midY); got != tc.col {
				t.Fatalf("dpi %d: right bezel pixel %d = %v, want %v", tc.dpi, i, got, tc.col)
			}
			if got := at(cw/2, ch-1-i); got != tc.col {
				t.Fatalf("dpi %d: bottom bezel pixel %d = %v, want %v", tc.dpi, i, got, tc.col)
			}
			// 위쪽은 캡션 막대 맨 위 강조선이 같은 두께로 맡는다(제목 글자보다 왼쪽에서 본다).
			if got := at(bw+2, i); got != tc.col {
				t.Fatalf("dpi %d: top accent pixel %d = %v, want %v", tc.dpi, i, got, tc.col)
			}
		}
		if got := at(bw+2, bw); got == tc.col {
			t.Fatalf("dpi %d: top accent must be %d px thick, not thicker", tc.dpi, bw)
		}
		if got := at(bw, midY); got != gray {
			t.Fatalf("dpi %d: image must start right inside the left bezel, got %v", tc.dpi, got)
		}
		if got := at(cw-1-bw, midY); got != gray {
			t.Fatalf("dpi %d: image must end right inside the right bezel, got %v", tc.dpi, got)
		}
		if got := at(cw/2, ch-1-bw); got != gray {
			t.Fatalf("dpi %d: image must end right above the bottom bezel, got %v", tc.dpi, got)
		}
	}
}
