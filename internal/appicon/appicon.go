// Package appicon은 실행 파일 아이콘을 만든다. 트레이 아이콘(internal/tray CreateAppIcon)과 같은 그림을
// 32칸 격자 위의 도형으로 정의하고, 크기마다 다시 그려 작은 크기부터 256 픽셀까지 선명하게 만든다.
//
// 만든 아이콘은 .ico 파일과, go build가 실행 파일에 넣는 리소스 오브젝트(.syso)로 쓴다. 외부 도구 없이
// 만들 수 있게 .syso(COFF 오브젝트)도 여기서 직접 쓴다. 저장소 루트에서 go generate로 다시 만든다.
package appicon

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
)

// Sizes는 실행 파일 아이콘에 넣는 크기다. 탐색기의 보기 크기와 화면 배율(100~200%)을 덮는다.
var Sizes = []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}

// pngMinSize 이상인 크기는 PNG로 넣는다. 작은 크기는 오래된 프로그램도 읽는 BMP로 넣는다.
const pngMinSize = 256

// grid는 그림을 정의한 격자 크기다. 트레이 아이콘의 32×32 픽셀과 같다.
const grid = 32

type rgba struct{ r, g, b, a uint8 }

var (
	bgDark    = rgba{15, 23, 42, 255}   // #0F172A slate-900
	frameBlue = rgba{37, 99, 235, 255}  // #2563EB blue-600
	sky       = rgba{56, 189, 248, 255} // #38BDF8 sky-400
	paper     = rgba{241, 245, 249, 255}
	pinBg     = rgba{14, 165, 233, 255} // #0EA5E9 sky-500
	white     = rgba{255, 255, 255, 255}
)

// shape는 격자 좌표 (x, y)가 도형 안인지 알려 준다.
type shape struct {
	in  func(x, y float64) bool
	col rgba
}

// rect는 [l, r) × [t, b) 사각형이다. 트레이 아이콘의 픽셀 (x0..x1, y0..y1)은 rect(x0, y0, x1+1, y1+1)이다.
func rect(l, t, r, b float64, c rgba) shape {
	return shape{func(x, y float64) bool { return x >= l && x < r && y >= t && y < b }, c}
}

// roundRect는 모서리 반지름이 rad인 둥근 사각형이다.
func roundRect(l, t, r, b, rad float64, c rgba) shape {
	return shape{func(x, y float64) bool {
		if x < l || x >= r || y < t || y >= b {
			return false
		}
		cx := math.Max(l+rad, math.Min(x, r-rad))
		cy := math.Max(t+rad, math.Min(y, b-rad))
		return math.Hypot(x-cx, y-cy) <= rad
	}, c}
}

func circle(cx, cy, rad float64, c rgba) shape {
	return shape{func(x, y float64) bool { return math.Hypot(x-cx, y-cy) <= rad }, c}
}

// design은 아래에서 위로 칠하는 도형 목록이다. 트레이 아이콘의 픽셀 단위 그림을 연속 좌표로 옮겼다.
// 트레이 아이콘은 픽셀의 왼쪽 위 점으로 원과 둥근 모서리를 판정하므로, 같은 모양이 되게 중심을 0.5칸 옮겼다.
var design = []shape{
	// 바탕 타일
	roundRect(1, 1, 31, 31, 6.5, bgDark),
	// 뷰파인더 모서리
	rect(5, 5, 12, 8, sky), rect(5, 5, 8, 12, sky),
	rect(5, 24, 12, 27, sky), rect(5, 20, 8, 27, sky),
	rect(20, 5, 27, 8, sky), rect(24, 5, 27, 12, sky),
	// 파란 제목 줄이 있는 작은 캡처 창
	roundRect(9, 9, 27, 26, 2.5, frameBlue),
	roundRect(10, 14, 26, 25, 1.5, paper),
	// 창 안의 산 그림과 해
	{func(x, y float64) bool {
		return y >= 18 && y < 24 && x >= 11 && x < 25 && math.Abs(x-14.5) <= y-18
	}, frameBlue},
	circle(21, 18, 1.8, pinBg),
	// 오른쪽 아래 고정 배지
	circle(25, 25, 6.2, bgDark),
	circle(25, 25, 4.8, pinBg),
	rect(23, 21, 27, 24, white), rect(24, 23, 26, 28, white),
}

// Render는 size×size 아이콘을 그린다. 픽셀마다 여러 점을 찍어 가장자리를 부드럽게 한다.
func Render(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const k = 8 // 픽셀당 한 축의 표본 수
	scale := float64(size) / grid
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var sr, sg, sb, sa float64
			for j := 0; j < k; j++ {
				for i := 0; i < k; i++ {
					x := (float64(px) + (float64(i)+0.5)/k) / scale
					y := (float64(py) + (float64(j)+0.5)/k) / scale
					for n := len(design) - 1; n >= 0; n-- {
						if design[n].in(x, y) {
							c := design[n].col
							a := float64(c.a)
							sr += float64(c.r) * a
							sg += float64(c.g) * a
							sb += float64(c.b) * a
							sa += a
							break
						}
					}
				}
			}
			if sa == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: uint8(math.Round(sr / sa)),
				G: uint8(math.Round(sg / sa)),
				B: uint8(math.Round(sb / sa)),
				A: uint8(math.Round(sa / (k * k))),
			})
		}
	}
	return img
}

// iconImage는 아이콘 한 장의 크기와 리소스에 넣을 내용(BMP DIB 또는 PNG)이다.
type iconImage struct {
	size int
	data []byte
}

func encodeImages(sizes []int) ([]iconImage, error) {
	if len(sizes) == 0 {
		return nil, fmt.Errorf("no icon sizes")
	}
	out := make([]iconImage, 0, len(sizes))
	for _, s := range sizes {
		if s < 1 || s > 256 {
			return nil, fmt.Errorf("icon size %d is out of range 1..256", s)
		}
		img := Render(s)
		var data []byte
		if s >= pngMinSize {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, err
			}
			data = buf.Bytes()
		} else {
			data = dib(img)
		}
		out = append(out, iconImage{size: s, data: data})
	}
	return out, nil
}

// dib는 아이콘 리소스 형식의 32비트 BMP(BITMAPINFOHEADER, 아래에서 위로 쌓은 BGRA, AND 마스크)다.
func dib(img *image.NRGBA) []byte {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	maskStride := ((w + 31) / 32) * 4
	var buf bytes.Buffer
	le := binary.LittleEndian
	hdr := struct {
		Size                                uint32
		Width, Height                       int32
		Planes, BitCount                    uint16
		Compression, SizeImage              uint32
		XPels, YPels, ClrUsed, ClrImportant uint32
	}{40, int32(w), int32(2 * h), 1, 32, 0, uint32(w*h*4 + maskStride*h), 0, 0, 0, 0}
	_ = binary.Write(&buf, le, hdr)
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			buf.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	// AND 마스크: 1이면 투명이다. 32비트 아이콘은 알파를 쓰지만 오래된 프로그램을 위해 함께 채운다.
	for y := h - 1; y >= 0; y-- {
		row := make([]byte, maskStride)
		for x := 0; x < w; x++ {
			if img.NRGBAAt(x, y).A == 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		buf.Write(row)
	}
	return buf.Bytes()
}

// dimByte는 아이콘 디렉터리의 너비·높이 칸 값이다. 256은 0으로 적는다.
func dimByte(size int) byte {
	if size >= 256 {
		return 0
	}
	return byte(size)
}

// ICO는 sizes 크기를 담은 .ico 파일 내용을 만든다.
func ICO(sizes []int) ([]byte, error) {
	imgs, err := encodeImages(sizes)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&buf, le, [3]uint16{0, 1, uint16(len(imgs))})
	offset := 6 + 16*len(imgs)
	for _, im := range imgs {
		buf.Write([]byte{dimByte(im.size), dimByte(im.size), 0, 0})
		_ = binary.Write(&buf, le, [2]uint16{1, 32})
		_ = binary.Write(&buf, le, [2]uint32{uint32(len(im.data)), uint32(offset)})
		offset += len(im.data)
	}
	for _, im := range imgs {
		buf.Write(im.data)
	}
	return buf.Bytes(), nil
}

// 리소스 종류와 언어다.
const (
	rtIcon      = 3
	rtGroupIcon = 14
	langEnUS    = 0x0409
	// GroupIconID는 실행 파일 아이콘 묶음의 리소스 번호다. 탐색기는 첫 아이콘 묶음을 실행 파일 아이콘으로 쓴다.
	GroupIconID = 1
)

// Syso는 sizes 크기 아이콘을 실행 파일 아이콘으로 넣는 x64 COFF 리소스 오브젝트(.syso)를 만든다.
// 저장소 루트에 rsrc_windows_amd64.syso로 두면 go build가 Windows x64 실행 파일에 넣는다.
func Syso(sizes []int) ([]byte, error) {
	imgs, err := encodeImages(sizes)
	if err != nil {
		return nil, err
	}
	n := len(imgs)
	// 아이콘 묶음(GRPICONDIR): 각 항목이 RT_ICON 리소스 번호 1..n을 가리킨다.
	var group bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&group, le, [3]uint16{0, 1, uint16(n)})
	for i, im := range imgs {
		group.Write([]byte{dimByte(im.size), dimByte(im.size), 0, 0})
		_ = binary.Write(&group, le, [2]uint16{1, 32})
		_ = binary.Write(&group, le, uint32(len(im.data)))
		_ = binary.Write(&group, le, uint16(i+1))
	}

	// 리소스 트리: 종류 → 번호 → 언어 → 데이터 항목. 디렉터리를 먼저 모두 두고 데이터 항목, 데이터 순이다.
	const dirHdr, dirEnt, dataEnt = 16, 8, 16
	rootOff := 0
	iconDirOff := rootOff + dirHdr + 2*dirEnt
	groupDirOff := iconDirOff + dirHdr + n*dirEnt
	langOff := groupDirOff + dirHdr + dirEnt // 언어 디렉터리 n+1개(아이콘 n개, 묶음 1개)
	dataEntOff := langOff + (n+1)*(dirHdr+dirEnt)
	blobOff := align8(dataEntOff + (n+1)*dataEnt)

	blobs := make([][]byte, 0, n+1)
	for _, im := range imgs {
		blobs = append(blobs, im.data)
	}
	blobs = append(blobs, group.Bytes())
	blobAt := make([]int, len(blobs))
	end := blobOff
	for i, b := range blobs {
		blobAt[i] = end
		end = align8(end + len(b))
	}
	sec := make([]byte, end)

	putDir := func(off, ids int) {
		le.PutUint16(sec[off+14:], uint16(ids)) // NumberOfIdEntries(이름 항목은 없다)
	}
	putEnt := func(off, id int, target int, isDir bool) {
		le.PutUint32(sec[off:], uint32(id))
		t := uint32(target)
		if isDir {
			t |= 0x80000000
		}
		le.PutUint32(sec[off+4:], t)
	}
	// 뿌리: RT_ICON(3), RT_GROUP_ICON(14). 번호가 작은 순서여야 한다.
	putDir(rootOff, 2)
	putEnt(rootOff+dirHdr, rtIcon, iconDirOff, true)
	putEnt(rootOff+dirHdr+dirEnt, rtGroupIcon, groupDirOff, true)
	// RT_ICON 아래 번호 1..n, RT_GROUP_ICON 아래 번호 GroupIconID
	putDir(iconDirOff, n)
	for i := 0; i < n; i++ {
		putEnt(iconDirOff+dirHdr+i*dirEnt, i+1, langOff+i*(dirHdr+dirEnt), true)
	}
	putDir(groupDirOff, 1)
	putEnt(groupDirOff+dirHdr, GroupIconID, langOff+n*(dirHdr+dirEnt), true)
	// 언어 디렉터리마다 데이터 항목 하나
	var relocs []uint32
	for i := 0; i <= n; i++ {
		lo := langOff + i*(dirHdr+dirEnt)
		putDir(lo, 1)
		de := dataEntOff + i*dataEnt
		putEnt(lo+dirHdr, langEnUS, de, false)
		// OffsetToData는 실행 파일 안의 RVA다. 링커가 이 섹션의 RVA를 더하도록 재배치를 단다.
		le.PutUint32(sec[de:], uint32(blobAt[i]))
		le.PutUint32(sec[de+4:], uint32(len(blobs[i])))
		relocs = append(relocs, uint32(de))
		copy(sec[blobAt[i]:], blobs[i])
	}
	return coffObject(sec, relocs), nil
}

func align8(n int) int { return (n + 7) &^ 7 }

// coffObject는 .rsrc 섹션 하나(sec)와 그 섹션 기준 ADDR32NB 재배치(relocs)를 담은 x64 COFF 오브젝트를 만든다.
func coffObject(sec []byte, relocs []uint32) []byte {
	const (
		fileHdr        = 20
		secHdr         = 40
		relocSize      = 10
		machineAMD64   = 0x8664
		relAddr32NB    = 0x0003     // IMAGE_REL_AMD64_ADDR32NB
		secFlags       = 0x40000040 // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ
		symClassStatic = 3
	)
	le := binary.LittleEndian
	rawOff := fileHdr + secHdr
	relocOff := rawOff + len(sec)
	symOff := relocOff + relocSize*len(relocs)
	var buf bytes.Buffer
	// IMAGE_FILE_HEADER
	_ = binary.Write(&buf, le, struct {
		Machine, Sections        uint16
		Time, SymPtr, SymCount   uint32
		OptHeaderSize, Character uint16
	}{machineAMD64, 1, 0, uint32(symOff), 1, 0, 0})
	// IMAGE_SECTION_HEADER
	_ = binary.Write(&buf, le, struct {
		Name                                [8]byte
		VirtSize, VirtAddr, RawSize, RawPtr uint32
		RelocPtr, LinePtr                   uint32
		RelocCount, LineCount               uint16
		Characteristics                     uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(sec)), uint32(rawOff), uint32(relocOff), 0, uint16(len(relocs)), 0, secFlags})
	buf.Write(sec)
	for _, r := range relocs {
		_ = binary.Write(&buf, le, struct {
			VirtAddr, SymIndex uint32
			Type               uint16
		}{r, 0, relAddr32NB})
	}
	// 기호 표: 섹션 기호 .rsrc 하나. 재배치가 이 기호(섹션 시작)를 기준으로 한다.
	_ = binary.Write(&buf, le, struct {
		Name          [8]byte
		Value         uint32
		Section       int16
		Type          uint16
		Class, AuxCnt uint8
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 1, 0, symClassStatic, 0})
	// 문자열 표: 크기 칸(4)뿐이다.
	_ = binary.Write(&buf, le, uint32(4))
	return buf.Bytes()
}
