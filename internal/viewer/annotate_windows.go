//go:build windows

package viewer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/annotate"
	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	cfDIB        = 8
	gmemMoveable = 0x0002

	// 다른 프로세스가 클립보드를 잡고 있을 때를 위한 OpenClipboard 재시도 횟수와 간격.
	clipboardOpenAttempts = 10
	clipboardOpenInterval = 15 * time.Millisecond
)

var (
	procOpenClipboard    = modUser32.NewProc("OpenClipboard")
	procCloseClipboard   = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard   = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData = modUser32.NewProc("SetClipboardData")

	procGlobalAlloc  = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock   = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock = modKernel32.NewProc("GlobalUnlock")
	procGlobalFree   = modKernel32.NewProc("GlobalFree")
)

// bgraCanvas는 w×h 크기의 BGRA 버퍼(Windows DIB)를 annotate가 그릴 수 있게 감싼다.
func bgraCanvas(dst []byte, w, h int) annotate.Canvas {
	return annotate.Canvas{Pix: dst, W: w, H: h, BGR: true}
}

func imageRect(r win32.Rect) image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

// clientToImagePoint는 창의 클라이언트 좌표를 원본 그림의 좌표로 바꾼다. dstRect는 그림을 그린 사각형이다.
func clientToImagePoint(cx, cy int32, dstRect win32.Rect, imgW, imgH int32) (float64, float64) {
	return annotate.ImagePoint(float64(cx), float64(cy), float64(dstRect.Left), float64(dstRect.Top),
		float64(dstRect.Width()), float64(dstRect.Height()), int(imgW), int(imgH))
}

// composeAnnotated는 원본 픽셀 위에 주석을 원본 해상도로 그린 새 BGRA 버퍼를 돌려준다. 번호 배지만 창의 표시 배율
// displayScale로 크기를 정한다.
func composeAnnotated(origPixels []byte, imgW, imgH int32, shapes []annotate.Shape, displayScale float64) []byte {
	return annotate.Compose(origPixels, true, int(imgW), int(imgH), shapes, annotate.ExportBadgeRadius(displayScale))
}

// encodeAnnotatedPNG encodes the full-resolution image with all shapes and numbered badges as PNG.
// displayScale은 내보내는 시점의 화면 표시 배율이며 배지 크기를 정한다(annotate.ExportBadgeRadius 참고).
func encodeAnnotatedPNG(origPixels []byte, imgW, imgH int32, shapes []annotate.Shape, displayScale float64) ([]byte, error) {
	if imgW <= 0 || imgH <= 0 || len(origPixels) < int(imgW)*int(imgH)*4 {
		return nil, errors.New("invalid image buffer")
	}
	bgra := composeAnnotated(origPixels, imgW, imgH, shapes, displayScale)
	img := image.NewRGBA(image.Rect(0, 0, int(imgW), int(imgH)))
	for y := 0; y < int(imgH); y++ {
		for x := 0; x < int(imgW); x++ {
			si := (y*int(imgW) + x) * 4
			di := img.PixOffset(x, y)
			img.Pix[di+0] = bgra[si+2]
			img.Pix[di+1] = bgra[si+1]
			img.Pix[di+2] = bgra[si+0]
			img.Pix[di+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// copyBGRAAsClipboardDIB copies a 32-bit top-down BGRA image to the Windows clipboard
// as a universally compatible 24-bit bottom-up CF_DIB.
func copyBGRAAsClipboardDIB(hwnd uintptr, pixels []byte, w, h int32) error {
	if w <= 0 || h <= 0 || len(pixels) < int(w)*int(h)*4 {
		return errors.New("invalid image buffer for clipboard")
	}

	rowStride := (int(w)*3 + 3) &^ 3
	imgBytes := rowStride * int(h)
	headerSize := int(unsafe.Sizeof(bitmapInfoHeader{}))
	totalSize := headerSize + imgBytes

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(totalSize))
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc(%d) failed: %v", totalSize, err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock failed: %v", err)
	}

	dst := unsafe.Slice((*byte)(cPtr(ptr)), totalSize)
	binary.LittleEndian.PutUint32(dst[0:4], uint32(headerSize))
	binary.LittleEndian.PutUint32(dst[4:8], uint32(w))
	binary.LittleEndian.PutUint32(dst[8:12], uint32(h)) // positive = bottom-up DIB
	binary.LittleEndian.PutUint16(dst[12:14], 1)        // biPlanes
	binary.LittleEndian.PutUint16(dst[14:16], 24)       // biBitCount
	binary.LittleEndian.PutUint32(dst[16:20], biRGB)    // biCompression
	binary.LittleEndian.PutUint32(dst[20:24], uint32(imgBytes))
	for i := 24; i < headerSize; i++ {
		dst[i] = 0
	}

	pixDst := dst[headerSize:]
	srcStride := int(w) * 4
	for y := 0; y < int(h); y++ {
		srcRow := (int(h) - 1 - y) * srcStride
		dstRow := y * rowStride
		for x := 0; x < int(w); x++ {
			si := srcRow + x*4
			di := dstRow + x*3
			pixDst[di+0] = pixels[si+0] // B
			pixDst[di+1] = pixels[si+1] // G
			pixDst[di+2] = pixels[si+2] // R
		}
		for pad := int(w) * 3; pad < rowStride; pad++ {
			pixDst[dstRow+pad] = 0
		}
	}

	procGlobalUnlock.Call(hMem)

	var openErr error
	opened := retryUntil(clipboardOpenAttempts, clipboardOpenInterval, time.Sleep, func() bool {
		ok, _, err := procOpenClipboard.Call(hwnd)
		if ok == 0 {
			openErr = err
			return false
		}
		return true
	})
	if !opened {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("OpenClipboard failed after %d attempts: %v", clipboardOpenAttempts, openErr)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	res, _, err := procSetClipboardData.Call(cfDIB, hMem)
	if res == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData(CF_DIB) failed: %v", err)
	}
	// Ownership of hMem now belongs to the Windows clipboard; do not free it.
	return nil
}

// retryUntil은 try를 최대 attempts번 호출하고, 실패할 때마다 interval만큼 sleep으로 기다린다.
// try가 성공했는지 돌려주며, 마지막 실패 뒤에는 기다리지 않는다.
func retryUntil(attempts int, interval time.Duration, sleep func(time.Duration), try func() bool) bool {
	for i := 0; i < attempts; i++ {
		if try() {
			return true
		}
		if i < attempts-1 {
			sleep(interval)
		}
	}
	return false
}
