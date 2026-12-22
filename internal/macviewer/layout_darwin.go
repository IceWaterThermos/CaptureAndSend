package macviewer

import (
	"fmt"
	"math"
	"time"
)

// formatCompactCaptionTitle은 "#N · HH:MM:SS" 형식의 짧은 제목을 만든다. 시각은 현지 시각이다.
func formatCompactCaptionTitle(id int, capturedAt time.Time) string {
	ts := capturedAt.Local().Format("15:04:05")
	if id > 0 {
		return fmt.Sprintf("#%d · %s", id, ts)
	}
	return ts
}

// formatCaptionTitle은 캡션 제목을 만든다. 그림이 원래 포인트 크기로 보이면(natural) "#N · HH:MM:SS · W×H"
// (W, H는 픽셀 크기), 아니면 shownScale(보이는 너비 / 원래 포인트 너비)을 백분율로 붙인다.
func formatCaptionTitle(id int, capturedAt time.Time, pixW, pixH int, natural bool, shownScale float64) string {
	prefix := formatCompactCaptionTitle(id, capturedAt)
	if natural || shownScale <= 0 {
		return fmt.Sprintf("%s · %d×%d", prefix, pixW, pixH)
	}
	pct := int(math.Round(shownScale * 100))
	if pct < 1 {
		pct = 1
	}
	return fmt.Sprintf("%s · %d%%", prefix, pct)
}

// tooltipText는 버튼의 툴팁 문구를 돌려준다. copyFailed가 참이면 복사 실패 표시가 떠 있는 동안
// 복사 버튼의 문구를 바꾼다.
func tooltipText(btn int, pinned, canReset, copyFailed bool) string {
	switch btn {
	case btnReset:
		if canReset {
			return "Close all captures and restart at #1 in a new folder"
		}
		return "Numbering already starts at #1"
	case btnCopy:
		if copyFailed {
			return "Copy failed (clipboard busy)"
		}
		return "Copy to clipboard (⌘C)"
	case btnPin:
		if pinned {
			return "Unpin window"
		}
		return "Pin always on top"
	case btnClose:
		return "Close"
	case btnRect:
		return "Rectangle (R)"
	case btnEllipse:
		return "Ellipse / Circle (O)"
	case btnArrow:
		return "Arrow (A)"
	case btnColorBase + 0:
		return "Color: Red"
	case btnColorBase + 1:
		return "Color: Amber"
	case btnColorBase + 2:
		return "Color: Green"
	case btnColorBase + 3:
		return "Color: Sky Blue"
	case btnColorBase + 4:
		return "Color: White"
	case btnStrokeBase + 0:
		return "Stroke: Thin"
	case btnStrokeBase + 1:
		return "Stroke: Medium"
	case btnStrokeBase + 2:
		return "Stroke: Thick"
	case btnUndo:
		return "Undo (⌘Z)"
	case btnRedo:
		return "Redo (⇧⌘Z)"
	case btnClear:
		return "Clear all annotations (⌘Z to undo)"
	case btnStyleMenu:
		return "Drawing options"
	}
	return ""
}

// paintLayout은 창 하나를 그릴 때 쓰는 배치다. 좌표는 창 왼쪽 위 기준 포인트다.
type paintLayout struct {
	headerH   float64 // 캡션 막대와 도구 막대를 더한 높이
	image     rect    // 그림을 그릴 사각형
	smooth    bool    // 크기가 달라 고품질 보간으로 그려야 하는지
	title     string  // 캡션 제목. 그릴 자리가 없으면 빈 문자열이다.
	titleRect rect
}

// paintInput은 computePaintLayout에 넘기는 창 상태다.
type paintInput struct {
	viewW, viewH float64 // 창 크기(포인트)
	backingScale float64 // 창이 있는 화면의 배율(포인트당 픽셀 수)
	id           int
	capturedAt   time.Time
	pixW, pixH   int     // 그림의 픽셀 크기
	ptW, ptH     float64 // 그림의 원래 포인트 크기
	shotScale    float64 // 캡처한 화면의 배율
	canReset     bool
}

// computePaintLayout은 그림을 그릴 자리, 보간 여부, 캡션 제목과 그 자리를 정한다.
// 그림이 원래 크기로 보이면 원래 포인트 크기 그대로 그리고, 캡처한 화면과 지금 화면의 배율이 같으면
// 보간하지 않는다.
func computePaintLayout(in paintInput) paintLayout {
	var out paintLayout
	out.headerH = math.Min(headerHeight, math.Max(in.viewH, 0))

	img, natural := imageRectIn(in.viewW, in.viewH, in.ptW, in.ptH)
	out.image = img
	out.smooth = !natural || math.Abs(in.backingScale-in.shotScale) > 0.01

	lay := computeCaptionLayout(in.viewW, in.canReset)
	titleRight := lay.buttonsLeft - titleGap
	if titleRight <= titlePadLeft+minTitleWidth {
		return out
	}
	shownScale := 0.0
	if in.ptW > 0 {
		shownScale = img.width() / in.ptW
	}
	if titleRight-titlePadLeft < compactTitleWidth {
		out.title = formatCompactCaptionTitle(in.id, in.capturedAt)
	} else {
		out.title = formatCaptionTitle(in.id, in.capturedAt, in.pixW, in.pixH, natural, shownScale)
	}
	out.titleRect = rect{Left: titlePadLeft, Top: 1, Right: titleRight, Bottom: math.Min(captionHeight, out.headerH) - 1}
	return out
}
