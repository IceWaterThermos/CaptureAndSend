package appicon

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 그림의 바깥 모서리는 투명하고, 바탕 타일과 고정 배지는 정해진 색이다. 크기가 달라도 같은 그림이다.
func TestRenderKeepsTheDesignAtEverySize(t *testing.T) {
	for _, s := range []int{16, 32, 256} {
		img := Render(s)
		at := func(gx, gy float64) [4]uint8 {
			c := img.NRGBAAt(int(gx*float64(s)/grid), int(gy*float64(s)/grid))
			return [4]uint8{c.R, c.G, c.B, c.A}
		}
		if c := at(0.2, 0.2); c[3] != 0 {
			t.Errorf("size %d: corner is not transparent: %v", s, c)
		}
		if c := at(3, 16); c != [4]uint8{bgDark.r, bgDark.g, bgDark.b, 255} {
			t.Errorf("size %d: tile color = %v", s, c)
		}
		if c := at(25, 27.5); c != [4]uint8{white.r, white.g, white.b, 255} {
			t.Errorf("size %d: pin stem = %v, want white", s, c)
		}
		if c := at(27, 25); c != [4]uint8{pinBg.r, pinBg.g, pinBg.b, 255} {
			t.Errorf("size %d: pin badge = %v", s, c)
		}
	}
}

// 32 크기는 트레이 아이콘과 거의 같은 픽셀이 된다. 다른 곳은 가장자리 부드럽게 한 픽셀뿐이다.
func TestRender32MatchesTheTrayLayout(t *testing.T) {
	img := Render(32)
	// 트레이 아이콘의 픽셀 좌표로 몇 곳을 확인한다(internal/tray CreateAppIcon).
	checks := []struct {
		x, y int
		want rgba
	}{
		{6, 6, sky}, {10, 6, sky}, {6, 25, sky}, {25, 6, sky},
		{15, 11, frameBlue}, {12, 16, paper}, {14, 20, frameBlue}, {24, 22, white},
	}
	for _, c := range checks {
		got := img.NRGBAAt(c.x, c.y)
		if got.R != c.want.r || got.G != c.want.g || got.B != c.want.b || got.A != 255 {
			t.Errorf("pixel (%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

func TestICOHoldsEverySize(t *testing.T) {
	data, err := ICO(Sizes)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if le.Uint16(data[0:]) != 0 || le.Uint16(data[2:]) != 1 || int(le.Uint16(data[4:])) != len(Sizes) {
		t.Fatalf("bad ICONDIR header % x", data[:6])
	}
	for i, s := range Sizes {
		e := data[6+16*i:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		size, off := le.Uint32(e[8:]), le.Uint32(e[12:])
		if w != s || int(off+size) > len(data) {
			t.Fatalf("entry %d: width %d size %d offset %d (file %d bytes)", i, w, size, off, len(data))
		}
		img := data[off : off+size]
		if s >= pngMinSize {
			p, err := png.Decode(bytes.NewReader(img))
			if err != nil || p.Bounds().Dx() != s {
				t.Fatalf("entry %d: PNG %v %v", i, p.Bounds(), err)
			}
			continue
		}
		if le.Uint32(img[0:]) != 40 || int(int32(le.Uint32(img[4:]))) != s || int(int32(le.Uint32(img[8:]))) != 2*s || le.Uint16(img[14:]) != 32 {
			t.Fatalf("entry %d: bad BITMAPINFOHEADER % x", i, img[:16])
		}
		mask := ((s + 31) / 32) * 4 * s
		if len(img) != 40+s*s*4+mask {
			t.Fatalf("entry %d: DIB is %d bytes, want %d", i, len(img), 40+s*s*4+mask)
		}
	}
}

// .syso는 .rsrc 섹션 하나를 가진 x64 COFF 오브젝트이고, 리소스 트리의 아이콘 묶음이 모든 크기의 아이콘을
// 가리킨다. 데이터 항목마다 링커가 RVA를 더할 재배치가 있다.
func TestSysoIsAResourceObject(t *testing.T) {
	data, err := Syso(Sizes)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("debug/pe can't read the object: %v", err)
	}
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || len(f.Sections) != 1 || f.Sections[0].Name != ".rsrc" {
		t.Fatalf("machine %#x, sections %v", f.Machine, f.Sections)
	}
	if len(f.Symbols) != 1 || f.Symbols[0].Name != ".rsrc" || f.Symbols[0].SectionNumber != 1 {
		t.Fatalf("symbols = %+v", f.Symbols)
	}
	sec := f.Sections[0]
	if len(sec.Relocs) != len(Sizes)+1 {
		t.Fatalf("%d relocations, want %d", len(sec.Relocs), len(Sizes)+1)
	}
	raw, err := sec.Data()
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	type entry struct{ id, target uint32 }
	readDir := func(off uint32) []entry {
		named, ids := le.Uint16(raw[off+12:]), le.Uint16(raw[off+14:])
		var out []entry
		for i := 0; i < int(named)+int(ids); i++ {
			e := raw[off+16+uint32(i)*8:]
			out = append(out, entry{le.Uint32(e), le.Uint32(e[4:])})
		}
		return out
	}
	// 종류 → 번호 → 언어 → 데이터 항목을 따라 내용을 꺼낸다. 데이터 항목의 OffsetToData는 재배치 전이라
	// 섹션 안의 위치다.
	leaf := func(typ, id uint32) []byte {
		t.Helper()
		for _, te := range readDir(0) {
			if te.id != typ {
				continue
			}
			for _, ne := range readDir(te.target &^ 0x80000000) {
				if ne.id != id {
					continue
				}
				le2 := readDir(ne.target &^ 0x80000000)
				if len(le2) != 1 || le2[0].target&0x80000000 != 0 {
					t.Fatalf("type %d id %d: bad language directory %+v", typ, id, le2)
				}
				de := le2[0].target
				found := false
				for _, r := range sec.Relocs {
					if r.VirtualAddress == de && r.Type == 3 && r.SymbolTableIndex == 0 {
						found = true
					}
				}
				if !found {
					t.Fatalf("type %d id %d: no ADDR32NB relocation at data entry %#x", typ, id, de)
				}
				off, size := le.Uint32(raw[de:]), le.Uint32(raw[de+4:])
				return raw[off : off+size]
			}
		}
		t.Fatalf("resource type %d id %d not found", typ, id)
		return nil
	}
	group := leaf(rtGroupIcon, GroupIconID)
	if le.Uint16(group[2:]) != 1 || int(le.Uint16(group[4:])) != len(Sizes) {
		t.Fatalf("bad GRPICONDIR % x", group[:6])
	}
	for i, s := range Sizes {
		e := group[6+14*i:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		size, id := le.Uint32(e[8:]), le.Uint16(e[12:])
		icon := leaf(rtIcon, uint32(id))
		if w != s || int(size) != len(icon) {
			t.Fatalf("group entry %d: width %d size %d, icon %d bytes", i, w, size, len(icon))
		}
	}
}

// 저장소의 .syso와 .ico는 지금 코드로 다시 만든 것과 같아야 한다. 다르면 go generate를 실행한다.
func TestCommittedIconFilesAreUpToDate(t *testing.T) {
	root := filepath.Join("..", "..")
	for name, make := range map[string]func([]int) ([]byte, error){
		"rsrc_windows_amd64.syso":                   Syso,
		filepath.Join("assets", "CaptureAgent.ico"): ICO,
	} {
		want, err := make(Sizes)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("%s: %v (run go generate in the repository root)", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s is out of date: run go generate in the repository root", name)
		}
	}
}
