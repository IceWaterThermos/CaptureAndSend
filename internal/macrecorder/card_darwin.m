// 영상 카드 창의 AppKit 부분이다. 상태와 판단은 Go가 맡고, 이 파일은 창을 만들고 이벤트를 Go에 넘기고 Go가 정한 대로
// 그린다. 모든 함수와 메서드는 메인 스레드에서 돈다.
#import "appkit_darwin.h"
#import <QuartzCore/QuartzCore.h>

#include "card_darwin.h"
#include "_cgo_export.h"

// 창 모서리 반지름과 툴팁의 안쪽 여백, 모서리 반지름(포인트). 캡처 창과 같다.
static const CGFloat kCornerRadius = 4.0;
static const CGFloat kTipPadX = 6.0;
static const CGFloat kTipPadY = 3.0;
static const CGFloat kTipRadius = 4.0;
// 첫 장면은 2배 화면에서도 또렷하도록 보이는 크기의 2배까지 간직한다.
static const CGFloat kThumbScale = 2.0;

@class MRCardPanel;

static NSMutableDictionary<NSNumber *, MRCardPanel *> *gCards;
static NSPanel *gTipPanel;
static NSTextField *gTipLabel;
static uintptr_t gTipOwner;

static NSString *stringFrom(const char *s) {
	return (s != NULL ? [NSString stringWithUTF8String:s] : nil) ?: @"";
}

static NSRect localRect(MRRect r) {
	return NSMakeRect(r.x, r.y, r.w, r.h);
}

// copyShrunkImage는 rgba를 maxW×maxH 픽셀 안에 드는 크기로 줄인 새 그림을 만든다. 축마다 따로 줄이고 늘리지는 않는다.
// rgba는 이 함수 안에서만 읽는다.
static CGImageRef copyShrunkImage(const uint8_t *rgba, int w, int h, int maxW, int maxH) {
	if (rgba == NULL || w <= 0 || h <= 0 || maxW <= 0 || maxH <= 0) {
		return NULL;
	}
	size_t outW = (size_t)MIN(w, maxW);
	size_t outH = (size_t)MIN(h, maxH);
	CGImageRef out = NULL;
	CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGBitmapInfo info = (CGBitmapInfo)kCGImageAlphaNoneSkipLast | kCGBitmapByteOrderDefault;
	CGDataProviderRef provider = CGDataProviderCreateWithData(NULL, rgba, (size_t)w * (size_t)h * 4, NULL);
	CGImageRef full = provider == NULL ? NULL
	                                   : CGImageCreate(w, h, 8, 32, (size_t)w * 4, space, info, provider, NULL, false,
	                                                   kCGRenderingIntentDefault);
	CGContextRef ctx = CGBitmapContextCreate(NULL, outW, outH, 8, 0, space, info);
	if (full != NULL && ctx != NULL) {
		CGContextSetInterpolationQuality(ctx, kCGInterpolationHigh);
		CGContextDrawImage(ctx, CGRectMake(0, 0, outW, outH), full);
		out = CGBitmapContextCreateImage(ctx);
	}
	CGContextRelease(ctx);
	CGImageRelease(full);
	CGDataProviderRelease(provider);
	CGColorSpaceRelease(space);
	return out;
}

// drawImageFlipped는 y가 아래로 커지는 뷰에서 그림이 뒤집히지 않게 r을 채워 그린다.
static void drawImageFlipped(CGContextRef ctx, CGImageRef image, CGRect r, CGInterpolationQuality quality) {
	CGContextSaveGState(ctx);
	CGContextTranslateCTM(ctx, r.origin.x, r.origin.y + r.size.height);
	CGContextScaleCTM(ctx, 1, -1);
	CGContextSetInterpolationQuality(ctx, quality);
	CGContextDrawImage(ctx, CGRectMake(0, 0, r.size.width, r.size.height), image);
	CGContextRestoreGState(ctx);
}

// drawLine은 text 한 줄을 r의 세로 가운데에 그린다. 넘치면 말줄임표를 붙인다.
static void drawLine(NSString *text, NSRect r, uint32_t color, NSTextAlignment align) {
	NSMutableParagraphStyle *ps = [[NSMutableParagraphStyle alloc] init];
	ps.lineBreakMode = NSLineBreakByTruncatingTail;
	ps.alignment = align;
	NSDictionary *attrs = @{
		NSFontAttributeName : [NSFont systemFontOfSize:12 weight:NSFontWeightMedium],
		NSForegroundColorAttributeName : mrColor(color),
		NSParagraphStyleAttributeName : ps,
	};
	CGFloat lineH = ceil([text sizeWithAttributes:attrs].height);
	[text drawInRect:NSMakeRect(r.origin.x, r.origin.y + floor((r.size.height - lineH) / 2), r.size.width, lineH)
	    withAttributes:attrs];
}

// MRCardButtonElement는 Go가 픽셀로 그리는 단추를 VoiceOver에 알린다.
@interface MRCardButtonElement : NSAccessibilityElement
@property(nonatomic) uintptr_t handle;
@property(nonatomic) int button;
@property(nonatomic) NSRect rect; // 뷰 안의 자리
@property(nonatomic, weak) NSView *view;
@end

@implementation MRCardButtonElement
- (NSRect)accessibilityFrame {
	NSView *v = self.view;
	return v != nil ? NSAccessibilityFrameInView(v, self.rect) : NSZeroRect;
}
- (BOOL)accessibilityPerformPress {
	macrecorderGoCardPress(self.handle, self.button);
	return YES;
}
@end

@interface MRCardView : NSView
@property(nonatomic) uintptr_t handle;
@property(nonatomic) MRCardSpec spec; // 문자열 포인터는 비워 둔다
@property(nonatomic, copy) NSString *title;
@property(nonatomic, copy) NSString *badge;
@property(nonatomic, copy) NSArray<MRCardButtonElement *> *buttons;
@property(nonatomic, strong) NSTimer *tipTimer;
- (instancetype)initWithSpec:(const MRCardSpec *)spec handle:(uintptr_t)handle thumb:(CGImageRef)thumb;
@end

@implementation MRCardView {
	CGImageRef _thumb;
	NSTrackingArea *_tracking;
}

- (instancetype)initWithSpec:(const MRCardSpec *)spec handle:(uintptr_t)handle thumb:(CGImageRef)thumb {
	self = [super initWithFrame:NSMakeRect(0, 0, spec->frame.w, spec->frame.h)];
	if (self) {
		_handle = handle;
		_thumb = CGImageRetain(thumb);
		_title = [stringFrom(spec->title) copy];
		_badge = [stringFrom(spec->badge) copy];
		NSMutableArray<MRCardButtonElement *> *buttons = [NSMutableArray array];
		for (int i = 0; i < MRCardButtonCount; i++) {
			MRCardButtonElement *e = [[MRCardButtonElement alloc] init];
			e.handle = handle;
			e.button = spec->buttons[i].button;
			e.rect = localRect(spec->buttons[i].rect);
			e.view = self;
			e.accessibilityRole = NSAccessibilityButtonRole;
			e.accessibilityLabel = stringFrom(spec->buttons[i].label);
			e.accessibilityParent = self;
			[buttons addObject:e];
		}
		_buttons = [buttons copy];
		_spec = *spec;
		_spec.windowTitle = _spec.title = _spec.badge = NULL;
		for (int i = 0; i < MRCardButtonCount; i++) {
			_spec.buttons[i].label = NULL;
		}
	}
	return self;
}

- (void)dealloc {
	CGImageRelease(_thumb);
}

- (BOOL)isFlipped {
	return YES;
}
- (BOOL)acceptsFirstResponder {
	return YES;
}
// 카드가 키 창이 아니어도 첫 클릭이 단추를 누른다.
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
	return YES;
}
- (BOOL)mouseDownCanMoveWindow {
	return NO;
}

- (void)viewDidChangeBackingProperties {
	[super viewDidChangeBackingProperties];
	self.needsDisplay = YES;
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
	CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
	[mrColor(_spec.backdrop) setFill];
	NSRectFill(b);

	// 캡션 바탕과 단추는 Go가 화면 배율에 맞는 픽셀로 그린다.
	CGFloat scale = self.window.backingScaleFactor > 0 ? self.window.backingScaleFactor : 1;
	int pw = (int)lround(b.size.width * scale);
	int ph = (int)lround(_spec.captionH * scale);
	NSMutableData *buf = [NSMutableData dataWithLength:(NSUInteger)pw * (NSUInteger)ph * 4];
	macrecorderGoCardRenderCaption(_handle, buf.mutableBytes, pw, ph, scale);
	CGImageRef caption = copyShrunkImage(buf.bytes, pw, ph, pw, ph);
	if (caption != NULL) {
		drawImageFlipped(ctx, caption, CGRectMake(0, 0, b.size.width, _spec.captionH), kCGInterpolationNone);
		CGImageRelease(caption);
	}
	drawLine(_title, localRect(_spec.titleRect), _spec.titleColor, NSTextAlignmentLeft);

	if (_thumb != NULL) {
		drawImageFlipped(ctx, _thumb, NSRectToCGRect(localRect(_spec.image)), kCGInterpolationHigh);
	}
	NSRect badge = localRect(_spec.badgeRect);
	[mrColor(_spec.badgeBack) setFill];
	NSRectFill(badge);
	drawLine(_badge, badge, _spec.badgeColor, NSTextAlignmentCenter);
}

- (NSPoint)localPoint:(NSEvent *)event {
	return [self convertPoint:event.locationInWindow fromView:nil];
}

- (void)mouseDown:(NSEvent *)event {
	NSPoint p = [self localPoint:event];
	if (macrecorderGoCardMouseDown(_handle, p.x, p.y, (int)event.clickCount) == MRCardMouseDragWindow) {
		[self.window performWindowDragWithEvent:event];
	}
}

- (void)mouseUp:(NSEvent *)event {
	NSPoint p = [self localPoint:event];
	macrecorderGoCardMouseUp(_handle, p.x, p.y);
}

- (void)mouseMoved:(NSEvent *)event {
	NSPoint p = [self localPoint:event];
	macrecorderGoCardMouseMoved(_handle, p.x, p.y);
}

- (void)mouseEntered:(NSEvent *)event {
	[self mouseMoved:event];
}

- (void)mouseExited:(NSEvent *)event {
	macrecorderGoCardMouseExited(_handle);
}

// 뒤에 있는 앱이 바꿔 둔 커서가 카드 위에 남지 않게 한다.
- (void)cursorUpdate:(NSEvent *)event {
	[NSCursor.arrowCursor set];
}

// isCloseKey는 Esc와 ⌘W를 가려낸다. 한글 입력처럼 글자가 영문이 아니면 자판 위치로 W를 찾는다.
static BOOL isCloseKey(NSEvent *event) {
	NSEventModifierFlags flags = event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagShift |
	                                                    NSEventModifierFlagOption | NSEventModifierFlagControl);
	if (event.type != NSEventTypeKeyDown) {
		return NO;
	}
	if (event.keyCode == 53) { // kVK_Escape
		return flags == 0;
	}
	if (flags != NSEventModifierFlagCommand) {
		return NO;
	}
	NSString *chars = event.charactersIgnoringModifiers.lowercaseString;
	unichar ch = chars.length > 0 ? [chars characterAtIndex:0] : 0;
	if (ch > 0 && ch < 0x80) {
		return ch == 'w';
	}
	return event.keyCode == 13; // kVK_ANSI_W
}

// closeForKey는 닫기 키면 카드를 닫고 YES를 돌려준다. 카드를 닫으면 다음 카드가 키 창이 될 수 있으므로, 키를 누르고 있는
// 동안 카드가 잇달아 닫히지 않게 반복 입력은 받기만 하고 버린다.
- (BOOL)closeForKey:(NSEvent *)event {
	if (!isCloseKey(event)) {
		return NO;
	}
	if (!event.isARepeat) {
		mrCardClose(_handle);
	}
	return YES;
}

- (BOOL)performKeyEquivalent:(NSEvent *)event {
	if (self.window.isKeyWindow && [self closeForKey:event]) {
		return YES;
	}
	return [super performKeyEquivalent:event];
}

- (void)keyDown:(NSEvent *)event {
	if (![self closeForKey:event]) {
		[super keyDown:event];
	}
}

- (BOOL)isAccessibilityElement {
	return YES;
}
- (NSAccessibilityRole)accessibilityRole {
	return NSAccessibilityGroupRole;
}
- (NSString *)accessibilityLabel {
	return _title;
}
- (NSArray *)accessibilityChildren {
	return _buttons;
}
- (id)accessibilityHitTest:(NSPoint)point {
	for (MRCardButtonElement *e in _buttons) {
		if (NSPointInRect(point, e.accessibilityFrame)) {
			return e;
		}
	}
	return self;
}
@end

@interface MRCardPanel : NSPanel
@property(nonatomic) uintptr_t handle;
@property(nonatomic) BOOL closing;
#ifdef MACRECORDER_GUITEST
@property(nonatomic) int dragCount;
#endif
@end

@implementation MRCardPanel
// 테두리 없는 창도 누르면 키 창이 되어 Esc와 ⌘W를 받게 한다.
- (BOOL)canBecomeKeyWindow {
	return YES;
}
- (BOOL)canBecomeMainWindow {
	return NO;
}

// close는 단추, 키, Go의 close가 모두 거치는 길이다. Go에는 창이 닫힌 뒤 한 번만 알린다.
- (void)close {
	if (self.closing) {
		return;
	}
	self.closing = YES;
	uintptr_t handle = self.handle;
	mrCardStopTipTimer(handle);
	mrCardHideTip(handle);
	[super close];
	// 이 창의 이벤트 처리 중에 닫힐 수 있으므로, 표에서 빼는 것은 지금 이벤트가 끝난 뒤로 미룬다.
	dispatch_async(dispatch_get_main_queue(), ^{
		[gCards removeObjectForKey:@(handle)];
	});
	macrecorderGoCardClosed(handle);
}

#ifdef MACRECORDER_GUITEST
// 창 서버는 실제로 눌린 마우스 단추를 보고 창을 옮기므로, 합성한 이벤트로는 옮길 수 없다. 맡긴 횟수만 센다.
- (void)performWindowDragWithEvent:(NSEvent *)event {
	self.dragCount++;
}
#endif
@end

// cardFor는 열려 있는 카드를 돌려준다. 닫힌 카드는 nil이다.
static MRCardPanel *cardFor(uintptr_t handle) {
	MRCardPanel *panel = gCards[@(handle)];
	return panel.closing ? nil : panel;
}

static MRCardView *viewFor(uintptr_t handle) {
	return (MRCardView *)cardFor(handle).contentView;
}

int mrCardCreate(uintptr_t handle, const MRCardSpec *spec, const uint8_t *thumb, int thumbW, int thumbH) {
	@autoreleasepool {
		NSRect frame = mrCocoaRect(spec->frame);
		MRCardPanel *panel =
		    [[MRCardPanel alloc] initWithContentRect:frame
		                                   styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
		                                     backing:NSBackingStoreBuffered
		                                       defer:NO];
		if (panel == nil || panel.windowNumber <= 0) {
			return -1;
		}
		panel.handle = handle;
		panel.title = stringFrom(spec->windowTitle);
		panel.releasedWhenClosed = NO;
		panel.hidesOnDeactivate = NO;
		panel.floatingPanel = NO;
		panel.becomesKeyOnlyIfNeeded = NO;
		panel.opaque = NO;
		panel.backgroundColor = NSColor.clearColor;
		panel.hasShadow = YES;
		panel.level = NSNormalWindowLevel;
		panel.movableByWindowBackground = NO;
		// 전체 화면 앱을 녹화한 뒤에도 그 화면에 카드가 뜬다.
		panel.collectionBehavior = NSWindowCollectionBehaviorFullScreenAuxiliary;

		CGImageRef small = copyShrunkImage(thumb, thumbW, thumbH, (int)ceil(spec->image.w * kThumbScale),
		                                   (int)ceil(spec->image.h * kThumbScale));
		MRCardView *view = [[MRCardView alloc] initWithSpec:spec handle:handle thumb:small];
		CGImageRelease(small);
		view.wantsLayer = YES;
		view.layer.cornerRadius = kCornerRadius;
		view.layer.masksToBounds = YES;
		panel.contentView = view;

		if (gCards == nil) {
			gCards = [NSMutableDictionary dictionary];
		}
		gCards[@(handle)] = panel;
		[panel setFrame:frame display:NO];
		[panel orderFrontRegardless];
		[panel displayIfNeeded];
		[panel invalidateShadow];
		return 0;
	}
}

void mrCardClose(uintptr_t handle) {
	[cardFor(handle) close];
}

void mrCardInvalidate(uintptr_t handle) {
	viewFor(handle).needsDisplay = YES;
}

void mrCardSetPinned(uintptr_t handle, int pinned) {
	cardFor(handle).level = pinned ? NSFloatingWindowLevel : NSNormalWindowLevel;
}

void mrCardSetButtonLabel(uintptr_t handle, int button, const char *label) {
	for (MRCardButtonElement *e in viewFor(handle).buttons) {
		if (e.button == button) {
			e.accessibilityLabel = stringFrom(label);
			NSAccessibilityPostNotification(e, NSAccessibilityTitleChangedNotification);
		}
	}
}

void mrCardStartTipTimer(uintptr_t handle, double seconds) {
	MRCardView *view = viewFor(handle);
	if (view == nil) {
		return;
	}
	[view.tipTimer invalidate];
	view.tipTimer = [NSTimer timerWithTimeInterval:seconds
	                                       repeats:NO
	                                         block:^(NSTimer *t) {
		                                         macrecorderGoCardTipTimer(handle);
	                                         }];
	[NSRunLoop.mainRunLoop addTimer:view.tipTimer forMode:NSRunLoopCommonModes];
}

void mrCardStopTipTimer(uintptr_t handle) {
	// 닫는 중인 카드의 타이머도 멈춰야 하므로 cardFor를 거치지 않는다.
	MRCardView *view = (MRCardView *)gCards[@(handle)].contentView;
	[view.tipTimer invalidate];
	view.tipTimer = nil;
}

static void ensureTip(void) {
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
	gTipPanel.backgroundColor = NSColor.clearColor;
	gTipPanel.hasShadow = YES;
	gTipPanel.collectionBehavior = NSWindowCollectionBehaviorFullScreenAuxiliary;
	// 고정한 카드(NSFloatingWindowLevel)보다 위에 뜬다.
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
	gTipLabel.textColor = NSColor.labelColor;
	[bg addSubview:gTipLabel];
}

void mrCardShowTip(uintptr_t handle, const char *text, double x, double y) {
	MRCardView *view = viewFor(handle);
	if (view == nil) {
		return;
	}
	ensureTip();
	gTipLabel.stringValue = stringFrom(text);
	[gTipLabel sizeToFit];
	NSSize ls = gTipLabel.frame.size;
	NSSize size = NSMakeSize(ceil(ls.width + kTipPadX * 2), ceil(ls.height + kTipPadY * 2));
	gTipLabel.frameOrigin = NSMakePoint(kTipPadX, kTipPadY);

	NSPoint top = [view.window convertPointToScreen:[view convertPoint:NSMakePoint(x, y) toView:nil]];
	NSRect f = NSMakeRect(top.x, top.y - size.height, size.width, size.height);
	NSScreen *screen = view.window.screen;
	if (screen != nil) {
		NSRect vf = screen.visibleFrame;
		f.origin.x = MAX(NSMinX(vf), MIN(f.origin.x, NSMaxX(vf) - f.size.width));
		f.origin.y = MAX(NSMinY(vf), f.origin.y);
	}
	[gTipPanel setFrame:f display:YES];
	[gTipPanel orderFrontRegardless];
	gTipOwner = handle;
}

void mrCardHideTip(uintptr_t handle) {
	if (gTipPanel != nil && gTipOwner == handle) {
		[gTipPanel orderOut:nil];
		gTipOwner = 0;
	}
}

void mrCardOpenFile(int clipID, const char *path) {
	@autoreleasepool {
		NSWorkspaceOpenConfiguration *conf = [NSWorkspaceOpenConfiguration configuration];
		// 실패는 앱이 로그와 경고음으로 알리므로 시스템 대화상자를 띄우지 않는다.
		conf.promptsUserIfNeeded = NO;
		NSURL *url = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
		[NSWorkspace.sharedWorkspace openURL:url
		                       configuration:conf
		                   completionHandler:^(NSRunningApplication *app, NSError *error) {
			                   if (error == nil) {
				                   return;
			                   }
			                   NSString *msg = [NSString stringWithFormat:@"%@ (%@ %ld)", error.localizedDescription,
			                                                              error.domain, (long)error.code];
			                   dispatch_async(dispatch_get_main_queue(), ^{
				                   macrecorderGoCardOpenFailed(clipID, (char *)msg.UTF8String);
			                   });
		                   }];
	}
}

void mrCardBeep(void) {
	NSBeep();
}

#ifdef MACRECORDER_GUITEST
int mrCardDragCount(uintptr_t handle) {
	return cardFor(handle).dragCount;
}
#endif
