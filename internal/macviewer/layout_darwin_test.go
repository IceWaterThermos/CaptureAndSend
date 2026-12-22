package macviewer

import (
	"testing"
	"time"
)

func TestFormatCaptionTitle(t *testing.T) {
	ts := time.Date(2026, 12, 21, 9, 59, 6, 0, time.Local)
	if got := formatCaptionTitle(1, ts, 1280, 960, true, 1); got != "#1 · 09:59:06 · 1280×960" {
		t.Fatalf("natural size title = %q", got)
	}
	if got := formatCaptionTitle(2, ts, 1280, 960, false, 0.5); got != "#2 · 09:59:06 · 50%" {
		t.Fatalf("zoomed title = %q", got)
	}
	if got := formatCaptionTitle(3, ts, 80, 60, false, 4.125); got != "#3 · 09:59:06 · 413%" {
		t.Fatalf("upscaled title = %q", got)
	}
	if got := formatCaptionTitle(4, ts, 4000, 3000, false, 0.001); got != "#4 · 09:59:06 · 1%" {
		t.Fatalf("tiny zoom title = %q", got)
	}
	if got := formatCompactCaptionTitle(5, ts); got != "#5 · 09:59:06" {
		t.Fatalf("compact title = %q", got)
	}
}

func TestFormatCaptionTitleUsesLocalTime(t *testing.T) {
	ts := time.Date(2026, 12, 21, 0, 30, 0, 0, time.UTC)
	want := "#1 · " + ts.Local().Format("15:04:05")
	if got := formatCompactCaptionTitle(1, ts); got != want {
		t.Fatalf("title = %q, want %q", got, want)
	}
}

func TestTooltipText(t *testing.T) {
	cases := []struct {
		btn                          int
		pinned, canReset, copyFailed bool
		want                         string
	}{
		{btnReset, false, true, false, "Close all captures and restart at #1 in a new folder"},
		{btnReset, false, false, false, "Numbering already starts at #1"},
		{btnCopy, false, true, false, "Copy to clipboard (⌘C)"},
		{btnCopy, false, true, true, "Copy failed (clipboard busy)"},
		{btnPin, false, true, false, "Pin always on top"},
		{btnPin, true, true, false, "Unpin window"},
		{btnClose, false, true, false, "Close"},
		{btnRect, false, true, false, "Rectangle (R)"},
		{btnEllipse, false, true, false, "Ellipse / Circle (O)"},
		{btnArrow, false, true, false, "Arrow (A)"},
		{btnColorBase, false, true, false, "Color: Red"},
		{btnColorBase + 4, false, true, false, "Color: White"},
		{btnStrokeBase, false, true, false, "Stroke: Thin"},
		{btnStrokeBase + 2, false, true, false, "Stroke: Thick"},
		{btnUndo, false, true, false, "Undo (⌘Z)"},
		{btnRedo, false, true, false, "Redo (⇧⌘Z)"},
		{btnClear, false, true, false, "Clear all annotations (⌘Z to undo)"},
		{btnStyleMenu, false, true, false, "Drawing options"},
		{btnNone, false, true, false, ""},
	}
	for _, c := range cases {
		if got := tooltipText(c.btn, c.pinned, c.canReset, c.copyFailed); got != c.want {
			t.Fatalf("button %d pinned=%v canReset=%v copyFailed=%v: got %q, want %q",
				c.btn, c.pinned, c.canReset, c.copyFailed, got, c.want)
		}
	}
	// 화면에 놓일 수 있는 버튼에는 모두 툴팁이 있다.
	var items []buttonItem
	items = append(items, computeCaptionLayout(400, true).items...)
	items = append(items, computeToolbarLayout(400, true, true, true).items...)
	items = append(items, computeToolbarLayout(minWinWidth, true, true, true).items...)
	items = append(items, computeStyleMenuLayout(true).items...)
	for _, it := range items {
		if tooltipText(it.id, false, true, false) == "" {
			t.Errorf("button %d has no tooltip", it.id)
		}
	}
}

func baseInput(viewW, viewH float64) paintInput {
	return paintInput{
		viewW:        viewW,
		viewH:        viewH,
		backingScale: 2,
		id:           7,
		capturedAt:   time.Date(2026, 12, 21, 14, 5, 9, 0, time.Local),
		pixW:         1200,
		pixH:         800,
		ptW:          600,
		ptH:          400,
		shotScale:    2,
		canReset:     true,
	}
}

func TestPaintLayoutNaturalSize(t *testing.T) {
	in := baseInput(600+2*borderWidth, headerHeight+400+borderWidth)
	pl := computePaintLayout(in)
	if pl.smooth {
		t.Fatal("natural size on a screen with the same scale must not be smoothed")
	}
	if pl.image != (rect{Left: borderWidth, Top: headerHeight, Right: borderWidth + 600, Bottom: headerHeight + 400}) {
		t.Fatalf("image rect = %+v", pl.image)
	}
	if pl.title != "#7 · 14:05:09 · 1200×800" {
		t.Fatalf("title = %q", pl.title)
	}
	lay := computeCaptionLayout(in.viewW, true)
	if pl.titleRect.Left != titlePadLeft || pl.titleRect.Right != lay.buttonsLeft-titleGap {
		t.Fatalf("title rect = %+v", pl.titleRect)
	}
	if pl.headerH != headerHeight {
		t.Fatalf("headerH = %v", pl.headerH)
	}

	// 배율이 다른 화면으로 옮기면 같은 크기라도 고품질 보간으로 그린다.
	in.backingScale = 1
	if !computePaintLayout(in).smooth {
		t.Fatal("natural size on a screen with a different scale must be smoothed")
	}
}

// 원래 크기보다 1포인트 작은 창에서도 그림이 도구 막대와 왼쪽 테두리를 덮지 않는다.
func TestPaintLayoutOnePointSmallerStaysBelowToolbar(t *testing.T) {
	for _, d := range []struct{ w, h float64 }{{1, 0}, {0, 1}, {1, 1}} {
		pl := computePaintLayout(baseInput(600+2*borderWidth-d.w, headerHeight+400+borderWidth-d.h))
		if pl.image.Left < borderWidth || pl.image.Top < headerHeight {
			t.Errorf("window smaller by %v: image rect = %+v covers the toolbar or the border", d, pl.image)
		}
	}
}

func TestPaintLayoutZoomed(t *testing.T) {
	in := baseInput(450+2*borderWidth, headerHeight+300+borderWidth)
	pl := computePaintLayout(in)
	if !pl.smooth {
		t.Fatal("zoomed image must be smoothed")
	}
	if pl.image.width() != 450 || pl.image.height() != 300 {
		t.Fatalf("image = %vx%v, want 450x300", pl.image.width(), pl.image.height())
	}
	if pl.title != "#7 · 14:05:09 · 75%" {
		t.Fatalf("title = %q", pl.title)
	}
}

func TestPaintLayoutCompactTitleWhenNarrow(t *testing.T) {
	// 최소 너비 172에서 제목 자리는 80-6-10=64로 142보다 좁으므로 짧은 제목을 쓴다.
	pl := computePaintLayout(baseInput(minWinWidth, headerHeight+200+borderWidth))
	if pl.title != "#7 · 14:05:09" {
		t.Fatalf("title = %q", pl.title)
	}
	// 제목 자리가 142 이상이면 긴 제목을 쓴다.
	lay := computeCaptionLayout(400, true)
	if lay.buttonsLeft-titleGap-titlePadLeft < compactTitleWidth {
		t.Fatalf("test assumes 400pt has room for the full title")
	}
	// 그림 영역 396x264에 600x400 그림을 맞추면 66%다.
	pl = computePaintLayout(baseInput(400, headerHeight+264+borderWidth))
	if pl.title != "#7 · 14:05:09 · 66%" {
		t.Fatalf("title = %q", pl.title)
	}
}

func TestPaintLayoutCompactBoundary(t *testing.T) {
	// 제목 자리 = buttonsLeft - 6 - 10, buttonsLeft = width - 218.
	full := computePaintLayout(baseInput(218+titleGap+titlePadLeft+compactTitleWidth, headerHeight+200+borderWidth))
	short := computePaintLayout(baseInput(218+titleGap+titlePadLeft+compactTitleWidth-1, headerHeight+200+borderWidth))
	if full.title == "#7 · 14:05:09" || short.title != "#7 · 14:05:09" {
		t.Fatalf("boundary: full %q, short %q", full.title, short.title)
	}
}
