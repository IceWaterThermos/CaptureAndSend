//go:build windows

package viewer

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/capture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

func TestComputeInitialRectClampsToWorkArea(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	// Capture near the very top edge (y=10) so shifting up by capH=30 would go negative -> must clamp to Top=0
	r := ComputeInitialRect(100, 10, 400, 300, work, 30, 1, 140, 36, 330)
	if r.Top != 0 {
		t.Fatalf("expected Top clamped to 0, got %d", r.Top)
	}
	if r.Width() != 402 || r.Height() != 331 {
		t.Fatalf("expected 402x331, got %dx%d", r.Width(), r.Height())
	}
}

func TestComputeInitialRectScalesOversizedCapture(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1000, Bottom: 600}
	r := ComputeInitialRect(0, 0, 2000, 1000, work, 30, 1, 140, 36, 330)
	if r.Width() > work.Width() || r.Height() > work.Height() {
		t.Fatalf("oversized capture was not scaled to fit workArea: %+v", r)
	}
	// Aspect ratio of image area should still be ~2:1
	imgW := float64(r.Width() - 2)
	imgH := float64(r.Height() - 31)
	ratio := imgW / imgH
	if math.Abs(ratio-2.0) > 0.05 {
		t.Fatalf("expected ~2.0 aspect ratio, got %.3f", ratio)
	}
}

func TestComputeInitialRectScalesUpSmallCapture(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	// Small 80x60 (4:3) capture with upscale target 314 -> image must scale up proportionally to 314x236 with zero letterboxing
	r := ComputeInitialRect(500, 400, 80, 60, work, 30, 1, 172, 36, 314)
	if r.Width() != 316 {
		t.Fatalf("expected scaled window width 316, got %d", r.Width())
	}
	imgW := r.Width() - 2
	imgH := r.Height() - 31
	dst := ComputeImageDestRect(r.Width(), r.Height(), 80, 60, 30, 1)
	if dst.Width() != imgW || dst.Height() != imgH {
		t.Fatalf("expected zero letterboxing (dst=%dx%d, avail=%dx%d)", dst.Width(), dst.Height(), imgW, imgH)
	}
	ratio := float64(imgW) / float64(imgH)
	if math.Abs(ratio-(80.0/60.0)) > 0.02 {
		t.Fatalf("expected 4:3 aspect ratio preserved, got %.3f", ratio)
	}
}

func TestAdjustSizingRectPreservesAspectAndAnchor(t *testing.T) {
	const (
		imgW, imgH = 400, 200 // 2:1 aspect ratio
		capH       = 30
		border     = 1
		minW       = 140
		minH       = 36
	)

	// Dragging right edge to widen image area from 400 to 600 -> image height must become 300
	prev := win32.Rect{Left: 100, Top: 100, Right: 100 + 400 + 2*border, Bottom: 100 + 200 + capH + border}
	start := win32.Rect{Left: 100, Top: 100, Right: 100 + 600 + 2*border, Bottom: 100 + 200 + capH + border}
	res := AdjustSizingRect(prev, prev, start, wmszRight, imgW, imgH, capH, border, minW, minH)
	if res.Left != 100 || res.Top != 100 {
		t.Fatalf("expected top-left anchor preserved, got (%d,%d)", res.Left, res.Top)
	}
	if gotImgW := res.Width() - 2*border; gotImgW != 600 {
		t.Fatalf("expected image width 600, got %d", gotImgW)
	}
	if gotImgH := res.Height() - capH - border; gotImgH != 300 {
		t.Fatalf("expected image height 300, got %d", gotImgH)
	}

	// Dragging top-left corner inward past minimum -> right & bottom must remain anchored!
	tiny := win32.Rect{Left: 480, Top: 320, Right: 500, Bottom: 350}
	clamped := AdjustSizingRect(res, res, tiny, wmszTopLeft, imgW, imgH, capH, border, minW, minH)
	if clamped.Right != 500 || clamped.Bottom != 350 {
		t.Fatalf("expected bottom-right anchor (500,350), got (%d,%d)", clamped.Right, clamped.Bottom)
	}
	if clamped.Width() < minW {
		t.Fatalf("expected width >= %d, got %d", minW, clamped.Width())
	}
}

func TestComputeImageDestRectCentersNarrowCapture(t *testing.T) {
	// Window is 140 wide (minimum), capture is 40x200 -> should center horizontally without stretching
	dst := ComputeImageDestRect(140, 231, 40, 200, 30, 1)
	if dst.Width() != 40 || dst.Height() != 200 {
		t.Fatalf("expected 40x200 unstretched, got %dx%d", dst.Width(), dst.Height())
	}
	if dst.Left != 50 {
		t.Fatalf("expected centered Left=50, got %d", dst.Left)
	}
}

func TestHitTestButtonsAndResizeEdges(t *testing.T) {
	const (
		w, h      = 400, 300
		capH      = 30
		btnW      = 34
		margin    = 6
		cornerPri = 3
	)

	// Center of Close button -> HTCLIENT (so WM_LBUTTONDOWN clicks Close)
	if got := HitTest(w-17, 15, w, h, capH, btnW, margin, cornerPri); got != htClient {
		t.Fatalf("expected htClient on Close button, got %d", got)
	}
	// Center of Pin button -> HTCLIENT
	if got := HitTest(w-btnW-17, 15, w, h, capH, btnW, margin, cornerPri); got != htClient {
		t.Fatalf("expected htClient on Pin button, got %d", got)
	}
	// Middle of caption bar -> HTCAPTION (drag window)
	if got := HitTest(120, 15, w, h, capH, btnW, margin, cornerPri); got != htCaption {
		t.Fatalf("expected htCaption on caption bar, got %d", got)
	}
	// Bottom-right corner -> HTBOTTOMRIGHT
	if got := HitTest(w-2, h-2, w, h, capH, btnW, margin, cornerPri); got != htBottomRight {
		t.Fatalf("expected htBottomRight, got %d", got)
	}
	// Top-left corner -> HTTOPLEFT
	if got := HitTest(2, 2, w, h, capH, btnW, margin, cornerPri); got != htTopLeft {
		t.Fatalf("expected htTopLeft, got %d", got)
	}
	// Image interior -> HTCLIENT
	if got := HitTest(200, 150, w, h, capH, btnW, margin, cornerPri); got != htClient {
		t.Fatalf("expected htClient inside image, got %d", got)
	}
}

func TestFormatCaptionTitleUsesNumberAndTimestamp(t *testing.T) {
	ts := time.Date(2026, 12, 17, 9, 59, 6, 0, time.Local)
	full := formatCaptionTitle(1, ts, 640, 480, 640, 480)
	if full != "#1 · 09:59:06 · 640×480" {
		t.Fatalf("unexpected 100%% caption title: %q", full)
	}

	zoomed := formatCaptionTitle(2, ts, 640, 480, 320, 240)
	if zoomed != "#2 · 09:59:06 · 50%" {
		t.Fatalf("unexpected zoomed caption title: %q", zoomed)
	}

	compact := formatCompactCaptionTitle(3, ts)
	if compact != "#3 · 09:59:06" {
		t.Fatalf("unexpected compact caption title: %q", compact)
	}
}

func TestRenderCaptionBarProducesOpaquePixels(t *testing.T) {
	buf := make([]byte, 360*30*4)
	renderCaptionBarBGRA(buf, captionStyle{
		width:       360,
		height:      30,
		btnWidth:    34,
		toolBtnW:    30,
		sepWidth:    7,
		dpi:         96,
		pinned:      true,
		focused:     true,
		activeTool:  annotate.ToolRect,
		canResetNum: true,
		hoverBtn:    btnResetNum,
	})
	for i := 3; i < len(buf); i += 4 {
		if buf[i] != 255 {
			t.Fatalf("expected opaque alpha 255 at byte %d, got %d", i, buf[i])
		}
	}
}

func TestRenderToolbarAndLayoutHitTest(t *testing.T) {
	tbBuf := make([]byte, 400*32*4)
	renderToolbarBGRA(tbBuf, toolbarStyle{
		width:     400,
		capH:      30,
		height:    32,
		dpi:       96,
		colorIdx:  2,
		strokeIdx: 1,
		canUndo:   true,
		canRedo:   false,
		canClear:  true,
		hoverBtn:  btnCopy,
	})
	for i := 3; i < len(tbBuf); i += 4 {
		if tbBuf[i] != 255 {
			t.Fatalf("expected opaque alpha 255 in toolbar at byte %d, got %d", i, tbBuf[i])
		}
	}

	lay := computeToolbarLayout(400, 30, 32, 96, false, false, false)
	if len(lay.items) != len(annotate.Palette)+len(annotate.StrokeWidths)+4 {
		t.Fatalf("unexpected toolbar item count: %d", len(lay.items))
	}
	for _, it := range lay.items {
		if it.id == btnUndo || it.id == btnRedo || it.id == btnClear {
			if it.enabled {
				t.Fatalf("expected button %d disabled when no shapes exist", it.id)
			}
		}
	}

	capLay := computeCaptionLayout(360, 30, 32, 28, 7, true)
	foundCopy := false
	foundArrow := false
	foundReset := false
	for _, it := range capLay.items {
		switch it.id {
		case btnCopy:
			foundCopy = true
		case btnArrow:
			foundArrow = true
		case btnResetNum:
			foundReset = true
		}
	}
	if !foundCopy || !foundArrow || !foundReset {
		t.Fatalf("expected Copy, Arrow, and ResetNum in caption bar (copy=%v arrow=%v reset=%v)", foundCopy, foundArrow, foundReset)
	}
}

func TestViewerWindowLifecycleMultipleWindows(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var counts []int
	mgr := newManager(0, func(c int) {
		counts = append(counts, c)
	}, "")

	makeShot := func(x, y, w, h int32) *capture.Shot {
		pix := make([]byte, int(w)*int(h)*4)
		for i := 3; i < len(pix); i += 4 {
			pix[i] = 0xFF
		}
		return &capture.Shot{
			OriginX:    x,
			OriginY:    y,
			Width:      w,
			Height:     h,
			Pixels:     pix,
			CapturedAt: time.Date(2026, 12, 17, 10, 15, 30, 0, time.Local),
		}
	}

	if mgr.NextNumber() != 1 {
		t.Fatalf("expected initial NextNumber=1, got %d", mgr.NextNumber())
	}

	w1, err := mgr.Open(makeShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open(1) failed: %v", err)
	}
	w2, err := mgr.Open(makeShot(360, 140, 200, 180))
	if err != nil {
		t.Fatalf("Open(2) failed: %v", err)
	}
	if w1.ID() != 1 || w2.ID() != 2 {
		t.Fatalf("expected IDs 1 and 2, got %d and %d", w1.ID(), w2.ID())
	}
	if mgr.NextNumber() != 3 {
		t.Fatalf("expected NextNumber=3 after 2 captures, got %d", mgr.NextNumber())
	}

	w3, err := mgr.Open(makeShot(220, 180, 200, 160))
	if err != nil {
		t.Fatalf("Open(3) failed: %v", err)
	}
	if w3.ID() != 3 {
		t.Fatalf("expected ID=3, got %d", w3.ID())
	}
	if mgr.Count() != 3 {
		t.Fatalf("expected 3 open windows, got %d", mgr.Count())
	}
	if w1.IsPinned() || w2.IsPinned() {
		t.Fatal("expected new capture windows to start unpinned by default")
	}
	if w1.ActiveTool() != annotate.ToolRect {
		t.Fatalf("expected new capture windows to start with annotate.ToolRect active, got %v", w1.ActiveTool())
	}

	// Tool toggling + undo/redo/clear lifecycle
	w1.SetTool(annotate.ToolEllipse)
	if w1.ActiveTool() != annotate.ToolEllipse {
		t.Fatalf("expected annotate.ToolEllipse active, got %v", w1.ActiveTool())
	}
	w1.SetTool(annotate.ToolRect)
	if w1.ActiveTool() != annotate.ToolRect {
		t.Fatalf("expected annotate.ToolRect active, got %v", w1.ActiveTool())
	}
	w1.SetTool(annotate.ToolEllipse)
	if w1.ActiveTool() != annotate.ToolEllipse {
		t.Fatalf("expected annotate.ToolEllipse active, got %v", w1.ActiveTool())
	}
	w1.addShape(annotate.Shape{Kind: annotate.KindRect, X0: 10, Y0: 10, X1: 80, Y1: 60, Color: annotate.Palette[0], Stroke: 4})
	w1.addShape(annotate.Shape{Kind: annotate.KindEllipse, X0: 90, Y0: 20, X1: 180, Y1: 120, Color: annotate.Palette[3], Stroke: 4})
	if pngBytes, err := w1.ExportPNGBytes(); err != nil || len(pngBytes) < 100 {
		t.Fatalf("ExportPNGBytes failed: len=%d err=%v", len(pngBytes), err)
	}
	if snaps := mgr.Snapshots(); len(snaps) != 3 {
		t.Fatalf("expected 3 snapshots, got %d", len(snaps))
	}
	if !w1.Undo() || len(w1.Shapes()) != 1 {
		t.Fatalf("expected 1 shape after Undo, got %d", len(w1.Shapes()))
	}
	if !w1.Redo() || len(w1.Shapes()) != 2 {
		t.Fatalf("expected 2 shapes after Redo, got %d", len(w1.Shapes()))
	}
	if !w1.ClearShapes() || len(w1.Shapes()) != 0 {
		t.Fatalf("expected 0 shapes after ClearShapes, got %d", len(w1.Shapes()))
	}
	// Clicking active tool again closes active tool
	w1.SetTool(annotate.ToolEllipse)
	if w1.ActiveTool() != annotate.ToolNone {
		t.Fatalf("expected annotate.ToolNone after toggling active tool off, got %v", w1.ActiveTool())
	}

	w1.SetPinned(true)
	if !w1.IsPinned() {
		t.Fatal("expected w1 pinned")
	}
	w1.SetPinned(false)
	if w1.IsPinned() {
		t.Fatal("expected w1 unpinned again")
	}

	mgr.CloseAll()
	if mgr.Count() != 0 {
		t.Fatalf("expected 0 open windows after CloseAll, got %d", mgr.Count())
	}
	if len(counts) < 4 || counts[len(counts)-1] != 0 {
		t.Fatalf("unexpected count callbacks: %v", counts)
	}
}

func TestTooltipTextForButtons(t *testing.T) {
	if got := TooltipTextForButton(btnResetNum, false, true, false); got != "Close all captures and restart at #1 in a new folder" {
		t.Fatalf("unexpected reset tooltip: %q", got)
	}
	if got := TooltipTextForButton(btnResetNum, false, false, false); got != "Numbering already starts at #1" {
		t.Fatalf("unexpected disabled reset tooltip: %q", got)
	}
	if got := TooltipTextForButton(btnClear, false, true, false); got != "Clear all annotations (Ctrl+Z to undo)" {
		t.Fatalf("unexpected clear tooltip: %q", got)
	}
	if got := TooltipTextForButton(btnCopy, false, true, true); got != "Copy failed (clipboard busy)" {
		t.Fatalf("unexpected copy-failed tooltip: %q", got)
	}
	if got := TooltipTextForButton(btnCopy, false, true, false); got != "Copy to clipboard (Ctrl+C)" {
		t.Fatalf("unexpected copy tooltip: %q", got)
	}
	if got := TooltipTextForButton(btnPin, false, true, false); got != "Pin always on top" {
		t.Fatalf("unexpected pin tooltip: %q", got)
	}
	if got := TooltipTextForButton(btnPin, true, true, false); got != "Unpin window" {
		t.Fatalf("unexpected unpin tooltip: %q", got)
	}
	for _, id := range []int{btnRect, btnEllipse, btnArrow, btnClose, btnUndo, btnRedo, btnClear, btnColorBase, btnStrokeBase} {
		if TooltipTextForButton(id, false, true, false) == "" {
			t.Fatalf("missing English tooltip for button %d", id)
		}
	}
}

// TestVisualDumpStates renders actual Window.paintSized frames to PNG files when
// CAPTUREAGENT_DUMP_DIR is set, enabling pixel-level visual inspection of all UI states.
func TestVisualDumpStates(t *testing.T) {
	outDir := os.Getenv("CAPTUREAGENT_DUMP_DIR")
	if outDir == "" {
		t.Skip("set CAPTUREAGENT_DUMP_DIR to dump rendered viewer state PNGs")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	makeMockScreenshot := func(w, h int32) *capture.Shot {
		pix := make([]byte, int(w)*int(h)*4)
		for y := 0; y < int(h); y++ {
			for x := 0; x < int(w); x++ {
				i := (y*int(w) + x) * 4
				// Top half: crisp light dashboard card; Bottom half: dark editor pane
				var r, g, b uint8
				if y < int(h)/2 {
					r, g, b = 248, 250, 252 // slate-50
					if x%32 == 0 || y%32 == 0 {
						r, g, b = 226, 232, 240
					}
					if x > 24 && x < int(w)-24 && y > 22 && y < 56 {
						r, g, b = 255, 255, 255
						if x == 25 || x == int(w)-25 || y == 23 || y == 55 {
							r, g, b = 203, 213, 225
						}
					}
					if x > 40 && x < 170 && y > 75 && y < 125 {
						r, g, b = 219, 234, 254 // blue-100 card
					}
				} else {
					r, g, b = 30, 41, 59 // slate-800
					if x%32 == 0 || y%32 == 0 {
						r, g, b = 42, 55, 76
					}
					if x > 30 && x < int(w)-40 && y > int(h)/2+26 && y < int(h)-26 {
						r, g, b = 15, 23, 42 // code block
					}
				}
				pix[i+0] = b
				pix[i+1] = g
				pix[i+2] = r
				pix[i+3] = 255
			}
		}
		return &capture.Shot{
			OriginX:    100,
			OriginY:    100,
			Width:      w,
			Height:     h,
			Pixels:     pix,
			CapturedAt: time.Date(2026, 12, 17, 9, 59, 6, 0, time.Local),
		}
	}

	saveWindowPNG := func(name string, w *Window, cw, ch int32) {
		screenDC, _, _ := procGetDC.Call(0)
		defer procReleaseDC.Call(0, screenDC)
		dc, _, _ := procCreateCompatibleDC.Call(screenDC)
		defer procDeleteDC.Call(dc)
		bmp, bits, err := createTopDownDIB(dc, cw, ch)
		if err != nil {
			t.Fatalf("createTopDownDIB(%s) failed: %v", name, err)
		}
		defer procDeleteObject.Call(bmp)
		old, _, _ := procSelectObject.Call(dc, bmp)
		defer procSelectObject.Call(dc, old)

		w.paintSized(dc, cw, ch)
		procGdiFlush.Call()

		raw := unsafe.Slice((*byte)(bits), int(cw)*int(ch)*4)
		img := image.NewRGBA(image.Rect(0, 0, int(cw), int(ch)))
		for y := 0; y < int(ch); y++ {
			for x := 0; x < int(cw); x++ {
				si := (y*int(cw) + x) * 4
				di := img.PixOffset(x, y)
				img.Pix[di+0] = raw[si+2] // R
				img.Pix[di+1] = raw[si+1] // G
				img.Pix[di+2] = raw[si+0] // B
				img.Pix[di+3] = raw[si+3] // A
			}
		}
		p := filepath.Join(outDir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatalf("create %s: %v", p, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("encode %s: %v", p, err)
		}
		_ = f.Close()
	}

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()

	wMain, err := mgr.Open(makeMockScreenshot(520, 340))
	if err != nil {
		t.Fatalf("Open main: %v", err)
	}
	wMain.dpi = 96
	wMain.rebuildFont()

	// 1. Default unpinned state (toolbar always visible from start!)
	saveWindowPNG("01_default_unpinned_toolbar_open.png", wMain, 522, 403)

	// 2. Rectangle tool active, empty shapes, pinned
	wMain.pinned = true
	wMain.activeTool = annotate.ToolRect
	wMain.colorIdx = 0
	wMain.strokeIdx = 1
	wMain.hoverBtn = btnResetNum
	saveWindowPNG("02_rect_mode_pinned.png", wMain, 522, 403)

	// 3. Arrow tool active + numbered shapes 1..6 + live arrow preview (#7)
	wMain.activeTool = annotate.ToolArrow
	wMain.colorIdx = 0 // Red
	wMain.strokeIdx = 1
	wMain.hoverBtn = btnCopy
	for _, s := range []annotate.Shape{
		{Kind: annotate.KindRect, X0: 36, Y0: 70, X1: 176, Y1: 130, Color: annotate.Palette[0], Stroke: 4.0},
		{Kind: annotate.KindEllipse, X0: 210, Y0: 32, X1: 350, Y1: 142, Color: annotate.Palette[3], Stroke: 4.0},
		{Kind: annotate.KindEllipse, X0: 42, Y0: 205, X1: 290, Y1: 255, Color: annotate.Palette[1], Stroke: 3.5},
		{Kind: annotate.KindRect, X0: 310, Y0: 196, X1: 470, Y1: 306, Color: annotate.Palette[2], Stroke: 6.5},
		{Kind: annotate.KindArrow, X0: 475, Y0: 55, X1: 362, Y1: 86, Color: annotate.Palette[0], Stroke: 4.0},
		{Kind: annotate.KindArrow, X0: 70, Y0: 322, X1: 145, Y1: 262, Color: annotate.Palette[3], Stroke: 5.5},
	} {
		wMain.addShape(s)
	}
	wMain.drawing = true
	wMain.dragStartX, wMain.dragStartY = 250, 315
	wMain.dragCurX, wMain.dragCurY = 304, 260
	saveWindowPNG("03_numbered_shapes_and_arrows.png", wMain, 522, 403)
	wMain.drawing = false

	// 4. Copy + Reset feedback, unfocused unpinned
	wMain.Undo()
	wMain.pinned = false
	wMain.focused = false
	wMain.copiedFeedback = true
	wMain.resetFeedback = true
	wMain.hoverBtn = btnNone
	saveWindowPNG("04_feedback_unpinned_unfocused.png", wMain, 522, 403)
	wMain.resetFeedback = false

	// 5. Zoomed 150% with numbered badges scaling crisply
	wMain.Redo()
	wMain.pinned = true
	wMain.focused = true
	wMain.copiedFeedback = false
	wMain.activeTool = annotate.ToolNone
	saveWindowPNG("05_zoomed_150pct.png", wMain, 782, 573)

	// 6. Small capture (120x90) auto-scaled until the longer side reaches 330px, with the full toolbar
	wSmall, err := mgr.Open(makeMockScreenshot(120, 90))
	if err != nil {
		t.Fatalf("Open small: %v", err)
	}
	wSmall.dpi = 96
	wSmall.rebuildFont()
	smallInit := ComputeInitialRect(200, 200, 120, 90, win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}, 62, 1, 172, 36, 330)
	wSmall.activeTool = annotate.ToolArrow
	for _, s := range []annotate.Shape{
		{Kind: annotate.KindRect, X0: 12, Y0: 14, X1: 68, Y1: 42, Color: annotate.Palette[0], Stroke: 2.0},
		{Kind: annotate.KindEllipse, X0: 44, Y0: 48, X1: 108, Y1: 82, Color: annotate.Palette[1], Stroke: 2.0},
		{Kind: annotate.KindArrow, X0: 14, Y0: 78, X1: 46, Y1: 56, Color: annotate.Palette[3], Stroke: 2.0},
	} {
		wSmall.addShape(s)
	}
	saveWindowPNG("06_small_capture_numbered.png", wSmall, smallInit.Width(), smallInit.Height())

	// 7. High-DPI (144 DPI = 150%) with numbered badges & white badge contrast test
	wMain.dpi = 144
	wMain.rebuildFont()
	wMain.activeTool = annotate.ToolRect
	wMain.colorIdx = 4 // White
	wMain.strokeIdx = 1
	wMain.hoverBtn = btnUndo
	wMain.addShape(annotate.Shape{Kind: annotate.KindRect, X0: 380, Y0: 120, X1: 490, Y1: 175, Color: annotate.Palette[4], Stroke: 3.0})
	saveWindowPNG("07_high_dpi_150_badges.png", wMain, 640, 510)

	// 8. 세로로 좁은 캡처(40x300): 최소 너비 창에 양옆 여백을 두고, 툴바는 ⋮로 접힌다
	wNarrow, err := mgr.Open(makeMockScreenshot(40, 300))
	if err != nil {
		t.Fatalf("Open narrow: %v", err)
	}
	wNarrow.dpi = 96
	wNarrow.rebuildFont()
	narrowInit := ComputeInitialRect(200, 200, 40, 300, win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}, 62, 1, baseMinWinWidth, baseMinImageHeight, baseUpscaleTarget)
	saveWindowPNG("08_narrow_tall_capture.png", wNarrow, narrowInit.Width(), narrowInit.Height())

	// 9. 툴바만 접히고 그리기 도구는 캡션에 남는 너비
	wSmall.activeTool = annotate.ToolRect
	wSmall.hoverBtn = btnStyleMenu
	saveWindowPNG("09_collapsed_toolbar_250.png", wSmall, 250, 250*90/120+62+1)
}
