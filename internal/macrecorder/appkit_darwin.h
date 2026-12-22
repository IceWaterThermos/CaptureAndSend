// macrecorder의 Objective-C 파일이 함께 쓰는 AppKit 도우미다. Go에서는 읽지 않는다.
#ifndef MACRECORDER_APPKIT_DARWIN_H
#define MACRECORDER_APPKIT_DARWIN_H

#import <AppKit/AppKit.h>

#include "common_darwin.h"

// mrCocoaRect는 Quartz 전역 좌표를 Cocoa 전역 좌표(주 화면 왼쪽 아래 원점)로, mrQuartzRect는 반대로 바꾼다.
NSRect mrCocoaRect(MRRect r);
MRRect mrQuartzRect(NSRect r);
// mrColor는 0xRRGGBB를 불투명한 sRGB 색으로 바꾼다.
NSColor *mrColor(uint32_t rgb);

#endif
