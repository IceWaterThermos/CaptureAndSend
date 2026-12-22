// 캡처 창의 AppKit 부분이다. 창 상태와 판단은 Go가 맡고, 이 파일은 창을 만들고 이벤트를 Go에 넘기고
// Go가 정한 대로 그린다. 모든 함수와 메서드는 메인 스레드에서 돈다.
#import <Cocoa/Cocoa.h>
#import <QuartzCore/QuartzCore.h>

#include "window_darwin.h"
#include "_cgo_export.h"

// 창 모서리 반지름(포인트). 작은 둥근 모서리다.
static const CGFloat kCornerRadius = 4.0;
// 툴팁 안쪽 여백(포인트)과 모서리 반지름.
static const CGFloat kTipPadX = 6.0;
static const CGFloat kTipPadY = 3.0;
static const CGFloat kTipRadius = 4.0;

static NSMutableDictionary<NSNumber *, NSPanel *> *gPanels;
static NSPanel *gTipPanel;
static NSTextField *gTipLabel;
static uintptr_t gTipOwner;

// 주 화면(NSScreen.screens[0]) 높이. Quartz 좌표와 Cocoa 좌표를 바꿀 때 쓴다.
static CGFloat primaryHeight(void) {
	NSArray<NSScreen *> *screens = [NSScreen screens];
	return screens.count > 0 ? screens[0].frame.size.height : 0;
}

static NSRect cocoaFromQuartz(MVRect r) {
	return NSMakeRect(r.x, primaryHeight() - r.y - r.h, r.w, r.h);
}

static MVRect quartzFromCocoa(NSRect r) {
	MVRect q = {r.origin.x, primaryHeight() - r.origin.y - r.size.height, r.size.width, r.size.height};
	return q;
}

static NSColor *colorFromHex(uint32_t c) {
	return [NSColor colorWithSRGBRed:((c >> 16) & 0xff) / 255.0
	                           green:((c >> 8) & 0xff) / 255.0
	                            blue:(c & 0xff) / 255.0
	                           alpha:1.0];
}

// imageFromRGBA는 위 줄부터 놓인 RGBA 픽셀(알파 무시)을 복사해 sRGB CGImage를 만든다.
static CGImageRef imageFromRGBA(const uint8_t *rgba, int w, int h) {
	if (rgba == NULL || w <= 0 || h <= 0) {
		return NULL;
	}
	CFDataRef data = CFDataCreate(NULL, rgba, (CFIndex)w * h * 4);
	if (data == NULL) {
		return NULL;
	}
	CGDataProviderRef provider = CGDataProviderCreateWithCFData(data);
	CFRelease(data);
	if (provider == NULL) {
		return NULL;
	}
	CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGImageRef image = CGImageCreate(w, h, 8, 32, (size_t)w * 4, space,
	                                 kCGImageAlphaNoneSkipLast | kCGBitmapByteOrderDefault,
	                                 provider, NULL, false, kCGRenderingIntentDefault);
	CGColorSpaceRelease(space);
	CGDataProviderRelease(provider);
	return image;
}

// drawImageFlipped는 y가 아래로 커지는 뷰에서 그림이 뒤집히지 않게 r에 그린다.
static void drawImageFlipped(CGContextRef ctx, CGImageRef image, CGRect r, CGInterpolationQuality quality) {
	CGContextSaveGState(ctx);
	CGContextTranslateCTM(ctx, r.origin.x, r.origin.y + r.size.height);
	CGContextScaleCTM(ctx, 1, -1);
	CGContextSetInterpolationQuality(ctx, quality);
	CGContextDrawImage(ctx, CGRectMake(0, 0, r.size.width, r.size.height), image);
	CGContextRestoreGState(ctx);
}

// screenMouse는 지금 마우스 위치를 Quartz 전역 좌표로 돌려준다.
static void screenMouse(double *x, double *y) {
	NSPoint m = [NSEvent mouseLocation];
	*x = m.x;
	*y = primaryHeight() - m.y;
}

static NSCursor *privateCursor(NSString *name) {
	SEL sel = NSSelectorFromString(name);
	if (![NSCursor respondsToSelector:sel]) {
		return nil;
	}
	NSCursor *(*fn)(id, SEL) = (NSCursor * (*)(id, SEL))[NSCursor methodForSelector:sel];
	return fn([NSCursor class], sel);
}

static NSCursor *cursorForKind(int kind) {
	if (kind < MVEdgeLeft || kind > MVEdgeBottomRight) {
		return [NSCursor arrowCursor];
	}
	// frameResizeCursorFromPosition은 macOS 15 SDK에 처음 생겼다. 그보다 옛 SDK로 빌드하면 아래 macOS 14 경로만 쓴다.
#if defined(__MAC_15_0) && __MAC_OS_X_VERSION_MAX_ALLOWED >= __MAC_15_0
	if (@available(macOS 15.0, *)) {
		NSCursorFrameResizePosition pos;
		switch (kind) {
		case MVEdgeLeft: pos = NSCursorFrameResizePositionLeft; break;
		case MVEdgeRight: pos = NSCursorFrameResizePositionRight; break;
		case MVEdgeTop: pos = NSCursorFrameResizePositionTop; break;
		case MVEdgeBottom: pos = NSCursorFrameResizePositionBottom; break;
		case MVEdgeTopLeft: pos = NSCursorFrameResizePositionTopLeft; break;
		case MVEdgeTopRight: pos = NSCursorFrameResizePositionTopRight; break;
		case MVEdgeBottomLeft: pos = NSCursorFrameResizePositionBottomLeft; break;
		default: pos = NSCursorFrameResizePositionBottomRight; break;
		}
		return [NSCursor frameResizeCursorFromPosition:pos inDirections:NSCursorFrameResizeDirectionsAll];
	}
#endif
	// macOS 14에는 대각선 크기 조절 커서의 공개 API가 없어 시스템 내부 커서를 찾고, 없으면 십자 커서를 쓴다.
	NSCursor *c = nil;
	switch (kind) {
	case MVEdgeLeft:
	case MVEdgeRight:
		return [NSCursor resizeLeftRightCursor];
	case MVEdgeTop:
	case MVEdgeBottom:
		return [NSCursor resizeUpDownCursor];
	case MVEdgeTopLeft:
	case MVEdgeBottomRight:
		c = privateCursor(@"_windowResizeNorthWestSouthEastCursor");
		break;
	default:
		c = privateCursor(@"_windowResizeNorthEastSouthWestCursor");
		break;
	}
	return c != nil ? c : [NSCursor crosshairCursor];
}

@interface MVPanel : NSPanel
@property(nonatomic) uintptr_t handle;
// closing은 windowWillClose:가 한 번 불린 뒤 참이다. 같은 창을 두 번 닫지 않게 한다.
@property(nonatomic) BOOL closing;
@end

@implementation MVPanel
// 테두리 없는 창도 눌렀을 때 키 창이 되어 ⌘C, ⌘W를 받게 한다.
- (BOOL)canBecomeKeyWindow {
	return YES;
}
- (BOOL)canBecomeMainWindow {
	return NO;
}
@end

@interface MVView : NSView
@property(nonatomic) uintptr_t handle;
@property(nonatomic, strong) NSMutableDictionary<NSNumber *, NSTimer *> *timers;
- (instancetype)initWithFrame:(NSRect)frame handle:(uintptr_t)handle image:(CGImageRef)image;
- (CGImageRef)image;
- (void)stopAllTimers;
@end

@implementation MVView {
	CGImageRef _image;
	NSTrackingArea *_tracking;
}

- (instancetype)initWithFrame:(NSRect)frame handle:(uintptr_t)handle image:(CGImageRef)image {
	self = [super initWithFrame:frame];
	if (self) {
		_handle = handle;
		_image = CGImageRetain(image);
		_timers = [NSMutableDictionary dictionary];
	}
	return self;
}

- (void)dealloc {
	CGImageRelease(_image);
}

- (CGImageRef)image {
	return _image;
}

- (BOOL)isFlipped {
	return YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
	return YES;
}
- (BOOL)acceptsFirstResponder {
	return YES;
}
- (BOOL)mouseDownCanMoveWindow {
	return NO;
}

- (void)updateTrackingAreas {
	if (_tracking != nil) {
		[self removeTrackingArea:_tracking];
	}
	_tracking = [[NSTrackingArea alloc]
	    initWithRect:NSZeroRect
	         options:NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited | NSTrackingCursorUpdate |
	                 NSTrackingActiveAlways | NSTrackingInVisibleRect
	           owner:self
	        userInfo:nil];
	[self addTrackingArea:_tracking];
	[super updateTrackingAreas];
}

- (void)drawRect:(NSRect)dirty {
	NSRect b = self.bounds;
	CGFloat scale = self.window != nil ? self.window.backingScaleFactor : 1.0;
	if (scale <= 0) {
		scale = 1.0;
	}
	MVPaint p;
	memset(&p, 0, sizeof p);
	macviewerGoPaint(self.handle, b.size.width, b.size.height, scale, &p);
	CGContextRef ctx = [NSGraphicsContext currentContext].CGContext;

	[colorFromHex(p.backdrop) setFill];
	NSRectFill(b);

	// 캡션 막대(바탕, 강조선, 구분선, 버튼)는 Go가 화면 배율에 맞는 픽셀로 그린다.
	int pw = (int)lround(b.size.width * scale);
	int ph = (int)lround(p.capH * scale);
	if (pw > 0 && ph > 0) {
		uint8_t *buf = calloc((size_t)pw * ph, 4);
		if (buf != NULL) {
			macviewerGoRenderCaption(self.handle, buf, pw, ph, b.size.width, scale);
			CGImageRef cap = imageFromRGBA(buf, pw, ph);
			free(buf);
			if (cap != NULL) {
				drawImageFlipped(ctx, cap, CGRectMake(0, 0, b.size.width, p.capH), kCGInterpolationNone);
				CGImageRelease(cap);
			}
		}
	}

	if (p.title != NULL) {
		NSString *title = [NSString stringWithUTF8String:p.title];
		free(p.title);
		if (title.length > 0 && p.titleRect.w > 0) {
			NSMutableParagraphStyle *ps = [[NSMutableParagraphStyle alloc] init];
			ps.lineBreakMode = NSLineBreakByTruncatingTail;
			NSDictionary *attrs = @{
				NSFontAttributeName : [NSFont systemFontOfSize:12 weight:NSFontWeightMedium],
				NSForegroundColorAttributeName : colorFromHex(p.titleColor),
				NSParagraphStyleAttributeName : ps,
			};
			CGFloat lineH = ceil([title sizeWithAttributes:attrs].height);
			NSRect tr = NSMakeRect(p.titleRect.x, p.titleRect.y + floor((p.titleRect.h - lineH) / 2),
			                       p.titleRect.w, lineH);
			[title drawInRect:tr withAttributes:attrs];
		}
	}

	if (_image != NULL && p.image.w > 0 && p.image.h > 0) {
		drawImageFlipped(ctx, _image, CGRectMake(p.image.x, p.image.y, p.image.w, p.image.h),
		                 p.smooth ? kCGInterpolationHigh : kCGInterpolationNone);
	}

	// 왼쪽·오른쪽·아래 테두리. 위쪽은 캡션 막대 맨 위의 같은 두께 강조선이 맡는다.
	CGFloat bw = p.border;
	if (bw > 0) {
		[colorFromHex(p.borderColor) setFill];
		NSRectFill(NSMakeRect(0, 0, bw, b.size.height));
		NSRectFill(NSMakeRect(b.size.width - bw, 0, bw, b.size.height));
		NSRectFill(NSMakeRect(0, b.size.height - bw, b.size.width, bw));
	}
}

- (NSPoint)localPoint:(NSEvent *)event {
	return [self convertPoint:event.locationInWindow fromView:nil];
}

- (void)mouseDown:(NSEvent *)event {
	NSPoint p = [self localPoint:event];
	double sx, sy;
	screenMouse(&sx, &sy);
	int action = macviewerGoMouseDown(self.handle, p.x, p.y, (int)event.clickCount, sx, sy);
	if (action == MVMouseDragWindow && self.window != nil) {
		[self.window performWindowDragWithEvent:event];
	}
}

- (void)mouseDragged:(NSEvent *)event {
	double sx, sy;
	screenMouse(&sx, &sy);
	macviewerGoMouseDragged(self.handle, sx, sy);
}

- (void)mouseUp:(NSEvent *)event {
	NSPoint p = [self localPoint:event];
	macviewerGoMouseUp(self.handle, p.x, p.y);
}

- (void)mouseMoved:(NSEvent *)event {
	NSPoint p = [self localPoint:event];
	macviewerGoMouseMoved(self.handle, p.x, p.y);
}

- (void)mouseEntered:(NSEvent *)event {
	[self mouseMoved:event];
}

- (void)cursorUpdate:(NSEvent *)event {
	[self mouseMoved:event];
}

- (void)mouseExited:(NSEvent *)event {
	macviewerGoMouseExited(self.handle);
}

// commandFor는 Command만 누른 C, W를 명령으로 바꾼다. 글자가 영문이 아니면(한글 입력 등) 자판 위치로 본다.
- (int)commandFor:(NSEvent *)event {
	NSEventModifierFlags flags = event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagShift |
	                                                    NSEventModifierFlagOption | NSEventModifierFlagControl);
	if (event.type != NSEventTypeKeyDown || flags != NSEventModifierFlagCommand) {
		return 0;
	}
	NSString *chars = event.charactersIgnoringModifiers.lowercaseString;
	unichar ch = chars.length > 0 ? [chars characterAtIndex:0] : 0;
	if (ch >= 'a' && ch <= 'z') {
		if (ch == 'c') {
			return MVKeyCopy;
		}
		if (ch == 'w') {
			return MVKeyClose;
		}
		return 0;
	}
	if (event.keyCode == 8) { // kVK_ANSI_C
		return MVKeyCopy;
	}
	if (event.keyCode == 13) { // kVK_ANSI_W
		return MVKeyClose;
	}
	return 0;
}

- (BOOL)performKeyEquivalent:(NSEvent *)event {
	int cmd = [self commandFor:event];
	if (cmd != 0 && self.window.isKeyWindow) {
		macviewerGoKey(self.handle, cmd);
		return YES;
	}
	return [super performKeyEquivalent:event];
}

- (void)keyDown:(NSEvent *)event {
	int cmd = [self commandFor:event];
	if (cmd != 0) {
		macviewerGoKey(self.handle, cmd);
		return;
	}
	[super keyDown:event];
}

- (void)stopAllTimers {
	for (NSTimer *t in self.timers.allValues) {
		[t invalidate];
	}
	[self.timers removeAllObjects];
}
@end

@interface MVWindowDelegate : NSObject <NSWindowDelegate>
@end

@implementation MVWindowDelegate
- (void)windowDidBecomeKey:(NSNotification *)note {
	MVPanel *panel = note.object;
	macviewerGoFocus(panel.handle, 1);
}

- (void)windowDidResignKey:(NSNotification *)note {
	MVPanel *panel = note.object;
	macviewerGoFocus(panel.handle, 0);
}

- (void)windowDidResize:(NSNotification *)note {
	// 둥근 모서리의 그림자를 새 크기에 맞춘다.
	[(NSWindow *)note.object invalidateShadow];
}

- (void)windowDidChangeBackingProperties:(NSNotification *)note {
	[[(NSWindow *)note.object contentView] setNeedsDisplay:YES];
}

- (void)windowWillClose:(NSNotification *)note {
	MVPanel *panel = note.object;
	if (panel.closing) {
		return;
	}
	panel.closing = YES;
	uintptr_t handle = panel.handle;
	if ([panel.contentView isKindOfClass:[MVView class]]) {
		[(MVView *)panel.contentView stopAllTimers];
	}
	mvHideTooltip(handle);
	macviewerGoClosed(handle);
	// 닫기 버튼처럼 이 창의 이벤트 처리 중에 닫힐 수 있으므로, 표에서 빼는 것은 지금 이벤트가 끝난 뒤로 미룬다.
	NSNumber *key = @(handle);
	dispatch_async(dispatch_get_main_queue(), ^{
		[gPanels removeObjectForKey:key];
	});
}
@end

static MVWindowDelegate *sharedDelegate(void) {
	static MVWindowDelegate *delegate;
	if (delegate == nil) {
		delegate = [[MVWindowDelegate alloc] init];
	}
	return delegate;
}

// MVPasteboard는 복사할 클립보드다. 화면 테스트(빌드 태그 guitest)는 사용자 클립보드를 건드리지 않도록
// 이름 붙인 테스트 클립보드를 쓴다. 이름은 internal/macguitest의 MGTTestPasteboard와 같다.
static NSPasteboard *MVPasteboard(void) {
#ifdef MACVIEWER_GUITEST
	return [NSPasteboard pasteboardWithName:@"com.icewaterthermos.captureagent.guitest"];
#else
	return NSPasteboard.generalPasteboard;
#endif
}

static MVPanel *panelFor(uintptr_t handle) {
	return (MVPanel *)gPanels[@(handle)];
}

static MVView *viewFor(uintptr_t handle) {
	NSView *v = panelFor(handle).contentView;
	return [v isKindOfClass:[MVView class]] ? (MVView *)v : nil;
}

int mvCreateWindow(uintptr_t handle, const uint8_t *rgba, int pixW, int pixH, MVRect frame) {
	@autoreleasepool {
		CGImageRef image = imageFromRGBA(rgba, pixW, pixH);
		if (image == NULL) {
			return -1;
		}
		if (gPanels == nil) {
			gPanels = [NSMutableDictionary dictionary];
		}
		NSRect cf = cocoaFromQuartz(frame);
		MVPanel *panel = [[MVPanel alloc] initWithContentRect:cf
		                                            styleMask:NSWindowStyleMaskBorderless
		                                              backing:NSBackingStoreBuffered
		                                                defer:NO];
		panel.handle = handle;
		panel.releasedWhenClosed = NO;
		panel.hidesOnDeactivate = NO;
		panel.floatingPanel = NO;
		panel.becomesKeyOnlyIfNeeded = NO;
		panel.opaque = NO;
		panel.backgroundColor = [NSColor clearColor];
		panel.hasShadow = YES;
		panel.level = NSNormalWindowLevel;
		panel.movableByWindowBackground = NO;
		panel.delegate = sharedDelegate();

		MVView *view = [[MVView alloc] initWithFrame:NSMakeRect(0, 0, cf.size.width, cf.size.height)
		                                      handle:handle
		                                       image:image];
		CGImageRelease(image);
		view.wantsLayer = YES;
		view.layer.cornerRadius = kCornerRadius;
		view.layer.masksToBounds = YES;
		panel.contentView = view;
		gPanels[@(handle)] = panel;

		[panel setFrame:cf display:NO];
		[NSApp activate];
		[panel makeKeyAndOrderFront:nil];
		// 앱이 앞으로 나오지 못해도 새 창이 앞 앱의 창 뒤에 숨지 않게 한다.
		[panel orderFrontRegardless];
		[panel displayIfNeeded];
		[panel invalidateShadow];
		return 0;
	}
}

void mvCloseWindow(uintptr_t handle) {
	// 다른 데스크톱(Space)에 있어 보이지 않는 창도 닫아야 하므로 visible 대신 closing을 본다.
	MVPanel *panel = panelFor(handle);
	if (panel != nil && !panel.closing) {
		[panel close];
	}
}

void mvInvalidate(uintptr_t handle) {
	[viewFor(handle) setNeedsDisplay:YES];
}

MVRect mvGetFrame(uintptr_t handle) {
	MVPanel *panel = panelFor(handle);
	if (panel == nil) {
		MVRect zero = {0, 0, 0, 0};
		return zero;
	}
	return quartzFromCocoa(panel.frame);
}

void mvSetFrame(uintptr_t handle, MVRect frame) {
	[panelFor(handle) setFrame:cocoaFromQuartz(frame) display:YES];
}

MVRect mvVisibleFrameForRect(MVRect r) {
	NSRect cr = cocoaFromQuartz(r);
	NSScreen *best = nil;
	CGFloat bestArea = 0;
	for (NSScreen *s in [NSScreen screens]) {
		NSRect i = NSIntersectionRect(s.frame, cr);
		CGFloat area = i.size.width * i.size.height;
		if (area > bestArea) {
			bestArea = area;
			best = s;
		}
	}
	if (best == nil) {
		NSPoint c = NSMakePoint(NSMidX(cr), NSMidY(cr));
		for (NSScreen *s in [NSScreen screens]) {
			if (NSPointInRect(c, s.frame)) {
				best = s;
				break;
			}
		}
	}
	if (best == nil) {
		best = [NSScreen mainScreen];
	}
	if (best == nil) {
		MVRect zero = {0, 0, 0, 0};
		return zero;
	}
	return quartzFromCocoa(best.visibleFrame);
}

void mvSetPinned(uintptr_t handle, int pinned) {
	panelFor(handle).level = pinned ? NSFloatingWindowLevel : NSNormalWindowLevel;
}

int mvCopyImage(uintptr_t handle, double ptW, double ptH) {
	@autoreleasepool {
		MVView *view = viewFor(handle);
		if (view == nil || view.image == NULL) {
			return 0;
		}
		NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:view.image];
		rep.size = NSMakeSize(ptW, ptH);
		NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
		NSData *tiff = [rep TIFFRepresentation];
		if (png == nil || tiff == nil) {
			return 0;
		}
		NSPasteboard *pb = MVPasteboard();
		[pb clearContents];
		[pb declareTypes:@[ NSPasteboardTypePNG, NSPasteboardTypeTIFF ] owner:nil];
		BOOL okPNG = [pb setData:png forType:NSPasteboardTypePNG];
		BOOL okTIFF = [pb setData:tiff forType:NSPasteboardTypeTIFF];
		return (okPNG && okTIFF) ? 1 : 0;
	}
}

void mvStartTimer(uintptr_t handle, int timerID, double seconds) {
	MVView *view = viewFor(handle);
	if (view == nil) {
		return;
	}
	NSNumber *key = @(timerID);
	[view.timers[key] invalidate];
	__weak MVView *weakView = view;
	NSTimer *timer = [NSTimer timerWithTimeInterval:seconds
	                                        repeats:NO
	                                          block:^(NSTimer *t) {
		                                          MVView *v = weakView;
		                                          if (v == nil) {
			                                          return;
		                                          }
		                                          if (v.timers[key] == t) {
			                                          [v.timers removeObjectForKey:key];
		                                          }
		                                          macviewerGoTimer(handle, timerID);
	                                          }];
	// 창을 끄는 동안에도 돌도록 공통 모드에 넣는다.
	[[NSRunLoop mainRunLoop] addTimer:timer forMode:NSRunLoopCommonModes];
	view.timers[key] = timer;
}

void mvStopTimer(uintptr_t handle, int timerID) {
	MVView *view = viewFor(handle);
	NSNumber *key = @(timerID);
	[view.timers[key] invalidate];
	[view.timers removeObjectForKey:key];
}

static void ensureTooltip(void) {
	if (gTipPanel != nil) {
		return;
	}
	gTipPanel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, 10, 10)
	                                       styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
	                                         backing:NSBackingStoreBuffered
	                                           defer:YES];
	gTipPanel.releasedWhenClosed = NO;
	gTipPanel.hidesOnDeactivate = NO;
	gTipPanel.ignoresMouseEvents = YES;
	gTipPanel.opaque = NO;
	gTipPanel.backgroundColor = [NSColor clearColor];
	gTipPanel.hasShadow = YES;
	// 고정한 캡처 창(NSFloatingWindowLevel)보다 위에 뜬다.
	gTipPanel.level = NSPopUpMenuWindowLevel;

	NSVisualEffectView *bg = [[NSVisualEffectView alloc] initWithFrame:NSMakeRect(0, 0, 10, 10)];
	bg.material = NSVisualEffectMaterialToolTip;
	bg.state = NSVisualEffectStateActive;
	bg.wantsLayer = YES;
	bg.layer.cornerRadius = kTipRadius;
	bg.layer.masksToBounds = YES;
	gTipPanel.contentView = bg;

	gTipLabel = [NSTextField labelWithString:@""];
	gTipLabel.font = [NSFont toolTipsFontOfSize:0];
	gTipLabel.textColor = [NSColor labelColor];
	[bg addSubview:gTipLabel];
}

void mvShowTooltip(uintptr_t handle, const char *text, double x, double y) {
	MVView *view = viewFor(handle);
	if (view == nil || view.window == nil || text == NULL) {
		return;
	}
	ensureTooltip();
	gTipLabel.stringValue = [NSString stringWithUTF8String:text] ?: @"";
	[gTipLabel sizeToFit];
	NSSize ls = gTipLabel.frame.size;
	NSSize size = NSMakeSize(ceil(ls.width + kTipPadX * 2), ceil(ls.height + kTipPadY * 2));
	gTipLabel.frameOrigin = NSMakePoint(kTipPadX, kTipPadY);

	NSPoint inWindow = [view convertPoint:NSMakePoint(x, y) toView:nil];
	NSPoint top = [view.window convertPointToScreen:inWindow];
	NSRect f = NSMakeRect(top.x, top.y - size.height, size.width, size.height);
	NSScreen *screen = view.window.screen;
	if (screen != nil) {
		NSRect vf = screen.visibleFrame;
		if (NSMaxX(f) > NSMaxX(vf)) {
			f.origin.x = NSMaxX(vf) - f.size.width;
		}
		if (f.origin.x < vf.origin.x) {
			f.origin.x = vf.origin.x;
		}
		if (f.origin.y < vf.origin.y) {
			f.origin.y = vf.origin.y;
		}
	}
	[gTipPanel setFrame:f display:YES];
	[gTipPanel orderFrontRegardless];
	gTipOwner = handle;
}

void mvHideTooltip(uintptr_t handle) {
	if (gTipPanel != nil && gTipOwner == handle) {
		[gTipPanel orderOut:nil];
		gTipOwner = 0;
	}
}

void mvSetCursor(int kind) {
	[cursorForKind(kind) set];
}
