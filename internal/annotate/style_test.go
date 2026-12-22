package annotate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenStyleDefaults(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	cases := []struct {
		name         string
		path         string
		wantC, wantS int
	}{
		{"empty path", "", 0, 1},
		{"missing file", filepath.Join(dir, "none.json"), 0, 1},
		{"broken json", write("broken.json", "{not json"), 0, 1},
		{"empty file", write("empty.json", ""), 0, 1},
		{"wrong types", write("types.json", `{"color_index":"red","stroke_index":[1]}`), 0, 1},
		{"out of range", write("range.json", `{"color_index":9,"stroke_index":-1}`), 0, 1},
		{"color only", write("color.json", `{"color_index":3}`), 3, 1},
		{"stroke only out of range", write("stroke.json", `{"color_index":2,"stroke_index":3}`), 2, 1},
		{"valid", write("ok.json", `{"color_index":4,"stroke_index":2}`), 4, 2},
		{"valid zero", write("zero.json", `{"color_index":0,"stroke_index":0}`), 0, 0},
	}
	for _, c := range cases {
		gotC, gotS := OpenStyle(c.path).Get()
		if gotC != c.wantC || gotS != c.wantS {
			t.Errorf("%s: got (%d,%d), want (%d,%d)", c.name, gotC, gotS, c.wantC, c.wantS)
		}
	}
}

func TestStyleSetSavesAndReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "CaptureAgent", "viewer_config.json")
	st := OpenStyle(path)
	// 바뀐 것이 없으면 파일을 만들지 않는다.
	if err := st.Set(-1, defaultStrokeIndex); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("an unchanged style must not be written, stat err=%v", err)
	}
	if err := st.Set(3, -1); err != nil {
		t.Fatalf("Set color: %v", err)
	}
	if err := st.Set(-1, 0); err != nil {
		t.Fatalf("Set stroke: %v", err)
	}
	if err := st.Set(99, 99); err != nil {
		t.Fatalf("out-of-range values must be ignored, got %v", err)
	}
	if c, s := OpenStyle(path).Get(); c != 3 || s != 0 {
		t.Fatalf("reopened style = (%d,%d), want (3,0)", c, s)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file should not remain, stat err=%v", err)
	}
}

func TestStyleKeepsChoiceWhenItCannotBeSaved(t *testing.T) {
	// 폴더 자리에 파일이 있으면 저장하지 못한다.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	st := OpenStyle(filepath.Join(blocker, "viewer_config.json"))
	if err := st.Set(2, 2); err == nil {
		t.Fatal("saving under a file must fail")
	}
	if c, s := st.Get(); c != 2 || s != 2 {
		t.Fatalf("the choice must stay for this run, got (%d,%d)", c, s)
	}
	// 경로가 없으면 저장하지 않고 기억만 한다.
	mem := OpenStyle("")
	if err := mem.Set(1, 0); err != nil {
		t.Fatalf("Set without a path: %v", err)
	}
	if c, s := mem.Get(); c != 1 || s != 0 {
		t.Fatalf("in-memory style = (%d,%d), want (1,0)", c, s)
	}
}

func TestDefaultStylePathLocation(t *testing.T) {
	p := DefaultStylePath()
	if p == "" {
		t.Skip("no user folder in this environment")
	}
	if filepath.Base(p) != "viewer_config.json" || filepath.Base(filepath.Dir(p)) != "CaptureAgent" {
		t.Fatalf("unexpected config path %q", p)
	}
}
