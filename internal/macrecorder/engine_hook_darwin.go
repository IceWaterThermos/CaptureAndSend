//go:build darwin && guitest

package macrecorder

/*
#import <AVFoundation/AVFoundation.h>
#include <stdlib.h>
#import "appkit_darwin.h"
#include "engine_darwin.h"

static uintptr_t mrTestShowWindow(MRRect r, uint32_t rgb) {
	NSPanel *w = [[NSPanel alloc] initWithContentRect:mrCocoaRect(r)
	                                        styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
	                                          backing:NSBackingStoreBuffered
	                                            defer:NO];
	w.releasedWhenClosed = NO;
	w.hidesOnDeactivate = NO;
	w.hasShadow = NO;
	w.level = NSScreenSaverWindowLevel;
	w.backgroundColor = mrColor(rgb);
	[w orderFrontRegardless];
	return (uintptr_t)(__bridge_retained void *)w;
}

static void mrTestCloseWindow(uintptr_t p) {
	NSPanel *w = (__bridge_transfer NSPanel *)(void *)p;
	[w close];
}

typedef struct {
	int width, height, samples;
	double duration;
	char codec[8];
	char error[256];
} MRTestVideo;

// 화면 테스트가 만든 영상 파일을 AVFoundation으로 다시 읽는다. 백그라운드 스레드에서 불러도 된다.
static int mrTestReadVideo(const char *path, MRTestVideo *out) {
	@autoreleasepool {
		AVURLAsset *asset = [AVURLAsset assetWithURL:[NSURL fileURLWithPath:[NSString stringWithUTF8String:path]]];
		__block AVAssetTrack *track = nil;
		dispatch_semaphore_t sem = dispatch_semaphore_create(0);
		[asset loadTracksWithMediaType:AVMediaTypeVideo
		             completionHandler:^(NSArray<AVAssetTrack *> *tracks, NSError *loadError) {
			             track = tracks.firstObject;
			             dispatch_semaphore_signal(sem);
		             }];
		dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
		if (track == nil) {
			strlcpy(out->error, "no video track", sizeof(out->error));
			return 0;
		}
		out->width = (int)track.naturalSize.width;
		out->height = (int)track.naturalSize.height;
		out->duration = CMTimeGetSeconds(asset.duration);
		CMFormatDescriptionRef desc = (__bridge CMFormatDescriptionRef)track.formatDescriptions.firstObject;
		FourCharCode code = CMFormatDescriptionGetMediaSubType(desc);
		snprintf(out->codec, sizeof(out->codec), "%c%c%c%c", (char)(code >> 24), (char)(code >> 16), (char)(code >> 8),
		         (char)code);
		NSError *error = nil;
		AVAssetReader *reader = [AVAssetReader assetReaderWithAsset:asset error:&error];
		AVAssetReaderTrackOutput *output = [AVAssetReaderTrackOutput assetReaderTrackOutputWithTrack:track
		                                                                              outputSettings:nil];
		[reader addOutput:output];
		if (![reader startReading]) {
			strlcpy(out->error, (error ?: reader.error).localizedDescription.UTF8String, sizeof(out->error));
			return 0;
		}
		CMSampleBufferRef sample;
		while ((sample = [output copyNextSampleBuffer]) != NULL) {
			out->samples += (int)CMSampleBufferGetNumSamples(sample);
			CFRelease(sample);
		}
		return 1;
	}
}

// mrTestVideoFrame은 영상의 seconds초 장면을 sRGB RGBA로 풀어 pix(width×height×4)에 채운다.
static int mrTestVideoFrame(const char *path, double seconds, uint8_t *pix, int width, int height) {
	@autoreleasepool {
		AVURLAsset *asset = [AVURLAsset assetWithURL:[NSURL fileURLWithPath:[NSString stringWithUTF8String:path]]];
		AVAssetImageGenerator *gen = [AVAssetImageGenerator assetImageGeneratorWithAsset:asset];
		gen.requestedTimeToleranceBefore = kCMTimeZero;
		gen.requestedTimeToleranceAfter = kCMTimeZero;
		__block CGImageRef image = NULL;
		dispatch_semaphore_t sem = dispatch_semaphore_create(0);
		[gen generateCGImageAsynchronouslyForTime:CMTimeMakeWithSeconds(seconds, 600)
		                        completionHandler:^(CGImageRef img, CMTime actual, NSError *error) {
			                        image = img != NULL ? CGImageRetain(img) : NULL;
			                        dispatch_semaphore_signal(sem);
		                        }];
		dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
		if (image == NULL) {
			return 0;
		}
		CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
		CGContextRef ctx = CGBitmapContextCreate(pix, (size_t)width, (size_t)height, 8, (size_t)width * 4, cs,
		                                         kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
		CGColorSpaceRelease(cs);
		if (ctx == NULL) {
			CGImageRelease(image);
			return 0;
		}
		CGContextDrawImage(ctx, CGRectMake(0, 0, width, height), image);
		CGContextRelease(ctx);
		CGImageRelease(image);
		return 1;
	}
}
*/
import "C"

import (
	"fmt"
	"image"
	"time"
	"unsafe"
)

// 화면 테스트가 녹화 엔진에 장면을 넣고, 만들어진 영상 파일을 다시 읽는 도구다. 엔진을 건드리는 함수는 메인 스레드에서
// 부른다.

// gtResetSource는 앞 테스트가 정한 장면을 지운다. 이 상태로 녹화하면 첫 장면이 오지 않는다.
func gtResetSource() {
	C.mrRecTestReset()
}

// gtAddFrame은 녹화를 시작한 지 at 뒤에 화면이 img로 바뀌게 한다. img의 크기는 영상 크기와 같아야 한다.
func gtAddFrame(img *image.RGBA, at time.Duration) {
	b := img.Bounds()
	C.mrRecTestAddFrame((*C.uint8_t)(unsafe.Pointer(&img.Pix[0])), C.int(b.Dx()), C.int(b.Dy()), C.int(at.Milliseconds()))
}

// gtFailAt은 at 뒤에 macOS가 화면 전달을 끊게 한다. userStopped이면 사용자가 메뉴 막대에서 멈춘 경우다.
func gtFailAt(at time.Duration, userStopped bool) {
	c := C.int(0)
	if userStopped {
		c = 1
	}
	C.mrRecTestFailAt(C.int(at.Milliseconds()), c)
}

// gtBreakWriter는 gtFailAt이 화면 전달을 끊기 직전에 파일 쓰기도 깨뜨린다.
func gtBreakWriter() { C.mrRecTestBreakWriter() }

// GTSetSource는 다음 녹화부터 화면 대신 img를 장면으로 쓴다. img의 크기는 영상 크기와 같아야 한다. failAt이 0보다 크면
// 녹화를 시작한 지 그만큼 뒤에 macOS가 화면 전달을 끊고, img가 nil이면 장면 없이 끊는다. 다른 패키지의 화면 테스트가 쓴다.
func GTSetSource(img *image.RGBA, failAt time.Duration) {
	gtResetSource()
	if img != nil {
		gtAddFrame(img, 0)
	}
	if failAt > 0 {
		gtFailAt(failAt, false)
	}
}

// GTStarted는 진행 중인 녹화가 첫 장면을 받았는지 알려 준다. 메인 스레드에서 부른다.
func (m *Manager) GTStarted() bool {
	return m.active != nil && !m.active.hud.startedAt.IsZero()
}

// gtUseOwnWindows는 넣은 장면 대신 실제 ScreenCaptureKit으로 이 앱의 창만 찍게 한다.
func gtUseOwnWindows() {
	C.mrRecTestUseOwnWindows()
}

// gtShowWindow는 Quartz 전역 좌표 r에 색 rgb(0xRRGGBB)로 칠한 창을 띄우고 그 창을 닫는 함수를 돌려준다.
func gtShowWindow(r rect, rgb uint32) (closeWindow func()) {
	w := C.mrTestShowWindow(toMRRect(r), C.uint32_t(rgb))
	return func() { C.mrTestCloseWindow(w) }
}

// gtMainDisplay는 주 화면의 번호(CGDirectDisplayID)다.
func gtMainDisplay() uint32 {
	return uint32(C.CGMainDisplayID())
}

// gtSetStartTimeout은 첫 장면을 기다리는 시간을 바꾼다.
func gtSetStartTimeout(d time.Duration) {
	C.mrRecTestSetTimeout(C.double(d.Seconds()))
}

// gtVideo는 영상 파일에서 읽은 정보다.
type gtVideo struct {
	Codec         string
	Width, Height int
	Samples       int
	Duration      time.Duration
}

func gtReadVideo(path string) (gtVideo, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var v C.MRTestVideo
	if C.mrTestReadVideo(cpath, &v) == 0 {
		return gtVideo{}, fmt.Errorf("cannot read %s: %s", path, C.GoString(&v.error[0]))
	}
	return gtVideo{
		Codec:    C.GoString(&v.codec[0]),
		Width:    int(v.width),
		Height:   int(v.height),
		Samples:  int(v.samples),
		Duration: time.Duration(float64(v.duration) * float64(time.Second)),
	}, nil
}

// gtVideoFrame은 영상의 at 시점 장면을 푼다.
func gtVideoFrame(path string, at time.Duration, w, h int) (*image.RGBA, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if C.mrTestVideoFrame(cpath, C.double(at.Seconds()), (*C.uint8_t)(unsafe.Pointer(&img.Pix[0])), C.int(w), C.int(h)) == 0 {
		return nil, fmt.Errorf("cannot decode %s at %v", path, at)
	}
	return img, nil
}
