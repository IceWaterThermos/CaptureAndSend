package macviewer

import (
	"math"
	"testing"
)

func TestComputeInitialRectClampsToWorkArea(t *testing.T) {
	work := rect{Left: 0, Top: 25, Right: 1920, Bottom: 1080}
	// 화면 맨 위 가까이(y=30)를 캡처하면 캡션과 도구 막대 높이만큼 올린 창이 메뉴 막대 아래로 내려와야 한다.
	r := computeInitialRect(100, 30, 400, 300, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	if r.Top != 25 {
		t.Fatalf("Top = %v, want 25 (clamped to the visible frame)", r.Top)
	}
	if r.width() != 404 || r.height() != 364 {
		t.Fatalf("size = %vx%v, want 404x364", r.width(), r.height())
	}
	if r.Left != 98 {
		t.Fatalf("Left = %v, want 98 (image aligned with the captured area)", r.Left)
	}
}

func TestComputeInitialRectPlacesImageOverCapture(t *testing.T) {
	work := rect{Left: 0, Top: 25, Right: 1920, Bottom: 1080}
	r := computeInitialRect(500, 400, 600, 400, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	dst := computeImageDestRect(r.width(), r.height(), 600, 400, headerHeight, borderWidth)
	if got := r.Left + dst.Left; got != 500 {
		t.Fatalf("image left = %v, want 500", got)
	}
	if got := r.Top + dst.Top; got != 400 {
		t.Fatalf("image top = %v, want 400", got)
	}
	if !isNaturalSize(dst, 600, 400) {
		t.Fatalf("image must be shown at its natural size, got %vx%v", dst.width(), dst.height())
	}
}

func TestComputeInitialRectScalesOversizedCapture(t *testing.T) {
	work := rect{Left: 0, Top: 0, Right: 1000, Bottom: 600}
	r := computeInitialRect(0, 0, 2000, 1000, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	if r.width() > work.width() || r.height() > work.height() {
		t.Fatalf("oversized capture was not scaled to fit the visible frame: %+v", r)
	}
	imgW := r.width() - 2*borderWidth
	imgH := r.height() - headerHeight - borderWidth
	if ratio := imgW / imgH; math.Abs(ratio-2.0) > 0.05 {
		t.Fatalf("aspect ratio = %.3f, want about 2", ratio)
	}
	// 여백: 가로 2*border+16, 세로 capH+border+16
	if imgW > work.width()-2*borderWidth-fitMargin || imgH > work.height()-headerHeight-borderWidth-fitMargin {
		t.Fatalf("image %vx%v leaves less than the fit margin", imgW, imgH)
	}
}

func TestComputeInitialRectScalesUpSmallCapture(t *testing.T) {
	work := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	// 80x60(4:3)은 긴 변이 330이 되도록 330x248로 키우고 여백이 없어야 한다.
	r := computeInitialRect(500, 400, 80, 60, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	if r.width() != 334 {
		t.Fatalf("window width = %v, want 334", r.width())
	}
	imgW := r.width() - 2*borderWidth
	imgH := r.height() - headerHeight - borderWidth
	if imgH != 248 {
		t.Fatalf("image height = %v, want 248", imgH)
	}
	dst := computeImageDestRect(r.width(), r.height(), 80, 60, headerHeight, borderWidth)
	if dst.width() != imgW || dst.height() != imgH {
		t.Fatalf("expected no letterboxing (dst=%vx%v, avail=%vx%v)", dst.width(), dst.height(), imgW, imgH)
	}
	// 키운 그림의 가운데가 캡처한 영역의 가운데에 온다.
	if cx := r.Left + (dst.Left+dst.Right)/2; math.Abs(cx-540) > 1 {
		t.Fatalf("image center x = %v, want about 540", cx)
	}
	if cy := r.Top + (dst.Top+dst.Bottom)/2; math.Abs(cy-430) > 1 {
		t.Fatalf("image center y = %v, want about 430", cy)
	}
}

func TestComputeInitialRectNarrowTallCaptureStaysSmall(t *testing.T) {
	work := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	cases := []struct{ w, h, wantDispW, wantDispH float64 }{
		{40, 300, 44, 330},
		{20, 100, 66, 330},
		{12, 400, 12, 400}, // 이미 목표보다 길면 키우지 않는다
	}
	for _, c := range cases {
		r := computeInitialRect(800, 300, c.w, c.h, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
		if r.width() != minWinWidth {
			t.Fatalf("%vx%v: window width = %v, want the minimum %v", c.w, c.h, r.width(), minWinWidth)
		}
		if gotH := r.height() - headerHeight - borderWidth; gotH != c.wantDispH {
			t.Fatalf("%vx%v: image height = %v, want %v", c.w, c.h, gotH, c.wantDispH)
		}
		dst := computeImageDestRect(r.width(), r.height(), c.w, c.h, headerHeight, borderWidth)
		if dst.width() != c.wantDispW || dst.height() != c.wantDispH {
			t.Fatalf("%vx%v: drawn image = %vx%v, want %vx%v", c.w, c.h, dst.width(), dst.height(), c.wantDispW, c.wantDispH)
		}
		if d := r.Left + (dst.Left+dst.Right)/2 - (800 + c.w/2); math.Abs(d) > 1 {
			t.Fatalf("%vx%v: image center x off by %v", c.w, c.h, d)
		}
	}
}

func TestComputeInitialRectThinWideStripIsNotWidened(t *testing.T) {
	work := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	r := computeInitialRect(100, 500, 1000, 10, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	if r.width() != 1004 {
		t.Fatalf("window width = %v, want 1004 (no widening)", r.width())
	}
	if want := headerHeight + minImageHeight + borderWidth; r.height() != want {
		t.Fatalf("window height = %v, want the minimum %v", r.height(), want)
	}
	dst := computeImageDestRect(r.width(), r.height(), 1000, 10, headerHeight, borderWidth)
	if dst.width() != 1000 || dst.height() != 10 {
		t.Fatalf("drawn strip = %vx%v, want 1000x10", dst.width(), dst.height())
	}
}

// 레티나 화면의 홀수 픽셀 캡처는 반 포인트 크기다. 창은 정수 포인트로 맞추고 그림은 원래 크기로 본다.
func TestComputeInitialRectHalfPointCapture(t *testing.T) {
	work := rect{Left: 0, Top: 0, Right: 1512, Bottom: 982}
	r := computeInitialRect(200.5, 300, 400.5, 300.5, work, headerHeight, borderWidth, minWinWidth, minImageHeight, upscaleTarget)
	for _, v := range []float64{r.Left, r.Top, r.Right, r.Bottom} {
		if v != math.Round(v) {
			t.Fatalf("window frame must be whole points: %+v", r)
		}
	}
	dst := computeImageDestRect(r.width(), r.height(), 400.5, 300.5, headerHeight, borderWidth)
	if !isNaturalSize(dst, 400.5, 300.5) {
		t.Fatalf("half-point capture must count as natural size, got %vx%v", dst.width(), dst.height())
	}
}

func TestComputeImageDestRectCentersNarrowCapture(t *testing.T) {
	// 최소 너비 172 창에 40x200 그림은 늘이지 않고 가운데에 놓는다.
	dst := computeImageDestRect(172, headerHeight+200+borderWidth, 40, 200, headerHeight, borderWidth)
	if dst.width() != 40 || dst.height() != 200 {
		t.Fatalf("expected 40x200 unstretched, got %vx%v", dst.width(), dst.height())
	}
	if dst.Left != 66 {
		t.Fatalf("Left = %v, want 66", dst.Left)
	}
	if dst.Top != headerHeight {
		t.Fatalf("Top = %v, want %v", dst.Top, headerHeight)
	}
}

func TestAdjustSizingRectPreservesAspectAndAnchor(t *testing.T) {
	const imgW, imgH = 400.0, 200.0
	prev := rect{Left: 100, Top: 100, Right: 100 + 400 + 2*borderWidth, Bottom: 100 + 200 + headerHeight + borderWidth}

	// 오른쪽 가장자리를 끌어 그림 너비를 600으로 넓히면 높이는 300이 된다.
	wider := prev
	wider.Right = 100 + 600 + 2*borderWidth
	res := adjustSizingRect(prev, prev, wider, edgeRight, imgW, imgH, headerHeight, borderWidth, minWinWidth, minImageHeight)
	if res.Left != 100 || res.Top != 100 {
		t.Fatalf("top-left anchor moved to (%v,%v)", res.Left, res.Top)
	}
	if got := res.width() - 2*borderWidth; got != 600 {
		t.Fatalf("image width = %v, want 600", got)
	}
	if got := res.height() - headerHeight - borderWidth; got != 300 {
		t.Fatalf("image height = %v, want 300", got)
	}

	// 왼쪽 위 모서리를 최소 크기보다 안쪽으로 끌면 오른쪽 아래가 고정되고 최소 크기를 지킨다.
	tiny := rect{Left: res.Right - 20, Top: res.Bottom - 30, Right: res.Right, Bottom: res.Bottom}
	clamped := adjustSizingRect(res, res, tiny, edgeTopLeft, imgW, imgH, headerHeight, borderWidth, minWinWidth, minImageHeight)
	if clamped.Right != res.Right || clamped.Bottom != res.Bottom {
		t.Fatalf("bottom-right anchor moved: %+v", clamped)
	}
	if clamped.width() < minWinWidth {
		t.Fatalf("width = %v, want at least %v", clamped.width(), minWinWidth)
	}
	if clamped.height()-headerHeight-borderWidth < minImageHeight {
		t.Fatalf("image height = %v, want at least %v", clamped.height()-headerHeight-borderWidth, minImageHeight)
	}
}

// 양옆 여백이 있는 세로 캡처 창은 왼쪽·오른쪽 가장자리를 끌어도 그림 크기가 그대로다.
func TestAdjustSizingRectNarrowTallUsesSpareWidth(t *testing.T) {
	const imgW, imgH = 44.0, 330.0
	prev := rect{Left: 100, Top: 100, Right: 100 + minWinWidth, Bottom: 100 + headerHeight + imgH + borderWidth}

	wider := prev
	wider.Right += 10
	if res := adjustSizingRect(prev, prev, wider, edgeRight, imgW, imgH, headerHeight, borderWidth, minWinWidth, minImageHeight); res != wider {
		t.Fatalf("right edge with spare width must only change the width: got %+v, want %+v", res, wider)
	}

	narrower := prev
	narrower.Left += 30
	res := adjustSizingRect(prev, prev, narrower, edgeLeft, imgW, imgH, headerHeight, borderWidth, minWinWidth, minImageHeight)
	if res.width() != minWinWidth || res.Right != prev.Right || res.height() != prev.height() {
		t.Fatalf("left edge must stop at the minimum width with the right edge anchored: %+v", res)
	}

	// 모서리: 마우스 이동(5, 66)을 그림 대각선(44, 330)에 투영하면 배율이 약 1.198배가 된다.
	corner := proposedSizingRect(prev, prev, edgeBottomRight, 5, 66)
	res = adjustSizingRect(prev, prev, corner, edgeBottomRight, imgW, imgH, headerHeight, borderWidth, minWinWidth, minImageHeight)
	if gotH := res.height() - headerHeight - borderWidth; gotH < 395 || gotH > 396 {
		t.Fatalf("corner drag must follow the mouse along the image diagonal: image height = %v, want about 396", gotH)
	}
	// 시작할 때 양옆 여백이 있었으므로 창 너비는 마우스를 따른다.
	if res.width() != corner.width() {
		t.Fatalf("corner drag: width = %v, want %v (following the mouse)", res.width(), corner.width())
	}
	if res.Left != prev.Left || res.Top != prev.Top {
		t.Fatalf("corner drag must keep the top-left anchored: %+v", res)
	}
}

// 크기 조절 중 창 크기는 마우스 위치에 따라 끊김 없이 변하고, 비율을 늘 지킨다.
func TestAdjustSizingRectDragIsContinuous(t *testing.T) {
	win := func(dispW, dispH float64) rect {
		w := math.Max(dispW+2*borderWidth, minWinWidth)
		return rect{Left: 300, Top: 100, Right: 300 + w, Bottom: 100 + headerHeight + dispH + borderWidth}
	}
	cases := []struct {
		name       string
		imgW, imgH float64
		start      rect
	}{
		{"40x300 shown 44x330", 40, 300, win(44, 330)},
		{"400x300", 400, 300, win(400, 300)},
		{"1000x10 strip", 1000, 10, rect{Left: 0, Top: 100, Right: 1004, Bottom: 100 + headerHeight + minImageHeight + borderWidth}},
	}
	drags := []struct {
		edge         int
		stepX, stepY float64
	}{
		{edgeBottomRight, 2, 2},
		{edgeBottomRight, -1, -1},
		{edgeTopLeft, -2, -2},
		{edgeRight, 2, 0},
		{edgeLeft, 1, 0},
		{edgeBottom, 0, 2},
		{edgeTop, 0, 1},
	}
	for _, c := range cases {
		for _, d := range drags {
			prev := c.start
			for i := 1; i <= 200; i++ {
				r := proposedSizingRect(c.start, prev, d.edge, d.stepX*float64(i), d.stepY*float64(i))
				res := adjustSizingRect(c.start, prev, r, d.edge, c.imgW, c.imgH, headerHeight, borderWidth, minWinWidth, minImageHeight)
				if math.Abs(res.width()-prev.width()) > 12 || math.Abs(res.height()-prev.height()) > 12 {
					t.Fatalf("%s edge %d step %d: window jumped from %vx%v to %vx%v",
						c.name, d.edge, i, prev.width(), prev.height(), res.width(), res.height())
				}
				if res.width() < minWinWidth || res.height() < headerHeight+minImageHeight+borderWidth {
					t.Fatalf("%s edge %d step %d: below the minimum size %+v", c.name, d.edge, i, res)
				}
				dst := computeImageDestRect(res.width(), res.height(), c.imgW, c.imgH, headerHeight, borderWidth)
				if ratio := dst.width() / dst.height(); math.Abs(ratio-c.imgW/c.imgH)/(c.imgW/c.imgH) > 0.1 && dst.height() > 20 && dst.width() > 20 {
					t.Fatalf("%s edge %d step %d: image ratio %.3f, want %.3f", c.name, d.edge, i, ratio, c.imgW/c.imgH)
				}
				prev = res
			}
		}
	}
}

func TestProposedSizingRectMovesDraggedEdgesOnly(t *testing.T) {
	start := rect{Left: 10, Top: 20, Right: 210, Bottom: 120}
	// 지금 창은 비율을 맞추느라 시작 창과 다른 크기다. 끌지 않는 가장자리는 지금 창을 따른다.
	cur := rect{Left: 10, Top: 20, Right: 250, Bottom: 140}
	cases := []struct {
		edge int
		want rect
	}{
		{edgeLeft, rect{Left: 15, Top: 20, Right: 250, Bottom: 140}},
		{edgeRight, rect{Left: 10, Top: 20, Right: 215, Bottom: 140}},
		{edgeTop, rect{Left: 10, Top: 27, Right: 250, Bottom: 140}},
		{edgeBottom, rect{Left: 10, Top: 20, Right: 250, Bottom: 127}},
		{edgeTopLeft, rect{Left: 15, Top: 27, Right: 250, Bottom: 140}},
		{edgeTopRight, rect{Left: 10, Top: 27, Right: 215, Bottom: 140}},
		{edgeBottomLeft, rect{Left: 15, Top: 20, Right: 250, Bottom: 127}},
		{edgeBottomRight, rect{Left: 10, Top: 20, Right: 215, Bottom: 127}},
	}
	for _, c := range cases {
		if got := proposedSizingRect(start, cur, c.edge, 5, 7); got != c.want {
			t.Fatalf("edge %d: got %+v, want %+v", c.edge, got, c.want)
		}
	}
}

func TestHitTestButtonsCaptionAndEdges(t *testing.T) {
	const w, h = 400.0, 300.0
	lay := computeCaptionLayout(w, true)
	hit := func(x, y float64) int {
		return hitTest(x, y, w, h, captionHeight, lay.buttonsLeft, resizeMargin, cornerPriority)
	}
	cases := []struct {
		name string
		x, y float64
		want int
	}{
		{"close button", w - 16, 15, hitClient},
		{"pin button", w - 48, 15, hitClient},
		{"caption gap", 120, 15, hitCaption},
		{"drawing tool button", 230, 15, hitClient},
		{"toolbar", 200, 46, hitClient},
		{"left edge beside the toolbar", 3, 46, edgeLeft},
		{"image", 200, 150, hitClient},
		{"top-left corner", 2, 2, edgeTopLeft},
		{"top-right corner over close", w - 2, 2, edgeTopRight},
		{"bottom-right corner", w - 2, h - 2, edgeBottomRight},
		{"bottom-left corner", 2, h - 2, edgeBottomLeft},
		{"left edge", 3, 150, edgeLeft},
		{"right edge", w - 3, 150, edgeRight},
		{"bottom edge", 200, h - 3, edgeBottom},
		{"top edge over caption gap", 120, 4, edgeTop},
		{"top of close button keeps priority", w - 16, 2, edgeTop},
		{"close button below the priority strip", w - 16, 4, hitClient},
		{"right strip of close button", w - 2, 15, edgeRight},
		{"inside margin past the priority strip", w - 5, 15, hitClient},
	}
	for _, c := range cases {
		if got := hit(c.x, c.y); got != c.want {
			t.Fatalf("%s (%v,%v): got %d, want %d", c.name, c.x, c.y, got, c.want)
		}
	}
}

func TestCaptionLayoutOrderAndWidths(t *testing.T) {
	lay := computeCaptionLayout(400, true)
	wantIDs := []int{btnReset, btnRect, btnEllipse, btnArrow, btnCopy, btnPin, btnClose}
	wantW := []float64{28, 28, 28, 28, 28, 32, 32}
	if len(lay.items) != len(wantIDs) || !lay.hasTools {
		t.Fatalf("items = %d, tools %v, want %d items with the tools", len(lay.items), lay.hasTools, len(wantIDs))
	}
	for i, it := range lay.items {
		if it.id != wantIDs[i] || it.r.width() != wantW[i] {
			t.Fatalf("item %d = id %d width %v, want id %d width %v", i, it.id, it.r.width(), wantIDs[i], wantW[i])
		}
		if it.r.Top != 0 || it.r.Bottom != captionHeight {
			t.Fatalf("item %d spans %v..%v, want the full caption", i, it.r.Top, it.r.Bottom)
		}
	}
	if lay.items[6].r.Right != 400 {
		t.Fatalf("close button must touch the right edge: %+v", lay.items[6].r)
	}
	// 도구 묶음 양옆에 구분선 자리가 있다.
	for _, sep := range []struct {
		name string
		x    float64
		l, r rect
	}{
		{"reset and the tools", lay.sep2X, lay.items[0].r, lay.items[1].r},
		{"the tools and copy", lay.sep1X, lay.items[3].r, lay.items[4].r},
	} {
		if gap := sep.r.Left - sep.l.Right; gap != captionSepWidth {
			t.Fatalf("gap between %s = %v, want %v", sep.name, gap, captionSepWidth)
		}
		if sep.x <= sep.l.Right || sep.x >= sep.r.Left {
			t.Fatalf("separator x %v must sit between %s", sep.x, sep.name)
		}
	}
	if lay.buttonsLeft != lay.items[0].r.Left {
		t.Fatalf("buttonsLeft = %v, want %v", lay.buttonsLeft, lay.items[0].r.Left)
	}

	disabled := computeCaptionLayout(400, false)
	if disabled.items[0].id != btnReset || disabled.items[0].enabled {
		t.Fatal("reset button must stay visible but disabled when numbering already starts at #1")
	}
}

func TestCaptionLayoutDropsButtonsWhenNarrow(t *testing.T) {
	cases := []struct {
		width float64
		first int // 가장 왼쪽 버튼
		count int
		tools bool
	}{
		{262, btnReset, 7, true},
		{261, btnRect, 6, true}, // 리셋 버튼부터 뺀다
		{227, btnRect, 6, true},
		{226, btnCopy, 3, false}, // 그다음은 도구 셋을 함께 뺀다
		{minWinWidth, btnCopy, 3, false},
		{80, btnPin, 2, false},
	}
	for _, c := range cases {
		lay := computeCaptionLayout(c.width, true)
		if len(lay.items) != c.count || lay.items[0].id != c.first || lay.hasTools != c.tools {
			t.Fatalf("%vpt caption = %+v, want %d buttons starting with %d", c.width, lay, c.count, c.first)
		}
		if lay.hasTools && lay.buttonsLeft < captionTitleMin {
			t.Fatalf("%vpt caption leaves %vpt for the title, want at least %v", c.width, lay.buttonsLeft, captionTitleMin)
		}
		if (lay.sep1X > 0) != c.tools || (lay.sep2X > 0) != (c.first == btnReset) {
			t.Fatalf("%vpt caption has separators %v, %v", c.width, lay.sep1X, lay.sep2X)
		}
	}
	if lay := computeCaptionLayout(50, true); len(lay.items) != 0 || lay.buttonsLeft != 50 {
		t.Fatalf("50pt caption must have no buttons: %+v", lay)
	}
}

func TestImageRectInKeepsNaturalSize(t *testing.T) {
	// 반 포인트 크기의 그림은 반올림한 창에서도 원래 크기 그대로 둔다.
	r, natural := imageRectIn(405+2*borderWidth, headerHeight+301+borderWidth, 404.5, 300.5)
	if !natural || r.width() != 404.5 || r.height() != 300.5 {
		t.Fatalf("image rect = %+v natural=%v, want 404.5x300.5 at the natural size", r, natural)
	}
	if r.Left < borderWidth || r.Top < headerHeight {
		t.Fatalf("image rect %+v covers the toolbar or the border", r)
	}
	r, natural = imageRectIn(204, headerHeight+100+borderWidth, 400, 200)
	if natural || r != (rect{Left: 2, Top: headerHeight, Right: 202, Bottom: headerHeight + 100}) {
		t.Fatalf("half-size image rect = %+v natural=%v", r, natural)
	}
}

func TestLowerToShowCaption(t *testing.T) {
	main := rect{Left: 0, Top: 30, Right: 1920, Bottom: 990}
	upper := rect{Left: 0, Top: -1050, Right: 1920, Bottom: 0} // main 바로 위에 붙은 화면
	side := rect{Left: 1920, Top: -500, Right: 3840, Bottom: 500}
	cases := []struct {
		name                  string
		fr, captionWork, work rect
		want                  rect
	}{
		{"메뉴 막대 아래면 그대로", rect{100, 30, 500, 400}, main, main, rect{100, 30, 500, 400}},
		{"메뉴 막대 뒤면 내린다", rect{100, 10, 500, 400}, main, main, rect{100, 30, 500, 420}},
		{"화면 위로 넘치면 내린다", rect{100, -80, 500, 400}, main, main, rect{100, 30, 500, 510}},
		{"위 화면에 캡션이 보이면 그대로", rect{100, -80, 500, 400}, upper, main, rect{100, -80, 500, 400}},
		{"캡션 쪽 화면이 옆에 있으면 내린다", rect{100, -80, 500, 400}, side, main, rect{100, 30, 500, 510}},
	}
	for _, c := range cases {
		if got := lowerToShowCaption(c.fr, c.captionWork, c.work); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
