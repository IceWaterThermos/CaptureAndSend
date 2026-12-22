//go:build darwin && guitest

package macrecorder

/*
#import <AppKit/AppKit.h>
#include "card_darwin.h"

typedef struct {
	char label[64];
	char role[64];
	MRRect frame; // 창 왼쪽 위 기준
} MRCardAX;

static NSArray *cardAXChildren(int num) {
	return [NSApp windowWithWindowNumber:num].contentView.accessibilityChildren;
}

static int cardAXButton(int num, int index, MRCardAX *out) {
	NSArray *all = cardAXChildren(num);
	if (index < 0 || index >= (int)all.count) {
		return 0;
	}
	NSAccessibilityElement *e = all[index];
	NSRect win = [NSApp windowWithWindowNumber:num].frame;
	NSRect f = e.accessibilityFrame;
	strlcpy(out->label, e.accessibilityLabel.UTF8String, sizeof(out->label));
	strlcpy(out->role, e.accessibilityRole.UTF8String, sizeof(out->role));
	out->frame = (MRRect){f.origin.x - win.origin.x, NSMaxY(win) - NSMaxY(f), f.size.width, f.size.height};
	return 1;
}

static int cardAXPress(int num, int index) {
	NSArray *all = cardAXChildren(num);
	return index >= 0 && index < (int)all.count && [all[index] accessibilityPerformPress];
}

static void cardWindowTitle(int num, char *out, int size) {
	strlcpy(out, [NSApp windowWithWindowNumber:num].accessibilityTitle.UTF8String ?: "", size);
}

// cardTipText는 떠 있는 툴팁의 문구다. 툴팁이 없으면 빈 문자열이다.
static void cardTipText(char *out, int size) {
	out[0] = 0;
	for (NSWindow *w in NSApp.windows) {
		if (w.visible && w.level == NSPopUpMenuWindowLevel) {
			NSTextField *label = w.contentView.subviews.firstObject;
			strlcpy(out, label.stringValue.UTF8String, size);
		}
	}
}

static int cardAcceptsFirstMouse(int num) {
	return [[NSApp windowWithWindowNumber:num].contentView acceptsFirstMouse:nil];
}

static int cardJoinsFullScreen(int num) {
	NSWindow *w = [NSApp windowWithWindowNumber:num];
	return (w.collectionBehavior & NSWindowCollectionBehaviorFullScreenAuxiliary) != 0;
}

static void cardMoveWindow(int num, double dx, double dy) {
	NSWindow *w = [NSApp windowWithWindowNumber:num];
	[w setFrameOrigin:NSMakePoint(w.frame.origin.x + dx, w.frame.origin.y - dy)];
}

// cardCloseByAppKit은 단추나 키를 거치지 않고 AppKit이 창을 닫는 길이다.
static void cardCloseByAppKit(int num) {
	[[NSApp windowWithWindowNumber:num] close];
}
*/
import "C"

// 이 파일은 화면 테스트의 연결점이다. 함수는 메인 스레드에서 부르고, num은 창 번호다.

// gtCardOpened와 gtCardBeeps는 기본 플레이어로 열려던 파일과 경고음 횟수의 기록이다.
var (
	gtCardOpened []string
	gtCardBeeps  int
)

// 화면 테스트는 플레이어를 띄우거나 소리를 내지 않고 기록만 한다.
func init() {
	openCardFile = func(_ int, path string) { gtCardOpened = append(gtCardOpened, path) }
	cardBeep = func() { gtCardBeeps++ }
}

type gtCardAX struct {
	label, role string
	frame       rect
}

func gtCardButtons(num int) []gtCardAX {
	var out []gtCardAX
	var b C.MRCardAX
	for i := 0; C.cardAXButton(C.int(num), C.int(i), &b) != 0; i++ {
		out = append(out, gtCardAX{C.GoString(&b.label[0]), C.GoString(&b.role[0]), fromMRRect(b.frame)})
	}
	return out
}

func gtCardPress(num, index int) bool { return C.cardAXPress(C.int(num), C.int(index)) != 0 }

func gtCardWindowTitle(num int) string {
	var buf [128]C.char
	C.cardWindowTitle(C.int(num), &buf[0], C.int(len(buf)))
	return C.GoString(&buf[0])
}

func gtCardTip() string {
	var buf [128]C.char
	C.cardTipText(&buf[0], C.int(len(buf)))
	return C.GoString(&buf[0])
}

func gtCardAcceptsFirstMouse(num int) bool { return C.cardAcceptsFirstMouse(C.int(num)) != 0 }

func gtCardJoinsFullScreen(num int) bool { return C.cardJoinsFullScreen(C.int(num)) != 0 }

func gtCardMoveWindow(num int, dx, dy float64) {
	C.cardMoveWindow(C.int(num), C.double(dx), C.double(dy))
}

func gtCardCloseByAppKit(num int) { C.cardCloseByAppKit(C.int(num)) }

func gtCardDragCount(c *card) int { return int(C.mrCardDragCount(C.uintptr_t(c.handle))) }
