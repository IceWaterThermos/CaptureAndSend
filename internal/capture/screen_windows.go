//go:build windows

package capture

import (
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000

	dibRGBColors = 0
	biRGB        = 0
)

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

var (
	modUser32 = syscall.NewLazyDLL("user32.dll")
	modGdi32  = syscall.NewLazyDLL("gdi32.dll")

	procGetSystemMetrics = modUser32.NewProc("GetSystemMetrics")
	procGetDC            = modUser32.NewProc("GetDC")
	procReleaseDC        = modUser32.NewProc("ReleaseDC")

	procCreateCompatibleDC = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection   = modGdi32.NewProc("CreateDIBSection")
	procSelectObject       = modGdi32.NewProc("SelectObject")
	procDeleteObject       = modGdi32.NewProc("DeleteObject")
	procBitBlt             = modGdi32.NewProc("BitBlt")
)

// Shot represents a 32-bit top-down BGRA screenshot along with its virtual-screen origin.
type Shot struct {
	OriginX    int32
	OriginY    int32
	Width      int32
	Height     int32
	Pixels     []byte // top-down BGRA, 4 bytes per pixel
	CapturedAt time.Time
}

// CaptureVirtualScreen snapshots all connected monitors into a single 32-bit BGRA Shot.
func CaptureVirtualScreen() (*Shot, error) {
	vx := getSystemMetric(smXVirtualScreen)
	vy := getSystemMetric(smYVirtualScreen)
	vw := getSystemMetric(smCXVirtualScreen)
	vh := getSystemMetric(smCYVirtualScreen)
	if vw <= 0 || vh <= 0 {
		return nil, fmt.Errorf("invalid virtual screen size: %dx%d", vw, vh)
	}

	screenDC, _, err := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, fmt.Errorf("GetDC(0) failed: %v", err)
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, err := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed: %v", err)
	}
	defer procDeleteDC.Call(memDC)

	hbm, bits, err := createTopDownDIB(memDC, vw, vh)
	if err != nil {
		return nil, err
	}
	defer procDeleteObject.Call(hbm)

	oldObj, _, _ := procSelectObject.Call(memDC, hbm)
	defer procSelectObject.Call(memDC, oldObj)

	ok, _, err := procBitBlt.Call(
		memDC,
		0, 0,
		uintptr(vw), uintptr(vh),
		screenDC,
		uintptr(int64(vx)), uintptr(int64(vy)),
		srcCopy|captureBlt,
	)
	if ok == 0 {
		// Fallback to plain SRCCOPY if CAPTUREBLT is rejected by desktop/driver policy.
		ok, _, err = procBitBlt.Call(
			memDC,
			0, 0,
			uintptr(vw), uintptr(vh),
			screenDC,
			uintptr(int64(vx)), uintptr(int64(vy)),
			srcCopy,
		)
		if ok == 0 {
			return nil, fmt.Errorf("BitBlt screen capture failed: %v", err)
		}
	}

	byteLen := int(vw) * int(vh) * 4
	src := unsafe.Slice((*byte)(bits), byteLen)
	pixels := make([]byte, byteLen)
	copy(pixels, src)

	// Force alpha to opaque 255 so captured pixels never render transparently under DWM.
	for i := 3; i < len(pixels); i += 4 {
		pixels[i] = 0xFF
	}

	return &Shot{
		OriginX:    vx,
		OriginY:    vy,
		Width:      vw,
		Height:     vh,
		Pixels:     pixels,
		CapturedAt: time.Now(),
	}, nil
}

// NormalizeRect returns a rectangle with Left <= Right and Top <= Bottom.
func NormalizeRect(x0, y0, x1, y1 int32) win32.Rect {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	return win32.Rect{Left: x0, Top: y0, Right: x1, Bottom: y1}
}

// Crop extracts a sub-rectangle (in Shot-local coordinates) into a new independent Shot.
func Crop(shot *Shot, r win32.Rect) (*Shot, error) {
	if shot == nil || shot.Width <= 0 || shot.Height <= 0 || len(shot.Pixels) < int(shot.Width)*int(shot.Height)*4 {
		return nil, errors.New("invalid source shot")
	}
	r = NormalizeRect(r.Left, r.Top, r.Right, r.Bottom)

	if r.Left < 0 {
		r.Left = 0
	}
	if r.Top < 0 {
		r.Top = 0
	}
	if r.Right > shot.Width {
		r.Right = shot.Width
	}
	if r.Bottom > shot.Height {
		r.Bottom = shot.Height
	}

	cw := r.Width()
	ch := r.Height()
	if cw <= 0 || ch <= 0 {
		return nil, errors.New("empty crop region")
	}

	out := make([]byte, int(cw)*int(ch)*4)
	srcStride := int(shot.Width) * 4
	dstStride := int(cw) * 4
	xByteOff := int(r.Left) * 4

	for y := int32(0); y < ch; y++ {
		srcRowStart := int(r.Top+y)*srcStride + xByteOff
		dstRowStart := int(y) * dstStride
		copy(out[dstRowStart:dstRowStart+dstStride], shot.Pixels[srcRowStart:srcRowStart+dstStride])
	}

	capturedAt := shot.CapturedAt
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}

	return &Shot{
		OriginX:    shot.OriginX + r.Left,
		OriginY:    shot.OriginY + r.Top,
		Width:      cw,
		Height:     ch,
		Pixels:     out,
		CapturedAt: capturedAt,
	}, nil
}

// DimPixels returns a darkened copy of a BGRA pixel buffer using factor in [0.0, 1.0].
func DimPixels(src []byte, factor float64) []byte {
	if factor < 0 {
		factor = 0
	}
	if factor > 1 {
		factor = 1
	}
	scale := uint32(factor * 256.0)
	dst := make([]byte, len(src))
	for i := 0; i+3 < len(src); i += 4 {
		dst[i+0] = byte((uint32(src[i+0]) * scale) >> 8)
		dst[i+1] = byte((uint32(src[i+1]) * scale) >> 8)
		dst[i+2] = byte((uint32(src[i+2]) * scale) >> 8)
		dst[i+3] = 0xFF
	}
	return dst
}

func createTopDownDIB(hdc uintptr, w, h int32) (uintptr, unsafe.Pointer, error) {
	bmi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       w,
		biHeight:      -h, // negative height = top-down DIB
		biPlanes:      1,
		biBitCount:    32,
		biCompression: biRGB,
	}
	var bits unsafe.Pointer
	hbm, _, err := procCreateDIBSection.Call(
		hdc,
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbm == 0 || bits == nil {
		return 0, nil, fmt.Errorf("CreateDIBSection(%dx%d) failed: %v", w, h, err)
	}
	return hbm, bits, nil
}

func getSystemMetric(index int32) int32 {
	v, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int32(v)
}
