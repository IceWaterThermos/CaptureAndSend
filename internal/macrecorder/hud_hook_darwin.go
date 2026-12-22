//go:build darwin && guitest

package macrecorder

/*
#import "appkit_darwin.h"
#include <string.h>
#include "hud_darwin.h"

typedef struct {
	int ignoresMouse, canBecomeKey, sharing, inactiveToolTips;
	uint64_t behavior, style;
} GTHUDWindow;

typedef struct {
	char role[32], label[64], toolTip[64];
	int firstMouse, element;
} GTHUDStop;

static int gtHUDWindow(int num, GTHUDWindow *out) {
	NSWindow *w = [NSApp windowWithWindowNumber:num];
	if (w == nil) {
		return 0;
	}
	out->ignoresMouse = w.ignoresMouseEvents;
	out->canBecomeKey = w.canBecomeKeyWindow;
	out->sharing = (int)w.sharingType;
	out->inactiveToolTips = w.allowsToolTipsWhenApplicationIsInactive;
	out->behavior = w.collectionBehavior;
	out->style = w.styleMask;
	return 1;
}

static NSView *gtHUDSubview(int num, NSString *cls) {
	for (NSView *v in [NSApp windowWithWindowNumber:num].contentView.subviews) {
		if ([NSStringFromClass([v class]) isEqualToString:cls]) {
			return v;
		}
	}
	return nil;
}

static int gtHUDStop(int num, GTHUDStop *out) {
	NSView *v = gtHUDSubview(num, @"MRHUDStopButton");
	if (v == nil) {
		return 0;
	}
	strlcpy(out->role, v.accessibilityRole.UTF8String ?: "", sizeof out->role);
	strlcpy(out->label, v.accessibilityLabel.UTF8String ?: "", sizeof out->label);
	strlcpy(out->toolTip, v.toolTip.UTF8String ?: "", sizeof out->toolTip);
	out->firstMouse = [v acceptsFirstMouse:nil];
	out->element = v.isAccessibilityElement;
	return 1;
}

static void gtHUDHover(int num, int on) {
	NSView *v = gtHUDSubview(num, @"MRHUDStopButton");
	NSEvent *none = nil;
	if (on) {
		[v mouseEntered:none];
	} else {
		[v mouseExited:none];
	}
}

static int gtHUDPress(int num) {
	return [gtHUDSubview(num, @"MRHUDStopButton") accessibilityPerformPress];
}

static char *gtHUDLabel(int num) {
	NSString *s = gtHUDSubview(num, @"MRHUDLabelView").accessibilityValue;
	return s != nil ? strdup(s.UTF8String) : NULL;
}

static int gtHUDHitWindow(double x, double y, int below) {
	MRRect r = {x, y, 0, 0};
	return (int)[NSWindow windowNumberAtPoint:mrCocoaRect(r).origin belowWindowWithWindowNumber:below];
}

// gtHUDRender는 창 내용을 포인트당 scale픽셀로 buf(w*h 픽셀, 위 줄부터 RGBA)에 그린다.
static int gtHUDRender(int num, double scale, uint8_t *buf, int w, int h) {
	NSView *v = [NSApp windowWithWindowNumber:num].contentView;
	CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGContextRef cg = CGBitmapContextCreate(buf, w, h, 8, (size_t)w * 4, cs,
	                                        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
	CGColorSpaceRelease(cs);
	if (v == nil || cg == NULL) {
		CGContextRelease(cg);
		return 0;
	}
	CGContextScaleCTM(cg, scale, scale);
	[v displayRectIgnoringOpacity:v.bounds inContext:[NSGraphicsContext graphicsContextWithCGContext:cg flipped:NO]];
	CGContextRelease(cg);
	return 1;
}
*/
import "C"

import (
	"image"
	"math"
	"unsafe"
)

// 이 파일의 함수는 모두 메인 스레드에서 부른다. num은 창 번호(NSWindow.windowNumber)다.

// AppKit 상수.
const (
	gtHUDSharingNone         = 0
	gtHUDStyleNonactivating  = 1 << 7
	gtHUDBehaviorAllSpaces   = 1 << 0
	gtHUDBehaviorFullScreen  = 1 << 8
	gtHUDLevelStatus         = 25
	gtHUDBehaviorAlwaysShown = gtHUDBehaviorAllSpaces | gtHUDBehaviorFullScreen
)

type gtHUDProps struct {
	ignoresMouse, canBecomeKey, inactiveToolTips bool
	sharing                                      int
	behavior, style                              uint64
}

func gtHUDWindowProps(num int) (gtHUDProps, bool) {
	var w C.GTHUDWindow
	if C.gtHUDWindow(C.int(num), &w) == 0 {
		return gtHUDProps{}, false
	}
	return gtHUDProps{
		ignoresMouse: w.ignoresMouse != 0, canBecomeKey: w.canBecomeKey != 0, inactiveToolTips: w.inactiveToolTips != 0,
		sharing: int(w.sharing), behavior: uint64(w.behavior), style: uint64(w.style),
	}, true
}

type gtHUDStopProps struct {
	role, label, toolTip string
	firstMouse, element  bool
}

func gtHUDStopInfo(num int) (gtHUDStopProps, bool) {
	var s C.GTHUDStop
	if C.gtHUDStop(C.int(num), &s) == 0 {
		return gtHUDStopProps{}, false
	}
	return gtHUDStopProps{
		role: C.GoString(&s.role[0]), label: C.GoString(&s.label[0]), toolTip: C.GoString(&s.toolTip[0]),
		firstMouse: s.firstMouse != 0, element: s.element != 0,
	}, true
}

// gtHUDHoverStop은 Stop 단추에 마우스가 들어온 것(on)과 나간 것을 알린다.
func gtHUDHoverStop(num int, on bool) {
	v := C.int(0)
	if on {
		v = 1
	}
	C.gtHUDHover(C.int(num), v)
}

// gtHUDPressStop은 VoiceOver가 Stop 단추를 누르는 경로를 부른다.
func gtHUDPressStop(num int) bool {
	return C.gtHUDPress(C.int(num)) != 0
}

// gtHUDLabelText는 VoiceOver가 읽는 시간 표시다.
func gtHUDLabelText(num int) string {
	s := C.gtHUDLabel(C.int(num))
	if s == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(s))
	return C.GoString(s)
}

// gtHUDHit은 Quartz 전역 좌표 (x, y)에서 클릭을 받을 창의 번호다. below가 0이 아니면 그 창보다 아래에 있는 창만 본다. 다른
// 앱의 창일 수도 있고, 없으면 0이다.
func gtHUDHit(x, y float64, below int) int {
	return int(C.gtHUDHitWindow(C.double(x), C.double(y), C.int(below)))
}

// gtHUDRenderAt은 크기가 w×h포인트인 창의 내용을 화면 배율과 관계없이 포인트당 scale픽셀로 그린다.
func gtHUDRenderAt(num int, w, h, scale float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, int(math.Round(w*scale)), int(math.Round(h*scale))))
	if C.gtHUDRender(C.int(num), C.double(scale), (*C.uint8_t)(&img.Pix[0]), C.int(img.Rect.Dx()), C.int(img.Rect.Dy())) == 0 {
		return nil
	}
	return img
}

func gtHUDSetFailFrame(fail bool) {
	C.mrHUDFailFrame = 0
	if fail {
		C.mrHUDFailFrame = 1
	}
}

func gtHUDDragCount() int {
	return int(C.mrHUDDragCount)
}

// gtHUDLateStop은 Objective-C가 Stop을 알리는 처리 함수를 직접 부른다.
func gtHUDLateStop(h *hud) {
	macrecorderGoHUDStop(C.uintptr_t(h.handle))
}
