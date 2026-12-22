//go:build windows

package viewer

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// 세로로 좁은 캡처는 긴 변이 확대 목표에 닿을 때까지만 커지고, 양옆은 여백으로 둔다.
// 예전에는 최소 창 너비에 그림 너비를 맞추느라 40×300이 화면 높이만큼 커졌다.
func TestComputeInitialRectNarrowTallCaptureStaysSmall(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const capH, border, minW, minH, target = 62, 1, 172, 36, 330

	cases := []struct{ w, h, wantDispW, wantDispH int32 }{
		{40, 300, 44, 330},
		{20, 100, 66, 330},
		{12, 400, 12, 400}, // 이미 목표보다 길면 키우지 않는다
	}
	for _, c := range cases {
		r := ComputeInitialRect(800, 300, c.w, c.h, work, capH, border, minW, minH, target)
		if r.Width() != minW {
			t.Fatalf("%dx%d: window width = %d, want the minimum %d", c.w, c.h, r.Width(), minW)
		}
		if gotH := r.Height() - capH - border; gotH != c.wantDispH {
			t.Fatalf("%dx%d: image height = %d, want %d", c.w, c.h, gotH, c.wantDispH)
		}
		dst := ComputeImageDestRect(r.Width(), r.Height(), c.w, c.h, capH, border)
		if dst.Width() != c.wantDispW || dst.Height() != c.wantDispH {
			t.Fatalf("%dx%d: drawn image = %dx%d, want %dx%d", c.w, c.h, dst.Width(), dst.Height(), c.wantDispW, c.wantDispH)
		}
		// 그림의 가운데가 원래 캡처한 영역의 가운데에 온다.
		imgCX := r.Left + dst.Left + dst.Width()/2
		if d := imgCX - (800 + c.w/2); d < -1 || d > 1 {
			t.Fatalf("%dx%d: image center x off by %d", c.w, c.h, d)
		}
	}
}

// 가로로 얇은 띠는 최소 높이를 채우려고 넓어지지 않는다.
func TestComputeInitialRectThinWideStripIsNotWidened(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	r := ComputeInitialRect(100, 500, 1000, 10, work, 62, 1, 172, 36, 330)
	if r.Width() != 1002 {
		t.Fatalf("window width = %d, want 1002 (no widening)", r.Width())
	}
	if r.Height() != 62+36+1 {
		t.Fatalf("window height = %d, want the minimum %d", r.Height(), 62+36+1)
	}
	dst := ComputeImageDestRect(r.Width(), r.Height(), 1000, 10, 62, 1)
	if dst.Width() != 1000 || dst.Height() != 10 {
		t.Fatalf("drawn strip = %dx%d, want 1000x10", dst.Width(), dst.Height())
	}
}

// 양옆 여백이 있는 세로 캡처 창은 왼쪽·오른쪽 가장자리를 끌어도 그림 크기가 그대로이고,
// 모서리를 끌면 높이를 기준으로 비율을 지킨다.
func TestAdjustSizingRectNarrowTallUsesSpareWidth(t *testing.T) {
	const imgW, imgH, capH, border, minW, minH = 44, 330, 62, 1, 172, 36
	prev := win32.Rect{Left: 100, Top: 100, Right: 100 + minW, Bottom: 100 + capH + imgH + border}

	wider := prev
	wider.Right += 10
	res := AdjustSizingRect(prev, prev, wider, wmszRight, imgW, imgH, capH, border, minW, minH)
	if res != wider {
		t.Fatalf("right edge with spare width must only change the width: got %+v, want %+v", res, wider)
	}

	narrower := prev
	narrower.Left += 30
	res = AdjustSizingRect(prev, prev, narrower, wmszLeft, imgW, imgH, capH, border, minW, minH)
	if res.Width() != minW || res.Right != prev.Right || res.Height() != prev.Height() {
		t.Fatalf("left edge must stop at the minimum width with the right edge anchored: %+v", res)
	}

	// 모서리: 마우스 이동(5, 66)을 그림 대각선(44, 330)에 투영하면 배율이 약 1.198배가 된다.
	corner := prev
	corner.Right += 5
	corner.Bottom += 66
	res = AdjustSizingRect(prev, prev, corner, wmszBottomRight, imgW, imgH, capH, border, minW, minH)
	if gotH := res.Height() - capH - border; gotH < 395 || gotH > 396 {
		t.Fatalf("corner drag must follow the mouse along the image diagonal: image height = %d, want about 396", gotH)
	}
	// 시작할 때 양옆 여백이 있었으므로 창 너비는 마우스를 따른다(그림은 53px 너비).
	if res.Width() != corner.Width() {
		t.Fatalf("corner drag: width = %d, want %d (following the mouse)", res.Width(), corner.Width())
	}
	if res.Left != prev.Left || res.Top != prev.Top {
		t.Fatalf("corner drag must keep the top-left anchored: %+v", res)
	}
}

// 위아래 여백이 있는 가로 띠 창은 위·아래 가장자리를 끌어도 너비가 그대로다.
func TestAdjustSizingRectThinStripUsesSpareHeight(t *testing.T) {
	const imgW, imgH, capH, border, minW, minH = 1000, 10, 62, 1, 172, 36
	prev := win32.Rect{Left: 0, Top: 100, Right: 1002, Bottom: 100 + capH + minH + border}

	taller := prev
	taller.Bottom += 20
	res := AdjustSizingRect(prev, prev, taller, wmszBottom, imgW, imgH, capH, border, minW, minH)
	if res != taller {
		t.Fatalf("bottom edge with spare height must only change the height: got %+v, want %+v", res, taller)
	}

	// 오른쪽 가장자리는 여백이 없으므로 너비로 비율을 맞춘다.
	narrower := prev
	narrower.Right -= 500
	res = AdjustSizingRect(prev, prev, narrower, wmszRight, imgW, imgH, capH, border, minW, minH)
	if res.Width() != 502 || res.Height() != prev.Height() {
		t.Fatalf("right edge: got %dx%d, want 502x%d", res.Width(), res.Height(), prev.Height())
	}
}

func TestToolbarCollapsesIntoStyleMenuWhenNarrow(t *testing.T) {
	for _, dpi := range []int32{96, 144} {
		full := fullToolbarWidth(dpi)
		wide := computeToolbarLayout(full, 30, 32, dpi, true, true, true)
		if wide.collapsed {
			t.Fatalf("dpi %d: toolbar at full width %d must not collapse", dpi, full)
		}

		minW := win32.ScaleDPI(baseMinWinWidth, dpi)
		lay := computeToolbarLayout(minW, 30, 32, dpi, true, true, true)
		if !lay.collapsed {
			t.Fatalf("dpi %d: toolbar at %d must collapse", dpi, minW)
		}
		ids := []int{}
		for _, it := range lay.items {
			ids = append(ids, it.id)
			if it.rect.Left < 0 || it.rect.Right > minW {
				t.Fatalf("dpi %d: item %d %+v is outside the %dpx window", dpi, it.id, it.rect, minW)
			}
		}
		want := []int{btnStyleMenu, btnUndo, btnRedo, btnClear, btnAIChat}
		if len(ids) != len(want) {
			t.Fatalf("dpi %d: items = %v, want %v", dpi, ids, want)
		}
		for i := range want {
			if ids[i] != want[i] {
				t.Fatalf("dpi %d: items = %v, want %v", dpi, ids, want)
			}
		}
		for i := 1; i < len(lay.items); i++ {
			if lay.items[i].rect.Left < lay.items[i-1].rect.Right {
				t.Fatalf("dpi %d: items %d and %d overlap", dpi, lay.items[i-1].id, lay.items[i].id)
			}
		}
	}
}

// 좁은 캡션에서도 제목 자리를 남기고, 빠진 도구는 ⋮ 팝업으로 옮긴다.
func TestCaptionLayoutKeepsRoomForTitle(t *testing.T) {
	const capH, btnW, toolW, sepW = 30, 32, 28, 7
	lay := computeCaptionLayout(172, capH, btnW, toolW, sepW, true)
	for _, it := range lay.items {
		if it.id == btnRect || it.id == btnEllipse || it.id == btnArrow || it.id == btnResetNum {
			t.Fatalf("172px caption must drop the tools and reset, got item %d", it.id)
		}
	}
	if lay.buttonsLeft < baseCaptionTitleMin {
		t.Fatalf("title room = %d, want at least %d", lay.buttonsLeft, baseCaptionTitleMin)
	}

	wide := computeCaptionLayout(400, capH, btnW, toolW, sepW, true)
	hasRect := false
	for _, it := range wide.items {
		hasRect = hasRect || it.id == btnRect
	}
	if !hasRect {
		t.Fatal("400px caption must keep the drawing tools")
	}
	if wide.buttonsLeft < baseCaptionTitleMin {
		t.Fatalf("wide title room = %d", wide.buttonsLeft)
	}
}

func TestStylePopupLayoutOrder(t *testing.T) {
	withTools := computeStylePopupLayout(96, true)
	want := []int{btnRect, btnEllipse, btnArrow,
		btnColorBase, btnColorBase + 1, btnColorBase + 2, btnColorBase + 3, btnColorBase + 4,
		btnStrokeBase, btnStrokeBase + 1, btnStrokeBase + 2}
	if len(withTools.items) != len(want) || len(withTools.sepYs) != 2 {
		t.Fatalf("with tools: %d items, %d separators", len(withTools.items), len(withTools.sepYs))
	}
	for i, it := range withTools.items {
		if it.id != want[i] {
			t.Fatalf("item %d = %d, want %d", i, it.id, want[i])
		}
		if i > 0 && it.rect.Top < withTools.items[i-1].rect.Bottom {
			t.Fatalf("items %d and %d overlap", i-1, i)
		}
		if it.rect.Bottom > withTools.height {
			t.Fatalf("item %d is below the popup", i)
		}
	}
	noTools := computeStylePopupLayout(96, false)
	if len(noTools.items) != 8 || len(noTools.sepYs) != 1 || noTools.items[0].id != btnColorBase {
		t.Fatalf("without tools: %d items, %d separators, first %d", len(noTools.items), len(noTools.sepYs), noTools.items[0].id)
	}
	if it, ok := noTools.itemAt(noTools.width/2, noTools.items[2].rect.Top+2); !ok || it.id != btnColorBase+2 {
		t.Fatalf("itemAt missed the third color: %+v %v", it, ok)
	}
}

// 실제 창으로 ⋮ 팝업을 열고, 항목을 고르고, 닫는 흐름을 확인한다.
func TestStyleMenuPopupOpensAppliesAndCloses(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	w, err := mgr.Open(makeTestShot(400, 200, 40, 300))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var wr win32.Rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&wr)))
	if wr.Width() != w.minWinWidth() {
		t.Fatalf("narrow capture window width = %d, want the minimum %d", wr.Width(), w.minWinWidth())
	}
	if maxH := w.headerHeight() + w.upscaleTarget() + w.borderWidth(); wr.Height() > maxH {
		t.Fatalf("narrow capture window height = %d, must not exceed %d", wr.Height(), maxH)
	}

	var rc win32.Rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rc)))
	tb := computeToolbarLayout(rc.Width(), w.captionHeight(), w.toolbarHeight(), w.dpi, false, false, false)
	if !tb.collapsed {
		t.Fatal("toolbar of a minimum-width window must be collapsed")
	}

	w.executeButton(btnStyleMenu)
	if !w.styleMenuOpen() {
		t.Fatal("⋮ must open the popup")
	}
	popup := w.stylePopup
	isVisible := modUser32.NewProc("IsWindowVisible")
	if v, _, _ := isVisible.Call(popup); v == 0 {
		t.Fatal("popup must be visible")
	}
	if !w.popupTools {
		t.Fatal("popup must carry the drawing tools when the caption has no room for them")
	}

	lay := computeStylePopupLayout(w.dpi, w.popupTools)
	click := func(id int) {
		for _, it := range lay.items {
			if it.id == id {
				x := (it.rect.Left + it.rect.Right) / 2
				y := (it.rect.Top + it.rect.Bottom) / 2
				procSendMessageW.Call(popup, wmLButtonDown, 0, uintptr(uint32(uint16(x))|uint32(uint16(y))<<16))
				return
			}
		}
		t.Fatalf("popup has no item %d", id)
	}
	click(btnColorBase + 2)
	click(btnStrokeBase + 2)
	click(btnEllipse)
	if w.colorIdx != 2 || w.strokeIdx != 2 || w.activeTool != annotate.ToolEllipse {
		t.Fatalf("popup choices not applied: color=%d stroke=%d tool=%v", w.colorIdx, w.strokeIdx, w.activeTool)
	}
	if !w.styleMenuOpen() {
		t.Fatal("popup stays open so several options can be picked in a row")
	}
	dumpStylePopupForReview(t, w)

	procSendMessageW.Call(w.hwnd, wmKeyDown, vkEscape, 0)
	if w.styleMenuOpen() {
		t.Fatal("Esc must close the popup")
	}
	if w.activeTool != annotate.ToolEllipse {
		t.Fatal("Esc that closes the popup must not also clear the tool")
	}

	w.executeButton(btnStyleMenu)
	w.executeButton(btnStyleMenu)
	if w.styleMenuOpen() {
		t.Fatal("pressing ⋮ again must close the popup")
	}

	w.executeButton(btnStyleMenu)
	popup = w.stylePopup
	procSetWindowPos.Call(w.hwnd, 0, uintptr(wr.Left+20), uintptr(wr.Top+20), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
	if w.styleMenuOpen() {
		t.Fatal("moving the capture window must close the popup")
	}
	isWindow := modUser32.NewProc("IsWindow")
	if alive, _, _ := isWindow.Call(popup); alive != 0 {
		t.Fatal("closed popup window must be destroyed")
	}

	w.executeButton(btnStyleMenu)
	popup = w.stylePopup
	mgr.CloseAll()
	if alive, _, _ := isWindow.Call(popup); alive != 0 {
		t.Fatal("popup must be destroyed with its capture window")
	}
	popupRegistryMu.Lock()
	left := len(popupRegistry)
	popupRegistryMu.Unlock()
	if left != 0 {
		t.Fatalf("popup registry leaked %d entries", left)
	}
}

// CAPTUREAGENT_DUMP_DIR이 있으면 접힌 툴바와 ⋮ 팝업을 PNG로 남겨 눈으로 확인할 수 있게 한다.
func dumpStylePopupForReview(t *testing.T, w *Window) {
	dir := os.Getenv("CAPTUREAGENT_DUMP_DIR")
	if dir == "" {
		return
	}
	dpi := w.dpi
	width := win32.ScaleDPI(baseMinWinWidth, dpi)
	tbH := w.toolbarHeight()
	tbBuf := make([]byte, int(width)*int(tbH)*4)
	renderToolbarBGRA(tbBuf, toolbarStyle{width: width, capH: 0, height: tbH, dpi: dpi, colorIdx: w.colorIdx, strokeIdx: w.strokeIdx, canUndo: true, menuOpen: true})

	lay := computeStylePopupLayout(dpi, true)
	popBuf := make([]byte, int(lay.width)*int(lay.height)*4)
	renderStylePopupBGRA(popBuf, lay, stylePopupStyle{dpi: dpi, activeTool: w.activeTool, colorIdx: w.colorIdx, strokeIdx: w.strokeIdx, hoverID: btnColorBase})

	gap := win32.ScaleDPI(2, dpi)
	img := image.NewRGBA(image.Rect(0, 0, int(width), int(tbH+gap+lay.height)))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	put := func(buf []byte, bw, bh, ox, oy int) {
		for y := 0; y < bh; y++ {
			for x := 0; x < bw; x++ {
				i := (y*bw + x) * 4
				img.Set(ox+x, oy+y, color.RGBA{buf[i+2], buf[i+1], buf[i], 255})
			}
		}
	}
	put(tbBuf, int(width), int(tbH), 0, 0)
	put(popBuf, int(lay.width), int(lay.height), int(win32.ScaleDPI(tbPadX, dpi)), int(tbH+gap))

	f, err := os.Create(filepath.Join(dir, "viewer_style_popup.png"))
	if err != nil {
		t.Logf("dump: %v", err)
		return
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Logf("dump: %v", err)
	}
}

// simulateSizingDrag는 Windows의 크기 조절 루프를 흉내 낸다. 끄는 가장자리는 시작 위치에서 마우스가 움직인
// 만큼(mx, my) 옮기고, 나머지 가장자리는 직전 결과를 그대로 쓴다. 단계마다 창 크기가 바뀐 최대 폭과
// 마지막 창을 돌려준다.
func simulateSizingDrag(start win32.Rect, edge uint32, steps int, stepX, stepY int32, imgW, imgH int32) (maxDW, maxDH int32, final win32.Rect) {
	return simulateSizingDragMode(start, edge, steps, stepX, stepY, imgW, imgH, false)
}

// simulateSizingDragMode의 outline이 true면 "끄는 동안 창 내용 표시"가 꺼진 경우를 흉내 낸다.
// 이때 창은 끝날 때까지 움직이지 않으므로 GetWindowRect(prev)는 계속 시작 사각형이다.
func simulateSizingDragMode(start win32.Rect, edge uint32, steps int, stepX, stepY int32, imgW, imgH int32, outline bool) (maxDW, maxDH int32, final win32.Rect) {
	const capH, border, minW, minH = 62, 1, 172, 36
	prev := start
	for i := 1; i <= steps; i++ {
		mx, my := stepX*int32(i), stepY*int32(i)
		r := prev
		switch edge {
		case wmszLeft, wmszTopLeft, wmszBottomLeft:
			r.Left = start.Left + mx
		case wmszRight, wmszTopRight, wmszBottomRight:
			r.Right = start.Right + mx
		}
		switch edge {
		case wmszTop, wmszTopLeft, wmszTopRight:
			r.Top = start.Top + my
		case wmszBottom, wmszBottomLeft, wmszBottomRight:
			r.Bottom = start.Bottom + my
		}
		windowRect := prev
		if outline {
			windowRect = start
		}
		res := AdjustSizingRect(start, windowRect, r, edge, imgW, imgH, capH, border, minW, minH)
		if d := abs32(res.Width() - prev.Width()); d > maxDW {
			maxDW = d
		}
		if d := abs32(res.Height() - prev.Height()); d > maxDH {
			maxDH = d
		}
		prev = res
	}
	return maxDW, maxDH, prev
}

// 모서리와 가장자리를 몇 px씩 끌 때 창 크기가 한 번에 크게 뛰지 않아야 한다. 예전에는 세로로 좁은
// 캡처의 모서리를 끌면, 그림이 최소 너비를 채우는 순간 높이가 500px 넘게 뛰었다.
func TestAdjustSizingRectDragIsContinuous(t *testing.T) {
	const capH, border = 62, 1
	win := func(dispW, dispH int32) win32.Rect {
		w := dispW + 2*border
		if w < 172 {
			w = 172
		}
		return win32.Rect{Left: 300, Top: 100, Right: 300 + w, Bottom: 100 + capH + dispH + border}
	}
	cases := []struct {
		name       string
		imgW, imgH int32
		start      win32.Rect
	}{
		{"40x300 shown 44x330", 40, 300, win(44, 330)},
		{"100x300 shown 110x330", 100, 300, win(110, 330)},
		{"60x200 shown 99x330", 60, 200, win(99, 330)},
		{"400x300", 400, 300, win(400, 300)},
		{"1000x10 strip", 1000, 10, win32.Rect{Left: 0, Top: 100, Right: 1002, Bottom: 100 + capH + 36 + border}},
		// 사용자가 여백을 넓혀 둔 창에서 시작하는 끌기
		{"40x300 widened +300", 40, 300, win32.Rect{Left: 300, Top: 100, Right: 300 + 472, Bottom: 100 + capH + 330 + border}},
		{"100x300 widened +300", 100, 300, win32.Rect{Left: 300, Top: 100, Right: 300 + 472, Bottom: 100 + capH + 330 + border}},
		{"1000x10 strip taller +300", 1000, 10, win32.Rect{Left: 0, Top: 100, Right: 1002, Bottom: 100 + capH + 336 + border}},
		{"400x300 widened to 800", 400, 300, win32.Rect{Left: 0, Top: 100, Right: 802, Bottom: 100 + capH + 300 + border}},
	}
	drags := []struct {
		edge         uint32
		stepX, stepY int32
	}{
		{wmszBottomRight, 2, 2},
		{wmszBottomRight, -1, -1},
		{wmszBottomRight, 3, 0},
		{wmszBottomRight, 0, 3},
		{wmszTopLeft, -2, -2},
		{wmszRight, 2, 0},
		{wmszLeft, 1, 0},
		{wmszBottom, 0, 2},
		{wmszTop, 0, 1},
	}
	for _, c := range cases {
		for _, d := range drags {
			for _, outline := range []bool{false, true} {
				maxDW, maxDH, final := simulateSizingDragMode(c.start, d.edge, 200, d.stepX, d.stepY, c.imgW, c.imgH, outline)
				// 한 단계에 마우스가 최대 3px 움직이므로, 비율을 지키느라 생기는 변화를 넉넉히 잡아도 12px를 넘지 않는다.
				if maxDW > 12 || maxDH > 12 {
					t.Fatalf("%s edge %d step (%d,%d) outline=%v: window jumped by %dx%d in one step (final %dx%d)",
						c.name, d.edge, d.stepX, d.stepY, outline, maxDW, maxDH, final.Width(), final.Height())
				}
			}
		}
	}
}

// 최소 크기에 걸린 뒤 더 끌면, 한 번에 끌든 1px씩 끌든 결과가 같아야 한다.
func TestAdjustSizingRectIgnoresDragSpeedPastMinimum(t *testing.T) {
	const capH, border, minW, minH = 62, 1, 172, 36
	const imgW, imgH = 40, 300
	start := win32.Rect{Left: 300, Top: 100, Right: 300 + 200 + 2*border, Bottom: 100 + capH + 1500 + border} // 5배

	r := start
	r.Left += 120
	oneShot := AdjustSizingRect(start, start, r, wmszLeft, imgW, imgH, capH, border, minW, minH)
	_, _, stepped := simulateSizingDrag(start, wmszLeft, 120, 1, 0, imgW, imgH)
	if oneShot != stepped {
		t.Fatalf("one drag %+v and 1px steps %+v must end the same", oneShot, stepped)
	}
	if oneShot.Width() != minW || oneShot.Right != start.Right {
		t.Fatalf("left edge must stop at the minimum width with the right edge anchored: %+v", oneShot)
	}

	// 양옆 여백이 있는 창(400x300 그림, 802 너비)의 왼쪽 가장자리를 그림 안쪽까지 600px 끌면,
	// 이벤트 수와 윤곽선 끌기 여부에 관계없이 그림이 마우스 위치까지 줄어든다.
	const wideW, wideH = 400, 300
	wide := win32.Rect{Left: 0, Top: 100, Right: 802, Bottom: 100 + capH + 300 + border}
	want := win32.Rect{Left: 600, Top: 100, Right: 802, Bottom: 100 + capH + 150 + border}
	for _, steps := range []int{1, 2, 3, 600} {
		for _, outline := range []bool{false, true} {
			_, _, got := simulateSizingDragMode(wide, wmszLeft, steps, int32(600/steps), 0, wideW, wideH, outline)
			if got != want {
				t.Fatalf("%d events outline=%v: got %+v, want %+v", steps, outline, got, want)
			}
		}
	}

	// 같은 창을 최소 너비 아래까지(700px) 끌어도 결과는 최소 너비 기준의 한 가지다.
	wantMin := win32.Rect{Left: 802 - minW, Top: 100, Right: 802, Bottom: 100 + capH + 128 + border}
	for _, steps := range []int{1, 2, 3, 700} {
		for _, outline := range []bool{false, true} {
			_, _, got := simulateSizingDragMode(wide, wmszLeft, steps, int32(700/steps), 0, wideW, wideH, outline)
			if got != wantMin {
				t.Fatalf("past minimum, %d events outline=%v: got %+v, want %+v", steps, outline, got, wantMin)
			}
		}
	}
}

// 캡션 더블클릭으로 처음 크기로 되돌려도 창이 옮겨지지 않아야 한다. 예전에는 확대되었거나 양옆 여백이
// 있는 창이 더블클릭할 때마다 왼쪽 위로 움직였다.
func TestResetToActualSizeKeepsWindowInPlace(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	for _, sz := range [][2]int32{{40, 300}, {120, 90}, {600, 400}} {
		w, err := mgr.Open(makeTestShot(400, 300, sz[0], sz[1]))
		if err != nil {
			t.Fatalf("Open %v: %v", sz, err)
		}
		var before, after win32.Rect
		procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&before)))
		for i := 0; i < 3; i++ {
			w.resetToActualSize()
		}
		procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&after)))
		if d := abs32(after.Left - before.Left); d > 1 || abs32(after.Top-before.Top) > 1 || after.Width() != before.Width() || after.Height() != before.Height() {
			t.Fatalf("%dx%d: reset moved the window from %+v to %+v", sz[0], sz[1], before, after)
		}
	}
}
