//go:build windows

package aichat

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

func TestSyncPromptTemplateStrictLifecycle(t *testing.T) {
	ts := time.Date(2026, 12, 17, 11, 20, 0, 0, time.Local)

	// 1. 표시가 0개인 #1을 연다 -> 단독 "#1 : " 줄이 생긴다
	items := []Attachment{
		{ID: 1, Kind: "image", CapturedAt: ts, Width: 500, Height: 400, ShapeCount: 0},
	}
	got := SyncPromptTemplate("", items)
	if got != "#1 : " {
		t.Fatalf("expected '#1 : ', got %q", got)
	}

	// 2. #1에 표시 1을 그린다 -> 단독 "#1 : " 줄은 반드시 사라지고 "#1 - 1 : "만 남아야 한다
	items[0].ShapeCount = 1
	got = SyncPromptTemplate(got, items)
	if got != "#1 - 1 : " {
		t.Fatalf("standalone #1 should disappear once #1 has objects; got %q", got)
	}

	// 3. 사용자가 #1 - 1에 메모를 쓰고, #1에 표시 2를 그린 뒤 #2(표시 1개)를 연다
	userText := "#1 - 1 : 버튼이 잘려보임"
	items[0].ShapeCount = 2
	items = append(items, Attachment{ID: 2, Kind: "image", CapturedAt: ts.Add(time.Second), Width: 300, Height: 200, ShapeCount: 1})
	got = SyncPromptTemplate(userText, items)
	want := "#1 - 1 : 버튼이 잘려보임\r\n#1 - 2 : \r\n#2 - 1 : "
	if got != want {
		t.Fatalf("unexpected synced template:\ngot:  %q\nwant: %q", got, want)
	}

	// 4. #1을 닫는다 -> #1 줄은 모두 사라져야 하고 #2의 메모는 그대로 남는다
	userText = "#1 - 1 : 버튼이 잘려보임\r\n#1 - 2 : \r\n#2 - 1 : 헤더 정렬 수정"
	items = items[1:]
	got = SyncPromptTemplate(userText, items)
	if got != "#2 - 1 : 헤더 정렬 수정" {
		t.Fatalf("closed capture #1 must be removed while keeping #2; got %q", got)
	}

	// 5. #2를 닫는다 -> 프롬프트 템플릿이 깔끔하게 비어 있다
	got = SyncPromptTemplate(got, nil)
	if got != "" {
		t.Fatalf("expected empty prompt after closing all captures, got %q", got)
	}
}

func TestComputeBottomCenterRect(t *testing.T) {
	work := win32.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	r := ComputeBottomCenterRect(500, 260, work, 28)
	if r.Left != 710 || r.Right != 1210 {
		t.Fatalf("expected horizontally centered [710..1210], got [%d..%d]", r.Left, r.Right)
	}
	if r.Bottom != 1012 || r.Top != 752 {
		t.Fatalf("expected bottom-aligned 28px above taskbar [752..1012], got [%d..%d]", r.Top, r.Bottom)
	}
}

func TestFirstUnfilledCaretPos(t *testing.T) {
	// 캐럿은 "#1 - 1 : " 바로 뒤(UTF-16 코드 유닛 9개)에 놓여야 한다
	s1 := "#1 - 1 : \r\n#1 - 2 : "
	if pos := FirstUnfilledCaretPos(s1); pos != len("#1 - 1 : ") {
		t.Fatalf("expected caret at %d, got %d", len("#1 - 1 : "), pos)
	}

	// 첫 줄에 이미 한글 메모가 있으면 캐럿은 "#1 - 2 : " 끝으로 간다
	s2 := "#1 - 1 : 수정\r\n#1 - 2 : "
	want := utf16Len("#1 - 1 : 수정\r\n#1 - 2 : ")
	if pos := FirstUnfilledCaretPos(s2); pos != want {
		t.Fatalf("expected caret at %d, got %d", want, pos)
	}
}

func TestSyncPromptTemplateKeepsMultilineNotesInPlace(t *testing.T) {
	items := []Attachment{
		{ID: 1, Kind: "image", ShapeCount: 1},
		{ID: 2, Kind: "image"},
	}
	text := "로그인 화면 점검\r\n" +
		"#1 - 1 : 버튼이 잘림\r\n" +
		"   모바일에서만 발생\r\n" +
		"   폭 360px\r\n" +
		"#2 : 헤더 색\r\n" +
		"\r\n" +
		"전체적으로 여백 확인 부탁"

	// #3을 열어도 #1 - 1에 이어 쓴 줄이 다른 곳으로 옮겨 가면 안 된다.
	items = append(items, Attachment{ID: 3, Kind: "image"})
	got := SyncPromptTemplate(text, items)
	want := "로그인 화면 점검\r\n" +
		"#1 - 1 : 버튼이 잘림\r\n" +
		"   모바일에서만 발생\r\n" +
		"   폭 360px\r\n" +
		"#2 : 헤더 색\r\n" +
		"#3 : \r\n" +
		"\r\n" +
		"전체적으로 여백 확인 부탁"
	if got != want {
		t.Fatalf("multi-line note moved:\ngot:  %q\nwant: %q", got, want)
	}

	// #1을 닫으면 템플릿 줄이 그 아래 메모 줄과 함께 지워진다.
	got = SyncPromptTemplate(got, items[1:])
	want = "로그인 화면 점검\r\n#2 : 헤더 색\r\n#3 : \r\n\r\n전체적으로 여백 확인 부탁"
	if got != want {
		t.Fatalf("closing #1 should drop its note lines:\ngot:  %q\nwant: %q", got, want)
	}

	// 이미 동기화된 글을 다시 동기화해도 결과가 변하지 않는다.
	if again := SyncPromptTemplate(got, items[1:]); again != got {
		t.Fatalf("sync is not idempotent:\nfirst:  %q\nsecond: %q", got, again)
	}
}

// 메모를 적은 뒤 표시를 그리거나 지우거나 되돌려도 열린 캡처의 메모는 사라지지 않아야 한다.
func TestSyncPromptTemplateKeepsNotesWhenMarksChange(t *testing.T) {
	img := func(shapes int) []Attachment {
		return []Attachment{{ID: 1, Kind: "image", ShapeCount: shapes}, {ID: 2, Kind: "image"}}
	}
	cases := []struct {
		name, text string
		shapes     int
		want       string
	}{
		{"note then first mark", "#1 : 버튼 잘림\r\n#2 : 헤더", 1, "#1 - 1 : 버튼 잘림\r\n#2 : 헤더"},
		{"all marks removed", "#1 - 1 : 박스 메모\r\n#1 - 2 : 둘째\r\n#2 : ", 0, "#1 : 박스 메모\r\n둘째\r\n#2 : "},
		{"one mark undone", "#1 - 1 : a\r\n#1 - 2 : b\r\n#2 : ", 1, "#1 - 1 : a\r\nb\r\n#2 : "},
		{"empty lines vanish quietly", "#1 - 1 : \r\n#1 - 2 : \r\n#2 : ", 0, "#1 : \r\n#2 : "},
		{"continuation follows the note", "#1 : 첫 줄\r\n  둘째 줄\r\n#2 : ", 2, "#1 - 1 : 첫 줄\r\n  둘째 줄\r\n#1 - 2 : \r\n#2 : "},
	}
	for _, tc := range cases {
		got := SyncPromptTemplate(tc.text, img(tc.shapes))
		if got != tc.want {
			t.Errorf("%s:\ngot:  %q\nwant: %q", tc.name, got, tc.want)
			continue
		}
		if again := SyncPromptTemplate(got, img(tc.shapes)); again != got {
			t.Errorf("%s: not idempotent: %q", tc.name, again)
		}
	}
	// 캡처를 닫으면 그 메모는 지운다.
	if got := SyncPromptTemplate("#1 - 1 : a\r\n#2 : b", []Attachment{{ID: 2, Kind: "image"}}); got != "#2 : b" {
		t.Fatalf("closed capture's note must go: %q", got)
	}
}

func TestSyncPromptTemplateKeepsVideoNoteWhenDurationChanges(t *testing.T) {
	text := "#4 (video 3.0s) : 깜빡임"
	items := []Attachment{{ID: 4, Kind: "video", Duration: 3200 * time.Millisecond}}
	got := SyncPromptTemplate(text, items)
	if got != "#4 (video 3.2s) : 깜빡임" {
		t.Fatalf("video note lost after duration change: %q", got)
	}
}

func TestFirstUnfilledCaretPosSkipsLinesWithContinuation(t *testing.T) {
	s := "#1 : \r\n  아래 줄에 쓴 메모\r\n#2 : "
	want := utf16Len("#1 : \r\n  아래 줄에 쓴 메모\r\n#2 : ")
	if pos := FirstUnfilledCaretPos(s); pos != want {
		t.Fatalf("expected caret at %d, got %d", want, pos)
	}
	// LF만 있는 글(예: 붙여넣은 글)도 줄바꿈마다 한 유닛으로 센다.
	lf := "#1 : 메모\n#2 : "
	if pos := FirstUnfilledCaretPos(lf); pos != utf16Len(lf) {
		t.Fatalf("expected caret at end of LF text (%d), got %d", utf16Len(lf), pos)
	}
}

func TestBuildPasteMessage(t *testing.T) {
	images := []Attachment{
		{ID: 1, Kind: "image", ShapeCount: 2},
		{ID: 3, Kind: "image"},
	}
	videos := []Attachment{{ID: 4, Kind: "video", Duration: 6400 * time.Millisecond}}
	prompt := "#1 - 1 : 버튼 잘림\r\n#1 - 2 : \r\n#3 : \r\n#4 (video 6.4s) : 깜빡임\r\n  두 번째 줄"

	got := BuildPasteMessage(prompt, images, videos)
	want := "[Attachment order] image 1 = #1 (marks 1-2), image 2 = #3, video 1 = #4 (6.4s)\r\n" +
		"Note: '#N - K' is mark K drawn on capture #N.\r\n" +
		"\r\n" +
		"#1 - 1 : 버튼 잘림\r\n" +
		"#4 (video 6.4s) : 깜빡임\r\n" +
		"  두 번째 줄"
	if got != want {
		t.Fatalf("unexpected paste message:\ngot:  %q\nwant: %q", got, want)
	}

	// 메모가 다음 줄에 있는 템플릿 줄은 남긴다.
	got = BuildPasteMessage("#3 : \r\n버튼이 안 눌림", []Attachment{{ID: 3, Kind: "image"}}, nil)
	if !strings.HasSuffix(got, "#3 :\r\n버튼이 안 눌림") || strings.Contains(got, "Note:") {
		t.Fatalf("continuation note dropped or legend wrong: %q", got)
	}

	// 앱이 붙이는 글은 화면 문구처럼 영어다. 표시가 하나인 이미지도 확인한다.
	got = BuildPasteMessage("", []Attachment{{ID: 2, Kind: "image", ShapeCount: 1}}, videos)
	if want := "[Attachment order] image 1 = #2 (mark 1), video 1 = #4 (6.4s)\r\nNote: '#N - K' is mark K drawn on capture #N."; got != want {
		t.Fatalf("message without notes:\ngot:  %q\nwant: %q", got, want)
	}

	// 글만 있으면 범례가 없고 빈 템플릿 줄은 지워진다.
	if got := BuildPasteMessage("#1 : \r\n\r\n그냥 질문", nil, nil); got != "그냥 질문" {
		t.Fatalf("text-only message: %q", got)
	}
	if got := BuildPasteMessage("#1 : \r\n#2 : ", nil, nil); got != "" {
		t.Fatalf("all-empty template should produce no text, got %q", got)
	}
}

func TestProviderForExe(t *testing.T) {
	cases := []struct {
		name string
		exe  string
		want Provider
	}{
		{"Antigravity", `C:\Users\u\AppData\Local\Programs\antigravity\Antigravity.exe`, ProviderAntigravityApp},
		{"Claude MSIX", `C:\Program Files\WindowsApps\Claude_19.28495.1.0_x64__pzs8sxrjxfjjc\app\Claude.exe`, ProviderClaudeApp},
		{"Claude Squirrel", `C:\Users\u\AppData\Local\AnthropicClaude\app-0.9.0\claude.exe`, ProviderClaudeApp},
		{"Codex MSIX main window (ChatGPT.exe)", `C:\Program Files\WindowsApps\OpenAI.Codex_26.1209.5187.0_x64__2p2nqsd0c76g0\app\ChatGPT.exe`, ProviderCodexApp},
		{"Codex standalone", `C:\Users\u\AppData\Local\Programs\Codex\Codex.exe`, ProviderCodexApp},
		{"ChatGPT desktop is not Codex", `C:\Program Files\WindowsApps\OpenAI.ChatGPT-Desktop_1.2025.1.0_x64__2p2nqsd0c76g0\app\ChatGPT.exe`, ""},
		{"Windows Terminal", `C:\Program Files\WindowsApps\Microsoft.WindowsTerminal_1.21\WindowsTerminal.exe`, ""},
		{"PowerShell", `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, ""},
		{"Browser", `C:\Program Files\Google\Chrome\Application\chrome.exe`, ""},
		// 사용자 폴더 이름에 앱 이름이 들어 있어도 채팅 앱이 아니다.
		{"Project folder named antigravity", `C:\project\antigravity\tools\node.exe`, ""},
		{"Project folder named claude_", `C:\work\claude_tools\app.exe`, ""},
		{"Project folder named openai.codex", `D:\src\openai.codex_fork\electron.exe`, ""},
		{"Empty", "", ""},
	}
	for _, tc := range cases {
		got, ok := ProviderForExe(tc.exe)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: ProviderForExe = (%q, %v), want %q", tc.name, got, ok, tc.want)
		}
	}
}

func TestDisplayWindowTitle(t *testing.T) {
	cases := []struct{ app, title, want string }{
		{"Claude", "캐릭터성격변경 — Claude", "캐릭터성격변경"},
		{"Codex", "Fix login - Codex", "Fix login"},
		{"Claude", "Claude", "Claude"},
		{"Antigravity", "CaptureAgent - Antigravity - main.go", "CaptureAgent - Antigravity - main.go"},
	}
	for _, tc := range cases {
		if got := displayWindowTitle(tc.app, tc.title); got != tc.want {
			t.Errorf("displayWindowTitle(%q, %q) = %q, want %q", tc.app, tc.title, got, tc.want)
		}
	}
}

func TestParseConfigMigratesEarlierBuilds(t *testing.T) {
	cases := []struct {
		raw  string
		want Provider
	}{
		{`{"provider":"antigravity_app","provider_index":0,"work_dir":"C:\\project\\loginTest"}`, ProviderAntigravityApp},
		{`{"provider":"claude","provider_index":5,"work_dir":""}`, ProviderClaudeApp},
		{`{"provider":"codex","provider_index":6}`, ProviderCodexApp},
		{`{"provider":"opencode","provider_index":7}`, ""},
		{`{"provider":"active_window","provider_index":3}`, ""},
		{`{"provider_index":1}`, ProviderClaudeApp},
		{`not json`, ""},
	}
	for _, tc := range cases {
		cfg := parseConfig([]byte(tc.raw))
		if cfg.Target.Provider != tc.want || cfg.Target.Title != "" || cfg.Target.HasPoint {
			t.Errorf("parseConfig(%s) = %+v, want provider %q only", tc.raw, cfg.Target, tc.want)
		}
	}

	path := filepath.Join(t.TempDir(), "aichat_config.json")
	in := Config{Target: TargetConfig{Provider: ProviderClaudeApp, ExePath: `C:\x\Claude.exe`, Title: "방 — Claude"}}
	in.setInputPoint(ProviderClaudeApp, InputPoint{XRatio: 0.42, YFromBottom: 61.5})
	in.setInputPoint(ProviderCodexApp, InputPoint{XRatio: 0.5, YFromBottom: 40})
	if !in.Target.HasPoint || in.Target.PointXRatio != 0.42 {
		t.Fatalf("target must take the Claude input box point: %+v", in.Target)
	}
	if err := saveConfigTo(path, in); err != nil {
		t.Fatalf("saveConfigTo: %v", err)
	}
	if out := loadConfigFrom(path); !reflect.DeepEqual(out, in) {
		t.Fatalf("config round trip:\ngot:  %+v\nwant: %+v", out, in)
	}

	// 앱별 위치가 없던 빌드의 설정: 대상의 입력란 위치를 그 앱의 위치로 옮겨 읽는다.
	old := parseConfig([]byte(`{"target":{"provider":"claude_app","title":"방 — Claude","has_point":true,"point_x_ratio":0.3,"point_y_from_bottom_dip":55}}`))
	if pt, ok := old.InputPointFor(ProviderClaudeApp); !ok || pt != (InputPoint{XRatio: 0.3, YFromBottom: 55}) || !old.Target.HasPoint {
		t.Fatalf("old single point must migrate to the Claude entry: %+v", old)
	}
	// 앱을 바꾸면 그 앱의 위치를 쓰고, 지우면 그 앱만 빨간 상태가 된다.
	in.Target.Provider = ProviderAntigravityApp
	in.syncTargetPoint()
	if in.Target.HasPoint {
		t.Fatal("Antigravity has no input box point")
	}
	in.Target.Provider = ProviderCodexApp
	in.syncTargetPoint()
	if !in.Target.HasPoint || in.Target.PointYFromBottom != 40 {
		t.Fatalf("Codex point not applied: %+v", in.Target)
	}
	in.forgetInputPoint(ProviderCodexApp)
	if in.Target.HasPoint {
		t.Fatal("forgetting the Codex point must clear the target point")
	}
	if _, ok := in.InputPointFor(ProviderClaudeApp); !ok {
		t.Fatal("forgetting Codex must keep the Claude point")
	}
}

func TestChooseTargetWindow(t *testing.T) {
	claudeA := AppWindow{HWND: 11, Title: "방 A — Claude", ExePath: `C:\Program Files\WindowsApps\Claude_20.0.0.0_x64__p\app\Claude.exe`, Provider: ProviderClaudeApp}
	claudeB := AppWindow{HWND: 12, Title: "방 B — Claude", ExePath: claudeA.ExePath, Provider: ProviderClaudeApp}
	codex := AppWindow{HWND: 21, Title: "Codex", ExePath: `C:\x\ChatGPT.exe`, Provider: ProviderCodexApp}
	browser := AppWindow{HWND: 31, Title: "방 A — Claude", ExePath: `C:\x\chrome.exe`}

	// 저장된 실행 파일 경로는 이전 앱 버전의 것이지만 앱 종류는 여전히 일치한다.
	saved := TargetConfig{Provider: ProviderClaudeApp, ExePath: `C:\Program Files\WindowsApps\Claude_19.0.0.0_x64__p\app\Claude.exe`, Title: "방 B — Claude"}
	if got, err := chooseTargetWindow(saved, []AppWindow{browser, claudeA, claudeB, codex}); err != nil || got.HWND != 12 {
		t.Fatalf("title match: got %+v, %v", got, err)
	}
	// 그 앱의 창이 하나뿐이면 제목이 바뀌었어도 그 창을 쓴다(보내기 경로가 확인을 요청한다).
	saved.Title = "old"
	if got, err := chooseTargetWindow(saved, []AppWindow{browser, claudeA, codex}); err != nil || got.HWND != 11 {
		t.Fatalf("single window: got %+v, %v", got, err)
	}
	if _, err := chooseTargetWindow(saved, []AppWindow{browser, claudeA, claudeB}); err != errTargetAmbiguous {
		t.Fatalf("expected ambiguous error, got %v", err)
	}
	// Claude 채팅과 제목이 같은 브라우저 탭은 절대 일치로 보지 않는다.
	if _, err := chooseTargetWindow(saved, []AppWindow{browser, codex}); err != errTargetNotFound {
		t.Fatalf("expected not-found error, got %v", err)
	}
	if _, err := chooseTargetWindow(TargetConfig{}, []AppWindow{claudeA}); err != errNoTarget {
		t.Fatalf("expected no-target error, got %v", err)
	}
}

func TestInputBoxPointFollowsWindowSizeAndDPI(t *testing.T) {
	rc := win32.Rect{Left: 100, Top: 50, Right: 1300, Bottom: 950}
	picked := point{x: 700, y: 880} // 96 DPI에서 아래쪽 가장자리 위 70px
	tgt := pickPointToTarget(TargetConfig{Provider: ProviderClaudeApp}, picked, rc, 96)
	if !tgt.HasPoint || tgt.PointYFromBottom != 70 {
		t.Fatalf("unexpected picked target: %+v", tgt)
	}
	if pt, ok := targetClickPoint(tgt, rc, 96); !ok || pt != picked {
		t.Fatalf("round trip: got %+v ok=%v, want %+v", pt, ok, picked)
	}
	// 창 크기를 바꾸고 150% 모니터로 옮겼다. 가로 비율은 같고, 아래쪽 가장자리 위 105px이다.
	rc2 := win32.Rect{Left: -1800, Top: 0, Right: -600, Bottom: 1200}
	pt, ok := targetClickPoint(tgt, rc2, 144)
	if !ok || pt.x != -1200 || pt.y != 1095 {
		t.Fatalf("resized: got %+v ok=%v", pt, ok)
	}
	// 주 모니터 위쪽 125% 모니터에서 최대화한 창(테두리가 화면 밖으로 8px씩 나간다).
	rc3 := win32.Rect{Left: -10, Top: -1450, Right: 1930, Bottom: -70}
	pt, ok = targetClickPoint(tgt, rc3, 120)
	if !ok || pt.x != -10+int32(math.Round(tgt.PointXRatio*1940)) || pt.y != -70-int32(math.Round(70*120.0/96.0)) {
		t.Fatalf("monitor above primary: got %+v ok=%v", pt, ok)
	}
	// 저장된 지점을 담기에는 너무 낮은 창이면 클릭하지 않는다.
	if _, ok := targetClickPoint(tgt, win32.Rect{Left: 0, Top: 0, Right: 400, Bottom: 60}, 96); ok {
		t.Fatalf("point outside a short window must be rejected")
	}
	if _, ok := targetClickPoint(TargetConfig{}, rc, 96); ok {
		t.Fatalf("no saved point must not click")
	}
}

func TestComposerLayoutButtonsDoNotOverlap(t *testing.T) {
	for _, dpi := range []int32{96, 120, 144, 192} {
		lay := computeComposerLayout(win32.ScaleDPI(420, dpi), win32.ScaleDPI(210, dpi), dpi)
		order := []win32.Rect{lay.btnCapture, lay.btnPinAll, lay.btnCloseAll, lay.btnReset, lay.btnPin, lay.btnClose}
		for i := 1; i < len(order); i++ {
			if order[i-1].Right > order[i].Left {
				t.Fatalf("dpi %d: caption buttons overlap: %+v", dpi, order)
			}
		}
		if lay.btnAgent.Width() <= 0 || lay.btnAgent.Right > lay.statusBox.Left || lay.statusBox.Right > lay.btnSend.Left {
			t.Fatalf("dpi %d: bottom bar overlaps: agent=%+v status=%+v send=%+v", dpi, lay.btnAgent, lay.statusBox, lay.btnSend)
		}
		if lay.promptBox.Height() <= 0 {
			t.Fatalf("dpi %d: no room for the prompt editor", dpi)
		}
	}
}

func TestWin32StructSizes(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("sizes are checked for 64-bit Windows")
	}
	if got := unsafe.Sizeof(toolInfoW{}); got != 64 {
		t.Fatalf("toolInfoW must be TTTOOLINFOW_V2_SIZE (64), got %d", got)
	}
	if got := unsafe.Sizeof(inputStruct{}); got != 40 {
		t.Fatalf("keyboard INPUT must be 40 bytes, got %d", got)
	}
	if got := unsafe.Sizeof(mouseInputStruct{}); got != 40 {
		t.Fatalf("mouse INPUT must be 40 bytes, got %d", got)
	}
	if got := unsafe.Sizeof(msllHookStruct{}); got != 32 {
		t.Fatalf("MSLLHOOKSTRUCT must be 32 bytes, got %d", got)
	}
}

func TestClipboardPayloadEncoding(t *testing.T) {
	// CF_HDROP: 20바이트 DROPFILES 헤더 + 널 두 개로 끝나는 UTF-16 목록
	dropBuf := buildDropFilesBuffer([]string{`C:\tmp\clip1.mp4`})
	if len(dropBuf) < 24 || dropBuf[0] != 20 || dropBuf[16] != 1 {
		t.Fatalf("invalid CF_HDROP header: len=%d pFiles=%d fWide=%d", len(dropBuf), dropBuf[0], dropBuf[16])
	}
	if dropBuf[len(dropBuf)-1] != 0 || dropBuf[len(dropBuf)-2] != 0 || dropBuf[len(dropBuf)-3] != 0 || dropBuf[len(dropBuf)-4] != 0 {
		t.Fatalf("CF_HDROP missing UTF-16 double-null terminator")
	}

	// CF_DIB: 4바이트로 패딩한 bottom-up BGR 행
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255}) // 왼쪽 위 빨강
	img.Set(2, 1, color.NRGBA{B: 255, A: 255}) // 오른쪽 아래 파랑
	dib, err := encodeClipboardDIB(img)
	if err != nil {
		t.Fatalf("encodeClipboardDIB: %v", err)
	}
	const stride = 12 // 3픽셀 * 3바이트 = 9, 12로 패딩
	if len(dib) != 40+stride*2 {
		t.Fatalf("unexpected DIB size %d", len(dib))
	}
	pix := dib[40:]
	if pix[stride+2] != 255 || pix[stride+0] != 0 { // 저장된 둘째 행 = 이미지의 위쪽 행, R 자리에 빨강
		t.Fatalf("top-left pixel not red: %v", pix[stride:stride+3])
	}
	if pix[2*3+0] != 255 || pix[2*3+2] != 0 { // 저장된 첫째 행 = 이미지의 아래쪽 행, B 자리에 파랑
		t.Fatalf("bottom-right pixel not blue: %v", pix[6:9])
	}
}

func TestImagePasteWaitIsBounded(t *testing.T) {
	if d := imagePasteWait(0); d != imagePasteDelay {
		t.Fatalf("small image wait = %v", d)
	}
	if d := imagePasteWait(200 << 20); d != imagePasteMaxDelay {
		t.Fatalf("huge image wait must be capped, got %v", d)
	}
}

func TestAIChatWindowLifecycleAndVisualDump(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ts := time.Date(2026, 12, 17, 11, 20, 0, 0, time.Local)
	currentItems := []Attachment{
		{ID: 1, Kind: "image", CapturedAt: ts, Width: 520, Height: 340, ShapeCount: 2},
		{ID: 2, Kind: "image", CapturedAt: ts.Add(time.Second), Width: 400, Height: 260, ShapeCount: 1},
	}

	win := NewWindow(0, func() []Attachment {
		return currentItems
	})
	win.disableSave = true
	win.cfg = Config{} // 테스트에서 사용자가 저장한 대상이나 실제 채팅 창을 건드리지 않는다
	closeAllCalls, resetCalls, pinAllCalls, unpinAllCalls, captureCalls := 0, 0, 0, 0, 0
	capturesPinned := false
	win.SetCaptureActions(CaptureActions{
		Capture: func() { captureCalls++ },
		PinAll: func() int {
			pinAllCalls++
			capturesPinned = true
			return len(currentItems)
		},
		UnpinAll: func() int {
			unpinAllCalls++
			if !capturesPinned {
				return 0
			}
			capturesPinned = false
			return len(currentItems)
		},
		PinCounts: func() (int, int) {
			if capturesPinned {
				return len(currentItems), len(currentItems)
			}
			return 0, len(currentItems)
		},
		CloseAll:       func() { closeAllCalls++ },
		ResetNumbering: func() { resetCalls++ },
	})
	if err := win.EnsureCreated(); err != nil {
		t.Fatalf("EnsureCreated failed: %v", err)
	}
	defer win.Destroy()

	// 프롬프트에는 #1 - 1, #1 - 2, #2 - 1만 있다(단독 #1은 없다)
	want := "#1 - 1 : \r\n#1 - 2 : \r\n#2 - 1 : "
	if got := getText(win.editPrompt); got != want {
		t.Fatalf("unexpected initial prompt:\ngot:  %q\nwant: %q", got, want)
	}

	// 캡처 #1을 닫으면 #1 줄이 곧바로 사라진다
	currentItems = currentItems[1:]
	win.RefreshAttachments(true)
	if got := getText(win.editPrompt); got != "#2 - 1 : " {
		t.Fatalf("expected #1 removed after closing capture #1, got %q", got)
	}

	if got := win.targetLabel(); got != "Choose chat window" {
		t.Fatalf("label without target: %q", got)
	}

	// 빈 템플릿 줄만 있고 내보낼 이미지도 없으면 보내기를 거부한다.
	win.handleSend()
	if win.statusText != "Nothing to send" || win.statusKind != statusWarn {
		t.Fatalf("expected 'Nothing to send', got %q (%d)", win.statusText, win.statusKind)
	}
	// 메시지는 있지만 대상이 없으면 입력창에 오류를 보여 주고 아무것도 붙여넣지 않는다.
	setText(win.editPrompt, "#2 - 1 : 버튼 확인")
	win.handleSend()
	if win.statusText != errNoTarget.short || win.statusKind != statusError || win.sending {
		t.Fatalf("expected no-target error, got %q (%d) sending=%v", win.statusText, win.statusKind, win.sending)
	}

	// 캡션 버튼 Pin all은 열린 캡처 창과 AI Chat 창을 함께 고정한다.
	win.onButton(hitPinAll)
	if pinAllCalls != 1 || !win.IsPinned() || !win.allWindowsPinned() || win.statusText != "Pinned 2 windows on top" {
		t.Fatalf("Pin all: calls=%d pinned=%v allPinned=%v status=%q", pinAllCalls, win.IsPinned(), win.allWindowsPinned(), win.statusText)
	}
	if got := win.tooltipText(hitPinAll); got != "Unpin all windows (captures, clips & AI Chat)" {
		t.Fatalf("Unpin all tooltip: %q", got)
	}
	// 다시 누르면 캡처 창과 AI Chat 창 고정을 모두 푼다.
	win.onButton(hitPinAll)
	if unpinAllCalls != 1 || win.IsPinned() || win.allWindowsPinned() || win.statusText != "Unpinned 2 windows" {
		t.Fatalf("Unpin all: calls=%d pinned=%v allPinned=%v status=%q", unpinAllCalls, win.IsPinned(), win.allWindowsPinned(), win.statusText)
	}
	// 캡처만 고정되어 있고 AI Chat이 풀려 있으면 allWindowsPinned는 거짓이며, Pin all이 AI Chat까지 고정한다.
	capturesPinned = true
	if win.allWindowsPinned() {
		t.Fatal("allWindowsPinned must be false when AI Chat itself is unpinned")
	}
	win.onButton(hitPinAll)
	if pinAllCalls != 2 || !win.IsPinned() || !win.allWindowsPinned() {
		t.Fatalf("Pin all must pin AI Chat too when only captures were pinned: calls=%d pinned=%v all=%v", pinAllCalls, win.IsPinned(), win.allWindowsPinned())
	}
	// AI Chat 단독 고정을 풀면 전체 고정 상태도 해제된다.
	win.onButton(hitPin)
	if win.IsPinned() || win.allWindowsPinned() {
		t.Fatalf("unpinning AI Chat must clear allWindowsPinned: pinned=%v all=%v", win.IsPinned(), win.allWindowsPinned())
	}
	capturesPinned = false

	win.onButton(hitCapture)
	win.onButton(hitCloseAll)
	win.onButton(hitReset)
	if captureCalls != 1 || closeAllCalls != 1 || resetCalls != 1 {
		t.Fatalf("caption actions: capture=%d closeAll=%d reset=%d", captureCalls, closeAllCalls, resetCalls)
	}
	// 영상 클립만 열려 있어도 Pin all은 클립 카드와 AI Chat을 함께 고정한다.
	currentItems = []Attachment{{ID: 3, Kind: "video", CapturedAt: ts, Width: 640, Height: 360}}
	win.RefreshAttachments(true)
	if got := win.tooltipText(hitPinAll); got != "Pin all windows on top (captures, clips & AI Chat)" {
		t.Fatalf("Pin all tooltip with only a clip: %q", got)
	}
	win.onButton(hitPinAll)
	if pinAllCalls != 3 || !win.IsPinned() {
		t.Fatalf("Pin all must pin video clips and AI Chat (calls=%d pinned=%v)", pinAllCalls, win.IsPinned())
	}
	// 열린 캡처가 없어도 Pin all은 AI Chat 자신의 고정/해제를 토글한다.
	win.SetPinned(false)
	capturesPinned = false
	currentItems = nil
	win.RefreshAttachments(true)
	win.onButton(hitPinAll)
	if !win.IsPinned() || !win.allWindowsPinned() || win.statusText != "Pinned 1 window on top" {
		t.Fatalf("Pin all with 0 captures must pin AI Chat: pinned=%v all=%v status=%q", win.IsPinned(), win.allWindowsPinned(), win.statusText)
	}
	win.onButton(hitPinAll)
	if win.IsPinned() || win.allWindowsPinned() || win.statusText != "Unpinned 1 window" {
		t.Fatalf("Unpin all with 0 captures must unpin AI Chat: pinned=%v all=%v status=%q", win.IsPinned(), win.allWindowsPinned(), win.statusText)
	}
	win.onButton(hitCloseAll) // 캡처가 없으면 비활성
	win.onButton(hitCapture)  // 캡처는 열린 창이 없어도 시작할 수 있다
	if closeAllCalls != 1 || captureCalls != 2 {
		t.Fatalf("Close all must do nothing without captures (closeAll=%d capture=%d)", closeAllCalls, captureCalls)
	}

	// 저장된 대상의 앱이 실행 중이 아니면 "not open"을 보여 준다.
	win.cfg.Target = TargetConfig{Provider: ProviderCodexApp, Title: "Codex"}
	win.targetHWND = 0
	if got := win.targetLabel(); got != "Codex · not open" {
		t.Fatalf("label for closed app: %q", got)
	}

	// 화면 덤프용으로 캡처를 되돌린다
	currentItems = []Attachment{
		{ID: 1, Kind: "image", CapturedAt: ts, Width: 520, Height: 340, ShapeCount: 2},
		{ID: 2, Kind: "image", CapturedAt: ts.Add(time.Second), Width: 400, Height: 260, ShapeCount: 1},
		{ID: 3, Kind: "video", CapturedAt: ts.Add(2 * time.Second), Width: 640, Height: 360, Duration: 8200 * time.Millisecond},
	}
	setText(win.editPrompt, "")
	win.RefreshAttachments(true)

	outDir := os.Getenv("CAPTUREAGENT_DUMP_DIR")
	if outDir == "" {
		return
	}
	_ = os.MkdirAll(outDir, 0o755)
	procShowWindow.Call(win.hwnd, 4) // SW_SHOWNOACTIVATE: 아래의 가짜 대상이 다시 해석되지 않게 한다
	procUpdateWindow.Call(win.hwnd)
	time.Sleep(300 * time.Millisecond) // DWM이 첫 프레임을 합성할 시간을 준다. 그 전에는 PrintWindow가 흰 화면을 돌려준다

	redraw := func(name string) {
		procInvalidateRect.Call(win.hwnd, 0, 0)
		procUpdateWindow.Call(win.hwnd)
		dumpHWNDToPNG(t, win.hwnd, filepath.Join(outDir, name))
	}

	win.cfg.Target = TargetConfig{}
	win.targetHWND, win.targetTitle = 0, ""
	win.setStatus(statusInfo, "", "")
	redraw("aichat_no_target.png")

	win.cfg.Target = TargetConfig{Provider: ProviderClaudeApp, Title: "캐릭터성격변경 — Claude"}
	win.targetHWND, win.targetTitle = win.hwnd, "캐릭터성격변경 — Claude"
	win.hoverHit = hitReset
	redraw("aichat_claude_target.png")

	win.hoverHit = hitPinAll
	redraw("aichat_hover_pin_all.png")

	win.hoverHit = hitNone
	win.SetPinned(true)
	win.setStatusFromError(errFocusLost)
	setText(win.editPrompt, "#1 - 1 : 버튼 패딩 수정\r\n  모바일에서만\r\n#1 - 2 : 헤더 정렬 맞추기\r\n#2 - 1 : 색상 대비 개선\r\n#3 (video 8.2s) : 호버 깜빡임 확인\r\n\r\n전체 여백도 봐 주세요\r\n추가 줄 1\r\n추가 줄 2\r\n추가 줄 3")
	win.updatePromptScrollBar()
	redraw("aichat_error_pinned_scrolled.png")

	win.sentFlash = true
	win.setStatus(statusOK, "Sent to Claude · 3 attached", "")
	redraw("aichat_sent.png")

	// 전체 고정(캡처 + AI Chat 모두 고정) 상태: Pin all과 Pin 둘 다 파란색으로 표시된다.
	capturesPinned = true
	win.SetPinned(true)
	win.sentFlash = false
	win.setStatus(statusInfo, "Pinned 4 windows on top", "")
	redraw("aichat_all_pinned.png")
}

func dumpHWNDToPNG(t *testing.T, hwnd uintptr, outPath string) {
	t.Helper()
	var rc win32.Rect
	modUser32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := rc.Width(), rc.Height()
	if w <= 0 || h <= 0 {
		t.Fatalf("invalid window rect: %+v", rc)
	}

	screenDC, _, _ := modUser32.NewProc("GetDC").Call(0)
	defer modUser32.NewProc("ReleaseDC").Call(0, screenDC)
	memDC, _, _ := modGdi32.NewProc("CreateCompatibleDC").Call(screenDC)
	defer modGdi32.NewProc("DeleteDC").Call(memDC)

	bmi := bitmapInfoHeader{
		biSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:    w,
		biHeight:   -h,
		biPlanes:   1,
		biBitCount: 32,
	}
	var bits unsafe.Pointer
	hbm, _, _ := modGdi32.NewProc("CreateDIBSection").Call(memDC, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		t.Fatalf("CreateDIBSection failed")
	}
	defer modGdi32.NewProc("DeleteObject").Call(hbm)
	old, _, _ := modGdi32.NewProc("SelectObject").Call(memDC, hbm)
	defer modGdi32.NewProc("SelectObject").Call(memDC, old)

	modUser32.NewProc("PrintWindow").Call(hwnd, memDC, 2)
	modGdi32.NewProc("GdiFlush").Call()

	raw := unsafe.Slice((*byte)(bits), int(w)*int(h)*4)
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for y := 0; y < int(h); y++ {
		for x := 0; x < int(w); x++ {
			si := (y*int(w) + x) * 4
			di := img.PixOffset(x, y)
			img.Pix[di+0] = raw[si+2]
			img.Pix[di+1] = raw[si+1]
			img.Pix[di+2] = raw[si+0]
			img.Pix[di+3] = 255
		}
	}
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
}

// 캡션 버튼은 모두 클라이언트 영역으로 판정되어야 눌린다. 버튼 묶음 왼쪽의 빈 캡션만 제목줄(창 이동)이다.
// onButton을 직접 부르는 테스트는 이 적중 판정을 거치지 않으므로 실제 창에 WM_NCHITTEST를 보내 확인한다.
func TestCaptionButtonsAreClickable(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	win := NewWindow(0, func() []Attachment { return nil })
	win.disableSave = true
	win.cfg = Config{}
	if err := win.EnsureCreated(); err != nil {
		t.Fatalf("EnsureCreated: %v", err)
	}
	defer win.Destroy()

	var rc win32.Rect
	procGetClientRect.Call(win.hwnd, uintptr(unsafe.Pointer(&rc)))
	lay := computeComposerLayout(rc.Width(), rc.Height(), win.dpi)
	hit := func(x, y int32) uintptr {
		pt := point{x: x, y: y}
		procClientToScreen.Call(win.hwnd, uintptr(unsafe.Pointer(&pt)))
		lp := uintptr(uint32(uint16(int16(pt.x))) | uint32(uint16(int16(pt.y)))<<16)
		ret, _, _ := procSendMessageW.Call(win.hwnd, wmNcHitTest, 0, lp)
		return ret
	}
	buttons := []struct {
		name string
		r    win32.Rect
	}{
		{"Capture", lay.btnCapture}, {"Pin all", lay.btnPinAll}, {"Close all", lay.btnCloseAll},
		{"Reset", lay.btnReset}, {"Pin", lay.btnPin}, {"Close", lay.btnClose},
	}
	for _, b := range buttons {
		if got := hit((b.r.Left+b.r.Right)/2, (b.r.Top+b.r.Bottom)/2); got != htClient {
			t.Fatalf("%s button center hit-tests as %d, want HTCLIENT", b.name, got)
		}
	}
	if got := hit(lay.btnCapture.Left-win32.ScaleDPI(20, win.dpi), lay.capH/2); got != htCaption {
		t.Fatalf("empty caption left of the buttons hit-tests as %d, want HTCAPTION", got)
	}
}

// 입력란 상태는 지정 안 됨(빨강), 위치만(주황), 칸 정보까지(초록) 세 가지이고 색이 서로 다르다.
func TestInputPointStateAndColors(t *testing.T) {
	if got := inputPointState(InputPoint{}, false); got != inputBoxUnset {
		t.Fatalf("unset = %d", got)
	}
	if got := inputPointState(InputPoint{XRatio: 0.5, YFromBottom: 60}, true); got != inputBoxSpotOnly {
		t.Fatalf("spot only = %d", got)
	}
	if got := inputPointState(InputPoint{XRatio: 0.5, YFromBottom: 60, ControlType: 50004, ClassName: "x"}, true); got != inputBoxSet {
		t.Fatalf("tracked = %d", got)
	}
	seen := map[rgba]int{}
	for _, st := range []int{inputBoxSet, inputBoxSpotOnly, inputBoxUnset} {
		c := inputBoxColor(st)
		if prev, ok := seen[c]; ok {
			t.Fatalf("states %d and %d share a color", prev, st)
		}
		seen[c] = st
	}
}

// 앱별 입력란 메뉴 항목의 ID 범위는 서로, 그리고 창 목록 항목과 겹치지 않는다.
func TestMenuIDRangesDoNotOverlap(t *testing.T) {
	n := len(Providers)
	if menuIDPickBase+n > menuIDForgetBase {
		t.Fatalf("pick IDs %d..%d overlap forget IDs from %d", menuIDPickBase, menuIDPickBase+n-1, menuIDForgetBase)
	}
	if menuIDForgetBase+n > menuIDWindowBase {
		t.Fatalf("forget IDs %d..%d overlap window IDs from %d", menuIDForgetBase, menuIDForgetBase+n-1, menuIDWindowBase)
	}
}
