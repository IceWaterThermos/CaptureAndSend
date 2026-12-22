// 화면 얼리기(ScreenCaptureKit)와 영역 선택 오버레이(AppKit)다. 세션 상태와 기하 계산은 Go 쪽
// (capture_darwin.go, geometry_darwin.go)에 있고, 이 파일은 창과 그리기, 입력 전달만 맡는다.
// 화면 코드는 모두 메인 스레드에서 돈다.

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include "overlay_darwin.h"
#include "_cgo_export.h"

// 모드 막대의 단추 글자다. 닫기 단추는 글자 없이 그리고 이름은 VoiceOver만 읽는다.
static NSString *const kMCLabelScreenshot = @"Screenshot";
static NSString *const kMCLabelVideo = @"Video";
static NSString *const kMCLabelClose = @"Cancel";

// 모드 막대와 단추의 모서리 반지름, 막대 테두리 두께다.
static const CGFloat kMCBarRadius = 10;
static const CGFloat kMCBarBtnRadius = 6;
static const CGFloat kMCBarBorder = 1;

// 모드 막대의 색이다(Windows 판과 같은 값).
static const uint32_t kMCColBarBorder = 0x334155;
static const uint32_t kMCColBarBg = 0x18181B;
static const uint32_t kMCColSelected = 0x2563EB;
static const uint32_t kMCColHover = 0x334155;
static const uint32_t kMCColText = 0xE2E8F0;
static const uint32_t kMCColTextOn = 0xFFFFFF;
static const uint32_t kMCColDisabled = 0x64748B;

// 안내 알약의 여백과 최소 높이다.
static const CGFloat kMCHintPadX = 32;
static const CGFloat kMCHintPadY = 14;
static const CGFloat kMCHintMinH = 32;

// 크기 배지의 여백과 최소 크기다(Windows 판과 같은 값).
static const CGFloat kMCBadgePadX = 22;
static const CGFloat kMCBadgePadY = 10;
static const CGFloat kMCBadgeMinW = 84;
static const CGFloat kMCBadgeMinH = 26;

// 화면 얼리기를 기다리는 최대 시간(초)이다. 이 시간이 지나도 macOS가 결과를 주지 않으면 실패로 끝낸다. 끝내지
// 않으면 세션이 열린 채로 남아, 앱을 다시 켤 때까지 새 캡처가 조용히 무시된다.
static const double kMCFreezeTimeoutSec = 10;

static NSColor *MCColor(uint32_t rgb, CGFloat alpha) {
	return [NSColor colorWithSRGBRed:((rgb >> 16) & 0xFF) / 255.0
	                           green:((rgb >> 8) & 0xFF) / 255.0
	                            blue:(rgb & 0xFF) / 255.0
	                           alpha:alpha];
}

static NSFont *MCPillFont(void) {
	return [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
}

static NSDictionary<NSAttributedStringKey, id> *MCBadgeAttrs(void) {
	static NSDictionary *attrs;
	if (attrs == nil) {
		attrs = @{NSFontAttributeName : MCPillFont(), NSForegroundColorAttributeName : NSColor.whiteColor};
	}
	return attrs;
}

static NSDictionary<NSAttributedStringKey, id> *MCHintAttrs(void) {
	static NSDictionary *attrs;
	if (attrs == nil) {
		attrs = @{NSFontAttributeName : MCPillFont(), NSForegroundColorAttributeName : MCColor(0xF1F5F9, 1)};
	}
	return attrs;
}

// MCDisplay는 디스플레이 한 개와 그 화면을 얼린 그림이다.
@interface MCDisplay : NSObject
@property(nonatomic) CGDirectDisplayID displayID;
// cocoaFrame은 Cocoa 전역 좌표(왼쪽 아래 원점)의 화면 영역이다.
@property(nonatomic) NSRect cocoaFrame;
// quartzBounds는 Quartz 전역 좌표(주 화면 왼쪽 위 원점, y는 아래로)의 화면 영역이다.
@property(nonatomic) CGRect quartzBounds;
@property(nonatomic) CGFloat scale;
// safeTop은 카메라 자리(노치)처럼 화면 위쪽에서 가려지는 높이다.
@property(nonatomic) CGFloat safeTop;
@property(nonatomic, readonly) CGImageRef image;
// nsImage는 오버레이에 그릴 그림이다. 오버레이를 띄울 때 메인 스레드에서 만든다.
@property(nonatomic, strong) NSImage *nsImage;
// setFrozenImage는 얼린 그림을 붙잡아 둔다. 찍기 완료 처리기(백그라운드 큐)에서 부른다.
- (void)setFrozenImage:(CGImageRef)image;
@end

@implementation MCDisplay
- (void)setFrozenImage:(CGImageRef)image {
	if (_image != NULL) {
		CGImageRelease(_image);
	}
	_image = image != NULL ? CGImageRetain(image) : NULL;
}
- (void)dealloc {
	if (_image != NULL) {
		CGImageRelease(_image);
	}
}
@end

@class MCBarButton;

@interface MCOverlayView : NSView {
	// _bar는 모드 막대의 배치, _state는 막대에 그릴 상태다.
	MCModeBarLayout _bar;
	MCBarState _state;
	// _pointed는 마우스가 올라간 단추다. 단추 위가 아니면 MCPartNone이다.
	int _pointed;
	NSArray<MCBarButton *> *_barButtons;
}
@property(nonatomic, strong, readonly) MCDisplay *display;
- (instancetype)initWithDisplay:(MCDisplay *)display;
- (NSRect)partRect:(int)part;
- (BOOL)partEnabled:(int)part;
- (BOOL)partSelected:(int)part;
// refreshBar는 막대 상태를 다시 읽고 막대와 안내 알약을 다시 그린다.
- (void)refreshBar;
// pointerAt은 드래그하지 않을 때 마우스가 뷰 좌표 p로 움직인 것을 처리한다.
- (void)pointerAt:(NSPoint)p;
- (NSCursor *)cursorAt:(NSPoint)p;
@end

// MCBarButton은 VoiceOver가 읽고 누르는 막대 단추 하나다. 화면에는 MCOverlayView가 직접 그린다.
@interface MCBarButton : NSAccessibilityElement
- (instancetype)initWithView:(MCOverlayView *)view part:(int)part;
@end

// MCOverlayWindow는 앱을 활성화하지 않고도 키 창이 되는 패널(NonactivatingPanel)이다. macOS 14부터 앱 활성화는
// 요청일 뿐이라, 보통 창이면 다른 앱이 앞에 있을 때 Esc가 오버레이로 오지 않을 수 있다.
@interface MCOverlayWindow : NSPanel
@end

@implementation MCOverlayWindow
- (BOOL)canBecomeKeyWindow {
	return YES;
}
- (BOOL)canBecomeMainWindow {
	return YES;
}
@end

// 오버레이 상태다. 메인 스레드에서만 읽고 쓴다. gGen이 0이면 열린 오버레이가 없다.
static NSArray<MCOverlayWindow *> *gWindows;
static uint64_t gGen;
static NSCursor *gCursor;
static BOOL gDragging;
static MCOverlayView *gDragView;
static NSPoint gDragStart;
static MCSelection gSel;
static NSString *gBadgeText;
static NSRect gBadgeRect;
// gDecoRect는 드래그 화면에 마지막으로 그린 선택·테두리·배지를 모두 덮는 영역이다.
static NSRect gDecoRect;
// gPrevApp은 오버레이를 띄우기 직전에 앞에 있던 다른 앱이다. 취소하면 이 앱을 다시 앞으로 가져온다.
static NSRunningApplication *gPrevApp;
// gFreezeGen은 결과를 기다리는 화면 얼리기의 세션 번호다. 0이면 없다. 메인 스레드에서만 읽고 쓴다. 시간 초과와
// 늦은 결과 가운데 먼저 온 것만 쓰게 한다.
static uint64_t gFreezeGen;
// gScreenObserver는 오버레이가 열려 있는 동안 화면 구성 변경 알림을 받는 관찰자다.
static id gScreenObserver;

static MCOverlayView *MCViewUnderMouse(void) {
	NSPoint m = [NSEvent mouseLocation];
	for (MCOverlayWindow *w in gWindows) {
		if (NSMouseInRect(m, w.frame, NO)) {
			return (MCOverlayView *)w.contentView;
		}
	}
	return (MCOverlayView *)gWindows.firstObject.contentView;
}

// MCRefreshBars는 모든 화면의 막대를 지금 상태로 다시 그린다.
static void MCRefreshBars(void) {
	for (MCOverlayWindow *w in gWindows) {
		[(MCOverlayView *)w.contentView refreshBar];
	}
}

// MCPress는 막대 단추 part를 누른 것으로 처리한다. 클릭, 단축키, VoiceOver가 함께 쓴다.
static void MCPress(int part) {
	if (gGen == 0 || maccaptureGoPress(gGen, part) == 0) {
		return;
	}
	MCRefreshBars();
	for (MCOverlayWindow *w in gWindows) {
		for (id button in w.contentView.accessibilityChildren) {
			NSAccessibilityPostNotification(button, NSAccessibilityValueChangedNotification);
		}
	}
}

// MCUpdateSelection은 드래그 화면 v에서 현재 점 cur로 선택을 다시 계산하고, 바뀐 부분을 다시 그린다.
static void MCUpdateSelection(MCOverlayView *v, NSPoint cur) {
	MCDisplay *d = v.display;
	NSSize sz = v.bounds.size;
	MCSelection sel;
	memset(&sel, 0, sizeof(sel));
	maccaptureGoSelection(gGen, gDragStart.x, gDragStart.y, cur.x, cur.y, sz.width, sz.height, d.scale,
	                      (int)CGImageGetWidth(d.image), (int)CGImageGetHeight(d.image), &sel);
	gSel = sel;

	NSRect deco = NSZeroRect;
	if (sel.pw > 0 && sel.ph > 0) {
		gBadgeText = [NSString stringWithUTF8String:sel.badge];
		NSSize ts = [gBadgeText sizeWithAttributes:MCBadgeAttrs()];
		CGFloat bw = MAX(ceil(ts.width) + kMCBadgePadX, kMCBadgeMinW);
		CGFloat bh = MAX(ceil(ts.height) + kMCBadgePadY, kMCBadgeMinH);
		double bx = 0, by = 0;
		maccaptureGoBadgeOrigin(sel.x, sel.y, sel.w, sel.h, bw, bh, sz.width, sz.height, &bx, &by);
		gBadgeRect = NSMakeRect(bx, by, bw, bh);
		deco = NSUnionRect(NSInsetRect(NSMakeRect(sel.x, sel.y, sel.w, sel.h), -4, -4),
		                   NSInsetRect(gBadgeRect, -2, -2));
	} else {
		gBadgeText = nil;
		gBadgeRect = NSZeroRect;
	}
	NSRect dirty = NSUnionRect(gDecoRect, deco);
	gDecoRect = deco;
	if (!NSIsEmptyRect(dirty)) {
		[v setNeedsDisplayInRect:dirty];
	}
}

static NSRect MCNSRect(MCRect r) {
	return NSMakeRect(r.x, r.y, r.w, r.h);
}

static void MCFillRound(NSRect r, CGFloat radius, uint32_t rgb) {
	[MCColor(rgb, 1) setFill];
	[[NSBezierPath bezierPathWithRoundedRect:r xRadius:radius yRadius:radius] fill];
}

static NSBezierPath *MCIconPath(void) {
	NSBezierPath *path = [NSBezierPath bezierPath];
	path.lineWidth = 1.5;
	path.lineCapStyle = NSLineCapStyleRound;
	path.lineJoinStyle = NSLineJoinStyleRound;
	return path;
}

// MCDrawIcon은 단추 part의 아이콘을 (cx, cy)가 가운데인 16pt 칸에 그린다. 모양은 Windows 판과 같다.
static void MCDrawIcon(int part, CGFloat cx, CGFloat cy, NSColor *color) {
	[color set];
	NSBezierPath *path = MCIconPath();
	if (part == MCPartScreenshot) {
		// 네 귀퉁이 꺾쇠와 위아래 변 가운데의 짧은 선으로 된 선택 사각형이다.
		const CGFloat hw = 6.5, hh = 5.5, arm = 3.5, mid = 1.25;
		for (int sy = -1; sy <= 1; sy += 2) {
			CGFloat y = cy + sy * hh;
			for (int sx = -1; sx <= 1; sx += 2) {
				CGFloat x = cx + sx * hw;
				[path moveToPoint:NSMakePoint(x - sx * arm, y)];
				[path lineToPoint:NSMakePoint(x, y)];
				[path lineToPoint:NSMakePoint(x, y - sy * arm)];
			}
			[path moveToPoint:NSMakePoint(cx - mid, y)];
			[path lineToPoint:NSMakePoint(cx + mid, y)];
		}
	} else if (part == MCPartVideo) {
		// 몸체와 렌즈로 된 비디오카메라다.
		[path appendBezierPathWithRoundedRect:NSMakeRect(cx - 6.75, cy - 4.25, 9, 8.5) xRadius:2 yRadius:2];
		NSBezierPath *lens = [NSBezierPath bezierPath];
		[lens moveToPoint:NSMakePoint(cx + 3.5, cy - 1.25)];
		[lens lineToPoint:NSMakePoint(cx + 7.5, cy - 3.75)];
		[lens lineToPoint:NSMakePoint(cx + 7.5, cy + 3.75)];
		[lens lineToPoint:NSMakePoint(cx + 3.5, cy + 1.25)];
		[lens closePath];
		[lens fill];
	} else {
		const CGFloat d = 4.5;
		[path moveToPoint:NSMakePoint(cx - d, cy - d)];
		[path lineToPoint:NSMakePoint(cx + d, cy + d)];
		[path moveToPoint:NSMakePoint(cx - d, cy + d)];
		[path lineToPoint:NSMakePoint(cx + d, cy - d)];
	}
	[path stroke];
}

static void MCDrawPill(NSRect r, NSColor *fill, NSString *text, NSDictionary *attrs) {
	CGFloat radius = r.size.height / 2;
	[fill setFill];
	[[NSBezierPath bezierPathWithRoundedRect:r xRadius:radius yRadius:radius] fill];
	NSSize ts = [text sizeWithAttributes:attrs];
	NSPoint p = NSMakePoint(r.origin.x + (r.size.width - ts.width) / 2, r.origin.y + (r.size.height - ts.height) / 2);
	[text drawAtPoint:p withAttributes:attrs];
}

// MCDeliver는 얼린 그림에서 선택 영역을 잘라 sRGB RGBA(알파 255, 위 줄부터)로 바꾼 뒤 Go에 넘긴다.
static void MCDeliver(MCDisplay *d, MCSelection sel, uint64_t gen) {
	CGImageRef sub = CGImageCreateWithImageInRect(d.image, CGRectMake(sel.px, sel.py, sel.pw, sel.ph));
	if (sub == NULL) {
		maccaptureGoFail(gen, (char *)"cannot cut the selected area from the frozen screen");
		return;
	}
	size_t w = (size_t)sel.pw, h = (size_t)sel.ph, stride = w * 4;
	unsigned char *buf = calloc(h, stride);
	if (buf == NULL) {
		CGImageRelease(sub);
		maccaptureGoFail(gen, (char *)"out of memory");
		return;
	}
	CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGContextRef ctx = CGBitmapContextCreate(buf, w, h, 8, stride, cs,
	                                         kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
	CGColorSpaceRelease(cs);
	if (ctx == NULL) {
		CGImageRelease(sub);
		free(buf);
		maccaptureGoFail(gen, (char *)"cannot create an sRGB bitmap");
		return;
	}
	// 검정 위에 그려 투명한 곳이 없게 한다. 색은 그림의 색 공간에서 sRGB로 바뀐다.
	CGContextSetRGBFillColor(ctx, 0, 0, 0, 1);
	CGContextFillRect(ctx, CGRectMake(0, 0, w, h));
	CGContextSetInterpolationQuality(ctx, kCGInterpolationNone);
	CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), sub);
	CGContextRelease(ctx);
	CGImageRelease(sub);
	for (size_t i = 3; i < h * stride; i += 4) {
		buf[i] = 255;
	}
	maccaptureGoCaptured(gen, buf, (int)w, (int)h, d.quartzBounds.origin.x, d.quartzBounds.origin.y, d.scale,
	                     sel.px, sel.py);
	free(buf);
}

@implementation MCOverlayView

- (instancetype)initWithDisplay:(MCDisplay *)display {
	self = [super initWithFrame:NSMakeRect(0, 0, display.cocoaFrame.size.width, display.cocoaFrame.size.height)];
	if (self != nil) {
		_display = display;
		NSTrackingAreaOptions opts = NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited | NSTrackingCursorUpdate |
		                             NSTrackingActiveAlways | NSTrackingInVisibleRect;
		[self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect options:opts owner:self userInfo:nil]];
		NSDictionary *attrs = MCBadgeAttrs();
		maccaptureGoModeBarLayout(self.bounds.size.width, display.safeTop,
		                          ceil([kMCLabelScreenshot sizeWithAttributes:attrs].width),
		                          ceil([kMCLabelVideo sizeWithAttributes:attrs].width), &_bar);
		_barButtons = @[
			[[MCBarButton alloc] initWithView:self part:MCPartScreenshot],
			[[MCBarButton alloc] initWithView:self part:MCPartVideo],
			[[MCBarButton alloc] initWithView:self part:MCPartClose],
		];
	}
	return self;
}

- (BOOL)isFlipped {
	return YES;
}
- (BOOL)isOpaque {
	return YES;
}
- (BOOL)acceptsFirstResponder {
	return YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
	return YES;
}

// 커서 영역은 서로 겹치지 않게 막대와 그 둘레로 나눈다. 드래그하는 동안에는 막대가 없으므로 전체가 십자다.
- (void)resetCursorRects {
	if (gCursor == nil) {
		return;
	}
	NSRect b = self.bounds;
	if (gDragging) {
		[self addCursorRect:b cursor:gCursor];
		return;
	}
	NSRect bar = MCNSRect(_bar.bar);
	[self addCursorRect:bar cursor:NSCursor.arrowCursor];
	[self addCursorRect:NSMakeRect(0, 0, b.size.width, NSMinY(bar)) cursor:gCursor];
	[self addCursorRect:NSMakeRect(0, NSMaxY(bar), b.size.width, NSMaxY(b) - NSMaxY(bar)) cursor:gCursor];
	[self addCursorRect:NSMakeRect(0, NSMinY(bar), NSMinX(bar), bar.size.height) cursor:gCursor];
	[self addCursorRect:NSMakeRect(NSMaxX(bar), NSMinY(bar), NSMaxX(b) - NSMaxX(bar), bar.size.height) cursor:gCursor];
}

- (int)partAt:(NSPoint)p {
	return maccaptureGoModeBarHit(&_bar, p.x, p.y);
}

- (NSCursor *)cursorAt:(NSPoint)p {
	return !gDragging && [self partAt:p] != MCPartNone ? NSCursor.arrowCursor : gCursor;
}

- (void)setPointed:(int)part {
	if (part != _pointed) {
		_pointed = part;
		[self refreshBar];
	}
}

- (void)pointerAt:(NSPoint)p {
	[[self cursorAt:p] set];
	if (gGen == 0 || gDragging) {
		return;
	}
	int part = [self partAt:p];
	[self setPointed:part == MCPartBar ? MCPartNone : part];
}

- (void)cursorUpdate:(NSEvent *)event {
	[[self cursorAt:[self convertPoint:event.locationInWindow fromView:nil]] set];
}
- (void)mouseEntered:(NSEvent *)event {
	[self pointerAt:[self convertPoint:event.locationInWindow fromView:nil]];
}
- (void)mouseMoved:(NSEvent *)event {
	[self pointerAt:[self convertPoint:event.locationInWindow fromView:nil]];
}
- (void)mouseExited:(NSEvent *)event {
	if (gGen != 0 && !gDragging) {
		[self setPointed:MCPartNone];
	}
}

- (NSString *)hintText {
	return [NSString stringWithUTF8String:_state.hint];
}

- (NSRect)hintRect {
	NSSize ts = [[self hintText] sizeWithAttributes:MCHintAttrs()];
	CGFloat w = ceil(ts.width) + kMCHintPadX;
	CGFloat h = MAX(ceil(ts.height) + kMCHintPadY, kMCHintMinH);
	double x = 0, y = 0;
	maccaptureGoHintOrigin(&_bar, w, &x, &y);
	return NSMakeRect(x, y, w, h);
}

// refreshBar는 문구에 따라 달라지는 안내 알약의 앞 너비와 새 너비를 함께 다시 그린다.
- (void)refreshBar {
	NSRect old = [self hintRect];
	maccaptureGoBarState(gGen, _pointed, &_state);
	[self setNeedsDisplayInRect:NSUnionRect(MCNSRect(_bar.bar), NSUnionRect(old, [self hintRect]))];
}

// hideBar는 드래그를 시작할 때 막대와 안내 알약을 지운다.
- (void)hideBar {
	_pointed = MCPartNone;
	[self refreshBar];
	[self.window invalidateCursorRectsForView:self];
}

- (BOOL)partEnabled:(int)part {
	return part != MCPartVideo || _state.videoAvailable;
}

- (BOOL)partSelected:(int)part {
	return part == (_state.mode == MCModeVideo ? MCPartVideo : MCPartScreenshot);
}

- (NSRect)partRect:(int)part {
	return MCNSRect(part == MCPartScreenshot ? _bar.screenshot : part == MCPartVideo ? _bar.video : _bar.close);
}

- (void)drawButton:(int)part label:(NSString *)label {
	NSRect r = [self partRect:part];
	BOOL enabled = [self partEnabled:part], selected = [self partSelected:part];
	uint32_t fg = kMCColText;
	if (!enabled) {
		fg = kMCColDisabled;
	} else if (selected) {
		fg = kMCColTextOn;
		MCFillRound(r, kMCBarBtnRadius, kMCColSelected);
	} else if (_pointed == part) {
		MCFillRound(r, kMCBarBtnRadius, kMCColHover);
	}
	NSColor *color = MCColor(fg, 1);
	if (label == nil) {
		MCDrawIcon(part, NSMidX(r), NSMidY(r), color);
		return;
	}
	MCDrawIcon(part, NSMinX(r) + MCBarBtnPadX + MCBarIconSize / 2.0, NSMidY(r), color);
	NSDictionary *attrs = @{NSFontAttributeName : MCPillFont(), NSForegroundColorAttributeName : color};
	CGFloat h = [label sizeWithAttributes:attrs].height;
	[label drawAtPoint:NSMakePoint(NSMinX(r) + MCBarBtnPadX + MCBarIconSize + MCBarIconGap, NSMidY(r) - h / 2)
	    withAttributes:attrs];
}

- (void)drawBar {
	NSRect bar = MCNSRect(_bar.bar);
	MCFillRound(bar, kMCBarRadius, kMCColBarBorder);
	MCFillRound(NSInsetRect(bar, kMCBarBorder, kMCBarBorder), kMCBarRadius - kMCBarBorder, kMCColBarBg);
	[self drawButton:MCPartScreenshot label:kMCLabelScreenshot];
	[self drawButton:MCPartVideo label:kMCLabelVideo];
	[self drawButton:MCPartClose label:nil];
	[MCColor(kMCColBarBorder, 1) setFill];
	NSRectFill(MCNSRect(_bar.sep));
}

// drawHint는 막대 아래에 테두리를 두른 안내 알약을 그린다.
- (void)drawHint {
	NSRect r = [self hintRect];
	MCFillRound(r, r.size.height / 2, kMCColBarBorder);
	MCDrawPill(NSInsetRect(r, kMCBarBorder, kMCBarBorder), MCColor(0x0F172A, 1), [self hintText], MCHintAttrs());
}

// 막대가 보이는 동안에만 VoiceOver에 단추를 알린다.
- (NSArray *)accessibilityChildren {
	return gGen != 0 && !gDragging ? _barButtons : @[];
}

- (void)drawRect:(NSRect)dirtyRect {
	NSRect b = self.bounds;
	NSImage *img = self.display.nsImage;
	NSDictionary *hints = @{NSImageHintInterpolation : @(NSImageInterpolationNone)};
	[img drawInRect:b
	           fromRect:NSZeroRect
	          operation:NSCompositingOperationCopy
	           fraction:1
	     respectFlipped:YES
	              hints:hints];
	// 얼린 화면을 50% 어둡게 덮는다.
	[[NSColor colorWithWhite:0 alpha:0.5] setFill];
	NSRectFillUsingOperation(dirtyRect, NSCompositingOperationSourceOver);

	if (gDragging && gDragView == self && gSel.pw > 0 && gSel.ph > 0) {
		NSRect sel = NSMakeRect(gSel.x, gSel.y, gSel.w, gSel.h);
		// 선택 안쪽은 원래 밝기로 다시 그린다.
		[NSGraphicsContext saveGraphicsState];
		NSRectClip(sel);
		[img drawInRect:b
		           fromRect:NSZeroRect
		          operation:NSCompositingOperationCopy
		           fraction:1
		     respectFlipped:YES
		              hints:hints];
		[NSGraphicsContext restoreGraphicsState];

		// 테두리는 선택 바깥에 붙여 그린다. 안쪽 고리는 2pt #38BDF8, 바깥 고리는 1pt #0F172A다.
		NSBezierPath *inner = [NSBezierPath bezierPathWithRect:NSInsetRect(sel, -1, -1)];
		inner.lineWidth = 2;
		[MCColor(0x38BDF8, 1) setStroke];
		[inner stroke];
		NSBezierPath *outer = [NSBezierPath bezierPathWithRect:NSInsetRect(sel, -2.5, -2.5)];
		outer.lineWidth = 1;
		[MCColor(0x0F172A, 1) setStroke];
		[outer stroke];

		if (gBadgeText != nil) {
			MCDrawPill(gBadgeRect, MCColor(0x0F172A, 1), gBadgeText, MCBadgeAttrs());
		}
	}

	if (!gDragging) {
		[self drawBar];
		[self drawHint];
	}
}

- (void)mouseDown:(NSEvent *)event {
	if (gGen == 0 || gDragging) {
		return;
	}
	NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
	int part = [self partAt:p];
	if (part != MCPartNone) {
		MCPress(part);
		return;
	}
	gDragging = YES;
	gDragView = self;
	gDragStart = p;
	[gCursor set];
	memset(&gSel, 0, sizeof(gSel));
	gBadgeText = nil;
	gBadgeRect = NSZeroRect;
	gDecoRect = NSZeroRect;
	for (MCOverlayWindow *w in gWindows) {
		[(MCOverlayView *)w.contentView hideBar];
	}
}

// 막대를 누른 채로 끌면 드래그가 아니므로 마우스가 움직인 것으로만 처리한다.
- (void)mouseDragged:(NSEvent *)event {
	NSPoint p = [self convertPoint:event.locationInWindow fromView:nil];
	[self pointerAt:p];
	if (gGen == 0 || !gDragging || gDragView != self) {
		return;
	}
	MCUpdateSelection(self, p);
}

- (void)mouseUp:(NSEvent *)event {
	if (gGen == 0 || !gDragging || gDragView != self) {
		return;
	}
	MCUpdateSelection(self, [self convertPoint:event.locationInWindow fromView:nil]);
	uint64_t gen = gGen;
	MCSelection sel = gSel;
	gDragging = NO;
	if (!sel.valid) {
		maccaptureGoCancel(gen);
		return;
	}
	if (sel.mode == MCModeVideo) {
		CGPoint origin = self.display.quartzBounds.origin;
		maccaptureGoRegion(gen, self.display.displayID, origin.x, origin.y, self.display.scale, sel.px, sel.py, sel.pw,
		                   sel.ph);
		return;
	}
	MCDeliver(self.display, sel, gen);
}

- (void)rightMouseDown:(NSEvent *)event {
	if (gGen == 0) {
		return;
	}
	maccaptureGoCancel(gGen);
}

// 단축키(S, V, Esc)만 처리하고 다른 키는 조용히 버린다. 위로 넘기면 처리하지 않은 키마다 경고음이 난다. 드래그하는
// 동안에는 막대가 없으므로 Esc만 듣는다.
- (void)keyDown:(NSEvent *)event {
	const NSEventModifierFlags mods = NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption;
	if (event.modifierFlags & mods) {
		return;
	}
	int part = maccaptureGoKeyPart(event.keyCode);
	if (part == MCPartNone || (gDragging && part != MCPartClose)) {
		return;
	}
	MCPress(part);
}

@end

@implementation MCBarButton {
	__weak MCOverlayView *_view;
	int _part;
}

- (instancetype)initWithView:(MCOverlayView *)view part:(int)part {
	self = [super init];
	if (self != nil) {
		_view = view;
		_part = part;
		self.accessibilityParent = view;
		self.accessibilityRole = part == MCPartClose ? NSAccessibilityButtonRole : NSAccessibilityRadioButtonRole;
		self.accessibilityLabel = part == MCPartScreenshot ? kMCLabelScreenshot
		                          : part == MCPartVideo    ? kMCLabelVideo
		                                                   : kMCLabelClose;
	}
	return self;
}

- (NSRect)accessibilityFrame {
	MCOverlayView *v = _view;
	if (v.window == nil) {
		return NSZeroRect;
	}
	return [v.window convertRectToScreen:[v convertRect:[v partRect:_part] toView:nil]];
}

// 라디오 단추의 값 1은 선택됨을 뜻한다.
- (id)accessibilityValue {
	return _part == MCPartClose ? nil : @([_view partSelected:_part] ? 1 : 0);
}

- (BOOL)isAccessibilityEnabled {
	return [_view partEnabled:_part];
}

- (NSString *)accessibilityHelp {
	MCBarState st;
	maccaptureGoBarState(gGen, _part, &st);
	return [NSString stringWithUTF8String:st.hint];
}

- (BOOL)accessibilityPerformPress {
	if (gGen == 0 || gDragging || ![self isAccessibilityEnabled]) {
		return NO;
	}
	MCPress(_part);
	return YES;
}

@end

int maccapture_preflight(void) {
	return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

void maccapture_request_access(void) {
	CGRequestScreenCaptureAccess();
}

static NSBitmapImageRep *MCCursorRep(const unsigned char *pix, int pixels, int points) {
	NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL
	                                                                 pixelsWide:pixels
	                                                                 pixelsHigh:pixels
	                                                              bitsPerSample:8
	                                                            samplesPerPixel:4
	                                                                   hasAlpha:YES
	                                                                   isPlanar:NO
	                                                             colorSpaceName:NSDeviceRGBColorSpace
	                                                                bytesPerRow:(NSInteger)pixels * 4
	                                                               bitsPerPixel:32];
	if (rep == nil) {
		return nil;
	}
	memcpy(rep.bitmapData, pix, (size_t)pixels * (size_t)pixels * 4);
	NSBitmapImageRep *srgb = [rep bitmapImageRepByRetaggingWithColorSpace:NSColorSpace.sRGBColorSpace];
	if (srgb != nil) {
		rep = srgb;
	}
	rep.size = NSMakeSize(points, points);
	return rep;
}

void maccapture_set_cursor(const unsigned char *pix1x, int size1x, const unsigned char *pix2x, int size2x,
                           double hotspot) {
	NSImage *img = [[NSImage alloc] initWithSize:NSMakeSize(size1x, size1x)];
	NSBitmapImageRep *rep1 = MCCursorRep(pix1x, size1x, size1x);
	NSBitmapImageRep *rep2 = MCCursorRep(pix2x, size2x, size1x);
	if (rep1 == nil) {
		return;
	}
	[img addRepresentation:rep1];
	if (rep2 != nil) {
		[img addRepresentation:rep2];
	}
	gCursor = [[NSCursor alloc] initWithImage:img hotSpot:NSMakePoint(hotspot, hotspot)];
}

uintptr_t maccapture_cursor(void) {
	return (uintptr_t)(__bridge void *)gCursor;
}

// MCCollectDisplays는 화면 정보를 NSScreen.screens 순서로 모은다. 메인 스레드에서 부른다.
static NSMutableArray<MCDisplay *> *MCCollectDisplays(void) {
	NSMutableArray<MCDisplay *> *displays = [NSMutableArray array];
	for (NSScreen *screen in NSScreen.screens) {
		NSNumber *num = screen.deviceDescription[@"NSScreenNumber"];
		if (num == nil) {
			continue;
		}
		MCDisplay *d = [MCDisplay new];
		d.displayID = num.unsignedIntValue;
		d.cocoaFrame = screen.frame;
		d.quartzBounds = CGDisplayBounds(d.displayID);
		d.scale = screen.backingScaleFactor > 0 ? screen.backingScaleFactor : 1;
		d.safeTop = screen.safeAreaInsets.top;
		[displays addObject:d];
	}
	return displays;
}

// MCDisplaysAreCurrent는 화면을 얼릴 때 모은 화면 정보가 지금 화면 구성과 같은지 알려 준다.
static BOOL MCDisplaysAreCurrent(NSArray<MCDisplay *> *displays) {
	NSArray<MCDisplay *> *now = MCCollectDisplays();
	if (now.count != displays.count) {
		return NO;
	}
	for (NSUInteger i = 0; i < now.count; i++) {
		MCDisplay *a = displays[i], *b = now[i];
		if (a.displayID != b.displayID || a.scale != b.scale || !NSEqualRects(a.cocoaFrame, b.cocoaFrame)) {
			return NO;
		}
	}
	return YES;
}

static void MCStopWatchingScreens(void) {
	if (gScreenObserver != nil) {
		[NSNotificationCenter.defaultCenter removeObserver:gScreenObserver];
		gScreenObserver = nil;
	}
}

// MCWatchScreens는 오버레이가 열려 있는 동안 모니터를 뽑거나 해상도를 바꾸면 캡처를 취소하게 한다. 오버레이와 얼린
// 그림은 예전 화면 구성에 맞춰져 있기 때문이다. 이 알림은 Dock 크기만 바뀌어도 오므로 구성을 견주어 본다.
static void MCWatchScreens(uint64_t gen, NSArray<MCDisplay *> *displays) {
	MCStopWatchingScreens();
	gScreenObserver = [NSNotificationCenter.defaultCenter
	    addObserverForName:NSApplicationDidChangeScreenParametersNotification
	                object:nil
	                 queue:nil
	            usingBlock:^(NSNotification *note) {
		            if (gGen == gen && !MCDisplaysAreCurrent(displays)) {
			            maccaptureGoCancel(gen);
		            }
	            }];
}

static void MCShowOverlays(uint64_t gen, NSArray<MCDisplay *> *displays) {
	NSMutableArray<MCOverlayWindow *> *windows = [NSMutableArray arrayWithCapacity:displays.count];
	for (MCDisplay *d in displays) {
		d.nsImage = [[NSImage alloc] initWithCGImage:d.image size:d.cocoaFrame.size];
		MCOverlayWindow *w =
		    [[MCOverlayWindow alloc] initWithContentRect:d.cocoaFrame
		                                       styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
		                                         backing:NSBackingStoreBuffered
		                                           defer:NO];
		w.releasedWhenClosed = NO;
		w.hidesOnDeactivate = NO;
		w.becomesKeyOnlyIfNeeded = NO;
		w.level = NSScreenSaverWindowLevel;
		w.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary |
		                       NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorIgnoresCycle;
		w.hasShadow = NO;
		w.opaque = YES;
		w.backgroundColor = NSColor.blackColor;
		w.acceptsMouseMovedEvents = YES;
		w.animationBehavior = NSWindowAnimationBehaviorNone;
		MCOverlayView *v = [[MCOverlayView alloc] initWithDisplay:d];
		w.contentView = v;
		[w setFrame:d.cocoaFrame display:NO];
		[w makeFirstResponder:v];
		[windows addObject:w];
	}

	gWindows = windows;
	gGen = gen;
	gDragging = NO;
	gDragView = nil;
	memset(&gSel, 0, sizeof(gSel));
	gBadgeText = nil;
	gBadgeRect = NSZeroRect;
	gDecoRect = NSZeroRect;
	MCRefreshBars();

	// 앱을 앞으로 가져와 십자 커서를 정할 수 있게 하고, 마우스가 있는 화면의 오버레이를 키 창으로 만들어 Esc 키를
	// 받게 한다. 취소하면 돌려줄 수 있게 지금 앞에 있는 앱을 기억해 둔다.
	NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
	gPrevApp = (front != nil && front.processIdentifier != getpid()) ? front : nil;
	[NSApp activate];
	for (MCOverlayWindow *w in windows) {
		[w orderFrontRegardless];
	}
	MCOverlayView *v = MCViewUnderMouse();
	[v.window makeKeyWindow];
	[[v cursorAt:[v convertPoint:v.window.mouseLocationOutsideOfEventStream fromView:nil]] set];
	MCWatchScreens(gen, displays);
}

#ifdef MACCAPTURE_GUITEST
// gTestRestoreFocus는 오버레이를 마지막으로 닫을 때 받은 restoreFocus다. 아직 닫은 적이 없으면 -1이다.
static int gTestRestoreFocus = -1;

int maccapture_guitest_restore_focus(void) {
	return gTestRestoreFocus;
}
#endif

void maccapture_close_overlays(int restoreFocus) {
	MCStopWatchingScreens();
	NSRunningApplication *prev = gPrevApp;
	gPrevApp = nil;
	NSArray<MCOverlayWindow *> *old = gWindows;
	gWindows = nil;
	gGen = 0;
	gDragging = NO;
	gDragView = nil;
	gBadgeText = nil;
	if (old.count == 0) {
		return;
	}
#ifdef MACCAPTURE_GUITEST
	gTestRestoreFocus = restoreFocus;
#endif
	for (MCOverlayWindow *w in old) {
		[w orderOut:nil];
	}
	[[NSCursor arrowCursor] set];
	if (restoreFocus && prev != nil && !prev.terminated) {
		[NSApp yieldActivationToApplication:prev];
		[prev activateFromApplication:NSRunningApplication.currentApplication options:0];
	}
	// 이 함수는 오버레이 뷰의 이벤트 처리 도중에도 불린다. 창과 뷰는 지금 이벤트가 끝난 뒤에 놓아준다.
	dispatch_async(dispatch_get_main_queue(), ^{
	  for (MCOverlayWindow *w in old) {
		  [w close];
	  }
	});
}

// MCFreezeFinished는 메인 스레드에서 얼리기 결과를 Go에 알리고, Go가 원하면 오버레이를 띄운다. 이미 끝난 얼리기의
// 늦은 결과와 시간 초과는 버린다. 오버레이가 뜬 뒤에 온 시간 초과가 세션만 끝내 창이 남는 일도 이 검사가 막는다.
static void MCFreezeFinished(uint64_t gen, NSArray<MCDisplay *> *displays, NSString *error) {
	if (gFreezeGen != gen) {
		return;
	}
	gFreezeGen = 0;
	if (error == nil && !MCDisplaysAreCurrent(displays)) {
		error = @"the display setup changed";
	}
	if (error != nil) {
		maccaptureGoFreezeDone(gen, 0, (char *)error.UTF8String);
		return;
	}
	if (maccaptureGoFreezeDone(gen, 1, NULL) == 0) {
		return;
	}
	MCShowOverlays(gen, displays);
}

static void MCFreezeFailed(uint64_t gen, NSString *error) {
	dispatch_async(dispatch_get_main_queue(), ^{
	  MCFreezeFinished(gen, nil, error);
	});
}

// MCFreezeBegin은 세션 gen의 화면 얼리기를 시작했다고 적고, timeoutSec 안에 끝나지 않으면 실패로 끝내게 한다.
// 메인 스레드에서 부른다.
static void MCFreezeBegin(uint64_t gen, double timeoutSec) {
	gFreezeGen = gen;
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(timeoutSec * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
	  MCFreezeFinished(gen, nil, @"macOS did not respond in time");
	});
}

void maccapture_freeze(uint64_t gen) {
	MCFreezeBegin(gen, kMCFreezeTimeoutSec);
	// 화면 정보는 메인 스레드에서 미리 모은다.
	NSMutableArray<MCDisplay *> *displays = MCCollectDisplays();
	if (displays.count == 0) {
		MCFreezeFailed(gen, @"no display found");
		return;
	}

	[SCShareableContent getShareableContentWithCompletionHandler:^(SCShareableContent *content, NSError *error) {
	  if (content == nil) {
		  MCFreezeFailed(gen, error.localizedDescription ?: @"cannot list displays");
		  return;
	  }
	  pid_t pid = getpid();
	  SCRunningApplication *me = nil;
	  for (SCRunningApplication *app in content.applications) {
		  if (app.processID == pid) {
			  me = app;
			  break;
		  }
	  }

	  dispatch_group_t group = dispatch_group_create();
	  NSObject *lock = [NSObject new];
	  __block NSString *firstError = nil;
	  for (MCDisplay *d in displays) {
		  SCDisplay *scd = nil;
		  for (SCDisplay *candidate in content.displays) {
			  if (candidate.displayID == d.displayID) {
				  scd = candidate;
				  break;
			  }
		  }
		  if (scd == nil) {
			  @synchronized(lock) {
				  if (firstError == nil) {
					  firstError = @"a display is not available for capture";
				  }
			  }
			  continue;
		  }
		  // 이 앱의 창을 빼고 찍는다. 이미 떠 있는 캡처 창은 얼린 그림에 들어가지 않는다.
		  SCContentFilter *filter =
		      me != nil ? [[SCContentFilter alloc] initWithDisplay:scd excludingApplications:@[ me ] exceptingWindows:@[]]
		                : [[SCContentFilter alloc] initWithDisplay:scd excludingWindows:@[]];
		  SCStreamConfiguration *config = [SCStreamConfiguration new];
		  config.width = (size_t)llround(d.cocoaFrame.size.width * d.scale);
		  config.height = (size_t)llround(d.cocoaFrame.size.height * d.scale);
		  config.showsCursor = NO;
		  config.captureResolution = SCCaptureResolutionBest;

		  dispatch_group_enter(group);
		  [SCScreenshotManager captureImageWithFilter:filter
		                                configuration:config
		                            completionHandler:^(CGImageRef image, NSError *captureError) {
		                              @synchronized(lock) {
			                              if (image != NULL) {
				                              [d setFrozenImage:image];
			                              } else if (firstError == nil) {
				                              firstError = captureError.localizedDescription ?: @"cannot capture a display";
			                              }
		                              }
		                              dispatch_group_leave(group);
		                            }];
	  }
	  dispatch_group_notify(group, dispatch_get_main_queue(), ^{
	    NSString *err;
	    @synchronized(lock) {
		    err = firstError;
	    }
	    MCFreezeFinished(gen, displays, err);
	  });
	}];
}

#ifdef MACCAPTURE_GUITEST
// 화면 테스트(빌드 태그 guitest)에서만 들어간다. 화면 기록 권한 없이 오버레이를 시험하도록 테스트가 넘긴 그림을
// 얼린 화면으로 쓴다. 번호는 NSScreen.screens 순서다.
static NSMutableDictionary<NSNumber *, id> *gTestFrozen;

void maccapture_guitest_set_frozen(int index, const uint8_t *rgba, int width, int height) {
	if (gTestFrozen == nil) {
		gTestFrozen = [NSMutableDictionary dictionary];
	}
	NSData *data = [NSData dataWithBytes:rgba length:(NSUInteger)width * (NSUInteger)height * 4];
	CGDataProviderRef provider = CGDataProviderCreateWithCFData((__bridge CFDataRef)data);
	CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGImageRef img = CGImageCreate((size_t)width, (size_t)height, 8, 32, (size_t)width * 4, cs,
	                               kCGImageAlphaNoneSkipLast | kCGBitmapByteOrder32Big, provider, NULL, false,
	                               kCGRenderingIntentDefault);
	CGColorSpaceRelease(cs);
	CGDataProviderRelease(provider);
	if (img == NULL) {
		[gTestFrozen removeObjectForKey:@(index)];
		return;
	}
	gTestFrozen[@(index)] = (__bridge_transfer id)img;
}

void maccapture_guitest_clear_frozen(void) {
	[gTestFrozen removeAllObjects];
}

void maccapture_guitest_freeze(uint64_t gen, double timeoutSec, int noReply) {
	MCFreezeBegin(gen, timeoutSec);
	if (noReply) {
		return;
	}
	NSMutableArray<MCDisplay *> *displays = MCCollectDisplays();
	for (NSUInteger i = 0; i < displays.count; i++) {
		id img = gTestFrozen[@(i)];
		if (img == nil) {
			MCFreezeFailed(gen, [NSString stringWithFormat:@"no test image for screen %lu", (unsigned long)i]);
			return;
		}
		[displays[i] setFrozenImage:(__bridge CGImageRef)img];
	}
	// 실제 얼리기처럼 다음 실행 루프 차례에 끝낸다.
	dispatch_async(dispatch_get_main_queue(), ^{
	  MCFreezeFinished(gen, displays, nil);
	});
}

void maccapture_guitest_screens_changed(int changed) {
	if (changed) {
		((MCOverlayView *)gWindows.firstObject.contentView).display.cocoaFrame = NSMakeRect(0, 0, 1, 1);
	}
	[NSNotificationCenter.defaultCenter postNotificationName:NSApplicationDidChangeScreenParametersNotification
	                                                  object:NSApp];
}

static MCOverlayView *MCTestView(int index) {
	return (MCOverlayView *)gWindows[(NSUInteger)index].contentView;
}

@interface MCOverlayView (GUITest)
- (MCModeBarLayout)testLayout;
@end

@implementation MCOverlayView (GUITest)
- (MCModeBarLayout)testLayout {
	return _bar;
}
@end

void maccapture_guitest_layout(int index, MCModeBarLayout *out) {
	*out = [MCTestView(index) testLayout];
}

int maccapture_guitest_pointer(int index, double x, double y) {
	MCOverlayView *v = MCTestView(index);
	[v pointerAt:NSMakePoint(x, y)];
	return [v cursorAt:NSMakePoint(x, y)] == NSCursor.arrowCursor ? 1 : 0;
}

int maccapture_guitest_ax(int index, MCAXInfo *out, int max) {
	NSArray *children = MCTestView(index).accessibilityChildren;
	int n = MIN((int)children.count, max);
	for (int i = 0; i < n; i++) {
		MCBarButton *b = children[(NSUInteger)i];
		memset(&out[i], 0, sizeof(out[i]));
		strlcpy(out[i].role, b.accessibilityRole.UTF8String, sizeof(out[i].role));
		strlcpy(out[i].label, b.accessibilityLabel.UTF8String, sizeof(out[i].label));
		strlcpy(out[i].help, b.accessibilityHelp.UTF8String, sizeof(out[i].help));
		id value = b.accessibilityValue;
		out[i].value = value != nil ? [value intValue] : -1;
		out[i].enabled = b.isAccessibilityEnabled ? 1 : 0;
		NSRect f = b.accessibilityFrame;
		out[i].frame = (MCRect){f.origin.x, f.origin.y, f.size.width, f.size.height};
	}
	return n;
}

int maccapture_guitest_ax_press(int index, int child) {
	return [MCTestView(index).accessibilityChildren[(NSUInteger)child] accessibilityPerformPress] ? 1 : 0;
}
#endif
