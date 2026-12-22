#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>
#import <UserNotifications/UserNotifications.h>

#include "app_darwin.h"
#include "_cgo_export.h"

// 전역 단축키 식별자다. 서명은 'CAgt'다.
static const OSType kMacappHotkeySignature = 0x43416774;
static const UInt32 kMacappHotkeyID = 1;

// 메뉴 막대 아이콘은 36px PNG를 18pt로 그려 레티나 화면에서 선명하게 보이게 한다.
static const CGFloat kMacappStatusIconSize = 18.0;

// 알림 권한 요청 상태다.
enum {
	kMacappNotifyNotRequested = 0,
	kMacappNotifyPending = 1,
	kMacappNotifyReady = 2,
};

@interface MacappController : NSObject <NSApplicationDelegate, NSMenuDelegate, UNUserNotificationCenterDelegate>
@end

// 아래 전역 값은 메인 스레드에서만 읽고 쓴다.
static MacappController *gController;
static NSStatusItem *gStatusItem;
static NSMenu *gMenu;
static NSString *gTooltip;
static EventHandlerRef gHotkeyHandler;
static EventHotKeyRef gHotkeyRef;
static int gNotifyState = kMacappNotifyNotRequested;
static NSMutableArray<UNNotificationRequest *> *gPendingNotifications;

static void macappLog(NSString *msg) {
	macappGoLog((char *)msg.UTF8String);
}

@implementation MacappController

// 로그아웃, 시스템 종료, 활성 상태 보기의 종료처럼 시스템이 앱을 끝낼 때도 Go 쪽 정리(OnExit)를 먼저
// 돌린다. 이 경로는 Run이 돌아오지 않고 프로세스가 끝난다.
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
	macappGoWillTerminate();
	return NSTerminateNow;
}

// 메뉴를 열 때마다 Go 쪽에서 상태를 받아 항목을 다시 만든다.
- (void)menuNeedsUpdate:(NSMenu *)menu {
	macappGoMenuNeedsUpdate();
}

// 메뉴가 열린 채로 오버레이가 뜨지 않도록, 명령은 메뉴 추적이 끝난 뒤 기본 실행 루프 차례에 부른다.
- (void)menuItemClicked:(NSMenuItem *)item {
	[self performSelector:@selector(fireCommand:)
	           withObject:@(item.tag)
	           afterDelay:0
	              inModes:@[ NSDefaultRunLoopMode ]];
}

- (void)fireCommand:(NSNumber *)cmd {
	macappGoMenuCommand((int)cmd.integerValue);
}

// accessory 앱이 앞에 있을 때도 알림이 보이게 한다.
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
       willPresentNotification:(UNNotification *)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))completionHandler {
	completionHandler(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList);
}

@end

bool macappHasBundleID(void) {
	@autoreleasepool {
		return [NSBundle mainBundle].bundleIdentifier != nil;
	}
}

bool macappInit(void) {
	@autoreleasepool {
		if (![NSThread isMainThread]) {
			return false;
		}
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
		if (gController == nil) {
			gController = [MacappController new];
		}
		NSApp.delegate = gController;
		// 앱 번들이 아니면 알림 센터가 예외를 내므로 건드리지 않는다.
		if (macappHasBundleID()) {
			[UNUserNotificationCenter currentNotificationCenter].delegate = gController;
		}
		return true;
	}
}

bool macappCreateStatusItem(const void *png, int pngLen) {
	@autoreleasepool {
		if (png == NULL || pngLen <= 0) {
			return false;
		}
		NSData *data = [NSData dataWithBytes:png length:(NSUInteger)pngLen];
		NSImage *image = [[NSImage alloc] initWithData:data];
		if (image == nil) {
			return false;
		}
		image.size = NSMakeSize(kMacappStatusIconSize, kMacappStatusIconSize);
		image.template = NO;
		image.accessibilityDescription = @"CaptureAgent";

		gMenu = [[NSMenu alloc] initWithTitle:@""];
		gMenu.autoenablesItems = NO;
		gMenu.delegate = gController;

		gStatusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
		gStatusItem.button.image = image;
		gStatusItem.button.toolTip = gTooltip;
		gStatusItem.menu = gMenu;
		return true;
	}
}

static OSStatus macappHotkeyHandler(EventHandlerCallRef next, EventRef event, void *userData) {
	EventHotKeyID hotkeyID;
	OSStatus st = GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, NULL,
	                                sizeof(hotkeyID), NULL, &hotkeyID);
	if (st != noErr) {
		return st;
	}
	if (hotkeyID.signature != kMacappHotkeySignature || hotkeyID.id != kMacappHotkeyID) {
		return eventNotHandledErr;
	}
	// Carbon 이벤트 처리를 먼저 끝내고 메인 스레드에서 Go 콜백을 부른다.
	dispatch_async(dispatch_get_main_queue(), ^{
		macappGoHotkey();
	});
	return noErr;
}

int32_t macappRegisterHotkey(int *failedStep) {
	*failedStep = 0;
	EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
	OSStatus st = InstallEventHandler(GetApplicationEventTarget(), macappHotkeyHandler, 1, &spec, NULL,
	                                  &gHotkeyHandler);
	if (st != noErr) {
		gHotkeyHandler = NULL;
		*failedStep = 1;
		return st;
	}
	EventHotKeyID hotkeyID = {kMacappHotkeySignature, kMacappHotkeyID};
	st = RegisterEventHotKey(kVK_ANSI_A, cmdKey | shiftKey, hotkeyID, GetApplicationEventTarget(), 0,
	                         &gHotkeyRef);
	if (st != noErr) {
		gHotkeyRef = NULL;
		RemoveEventHandler(gHotkeyHandler);
		gHotkeyHandler = NULL;
		*failedStep = 2;
		return st;
	}
	return noErr;
}

void macappRunLoop(void) {
	@autoreleasepool {
		[NSApp run];
	}
}

void macappStop(void) {
	void (^stop)(void) = ^{
		[NSApp stop:nil];
		// stop:은 다음 이벤트를 처리한 뒤에야 루프를 끝내므로 빈 이벤트를 넣어 바로 돌아오게 한다.
		NSEvent *wake = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
		                                   location:NSZeroPoint
		                              modifierFlags:0
		                                  timestamp:0
		                               windowNumber:0
		                                    context:nil
		                                    subtype:0
		                                      data1:0
		                                      data2:0];
		[NSApp postEvent:wake atStart:YES];
	};
	@autoreleasepool {
		if ([NSThread isMainThread]) {
			stop();
		} else {
			dispatch_async(dispatch_get_main_queue(), stop);
		}
	}
}

void macappShutdown(void) {
	@autoreleasepool {
		if (gHotkeyRef != NULL) {
			UnregisterEventHotKey(gHotkeyRef);
			gHotkeyRef = NULL;
		}
		if (gHotkeyHandler != NULL) {
			RemoveEventHandler(gHotkeyHandler);
			gHotkeyHandler = NULL;
		}
		if (gStatusItem != nil) {
			[[NSStatusBar systemStatusBar] removeStatusItem:gStatusItem];
			gStatusItem = nil;
		}
		gMenu.delegate = nil;
		gMenu = nil;
	}
}

void macappMenuClear(void) {
	@autoreleasepool {
		[gMenu removeAllItems];
	}
}

void macappMenuAddItem(const char *title, int cmd, bool enabled, bool checked, bool separator,
                       const char *keyEquivalent, bool shift) {
	@autoreleasepool {
		if (gMenu == nil) {
			return;
		}
		if (separator) {
			[gMenu addItem:[NSMenuItem separatorItem]];
			return;
		}
		NSString *text = [NSString stringWithUTF8String:title] ?: @"";
		NSString *key = keyEquivalent != NULL ? ([NSString stringWithUTF8String:keyEquivalent] ?: @"") : @"";
		SEL action = cmd != 0 ? @selector(menuItemClicked:) : NULL;
		NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:text action:action keyEquivalent:key];
		if (cmd != 0) {
			item.target = gController;
			item.tag = cmd;
		}
		if (key.length > 0) {
			NSEventModifierFlags mods = NSEventModifierFlagCommand;
			if (shift) {
				mods |= NSEventModifierFlagShift;
			}
			item.keyEquivalentModifierMask = mods;
		}
		item.enabled = enabled;
		item.state = checked ? NSControlStateValueOn : NSControlStateValueOff;
		[gMenu addItem:item];
	}
}

void macappDispatch(uintptr_t h) {
	dispatch_async(dispatch_get_main_queue(), ^{
		macappGoInvoke(h);
	});
}

void macappSetTooltip(const char *text) {
	@autoreleasepool {
		NSString *tip = [NSString stringWithUTF8String:text] ?: @"";
		void (^apply)(void) = ^{
			gTooltip = tip;
			if (gStatusItem != nil) {
				gStatusItem.button.toolTip = tip;
			}
		};
		if ([NSThread isMainThread]) {
			apply();
		} else {
			dispatch_async(dispatch_get_main_queue(), apply);
		}
	}
}

static void macappAddNotification(UNNotificationRequest *request) {
	[[UNUserNotificationCenter currentNotificationCenter]
	    addNotificationRequest:request
	     withCompletionHandler:^(NSError *error) {
		     if (error != nil) {
			     macappLog([NSString stringWithFormat:@"[macapp] 알림을 올리지 못했다: %@", error.localizedDescription]);
		     }
	     }];
}

void macappNotify(const char *title, const char *body) {
	@autoreleasepool {
#ifdef MACAPP_GUITEST
		// 화면 테스트 앱이 알림 권한을 요청하지 않도록 알림 센터를 쓰지 않는다. Go 쪽이 이미 로그에 남겼다.
		(void)title;
		(void)body;
		return;
#endif
		if (!macappHasBundleID()) {
			return;
		}
		UNMutableNotificationContent *content = [UNMutableNotificationContent new];
		content.title = [NSString stringWithUTF8String:title] ?: @"";
		content.body = [NSString stringWithUTF8String:body] ?: @"";
		UNNotificationRequest *request = [UNNotificationRequest requestWithIdentifier:[NSUUID UUID].UUIDString
		                                                                      content:content
		                                                                      trigger:nil];
		switch (gNotifyState) {
		case kMacappNotifyReady:
			macappAddNotification(request);
			return;
		case kMacappNotifyPending:
			// 권한 요청의 답을 기다리는 동안 들어온 알림은 답이 오면 함께 올린다. 제목이 같은 알림은 마지막 것만
			// 남겨, 답이 늦어도 지난 알림이 한꺼번에 쏟아지지 않게 한다.
			for (NSUInteger i = gPendingNotifications.count; i > 0; i--) {
				if ([gPendingNotifications[i - 1].content.title isEqualToString:content.title]) {
					[gPendingNotifications removeObjectAtIndex:i - 1];
				}
			}
			[gPendingNotifications addObject:request];
			return;
		default:
			break;
		}
		gNotifyState = kMacappNotifyPending;
		gPendingNotifications = [NSMutableArray arrayWithObject:request];
		[[UNUserNotificationCenter currentNotificationCenter]
		    requestAuthorizationWithOptions:UNAuthorizationOptionAlert
		                  completionHandler:^(BOOL granted, NSError *error) {
			                  dispatch_async(dispatch_get_main_queue(), ^{
				                  NSArray<UNNotificationRequest *> *pending = gPendingNotifications;
				                  gPendingNotifications = nil;
				                  gNotifyState = kMacappNotifyReady;
				                  if (!granted) {
					                  NSString *reason = error != nil ? error.localizedDescription : @"denied";
					                  macappLog([NSString
					                      stringWithFormat:@"[macapp] 알림 권한을 받지 못했다: %@", reason]);
					                  return;
				                  }
				                  for (UNNotificationRequest *r in pending) {
					                  macappAddNotification(r);
				                  }
			                  });
		                  }];
	}
}

#ifdef MACAPP_GUITEST
// 화면 테스트(빌드 태그 guitest)에서만 들어간다. 메뉴 막대 아이콘과 메뉴를 들여다보고, 사람이 하는 일(메뉴 열기,
// 항목 고르기, 단축키 누르기, 시스템 종료)을 앱 안에서 이벤트를 만들어 대신한다. 실제 입력은 쓰지 않는다.

bool macappGTIsMainThread(void) {
	return [NSThread isMainThread];
}

bool macappGTStatusItem(MacappGTStatus *out) {
	@autoreleasepool {
		memset(out, 0, sizeof(*out));
		if (gStatusItem == nil) {
			return false;
		}
		NSStatusBarButton *button = gStatusItem.button;
		NSImage *image = button.image;
		out->visible = gStatusItem.isVisible;
		out->hasMenu = gStatusItem.menu != nil && gStatusItem.menu == gMenu;
		out->hasImage = image != nil;
		if (image != nil) {
			out->iconW = image.size.width;
			out->iconH = image.size.height;
			out->isTemplate = image.isTemplate;
			NSImageRep *rep = image.representations.firstObject;
			if (rep != nil) {
				out->pixelsW = (int)rep.pixelsWide;
				out->pixelsH = (int)rep.pixelsHigh;
			}
		}
		NSWindow *window = button.window;
		out->hasWindow = window != nil;
		if (window != nil) {
			out->winX = window.frame.origin.x;
			out->winY = window.frame.origin.y;
			out->winW = window.frame.size.width;
			out->winH = window.frame.size.height;
		}
		const char *tip = button.toolTip.UTF8String;
		strlcpy(out->tooltip, tip != NULL ? tip : "", sizeof(out->tooltip));
		return true;
	}
}

int macappGTOpenMenu(double seconds) {
	@autoreleasepool {
		if (gStatusItem == nil || gMenu == nil) {
			return -1;
		}
		// 단추를 눌러 메뉴를 실제로 연다. 메뉴 추적은 닫힐 때까지 돌아오지 않으므로, 추적 중에도 도는 타이머로 닫는다.
		NSTimer *closer = [NSTimer timerWithTimeInterval:seconds
		                                          repeats:NO
		                                            block:^(NSTimer *timer) {
			                                            [gMenu cancelTracking];
		                                            }];
		[[NSRunLoop currentRunLoop] addTimer:closer forMode:NSRunLoopCommonModes];
		[gStatusItem.button performClick:nil];
		[closer invalidate];
		return (int)gMenu.numberOfItems;
	}
}

int macappGTMenuItems(MacappGTItem *out, int cap) {
	@autoreleasepool {
		if (gMenu == nil) {
			return -1;
		}
		int n = 0;
		for (NSMenuItem *item in gMenu.itemArray) {
			if (n >= cap) {
				break;
			}
			MacappGTItem *o = &out[n++];
			memset(o, 0, sizeof(*o));
			o->separator = item.isSeparatorItem;
			o->enabled = item.isEnabled;
			o->checked = item.state == NSControlStateValueOn;
			o->tag = (int)item.tag;
			o->hasAction = item.action != NULL;
			o->targetIsController = item.target == gController;
			o->mods = (unsigned long)item.keyEquivalentModifierMask;
			strlcpy(o->title, item.title.UTF8String ?: "", sizeof(o->title));
			strlcpy(o->key, item.keyEquivalent.UTF8String ?: "", sizeof(o->key));
		}
		return n;
	}
}

bool macappGTPerform(int index) {
	@autoreleasepool {
		if (gMenu == nil || index < 0 || index >= gMenu.numberOfItems) {
			return false;
		}
		[gMenu performActionForItemAtIndex:index];
		return true;
	}
}

int32_t macappGTPostHotkey(bool valid) {
	EventRef event = NULL;
	OSStatus st = CreateEvent(NULL, kEventClassKeyboard, kEventHotKeyPressed, 0, kEventAttributeNone, &event);
	if (st != noErr) {
		return st;
	}
	EventHotKeyID hotkeyID = {kMacappHotkeySignature, valid ? kMacappHotkeyID : kMacappHotkeyID + 1};
	st = SetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, sizeof(hotkeyID), &hotkeyID);
	if (st == noErr) {
		st = SendEventToEventTarget(event, GetApplicationEventTarget());
	}
	ReleaseEvent(event);
	return st;
}

bool macappGTHotkeyRegistered(void) {
	return gHotkeyRef != NULL && gHotkeyHandler != NULL;
}

int macappGTShouldTerminate(void) {
	@autoreleasepool {
		return (int)[gController applicationShouldTerminate:NSApp];
	}
}
#endif
