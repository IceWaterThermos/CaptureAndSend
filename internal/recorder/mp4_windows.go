//go:build windows

package recorder

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	mfMTMajorType        = guid{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMTSubtype          = guid{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMTAvgBitrate       = guid{0x20332624, 0xfb0d, 0x4d9e, [8]byte{0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e}}
	mfMTInterlaceMode    = guid{0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfMTFrameSize        = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMTFrameRate        = guid{0xc459a2e8, 0x3d2c, 0x4e44, [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	mfMTPixelAspectRatio = guid{0xc6376a1e, 0x8d0a, 0x4027, [8]byte{0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6}}
	mfEnableHWTransforms = guid{0xa634a91c, 0x822b, 0x41b9, [8]byte{0xa4, 0x94, 0x4d, 0xe4, 0x64, 0x36, 0x12, 0xb0}}

	mfMediaTypeVideo   = guid{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatH264  = guid{0x34363248, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatRGB32 = guid{0x00000016, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
)

const (
	coinitMultithreaded    = 0x0
	mfVersion              = 0x00020070
	mfStartupLite          = 0x1
	mfInterlaceProgressive = 2
)

var (
	modOle32       = syscall.NewLazyDLL("ole32.dll")
	modMFPlat      = syscall.NewLazyDLL("mfplat.dll")
	modMFReadWrite = syscall.NewLazyDLL("mfreadwrite.dll")

	procCoInitializeEx            = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize            = modOle32.NewProc("CoUninitialize")
	procMFStartup                 = modMFPlat.NewProc("MFStartup")
	procMFShutdown                = modMFPlat.NewProc("MFShutdown")
	procMFCreateMediaType         = modMFPlat.NewProc("MFCreateMediaType")
	procMFCreateAttributes        = modMFPlat.NewProc("MFCreateAttributes")
	procMFCreateMemoryBuffer      = modMFPlat.NewProc("MFCreateMemoryBuffer")
	procMFCreateSample            = modMFPlat.NewProc("MFCreateSample")
	procMFCreateSinkWriterFromURL = modMFReadWrite.NewProc("MFCreateSinkWriterFromURL")
)

func comVTable(obj uintptr, index uintptr) uintptr {
	vtbl := *(*uintptr)(cPtr(obj))
	return *(*uintptr)(cPtr(vtbl + index*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	syscall.SyscallN(comVTable(obj, 2), obj)
}

func mfAttrSetUINT32(obj uintptr, key *guid, val uint32) error {
	hr, _, _ := syscall.SyscallN(comVTable(obj, 21), obj, uintptr(unsafe.Pointer(key)), uintptr(val))
	if int32(hr) < 0 {
		return fmt.Errorf("IMFAttributes::SetUINT32 failed: hr=0x%08x", uint32(hr))
	}
	return nil
}

func mfAttrSetUINT64(obj uintptr, key *guid, val uint64) error {
	hr, _, _ := syscall.SyscallN(comVTable(obj, 22), obj, uintptr(unsafe.Pointer(key)), uintptr(val))
	if int32(hr) < 0 {
		return fmt.Errorf("IMFAttributes::SetUINT64 failed: hr=0x%08x", uint32(hr))
	}
	return nil
}

func mfAttrSetGUID(obj uintptr, key *guid, val *guid) error {
	hr, _, _ := syscall.SyscallN(comVTable(obj, 24), obj, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(val)))
	if int32(hr) < 0 {
		return fmt.Errorf("IMFAttributes::SetGUID failed: hr=0x%08x", uint32(hr))
	}
	return nil
}

func packRatio(hi, lo uint32) uint64 {
	return (uint64(hi) << 32) | uint64(lo)
}

// EvenDimensions rounds width and height down to positive even values (>= 2) required by H.264.
func EvenDimensions(w, h int32) (int32, int32) {
	ew := w &^ 1
	eh := h &^ 1
	if ew < 2 {
		ew = 2
	}
	if eh < 2 {
		eh = 2
	}
	return ew, eh
}

// MP4Writer encodes top-down 32-bit BGRA frames to a standard H.264 MP4 file using Windows Media Foundation.
// Must be created, written to, and closed on the same OS-locked goroutine.
type MP4Writer struct {
	width       int32
	height      int32
	fps         uint32
	sinkWriter  uintptr
	streamIndex uint32
	coInit      bool
	mfInit      bool
	closed      bool
}

// NewMP4Writer initializes a Windows Media Foundation H.264 MP4 sink writer.
// Callers must run NewMP4Writer, WriteFrameBGRA, and Close on the same OS thread (runtime.LockOSThread).
func NewMP4Writer(outputPath string, width, height int32, fps uint32) (*MP4Writer, error) {
	if outputPath == "" {
		return nil, errors.New("empty output path")
	}
	if fps == 0 {
		fps = 15
	}
	ew, eh := EvenDimensions(width, height)

	w := &MP4Writer{
		width:  ew,
		height: eh,
		fps:    fps,
	}

	// sink writer는 열리는 즉시 파일을 만든다. 그 뒤 설정이 실패하면 빈 파일이나 일부만 쓴 파일을
	// 다시 지운다. 단, 이 호출이 파일을 만든 경우에만 지운다.
	_, statErr := os.Stat(outputPath)
	createdByUs := os.IsNotExist(statErr)
	fail := func(err error) (*MP4Writer, error) {
		w.abort()
		if createdByUs {
			_ = os.Remove(outputPath)
		}
		return nil, err
	}

	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	if int32(hr) >= 0 {
		w.coInit = true
	}

	hr, _, _ = procMFStartup.Call(mfVersion, mfStartupLite)
	if int32(hr) < 0 {
		return fail(fmt.Errorf("MFStartup failed: hr=0x%08x", uint32(hr)))
	}
	w.mfInit = true

	var attrs uintptr
	hr, _, _ = procMFCreateAttributes.Call(uintptr(unsafe.Pointer(&attrs)), 1)
	if int32(hr) >= 0 && attrs != 0 {
		_ = mfAttrSetUINT32(attrs, &mfEnableHWTransforms, 1)
		defer comRelease(attrs)
	}

	urlPtr, err := syscall.UTF16PtrFromString(outputPath)
	if err != nil {
		return fail(err)
	}

	hr, _, _ = procMFCreateSinkWriterFromURL.Call(
		uintptr(unsafe.Pointer(urlPtr)),
		0,
		attrs,
		uintptr(unsafe.Pointer(&w.sinkWriter)),
	)
	if int32(hr) < 0 || w.sinkWriter == 0 {
		return fail(fmt.Errorf("MFCreateSinkWriterFromURL failed: hr=0x%08x", uint32(hr)))
	}

	// 1. Configure H.264 output media type
	var outType uintptr
	hr, _, _ = procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&outType)))
	if int32(hr) < 0 || outType == 0 {
		return fail(fmt.Errorf("MFCreateMediaType(out) failed: hr=0x%08x", uint32(hr)))
	}
	defer comRelease(outType)

	bitrate := uint32(4_000_000)
	if int64(ew)*int64(eh) < 640*480 {
		bitrate = 2_000_000
	}
	for _, err := range []error{
		mfAttrSetGUID(outType, &mfMTMajorType, &mfMediaTypeVideo),
		mfAttrSetGUID(outType, &mfMTSubtype, &mfVideoFormatH264),
		mfAttrSetUINT32(outType, &mfMTAvgBitrate, bitrate),
		mfAttrSetUINT32(outType, &mfMTInterlaceMode, mfInterlaceProgressive),
		mfAttrSetUINT64(outType, &mfMTFrameSize, packRatio(uint32(ew), uint32(eh))),
		mfAttrSetUINT64(outType, &mfMTFrameRate, packRatio(fps, 1)),
		mfAttrSetUINT64(outType, &mfMTPixelAspectRatio, packRatio(1, 1)),
	} {
		if err != nil {
			return fail(err)
		}
	}

	hr, _, _ = syscall.SyscallN(comVTable(w.sinkWriter, 3), w.sinkWriter, outType, uintptr(unsafe.Pointer(&w.streamIndex)))
	if int32(hr) < 0 {
		return fail(fmt.Errorf("IMFSinkWriter::AddStream failed: hr=0x%08x", uint32(hr)))
	}

	// 2. Configure RGB32 (bottom-up 32-bit BGRA) input media type
	var inType uintptr
	hr, _, _ = procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&inType)))
	if int32(hr) < 0 || inType == 0 {
		return fail(fmt.Errorf("MFCreateMediaType(in) failed: hr=0x%08x", uint32(hr)))
	}
	defer comRelease(inType)

	for _, err := range []error{
		mfAttrSetGUID(inType, &mfMTMajorType, &mfMediaTypeVideo),
		mfAttrSetGUID(inType, &mfMTSubtype, &mfVideoFormatRGB32),
		mfAttrSetUINT32(inType, &mfMTInterlaceMode, mfInterlaceProgressive),
		mfAttrSetUINT64(inType, &mfMTFrameSize, packRatio(uint32(ew), uint32(eh))),
		mfAttrSetUINT64(inType, &mfMTFrameRate, packRatio(fps, 1)),
		mfAttrSetUINT64(inType, &mfMTPixelAspectRatio, packRatio(1, 1)),
	} {
		if err != nil {
			return fail(err)
		}
	}

	hr, _, _ = syscall.SyscallN(comVTable(w.sinkWriter, 4), w.sinkWriter, uintptr(w.streamIndex), inType, 0)
	if int32(hr) < 0 {
		return fail(fmt.Errorf("IMFSinkWriter::SetInputMediaType failed: hr=0x%08x", uint32(hr)))
	}

	// 3. Begin writing
	hr, _, _ = syscall.SyscallN(comVTable(w.sinkWriter, 5), w.sinkWriter)
	if int32(hr) < 0 {
		return fail(fmt.Errorf("IMFSinkWriter::BeginWriting failed: hr=0x%08x", uint32(hr)))
	}

	return w, nil
}

// WriteFrameBGRA encodes a single top-down BGRA frame (srcW x srcH, automatically cropped to even W x H
// and flipped bottom-up for standard MF RGB32 orientation) at sampleTime100ns with duration100ns.
func (w *MP4Writer) WriteFrameBGRA(src []byte, srcW, srcH int32, sampleTime100ns, duration100ns int64) error {
	if w.closed || w.sinkWriter == 0 {
		return errors.New("writer is closed")
	}
	if srcW < w.width || srcH < w.height || len(src) < int(srcW)*int(srcH)*4 {
		return fmt.Errorf("source frame too small: got %dx%d (%d bytes), need %dx%d", srcW, srcH, len(src), w.width, w.height)
	}

	dstStride := int(w.width) * 4
	byteLen := uint32(dstStride * int(w.height))

	var buf uintptr
	hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(byteLen), uintptr(unsafe.Pointer(&buf)))
	if int32(hr) < 0 || buf == 0 {
		return fmt.Errorf("MFCreateMemoryBuffer failed: hr=0x%08x", uint32(hr))
	}
	defer comRelease(buf)

	var ptr uintptr
	hr, _, _ = syscall.SyscallN(comVTable(buf, 3), buf, uintptr(unsafe.Pointer(&ptr)), 0, 0)
	if int32(hr) < 0 || ptr == 0 {
		return fmt.Errorf("IMFMediaBuffer::Lock failed: hr=0x%08x", uint32(hr))
	}

	dst := unsafe.Slice((*byte)(cPtr(ptr)), byteLen)
	srcStride := int(srcW) * 4
	for y := 0; y < int(w.height); y++ {
		// Flip rows bottom-up for native Windows Media Foundation RGB32 frame orientation
		srcRow := (int(w.height) - 1 - y) * srcStride
		dstRow := y * dstStride
		copy(dst[dstRow:dstRow+dstStride], src[srcRow:srcRow+dstStride])
	}

	syscall.SyscallN(comVTable(buf, 4), buf)                              // Unlock
	hr, _, _ = syscall.SyscallN(comVTable(buf, 6), buf, uintptr(byteLen)) // SetCurrentLength
	if int32(hr) < 0 {
		return fmt.Errorf("IMFMediaBuffer::SetCurrentLength failed: hr=0x%08x", uint32(hr))
	}

	var sample uintptr
	hr, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if int32(hr) < 0 || sample == 0 {
		return fmt.Errorf("MFCreateSample failed: hr=0x%08x", uint32(hr))
	}
	defer comRelease(sample)

	hr, _, _ = syscall.SyscallN(comVTable(sample, 42), sample, buf) // AddBuffer
	if int32(hr) < 0 {
		return fmt.Errorf("IMFSample::AddBuffer failed: hr=0x%08x", uint32(hr))
	}
	hr, _, _ = syscall.SyscallN(comVTable(sample, 36), sample, uintptr(sampleTime100ns)) // SetSampleTime
	if int32(hr) < 0 {
		return fmt.Errorf("IMFSample::SetSampleTime failed: hr=0x%08x", uint32(hr))
	}
	hr, _, _ = syscall.SyscallN(comVTable(sample, 38), sample, uintptr(duration100ns)) // SetSampleDuration
	if int32(hr) < 0 {
		return fmt.Errorf("IMFSample::SetSampleDuration failed: hr=0x%08x", uint32(hr))
	}

	hr, _, _ = syscall.SyscallN(comVTable(w.sinkWriter, 6), w.sinkWriter, uintptr(w.streamIndex), sample) // WriteSample
	if int32(hr) < 0 {
		return fmt.Errorf("IMFSinkWriter::WriteSample failed: hr=0x%08x", uint32(hr))
	}
	return nil
}

// Close finalizes the MP4 container (writing the moov atom) and releases Media Foundation resources.
func (w *MP4Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	var finErr error
	if w.sinkWriter != 0 {
		hr, _, _ := syscall.SyscallN(comVTable(w.sinkWriter, 11), w.sinkWriter) // Finalize
		if int32(hr) < 0 {
			finErr = fmt.Errorf("IMFSinkWriter::Finalize failed: hr=0x%08x", uint32(hr))
		}
		comRelease(w.sinkWriter)
		w.sinkWriter = 0
	}
	if w.mfInit {
		procMFShutdown.Call()
		w.mfInit = false
	}
	if w.coInit {
		procCoUninitialize.Call()
		w.coInit = false
	}
	return finErr
}

func (w *MP4Writer) abort() {
	if w.sinkWriter != 0 {
		comRelease(w.sinkWriter)
		w.sinkWriter = 0
	}
	if w.mfInit {
		procMFShutdown.Call()
		w.mfInit = false
	}
	if w.coInit {
		procCoUninitialize.Call()
		w.coInit = false
	}
	w.closed = true
}

func cPtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

// Keep runtime import referenced for callers locking OS thread.
var _ = runtime.LockOSThread
