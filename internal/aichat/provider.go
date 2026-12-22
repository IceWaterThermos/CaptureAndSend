package aichat

import (
	"fmt"
	"strings"
)

// Provider는 CaptureAgent가 캡처를 붙여넣을 수 있는 데스크톱 AI 채팅 앱을 가리킨다.
type Provider string

const (
	ProviderAntigravityApp Provider = "antigravity_app"
	ProviderClaudeApp      Provider = "claude_app"
	ProviderCodexApp       Provider = "codex_app"
)

// ProviderSpec은 지원하는 데스크톱 채팅 앱 하나를 설명한다.
type ProviderSpec struct {
	Provider    Provider
	DisplayName string
}

// Providers는 지원하는 데스크톱 채팅 앱을 대상 메뉴 순서대로 담는다.
var Providers = []ProviderSpec{
	{Provider: ProviderAntigravityApp, DisplayName: "Antigravity"},
	{Provider: ProviderClaudeApp, DisplayName: "Claude"},
	{Provider: ProviderCodexApp, DisplayName: "Codex"},
}

// ProviderDisplayName은 입력창에 보여 줄 짧은 앱 이름을 돌려준다. 알 수 없는 값이면 ""를 돌려준다.
func ProviderDisplayName(p Provider) string {
	for _, spec := range Providers {
		if spec.Provider == p {
			return spec.DisplayName
		}
	}
	return ""
}

// normalizeProvider는 이전 빌드가 저장한 provider 값(없어진 CLI 모드 "agy", "claude", "codex"
// 포함)을 데스크톱 앱 provider로 바꾼다.
func normalizeProvider(raw string) (Provider, bool) {
	switch Provider(strings.TrimSpace(raw)) {
	case ProviderAntigravityApp, "agy":
		return ProviderAntigravityApp, true
	case ProviderClaudeApp, "claude":
		return ProviderClaudeApp, true
	case ProviderCodexApp, "codex":
		return ProviderCodexApp, true
	}
	return "", false
}

func exeBaseName(fullExePath string) string {
	p := strings.TrimSpace(fullExePath)
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		p = p[i+1:]
	}
	return p
}

// exeDisplayName은 "C:\...\WindowsTerminal.exe"를 "WindowsTerminal"로 바꾼다.
func exeDisplayName(fullExePath string) string {
	base := exeBaseName(fullExePath)
	if strings.HasSuffix(strings.ToLower(base), ".exe") {
		base = base[:len(base)-4]
	}
	return base
}

func isTerminalProcess(baseName string) bool {
	switch baseName {
	case "windowsterminal.exe", "cmd.exe", "powershell.exe", "pwsh.exe", "conhost.exe", "mintty.exe", "wezterm-gui.exe", "alacritty.exe":
		return true
	default:
		return false
	}
}

// ProviderForExe는 프로세스 이미지 경로가 지원하는 데스크톱 채팅 앱 중 무엇인지 판별한다.
// 붙여넣기가 Enter 키 입력으로 끝나므로 창 제목은 일부러 보지 않는다. 제목이 "Claude"인 브라우저
// 탭이나 편집기를 Claude 앱으로 잘못 판별하면 안 되기 때문이다.
func ProviderForExe(fullExePath string) (Provider, bool) {
	lowerPath := strings.ToLower(strings.TrimSpace(fullExePath))
	base := strings.ToLower(exeBaseName(lowerPath))
	if base == "" || isTerminalProcess(base) {
		return "", false
	}
	// 경로는 앱 설치 폴더 이름까지만 본다. 사용자 프로젝트 폴더 이름(예: C:\project\antigravity\node.exe)에
	// 앱 이름이 들어 있어도 채팅 앱으로 판별하지 않기 위해서다.
	switch {
	case base == "antigravity.exe":
		return ProviderAntigravityApp, true
	case base == "claude.exe" || base == "claude-desktop.exe" ||
		strings.Contains(lowerPath, `\anthropicclaude\`) || strings.Contains(lowerPath, `\windowsapps\claude_`):
		return ProviderClaudeApp, true
	// Codex 데스크톱 앱은 OpenAI.Codex 패키지로 설치되고 주 창은 app\ChatGPT.exe가 띄운다.
	case base == "codex.exe" || base == "codex-desktop.exe" || strings.Contains(lowerPath, `\windowsapps\openai.codex_`):
		return ProviderCodexApp, true
	}
	return "", false
}

// displayWindowTitle은 끝의 " — 앱이름" / " - 앱이름" 접미사를 떼어 낸다. 입력창에 앱 이름이
// 되풀이되지 않고 대화 이름만 보이게 하기 위해서다.
func displayWindowTitle(appName, title string) string {
	t := strings.TrimSpace(title)
	if appName == "" {
		return t
	}
	lt := strings.ToLower(t)
	la := strings.ToLower(appName)
	for _, sep := range []string{" — ", " – ", " - "} {
		suffix := sep + la
		if strings.HasSuffix(lt, suffix) && len(t) > len(suffix) {
			return strings.TrimSpace(t[:len(t)-len(suffix)])
		}
	}
	return t
}

// BuildPasteMessage는 첨부 뒤에 붙여넣을 본문을 만든다. images와 videos는 붙여넣는 순서 그대로
// 넘겨야 범례가 몇 번째 이미지가 캡처 #N인지 AI에게 정확히 알려 준다. 메모가 없는 템플릿 줄
// (예: "#2 : ")은 버리고, 메모와 이어 쓴 줄과 자유 텍스트는 남긴다.
func BuildPasteMessage(prompt string, images, videos []Attachment) string {
	var out []string
	if legend := attachmentLegend(images, videos); legend != "" {
		out = append(out, legend)
	}
	if hasNumberedMarks(images) {
		out = append(out, "Note: '#N - K' is mark K drawn on capture #N.")
	}
	body := stripEmptyTemplateLines(prompt)
	if body != "" {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, body)
	}
	return strings.Join(out, "\r\n")
}

func attachmentLegend(images, videos []Attachment) string {
	if len(images) == 0 && len(videos) == 0 {
		return ""
	}
	parts := make([]string, 0, len(images)+len(videos))
	for i, it := range images {
		switch {
		case it.ShapeCount == 1:
			parts = append(parts, fmt.Sprintf("image %d = #%d (mark 1)", i+1, it.ID))
		case it.ShapeCount > 1:
			parts = append(parts, fmt.Sprintf("image %d = #%d (marks 1-%d)", i+1, it.ID, it.ShapeCount))
		default:
			parts = append(parts, fmt.Sprintf("image %d = #%d", i+1, it.ID))
		}
	}
	for i, it := range videos {
		parts = append(parts, fmt.Sprintf("video %d = #%d (%.1fs)", i+1, it.ID, it.Duration.Seconds()))
	}
	return "[Attachment order] " + strings.Join(parts, ", ")
}

func hasNumberedMarks(images []Attachment) bool {
	for _, it := range images {
		if it.ShapeCount > 0 {
			return true
		}
	}
	return false
}

// stripEmptyTemplateLines는 메모도 이어 쓴 줄도 없는 "#N : " 줄을 지우고, 앞뒤 빈 줄을 잘라 낸다.
func stripEmptyTemplateLines(prompt string) string {
	lines := splitLines(prompt)
	kept := make([]string, 0, len(lines))
	for i, line := range lines {
		if _, _, _, note, ok := parseTemplateLine(line); ok && note == "" && !hasContinuation(lines, i) {
			continue
		}
		kept = append(kept, strings.TrimRight(line, " \t"))
	}
	return strings.Join(trimBlankLines(kept), "\r\n")
}

func splitLines(s string) []string {
	return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}

// hasContinuation은 인덱스 i의 템플릿 줄 다음 줄에 이어 쓴 메모가 있는지 알려 준다.
// 이어 쓴 메모는 빈 줄이 아니면서 그 자체가 템플릿 줄도 아닌 줄이다.
func hasContinuation(lines []string, i int) bool {
	if i+1 >= len(lines) {
		return false
	}
	next := lines[i+1]
	if strings.TrimSpace(next) == "" {
		return false
	}
	_, _, _, _, isTemplate := parseTemplateLine(next)
	return !isTemplate
}

func trimBlankLines(lines []string) []string {
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}
