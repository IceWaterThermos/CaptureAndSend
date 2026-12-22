// 녹화 멈춤 막대와 녹화 영역 테두리의 AppKit 부분이다. 자리와 시간 계산은 Go가 맡고, 이 파일은 창을 만들고 그리고
// Stop을 눌렀다고 Go에 알린다. 모든 함수와 메서드는 메인 스레드에서 돈다.
#import "appkit_darwin.h"
#import <QuartzCore/QuartzCore.h>

#include "hud_darwin.h"
#include "_cgo_export.h"

static const uint32_t kHUDBackground = 0x18181B;  // rgb(24, 24, 27)
static const uint32_t kHUDRed = 0xEF4444;         // rgb(239, 68, 68). 막대 위아래 줄과 테두리
static const uint32_t kHUDLabel = 0xF87171;       // rgb(248, 113, 113)
static const uint32_t kHUDStop = 0xE11D48;        // rgb(225, 29, 72)
static const uint32_t kHUDStopHover = 0xBE123C;   // rgb(190, 18, 60). 흰 글자가 더 잘 보이게 어두워진다
static const uint32_t kHUDStopPressed = 0x881337; // rgb(136, 19, 55)

static const CGFloat kHUDFontSize = 13.0;
static const CGFloat kHUDCornerRadius = 4.0; // 캡처 창과 같은 작은 둥근 모서리
static const NSTimeInterval kHUDRefreshSeconds = 0.1;

#ifdef MACRECORDER_GUITEST
int mrHUDFailFrame;
int mrHUDDragCount;
#endif

static NSString *hudLabelText(uintptr_t handle) {
	char *text = macrecorderGoHUDLabel(handle);
	if (text == NULL) {
		return @"";
	}
	NSString *s = [NSString stringWithUTF8String:text] ?: @"";
	free(text);
	return s;
}

// drawHUDText는 text를 r 안에서 세로 가운데에 그린다.
static void drawHUDText(NSString *text, NSRect r, NSFont *font, uint32_t color, NSTextAlignment align) {
	NSMutableParagraphStyle *ps = [[NSMutableParagraphStyle alloc] init];
	ps.alignment = align;
	ps.lineBreakMode = NSLineBreakByClipping;
	NSDictionary *attrs = @{
		NSFontAttributeName : font,
		NSForegroundColorAttributeName : mrColor(color),
		NSParagraphStyleAttributeName : ps,
	};
	CGFloat lineH = ceil([text sizeWithAttributes:attrs].height);
	NSRect tr = NSMakeRect(r.origin.x, r.origin.y + floor((r.size.height - lineH) / 2), r.size.width, lineH);
	[text drawInRect:tr withAttributes:attrs];
}

// MRHUDPanel은 멈춤 막대 창이다. 누르면 키 창이 되어 Esc를 받지만, 이 앱을 맨 앞으로 가져오지는 않는다.
@interface MRHUDPanel : NSPanel
@end

@implementation MRHUDPanel
- (BOOL)canBecomeKeyWindow {
	return YES;
}
- (BOOL)canBecomeMainWindow {
	return NO;
}
#ifdef MACRECORDER_GUITEST
- (void)performWindowDragWithEvent:(NSEvent *)event {
	mrHUDDragCount++;
}
#endif
@end

// MRHUDFrameWindow는 녹화 영역 테두리 창이다.
@interface MRHUDFrameWindow : NSPanel
@end

@implementation MRHUDFrameWindow
- (BOOL)canBecomeKeyWindow {
	return NO;
}
- (BOOL)canBecomeMainWindow {
	return NO;
}
// 메뉴 막대를 포함해 화면 가장자리에 붙은 영역에도 정한 자리에 그대로 놓는다.
- (NSRect)constrainFrameRect:(NSRect)frameRect toScreen:(NSScreen *)screen {
	return frameRect;
}
@end

// MRHUDFrameView는 outer에서 inner를 뺀 테두리만 칠한다. 좌표는 창 왼쪽 위 기준이다.
@interface MRHUDFrameView : NSView
@property(nonatomic) NSRect outer;
@property(nonatomic) NSRect inner;
@end

@implementation MRHUDFrameView
- (BOOL)isFlipped {
	return YES;
}
- (BOOL)isAccessibilityElement {
	return NO;
}
- (void)drawRect:(NSRect)dirty {
	NSBezierPath *path = [NSBezierPath bezierPathWithRect:self.outer];
	[path appendBezierPathWithRect:self.inner];
	path.windingRule = NSWindingRuleEvenOdd;
	[mrColor(kHUDRed) setFill];
	[path fill];
}
@end

// MRHUDLabelView는 녹화 시간 표시다. 마우스는 막대가 받아 창을 옮긴다.
@interface MRHUDLabelView : NSView
@property(nonatomic) uintptr_t handle;
@end

@implementation MRHUDLabelView
- (NSView *)hitTest:(NSPoint)point {
	return nil;
}
- (void)drawRect:(NSRect)dirty {
	// 숫자 폭이 모두 같은 글꼴이라 시간이 바뀌어도 글자가 흔들리지 않는다.
	NSFont *font = [NSFont monospacedDigitSystemFontOfSize:kHUDFontSize weight:NSFontWeightSemibold];
	drawHUDText(hudLabelText(self.handle), self.bounds, font, kHUDLabel, NSTextAlignmentLeft);
}
- (BOOL)isAccessibilityElement {
	return YES;
}
- (NSAccessibilityRole)accessibilityRole {
	return NSAccessibilityStaticTextRole;
}
- (id)accessibilityValue {
	return hudLabelText(self.handle);
}
@end

// MRHUDStopButton은 Stop 단추다. 누른 채 밖으로 나가 떼면 눌리지 않는다.
@interface MRHUDStopButton : NSView
@property(nonatomic) uintptr_t handle;
@property(nonatomic) BOOL hovered;
@property(nonatomic) BOOL pressed;
@end

@implementation MRHUDStopButton {
	NSTrackingArea *_tracking;
	BOOL _tracksPress; // 이 단추에서 시작한 마우스 누름을 따라가는 중인지
}

- (BOOL)isFlipped {
	return YES;
}
// 이 앱이 맨 앞이 아니어도 첫 클릭에 눌린다.
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
	return YES;
}
- (BOOL)mouseDownCanMoveWindow {
	return NO;
}

- (void)setHovered:(BOOL)hovered {
	if (_hovered != hovered) {
		_hovered = hovered;
		self.needsDisplay = YES;
	}
}

- (void)setPressed:(BOOL)pressed {
	if (_pressed != pressed) {
		_pressed = pressed;
		self.needsDisplay = YES;
	}
}

- (void)updateTrackingAreas {
	if (_tracking != nil) {
		[self removeTrackingArea:_tracking];
	}
	_tracking = [[NSTrackingArea alloc]
	    initWithRect:NSZeroRect
	         options:NSTrackingMouseEnteredAndExited | NSTrackingCursorUpdate | NSTrackingActiveAlways |
	                 NSTrackingInVisibleRect
	           owner:self
	        userInfo:nil];
	[self addTrackingArea:_tracking];
	[super updateTrackingAreas];
}

- (void)mouseEntered:(NSEvent *)event {
	self.hovered = YES;
}

- (void)mouseExited:(NSEvent *)event {
	self.hovered = NO;
}

- (void)cursorUpdate:(NSEvent *)event {
	[[NSCursor arrowCursor] set];
}

- (BOOL)containsEvent:(NSEvent *)event {
	return NSMouseInRect([self convertPoint:event.locationInWindow fromView:nil], self.bounds, self.flipped);
}

- (void)mouseDown:(NSEvent *)event {
	_tracksPress = YES;
	self.pressed = YES;
}

- (void)mouseDragged:(NSEvent *)event {
	if (_tracksPress) {
		self.pressed = [self containsEvent:event];
	}
}

- (void)mouseUp:(NSEvent *)event {
	if (!_tracksPress) {
		return;
	}
	_tracksPress = NO;
	self.pressed = NO;
	if ([self containsEvent:event]) {
		macrecorderGoHUDStop(self.handle);
	}
}

- (void)drawRect:(NSRect)dirty {
	[mrColor(self.pressed ? kHUDStopPressed : (self.hovered ? kHUDStopHover : kHUDStop)) setFill];
	NSRectFill(self.bounds);
	NSFont *font = [NSFont systemFontOfSize:kHUDFontSize weight:NSFontWeightSemibold];
	drawHUDText(@"■ Stop", self.bounds, font, 0xFFFFFF, NSTextAlignmentCenter);
}

- (BOOL)isAccessibilityElement {
	return YES;
}
- (NSAccessibilityRole)accessibilityRole {
	return NSAccessibilityButtonRole;
}
- (NSString *)accessibilityLabel {
	return @"Stop recording";
}
- (BOOL)accessibilityPerformPress {
	macrecorderGoHUDStop(self.handle);
	return YES;
}
@end

// MRHUDBarView는 막대의 바탕이다. 단추 밖을 끌면 막대가 움직이고, Esc를 누르면 녹화를 멈춘다.
@interface MRHUDBarView : NSView
@property(nonatomic) uintptr_t handle;
@property(nonatomic) CGFloat lineH;
@property(nonatomic, strong) MRHUDLabelView *label;
@end

@implementation MRHUDBarView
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

- (void)drawRect:(NSRect)dirty {
	NSRect b = self.bounds;
	[mrColor(kHUDBackground) setFill];
	NSRectFill(b);
	[mrColor(kHUDRed) setFill];
	NSRectFill(NSMakeRect(0, 0, b.size.width, self.lineH));
	NSRectFill(NSMakeRect(0, b.size.height - self.lineH, b.size.width, self.lineH));
}

- (void)mouseDown:(NSEvent *)event {
	[self.window performWindowDragWithEvent:event];
}

- (void)keyDown:(NSEvent *)event {
	NSEventModifierFlags mods = event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagShift |
	                                                   NSEventModifierFlagOption | NSEventModifierFlagControl);
	if (event.keyCode == 53 && mods == 0) { // kVK_Escape
		macrecorderGoHUDStop(self.handle);
		return;
	}
	[super keyDown:event];
}
@end

// MRHUDEntry는 막대 하나가 가진 창과 타이머다.
@interface MRHUDEntry : NSObject
@property(nonatomic, strong) MRHUDPanel *bar;
@property(nonatomic, strong) MRHUDFrameWindow *frame;
@property(nonatomic, strong) NSTimer *timer;
@end

@implementation MRHUDEntry
@end

static NSMutableDictionary<NSNumber *, MRHUDEntry *> *gHUDs;

static MRHUDEntry *hudEntry(uintptr_t handle) {
	if (gHUDs == nil) {
		gHUDs = [NSMutableDictionary dictionary];
	}
	MRHUDEntry *entry = gHUDs[@(handle)];
	if (entry == nil) {
		entry = [[MRHUDEntry alloc] init];
		gHUDs[@(handle)] = entry;
	}
	return entry;
}

// setUpHUDWindow는 두 창에 함께 쓰는 속성을 정한다. 메뉴 막대와 Dock, 전체 화면 앱보다 위에 있고 모든 데스크톱에 보이며,
// 다른 앱의 화면 캡처에 찍히지 않게 한다.
static void setUpHUDWindow(NSPanel *panel, NSWindowLevel level) {
	panel.releasedWhenClosed = NO;
	panel.hidesOnDeactivate = NO;
	panel.becomesKeyOnlyIfNeeded = NO;
	panel.level = level;
	panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary |
	                           NSWindowCollectionBehaviorFullScreenAuxiliary |
	                           NSWindowCollectionBehaviorIgnoresCycle;
	panel.sharingType = NSWindowSharingNone;
	panel.animationBehavior = NSWindowAnimationBehaviorNone;
	panel.opaque = NO;
	panel.backgroundColor = [NSColor clearColor];
}

int mrHUDCreateBar(uintptr_t handle, MRRect bar, MRRect label, MRRect stop, double lineH) {
	@autoreleasepool {
		NSRect cf = mrCocoaRect(bar);
		MRHUDPanel *panel = [[MRHUDPanel alloc]
		    initWithContentRect:cf
		              styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
		                backing:NSBackingStoreBuffered
		                  defer:NO];
		if (panel == nil) {
			return 0;
		}
		hudEntry(handle).bar = panel;
		// 테두리 창보다 위에 두어, 막대가 영역 안에 놓여도 테두리에 가리지 않게 한다.
		setUpHUDWindow(panel, NSStatusWindowLevel + 1);
		panel.title = @"Recording";
		panel.hasShadow = YES;
		// 이 앱이 맨 앞이 아닐 때도 Stop 단추의 툴팁을 띄운다.
		panel.allowsToolTipsWhenApplicationIsInactive = YES;

		MRHUDBarView *view = [[MRHUDBarView alloc] initWithFrame:NSMakeRect(0, 0, cf.size.width, cf.size.height)];
		view.handle = handle;
		view.lineH = lineH;
		view.wantsLayer = YES;
		view.layer.cornerRadius = kHUDCornerRadius;
		view.layer.masksToBounds = YES;

		view.label = [[MRHUDLabelView alloc] initWithFrame:NSMakeRect(label.x, label.y, label.w, label.h)];
		view.label.handle = handle;
		[view addSubview:view.label];

		MRHUDStopButton *button =
		    [[MRHUDStopButton alloc] initWithFrame:NSMakeRect(stop.x, stop.y, stop.w, stop.h)];
		button.handle = handle;
		button.toolTip = @"Stop and save the recording";
		[view addSubview:button];

		panel.contentView = view;
		panel.initialFirstResponder = view;
		[panel setFrame:cf display:NO];
		return 1;
	}
}

int mrHUDCreateFrame(uintptr_t handle, MRRect window, MRRect outer, MRRect inner) {
	@autoreleasepool {
#ifdef MACRECORDER_GUITEST
		if (mrHUDFailFrame) {
			return 0;
		}
#endif
		NSRect cf = mrCocoaRect(window);
		MRHUDFrameWindow *panel = [[MRHUDFrameWindow alloc]
		    initWithContentRect:cf
		              styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
		                backing:NSBackingStoreBuffered
		                  defer:NO];
		if (panel == nil) {
			return 0;
		}
		hudEntry(handle).frame = panel;
		setUpHUDWindow(panel, NSStatusWindowLevel);
		panel.hasShadow = NO;
		// 클릭은 아래 창으로 지나간다.
		panel.ignoresMouseEvents = YES;

		MRHUDFrameView *view =
		    [[MRHUDFrameView alloc] initWithFrame:NSMakeRect(0, 0, cf.size.width, cf.size.height)];
		view.outer = NSMakeRect(outer.x - window.x, outer.y - window.y, outer.w, outer.h);
		view.inner = NSMakeRect(inner.x - window.x, inner.y - window.y, inner.w, inner.h);
		panel.contentView = view;
		[panel setFrame:cf display:NO];
		return 1;
	}
}

void mrHUDShow(uintptr_t handle) {
	@autoreleasepool {
		MRHUDEntry *entry = gHUDs[@(handle)];
		if (entry == nil) {
			return;
		}
		[entry.frame orderFrontRegardless];
		[entry.bar orderFrontRegardless];
		[entry.timer invalidate];
		entry.timer = [NSTimer timerWithTimeInterval:kHUDRefreshSeconds
		                                     repeats:YES
		                                       block:^(NSTimer *t) {
			                                       mrHUDRefresh(handle);
		                                       }];
		// 막대를 끌거나 메뉴를 연 동안에도 시간이 가도록 공통 모드에 넣는다.
		[[NSRunLoop mainRunLoop] addTimer:entry.timer forMode:NSRunLoopCommonModes];
	}
}

void mrHUDRefresh(uintptr_t handle) {
	((MRHUDBarView *)gHUDs[@(handle)].bar.contentView).label.needsDisplay = YES;
}

void mrHUDClose(uintptr_t handle) {
	@autoreleasepool {
		MRHUDEntry *entry = gHUDs[@(handle)];
		if (entry == nil) {
			return;
		}
		[gHUDs removeObjectForKey:@(handle)];
		[entry.timer invalidate];
		entry.timer = nil;
		[entry.bar close];
		[entry.frame close];
		// Stop 단추의 이벤트를 처리하는 중에 닫힐 수 있으므로, 창은 지금 이벤트가 끝난 뒤에 놓아준다.
		dispatch_async(dispatch_get_main_queue(), ^{
			(void)entry;
		});
	}
}
