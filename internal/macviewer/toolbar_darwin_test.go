package macviewer

import (
	"math"
	"testing"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
)

func itemIDs(items []buttonItem) []int {
	ids := make([]int, len(items))
	for i, it := range items {
		ids[i] = it.id
	}
	return ids
}

func sameIDs(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestToolbarLayoutFullAndCollapsed(t *testing.T) {
	if got := fullToolbarWidth(); got != 292 {
		t.Fatalf("full toolbar width = %v, want 292", got)
	}
	full := []int{20, 21, 22, 23, 24, 30, 31, 32, btnUndo, btnRedo, btnClear}
	collapsed := []int{btnStyleMenu, btnUndo, btnRedo, btnClear}
	for _, width := range []float64{minWinWidth, 200, 291, 292, 293, 400, 1200} {
		lay := computeToolbarLayout(width, true, false, true)
		want := full
		if width < 292 {
			want = collapsed
		}
		if got := itemIDs(lay.items); !sameIDs(got, want) {
			t.Fatalf("%vpt toolbar has buttons %v, want %v", width, got, want)
		}
		if lay.collapsed != (width < 292) {
			t.Fatalf("%vpt toolbar collapsed = %v", width, lay.collapsed)
		}
		right := tbPadX
		for _, it := range lay.items {
			if it.r.Left < right || it.r.Right > width-tbPadX || it.r.Top != captionHeight || it.r.Bottom != headerHeight {
				t.Fatalf("%vpt toolbar: button %d at %+v overlaps its neighbor or leaves the bar", width, it.id, it.r)
			}
			if it.r.width() < 22 {
				t.Fatalf("%vpt toolbar: button %d is only %vpt wide", width, it.id, it.r.width())
			}
			right = it.r.Right
			if wantEnabled := it.id != btnRedo; it.enabled != wantEnabled {
				t.Fatalf("%vpt toolbar: button %d enabled = %v", width, it.id, it.enabled)
			}
		}
		if right != width-tbPadX {
			t.Fatalf("%vpt toolbar: the action buttons end at %v, want %v", width, right, width-tbPadX)
		}
		for _, sx := range []float64{lay.sep1X, lay.sep2X} {
			if _, on := itemAt(lay.items, sx, captionHeight+1); sx > 0 && on {
				t.Fatalf("%vpt toolbar: separator at %v is inside a button", width, sx)
			}
		}
	}
}

func renderTestToolbar(widthPt, scale float64, st toolbarStyle) ([]byte, int, int) {
	pw, ph := int(math.Round(widthPt*scale)), int(math.Round(toolbarHeight*scale))
	buf := make([]byte, pw*ph*4)
	st.width, st.scale = widthPt, scale
	renderToolbar(buf, pw, ph, st)
	return buf, pw, ph
}

// toolbarPixels는 도구 막대 버튼 id의 자리에서 바탕과 다른 픽셀 수와 색이 c인 픽셀 수를 센다.
func toolbarPixels(t *testing.T, buf []byte, pw int, widthPt, scale float64, id int, c rgba) (changed, matched int) {
	t.Helper()
	for _, it := range computeToolbarLayout(widthPt, true, true, true).items {
		if it.id != id {
			continue
		}
		for y := int(2 * scale); y < int((toolbarHeight-3)*scale); y++ {
			for x := int(it.r.Left * scale); x < int(it.r.Right*scale); x++ {
				p := pixelAt(buf, pw, x, y)
				if p != colorToolbar {
					changed++
				}
				if p == c {
					matched++
				}
			}
		}
		return changed, matched
	}
	t.Fatalf("button %d not in a %vpt toolbar", id, widthPt)
	return 0, 0
}

func TestRenderToolbarDrawsEveryButton(t *testing.T) {
	for _, scale := range []float64{1, 2} {
		for _, width := range []float64{minWinWidth, 400} {
			buf, pw, ph := renderTestToolbar(width, scale, toolbarStyle{canUndo: true, canRedo: true, canClear: true, strokeIdx: 1})
			for i := 3; i < len(buf); i += 4 {
				if buf[i] != 255 {
					t.Fatalf("%vpt at scale %v: pixel %d is not opaque", width, scale, i/4)
				}
			}
			if got := pixelAt(buf, pw, 2, ph-1); got != colorCaptionSep {
				t.Fatalf("%vpt at scale %v: bottom row = %+v, want %+v", width, scale, got, colorCaptionSep)
			}
			for _, it := range computeToolbarLayout(width, true, true, true).items {
				if changed, _ := toolbarPixels(t, buf, pw, width, scale, it.id, rgba{}); changed < 10 {
					t.Errorf("%vpt at scale %v: button %d draws only %d pixels", width, scale, it.id, changed)
				}
				if isColorButton(it.id) {
					c := rgba(annotate.Palette[it.id-btnColorBase])
					if _, n := toolbarPixels(t, buf, pw, width, scale, it.id, c); n < 30 {
						t.Errorf("%vpt at scale %v: color button %d shows its color in %d pixels", width, scale, it.id, n)
					}
				}
			}
		}
	}
}

func TestRenderToolbarSelectionAndStates(t *testing.T) {
	const width, scale = 400.0, 2.0
	st := toolbarStyle{colorIdx: 2, strokeIdx: 0, canUndo: true}
	buf, pw, _ := renderTestToolbar(width, scale, st)
	for i := range annotate.StrokeWidths {
		_, blue := toolbarPixels(t, buf, pw, width, scale, btnStrokeBase+i, colorActivePill)
		if (blue > 100) != (i == 0) {
			t.Errorf("stroke button %d has %d pixels of the selected pill, selected stroke is 0", i, blue)
		}
	}
	for i := range annotate.Palette {
		_, ring := toolbarPixels(t, buf, pw, width, scale, btnColorBase+i, colorGlyphHover)
		if (ring > 20) != (i == 2) {
			t.Errorf("color button %d has %d ring pixels, selected color is 2", i, ring)
		}
	}
	if _, n := toolbarPixels(t, buf, pw, width, scale, btnRedo, colorToolGlyphDisabled); n == 0 {
		t.Error("redo must be drawn dimmed when there is nothing to redo")
	}
	if _, n := toolbarPixels(t, buf, pw, width, scale, btnUndo, colorToolGlyph); n == 0 {
		t.Error("undo must be drawn in the normal color when it can be used")
	}

	// 누를 수 없는 버튼은 마우스를 올려도 바탕이 바뀌지 않는다.
	st.hoverBtn = btnRedo
	hover, _, _ := renderTestToolbar(width, scale, st)
	if _, n := toolbarPixels(t, hover, pw, width, scale, btnRedo, colorPillHover); n != 0 {
		t.Errorf("disabled redo shows %d hover pixels", n)
	}
	st.hoverBtn = btnUndo
	hover, _, _ = renderTestToolbar(width, scale, st)
	if _, n := toolbarPixels(t, hover, pw, width, scale, btnUndo, colorPillHover); n < 100 {
		t.Errorf("hovered undo shows %d hover pixels, want the pill", n)
	}

	// 접은 막대의 ⋮ 버튼은 지금 색을 보이고, 메뉴가 열려 있으면 바탕이 진해진다.
	for _, open := range []bool{false, true} {
		buf, pw, _ := renderTestToolbar(200, scale, toolbarStyle{colorIdx: 3, menuOpen: open})
		if _, n := toolbarPixels(t, buf, pw, 200, scale, btnStyleMenu, rgba(annotate.Palette[3])); n < 30 {
			t.Errorf("collapsed menu button shows the selected color in %d pixels", n)
		}
		if _, n := toolbarPixels(t, buf, pw, 200, scale, btnStyleMenu, colorPillPressed); (n > 100) != open {
			t.Errorf("menu open=%v: button has %d pixels of the open pill", open, n)
		}
	}
}

func TestStyleMenuLayout(t *testing.T) {
	style := []int{20, 21, 22, 23, 24, 30, 31, 32}
	lay := computeStyleMenuLayout(false)
	if got := itemIDs(lay.items); !sameIDs(got, style) || lay.height != 241 || len(lay.sepYs) != 1 {
		t.Fatalf("menu = %v, height %v, separators %v", got, lay.height, lay.sepYs)
	}
	lay = computeStyleMenuLayout(true)
	if got := itemIDs(lay.items); !sameIDs(got, append([]int{btnRect, btnEllipse, btnArrow}, style...)) || lay.height != 334 || len(lay.sepYs) != 2 {
		t.Fatalf("menu with tools = %v, height %v, separators %v", got, lay.height, lay.sepYs)
	}
	bottom := 0.0
	for _, it := range lay.items {
		if it.r.Top < bottom || it.r.width() != menuWidth || it.r.height() != menuItemHeight {
			t.Fatalf("menu item %d at %+v", it.id, it.r)
		}
		bottom = it.r.Bottom
	}
	for _, y := range lay.sepYs {
		if _, on := itemAt(lay.items, 10, y); on {
			t.Fatalf("separator at %v is inside an item", y)
		}
	}
}

func TestPlaceStyleMenu(t *testing.T) {
	work := rect{Left: 0, Top: 30, Right: 1000, Bottom: 800}
	btn := func(x, y float64) rect {
		return rect{Left: x, Top: y, Right: x + tbMenuWidth, Bottom: y + toolbarHeight}
	}
	cases := []struct {
		name   string
		anchor rect
		height float64
		work   rect
		want   rect
	}{
		{"아래에 자리가 있으면 아래", btn(100, 100), 334, work, rect{100, 134, 136, 468}},
		{"아래가 모자라면 위", btn(100, 600), 334, work, rect{100, 264, 136, 598}},
		{"오른쪽으로 넘치면 안으로", btn(980, 100), 334, work, rect{964, 134, 1000, 468}},
		{"왼쪽으로 넘치면 안으로", btn(-20, 100), 334, work, rect{0, 134, 36, 468}},
		{"위아래 모두 모자라면 버튼 옆", btn(100, 200), 334, rect{0, 30, 1000, 500}, rect{136, 166, 172, 500}},
		{"옆에 놓을 때 오른쪽이 모자라면 왼쪽", btn(1230, 320), 334, rect{0, 30, 1280, 680}, rect{1192, 346, 1228, 680}},
		{"화면을 모르면 아래", btn(100, 600), 334, rect{}, rect{100, 634, 136, 968}},
	}
	for _, c := range cases {
		got := placeStyleMenu(c.anchor, c.height, c.work)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if got.Left < c.anchor.Right && got.Right > c.anchor.Left && got.Top < c.anchor.Bottom && got.Bottom > c.anchor.Top {
			t.Errorf("%s: the menu at %+v covers its button at %+v", c.name, got, c.anchor)
		}
	}
}

func TestRenderStyleMenu(t *testing.T) {
	const scale = 2.0
	lay := computeStyleMenuLayout(true)
	pw, ph := int(menuWidth*scale), int(lay.height*scale)
	render := func(st styleMenuStyle) []byte {
		st.scale = scale
		buf := make([]byte, pw*ph*4)
		renderStyleMenu(buf, pw, ph, lay, st)
		return buf
	}
	count := func(buf []byte, id int, c rgba) (changed, matched int) {
		for _, it := range lay.items {
			if it.id != id {
				continue
			}
			for y := int(it.r.Top * scale); y < int(it.r.Bottom*scale); y++ {
				for x := int(3 * scale); x < pw-int(3*scale); x++ {
					p := pixelAt(buf, pw, x, y)
					if p != colorToolbar {
						changed++
					}
					if p == c {
						matched++
					}
				}
			}
		}
		return
	}
	buf := render(styleMenuStyle{activeTool: annotate.ToolEllipse, colorIdx: 1, strokeIdx: 2, hoverBtn: btnArrow})
	if got := pixelAt(buf, pw, 0, ph/2); got != colorCaptionSep {
		t.Fatalf("menu border = %+v, want %+v", got, colorCaptionSep)
	}
	for _, it := range lay.items {
		if changed, _ := count(buf, it.id, rgba{}); changed < 20 {
			t.Errorf("menu item %d draws only %d pixels", it.id, changed)
		}
		_, blue := count(buf, it.id, colorActivePill)
		if selected := it.id == btnEllipse || it.id == btnStrokeBase+2; (blue > 100) != selected {
			t.Errorf("menu item %d has %d pixels of the selected pill", it.id, blue)
		}
	}
	if _, n := count(buf, btnArrow, colorPillHover); n < 100 {
		t.Errorf("hovered item has %d hover pixels, want the pill", n)
	}
	if _, n := count(buf, btnColorBase+1, colorGlyphHover); n < 20 {
		t.Errorf("selected color has %d ring pixels, want the ring", n)
	}
}

// 버튼 번호는 서로 겹치지 않아야 한다.
func TestButtonIDsAreUnique(t *testing.T) {
	seen := map[int]bool{btnNone: true}
	items := append(computeCaptionLayout(400, true).items, computeToolbarLayout(400, true, true, true).items...)
	items = append(items, buttonItem{id: btnStyleMenu})
	for _, it := range items {
		if seen[it.id] {
			t.Errorf("button id %d is used twice", it.id)
		}
		seen[it.id] = true
	}
}
