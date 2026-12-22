package maccapture

// 오버레이에서 쓰는 형광 초록 십자 커서의 그림을 만든다. Windows 판(internal/capture/cursor_windows.go)과
// 같은 32칸 격자 모양이다. 검정 외곽선을 둘러 어느 배경에서나 보이게 한다.

const (
	// crossCursorUnits는 커서 한 변의 칸 수다. 배율 k에서는 한 칸이 k×k 픽셀이 된다.
	crossCursorUnits = 32
	// crossCursorCenter는 십자 중심 칸이다. 0..30 칸이 중심을 기준으로 대칭이 된다.
	crossCursorCenter = 15
	// 팔은 중심에서 crossCursorArmGap칸부터 crossCursorArmEnd칸까지다. 그 안쪽은 가운데 점과
	// 외곽선 사이에 투명한 틈 한 칸이 남는다.
	crossCursorArmGap = 4
	crossCursorArmEnd = 14

	crossOutlineAlpha = 200
)

// crossCursorGreen은 #39FF14다.
var crossCursorGreen = [3]byte{0x39, 0xFF, 0x14}

// crossCursorRGBA는 배율 k의 커서 그림을 위 줄부터 놓인 RGBA로 만든다. 초록 칸은 알파 255이고
// 외곽선은 검정이므로, 이 값은 미리 곱한 알파(premultiplied)로 읽어도 같다.
// hotspot은 중심 칸의 가운데 픽셀(픽셀 단위)이다.
func crossCursorRGBA(k int) (pix []byte, size, hotspot int) {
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
				pix[i+0] = crossCursorGreen[0]
				pix[i+1] = crossCursorGreen[1]
				pix[i+2] = crossCursorGreen[2]
				pix[i+3] = 0xFF
			case outline[uy][ux]:
				pix[i+3] = crossOutlineAlpha
			}
		}
	}
	hotspot = c*k + k/2
	return pix, size, hotspot
}
