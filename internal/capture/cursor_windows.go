//go:build windows

package capture

import (
	"sync"
	"unsafe"
)

// 형광 초록 십자 커서를 만든다. 일부 Windows 커서 설정에서는 IDC_CROSS가 하얗게 그려져
// 밝은 화면에서 보이지 않으므로, 검정 외곽선을 두른 초록 선으로 어느 배경에서나 보이게 한다.

const (
	// crossCursorUnits는 96 DPI 기준 커서 한 변의 칸 수다. 배율 k에서는 한 칸이 k×k 픽셀이 된다.
	crossCursorUnits = 32
	// crossCursorCenter는 십자 중심 칸이다. 0..30 칸이 중심을 기준으로 대칭이 된다.
	crossCursorCenter = 15
	// 팔은 중심에서 crossCursorArmGap칸부터 crossCursorArmEnd칸까지다. 그 안쪽은 가운데 점과
	// 외곽선 사이에 투명한 틈 한 칸이 남는다.
	crossCursorArmGap = 4
	crossCursorArmEnd = 14

	crossOutlineAlpha = 200
)

var (
	// crossCursorGreen은 #39FF14다.
	crossCursorGreen = [3]byte{0x39, 0xFF, 0x14}

	procCreateIconIndirect = modUser32.NewProc("CreateIconIndirect")
	procCreateBitmap       = modGdi32.NewProc("CreateBitmap")

	crossCursorMu    sync.Mutex
	crossCursorCache = map[int]uintptr{}
)

// iconInfo는 Win32 ICONINFO와 같은 배치다(64비트에서 32바이트).
type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

// crossCursorScale은 DPI에서 커서 배율 k = max(1, round(dpi/96))을 구한다.
func crossCursorScale(dpi int32) int {
	k := int((dpi + 48) / 96)
	if k < 1 {
		k = 1
	}
	return k
}

// buildCrossCursorPixels는 배율 k의 커서 그림을 위에서 아래 순서의 BGRA(직선 알파)로 만든다.
// 핫스폿은 중심 칸의 가운데 픽셀이다.
func buildCrossCursorPixels(k int) (pix []byte, size, hotspot int) {
	if k < 1 {
		k = 1
	}
	const n = crossCursorUnits
	const c = crossCursorCenter

	var green [n][n]bool
	green[c][c] = true // 가운데 점
	for d := crossCursorArmGap; d <= crossCursorArmEnd; d++ {
		green[c][c-d] = true
		green[c][c+d] = true
		green[c-d][c] = true
		green[c+d][c] = true
	}

	// 초록 칸에 8방향으로 맞닿은 칸을 외곽선으로 칠한다.
	var outline [n][n]bool
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if green[y][x] {
				continue
			}
			for dy := -1; dy <= 1 && !outline[y][x]; dy++ {
				for dx := -1; dx <= 1; dx++ {
					yy, xx := y+dy, x+dx
					if yy >= 0 && yy < n && xx >= 0 && xx < n && green[yy][xx] {
						outline[y][x] = true
						break
					}
				}
			}
		}
	}

	size = n * k
	pix = make([]byte, size*size*4)
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			uy, ux := py/k, px/k
			i := (py*size + px) * 4
			switch {
			case green[uy][ux]:
				pix[i+0] = crossCursorGreen[2]
				pix[i+1] = crossCursorGreen[1]
				pix[i+2] = crossCursorGreen[0]
				pix[i+3] = 0xFF
			case outline[uy][ux]:
				pix[i+3] = crossOutlineAlpha
			}
		}
	}
	hotspot = c*k + k/2
	return pix, size, hotspot
}

// GreenCrossCursor는 dpi 화면에 맞는 크기의 형광 초록 십자 커서를 돌려준다. 캡처 창에서 도형을 그릴 때도
// 영역 선택 화면과 같은 커서를 쓴다. 공유 핸들이므로 받은 쪽이 지우지 않는다. 만들지 못하면 0이다.
func GreenCrossCursor(dpi int32) uintptr {
	return greenCrossCursor(crossCursorScale(dpi))
}

// greenCrossCursor는 배율 k의 형광 초록 십자 커서를 돌려준다. 만든 커서는 배율별로 캐시하며
// 앱이 끝날 때까지 지우지 않는다. 지금 화면에 쓰이는 커서를 지우는 일을 막기 위해서다.
// 만들지 못하면 0을 돌려준다.
func greenCrossCursor(k int) uintptr {
	if k < 1 {
		k = 1
	}
	crossCursorMu.Lock()
	defer crossCursorMu.Unlock()
	if h, ok := crossCursorCache[k]; ok {
		return h
	}
	h := createCrossCursor(k)
	if h != 0 {
		crossCursorCache[k] = h
	}
	return h
}

func createCrossCursor(k int) uintptr {
	pix, size, hot := buildCrossCursorPixels(k)

	hbmColor, bits, err := createTopDownDIB(0, int32(size), int32(size))
	if err != nil {
		return 0
	}
	defer procDeleteObject.Call(hbmColor)
	copy(unsafe.Slice((*byte)(bits), len(pix)), pix)

	// 단색 마스크: 투명한 픽셀은 1, 그 밖은 0이다. 알파를 쓰지 않는 경로에서도 모양이 맞게 나온다.
	stride := ((size + 15) / 16) * 2
	mask := make([]byte, stride*size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if pix[(y*size+x)*4+3] == 0 {
				mask[y*stride+x/8] |= 0x80 >> uint(x%8)
			}
		}
	}
	hbmMask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	if hbmMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hbmMask)

	ii := iconInfo{
		fIcon:    0,
		xHotspot: uint32(hot),
		yHotspot: uint32(hot),
		hbmMask:  hbmMask,
		hbmColor: hbmColor,
	}
	h, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return h
}
