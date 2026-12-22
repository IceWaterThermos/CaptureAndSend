package annotate

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"math/rand"
	"reflect"
	"testing"
)

func TestDraggedNormalizesAndConstrains(t *testing.T) {
	col := Palette[0]
	// 오른쪽 아래에서 왼쪽 위로 끌어도 X0<=X1, Y0<=Y1이어야 한다.
	s := Dragged(KindRect, 150, 120, 40, 20, false, 300, 200, col, 4)
	if s.X0 != 40 || s.Y0 != 20 || s.X1 != 150 || s.Y1 != 120 {
		t.Fatalf("unexpected normalized rect: %+v", s)
	}

	// Shift를 누르면 가로와 세로가 같고 그림 밖으로 나가지 않는다.
	c := Dragged(KindEllipse, 100, 100, 250, 140, true, 300, 180, col, 4)
	if w, h := c.X1-c.X0, c.Y1-c.Y0; math.Abs(w-h) > 1e-6 {
		t.Fatalf("expected a circle under Shift, got %.2fx%.2f", w, h)
	}
	if c.Y1 > 180 || c.X1 > 300 {
		t.Fatalf("constrained shape exceeded image bounds: %+v", c)
	}

	// 화살표는 끈 방향을 지킨다.
	arr := Dragged(KindArrow, 180, 140, 40, 30, false, 300, 200, col, 4)
	if arr.X0 != 180 || arr.Y0 != 140 || arr.X1 != 40 || arr.Y1 != 30 {
		t.Fatalf("arrow must keep the tail-to-tip direction, got %+v", arr)
	}

	// Shift를 누르면 화살표가 45도 단위로 맞춰진다.
	snapped := Dragged(KindArrow, 100, 100, 200, 110, true, 300, 200, col, 4)
	if math.Abs(snapped.Y1-snapped.Y0) > 1e-6 {
		t.Fatalf("expected a horizontal arrow, got dy=%.4f", snapped.Y1-snapped.Y0)
	}
	// 맞춘 화살촉도 그림 안에 남는다.
	edge := Dragged(KindArrow, 290, 190, 400, 330, true, 300, 200, col, 4)
	if edge.X1 > 300 || edge.Y1 > 200 || math.Abs((edge.X1-290)-(edge.Y1-190)) > 1e-6 {
		t.Fatalf("snapped arrow must stay inside the image on the 45-degree line: %+v", edge)
	}
}

func TestToolKind(t *testing.T) {
	for tool, want := range map[Tool]Kind{ToolRect: KindRect, ToolEllipse: KindEllipse, ToolArrow: KindArrow} {
		if k, ok := tool.Kind(); !ok || k != want {
			t.Errorf("tool %d: got (%v, %v), want %v", tool, k, ok, want)
		}
	}
	if _, ok := ToolNone.Kind(); ok {
		t.Error("ToolNone must not draw a shape")
	}
}

func TestImagePointMapsAndClamps(t *testing.T) {
	// 300×200 그림을 (10, 60)에 두 배로 보여 준다.
	for _, c := range []struct{ x, y, wantX, wantY float64 }{
		{10, 60, 0, 0},
		{310, 260, 150, 100},
		{610, 460, 300, 200},
		{0, 0, 0, 0},
		{2000, 2000, 300, 200},
	} {
		if x, y := ImagePoint(c.x, c.y, 10, 60, 600, 400, 300, 200); x != c.wantX || y != c.wantY {
			t.Errorf("(%v, %v) -> (%v, %v), want (%v, %v)", c.x, c.y, x, y, c.wantX, c.wantY)
		}
	}
	if x, y := ImagePoint(5, 5, 0, 0, 0, 10, 300, 200); x != 0 || y != 0 {
		t.Errorf("empty destination must map to the origin, got (%v, %v)", x, y)
	}
}

// grayCanvas는 한 가지 회색으로 채운 불투명한 버퍼를 만든다.
func grayCanvas(w, h int, gray byte, bgr bool) Canvas {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0], pix[i+1], pix[i+2], pix[i+3] = gray, gray, gray, 255
	}
	return Canvas{Pix: pix, W: w, H: h, BGR: bgr}
}

// at은 픽셀을 R, G, B, A 순서로 돌려준다.
func (cv Canvas) at(x, y int) color.NRGBA {
	i := (y*cv.W + x) * 4
	c := color.NRGBA{R: cv.Pix[i], G: cv.Pix[i+1], B: cv.Pix[i+2], A: cv.Pix[i+3]}
	if cv.BGR {
		c.R, c.B = c.B, c.R
	}
	return c
}

func TestShapesPaintOnlyTheirOutline(t *testing.T) {
	gray := color.NRGBA{R: 20, G: 20, B: 20, A: 255}
	for _, bgr := range []bool{false, true} {
		cv := grayCanvas(200, 160, 20, bgr)
		clip := image.Rect(10, 10, 190, 150)
		cv.RectOutline(clip, 20, 20, 90, 80, 4, Palette[0])
		cv.EllipseOutline(clip, 100, 30, 180, 130, 4, Palette[3])
		cv.Arrow(clip, 25, 135, 85, 105, 4, Palette[1])

		for _, c := range []struct {
			name string
			x, y int
			want color.NRGBA
		}{
			{"arrow shaft", 55, 120, Palette[1]},
			{"rect interior", 55, 50, gray},
			{"rect top edge", 55, 20, Palette[0]},
			{"ellipse interior", 140, 80, gray},
			{"ellipse right edge", 180, 80, Palette[3]},
			{"outside every shape", 95, 145, gray},
		} {
			if got := cv.at(c.x, c.y); got != c.want {
				t.Errorf("bgr=%v %s at (%d, %d) = %v, want %v", bgr, c.name, c.x, c.y, got, c.want)
			}
		}
		for i := 3; i < len(cv.Pix); i += 4 {
			if cv.Pix[i] != 255 {
				t.Fatalf("bgr=%v: alpha at byte %d = %d, want 255", bgr, i, cv.Pix[i])
			}
		}
	}
}

// 큰 화살표와 타원은 닿지 않는 픽셀을 건너뛰고 그린다. 건너뛴 픽셀 가운데 칠해야 할 것이 없어야 한다.
func TestSkippedPixelsWouldStayBlank(t *testing.T) {
	const w, h = 220, 180
	rnd := rand.New(rand.NewSource(7))
	blank := 0
	for i := 0; i < 300; i++ {
		x0, y0 := rnd.Float64()*w, rnd.Float64()*h
		x1, y1 := rnd.Float64()*w, rnd.Float64()*h
		switch i % 10 {
		case 0:
			y1 = y0 // 수평
		case 1:
			x1 = x0 // 수직
		}
		stroke := 1.25 + rnd.Float64()*14
		clip := image.Rect(0, 0, w, h)

		cv := Canvas{Pix: make([]byte, w*h*4), W: w, H: h, Layer: true}
		cv.EllipseOutline(clip, x0, y0, x1, y1, stroke, Palette[0])
		cx, cy, rx, ry := (x0+x1)/2, (y0+y1)/2, math.Abs(x1-x0)/2, math.Abs(y1-y0)/2
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if cv.Pix[(y*w+x)*4+3] != 0 {
					continue
				}
				blank++
				// 덮인 비율이 알파 1에 못 미치는 픽셀은 칠해도 투명하다.
				if d := distToEllipsePerimeter(float64(x)+0.5-cx, float64(y)+0.5-cy, rx, ry) - stroke/2; d < 0.49 {
					t.Fatalf("ellipse %d (%.2f, %.2f)-(%.2f, %.2f) stroke %.2f left pixel (%d, %d) blank at distance %.3f", i, x0, y0, x1, y1, stroke, x, y, d)
				}
			}
		}

		length := math.Hypot(x1-x0, y1-y0)
		if length < 1 {
			continue
		}
		cv = Canvas{Pix: make([]byte, w*h*4), W: w, H: h, Layer: true}
		cv.Arrow(clip, x0, y0, x1, y1, stroke, Palette[0])
		ux, uy := (x1-x0)/length, (y1-y0)/length
		head := clampFloat(stroke*3.8, 10, length*0.6)
		bx, by, half := x1-ux*head, y1-uy*head, head*0.52
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if cv.Pix[(y*w+x)*4+3] != 0 {
					continue
				}
				px, py := float64(x)+0.5, float64(y)+0.5
				d := math.Min(distSegment(px, py, x0, y0, x1-ux*head*0.72, y1-uy*head*0.72)-stroke/2,
					sdTriangle(px, py, x1, y1, bx-uy*half, by+ux*half, bx+uy*half, by-ux*half))
				if d < 0.49 {
					t.Fatalf("arrow %d (%.2f, %.2f)-(%.2f, %.2f) stroke %.2f left pixel (%d, %d) blank at distance %.3f", i, x0, y0, x1, y1, stroke, x, y, d)
				}
			}
		}
	}
	if blank == 0 {
		t.Fatal("no blank pixels were checked")
	}
}

func TestShapesStayInsideClip(t *testing.T) {
	cv := grayCanvas(120, 100, 20, false)
	clip := image.Rect(30, 20, 90, 70)
	Render(cv, clip, 60, 50, []Shape{
		{Kind: KindRect, X0: 0, Y0: 0, X1: 60, Y1: 50, Color: Palette[0], Stroke: 6.5},
		{Kind: KindEllipse, X0: 0, Y0: 0, X1: 60, Y1: 50, Color: Palette[1], Stroke: 6.5},
		{Kind: KindArrow, X0: 0, Y0: 0, X1: 60, Y1: 50, Color: Palette[2], Stroke: 6.5},
	}, Options{})
	for y := 0; y < cv.H; y++ {
		for x := 0; x < cv.W; x++ {
			if !image.Pt(x, y).In(clip) && cv.at(x, y).R != 20 {
				t.Fatalf("pixel (%d, %d) outside the image was painted", x, y)
			}
		}
	}
}

// 투명한 층에 그려 바탕에 겹친 결과는 바탕에 바로 그린 결과와 같아야 한다.
func TestLayerMatchesDirectDrawing(t *testing.T) {
	shapes := []Shape{
		{Kind: KindRect, X0: 12, Y0: 14, X1: 120, Y1: 80, Color: Palette[0], Stroke: 4},
		{Kind: KindEllipse, X0: 60, Y0: 30, X1: 180, Y1: 120, Color: Palette[4], Stroke: 6.5},
		{Kind: KindArrow, X0: 20, Y0: 130, X1: 150, Y1: 20, Color: Palette[3], Stroke: 2},
	}
	const w, h, gray = 300, 210, 90
	dst := image.Rect(0, 0, w, h)
	direct := grayCanvas(w, h, gray, false)
	Render(direct, dst, 200, 140, shapes, Options{})
	layer := Canvas{Pix: make([]byte, w*h*4), W: w, H: h, Layer: true}
	Render(layer, dst, 200, 140, shapes, Options{})

	painted := 0
	for i := 0; i < len(layer.Pix); i += 4 {
		a := int(layer.Pix[i+3])
		if a > 0 {
			painted++
		}
		for c := 0; c < 3; c++ {
			if int(layer.Pix[i+c]) > a {
				t.Fatalf("byte %d: channel %d exceeds alpha %d in a premultiplied layer", i+c, layer.Pix[i+c], a)
			}
			got := float64(layer.Pix[i+c]) + gray*float64(255-a)/255
			if math.Abs(got-float64(direct.Pix[i+c])) > 2.5 {
				t.Fatalf("byte %d: layered %.1f, direct %d", i+c, got, direct.Pix[i+c])
			}
		}
	}
	if painted < 1000 {
		t.Fatalf("only %d layer pixels are painted", painted)
	}
}

func TestExportBadgeRadiusMatchesScreen(t *testing.T) {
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
		if got := ExportBadgeRadius(c.scale); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("ExportBadgeRadius(%v) = %v, want %v", c.scale, got, c.want)
		}
	}
	for _, s := range []float64{0.1, 0.3, 0.5, 0.8, 1, 1.5, 2, 3, 5} {
		if math.Abs(ExportBadgeRadius(s)*s-ScreenBadgeRadius(s)) > 1e-9 {
			t.Errorf("scale %v: export radius * scale must equal the on-screen radius", s)
		}
	}
}

func TestComposeBadgeFollowsDisplayScale(t *testing.T) {
	const w, h = 320, 220
	pix := grayCanvas(w, h, 0x20, false).Pix
	orig := bytes.Clone(pix)
	shapes := []Shape{{Kind: KindRect, X0: 100, Y0: 80, X1: 220, Y1: 160, Color: Palette[0], Stroke: 4}}

	changed := func(scale float64) int {
		out := Compose(pix, false, w, h, shapes, ExportBadgeRadius(scale))
		n := 0
		for i := 0; i < len(out); i += 4 {
			if !bytes.Equal(out[i:i+3], pix[i:i+3]) {
				n++
			}
		}
		return n
	}
	small, normal, large := changed(2), changed(1), changed(0.5)
	if !(small < normal && normal < large) {
		t.Fatalf("badge area must grow as the on-screen scale shrinks: scale2=%d scale1=%d scale0.5=%d", small, normal, large)
	}
	// 도형 자체(테두리)는 배율과 무관하게 같아야 한다.
	a := Compose(pix, false, w, h, shapes, ExportBadgeRadius(2))
	b := Compose(pix, false, w, h, shapes, ExportBadgeRadius(0.5))
	probe := (160*w + 160) * 4 // 아래쪽 가로 변 가운데
	if !bytes.Equal(a[probe:probe+4], b[probe:probe+4]) || bytes.Equal(a[probe:probe+4], pix[probe:probe+4]) {
		t.Fatal("stroke pixels must be painted and must not depend on the display scale")
	}
	if !bytes.Equal(pix, orig) {
		t.Fatal("Compose must not change the source pixels")
	}
	if out := Compose(pix, false, w, h, nil, 9.5); !bytes.Equal(out, pix) || &out[0] == &pix[0] {
		t.Fatal("Compose without shapes must return an equal copy")
	}
}

// 그리는 중인 도형은 화면에서 18픽셀(배율이 2인 화면에서는 36픽셀)을 넘게 끌었을 때부터 번호를 보인다.
func TestPreviewBadgeAppearsAfterShortDrag(t *testing.T) {
	badge := func(length, pixelScale float64) bool {
		cv := grayCanvas(200, 100, 20, false)
		s := Shape{Kind: KindArrow, X0: 100, Y0: 50, X1: 100 + length, Y1: 50, Color: Palette[0], Stroke: 2}
		Render(cv, image.Rect(0, 0, 200, 100), 200, 100, nil, Options{Preview: &s, PixelScale: pixelScale})
		return cv.at(93, 50) != (color.NRGBA{R: 20, G: 20, B: 20, A: 255}) // 꼬리 왼쪽, 배지 안
	}
	for _, c := range []struct {
		length, scale float64
		want          bool
	}{{17, 0, false}, {19, 0, true}, {19, 2, false}, {37, 2, true}} {
		if got := badge(c.length, c.scale); got != c.want {
			t.Errorf("length %v at pixel scale %v: badge=%v, want %v", c.length, c.scale, got, c.want)
		}
	}
}

func TestHistoryUndoRedoClear(t *testing.T) {
	shape := func(i int) Shape { return Shape{Kind: KindRect, X1: float64(i), Y1: 5, Stroke: 4} }
	var h History
	expect := func(step string, undo, redo bool, want ...int) {
		t.Helper()
		got := make([]int, 0, h.Len())
		for _, s := range h.Shapes() {
			got = append(got, int(s.X1))
		}
		if !reflect.DeepEqual(got, append([]int{}, want...)) || h.CanUndo() != undo || h.CanRedo() != redo {
			t.Fatalf("%s: shapes=%v undo=%v redo=%v, want %v %v %v", step, got, h.CanUndo(), h.CanRedo(), want, undo, redo)
		}
	}
	if h.Undo() || h.Redo() || h.Clear() {
		t.Fatal("an empty history has nothing to undo, redo or clear")
	}
	for i := 1; i <= 3; i++ {
		h.Add(shape(i))
	}
	expect("add", true, false, 1, 2, 3)
	frozen := h.Snapshot()
	h.Clear()
	expect("clear", true, false)
	h.Undo()
	expect("undo clear", true, true, 1, 2, 3)
	h.Undo()
	expect("undo add", true, true, 1, 2)
	h.Redo()
	h.Redo()
	expect("redo add and clear", true, false)
	h.Undo()
	h.Undo()
	h.Add(shape(9))
	expect("add after undo drops redo", true, false, 1, 2, 9)
	for h.Undo() {
	}
	expect("undo everything", false, true)
	for h.Redo() {
	}
	expect("redo everything", true, false, 1, 2, 9)
	if len(frozen) != 3 || frozen[2].X1 != 3 {
		t.Fatalf("a snapshot must not follow later changes: %+v", frozen)
	}
}
