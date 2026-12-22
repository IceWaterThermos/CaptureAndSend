// 화면 영역을 H.264 MP4로 녹화하는 엔진이다. ScreenCaptureKit(SCStream)이 화면이 바뀔 때마다 장면을 보내면 가장 최근
// 장면을 붙잡아 두고, 타이머가 1/fps초마다 그 장면을 AVAssetWriter에 쓴다. SCStream은 화면이 바뀌지 않으면 장면을
// 보내지 않으므로, 받는 대로 쓰면 멈춘 화면에서 영상이 끊기거나 짧아진다.
//
// 상태는 모두 녹화마다 하나씩 있는 직렬 큐에서만 읽고 쓴다.

#import <AVFoundation/AVFoundation.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include <time.h>
#include <unistd.h>

#import "appkit_darwin.h"
#include "engine_darwin.h"
#include "_cgo_export.h"

// 첫 장면을 기다리는 최대 시간(초)이다. 이 시간이 지나도 macOS가 장면을 주지 않으면 실패로 끝낸다.
static const double kMRRecStartTimeoutSec = 10;

@interface MRRecSession : NSObject <SCStreamOutput, SCStreamDelegate>
- (instancetype)initWithHandle:(uint64_t)handle config:(MRRecConfig)config url:(NSURL *)url;
- (void)begin;
- (void)stop:(BOOL)cancel;
@end

// gRecSession은 진행 중인 녹화다. 메인 스레드에서만 읽고 쓴다.
static MRRecSession *gRecSession;
static uint64_t gRecHandle;

#ifdef MACRECORDER_GUITEST
static NSMutableArray<NSDictionary *> *gRecTestFrames;
static int gRecTestFailAtMs = -1;
static BOOL gRecTestUserStopped;
static BOOL gRecTestBreakWriter;
static double gRecTestTimeoutSec = kMRRecStartTimeoutSec;
static BOOL gRecTestOwnWindows;
#endif

@implementation MRRecSession {
	uint64_t _handle;
	MRRecConfig _config;
	NSURL *_url;
	dispatch_queue_t _queue;
	id<NSObject> _activity;

	AVAssetWriter *_writer;
	AVAssetWriterInput *_input;
	AVAssetWriterInputPixelBufferAdaptor *_adaptor;
	SCStream *_stream;
	dispatch_source_t _timer;
	CVPixelBufferRef _latest; // 화면의 가장 최근 장면
	NSMutableData *_thumb;
	uint64_t _startNs;  // 첫 장면을 쓴 때
	double _startedAt;  // 첫 장면을 쓴 시각(1970년부터 센 초)
	int _lastIndex;     // 마지막에 쓴 장면의 자리(1/fps초 단위). 아직 없으면 -1이다
	int _frames;        // 영상의 길이(1/fps초 단위). 끝낼 때 정한다
	BOOL _ended;        // 끝내는 중이거나 끝났다. 더 쓰지 않는다
	NSString *_early;   // macOS가 화면 전달을 일찍 끊은 까닭
}

- (instancetype)initWithHandle:(uint64_t)handle config:(MRRecConfig)config url:(NSURL *)url {
	self = [super init];
	if (self != nil) {
		_handle = handle;
		_config = config;
		_url = url;
		_queue = dispatch_queue_create("CaptureAgent.recorder",
		                               dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL,
		                                                                       QOS_CLASS_USER_INITIATED, 0));
		_lastIndex = -1;
	}
	return self;
}

- (void)dealloc {
	CVPixelBufferRelease(_latest);
}

- (void)begin {
	// 메뉴 막대 앱은 뒤에 있을 때가 많다. 녹화하는 동안 App Nap이 타이머를 늦추지 않게 한다.
	_activity = [NSProcessInfo.processInfo beginActivityWithOptions:NSActivityUserInitiated | NSActivityLatencyCritical
	                                                         reason:@"Recording the screen"];
	double timeout = kMRRecStartTimeoutSec;
#ifdef MACRECORDER_GUITEST
	timeout = gRecTestTimeoutSec;
#endif
	dispatch_async(_queue, ^{
	  if (self->_ended) {
		  return;
	  }
	  NSString *error = [self openWriter];
	  if (error != nil) {
		  [self fail:error];
		  return;
	  }
	  [self openSource];
	});
	__weak MRRecSession *weak = self;
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(timeout * NSEC_PER_SEC)), _queue, ^{
	  MRRecSession *s = weak;
	  if (s != nil && !s->_ended && s->_lastIndex < 0) {
		  [s fail:@"macOS did not respond in time"];
	  }
	});
}

- (void)stop:(BOOL)cancel {
	dispatch_async(_queue, ^{
	  if (self->_ended) {
		  return;
	  }
	  if (cancel) {
		  [self closeSource];
		  [self->_writer cancelWriting];
		  [self report:MRRecCancelled error:nil];
	  } else {
		  [self finish];
	  }
	});
}

// --- 파일 쓰기 ---

static NSString *writerError(AVAssetWriter *writer) {
	return writer.error.localizedDescription ?: @"cannot write the video file";
}

// openWriter는 MP4 파일을 열고 쓸 준비를 한다. 실패하면 까닭을 돌려준다.
- (NSString *)openWriter {
	NSError *error = nil;
	_writer = [AVAssetWriter assetWriterWithURL:_url fileType:AVFileTypeMPEG4 error:&error];
	if (_writer == nil) {
		return error.localizedDescription ?: @"cannot create the video file";
	}
	// 재생 정보를 파일 앞에 두어, 다 내려받기 전에도 재생할 수 있게 한다.
	_writer.shouldOptimizeForNetworkUse = YES;
	// 화면 색(sRGB)을 그대로 적어 두어 재생할 때 밝기가 달라지지 않게 한다. macOS 14는 sRGB 전달 함수를 적지 못하므로
	// 가장 가까운 BT.709를 쓴다.
	NSString *transfer = AVVideoTransferFunction_ITU_R_709_2;
	if (@available(macOS 15.0, *)) {
		transfer = AVVideoTransferFunction_IEC_sRGB;
	}
	NSDictionary *settings = @{
		AVVideoCodecKey : AVVideoCodecTypeH264,
		AVVideoWidthKey : @(_config.width),
		AVVideoHeightKey : @(_config.height),
		AVVideoColorPropertiesKey : @{
			AVVideoColorPrimariesKey : AVVideoColorPrimaries_ITU_R_709_2,
			AVVideoTransferFunctionKey : transfer,
			AVVideoYCbCrMatrixKey : AVVideoYCbCrMatrix_ITU_R_709_2,
		},
		AVVideoCompressionPropertiesKey : @{
			AVVideoAverageBitRateKey : @(_config.bitrate),
			AVVideoExpectedSourceFrameRateKey : @(_config.fps),
			AVVideoMaxKeyFrameIntervalKey : @(_config.fps * 2),
			AVVideoProfileLevelKey : AVVideoProfileLevelH264HighAutoLevel,
			AVVideoAllowFrameReorderingKey : @NO,
		},
	};
	if (![_writer canApplyOutputSettings:settings forMediaType:AVMediaTypeVideo]) {
		return @"this Mac cannot encode a video of this size";
	}
	_input = [AVAssetWriterInput assetWriterInputWithMediaType:AVMediaTypeVideo outputSettings:settings];
	_input.expectsMediaDataInRealTime = YES;
	_adaptor = [AVAssetWriterInputPixelBufferAdaptor
	    assetWriterInputPixelBufferAdaptorWithAssetWriterInput:_input
	                               sourcePixelBufferAttributes:@{
		                               (id)kCVPixelBufferPixelFormatTypeKey : @(kCVPixelFormatType_32BGRA)
	                               }];
	if (![_writer canAddInput:_input]) {
		return @"this Mac cannot encode a video of this size";
	}
	[_writer addInput:_input];
	if (![_writer startWriting]) {
		return writerError(_writer);
	}
	[_writer startSessionAtSourceTime:kCMTimeZero];
	return nil;
}

static uint64_t uptimeNs(void) {
	return clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
}

- (void)startTimer {
	uint64_t interval = NSEC_PER_SEC / (uint64_t)_config.fps;
	_timer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, DISPATCH_TIMER_STRICT, _queue);
	dispatch_source_set_timer(_timer, dispatch_time(DISPATCH_TIME_NOW, (int64_t)interval), interval, NSEC_PER_MSEC);
	__weak MRRecSession *weak = self;
	dispatch_source_set_event_handler(_timer, ^{
	  [weak tick];
	});
	dispatch_resume(_timer);
}

// indexNow는 첫 장면부터 지금까지의 시간을 1/fps초 단위로 반올림한 값이다.
- (int)indexNow {
	return (int)llround((double)(uptimeNs() - _startNs) * _config.fps / NSEC_PER_SEC);
}

// tick은 가장 최근 장면을 지금 시각의 자리에 쓴다. 쓰지 못하고 지나간 자리는 앞 장면이 이어지므로 재생 속도는 실제
// 시간과 같다. 최대 길이에 이르면 녹화를 끝낸다.
- (void)tick {
	if (_ended || _latest == NULL) {
		return;
	}
	int index = 0;
	if (_lastIndex >= 0) {
		index = [self indexNow];
		if (index >= _config.maxFrames) {
			[self finish];
			return;
		}
		if (index <= _lastIndex) {
			return;
		}
	}
	if (_writer.status != AVAssetWriterStatusWriting) {
		[self fail:writerError(_writer)];
		return;
	}
	if (!_input.readyForMoreMediaData) {
		return;
	}
	if (![_adaptor appendPixelBuffer:_latest withPresentationTime:CMTimeMake(index, _config.fps)]) {
		[self fail:writerError(_writer)];
		return;
	}
	BOOL first = _lastIndex < 0;
	_lastIndex = index;
	if (!first) {
		return;
	}
	_startNs = uptimeNs();
	_startedAt = NSDate.date.timeIntervalSince1970;
	if (_timer != nil) {
		dispatch_source_cancel(_timer);
	}
	[self startTimer];
	// 큰 장면은 복사하는 데 시간이 걸린다. 타이머가 첫 장면의 시각에서 밀리지 않게 타이머를 먼저 건다.
	[self keepThumb:_latest];
	uint64_t handle = _handle;
	dispatch_async(dispatch_get_main_queue(), ^{
	  macrecorderGoRecStarted(handle);
	});
}

// handleFrame은 화면의 새 장면을 받는다.
- (void)handleFrame:(CVPixelBufferRef)frame {
	if (_ended) {
		return;
	}
	// 장면의 색을 적어 둔다. 적혀 있지 않으면 인코더가 크기로 색 공간을 짐작한다.
	CVBufferSetAttachment(frame, kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_ITU_R_709_2,
	                      kCVAttachmentMode_ShouldPropagate);
	CVBufferSetAttachment(frame, kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_sRGB,
	                      kCVAttachmentMode_ShouldPropagate);
	CVPixelBufferRetain(frame);
	CVPixelBufferRelease(_latest);
	_latest = frame;
	if (_lastIndex < 0) {
		[self tick];
		if (!_ended && _lastIndex < 0 && _timer == nil) {
			// 인코더가 아직 받을 준비가 되지 않았다. 타이머가 이어서 해 본다.
			[self startTimer];
		}
	}
}

// keepThumb은 첫 장면을 RGBA로 복사해 둔다.
- (void)keepThumb:(CVPixelBufferRef)frame {
	size_t w = (size_t)_config.width, h = (size_t)_config.height;
	if (CVPixelBufferGetWidth(frame) < w || CVPixelBufferGetHeight(frame) < h ||
	    CVPixelBufferLockBaseAddress(frame, kCVPixelBufferLock_ReadOnly) != kCVReturnSuccess) {
		return;
	}
	const uint8_t *base = CVPixelBufferGetBaseAddress(frame);
	size_t stride = CVPixelBufferGetBytesPerRow(frame);
	NSMutableData *data = [NSMutableData dataWithLength:w * h * 4];
	uint8_t *dst = data.mutableBytes;
	if (base != NULL && dst != NULL) {
		for (size_t y = 0; y < h; y++) {
			const uint8_t *s = base + y * stride;
			for (size_t x = 0; x < w; x++, s += 4, dst += 4) {
				dst[0] = s[2];
				dst[1] = s[1];
				dst[2] = s[0];
				dst[3] = 255;
			}
		}
		_thumb = data;
	}
	CVPixelBufferUnlockBaseAddress(frame, kCVPixelBufferLock_ReadOnly);
}

// --- 끝내기 ---

// closeSource는 화면 받기를 멈춘다. 이 뒤로는 장면을 쓰지 않는다.
- (void)closeSource {
	_ended = YES;
	if (_timer != nil) {
		dispatch_source_cancel(_timer);
		_timer = nil;
	}
	if (_stream != nil) {
		// 화면 받기가 이미 끊겼으면 오류가 오지만, 바라던 상태이므로 버린다.
		[_stream stopCaptureWithCompletionHandler:^(NSError *error){
		}];
		_stream = nil;
	}
	CVPixelBufferRelease(_latest);
	_latest = NULL;
}

- (void)fail:(NSString *)error {
	[self closeSource];
	if (_writer.status == AVAssetWriterStatusWriting) {
		[_writer cancelWriting];
	}
	[self report:MRRecFailed error:error];
}

- (void)finish {
	if (_lastIndex < 0) {
		[self fail:@"no video frames captured"];
		return;
	}
	if (_writer.status != AVAssetWriterStatusWriting) {
		[self fail:writerError(_writer)];
		return;
	}
	// 마지막 장면은 멈춘 때까지 이어진다.
	_frames = MIN(MAX([self indexNow], _lastIndex + 1), _config.maxFrames);
	[self closeSource];
	@try {
		[_input markAsFinished];
		[_writer endSessionAtSourceTime:CMTimeMake(_frames, _config.fps)];
		[_writer finishWritingWithCompletionHandler:^{
		  dispatch_async(self->_queue, ^{
		    if (self->_writer.status == AVAssetWriterStatusCompleted) {
			    [self report:MRRecSaved error:self->_early];
		    } else {
			    [self report:MRRecFailed error:writerError(self->_writer)];
		    }
		  });
		}];
	} @catch (NSException *e) {
		// 상태를 본 뒤에 쓰기가 실패하면(디스크가 가득 참 등) 위의 호출이 예외를 던진다.
		[self fail:writerError(_writer)];
	}
}

- (void)report:(int)status error:(NSString *)error {
	MRRecResult result = {
		.status = status,
		.frames = _frames,
		.startedAt = _startedAt,
		.thumb = _thumb.bytes,
		.error = error.UTF8String,
	};
	macrecorderGoRecFinished(_handle, &result);
	_thumb = nil;
	if (_activity != nil) {
		[NSProcessInfo.processInfo endActivity:_activity];
		_activity = nil;
	}
	uint64_t handle = _handle;
	dispatch_async(dispatch_get_main_queue(), ^{
	  if (gRecHandle == handle) {
		  gRecSession = nil;
		  gRecHandle = 0;
	  }
	  macrecorderGoRecDone(handle);
	});
}

// --- 화면 받기 ---

// sourceStopped는 macOS가 화면 전달을 끊었을 때(사용자가 메뉴 막대에서 멈춤, 모니터를 뽑음 등) 부른다. 그때까지 찍은
// 장면이 있으면 저장한다.
- (void)sourceStopped:(NSError *)error {
	if (_ended) {
		return;
	}
	if (_lastIndex >= 0) {
		_early = error.localizedDescription ?: @"unknown error";
		[self finish];
		return;
	}
	[self fail:error.localizedDescription ?: @"macOS stopped the screen capture"];
}

#ifdef MACRECORDER_GUITEST

- (void)openSource {
	if (gRecTestOwnWindows) {
		if (@available(macOS 14.4, *)) {
			[SCShareableContent
			    getCurrentProcessShareableContentWithCompletionHandler:^(SCShareableContent *content, NSError *error) {
				    [self openContent:content error:error];
			    }];
			return;
		}
	}
	NSArray<NSDictionary *> *frames = [gRecTestFrames copy];
	for (NSDictionary *f in frames) {
		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, [f[@"atMs"] longLongValue] * NSEC_PER_MSEC), _queue, ^{
		  [self handleFrame:(__bridge CVPixelBufferRef)f[@"frame"]];
		});
	}
	if (gRecTestFailAtMs >= 0) {
		NSInteger code = gRecTestUserStopped ? SCStreamErrorUserStopped : SCStreamErrorInternalError;
		NSError *error = [NSError errorWithDomain:SCStreamErrorDomain
		                                     code:code
		                                 userInfo:@{NSLocalizedDescriptionKey : @"the test stopped the capture"}];
		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)gRecTestFailAtMs * NSEC_PER_MSEC), _queue, ^{
		  if (gRecTestBreakWriter) {
			  [self->_writer cancelWriting];
		  }
		  [self sourceStopped:error];
		});
	}
}

#else

- (void)openSource {
	[SCShareableContent getShareableContentWithCompletionHandler:^(SCShareableContent *content, NSError *error) {
	  [self openContent:content error:error];
	}];
}

#endif

// openContent는 찍을 수 있는 화면의 목록을 받으면 불린다.
- (void)openContent:(SCShareableContent *)content error:(NSError *)error {
	dispatch_async(_queue, ^{
	  if (self->_ended) {
		  return;
	  }
	  if (content == nil) {
		  [self fail:error.localizedDescription ?: @"cannot list displays"];
		  return;
	  }
	  [self openStream:content];
	});
}

- (void)openStream:(SCShareableContent *)content {
	SCDisplay *display = nil;
	for (SCDisplay *d in content.displays) {
		if (d.displayID == _config.displayID) {
			display = d;
			break;
		}
	}
	if (display == nil) {
		[self fail:@"the display is not available for capture"];
		return;
	}
	// 이 앱의 창을 빼고 찍는다. 멈춤 막대와 빨간 테두리, 떠 있는 캡처 창은 영상에 들어가지 않는다.
	SCRunningApplication *me = nil;
	pid_t pid = getpid();
	for (SCRunningApplication *app in content.applications) {
		if (app.processID == pid) {
			me = app;
			break;
		}
	}
	SCContentFilter *filter =
	    me != nil ? [[SCContentFilter alloc] initWithDisplay:display excludingApplications:@[ me ] exceptingWindows:@[]]
	              : [[SCContentFilter alloc] initWithDisplay:display excludingWindows:@[]];
#ifdef MACRECORDER_GUITEST
	// 화면 테스트는 화면 기록 권한 없이도 찍을 수 있는 것, 곧 이 앱의 창만 찍는다.
	filter = [[SCContentFilter alloc] initWithDisplay:display includingWindows:content.windows];
#endif
	SCStreamConfiguration *config = [SCStreamConfiguration new];
	config.sourceRect = CGRectMake(_config.source.x, _config.source.y, _config.source.w, _config.source.h);
	config.width = (size_t)_config.width;
	config.height = (size_t)_config.height;
	config.captureResolution = SCCaptureResolutionBest;
	config.pixelFormat = kCVPixelFormatType_32BGRA;
	config.colorSpaceName = kCGColorSpaceSRGB;
	config.showsCursor = NO;
	// 쓰는 것보다 두 배 자주 받아, 쓰는 때의 장면이 화면보다 많이 늦지 않게 한다.
	config.minimumFrameInterval = CMTimeMake(1, _config.fps * 2);

	SCStream *stream = [[SCStream alloc] initWithFilter:filter configuration:config delegate:self];
	NSError *error = nil;
	if (![stream addStreamOutput:self type:SCStreamOutputTypeScreen sampleHandlerQueue:_queue error:&error]) {
		[self fail:error.localizedDescription ?: @"cannot capture the display"];
		return;
	}
	_stream = stream;
	[stream startCaptureWithCompletionHandler:^(NSError *startError) {
	  dispatch_async(self->_queue, ^{
	    if (startError != nil) {
		    [self sourceStopped:startError];
	    } else if (self->_ended) {
		    // 화면 받기가 시작되기 전에 끝냈다. 그때 부른 멈춤은 듣지 않았을 수 있으므로 다시 멈춘다.
		    [stream stopCaptureWithCompletionHandler:^(NSError *stopError){
		    }];
	    }
	  });
	}];
}

- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sample ofType:(SCStreamOutputType)type {
	if (type != SCStreamOutputTypeScreen || !CMSampleBufferIsValid(sample)) {
		return;
	}
	CVImageBufferRef image = CMSampleBufferGetImageBuffer(sample);
	if (image == NULL) {
		return; // 화면이 바뀌지 않았다는 알림에는 장면이 없다
	}
	NSArray<NSDictionary *> *attachments =
	    (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sample, false);
	NSNumber *status = attachments.firstObject[SCStreamFrameInfoStatus];
	if (status != nil && status.integerValue != SCFrameStatusComplete && status.integerValue != SCFrameStatusStarted) {
		return; // 꺼지거나 비어 있는 화면이다
	}
	[self handleFrame:image];
}

- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
	dispatch_async(_queue, ^{
	  [self sourceStopped:error];
	});
}

@end

void mrRecStart(uint64_t handle, const MRRecConfig *config, const char *path) {
	NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
	MRRecSession *session = [[MRRecSession alloc] initWithHandle:handle config:*config url:url];
	gRecSession = session;
	gRecHandle = handle;
	[session begin];
}

void mrRecStop(uint64_t handle, int cancel) {
	if (gRecHandle == handle) {
		[gRecSession stop:cancel != 0];
	}
}

#ifdef MACRECORDER_GUITEST

void mrRecTestReset(void) {
	gRecTestFrames = [NSMutableArray array];
	gRecTestFailAtMs = -1;
	gRecTestUserStopped = NO;
	gRecTestBreakWriter = NO;
	gRecTestTimeoutSec = kMRRecStartTimeoutSec;
	gRecTestOwnWindows = NO;
}

void mrRecTestBreakWriter(void) {
	gRecTestBreakWriter = YES;
}

void mrRecTestUseOwnWindows(void) {
	gRecTestOwnWindows = YES;
}

void mrRecTestAddFrame(const uint8_t *rgba, int width, int height, int atMs) {
	CVPixelBufferRef frame = NULL;
	NSDictionary *attrs = @{(id)kCVPixelBufferIOSurfacePropertiesKey : @{}};
	if (CVPixelBufferCreate(NULL, (size_t)width, (size_t)height, kCVPixelFormatType_32BGRA,
	                        (__bridge CFDictionaryRef)attrs, &frame) != kCVReturnSuccess) {
		return;
	}
	CVPixelBufferLockBaseAddress(frame, 0);
	uint8_t *base = CVPixelBufferGetBaseAddress(frame);
	size_t stride = CVPixelBufferGetBytesPerRow(frame);
	for (int y = 0; y < height; y++) {
		uint8_t *d = base + (size_t)y * stride;
		for (int x = 0; x < width; x++, d += 4, rgba += 4) {
			d[0] = rgba[2];
			d[1] = rgba[1];
			d[2] = rgba[0];
			d[3] = 255;
		}
	}
	CVPixelBufferUnlockBaseAddress(frame, 0);
	[gRecTestFrames addObject:@{@"frame" : (__bridge_transfer id)frame, @"atMs" : @(atMs)}];
}

void mrRecTestFailAt(int atMs, int userStopped) {
	gRecTestFailAtMs = atMs;
	gRecTestUserStopped = userStopped != 0;
}

void mrRecTestSetTimeout(double seconds) {
	gRecTestTimeoutSec = seconds;
}

#endif
