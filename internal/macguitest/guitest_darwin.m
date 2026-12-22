//go:build darwin && guitest

#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

#include "guitest_darwin.h"
#include "_cgo_export.h"

void mgtInitApp(void) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	}
}

void mgtRunApp(void) {
	@autoreleasepool {
		[NSApp run];
	}
}

void mgtStopApp(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
	  [NSApp stop:nil];
	  // stop:은 다음 이벤트를 처리한 뒤에야 루프를 끝내므로 빈 이벤트를 넣는다.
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
	});
}

void mgtRunOnMain(uintptr_t h) {
	if ([NSThread isMainThread]) {
		mgtGoRun(h);
		return;
	}
	dispatch_sync(dispatch_get_main_queue(), ^{
	  mgtGoRun(h);
	});
}

int mgtWindows(MGTWindow *out, int max) {
	@autoreleasepool {
		int n = 0;
		for (NSWindow *w in NSApp.windows) {
			if (n >= max) {
				break;
			}
			MGTWindow *o = &out[n++];
			memset(o, 0, sizeof(*o));
			o->number = (int)w.windowNumber;
			o->x = w.frame.origin.x;
			o->y = w.frame.origin.y;
			o->w = w.frame.size.width;
			o->h = w.frame.size.height;
			o->level = (int)w.level;
			o->visible = w.visible ? 1 : 0;
			o->key = w.keyWindow ? 1 : 0;
			strlcpy(o->cls, NSStringFromClass([w class]).UTF8String, sizeof(o->cls));
		}
		return n;
	}
}

int mgtScreens(MGTScreen *out, int max) {
	@autoreleasepool {
		int n = 0;
		for (NSScreen *s in NSScreen.screens) {
			if (n >= max) {
				break;
			}
			MGTScreen *o = &out[n++];
			o->x = s.frame.origin.x;
			o->y = s.frame.origin.y;
			o->w = s.frame.size.width;
			o->h = s.frame.size.height;
			o->vx = s.visibleFrame.origin.x;
			o->vy = s.visibleFrame.origin.y;
			o->vw = s.visibleFrame.size.width;
			o->vh = s.visibleFrame.size.height;
			o->scale = s.backingScaleFactor;
		}
		return n;
	}
}

static NSWindow *mgtWindow(int num) {
	return [NSApp windowWithWindowNumber:num];
}

static NSEventModifierFlags mgtMods(int mods) {
	NSEventModifierFlags f = 0;
	if (mods & 1) {
		f |= NSEventModifierFlagShift;
	}
	if (mods & 4) {
		f |= NSEventModifierFlagOption;
	}
	if (mods & 8) {
		f |= NSEventModifierFlagCommand;
	}
	return f;
}

// mgtMouse는 창 내용의 왼쪽 위가 원점인 좌표 (x, y)에 마우스 이벤트를 만들어 그 창에 바로 보낸다(sendEvent).
// 창이 없으면 0이다. 화면이 잠겨 이 앱이 앞으로 나오지 못해도 이벤트가 그 창에 닿도록 NSApp을 거치지 않는다.
int mgtMouse(int num, int kind, double x, double y, int clicks, int mods) {
	@autoreleasepool {
		NSWindow *w = mgtWindow(num);
		if (w == nil) {
			return 0;
		}
		static const NSEventType types[] = {
		    NSEventTypeLeftMouseDown,  NSEventTypeLeftMouseUp, NSEventTypeLeftMouseDragged,
		    NSEventTypeRightMouseDown, NSEventTypeRightMouseUp,
		};
		if (kind < 0 || kind >= (int)(sizeof(types) / sizeof(types[0]))) {
			return 0;
		}
		NSEventType type = types[kind];
		NSRect cr = [w contentRectForFrameRect:w.frame];
		NSPoint loc = NSMakePoint(cr.origin.x - w.frame.origin.x + x,
		                          cr.origin.y - w.frame.origin.y + cr.size.height - y);
		BOOL pressed = type == NSEventTypeLeftMouseDown || type == NSEventTypeLeftMouseDragged ||
		               type == NSEventTypeRightMouseDown;
		NSEvent *ev = [NSEvent mouseEventWithType:type
		                                 location:loc
		                            modifierFlags:mgtMods(mods)
		                                timestamp:[NSProcessInfo processInfo].systemUptime
		                             windowNumber:num
		                                  context:nil
		                              eventNumber:0
		                               clickCount:clicks
		                                 pressure:pressed ? 1.0f : 0.0f];
		if (ev == nil) {
			return 0;
		}
		[w sendEvent:ev];
		return 1;
	}
}

// mgtKey는 키를 눌렀다 떼는 이벤트를 창 num에 바로 보낸다. 창의 첫 응답자가 keyDown:으로 받는다. 키 창이 아니어도
// 닿으므로, 키 창에서만 동작하는 단축키 경로(performKeyEquivalent:)는 이 함수로 시험하지 않는다. repeat가 0이 아니면
// 키를 누르고 있을 때의 반복 입력으로 보낸다. 창이 없으면 0이다.
int mgtKey(int num, int keyCode, const char *chars, int mods, int repeat) {
	@autoreleasepool {
		NSWindow *w = mgtWindow(num);
		if (w == nil) {
			return 0;
		}
		NSString *s = chars != NULL ? ([NSString stringWithUTF8String:chars] ?: @"") : @"";
		NSEventModifierFlags f = mgtMods(mods);
		NSTimeInterval now = [NSProcessInfo processInfo].systemUptime;
		NSEvent *down = [NSEvent keyEventWithType:NSEventTypeKeyDown
		                                 location:NSZeroPoint
		                            modifierFlags:f
		                                timestamp:now
		                             windowNumber:num
		                                  context:nil
		                               characters:s
		                charactersIgnoringModifiers:s
		                                isARepeat:repeat != 0
		                                  keyCode:(unsigned short)keyCode];
		NSEvent *up = [NSEvent keyEventWithType:NSEventTypeKeyUp
		                               location:NSZeroPoint
		                          modifierFlags:f
		                              timestamp:now
		                           windowNumber:num
		                                context:nil
		                             characters:s
		              charactersIgnoringModifiers:s
		                              isARepeat:NO
		                                keyCode:(unsigned short)keyCode];
		if (down == nil || up == nil) {
			return 0;
		}
		[w sendEvent:down];
		[w sendEvent:up];
		return 1;
	}
}

// mgtSnapshot은 창 내용 뷰를 그려 sRGB RGBA(위 줄부터, 알파 미리 곱함)로 돌려준다. useLayer가 0이 아니면
// 뷰의 레이어를 그린다(layer.contents로 그리는 뷰). 돌려준 버퍼는 부른 쪽이 free한다.
int mgtSnapshot(int num, int useLayer, uint8_t **outPix, int *outW, int *outH) {
	@autoreleasepool {
		NSWindow *w = mgtWindow(num);
		NSView *v = w.contentView;
		if (v == nil) {
			return 0;
		}
		CGFloat scale = w.backingScaleFactor > 0 ? w.backingScaleFactor : 1;
		size_t W = (size_t)llround(v.bounds.size.width * scale);
		size_t H = (size_t)llround(v.bounds.size.height * scale);
		if (W == 0 || H == 0) {
			return 0;
		}
		uint8_t *buf = calloc(W * H * 4, 1);
		if (buf == NULL) {
			return 0;
		}
		CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
		CGContextRef ctx = CGBitmapContextCreate(buf, W, H, 8, W * 4, cs,
		                                         kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
		CGColorSpaceRelease(cs);
		if (ctx == NULL) {
			free(buf);
			return 0;
		}
		if (useLayer && v.layer != nil) {
			[v.layer layoutIfNeeded];
			CGContextScaleCTM(ctx, scale, scale);
			if (v.layer.geometryFlipped || v.isFlipped) {
				CGContextTranslateCTM(ctx, 0, v.bounds.size.height);
				CGContextScaleCTM(ctx, 1, -1);
			}
			[v.layer renderInContext:ctx];
		} else {
			NSBitmapImageRep *rep = [v bitmapImageRepForCachingDisplayInRect:v.bounds];
			[v cacheDisplayInRect:v.bounds toBitmapImageRep:rep];
			CGImageRef img = rep.CGImage;
			if (img != NULL) {
				CGContextDrawImage(ctx, CGRectMake(0, 0, W, H), img);
			}
		}
		CGContextRelease(ctx);
		*outPix = buf;
		*outW = (int)W;
		*outH = (int)H;
		return 1;
	}
}

static NSPasteboard *mgtPasteboard(void) {
	return [NSPasteboard pasteboardWithName:@MGTTestPasteboard];
}

void mgtClearPasteboard(void) {
	@autoreleasepool {
		[mgtPasteboard() clearContents];
	}
}

int mgtPasteboardPNG(uint8_t **out, int *outLen) {
	@autoreleasepool {
		NSData *d = [mgtPasteboard() dataForType:NSPasteboardTypePNG];
		if (d.length == 0) {
			return 0;
		}
		uint8_t *buf = malloc(d.length);
		if (buf == NULL) {
			return 0;
		}
		memcpy(buf, d.bytes, d.length);
		*out = buf;
		*outLen = (int)d.length;
		return 1;
	}
}

// mgtReleasePasteboard는 테스트 클립보드를 클립보드 서버에서 놓아준다. 이름 붙인 클립보드는 놓아주지 않으면
// 로그아웃할 때까지 남는다.
void mgtReleasePasteboard(void) {
	@autoreleasepool {
		[mgtPasteboard() releaseGlobally];
	}
}

int mgtAppIsActive(void) {
	return NSApp.isActive ? 1 : 0;
}
