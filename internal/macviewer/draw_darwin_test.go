package macviewer

import (
	"image/color"
	"testing"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
)

func TestOverlayForAlignsToPixels(t *testing.T) {
	ov := overlayFor(rect{Left: 2, Top: 62, Right: 202.5, Bottom: 162.5}, 2)
	if ov.w != 401 || ov.h != 201 || ov.at != (rect{Left: 2, Top: 62, Right: 202.5, Bottom: 162.5}) {
		t.Fatalf("retina overlay = %+v", ov)
	}
	// 배율 1인 화면에서는 반 포인트를 정수 픽셀로 맞춘다.
	ov = overlayFor(rect{Left: 2, Top: 62, Right: 202.5, Bottom: 162.5}, 1)
	if ov.w != 201 || ov.h != 101 || ov.at.width() != 201 || ov.at.height() != 101 {
		t.Fatalf("overlay at scale 1 = %+v", ov)
	}
	if ov = overlayFor(rect{}, 0); ov.w != 0 || ov.h != 0 {
		t.Fatalf("empty overlay = %+v", ov)
	}
}

// 화면에 겹치는 주석은 투명한 바탕에 미리 곱한 알파로 그려진다. 레티나에서는 원본 픽셀과 화면 픽셀이 일대일이다.
func TestRenderNotesDrawsPremultipliedOverlay(t *testing.T) {
	red := annotate.Palette[0]
	w := &window{pixW: 200, pixH: 100, ptW: 100, ptH: 50, shotScale: 2}
	w.notes.Add(annotate.Shape{Kind: annotate.KindRect, X0: 60, Y0: 30, X1: 160, Y1: 80, Color: red, Stroke: 8})
	ov := overlayFor(rect{Left: 2, Top: 62, Right: 102, Bottom: 112}, 2)
	buf := make([]byte, ov.w*ov.h*4)
	w.renderNotes(buf, ov, 1, 2)

	at := func(x, y int) color.RGBA {
		i := (y*ov.w + x) * 4
		return color.RGBA{R: buf[i], G: buf[i+1], B: buf[i+2], A: buf[i+3]}
	}
	want := color.RGBA{R: red.R, G: red.G, B: red.B, A: 255}
	for _, p := range [][2]int{{157, 60}, {162, 60}, {110, 77}, {110, 82}} {
		if got := at(p[0], p[1]); got != want {
			t.Errorf("outline pixel %v = %v, want %v", p, got, want)
		}
	}
	for _, p := range [][2]int{{110, 55}, {150, 60}, {170, 60}, {5, 5}} {
		if got := at(p[0], p[1]); got != (color.RGBA{}) {
			t.Errorf("pixel %v away from the outline = %v, want transparent", p, got)
		}
	}
	for i := 0; i < len(buf); i += 4 {
		if a := buf[i+3]; buf[i] > a || buf[i+1] > a || buf[i+2] > a {
			t.Fatalf("pixel %d = %v is not premultiplied", i/4, buf[i:i+4])
		}
	}
	// 번호 배지는 화면에서 반지름 9.5포인트(19픽셀)다. 왼쪽 위 모서리 (60, 30)이 가운데다.
	if got := at(60, 14); got != want {
		t.Errorf("badge pixel = %v, want %v", got, want)
	}
	if got := at(60, 6); got != (color.RGBA{}) {
		t.Errorf("pixel above the badge = %v, want transparent", got)
	}
}

func TestComposeNotes(t *testing.T) {
	pixels := make([]byte, 40*30*4)
	if got := composeNotes(pixels, 40, 30, nil, 9.5); &got[0] != &pixels[0] {
		t.Error("an image without notes must not be copied")
	}
	shapes := []annotate.Shape{{Kind: annotate.KindRect, X0: 5, Y0: 5, X1: 35, Y1: 25, Color: annotate.Palette[2], Stroke: 2}}
	got := composeNotes(pixels, 40, 30, shapes, 5)
	c := annotate.Palette[2]
	i := (15*40 + 35) * 4
	if got[i] != c.R || got[i+1] != c.G || got[i+2] != c.B || got[i+3] != 255 {
		t.Errorf("outline pixel = %v, want %v", got[i:i+4], c)
	}
	for _, v := range pixels {
		if v != 0 {
			t.Fatal("composeNotes changed the original pixels")
		}
	}
}

func TestToolForButtonMatchesTooltips(t *testing.T) {
	want := map[int]annotate.Tool{btnRect: annotate.ToolRect, btnEllipse: annotate.ToolEllipse, btnArrow: annotate.ToolArrow, btnCopy: annotate.ToolNone}
	for id, tool := range want {
		if got := toolForButton(id); got != tool {
			t.Errorf("button %d selects tool %d, want %d", id, got, tool)
		}
	}
}
