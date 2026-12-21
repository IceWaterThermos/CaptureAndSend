//go:build windows

package viewer

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/capture"
)

func makeTestShot(x, y, w, h int32) *capture.Shot {
	pix := make([]byte, int(w)*int(h)*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0] = 0x40
		pix[i+1] = 0x40
		pix[i+2] = 0x40
		pix[i+3] = 0xFF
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

func testRectShape(i int) Shape {
	return Shape{Kind: shapeRect, X0: float64(10 + i*5), Y0: 12, X1: float64(70 + i*5), Y1: 60, Color: paletteColors[0], Stroke: 4}
}

func TestStylePersistsAcrossWindowsAndRestarts(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cfgPath := filepath.Join(t.TempDir(), "CaptureAgent", "viewer_config.json")
	mgr := newManager(0, nil, cfgPath)
	defer mgr.CloseAll()

	w1, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open(1): %v", err)
	}
	if w1.colorIdx != defaultColorIndex || w1.strokeIdx != defaultStrokeIndex {
		t.Fatalf("first window should start with defaults, got color=%d stroke=%d", w1.colorIdx, w1.strokeIdx)
	}

	w1.executeButton(btnColorBase + 3)
	w1.executeButton(btnStrokeBase + 2)
	w2, err := mgr.Open(makeTestShot(120, 120, 240, 160))
	if err != nil {
		t.Fatalf("Open(2): %v", err)
	}
	if w2.colorIdx != 3 || w2.strokeIdx != 2 {
		t.Fatalf("new window should inherit color=3 stroke=2, got color=%d stroke=%d", w2.colorIdx, w2.strokeIdx)
	}

	// 다른 창에서 고른 값은 이미 열린 창을 바꾸지 않고, 다음 새 창부터 반영된다.
	w2.executeButton(btnColorBase + 1)
	if w1.colorIdx != 3 {
		t.Fatalf("selection in w2 must not change w1, got color=%d", w1.colorIdx)
	}
	w3, err := mgr.Open(makeTestShot(140, 140, 240, 160))
	if err != nil {
		t.Fatalf("Open(3): %v", err)
	}
	if w3.colorIdx != 1 || w3.strokeIdx != 2 {
		t.Fatalf("w3 should start with color=1 stroke=2, got color=%d stroke=%d", w3.colorIdx, w3.strokeIdx)
	}

	// 앱을 다시 시작해도(새 Manager) 마지막 선택이 이어진다.
	mgr2 := newManager(0, nil, cfgPath)
	defer mgr2.CloseAll()
	w4, err := mgr2.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open(4): %v", err)
	}
	if w4.colorIdx != 1 || w4.strokeIdx != 2 {
		t.Fatalf("restarted manager should load color=1 stroke=2, got color=%d stroke=%d", w4.colorIdx, w4.strokeIdx)
	}
}

func TestManagerWithoutConfigPathDoesNotPersist(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	w, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	w.executeButton(btnColorBase + 4)
	w2, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open(2): %v", err)
	}
	if w2.colorIdx != 4 {
		t.Fatalf("in-memory selection should still carry over, got %d", w2.colorIdx)
	}
}

// 새 캡처는 열자마자, 주석을 고친 캡처는 고칠 때마다 저장할 곳에 넘긴다. 넘긴 PNG에는 그때의 주석이 담긴다.
func TestImageSinkGetsNewCapturesAndEdits(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	type call struct {
		id     int
		edited bool
		export func() ([]byte, error)
	}
	var calls []call
	mgr := newManager(0, nil, "")
	mgr.SetImageSink(func(id int, export func() ([]byte, error), edited bool) {
		calls = append(calls, call{id, edited, export})
	})
	defer mgr.CloseAll()

	w, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(calls) != 1 || calls[0].id != w.ID() || calls[0].edited {
		t.Fatalf("calls after Open = %+v", calls)
	}
	plain, err := calls[0].export()
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	w.addShape(Shape{Kind: shapeRect, X0: 10, Y0: 10, X1: 80, Y1: 60, Color: paletteColors[0], Stroke: 4})
	if len(calls) != 2 || calls[1].id != w.ID() || !calls[1].edited {
		t.Fatalf("calls after an edit = %+v", calls)
	}
	edited, err := calls[1].export()
	if err != nil {
		t.Fatalf("export after edit: %v", err)
	}
	if bytes.Equal(plain, edited) {
		t.Fatal("the PNG after an edit must include the new shape")
	}
	// 처음 넘긴 PNG는 나중 주석에 영향을 받지 않는다.
	again, _ := calls[0].export()
	if !bytes.Equal(plain, again) {
		t.Fatal("the PNG handed over at Open changed after a later edit")
	}
}

func TestResetNumberingClosesAllCapturesAndRestartsAtOne(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var counts []int
	mgr := newManager(0, func(c int) { counts = append(counts, c) }, "")
	defer mgr.CloseAll()

	if mgr.canResetNumbering() {
		t.Fatal("reset should be disabled with no windows and numbering at #1")
	}
	w1, _ := mgr.Open(makeTestShot(100, 100, 240, 160))
	w2, _ := mgr.Open(makeTestShot(120, 120, 240, 160))
	if w1 == nil || w2 == nil || mgr.NextNumber() != 3 {
		t.Fatalf("setup failed, next=%d", mgr.NextNumber())
	}
	if !mgr.canResetNumbering() {
		t.Fatal("reset should be enabled while capture windows are open")
	}

	mgr.ResetNumbering()
	if mgr.Count() != 0 {
		t.Fatalf("expected all windows closed, got %d", mgr.Count())
	}
	if mgr.NextNumber() != 1 {
		t.Fatalf("expected NextNumber=1, got %d", mgr.NextNumber())
	}
	if !w1.destroyed || !w2.destroyed || w1.hwnd != 0 {
		t.Fatalf("closed windows must be marked destroyed (w1=%v w2=%v hwnd=%d)", w1.destroyed, w2.destroyed, w1.hwnd)
	}
	if mgr.canResetNumbering() {
		t.Fatal("reset should be disabled again after reset")
	}
	if len(counts) == 0 || counts[len(counts)-1] != 0 {
		t.Fatalf("unexpected count callbacks: %v", counts)
	}

	w3, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open after reset: %v", err)
	}
	if w3.ID() != 1 || mgr.Count() != 1 {
		t.Fatalf("expected a single #1 window after reset, got id=%d count=%d", w3.ID(), mgr.Count())
	}
}

func TestPinAllPinsAndRaisesEveryCaptureWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	if n := mgr.PinAll(); n != 0 {
		t.Fatalf("PinAll with no windows = %d", n)
	}

	w1, _ := mgr.Open(makeTestShot(100, 100, 240, 160))
	w2, _ := mgr.Open(makeTestShot(120, 120, 240, 160))
	w3, _ := mgr.Open(makeTestShot(140, 140, 240, 160))
	if w1 == nil || w2 == nil || w3 == nil {
		t.Fatal("setup failed")
	}
	w2.SetPinned(true) // 이미 고정된 창도 고정된 채로 다시 올라온다
	// SW_MINIMIZE는 다음 창(다른 프로세스일 수 있다)을 활성화하므로, 활성 창을 넘기지 않고 최소화한다.
	const swShowMinNoActive = 7
	procShowWindow.Call(w1.hwnd, swShowMinNoActive)
	// Windows는 전경이 아닌 프로세스가 항상 위 창의 순서를 바꾸는 것을 제한한다. 실제 앱에서는 사용자가
	// AI 대화방의 버튼을 눌러 이 프로세스가 전경일 때 PinAll이 불린다. z 순서는 같은 조건일 때만 확인한다.
	ownForeground := processOwnsForeground()

	if n := mgr.PinAll(); n != 3 {
		t.Fatalf("PinAll = %d, want 3", n)
	}
	getExStyle := modUser32.NewProc("GetWindowLongPtrW")
	const gwlExStyle = ^uintptr(19) // -20
	for _, w := range []*Window{w1, w2, w3} {
		if !w.IsPinned() {
			t.Fatalf("#%d must be pinned", w.ID())
		}
		if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
			t.Fatalf("#%d must be restored from minimized", w.ID())
		}
	}
	if !ownForeground {
		t.Log("topmost and z-order checks skipped: the test process does not own the foreground window")
		return
	}
	for _, w := range []*Window{w1, w2, w3} {
		ex, _, _ := getExStyle.Call(w.hwnd, gwlExStyle)
		if ex&wsExTopmost == 0 {
			t.Fatalf("#%d must be WS_EX_TOPMOST", w.ID())
		}
	}

	// 번호 순서대로 올리므로 z 순서는 위에서부터 #3, #2, #1이다.
	getWindow := modUser32.NewProc("GetWindow")
	const gwHwndNext = 2
	pos := map[uintptr]int{}
	i := 0
	for h, _, _ := getWindow.Call(w3.hwnd, 0); h != 0 && i < 10000; h, _, _ = getWindow.Call(h, gwHwndNext) {
		pos[h] = i
		i++
	}
	if !(pos[w3.hwnd] < pos[w2.hwnd] && pos[w2.hwnd] < pos[w1.hwnd]) {
		t.Fatalf("z-order must be #3, #2, #1 from the top: %d %d %d", pos[w3.hwnd], pos[w2.hwnd], pos[w1.hwnd])
	}
}

func TestResetButtonUsesHandlerOrDefault(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()

	// 핸들러가 없으면 버튼이 ResetNumbering을 실행한다. 누른 창 자신도 닫힌다.
	w1, _ := mgr.Open(makeTestShot(100, 100, 240, 160))
	w2, _ := mgr.Open(makeTestShot(120, 120, 240, 160))
	w1.executeButton(btnResetNum)
	if mgr.Count() != 0 || mgr.NextNumber() != 1 || !w1.destroyed || !w2.destroyed {
		t.Fatalf("default reset: count=%d next=%d", mgr.Count(), mgr.NextNumber())
	}
	if w1.resetFeedback {
		t.Fatal("a closed window must not start reset feedback")
	}

	// 핸들러가 있으면 핸들러만 실행한다.
	calls := 0
	mgr.SetResetHandler(func() {
		calls++
		mgr.ResetNumbering()
	})
	w3, _ := mgr.Open(makeTestShot(100, 100, 240, 160))
	w3.executeButton(btnResetNum)
	if calls != 1 || mgr.Count() != 0 || mgr.NextNumber() != 1 {
		t.Fatalf("handler reset: calls=%d count=%d next=%d", calls, mgr.Count(), mgr.NextNumber())
	}

	// 창을 닫지 않는 핸들러라면 창이 살아 있으므로 피드백이 표시된다.
	mgr.SetResetHandler(func() {})
	w4, _ := mgr.Open(makeTestShot(100, 100, 240, 160))
	w4.executeButton(btnResetNum)
	if w4.destroyed || !w4.resetFeedback {
		t.Fatalf("surviving window should show reset feedback (destroyed=%v feedback=%v)", w4.destroyed, w4.resetFeedback)
	}
}

func TestClearUndoRedoRestoresAllAnnotationsAtOnce(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	changes := 0
	mgr.SetAICallbacks(nil, func() { changes++ })

	w, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if w.CanUndo() || w.CanRedo() {
		t.Fatal("fresh window must have nothing to undo or redo")
	}
	if w.ClearShapes() {
		t.Fatal("ClearShapes on an empty window must do nothing")
	}

	w.addShape(testRectShape(0))
	w.addShape(testRectShape(1))
	w.addShape(testRectShape(2))
	if changes != 3 {
		t.Fatalf("expected 3 change notifications after adds, got %d", changes)
	}

	if !w.ClearShapes() || len(w.Shapes()) != 0 {
		t.Fatalf("expected shapes cleared, got %d", len(w.Shapes()))
	}
	if !w.CanUndo() || w.CanRedo() {
		t.Fatalf("after clear: CanUndo=%v CanRedo=%v, want true/false", w.CanUndo(), w.CanRedo())
	}
	if changes != 4 {
		t.Fatalf("expected a notification for clear, got %d", changes)
	}

	if !w.Undo() || len(w.Shapes()) != 3 {
		t.Fatalf("Undo after clear must restore all 3 shapes, got %d", len(w.Shapes()))
	}
	if !w.CanRedo() {
		t.Fatal("Redo must be available after undoing a clear")
	}
	if got := w.Shapes(); got[0] != testRectShape(0) || got[2] != testRectShape(2) {
		t.Fatalf("restored shapes lost their order or content: %+v", got)
	}
	if changes != 5 {
		t.Fatalf("expected a notification for undo, got %d", changes)
	}

	if !w.Redo() || len(w.Shapes()) != 0 {
		t.Fatalf("Redo must clear again, got %d shapes", len(w.Shapes()))
	}
	if !w.CanUndo() || w.CanRedo() {
		t.Fatalf("after redo of clear: CanUndo=%v CanRedo=%v, want true/false", w.CanUndo(), w.CanRedo())
	}

	// 다시 되살린 뒤 한 개씩 취소·재실행: 지우기 이전의 추가 동작이 이어서 취소된다.
	w.Undo()
	if !w.Undo() || len(w.Shapes()) != 2 {
		t.Fatalf("second Undo must remove only the last added shape, got %d", len(w.Shapes()))
	}
	if !w.Redo() || len(w.Shapes()) != 3 {
		t.Fatalf("Redo must re-add the shape, got %d", len(w.Shapes()))
	}

	// 새 도형을 그리면 다시 실행 기록이 사라진다.
	w.Undo()
	w.addShape(testRectShape(3))
	if w.CanRedo() {
		t.Fatal("drawing a new shape must clear the redo history")
	}
	if len(w.Shapes()) != 3 {
		t.Fatalf("expected 3 shapes, got %d", len(w.Shapes()))
	}
}

func TestToolbarEnablesUndoAfterClearEvenWithNoShapes(t *testing.T) {
	// 전체 지우기 직후에는 도형이 0개여도 실행 취소 버튼이 활성이어야 한다.
	lay := computeToolbarLayout(400, 30, 32, 96, true, false, false)
	for _, it := range lay.items {
		switch it.id {
		case btnUndo:
			if !it.enabled {
				t.Fatal("undo must be enabled")
			}
		case btnRedo, btnClear:
			if it.enabled {
				t.Fatalf("button %d must be disabled", it.id)
			}
		}
	}
}

func TestExportBadgeRadiusKeepsOnScreenProportion(t *testing.T) {
	cases := []struct {
		scale float64
		want  float64
	}{
		{1, 9.5},
		{0, 9.5},
		{-3, 9.5},
		{math.NaN(), 9.5},
		{math.Inf(1), 9.5},
		{2, 8},     // 화면 반지름 16(상한) / 2
		{0.5, 17},  // 화면 반지름 8.5(하한) / 0.5
		{1.2, 9.5}, // 비례 구간: 화면 반지름 11.4 / 1.2
		{0.25, 34}, // 8.5 / 0.25
		{4, 4},     // 16 / 4
		{0.9, 9.5}, // 비례 구간
		{0.8, 8.5 / 0.8},
	}
	for _, c := range cases {
		if got := exportBadgeRadius(c.scale); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("exportBadgeRadius(%v) = %v, want %v", c.scale, got, c.want)
		}
	}
	for _, s := range []float64{0.1, 0.3, 0.5, 0.8, 1, 1.5, 2, 3, 5} {
		if onScreen := exportBadgeRadius(s) * s; onScreen < 8.5-1e-9 || onScreen > 16+1e-9 {
			t.Errorf("scale %v: badge on screen would be %v px, outside [8.5, 16]", s, onScreen)
		}
		if math.Abs(exportBadgeRadius(s)*s-screenBadgeRadius(s)) > 1e-9 {
			t.Errorf("scale %v: export radius * scale must equal the on-screen radius", s)
		}
	}
}

func TestComposeAnnotatedPixelsBadgeFollowsDisplayScale(t *testing.T) {
	const w, h = 320, 220
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0], pix[i+1], pix[i+2], pix[i+3] = 0x20, 0x20, 0x20, 0xFF
	}
	shapes := []Shape{{Kind: shapeRect, X0: 100, Y0: 80, X1: 220, Y1: 160, Color: paletteColors[0], Stroke: 4}}

	changed := func(scale float64) int {
		out := composeAnnotatedPixels(pix, w, h, shapes, scale)
		n := 0
		for i := 0; i < len(out); i += 4 {
			if out[i] != pix[i] || out[i+1] != pix[i+1] || out[i+2] != pix[i+2] {
				n++
			}
		}
		return n
	}
	small, normal, large := changed(2), changed(1), changed(0.5)
	if !(small < normal && normal < large) {
		t.Fatalf("badge area must grow as the on-screen scale shrinks: scale2=%d scale1=%d scale0.5=%d", small, normal, large)
	}
	if got := changed(0); got != normal {
		t.Fatalf("non-positive scale must behave as 1: got %d want %d", got, normal)
	}
	// 도형 자체(테두리)는 배율과 무관하게 같아야 한다: 배지 영역 밖의 픽셀을 비교한다.
	a := composeAnnotatedPixels(pix, w, h, shapes, 2)
	b := composeAnnotatedPixels(pix, w, h, shapes, 0.5)
	probe := (160*w + 160) * 4 // 아래쪽 가로 변 중앙
	if !bytes.Equal(a[probe:probe+4], b[probe:probe+4]) {
		t.Fatal("stroke pixels must not depend on the display scale")
	}
}

func TestSnapshotExportIsFrozenAtSnapshotTime(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	w, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	w.addShape(testRectShape(0))
	w.addShape(testRectShape(1))

	snaps := mgr.Snapshots()
	if len(snaps) != 1 || snaps[0].ExportPNG == nil {
		t.Fatalf("expected 1 snapshot with ExportPNG, got %+v", snaps)
	}
	want, err := w.ExportPNGBytes()
	if err != nil {
		t.Fatalf("ExportPNGBytes: %v", err)
	}
	first, err := snaps[0].ExportPNG()
	if err != nil {
		t.Fatalf("snapshot ExportPNG: %v", err)
	}
	if !bytes.Equal(first, want) {
		t.Fatal("snapshot export must equal the window export at snapshot time")
	}

	// 스냅샷 뒤 주석을 바꾸고 창을 닫아도 스냅샷의 결과는 그대로여야 한다.
	w.addShape(testRectShape(2))
	w.ClearShapes()
	mgr.CloseAll()
	again, err := snaps[0].ExportPNG()
	if err != nil {
		t.Fatalf("snapshot ExportPNG after close: %v", err)
	}
	if !bytes.Equal(first, again) {
		t.Fatal("snapshot export changed after the window state changed")
	}
}

func TestRetryUntil(t *testing.T) {
	sleeps := 0
	sleep := func(time.Duration) { sleeps++ }

	calls := 0
	ok := retryUntil(10, 15*time.Millisecond, sleep, func() bool {
		calls++
		return calls == 3
	})
	if !ok || calls != 3 || sleeps != 2 {
		t.Fatalf("succeed on 3rd try: ok=%v calls=%d sleeps=%d", ok, calls, sleeps)
	}

	calls, sleeps = 0, 0
	ok = retryUntil(10, 15*time.Millisecond, sleep, func() bool {
		calls++
		return false
	})
	if ok || calls != 10 || sleeps != 9 {
		t.Fatalf("always failing: ok=%v calls=%d sleeps=%d", ok, calls, sleeps)
	}
}

func TestToolInfoUsesV2Size(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("size check applies to 64-bit builds")
	}
	if got := unsafe.Sizeof(toolInfoW{}); got != 64 {
		t.Fatalf("toolInfoW must be the 64-byte V2 layout, got %d", got)
	}
}

func TestCopyFailedFeedbackIsDistinctFromSuccess(t *testing.T) {
	render := func(copied, failed bool) []byte {
		buf := make([]byte, 360*30*4)
		renderCaptionBarBGRA(buf, captionStyle{
			width: 360, height: 30, btnWidth: 32, toolBtnW: 28, sepWidth: 7, dpi: 96,
			focused: true, canResetNum: true, copiedFeedback: copied, copyFailed: failed,
		})
		return buf
	}
	normal, ok, fail := render(false, false), render(true, false), render(false, true)
	if bytes.Equal(normal, fail) || bytes.Equal(ok, fail) {
		t.Fatal("copy failure indicator must differ from both the normal and the success states")
	}

	// 실패 표시는 색뿐 아니라 모양(X)도 달라야 한다: 성공(체크)과 같은 색 영역이라도 흰 픽셀 배치가 다르다.
	lay := computeCaptionLayout(360, 30, 32, 28, 7, true)
	var copyRect struct{ l, r int }
	for _, it := range lay.items {
		if it.id == btnCopy {
			copyRect.l, copyRect.r = int(it.rect.Left), int(it.rect.Right)
		}
	}
	whiteMask := func(buf []byte) []bool {
		var m []bool
		for y := 0; y < 30; y++ {
			for x := copyRect.l; x < copyRect.r; x++ {
				i := (y*360 + x) * 4
				m = append(m, buf[i] > 235 && buf[i+1] > 235 && buf[i+2] > 235)
			}
		}
		return m
	}
	mOK, mFail := whiteMask(ok), whiteMask(fail)
	diff := 0
	for i := range mOK {
		if mOK[i] != mFail[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Fatal("failure icon must have a different shape than the success check")
	}
}

func TestWindowTooltipIsRegistered(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mgr := newManager(0, nil, "")
	defer mgr.CloseAll()
	w, err := mgr.Open(makeTestShot(100, 100, 240, 160))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if w.tooltip == nil {
		t.Fatal("tooltip must be created (TTM_ADDTOOLW should accept the V2-sized TOOLINFO)")
	}
}

// processOwnsForeground는 지금 전경 창이 이 테스트 프로세스의 창인지 알려 준다.
func processOwnsForeground() bool {
	fg, _, _ := modUser32.NewProc("GetForegroundWindow").Call()
	if fg == 0 {
		return false
	}
	var pid uint32
	modUser32.NewProc("GetWindowThreadProcessId").Call(fg, uintptr(unsafe.Pointer(&pid)))
	return pid == uint32(os.Getpid())
}

// 그림 위의 그리기 커서는 영역 선택 화면과 같은 형광 초록 십자이며, DPI에 맞는 크기를 쓴다.
func TestDrawCursorIsGreenCross(t *testing.T) {
	sysCross, _, _ := procLoadCursorW.Call(0, idcCross)
	at96 := drawCursor(96)
	if at96 == 0 || at96 == sysCross {
		t.Fatalf("drawCursor(96) = 0x%x, want the green cross (system cross 0x%x)", at96, sysCross)
	}
	if at96 != capture.GreenCrossCursor(96) {
		t.Fatal("viewer must reuse the capture overlay's cached green cross")
	}
	if at192 := drawCursor(192); at192 == at96 || at192 == 0 {
		t.Fatalf("drawCursor(192) = 0x%x must be a larger cursor than 96 DPI (0x%x)", at192, at96)
	}
}
