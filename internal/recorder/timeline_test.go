package recorder

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFrameTimelineFollowsRealElapsedTime(t *testing.T) {
	const frameDur = int64(10_000_000 / 15)
	tl := newFrameTimeline(frameDur)

	// 3번, 4번 프레임은 떨어졌고 7번 프레임은 늦었다. 샘플 시간은 실제 시계를 따라야 한다.
	elapsed := []time.Duration{
		0, 66 * time.Millisecond, 133 * time.Millisecond,
		400 * time.Millisecond, 466 * time.Millisecond, 533 * time.Millisecond,
		1500 * time.Millisecond,
	}
	var stamps []int64
	for _, e := range elapsed {
		stamps = append(stamps, tl.Stamp(e))
	}
	for i := range elapsed {
		if want := elapsed[i].Nanoseconds() / 100; stamps[i] != want {
			t.Fatalf("frame %d: sample time %d, want %d", i, stamps[i], want)
		}
		if i > 0 && stamps[i] <= stamps[i-1] {
			t.Fatalf("frame %d: sample time %d is not after %d", i, stamps[i], stamps[i-1])
		}
	}

	// 길이는 다음 프레임까지의 간격이고 마지막은 기본값을 쓰므로, 합이 Length와 같다.
	var sum int64
	for i := 0; i < len(stamps)-1; i++ {
		sum += stamps[i+1] - stamps[i]
	}
	sum += frameDur
	if got := tl.Length(); got != time.Duration((stamps[len(stamps)-1]+frameDur)*100) {
		t.Fatalf("Length = %v", got)
	}
	if time.Duration(sum*100) != tl.Length() {
		t.Fatalf("durations sum to %v, Length is %v", time.Duration(sum*100), tl.Length())
	}
	if tl.Frames() != len(elapsed) {
		t.Fatalf("Frames = %d, want %d", tl.Frames(), len(elapsed))
	}
}

func TestFrameTimelineStaysMonotonicOnStalledClock(t *testing.T) {
	tl := newFrameTimeline(666_666)
	first := tl.Stamp(5 * time.Millisecond) // 첫 프레임은 0으로 고정한다
	if first != 0 {
		t.Fatalf("first sample time = %d, want 0", first)
	}
	prev := first
	for _, e := range []time.Duration{0, 0, 10 * time.Millisecond, 9 * time.Millisecond, 10 * time.Millisecond} {
		ts := tl.Stamp(e)
		if ts <= prev {
			t.Fatalf("sample time %d did not increase past %d", ts, prev)
		}
		prev = ts
	}
	if newFrameTimeline(1).Length() != 0 {
		t.Fatal("empty timeline must have zero length")
	}
}

func TestClipFileNameFormat(t *testing.T) {
	ts := time.Date(2026, 3, 4, 5, 6, 7, 89_000_000, time.Local)
	got := ClipFileName(12, ts)
	if got != "clip_12_20260304_050607.089.mp4" {
		t.Fatalf("ClipFileName = %q", got)
	}
	if !isClipFileName(got) {
		t.Fatalf("own name %q not recognised", got)
	}
	other := ClipFileName(12, ts.Add(time.Millisecond))
	if other == got {
		t.Fatal("recordings started a millisecond apart must not share a name")
	}
}

func TestIsClipFileName(t *testing.T) {
	for _, name := range []string{"clip_3_20260304_050607.089.mp4", "CLIP_0_20260304_050607.000.MP4", "clip_3_20260304_050607.089.mp4.sb-545379b8-M61ISM"} {
		if !isClipFileName(name) {
			t.Errorf("%q should match", name)
		}
	}
	// 이전 버전 이름(clip_<날짜>_<시각>.mp4)은 사용자가 보관 중일 수 있어 맞추지 않는다.
	for _, name := range []string{"clip_20260304_050607.mp4", "clip.mp4", "clip_final.mp4", "clip_3_20260304_050607.089.mov", "my_clip_3_20260304_050607.089.mp4", "clip_3_20260304_050607.089.mp4.bak", "clip.mp4.sb-545379b8-M61ISM", "notes.txt"} {
		if isClipFileName(name) {
			t.Errorf("%q must not match", name)
		}
	}
}

func TestCleanupStaleClipsOnlyRemovesOwnFiles(t *testing.T) {
	dir := t.TempDir()
	own := []string{"clip_1_20260304_050607.089.mp4", "clip_12_20260304_050607.123.mp4", "clip_13_20260304_050607.123.mp4.sb-545379b8-M61ISM"}
	keep := []string{"holiday.mp4", "clip_final.mp4", "clip_1_20260304_050607.089.mp4.bak", "clip_20260304_050607.mp4"}
	for _, n := range append(append([]string{}, own...), keep...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 클립 이름을 가진 폴더는 녹화 파일이 아니다.
	if err := os.Mkdir(filepath.Join(dir, "clip_9_20260304_050607.089.mp4"), 0o755); err != nil {
		t.Fatal(err)
	}

	if n := CleanupStaleClips(dir); n != len(own) {
		t.Fatalf("removed %d files, want %d", n, len(own))
	}
	for _, n := range own {
		if _, err := os.Stat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed", n)
		}
	}
	for _, n := range keep {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s must be kept: %v", n, err)
		}
	}
	if n := CleanupStaleClips(filepath.Join(dir, "missing")); n != 0 {
		t.Fatalf("missing dir removed %d files", n)
	}
}

func TestCheckEncodeSize(t *testing.T) {
	for _, c := range [][2]int32{{16, 16}, {1920, 1080}, {3840, 2160}, {4096, 2304}, {5120, 1440}, {2304, 4096}} {
		if err := CheckEncodeSize(c[0], c[1]); err != nil {
			t.Errorf("%dx%d should be accepted: %v", c[0], c[1], err)
		}
	}
	for _, c := range [][2]int32{{4098, 2304}, {5120, 2880}, {7680, 4320}, {8000, 8000}} {
		err := CheckEncodeSize(c[0], c[1])
		if err == nil {
			t.Errorf("%dx%d should be rejected", c[0], c[1])
		} else if err.Error() != "Recording area is too large. Select a smaller region." {
			t.Errorf("unexpected message %q", err.Error())
		}
	}
}
