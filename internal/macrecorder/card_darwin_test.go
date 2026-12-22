package macrecorder

import (
	"testing"
	"time"
)

func TestCardMetricsKeepAspectWithinLimits(t *testing.T) {
	for _, tc := range []struct {
		name         string
		clipW, clipH int
		winW, winH   float64
	}{
		{"wide", 1280, 720, 362, 30 + 203 + 1},
		{"tall", 100, 4000, 262, 30 + 320 + 1},
		{"portrait", 900, 1000, 288 + 2, 30 + 320 + 1},
		{"strip", 4000, 100, 362, 30 + 120 + 1},
		{"empty", 0, 0, 262, 30 + 320 + 1},
	} {
		if m := newCardMetrics(tc.clipW, tc.clipH); m.winW != tc.winW || m.winH != tc.winH {
			t.Errorf("%s: card is %g×%g, want %g×%g", tc.name, m.winW, m.winH, tc.winW, tc.winH)
		}
	}
}

func TestCardButtonLayoutLeavesRoomForTitle(t *testing.T) {
	m := newCardMetrics(640, 360)
	pin, play, closeR := m.buttonRect(cardBtnPin), m.buttonRect(cardBtnPlay), m.buttonRect(cardBtnClose)
	if closeR.right() != m.winW || play.right() != closeR.X || pin.right() != play.X || pin.W != 32 || pin.H != 30 {
		t.Fatalf("buttons must sit right to left without gaps: pin=%+v play=%+v close=%+v", pin, play, closeR)
	}
	if tr := m.titleRect(); tr.X != 10 || tr.right() > pin.X {
		t.Fatalf("title rect %+v must start at 10 and end before the pin button at %g", tr, pin.X)
	}
	for _, tc := range []struct {
		x, y float64
		want int
	}{
		{pin.X + 2, 5, cardBtnPin},
		{play.X + 2, 5, cardBtnPlay},
		{closeR.right() - 2, 5, cardBtnClose},
		{pin.X - 1, 5, cardBtnNone},
		{pin.X + 2, cardCaptionHeight, cardBtnNone},
		{pin.X + 2, -1, cardBtnNone},
	} {
		if got := m.buttonAt(tc.x, tc.y); got != tc.want {
			t.Errorf("buttonAt(%g, %g) = %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestCardPlacementStaysInWorkAreaAndCascades(t *testing.T) {
	m := newCardMetrics(1280, 720)
	for _, work := range []rect{{0, 25, 1920, 1015}, {-1440, 100, 1440, 860}} {
		regions := []rect{
			{work.X + 100, work.Y + 100, 400, 300},
			{work.right() - 100, work.bottom() - 40, 100, 30}, // 오른쪽 아래 모서리 근처
			{work.X - 50, work.Y - 50, 150, 150},              // 일부가 작업 영역을 벗어남
		}
		for _, region := range regions {
			var used []point
			for n := 0; n < 8; n++ {
				p := nextCardPosition(work, region, m, used)
				if p.X < work.X || p.Y < work.Y || p.X+m.winW > work.right() || p.Y+m.winH > work.bottom() {
					t.Fatalf("work %+v region %+v: card %d at %+v leaves the work area", work, region, n, p)
				}
				for i, u := range used {
					if u == p {
						t.Fatalf("work %+v region %+v: cards %d and %d share position %+v", work, region, i, n, p)
					}
				}
				used = append(used, p)
			}
		}
		first := nextCardPosition(work, regions[0], m, nil)
		if first != (point{regions[0].X, regions[0].Y}) {
			t.Fatalf("the first card sits at %+v, want the region's top-left", first)
		}
		if next := nextCardPosition(work, regions[0], m, []point{first}); next != (point{first.X + 28, first.Y + 28}) {
			t.Fatalf("the second card sits at %+v, want 28 points right and down of %+v", next, first)
		}
	}
	// 카드보다 작은 작업 영역에서는 왼쪽 위를 맞춘다.
	if p := nextCardPosition(rect{10, 20, 200, 100}, rect{50, 60, 20, 20}, m, nil); p != (point{10, 20}) {
		t.Fatalf("card in a tiny work area sits at %+v, want its top-left", p)
	}
}

func TestCardText(t *testing.T) {
	clip := &Clip{ID: 7, CapturedAt: time.Date(2026, 12, 22, 9, 8, 7, 0, time.Local), Duration: 3240 * time.Millisecond}
	if got, want := cardTitle(clip), "#7 · 09:08:07 · Video 3.2s"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got, want := cardBadge(clip), "▶ MP4 · 3.2s"; got != want {
		t.Errorf("badge = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		btn           int
		pinned, saved bool
		tip, label    string
	}{
		{cardBtnPin, false, false, "Pin always on top", "Pin always on top"},
		{cardBtnPin, true, false, "Unpin window", "Unpin window"},
		{cardBtnPlay, false, false, "Play in the default video player", "Play video"},
		{cardBtnClose, false, false, "Close and delete this clip", "Close"},
		{cardBtnClose, false, true, "Close this card (the clip file is kept)", "Close"},
	} {
		if got := cardTooltip(tc.btn, tc.pinned, tc.saved); got != tc.tip {
			t.Errorf("tooltip(%d, pinned=%v, saved=%v) = %q, want %q", tc.btn, tc.pinned, tc.saved, got, tc.tip)
		}
		if got := cardButtonLabel(tc.btn, tc.pinned); got != tc.label {
			t.Errorf("label(%d, pinned=%v) = %q, want %q", tc.btn, tc.pinned, got, tc.label)
		}
	}
}

// countCardColor는 단추 btn의 자리에서 색이 c인 픽셀 수를 센다.
func countCardColor(pix []byte, pw int, scale float64, r rect, c cardColor) int {
	n := 0
	for y := int(r.Y * scale); y < int(r.bottom()*scale); y++ {
		for x := int(r.X * scale); x < int(r.right()*scale); x++ {
			i := (y*pw + x) * 4
			if cardColor(pix[i])<<16|cardColor(pix[i+1])<<8|cardColor(pix[i+2]) == c && pix[i+3] == 0xFF {
				n++
			}
		}
	}
	return n
}

func TestRenderCardCaptionShowsButtonStates(t *testing.T) {
	m := newCardMetrics(1280, 720)
	for _, scale := range []float64{1, 2} {
		pw, ph := int(m.winW*scale), int(cardCaptionHeight*scale)
		area := int(scale * scale)
		count := func(btn int, st cardCaptionState, c cardColor) int {
			pix := make([]byte, pw*ph*4)
			renderCardCaption(pix, pw, ph, m, scale, st)
			if corner := countCardColor(pix, pw, scale, rect{0, 0, 200, cardCaptionHeight}, cardColorBack); corner != 200*30*area {
				t.Fatalf("scale %g: the title area is not a plain background (%d pixels)", scale, corner)
			}
			return countCardColor(pix, pw, scale, m.buttonRect(btn), c)
		}
		none := cardCaptionState{}
		pinned := cardCaptionState{pinned: true}
		for _, tc := range []struct {
			name string
			btn  int
			st   cardCaptionState
			c    cardColor
			min  int // 1배 화면의 픽셀 수. 0이면 그 색이 없어야 한다
		}{
			{"unpinned glyph", cardBtnPin, none, cardColorPin, 8},
			{"unpinned pill", cardBtnPin, none, cardColorPinned, 0},
			{"pinned pill", cardBtnPin, pinned, cardColorPinned, 200},
			{"pinned glyph", cardBtnPin, pinned, cardColorWhite, 20},
			{"pinned hover", cardBtnPin, cardCaptionState{pinned: true, hoverBtn: cardBtnPin}, cardColorPinnedOver, 200},
			{"pinned press", cardBtnPin, cardCaptionState{pinned: true, pressedBtn: cardBtnPin}, cardColorPinnedDown, 200},
			{"pin hover", cardBtnPin, cardCaptionState{hoverBtn: cardBtnPin}, cardColorPill, 200},
			{"pin press", cardBtnPin, cardCaptionState{hoverBtn: cardBtnPin, pressedBtn: cardBtnPin}, cardColorPillPress, 200},
			{"play glyph", cardBtnPlay, none, cardColorPlay, 20},
			{"play hover", cardBtnPlay, cardCaptionState{hoverBtn: cardBtnPlay}, cardColorPill, 200},
			{"play press", cardBtnPlay, cardCaptionState{pressedBtn: cardBtnPlay}, cardColorPillPress, 200},
			{"play untouched", cardBtnPlay, cardCaptionState{hoverBtn: cardBtnPin}, cardColorPill, 0},
			{"close glyph", cardBtnClose, none, cardColorClose, 5},
			{"close hover", cardBtnClose, cardCaptionState{hoverBtn: cardBtnClose}, cardColorCloseOver, 800},
			{"close press", cardBtnClose, cardCaptionState{hoverBtn: cardBtnClose, pressedBtn: cardBtnClose}, cardColorCloseDown, 800},
		} {
			n := count(tc.btn, tc.st, tc.c)
			if tc.min == 0 && n != 0 || n < tc.min*area {
				t.Errorf("scale %g, %s: %d pixels of %06X, want at least %d (0 means none)", scale, tc.name, n, uint32(tc.c), tc.min*area)
			}
		}
	}
}
