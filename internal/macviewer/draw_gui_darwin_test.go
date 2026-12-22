//go:build darwin && guitest

package macviewer

import (
	"bytes"
	"image/png"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/maccapture"
	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 이 파일은 그리기 도구의 화면 테스트다. 마우스와 키 이벤트를 창에 보내 사용자가 거치는 경로(누르기, 끌기, 떼기,
// 버튼, 단축키)로 그린다.

const menuClass = "MVMenuPanel"

// drawState는 테스트가 보는 캡처 창의 상태다.
type drawState struct {
	shapes    []annotate.Shape
	tool      annotate.Tool
	color     int
	stroke    int
	drawing   bool
	canUndo   bool
	canRedo   bool
	menuOpen  bool
	menuFrame rect
	image     rect // 창 안에서 그림이 놓인 자리
	shotScale float64
	pxPerX    float64 // 창에서 가로 1포인트가 원본 몇 픽셀인지
	pxPerY    float64 // 세로. 창 크기를 정수로 맞추므로 가로와 조금 다를 수 있다
}

func (e *env) state(id int) drawState {
	e.t.Helper()
	var st drawState
	found := false
	macguitest.OnMain(func() {
		w := windowByID(e.mgr, id)
		if w == nil {
			return
		}
		found = true
		r := w.imageRect(w.frame())
		st = drawState{
			shapes: w.notes.Snapshot(), tool: w.activeTool, color: w.colorIdx, stroke: w.strokeIdx, drawing: w.drawing,
			canUndo: w.notes.CanUndo(), canRedo: w.notes.CanRedo(), menuOpen: w.menuOpen, menuFrame: w.menuRect,
			image: r, shotScale: w.shotScale, pxPerX: float64(w.pixW) / r.width(), pxPerY: float64(w.pixH) / r.height(),
		}
	})
	if !found {
		e.t.Fatalf("no window #%d", id)
	}
	return st
}

// drag는 그림의 왼쪽 위에서 (x0, y0)포인트 떨어진 곳을 눌러 (x1, y1)까지 끌고, release가 참이면 뗀다.
func (e *env) drag(id int, win macguitest.Window, x0, y0, x1, y1 float64, mods macguitest.Modifier, release bool) {
	e.t.Helper()
	at := e.state(id).image
	ok := macguitest.Mouse(win.Number, macguitest.LeftDown, at.Left+x0, at.Top+y0, 1, mods)
	const steps = 4
	for i := 1; i <= steps; i++ {
		f := float64(i) / steps
		ok = ok && macguitest.Mouse(win.Number, macguitest.LeftDragged, at.Left+x0+(x1-x0)*f, at.Top+y0+(y1-y0)*f, 1, mods)
	}
	if release {
		ok = ok && macguitest.Mouse(win.Number, macguitest.LeftUp, at.Left+x1, at.Top+y1, 1, mods)
	}
	if !ok {
		e.t.Fatal("sending mouse events failed")
	}
}

func (e *env) editedCalls() []sinkCall {
	var out []sinkCall
	for _, c := range e.sinkCalls() {
		if c.edited {
			out = append(out, c)
		}
	}
	return out
}

// checkShape는 도형이 그림의 (x0, y0)~(x1, y1)포인트 자리에 있는지 본다.
func checkShape(t *testing.T, st drawState, got annotate.Shape, kind annotate.Kind, x0, y0, x1, y1 float64) {
	t.Helper()
	want := annotate.Shape{
		Kind: kind, X0: x0 * st.pxPerX, Y0: y0 * st.pxPerY, X1: x1 * st.pxPerX, Y1: y1 * st.pxPerY,
		Color: annotate.Palette[st.color], Stroke: annotate.StrokeWidths[st.stroke] * st.shotScale,
	}
	if got.Kind != want.Kind || got.Color != want.Color || !near(got.Stroke, want.Stroke) ||
		!near(got.X0, want.X0) || !near(got.Y0, want.Y0) || !near(got.X1, want.X1) || !near(got.Y1, want.Y1) {
		t.Errorf("shape = %+v, want %+v", got, want)
	}
}

// noteColorAt은 창 그림에서 그림 위 (x, y)포인트 둘레 3×3픽셀 안에 색 c가 있는지 본다.
func noteColorAt(t *testing.T, win macguitest.Window, st drawState, x, y float64, c rgba, name string) bool {
	t.Helper()
	snap := mustSnapshot(t, win.Number)
	macguitest.SavePNG(t, name, snap)
	b := float64(snap.Bounds().Dx()) / win.Frame.W
	px, py := int((st.image.Left+x)*b), int((st.image.Top+y)*b)
	return countColor(snap, px-1, py-1, px+2, py+2, c, 6) > 0
}

// D1. 처음 켜져 있는 사각형 도구와, 버튼으로 고른 타원·화살표를 끌어 그린다. 주석은 창, 저장할 그림에 모두 나온다.
func TestGUIDrawEveryTool(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(600, 360, 120, 120)
	id, win := e.open(shot)
	if st := e.state(id); st.tool != annotate.ToolRect || len(st.shapes) != 0 {
		t.Fatalf("a new window starts with %+v, want the rectangle tool and no notes", st)
	}

	e.drag(id, win, 60, 60, 200, 160, 0, true)
	clickButton(t, win, btnEllipse)
	e.drag(id, win, 420, 160, 260, 60, 0, true) // 거꾸로 끌어도 같은 자리에 그린다
	clickButton(t, win, btnArrow)
	e.drag(id, win, 120, 320, 480, 220, 0, true)

	st := e.state(id)
	if len(st.shapes) != 3 || st.drawing || !st.canUndo {
		t.Fatalf("after three drags the window has %+v", st)
	}
	checkShape(t, st, st.shapes[0], annotate.KindRect, 60, 60, 200, 160)
	checkShape(t, st, st.shapes[1], annotate.KindEllipse, 260, 60, 420, 160)
	checkShape(t, st, st.shapes[2], annotate.KindArrow, 120, 320, 480, 220)

	red := rgba(annotate.Palette[0])
	for _, p := range [][2]float64{{130, 60}, {200, 110}, {340, 60}, {260, 110}, {300, 270}} {
		if !noteColorAt(t, win, st, p[0], p[1], red, "notes") {
			t.Errorf("no note color at %v in the window", p)
		}
	}
	for _, p := range [][2]float64{{130, 110}, {340, 110}, {500, 100}} {
		if noteColorAt(t, win, st, p[0], p[1], red, "notes") {
			t.Errorf("note color at %v, which is away from every outline", p)
		}
	}

	// 그릴 때마다 저장할 그림이 다시 나가며, 먼저 받은 그림은 그때의 주석만 담는다.
	calls := e.editedCalls()
	if len(calls) != 3 {
		t.Fatalf("ImageSink got %d edited images, want 3", len(calls))
	}
	for i, c := range calls {
		data, err := c.export()
		if err != nil {
			t.Fatalf("export %d: %v", i, err)
		}
		checkComposed(t, data, shot, st.shapes[:i+1], 0)
	}
}

// checkComposed는 PNG가 원본에 shapes를 그린 그림과 같은지 본다.
func checkComposed(t *testing.T, data []byte, shot *maccapture.Shot, shapes []annotate.Shape, tol int) {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != shot.Width || b.Dy() != shot.Height {
		t.Fatalf("PNG is %v, want %d×%d", b, shot.Width, shot.Height)
	}
	k := float64(shot.Width) / shot.PointWidth()
	want := annotate.Compose(shot.Pixels, false, shot.Width, shot.Height, shapes, annotate.ExportBadgeRadius(1)*k)
	bad, notes := 0, 0
	for y := 0; y < shot.Height; y++ {
		for x := 0; x < shot.Width; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			i := (y*shot.Width + x) * 4
			if absInt(int(r>>8)-int(want[i])) > tol || absInt(int(g>>8)-int(want[i+1])) > tol || absInt(int(b>>8)-int(want[i+2])) > tol {
				bad++
			}
			if !bytes.Equal(want[i:i+3], shot.Pixels[i:i+3]) {
				notes++
			}
		}
	}
	if bad != 0 {
		t.Errorf("PNG differs from the annotated source in %d pixels", bad)
	}
	if notes < 200 {
		t.Errorf("only %d pixels are annotated; the comparison would not notice missing notes", notes)
	}
}

// D2. Shift를 누르면 정사각형, 원, 45도 화살표가 되고, 그림 밖으로 끌면 그림 가장자리에서 멈춘다.
func TestGUIDrawShiftAndImageBounds(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(600, 360, 120, 120)
	id, win := e.open(shot)

	e.drag(id, win, 60, 60, 200, 120, macguitest.Shift, true)
	macguitest.Key(win.Number, macguitest.KeyO, "o", 0)
	e.drag(id, win, 300, 60, 340, 200, macguitest.Shift, true)
	macguitest.Key(win.Number, macguitest.KeyA, "a", 0)
	e.drag(id, win, 100, 300, 200, 220, macguitest.Shift, true)
	macguitest.Key(win.Number, macguitest.KeyR, "r", 0)
	e.drag(id, win, 500, 300, 900, 900, 0, true)

	st := e.state(id)
	if len(st.shapes) != 4 {
		t.Fatalf("got %d shapes, want 4: %+v", len(st.shapes), st.shapes)
	}
	checkShape(t, st, st.shapes[0], annotate.KindRect, 60, 60, 200, 200)
	checkShape(t, st, st.shapes[1], annotate.KindEllipse, 300, 60, 440, 200)
	if s := st.shapes[2]; s.Kind != annotate.KindArrow || !near(s.X1-s.X0, s.Y0-s.Y1) || s.X1 <= s.X0 {
		t.Errorf("shift-dragged arrow = %+v, want 45 degrees up and to the right", s)
	}
	checkShape(t, st, st.shapes[3], annotate.KindRect, 500, 300, 600, 360)
}

// D3. 짧은 끌기는 버리고, 그리는 중에 오른쪽 버튼, Esc, 포커스 잃음으로 취소할 수 있다.
func TestGUIDrawCancel(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)

	e.drag(id, win, 100, 100, 101, 101, 0, true)
	if st := e.state(id); len(st.shapes) != 0 || st.drawing {
		t.Errorf("a one-point drag left %+v", st)
	}

	cancels := []struct {
		name string
		do   func()
	}{
		{"right button", func() {
			macguitest.Mouse(win.Number, macguitest.RightDown, 200, 150, 1, 0)
			macguitest.Mouse(win.Number, macguitest.RightUp, 200, 150, 1, 0)
		}},
		{"escape", func() { macguitest.Key(win.Number, macguitest.KeyEscape, "\x1b", 0) }},
		{"focus lost", func() {
			macguitest.OnMain(func() { windowByID(e.mgr, id).setFocus(false) })
		}},
	}
	for _, c := range cancels {
		e.drag(id, win, 80, 60, 240, 160, 0, false)
		st := e.state(id)
		if !st.drawing || len(st.shapes) != 0 {
			t.Fatalf("%s: while dragging the window has %+v, want a shape being drawn", c.name, st)
		}
		if !noteColorAt(t, win, st, 160, 60, rgba(annotate.Palette[0]), "preview") {
			t.Errorf("%s: the shape being drawn is not visible", c.name)
		}
		c.do()
		if st = e.state(id); st.drawing || st.tool != annotate.ToolRect {
			t.Errorf("%s: %+v, want the drag cancelled and the tool kept", c.name, st)
		}
		if noteColorAt(t, win, st, 160, 60, rgba(annotate.Palette[0]), "cancelled") {
			t.Errorf("%s: the cancelled shape is still visible", c.name)
		}
		macguitest.Mouse(win.Number, macguitest.LeftDragged, 300, 200, 1, 0)
		macguitest.Mouse(win.Number, macguitest.LeftUp, 300, 200, 1, 0)
		if st = e.state(id); len(st.shapes) != 0 || st.canUndo {
			t.Errorf("%s: releasing the button after cancelling left %+v", c.name, st)
		}
	}
	if n := len(e.editedCalls()); n != 0 {
		t.Errorf("ImageSink got %d edited images without any note", n)
	}
}

// D4. 실행 취소, 다시 실행, 전체 지우기를 버튼과 키로 한다. 한글 자판에서도 같은 키로 된다.
func TestGUIUndoRedoClear(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	expect := func(step string, n int, undo, redo bool) {
		t.Helper()
		if st := e.state(id); len(st.shapes) != n || st.canUndo != undo || st.canRedo != redo {
			t.Fatalf("%s: %d notes, undo %v, redo %v; want %d, %v, %v", step, len(st.shapes), st.canUndo, st.canRedo, n, undo, redo)
		}
	}
	key := func(code int, chars string, mods macguitest.Modifier) func() {
		return func() { macguitest.Key(win.Number, code, chars, mods) }
	}
	button := func(b int) func() { return func() { clickButton(t, win, b) } }

	for _, b := range []int{btnUndo, btnRedo, btnClear} {
		clickButton(t, win, b)
	}
	expect("buttons with nothing to do", 0, false, false)
	e.drag(id, win, 40, 40, 140, 120, 0, true)
	e.drag(id, win, 180, 40, 300, 120, 0, true)
	expect("two notes", 2, true, false)

	const cmd, shift = macguitest.Command, macguitest.Shift
	for _, s := range []struct {
		name       string
		do         func()
		n          int
		undo, redo bool
	}{
		{"undo button", button(btnUndo), 1, true, true},
		{"redo button", button(btnRedo), 2, true, false},
		{"⌘Z", key(macguitest.KeyZ, "z", cmd), 1, true, true},
		{"⌘Z with a Korean layout", key(macguitest.KeyZ, "ㅋ", cmd), 0, false, true},
		{"⌘Z with nothing left", key(macguitest.KeyZ, "z", cmd), 0, false, true},
		{"⇧⌘Z", key(macguitest.KeyZ, "Z", cmd|shift), 1, true, true},
		{"⌘Y", key(macguitest.KeyY, "y", cmd), 2, true, false},
		{"⌥⌘Z is not a shortcut", key(macguitest.KeyZ, "z", cmd|macguitest.Option), 2, true, false},
		{"clear button", button(btnClear), 0, true, false},
		{"⌘Z after clearing", key(macguitest.KeyZ, "z", cmd), 2, true, true},
	} {
		s.do()
		expect(s.name, s.n, s.undo, s.redo)
	}

	// 바뀔 때마다 저장할 그림을 새로 내보낸다: 그리기 2번과 위의 바뀐 동작 8번.
	calls := e.editedCalls()
	if len(calls) != 10 {
		t.Fatalf("ImageSink got %d edited images, want 10", len(calls))
	}
	data, err := calls[8].export() // 전체 지우기 직후
	if err != nil {
		t.Fatal(err)
	}
	if bad, err := pngMismatch(data, shot, 0); err != nil || bad != 0 {
		t.Errorf("image exported after clearing: mismatch=%d err=%v, want the original", bad, err)
	}
}

// D5. 색과 두께를 고르면 다음 도형부터 쓰고, 새 창과 다음 실행도 그 값으로 시작한다.
func TestGUIColorAndStrokeArePersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CaptureAgent", "viewer_config.json")
	old := stylePath
	stylePath = func() string { return path }
	t.Cleanup(func() { stylePath = old })

	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	e.drag(id, win, 40, 40, 140, 120, 0, true)
	clickButton(t, win, btnColorBase+3)
	clickButton(t, win, btnStrokeBase+2)
	e.drag(id, win, 180, 40, 300, 120, 0, true)
	st := e.state(id)
	if st.color != 3 || st.stroke != 2 || len(st.shapes) != 2 {
		t.Fatalf("after choosing: %+v", st)
	}
	checkShape(t, st, st.shapes[1], annotate.KindRect, 180, 40, 300, 120)
	if st.shapes[0].Color != annotate.Palette[0] {
		t.Errorf("choosing a color changed an earlier note: %+v", st.shapes[0])
	}
	if !noteColorAt(t, win, st, 240, 40, rgba(annotate.Palette[3]), "sky-blue") {
		t.Error("the second note is not drawn in the chosen color")
	}

	id2, _ := e.open(e.shot(300, 200, 640, 300))
	if st := e.state(id2); st.color != 3 || st.stroke != 2 || st.tool != annotate.ToolRect {
		t.Errorf("the next window starts with %+v, want color 3 and stroke 2", st)
	}
	if c, s := annotate.OpenStyle(path).Get(); c != 3 || s != 2 {
		t.Errorf("saved style = %d, %d, want 3, 2", c, s)
	}
}

// D6. 복사한 그림에는 주석이 들어가고, 그리는 중인 도형은 들어가지 않는다.
func TestGUICopyIncludesNotes(t *testing.T) {
	macguitest.ClearPasteboard()
	t.Cleanup(macguitest.ClearPasteboard)
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	e.drag(id, win, 60, 60, 240, 160, 0, true)
	macguitest.Key(win.Number, macguitest.KeyC, "c", macguitest.Command)
	data := macguitest.PasteboardPNG()
	if data == nil {
		t.Fatal("⌘C put no PNG on the clipboard")
	}
	checkComposed(t, data, shot, e.state(id).shapes, 2)

	macguitest.ClearPasteboard()
	e.drag(id, win, 260, 60, 380, 160, 0, false)
	macguitest.Key(win.Number, macguitest.KeyC, "c", macguitest.Command)
	if data = macguitest.PasteboardPNG(); data == nil {
		t.Fatal("⌘C while drawing put no PNG on the clipboard")
	}
	checkComposed(t, data, shot, e.state(id).shapes, 2)
}

// D7. 도구 단축키와 버튼은 도구를 켜고, 같은 도구를 다시 고르면 끈다. 도구를 끄면 끌어도 그리지 않는다.
func TestGUIToolShortcuts(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	key := func(code int, chars string, mods macguitest.Modifier) func() {
		return func() { macguitest.Key(win.Number, code, chars, mods) }
	}
	const none, box, oval, arrow = annotate.ToolNone, annotate.ToolRect, annotate.ToolEllipse, annotate.ToolArrow
	for _, s := range []struct {
		name string
		do   func()
		want annotate.Tool
	}{
		{"R turns the active rectangle off", key(macguitest.KeyR, "r", 0), none},
		{"1", key(macguitest.Key1, "1", 0), box},
		{"O", key(macguitest.KeyO, "o", 0), oval},
		{"2 turns the ellipse off", key(macguitest.Key2, "2", 0), none},
		{"E", key(macguitest.KeyE, "e", 0), oval},
		{"A", key(macguitest.KeyA, "a", 0), arrow},
		{"3 turns the arrow off", key(macguitest.Key3, "3", 0), none},
		{"R with a Korean layout", key(macguitest.KeyR, "ㄱ", 0), box},
		{"Shift+A", key(macguitest.KeyA, "A", macguitest.Shift), arrow},
		{"⌘A is not a tool shortcut", key(macguitest.KeyA, "a", macguitest.Command), arrow},
		{"⌥R is not a tool shortcut", key(macguitest.KeyR, "r", macguitest.Option), arrow},
		{"Esc", key(macguitest.KeyEscape, "\x1b", 0), none},
		{"Esc again", key(macguitest.KeyEscape, "\x1b", 0), none},
		{"ellipse button", func() { clickButton(t, win, btnEllipse) }, oval},
		{"ellipse button again", func() { clickButton(t, win, btnEllipse) }, none},
	} {
		s.do()
		if got := e.state(id).tool; got != s.want {
			t.Fatalf("%s: tool = %d, want %d", s.name, got, s.want)
		}
	}
	e.drag(id, win, 60, 60, 240, 160, 0, true)
	if st := e.state(id); len(st.shapes) != 0 || st.canUndo {
		t.Errorf("dragging without a tool left %+v", st)
	}
}

// D8. 커서는 도구가 켜져 있을 때만 그림 위에서 십자가 되고, 가장자리에서는 크기 조절 커서다.
func TestGUIDrawCursor(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(400, 240, 120, 160)
	id, win := e.open(shot)
	at := func(x, y float64) (kind int) {
		macguitest.OnMain(func() {
			w := windowByID(e.mgr, id)
			kind = w.cursorAt(x, y, w.frame())
		})
		return
	}
	w, h := win.Frame.W, win.Frame.H
	for _, p := range []struct {
		name string
		x, y float64
		want int
	}{
		{"image", w / 2, h / 2, cursorDraw},
		{"caption", 30, 15, edgeNone},
		{"toolbar", w / 2, captionHeight + 10, edgeNone},
		{"right edge", w - 2, h / 2, edgeRight},
		{"outside on the right", w + 40, h / 2, edgeNone},
		{"outside above", w / 2, -5, edgeNone},
	} {
		if got := at(p.x, p.y); got != p.want {
			t.Errorf("cursor over the %s = %d, want %d", p.name, got, p.want)
		}
	}
	var cross uintptr
	macguitest.OnMain(func() { cross = maccapture.CrossCursor() })
	if cross == 0 {
		t.Error("the green cross cursor was not created")
	}

	// 그리는 동안에는 창 밖으로 나가도 십자이고, 창 밖에서 놓으면 화살표로 돌아온다. 놓기 전에 취소해도 같다.
	cursor := func() (c uintptr) {
		macguitest.OnMain(func() { c = gtCursor() })
		return
	}
	for _, cancel := range []bool{false, true} {
		e.drag(id, win, 100, 100, w+60, 120, 0, false)
		macguitest.OnMain(func() { windowByID(e.mgr, id).mouseExited() })
		if got := cursor(); got != cross {
			t.Errorf("cancel %v: the cursor changed while drawing outside the window", cancel)
		}
		if cancel {
			macguitest.Mouse(win.Number, macguitest.RightDown, w+60, 180, 1, 0)
		}
		macguitest.Mouse(win.Number, macguitest.LeftUp, w+60, 180, 1, 0)
		if got := cursor(); got == cross {
			t.Errorf("cancel %v: the cross cursor stayed after the button went up outside the window", cancel)
		}
	}

	macguitest.Key(win.Number, macguitest.KeyEscape, "\x1b", 0)
	if got := at(w/2, h/2); got != edgeNone {
		t.Errorf("cursor over the image without a tool = %d, want the arrow", got)
	}
}

// D9. 배율 2에서 찍은 그림과 늘려 보이는 그림에서도 끈 자리에 그려지고, 창 크기를 바꿔도 그림의 같은 자리에 남는다.
func TestGUIDrawScaledImages(t *testing.T) {
	for _, c := range []struct {
		name  string
		w, h  int
		scale float64
	}{{"retina", 640, 400, 2}, {"upscaled", 120, 80, 1}} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			shot := e.shot(c.w, c.h, 200, 160)
			shot.Scale *= c.scale
			id, win := e.open(shot)
			e.drag(id, win, 60, 40, 180, 120, 0, true)
			st := e.state(id)
			if len(st.shapes) != 1 || !near(st.shotScale, shot.Scale) {
				t.Fatalf("after one drag: %+v", st)
			}
			checkShape(t, st, st.shapes[0], annotate.KindRect, 60, 40, 180, 120)
			red := rgba(annotate.Palette[0])
			if !noteColorAt(t, win, st, 120, 40, red, "drawn") {
				t.Error("the note is not drawn where the mouse went")
			}

			grow := edgeCase{"grow", edgeBottomRight, func(w, h float64) (float64, float64) { return w - 2, h - 2 }, 120, 70}
			if started, _ := dragEdge(e, id, grow); started != edgeBottomRight {
				t.Fatalf("sizing did not start (%d)", started)
			}
			after, win := e.state(id), liveWindow(t, win.Number)
			k := after.image.width() / st.image.width()
			if k < 1.1 {
				t.Fatalf("the image grew only %v times", k)
			}
			if after.shapes[0] != st.shapes[0] {
				t.Errorf("resizing changed the note: %+v -> %+v", st.shapes[0], after.shapes[0])
			}
			if !noteColorAt(t, win, after, 120*k, 40*k, red, "resized") {
				t.Error("the note did not follow the image when the window grew")
			}
		})
	}
}

// menuWindow는 떠 있는 ⋮ 메뉴 창을 돌려준다.
func menuWindow(t *testing.T) macguitest.Window {
	t.Helper()
	menus := macguitest.VisibleWindows(menuClass)
	if len(menus) != 1 {
		t.Fatalf("%d style menus are visible, want 1", len(menus))
	}
	return menus[0]
}

// D10. 좁은 창의 ⋮ 메뉴에서 도구, 색, 두께를 연달아 고른다. 메뉴는 여러 방법으로 닫힌다.
func TestGUIStyleMenu(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(150, 260, 300, 160)
	id, win := e.open(shot)
	lay := computeStyleMenuLayout(true)
	pick := func(btn int) {
		t.Helper()
		menu := menuWindow(t)
		for _, it := range lay.items {
			if it.id == btn {
				if !macguitest.Click(menu.Number, menuWidth/2, (it.r.Top+it.r.Bottom)/2, 1) {
					t.Fatalf("click on menu item %d failed", btn)
				}
				return
			}
		}
		t.Fatalf("the menu has no item %d", btn)
	}

	clickButton(t, win, btnPin) // 고정한 창에서도 메뉴가 위에 떠야 한다
	clickButton(t, win, btnStyleMenu)
	menu, st := menuWindow(t), e.state(id)
	if !st.menuOpen || !sameRect(quartzFrame(menu), st.menuFrame) || !near(menu.Frame.H, lay.height) {
		t.Fatalf("menu frame = %v, state %+v, want height %v", quartzFrame(menu), st, lay.height)
	}
	if menu.Level != macguitest.LevelFloating || menu.Key {
		t.Errorf("menu level = %d key = %v, want the pinned level and no key status", menu.Level, menu.Key)
	}
	pick(btnArrow)
	pick(btnColorBase + 2)
	pick(btnStrokeBase + 2)
	st = e.state(id)
	if st.tool != annotate.ToolArrow || st.color != 2 || st.stroke != 2 || !st.menuOpen {
		t.Errorf("after picking three items: %+v, want arrow, color 2, stroke 2 and the menu still open", st)
	}
	snap := mustSnapshot(t, menuWindow(t).Number)
	macguitest.SavePNG(t, "menu", snap)
	b := float64(snap.Bounds().Dx()) / menuWidth
	for _, it := range lay.items {
		blue := countColor(snap, 0, int(it.r.Top*b), snap.Bounds().Dx(), int(it.r.Bottom*b), colorActivePill, 3)
		if selected := it.id == btnArrow || it.id == btnStrokeBase+2; (blue > 60) != selected {
			t.Errorf("menu item %d has %d pixels of the selected pill", it.id, blue)
		}
	}
	macguitest.SavePNG(t, "owner", mustSnapshot(t, win.Number))

	// 항목에 마우스를 올리면 메뉴 오른쪽에 설명이 뜬다.
	macguitest.OnMain(func() { windowByID(e.mgr, id).setMenuHover(lay.items[0]) })
	tips := 0
	for _, w := range macguitest.Windows() {
		if w.Visible && w.Level == tooltipLevel {
			tips++
			if q := quartzFrame(w); q.Left < st.menuFrame.Right {
				t.Errorf("tooltip at %v covers the menu %v", q, st.menuFrame)
			}
		}
	}
	if tips != 1 {
		t.Errorf("%d tooltips are visible over a menu item, want 1", tips)
	}
	// ⋮ 버튼에서 메뉴로 내려온 뒤 캡처 창에 늦게 온 이동·나감과 툴팁 타이머가 항목의 설명을 치우지 않는다.
	x, y := buttonCenter(t, win.Frame.W, btnStyleMenu)
	for _, c := range []struct {
		name string
		late func(w *window)
	}{
		{"move", func(w *window) {
			fr := w.frame()
			w.mouseMoved(w.menuRect.Left-fr.Left+10, w.menuRect.Top-fr.Top+10)
		}},
		{"exit", (*window).mouseExited},
	} {
		macguitest.OnMain(func() {
			w := windowByID(e.mgr, id)
			w.setMenuHover(buttonItem{})
			w.mouseMoved(x, y)
			w.setMenuHover(lay.items[0])
			c.late(w)
		})
		macguitest.Settle(500 * time.Millisecond)
		tips = 0
		for _, w := range macguitest.Windows() {
			if w.Visible && w.Level == tooltipLevel {
				tips++
			}
		}
		if tips != 1 {
			t.Errorf("%d tooltips are visible after a late %s from the capture window, want 1", tips, c.name)
		}
	}

	closers := []struct {
		name string
		do   func()
	}{
		{"escape", func() { macguitest.Key(win.Number, macguitest.KeyEscape, "\x1b", 0) }},
		{"the ⋮ button", func() { clickButton(t, win, btnStyleMenu) }},
		{"pressing the image", func() { e.drag(id, win, 40, 60, 41, 61, 0, true) }},
		{"losing focus", func() { macguitest.OnMain(func() { windowByID(e.mgr, id).setFocus(false) }) }},
		{"resizing", func() {
			macguitest.OnMain(func() {
				w := windowByID(e.mgr, id)
				fr := w.frame()
				fr.Right += 20
				w.setFrame(fr)
			})
		}},
	}
	for _, c := range closers {
		if !e.state(id).menuOpen {
			clickButton(t, liveWindow(t, win.Number), btnStyleMenu)
		}
		menuWindow(t)
		c.do()
		if n := len(macguitest.VisibleWindows(menuClass)); n != 0 || e.state(id).menuOpen {
			t.Fatalf("%s: %d menus are still visible", c.name, n)
		}
		if got := e.state(id).tool; got != annotate.ToolArrow {
			t.Errorf("%s: tool = %d, want the arrow kept", c.name, got)
		}
	}
	for _, w := range macguitest.Windows() {
		if w.Visible && w.Level == tooltipLevel {
			t.Error("a tooltip stayed on screen after the menu closed")
		}
	}

	clickButton(t, liveWindow(t, win.Number), btnStyleMenu)
	menuWindow(t)
	macguitest.Key(win.Number, macguitest.KeyW, "w", macguitest.Command)
	waitPanels(t, 0)
	if n := len(macguitest.VisibleWindows(menuClass)); n != 0 {
		t.Errorf("%d menus stayed on screen after the window closed", n)
	}
}

// D11. 큰 창을 배율 2인 화면에 그릴 때의 시간을 남긴다. 끌기가 끊겨 보일 만큼 느리면 실패한다.
func TestGUIDrawTimeOnLargeWindow(t *testing.T) {
	e := newEnv(t)
	shot := e.shot(1600, 900, 60, 40)
	id, win := e.open(shot)
	for i, tool := range []int{btnRect, btnEllipse, btnArrow, btnEllipse, btnArrow, btnArrow} {
		if i > 0 { // 새 창은 사각형 도구로 시작한다
			clickButton(t, win, tool)
			if e.state(id).tool == annotate.ToolNone {
				clickButton(t, win, tool)
			}
		}
		e.drag(id, win, 40+float64(i)*60, 40, 1000+float64(i)*80, 780, 0, true)
	}
	e.drag(id, win, 20, 800, 1500, 30, 0, false)
	st := e.state(id)
	const backing = 2
	var took time.Duration
	macguitest.OnMain(func() {
		w := windowByID(e.mgr, id)
		ov := overlayFor(w.imageRect(w.frame()), backing)
		buf := make([]byte, ov.w*ov.h*4)
		start := time.Now()
		const rounds = 10
		for i := 0; i < rounds; i++ {
			clear(buf)
			w.renderNotes(buf, ov, w.displayScale(), backing)
		}
		took = time.Since(start) / rounds
	})
	t.Logf("drawing %d notes over a %.0f×%.0f image takes %v", len(st.shapes)+1, math.Round(st.image.width()), math.Round(st.image.height()), took)
	if took > 50*time.Millisecond {
		t.Errorf("drawing the notes takes %v, want at most 50ms", took)
	}
}
