package macviewer

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
)

// 단위 테스트는 사용자가 고른 색과 두께를 읽지도 바꾸지도 않는다.
func init() {
	stylePath = func() string { return "" }
}

// 창을 만들지 않는 Manager 동작만 확인한다. 열린 창이 없으면 Objective-C 쪽을 부르지 않는다.
func TestManagerNumbering(t *testing.T) {
	m := NewManager(nil)
	if got := m.NextNumber(); got != 1 {
		t.Fatalf("NextNumber = %d, want 1", got)
	}
	if m.canResetNumbering() {
		t.Fatal("fresh manager must not offer a reset")
	}
	m.nextID = 3 // 창 세 개를 열었다가 닫은 상태
	if got := m.NextNumber(); got != 4 {
		t.Fatalf("NextNumber = %d, want 4", got)
	}
	if !m.canResetNumbering() {
		t.Fatal("manager past #1 must offer a reset")
	}
	m.ResetNumbering()
	if got := m.NextNumber(); got != 1 {
		t.Fatalf("NextNumber after reset = %d, want 1", got)
	}
	if m.canResetNumbering() {
		t.Fatal("manager back at #1 must not offer a reset")
	}
	if m.Count() != 0 {
		t.Fatalf("Count = %d, want 0", m.Count())
	}
}

func TestRunResetUsesHandlerOrDefault(t *testing.T) {
	m := NewManager(nil)
	m.nextID = 2
	called := 0
	m.SetResetHandler(func() { called++ })
	m.runReset()
	if called != 1 || m.NextNumber() != 3 {
		t.Fatalf("handler must replace the default: called=%d next=%d", called, m.NextNumber())
	}
	m.SetResetHandler(nil)
	m.runReset()
	if m.NextNumber() != 1 {
		t.Fatalf("default reset must restart at #1, next=%d", m.NextNumber())
	}
}

func TestOpenRejectsInvalidShot(t *testing.T) {
	m := NewManager(nil)
	cases := []*maccapture.Shot{
		nil,
		{Width: 0, Height: 10},
		{Width: 10, Height: 10, Pixels: make([]byte, 10)},
	}
	for i, s := range cases {
		if _, err := m.Open(s); err == nil {
			t.Fatalf("case %d: Open must reject an invalid shot", i)
		}
	}
	if m.NextNumber() != 1 {
		t.Fatalf("rejected shots must not use a number, next=%d", m.NextNumber())
	}
}

func TestExporterKeepsOriginalPixels(t *testing.T) {
	const w, h = 3, 2
	pixels := []byte{
		255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255,
		10, 20, 30, 255, 40, 50, 60, 255, 70, 80, 90, 255,
	}
	win := &window{pixels: pixels, pixW: w, pixH: h, ptW: w, ptH: h, shotScale: 1}
	data, err := win.exporter()()
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if b := img.Bounds(); b.Dx() != w || b.Dy() != h {
		t.Fatalf("size = %dx%d, want %dx%d", b.Dx(), b.Dy(), w, h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			i := (y*w + x) * 4
			if uint8(r>>8) != pixels[i] || uint8(g>>8) != pixels[i+1] || uint8(b>>8) != pixels[i+2] || uint8(a>>8) != 255 {
				t.Fatalf("pixel (%d,%d) = %d,%d,%d,%d, want %v", x, y, r>>8, g>>8, b>>8, a>>8, pixels[i:i+4])
			}
		}
	}
	if _, err := encodePNG(pixels, 4, 4); err == nil {
		t.Fatal("encodePNG must reject a buffer smaller than the size")
	}
}

// Open이 돌려주는 오류의 문구는 캡처 실패 알림의 본문에 그대로 보이므로 패키지 이름 같은 내부 이름이 없어야 한다.
func TestValidateShotErrorsHaveNoPackageName(t *testing.T) {
	bad := []*maccapture.Shot{
		nil,
		{Scale: 1, Width: 0, Height: 4},
		{Scale: 1, Width: 4, Height: 4, Pixels: make([]byte, 10)},
	}
	for i, s := range bad {
		err := validateShot(s)
		if err == nil {
			t.Fatalf("shot %d: validateShot accepted an invalid shot", i)
		}
		if strings.Contains(err.Error(), "macviewer") {
			t.Errorf("shot %d: error %q shows the package name in the notification", i, err)
		}
	}
}
