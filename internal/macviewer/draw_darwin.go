package macviewer

import (
	"image"
	"log"
	"math"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
)

// 이 파일은 캡처 창의 그리기 도구를 다룬다. 주석의 좌표와 선 두께는 원본 그림의 픽셀 단위로 기억하므로 창 크기가
// 바뀌어도 그림의 같은 자리에 남는다. 메서드는 메인 스레드에서 부른다.

// imageRect는 창 안에서 그림이 놓인 사각형이다.
func (w *window) imageRect(fr rect) rect {
	r, _ := imageRectIn(fr.width(), fr.height(), w.ptW, w.ptH)
	return r
}

// displayScale은 그림이 원래 크기의 몇 배로 보이는지 돌려준다.
func (w *window) displayScale() float64 {
	if r := w.imageRect(w.frame()); r.width() > 0 && w.ptW > 0 {
		return r.width() / w.ptW
	}
	return 1
}

// beginDrawing은 도구가 켜져 있고 점 (x, y)가 그림 안이면 도형을 그리기 시작한다.
func (w *window) beginDrawing(x, y float64, fr rect, constrain bool) bool {
	r := w.imageRect(fr)
	if w.activeTool == annotate.ToolNone || !r.contains(x, y) {
		return false
	}
	w.drawing = true
	w.dragStartX, w.dragStartY = w.imagePoint(x, y, r)
	w.moveDrawing(x, y, constrain)
	return true
}

// moveDrawing은 그리는 중인 도형의 끝을 창 안의 점 (x, y)로 옮긴다.
func (w *window) moveDrawing(x, y float64, constrain bool) {
	w.dragCurX, w.dragCurY = w.imagePoint(x, y, w.imageRect(w.frame()))
	w.dragConstrain = constrain
	w.invalidate()
}

// finishDrawing은 도형을 남긴다. 끈 거리가 너무 짧으면 실수로 누른 것으로 보고 버린다.
func (w *window) finishDrawing() {
	s := w.previewShape()
	w.drawing = false
	w.invalidate()
	if s != nil && s.Diagonal() >= annotate.MinDrag*w.shotScale {
		w.notes.Add(*s)
		w.notesChanged()
	}
}

// cancelDrawing은 그리는 중인 도형을 버린다. 그리는 중이 아니면 아무 일도 하지 않는다.
func (w *window) cancelDrawing() {
	if w.drawing {
		w.drawing = false
		w.invalidate()
	}
}

// imagePoint는 창 안의 점을 원본 그림의 픽셀 좌표로 바꾼다.
func (w *window) imagePoint(x, y float64, r rect) (float64, float64) {
	return annotate.ImagePoint(x, y, r.Left, r.Top, r.width(), r.height(), w.pixW, w.pixH)
}

// previewShape는 그리는 중인 도형이다. 그리는 중이 아니면 nil이다.
func (w *window) previewShape() *annotate.Shape {
	kind, ok := w.activeTool.Kind()
	if !w.drawing || !ok {
		return nil
	}
	s := annotate.Dragged(kind, w.dragStartX, w.dragStartY, w.dragCurX, w.dragCurY, w.dragConstrain, w.pixW, w.pixH,
		annotate.Palette[w.colorIdx], annotate.StrokeWidths[w.strokeIdx]*w.shotScale)
	return &s
}

// setTool은 도구를 고른다. 이미 고른 도구를 다시 고르면 끈다.
func (w *window) setTool(tool annotate.Tool) {
	if tool == w.activeTool {
		tool = annotate.ToolNone
	}
	w.cancelDrawing()
	w.activeTool = tool
	w.invalidate()
}

// setStyle은 색과 두께를 고르고, 다음에 여는 창도 이 값으로 시작하게 저장한다. 바꾸지 않을 값에는 -1을 넘긴다.
func (w *window) setStyle(colorIdx, strokeIdx int) {
	if colorIdx >= 0 {
		w.colorIdx = colorIdx
	}
	if strokeIdx >= 0 {
		w.strokeIdx = strokeIdx
	}
	if w.mgr != nil {
		if err := w.mgr.style.Set(colorIdx, strokeIdx); err != nil {
			log.Printf("[macviewer] %v", err)
		}
	}
	w.invalidate()
}

func (w *window) undo() {
	if w.notes.Undo() {
		w.notesChanged()
	}
}

func (w *window) redo() {
	if w.notes.Redo() {
		w.notesChanged()
	}
}

func (w *window) clearNotes() {
	if w.notes.Clear() {
		w.notesChanged()
	}
}

// notesChanged는 주석이 바뀐 뒤 창을 다시 그리고, 저장한 그림도 다시 쓰게 한다.
func (w *window) notesChanged() {
	w.invalidate()
	if w.mgr != nil {
		w.mgr.notifyImage(w, true)
	}
}

// exporter는 지금 그림(주석 포함)을 PNG로 인코딩하는 함수를 돌려준다. 돌려준 함수는 나중에 주석이 바뀌거나 창이
// 닫혀도 지금 그림을 내보내며, 어느 고루틴에서든 부를 수 있다.
func (w *window) exporter() func() ([]byte, error) {
	pixels, pixW, pixH := w.pixels, w.pixW, w.pixH
	shapes, badgeRadius := w.notes.Snapshot(), w.exportBadgeRadius()
	return func() ([]byte, error) {
		return encodePNG(composeNotes(pixels, pixW, pixH, shapes, badgeRadius), pixW, pixH)
	}
}

// exportBadgeRadius는 내보내는 그림에 쓸 번호 배지의 반지름(원본 픽셀)이다. 창에서 보던 비율과 같다.
func (w *window) exportBadgeRadius() float64 {
	return annotate.ExportBadgeRadius(w.displayScale()) * w.shotScale
}

// composeNotes는 원본 픽셀에 주석을 그린 그림을 돌려준다. 주석이 없으면 pixels를 그대로 돌려주므로 결과를 고치지
// 않는다.
func composeNotes(pixels []byte, pixW, pixH int, shapes []annotate.Shape, badgeRadius float64) []byte {
	if len(shapes) == 0 {
		return pixels
	}
	return annotate.Compose(pixels, false, pixW, pixH, shapes, badgeRadius)
}

// notesOverlay는 창의 그림 위에 겹칠 주석 그림의 자리와 크기다.
type notesOverlay struct {
	at   rect // 그릴 자리(창 왼쪽 위 기준 포인트). 화면 픽셀에 맞춰져 있다.
	w, h int  // 버퍼 크기(픽셀)
}

// overlayFor는 그림이 img에 놓인 창에서 주석 그림의 자리와 크기를 정한다.
func overlayFor(img rect, backing float64) notesOverlay {
	if backing <= 0 {
		backing = 1
	}
	x0, y0 := math.Round(img.Left*backing), math.Round(img.Top*backing)
	x1, y1 := math.Round(img.Right*backing), math.Round(img.Bottom*backing)
	return notesOverlay{
		at: rect{Left: x0 / backing, Top: y0 / backing, Right: x1 / backing, Bottom: y1 / backing},
		w:  int(x1 - x0),
		h:  int(y1 - y0),
	}
}

// renderNotes는 주석과 그리는 중인 도형을 투명한 버퍼 dst(위 줄부터, 미리 곱한 알파)에 그린다. ov는 dst의 크기,
// displayScale은 그림이 원래 크기의 몇 배로 보이는지, backing은 화면의 포인트당 픽셀 수다.
func (w *window) renderNotes(dst []byte, ov notesOverlay, displayScale, backing float64) {
	annotate.Render(annotate.Canvas{Pix: dst, W: ov.w, H: ov.h, Layer: true}, image.Rect(0, 0, ov.w, ov.h),
		w.pixW, w.pixH, w.notes.Shapes(), annotate.Options{
			Preview:     w.previewShape(),
			BadgeRadius: annotate.ScreenBadgeRadius(displayScale) * backing,
			PixelScale:  backing,
		})
}
