//go:build windows

package tray

import (
	"math"
	"syscall"
	"unsafe"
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

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

var (
	modGdi32             = syscall.NewLazyDLL("gdi32.dll")
	procCreateDIBSection = modGdi32.NewProc("CreateDIBSection")
	procCreateBitmap     = modGdi32.NewProc("CreateBitmap")
	procDeleteObject     = modGdi32.NewProc("DeleteObject")

	procCreateIconIndirect = modUser32.NewProc("CreateIconIndirect")
	procDestroyIcon        = modUser32.NewProc("DestroyIcon")
)

type rgbaColor struct {
	r, g, b, a uint8
}

// CreateAppIcon generates a crisp 32x32 viewfinder + pinned overlay icon (GDI DIB -> HICON).
func CreateAppIcon() uintptr {
	const size = 32
	var pixels [size * size * 4]byte

	setPixel := func(x, y int, c rgbaColor) {
		if x < 0 || x >= size || y < 0 || y >= size {
			return
		}
		i := (y*size + x) * 4
		pixels[i+0] = c.b
		pixels[i+1] = c.g
		pixels[i+2] = c.r
		pixels[i+3] = c.a
	}

	fillRoundRect := func(x0, y0, x1, y1, radius int, c rgbaColor) {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				inCorner := false
				var cx, cy int
				if x < x0+radius && y < y0+radius {
					cx, cy, inCorner = x0+radius, y0+radius, true
				} else if x > x1-radius && y < y0+radius {
					cx, cy, inCorner = x1-radius, y0+radius, true
				} else if x < x0+radius && y > y1-radius {
					cx, cy, inCorner = x0+radius, y1-radius, true
				} else if x > x1-radius && y > y1-radius {
					cx, cy, inCorner = x1-radius, y1-radius, true
				}
				if inCorner && math.Hypot(float64(x-cx), float64(y-cy)) > float64(radius)+0.35 {
					continue
				}
				setPixel(x, y, c)
			}
		}
	}

	fillCircle := func(cx, cy, r float64, c rgbaColor) {
		for y := int(cy - r - 1); y <= int(cy + r + 1); y++ {
			for x := int(cx - r - 1); x <= int(cx + r + 1); x++ {
				if math.Hypot(float64(x)-cx, float64(y)-cy) <= r {
					setPixel(x, y, c)
				}
			}
		}
	}

	bgDark := rgbaColor{15, 23, 42, 255}     // #0F172A slate-900
	frameBlue := rgbaColor{37, 99, 235, 255} // #2563EB blue-600
	sky := rgbaColor{56, 189, 248, 255}      // #38BDF8 sky-400
	paper := rgbaColor{241, 245, 249, 255}   // #F1F5F9 slate-100
	pinBg := rgbaColor{14, 165, 233, 255}    // #0EA5E9 sky-500
	white := rgbaColor{255, 255, 255, 255}

	// Base rounded tile
	fillRoundRect(1, 1, 30, 30, 6, bgDark)
	// Back dashed/crop viewfinder corners (top-left & bottom-left)
	fillRoundRect(5, 5, 11, 7, 0, sky)
	fillRoundRect(5, 5, 7, 11, 0, sky)
	fillRoundRect(5, 24, 11, 26, 0, sky)
	fillRoundRect(5, 20, 7, 26, 0, sky)
	fillRoundRect(20, 5, 26, 7, 0, sky)
	fillRoundRect(24, 5, 26, 11, 0, sky)

	// Floating mini capture window with blue caption bar
	fillRoundRect(9, 9, 26, 25, 2, frameBlue)
	fillRoundRect(10, 14, 25, 24, 1, paper)

	// Tiny mountain/image silhouette inside capture window
	for y := 18; y <= 23; y++ {
		span := y - 18
		for x := 14 - span; x <= 14+span; x++ {
			if x >= 11 && x <= 24 {
				setPixel(x, y, frameBlue)
			}
		}
	}
	fillCircle(20.5, 17.5, 1.8, pinBg)

	// Bright pin badge in bottom-right corner
	fillCircle(24.5, 24.5, 6.2, bgDark)
	fillCircle(24.5, 24.5, 4.8, pinBg)
	fillRoundRect(23, 21, 26, 23, 0, white)
	fillRoundRect(24, 23, 25, 27, 0, white)

	bmi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       size,
		biHeight:      -size,
		biPlanes:      1,
		biBitCount:    32,
		biCompression: 0,
	}

	var bits unsafe.Pointer
	hbmColor, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&bmi)),
		0,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbmColor == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(hbmColor)

	dst := unsafe.Slice((*byte)(bits), len(pixels))
	copy(dst, pixels[:])

	hbmMask, _, _ := procCreateBitmap.Call(size, size, 1, 1, 0)
	if hbmMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hbmMask)

	ii := iconInfo{
		fIcon:    1,
		hbmMask:  hbmMask,
		hbmColor: hbmColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}
