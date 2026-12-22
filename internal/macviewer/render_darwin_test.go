package macviewer

import (
	"math"
	"testing"
)

func pixelAt(buf []byte, w, x, y int) rgba {
	i := (y*w + x) * 4
	return rgba{buf[i], buf[i+1], buf[i+2], buf[i+3]}
}

func renderTestCaption(widthPt, scale float64, st captionStyle) ([]byte, int, int) {
	pw := int(math.Round(widthPt * scale))
	ph := int(math.Round(captionHeight * scale))
	buf := make([]byte, pw*ph*4)
	st.width = widthPt
	st.scale = scale
	renderCaption(buf, pw, ph, st)
	return buf, pw, ph
}

func TestRenderCaptionColorsAndLines(t *testing.T) {
	for _, scale := range []float64{1, 2} {
		buf, pw, ph := renderTestCaption(400, scale, captionStyle{focused: true, canReset: true})
		for i := 3; i < len(buf); i += 4 {
			if buf[i] != 255 {
				t.Fatalf("scale %v: pixel %d is not opaque", scale, i/4)
			}
		}
		accentRows := int(borderWidth * scale)
		sepRows := int(scale)
		if got := pixelAt(buf, pw, 50, 0); got != colorBorder {
			t.Fatalf("scale %v: accent = %+v, want %+v", scale, got, colorBorder)
		}
		if got := pixelAt(buf, pw, 50, accentRows-1); got != colorBorder {
			t.Fatalf("scale %v: last accent row = %+v", scale, got)
		}
		if got := pixelAt(buf, pw, 50, accentRows); got != colorCaptionFocused {
			t.Fatalf("scale %v: background = %+v, want %+v", scale, got, colorCaptionFocused)
		}
		if got := pixelAt(buf, pw, 50, ph-sepRows); got != colorCaptionSep {
			t.Fatalf("scale %v: bottom separator = %+v, want %+v", scale, got, colorCaptionSep)
		}
		if got := pixelAt(buf, pw, 50, ph-sepRows-1); got != colorCaptionFocused {
			t.Fatalf("scale %v: separator must be %d rows, row above = %+v", scale, sepRows, got)
		}
	}

	buf, pw, _ := renderTestCaption(400, 2, captionStyle{focused: false, pinned: true})
	if got := pixelAt(buf, pw, 50, 0); got != colorBorderPinned {
		t.Fatalf("pinned accent = %+v, want %+v", got, colorBorderPinned)
	}
	if got := pixelAt(buf, pw, 50, 10); got != colorCaptionUnfocused {
		t.Fatalf("unfocused background = %+v, want %+v", got, colorCaptionUnfocused)
	}
}

// buttonPixels는 캡션 버튼 자리 안의 픽셀 가운데 bg와 다른 것의 수와 c와 같은 것의 수를 센다.
func buttonPixels(buf []byte, pw int, r rect, scale float64, bg, c rgba) (changed, matched int) {
	x0, x1 := int(math.Round(r.Left*scale)), int(math.Round(r.Right*scale))
	y0, y1 := int(math.Round((borderWidth+1)*scale)), int(math.Round((captionHeight-2)*scale))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			p := pixelAt(buf, pw, x, y)
			if p != bg {
				changed++
			}
			if p == c {
				matched++
			}
		}
	}
	return changed, matched
}

func itemRect(t *testing.T, width float64, id int) rect {
	t.Helper()
	for _, it := range computeCaptionLayout(width, true).items {
		if it.id == id {
			return it.r
		}
	}
	t.Fatalf("button %d not in the layout", id)
	return rect{}
}

func TestRenderCaptionDrawsEveryButtonGlyph(t *testing.T) {
	const width, scale = 400.0, 2.0
	buf, pw, _ := renderTestCaption(width, scale, captionStyle{focused: true, canReset: true})
	for _, id := range []int{btnReset, btnRect, btnEllipse, btnArrow, btnCopy, btnPin, btnClose} {
		if changed, _ := buttonPixels(buf, pw, itemRect(t, width, id), scale, colorCaptionFocused, rgba{}); changed < 20 {
			t.Fatalf("button %d draws only %d pixels", id, changed)
		}
	}
	// 버튼 사이 구분선
	lay := computeCaptionLayout(width, true)
	for _, x := range []float64{lay.sep1X, lay.sep2X} {
		if got := pixelAt(buf, pw, int(x*scale), int(captionHeight*scale/2)); got != colorCaptionSep {
			t.Fatalf("separator pixel at %v = %+v, want %+v", x, got, colorCaptionSep)
		}
	}
}

func TestRenderCaptionMarksActiveTool(t *testing.T) {
	const width, scale = 400.0, 2.0
	buttons := []int{btnRect, btnEllipse, btnArrow}
	for _, active := range append([]int{btnNone}, buttons...) {
		buf, pw, _ := renderTestCaption(width, scale, captionStyle{focused: true, activeTool: toolForButton(active)})
		for _, id := range buttons {
			_, blue := buttonPixels(buf, pw, itemRect(t, width, id), scale, colorCaptionFocused, colorActivePill)
			if id == active && blue < 100 {
				t.Errorf("active tool button %d draws %d pixels of the blue pill, want the pill", id, blue)
			}
			if id != active && blue != 0 {
				t.Errorf("tool button %d draws %d blue pixels while %d is active", id, blue, active)
			}
		}
	}
}

func TestRenderCaptionCloseHoverAndPress(t *testing.T) {
	const width, scale = 400.0, 2.0
	r := itemRect(t, width, btnClose)
	cases := []struct {
		hover, press int
		want         rgba
	}{
		{btnClose, btnNone, colorCloseHover},
		{btnNone, btnClose, colorClosePressed},
	}
	for _, c := range cases {
		buf, pw, _ := renderTestCaption(width, scale, captionStyle{focused: true, hoverBtn: c.hover, pressedBtn: c.press})
		// 버튼 왼쪽 위 가장자리 가까이는 아이콘이 없으므로 바탕색만 보인다.
		if got := pixelAt(buf, pw, int(r.Left*scale)+2, int(5*scale)); got != c.want {
			t.Fatalf("hover %d press %d: close background = %+v, want %+v", c.hover, c.press, got, c.want)
		}
	}
}

func TestRenderCaptionPinStates(t *testing.T) {
	const width, scale = 400.0, 2.0
	r := itemRect(t, width, btnPin)

	off, pw, _ := renderTestCaption(width, scale, captionStyle{focused: true})
	if _, blue := buttonPixels(off, pw, r, scale, colorCaptionFocused, colorActivePill); blue != 0 {
		t.Fatalf("unpinned pin button must not draw the blue pill, got %d pixels", blue)
	}
	on, _, _ := renderTestCaption(width, scale, captionStyle{focused: true, pinned: true})
	if _, blue := buttonPixels(on, pw, r, scale, colorCaptionFocused, colorActivePill); blue < 100 {
		t.Fatalf("pinned pin button must draw the blue pill, got %d pixels", blue)
	}
	if _, white := buttonPixels(on, pw, r, scale, colorCaptionFocused, colorWhite); white < 20 {
		t.Fatalf("pinned pin button must draw a filled white pin, got %d pixels", white)
	}
}

func TestRenderCaptionCopyFeedback(t *testing.T) {
	const width, scale = 400.0, 2.0
	r := itemRect(t, width, btnCopy)
	ok, pw, _ := renderTestCaption(width, scale, captionStyle{focused: true, copiedFeedback: true})
	if _, green := buttonPixels(ok, pw, r, scale, colorCaptionFocused, colorSuccess); green < 50 {
		t.Fatalf("copy success must draw a green pill, got %d pixels", green)
	}
	failed, _, _ := renderTestCaption(width, scale, captionStyle{focused: true, copyFailed: true, copiedFeedback: true})
	if _, red := buttonPixels(failed, pw, r, scale, colorCaptionFocused, colorFailure); red < 50 {
		t.Fatalf("copy failure must draw a red pill, got %d pixels", red)
	}
	if _, green := buttonPixels(failed, pw, r, scale, colorCaptionFocused, colorSuccess); green != 0 {
		t.Fatalf("copy failure must win over success, got %d green pixels", green)
	}

	rr := itemRect(t, width, btnReset)
	reset, _, _ := renderTestCaption(width, scale, captionStyle{focused: true, canReset: true, resetFeedback: true})
	if _, green := buttonPixels(reset, pw, rr, scale, colorCaptionFocused, colorSuccess); green < 50 {
		t.Fatalf("reset success must draw a green pill, got %d pixels", green)
	}
}

func TestRenderCaptionDisabledResetIgnoresHover(t *testing.T) {
	const width, scale = 400.0, 2.0
	r := itemRect(t, width, btnReset)
	buf, pw, _ := renderTestCaption(width, scale, captionStyle{focused: true, canReset: false, hoverBtn: btnReset})
	if _, pill := buttonPixels(buf, pw, r, scale, colorCaptionFocused, colorPillHover); pill != 0 {
		t.Fatalf("disabled reset must not show the hover pill, got %d pixels", pill)
	}
	if _, glyph := buttonPixels(buf, pw, r, scale, colorCaptionFocused, colorGlyphDisabled); glyph == 0 {
		t.Fatal("disabled reset must draw the dimmed glyph")
	}
}

func TestRenderCaptionIgnoresShortBuffer(t *testing.T) {
	buf := make([]byte, 10)
	renderCaption(buf, 100, 30, captionStyle{width: 100, scale: 1})
	for _, b := range buf {
		if b != 0 {
			t.Fatal("short buffer must be left untouched")
		}
	}
}
