package macviewer

import "math"

// 캡처 창의 치수. 단위는 포인트다.
const (
	captionHeight     = 30.0 // 캡션 막대 높이
	toolbarHeight     = 32.0 // 캡션 막대 아래 도구 막대 높이
	headerHeight      = captionHeight + toolbarHeight
	borderWidth       = 2.0   // 왼쪽·오른쪽·아래 테두리와 맨 위 강조선의 두께
	closeButtonWidth  = 32.0  // 닫기 버튼 너비
	pinButtonWidth    = 32.0  // 고정 버튼 너비
	toolButtonWidth   = 28.0  // 복사, 그리기 도구, 번호 리셋 버튼 너비
	captionSepWidth   = 7.0   // 복사 버튼, 그리기 도구, 리셋 버튼 사이의 구분선이 차지하는 너비
	captionTitleMin   = 44.0  // 도구와 리셋 버튼을 넣어도 제목에 남겨 둘 최소 너비(캡처 번호가 보일 만큼)
	resizeMargin      = 6.0   // 가장자리 크기 조절 판정 폭
	cornerPriority    = 3.0   // 캡션 버튼 위에서도 크기 조절로 판정하는 위쪽·오른쪽 폭
	minWinWidth       = 172.0 // 최소 창 너비(도구 막대를 ⋮로 접으면 들어가는 너비)
	minImageHeight    = 36.0  // 최소 그림 높이
	upscaleTarget     = 330.0 // 작은 캡처를 키울 때 긴 변의 목표 길이
	titlePadLeft      = 10.0  // 제목 왼쪽 여백
	titleGap          = 6.0   // 제목과 캡션 버튼 사이 여백
	compactTitleWidth = 142.0 // 제목 자리가 이보다 좁으면 크기·배율을 뺀 짧은 제목을 쓴다
	minTitleWidth     = 16.0  // 제목 자리가 이보다 좁으면 제목을 그리지 않는다
	tooltipGap        = 5.0   // 버튼 아래 가장자리와 툴팁 사이 간격
	fitMargin         = 16.0  // 처음 배치에서 화면 가장자리에 남기는 여백
)

// 크기 조절 방향. Windows의 WMSZ_* 값과 같은 번호를 쓰며, window_darwin.h의 MVEdge* 값과 맞춘다.
const (
	edgeNone = iota
	edgeLeft
	edgeRight
	edgeTop
	edgeTopLeft
	edgeTopRight
	edgeBottom
	edgeBottomLeft
	edgeBottomRight

	cursorDraw // 도구가 켜져 있을 때 그림 위에서 쓰는 십자 커서. 커서 종류로만 쓴다.
)

// hitTest가 가장자리 말고 돌려주는 값.
const (
	hitClient  = 100 // 그림, 도구 막대 또는 캡션 버튼
	hitCaption = 101 // 끌어서 창을 옮기는 캡션 빈자리
)

// 캡션 막대, 도구 막대, ⋮ 메뉴의 버튼 식별자.
const (
	btnNone = iota
	btnReset
	btnCopy
	btnPin
	btnClose
	btnRect
	btnEllipse
	btnArrow
	btnUndo
	btnRedo
	btnClear
	btnStyleMenu // 좁은 창에서 색·두께(와 캡션에서 뺀 도구)를 고르는 ⋮ 메뉴를 여는 버튼

	btnColorBase  = 20 // btnColorBase+i는 annotate.Palette[i]
	btnStrokeBase = 30 // btnStrokeBase+i는 annotate.StrokeWidths[i]
)

// rect는 왼쪽 위가 원점이고 y가 아래로 커지는 좌표의 사각형이다. 창 틀은 Quartz 전역 좌표,
// 창 안의 요소는 창 왼쪽 위 기준 좌표로 쓴다.
type rect struct {
	Left, Top, Right, Bottom float64
}

func (r rect) width() float64  { return r.Right - r.Left }
func (r rect) height() float64 { return r.Bottom - r.Top }

func (r rect) contains(x, y float64) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

// buttonItem은 막대나 메뉴 안의 버튼 하나다.
type buttonItem struct {
	id      int
	r       rect
	enabled bool
}

// itemAt은 점 (x, y)에 있는 버튼을 돌려준다.
func itemAt(items []buttonItem, x, y float64) (buttonItem, bool) {
	for _, it := range items {
		if it.r.contains(x, y) {
			return it, true
		}
	}
	return buttonItem{}, false
}

type captionLayout struct {
	items       []buttonItem
	sep1X       float64 // 그리기 도구와 복사 버튼 사이 구분선의 x. 도구가 없으면 0이다.
	sep2X       float64 // 리셋 버튼과 그리기 도구 사이 구분선의 x. 리셋 버튼이 없으면 0이다.
	buttonsLeft float64 // 가장 왼쪽 캡션 버튼의 왼쪽 가장자리
	hasTools    bool    // 그리기 도구를 캡션에 두었는지. 거짓이면 ⋮ 메뉴에서 고른다.
}

// computeCaptionLayout은 캡션 막대 오른쪽부터 [Reset#1] | [Rect] [Ellipse] [Arrow] | [Copy] [Pin] [Close]를 놓는다.
// 창이 좁으면 Reset#1, 그리기 도구, Copy 순서로 뺀다. Reset#1과 도구는 왼쪽 제목에 captionTitleMin만큼 자리가
// 남을 때만 둔다.
func computeCaptionLayout(width float64, canReset bool) captionLayout {
	var lay captionLayout
	x := width // 지금까지 놓은 버튼 묶음의 왼쪽 가장자리
	place := func(id int, w float64, enabled bool) {
		r := rect{Left: x - w, Top: 0, Right: x, Bottom: captionHeight}
		lay.items = append([]buttonItem{{id: id, r: r, enabled: enabled}}, lay.items...)
		x -= w
	}
	separator := func() float64 {
		sep := x - math.Floor(captionSepWidth/2) - 1
		x -= captionSepWidth
		return sep
	}

	if width >= closeButtonWidth+pinButtonWidth {
		place(btnClose, closeButtonWidth, true)
		place(btnPin, pinButtonWidth, true)
		if x >= toolButtonWidth {
			place(btnCopy, toolButtonWidth, true)
			if x >= 3*toolButtonWidth+captionSepWidth+captionTitleMin {
				lay.hasTools = true
				lay.sep1X = separator()
				place(btnArrow, toolButtonWidth, true)
				place(btnEllipse, toolButtonWidth, true)
				place(btnRect, toolButtonWidth, true)
				if x >= toolButtonWidth+captionSepWidth+captionTitleMin {
					lay.sep2X = separator()
					place(btnReset, toolButtonWidth, canReset)
				}
			}
		}
	}
	lay.buttonsLeft = x
	return lay
}

// computeInitialRect는 새 캡처 창을 캡처한 자리 위에 놓는다. 그림이 캡처한 영역과 겹치도록 그림 위 막대 높이(headerH)만큼
// 위로 올리고, 화면(workArea) 밖이면 안으로 옮긴다. 좌표는 Quartz 전역 좌표(포인트)다.
//
// 작은 캡처는 긴 변이 target이 될 때까지만 같은 비율로 키운다. 짧은 변이나 최소 창 너비에 맞춰 키우면
// 세로로 좁은 캡처(예: 40×300)가 화면 높이만큼 커지기 때문이다. 그림이 최소 창 너비보다 좁으면 양옆에
// 여백을 두고 가운데에 놓는다. 큰 캡처는 workArea에 들어가도록 줄인다.
func computeInitialRect(originX, originY, imgW, imgH float64, workArea rect, headerH, border, minWinW, minImgH, target float64) rect {
	dispW, dispH := imgW, imgH
	if dispW > 0 && dispH > 0 && target > 0 {
		long := math.Max(dispW, dispH)
		if long < target {
			s := target / long
			dispW = math.Round(dispW * s)
			dispH = math.Round(dispH * s)
		}
	}

	if workArea.width() > 0 && workArea.height() > 0 && dispW > 0 && dispH > 0 {
		maxImgW := workArea.width() - 2*border - fitMargin
		maxImgH := workArea.height() - headerH - border - fitMargin
		if maxImgW > minWinW && maxImgH > minImgH && (dispW > maxImgW || dispH > maxImgH) {
			s := math.Min(maxImgW/dispW, maxImgH/dispH)
			dispW = math.Round(dispW * s)
			dispH = math.Round(dispH * s)
		}
	}
	// 창 크기는 포인트 단위 정수로 맞춘다. 반 포인트 크기의 그림(홀수 픽셀의 레티나 캡처)도 같다.
	dispW = math.Round(dispW)
	dispH = math.Round(dispH)

	winW := math.Max(dispW+2*border, minWinW)
	winH := headerH + dispH + border
	if dispH < minImgH {
		winH = headerH + minImgH + border
	}

	// 그림은 창의 그림 영역 가운데에 놓이므로, 최소 너비·높이 때문에 생긴 여백과 확대한 만큼을 넣어
	// 그림의 가운데가 캡처한 영역의 가운데에 오게 한다.
	x := originX - border
	y := originY - headerH
	if availW := winW - 2*border; availW > imgW {
		x -= (availW - imgW) / 2
	}
	if availH := winH - headerH - border; availH > imgH {
		y -= (availH - imgH) / 2
	}
	x = math.Round(x)
	y = math.Round(y)

	if workArea.width() > 0 && workArea.height() > 0 {
		if x+winW > workArea.Right {
			x = workArea.Right - winW
		}
		if y+winH > workArea.Bottom {
			y = workArea.Bottom - winH
		}
		if x < workArea.Left {
			x = workArea.Left
		}
		if y < workArea.Top {
			y = workArea.Top
		}
	}
	return rect{Left: x, Top: y, Right: x + winW, Bottom: y + winH}
}

// computeImageDestRect는 창 안에서 그림을 그릴 사각형을 정한다. 도구 막대 아래, 테두리 안쪽 영역에
// 비율을 지켜 맞추고 가운데에 놓는다. 좌표는 창 왼쪽 위 기준이다.
func computeImageDestRect(clientW, clientH, imgW, imgH, headerH, border float64) rect {
	availW := clientW - 2*border
	availH := clientH - headerH - border
	if availW <= 0 || availH <= 0 || imgW <= 0 || imgH <= 0 {
		return rect{}
	}
	aspect := imgW / imgH
	fitW := availW
	fitH := math.Round(fitW / aspect)
	if fitH > availH {
		fitH = availH
		fitW = math.Round(fitH * aspect)
	}
	fitW = math.Max(fitW, 1)
	fitH = math.Max(fitH, 1)
	// 거의 꼭 맞으면 1포인트 반올림 오차로 여백이 생기지 않게 영역을 다 쓴다.
	if math.Abs(fitW-availW) <= 1 && math.Abs(fitH-availH) <= 1 {
		fitW, fitH = availW, availH
	}
	left := border + math.Floor((availW-fitW)/2)
	top := headerH + math.Floor((availH-fitH)/2)
	return rect{Left: left, Top: top, Right: left + fitW, Bottom: top + fitH}
}

// imageRectIn은 viewW×viewH 크기의 창에서 원래 크기가 ptW×ptH인 그림을 실제로 그릴 사각형과, 그림이 원래 크기로
// 보이는지를 돌려준다. 원래 크기로 보이면 1포인트 안의 반올림 차이로 늘리거나 줄이지 않고 원래 크기 그대로 둔다.
func imageRectIn(viewW, viewH, ptW, ptH float64) (rect, bool) {
	dst := computeImageDestRect(viewW, viewH, ptW, ptH, headerHeight, borderWidth)
	if !isNaturalSize(dst, ptW, ptH) {
		return dst, false
	}
	// 그림 자리가 원래 크기보다 1포인트까지 작을 수 있다. 그때 왼쪽·위로 밀려 도구 막대를 덮지 않게 한다.
	left := dst.Left + math.Max(0, math.Floor((dst.width()-ptW)/2))
	top := dst.Top + math.Max(0, math.Floor((dst.height()-ptH)/2))
	return rect{Left: left, Top: top, Right: left + ptW, Bottom: top + ptH}, true
}

// isNaturalSize는 그림을 그릴 사각형이 그림의 원래 포인트 크기(100%)와 1포인트 안으로 같은지 알려 준다.
// 창 크기는 정수 포인트이고 그림은 반 포인트 크기일 수 있으므로 1포인트까지는 원래 크기로 본다.
func isNaturalSize(dst rect, ptW, ptH float64) bool {
	return dst.width() > 0 && math.Abs(dst.width()-ptW) <= 1 && math.Abs(dst.height()-ptH) <= 1
}

// adjustSizingRect는 크기 조절 중 제안된 창 사각형 r을 그림 비율에 맞게 고친다. 끄는 쪽의 반대 가장자리나
// 모서리는 그대로 두고, 최소 창 크기를 지킨다. start는 이번 크기 조절을 시작할 때의 창 사각형이고, prev는
// 직전 창 사각형이다. Windows 판의 AdjustSizingRect와 같은 규칙이다.
//
// 결과 크기는 마우스 위치에 대해 끊김 없이 변해야 한다. 그림이 최소 창 너비보다 좁으면 창은 최소 너비에
// 묶이고 마우스는 창 가장자리에서 멀어지므로, 창 너비로 배율을 정하면 여백이 생기거나 사라지는 순간 크기가
// 크게 뛴다. 그래서 다음과 같이 정한다.
//   - 모서리: start의 배율에서, 마우스가 움직인 거리를 그림 대각선 방향으로 투영한 만큼 바꾼다. 시작할 때
//     여백이 있던 축은 창 길이가 마우스를 따른다(그림보다 작아지지는 않는다).
//   - 왼쪽·오른쪽 가장자리: 직전 창에 그림 양옆 여백이 있으면 여백만 바꾸고 그림은 그대로 둔다. 그림
//     가장자리를 넘어 안쪽으로 끌면 마우스 위치까지 그림을 줄인다. 단, 그림이 최소 창 너비보다 좁으면 그림을
//     줄이지 않는다. 여백이 없으면 너비로 배율을 정하고, 위아래 여백은 그대로 둔다. 위·아래 가장자리도 축만
//     바꾸어 같다.
//   - 배율은 창 길이를 최소값으로 자른 뒤 구한다. 그래서 최소 크기에 걸린 뒤 더 끌어도 결과가 끄는 속도와
//     관계없이 같다.
func adjustSizingRect(start, prev, r rect, edge int, imgW, imgH, headerH, border, minWinW, minImgH float64) rect {
	if imgW <= 0 || imgH <= 0 {
		return r
	}
	minTotalH := headerH + minImgH + border
	fw, fh := imgW, imgH

	// 직전 창의 그림 배율과 여백. 반올림 오차보다 클 때만 여백으로 본다.
	prevAvailW := prev.width() - 2*border
	prevAvailH := prev.height() - headerH - border
	spareW := prevAvailH > 0 && prevAvailW > fw*(prevAvailH+1)/fh+1
	spareH := prevAvailW > 0 && prevAvailH > fh*(prevAvailW+1)/fw+1
	prevScale := math.Max(0, math.Min(prevAvailW/fw, prevAvailH/fh))

	clampedW := math.Max(r.width(), minWinW)
	clampedH := math.Max(r.height(), minTotalH)
	scaleW := (clampedW - 2*border) / fw
	scaleH := (clampedH - headerH - border) / fh

	var newW, newH float64
	sized := func(s float64) {
		if s < 0 {
			s = 0
		}
		newW = math.Round(fw*s) + 2*border
		newH = headerH + math.Round(fh*s) + border
	}
	// 여백이 있는 축에서 지금 그림이 차지하는 창 길이
	imgWinW := math.Round(fw*prevScale) + 2*border
	imgWinH := headerH + math.Round(fh*prevScale) + border

	switch edge {
	case edgeLeft, edgeRight:
		switch {
		case spareW && (r.width() >= imgWinW || imgWinW <= minWinW):
			// 여백만 바꾼다. 그림이 최소 너비보다 좁으면 창이 최소 너비에 묶이므로 그림은 그대로 둔다.
			newW, newH = math.Max(r.width(), imgWinW), r.height()
		case spareW:
			// 그림 가장자리를 넘어 안쪽으로 끌면 최소값으로 자른 마우스 위치까지 그림을 줄인다.
			sized(scaleW)
		default:
			// 너비로 배율을 정한다. 사용자가 만든 위아래 여백은 그대로 둔다.
			sized(scaleW)
			if spareH && newH < r.height() {
				newH = r.height()
			}
		}
	case edgeTop, edgeBottom:
		switch {
		case spareH && (r.height() >= imgWinH || imgWinH <= minTotalH):
			newW, newH = r.width(), math.Max(r.height(), imgWinH)
		case spareH:
			sized(scaleH)
		default:
			sized(scaleH)
			if spareW && newW < r.width() {
				newW = r.width()
			}
		}
	default:
		if start.width() <= 0 || start.height() <= 0 {
			start = prev
		}
		startAvailW := start.width() - 2*border
		startAvailH := start.height() - headerH - border
		s0 := math.Max(0, math.Min(startAvailW/fw, startAvailH/fh))
		dx := r.width() - start.width()
		dy := r.height() - start.height()
		sized(s0 + (dx*fw+dy*fh)/(fw*fw+fh*fh))
		// 시작할 때 여백이 있던 축은 창 길이가 마우스를 따르고, 그림보다 작아지지만 않게 한다.
		// 그래야 넓혀 둔 여백이 첫 이벤트에서 사라지며 창이 튀지 않는다.
		if startAvailH > 0 && startAvailW > fw*(startAvailH+1)/fh+1 && newW < r.width() {
			newW = r.width()
		}
		if startAvailW > 0 && startAvailH > fh*(startAvailW+1)/fw+1 && newH < r.height() {
			newH = r.height()
		}
	}

	newW = math.Max(newW, minWinW)
	newH = math.Max(newH, minTotalH)

	// 끄는 쪽의 반대 가장자리·모서리를 고정한다.
	switch edge {
	case edgeLeft:
		r.Left = r.Right - newW
		r.Bottom = r.Top + newH
	case edgeRight:
		r.Right = r.Left + newW
		r.Bottom = r.Top + newH
	case edgeTop:
		r.Top = r.Bottom - newH
		r.Right = r.Left + newW
	case edgeBottom:
		r.Bottom = r.Top + newH
		r.Right = r.Left + newW
	case edgeTopLeft:
		r.Left = r.Right - newW
		r.Top = r.Bottom - newH
	case edgeTopRight:
		r.Right = r.Left + newW
		r.Top = r.Bottom - newH
	case edgeBottomLeft:
		r.Left = r.Right - newW
		r.Bottom = r.Top + newH
	case edgeBottomRight:
		r.Right = r.Left + newW
		r.Bottom = r.Top + newH
	}
	return r
}

// proposedSizingRect는 adjustSizingRect에 넘길 제안 사각형을 만든다. 지금 창 cur에서 끄는 가장자리만
// 크기 조절을 시작한 창 start의 그 가장자리에서 마우스가 움직인 (dx, dy)만큼 옮긴다. 끌지 않는 가장자리는
// cur 그대로다(Windows가 WM_SIZING에 넘기는 사각형과 같다).
func proposedSizingRect(start, cur rect, edge int, dx, dy float64) rect {
	r := cur
	switch edge {
	case edgeLeft, edgeTopLeft, edgeBottomLeft:
		r.Left = start.Left + dx
	case edgeRight, edgeTopRight, edgeBottomRight:
		r.Right = start.Right + dx
	}
	switch edge {
	case edgeTop, edgeTopLeft, edgeTopRight:
		r.Top = start.Top + dy
	case edgeBottom, edgeBottomLeft, edgeBottomRight:
		r.Bottom = start.Bottom + dy
	}
	return r
}

// lowerToShowCaption은 창 fr의 위쪽(캡션)이 메뉴 막대 뒤나 화면 위에 있으면 크기는 두고 work 맨 위로 내린 틀을
// 돌려준다. work는 창과 가장 많이 겹치는 화면, captionWork는 캡션과 가장 많이 겹치는 화면에서 메뉴 막대와 Dock을 뺀
// 영역이다. 화면이 위아래로 붙어 있어 캡션이 위 화면에 보이면 그대로 둔다.
func lowerToShowCaption(fr, captionWork, work rect) rect {
	visible := fr.Top >= captionWork.Top && fr.Top < captionWork.Bottom &&
		fr.Left < captionWork.Right && fr.Right > captionWork.Left
	if visible || fr.Top >= work.Top {
		return fr
	}
	fr.Bottom += work.Top - fr.Top
	fr.Top = work.Top
	return fr
}

// hitTest는 창 안의 점 (x, y)가 크기 조절 가장자리(edge* 값), 캡션 빈자리(hitCaption), 그 밖(hitClient) 중
// 어디인지 알려 준다. buttonsLeft는 캡션 버튼 묶음의 왼쪽 가장자리다. 캡션 버튼 위에서는 맨 위와 맨 오른쪽
// cornerPri 폭만 크기 조절로 본다.
func hitTest(x, y, w, h, capH, buttonsLeft, margin, cornerPri float64) int {
	inButtons := y >= cornerPri && y < capH && x >= buttonsLeft && x < w-cornerPri

	onLeft := x < margin
	onRight := x >= w-margin
	onTop := y < margin
	onBottom := y >= h-margin

	if !inButtons {
		switch {
		case onTop && onLeft:
			return edgeTopLeft
		case onTop && onRight:
			return edgeTopRight
		case onBottom && onLeft:
			return edgeBottomLeft
		case onBottom && onRight:
			return edgeBottomRight
		case onLeft:
			return edgeLeft
		case onRight:
			return edgeRight
		case onTop:
			return edgeTop
		case onBottom:
			return edgeBottom
		}
	}
	if y < capH && x < buttonsLeft {
		return hitCaption
	}
	return hitClient
}
