package aichat

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Attachment는 AI Chat에 첨부할 수 있도록 열려 있는 스크린샷이나 녹화 영상 클립 하나를 설명한다.
type Attachment struct {
	ID         int
	Kind       string // "image" 또는 "video"
	CapturedAt time.Time
	Width      int32
	Height     int32
	ShapeCount int
	Duration   time.Duration
	FilePath   string // 이미 디스크에 저장된 영상 클립일 때만 채운다
	ExportPNG  func() ([]byte, error)
}

func sortAttachments(items []Attachment) []Attachment {
	out := make([]Attachment, len(items))
	copy(out, items)
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].CapturedAt.Before(out[j].CapturedAt)
	})
	return out
}

type templateEntry struct {
	key       string // " : "를 뺀 표준 키. 예: "#1 - 1", "#2", "#3 (video 6.4s)"
	captureID int
	isVideo   bool
}

func buildTemplateEntries(items []Attachment) []templateEntry {
	sorted := sortAttachments(items)
	var entries []templateEntry
	for _, it := range sorted {
		if it.Kind == "video" {
			entries = append(entries, templateEntry{
				key:       fmt.Sprintf("#%d (video %.1fs)", it.ID, it.Duration.Seconds()),
				captureID: it.ID,
				isVideo:   true,
			})
			continue
		}
		// 번호 표시가 있는 이미지는 표시마다 "#N - K" 항목을 하나씩 갖고 "#N" 단독 항목은 갖지 않는다.
		if it.ShapeCount > 0 {
			for k := 1; k <= it.ShapeCount; k++ {
				entries = append(entries, templateEntry{
					key:       fmt.Sprintf("#%d - %d", it.ID, k),
					captureID: it.ID,
				})
			}
		} else {
			entries = append(entries, templateEntry{
				key:       fmt.Sprintf("#%d", it.ID),
				captureID: it.ID,
			})
		}
	}
	return entries
}

// parseTemplateLine은 "#N : 메모", "#N - K : 메모", "#N (video X.Xs) : 메모" 형태의 줄을 해석한다.
// (표준 키, 캡처 ID, 영상 여부, 메모, 템플릿 줄 여부)를 돌려준다.
func parseTemplateLine(line string) (string, int, bool, string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "#") {
		return "", 0, false, "", false
	}
	colonIdx := strings.Index(trimmed, ":")
	if colonIdx < 0 {
		return "", 0, false, "", false
	}
	left := strings.TrimSpace(trimmed[:colonIdx])
	note := strings.TrimSpace(trimmed[colonIdx+1:])

	rest := strings.TrimPrefix(left, "#")
	digEnd := 0
	for digEnd < len(rest) && rest[digEnd] >= '0' && rest[digEnd] <= '9' {
		digEnd++
	}
	if digEnd == 0 {
		return "", 0, false, "", false
	}
	capID, err := strconv.Atoi(rest[:digEnd])
	if err != nil || capID <= 0 {
		return "", 0, false, "", false
	}
	tail := strings.TrimSpace(rest[digEnd:])
	if tail == "" {
		return fmt.Sprintf("#%d", capID), capID, false, note, true
	}
	if strings.HasPrefix(tail, "-") {
		objStr := strings.TrimSpace(strings.TrimPrefix(tail, "-"))
		objNum, err := strconv.Atoi(objStr)
		if err != nil || objNum <= 0 {
			return "", 0, false, "", false
		}
		return fmt.Sprintf("#%d - %d", capID, objNum), capID, false, note, true
	}
	if strings.HasPrefix(tail, "(video") && strings.HasSuffix(tail, ")") {
		return fmt.Sprintf("#%d %s", capID, tail), capID, true, note, true
	}
	return "", 0, false, "", false
}

// promptBlock은 템플릿 줄 하나와 그 바로 아래에 사용자가 이어 쓴 메모 줄이다.
type promptBlock struct {
	note string
	cont []string
}

func (b promptBlock) isEmpty() bool {
	return b.note == "" && len(b.cont) == 0
}

// absorb는 사라질 템플릿 줄의 메모를 b 뒤에 붙인다. b가 비어 있으면 그 메모를 그대로 넘겨받는다.
func (b *promptBlock) absorb(src promptBlock) {
	if src.isEmpty() {
		return
	}
	if b.isEmpty() {
		b.note = src.note
		b.cont = append([]string(nil), src.cont...)
		return
	}
	if src.note != "" {
		b.cont = append(b.cont, src.note)
	}
	b.cont = append(b.cont, src.cont...)
}

// templateBlock은 편집기에 있던 템플릿 줄 하나를 원래 순서대로 기억한다.
type templateBlock struct {
	key       string
	captureID int
	isVideo   bool
	block     promptBlock
}

// parsedPrompt는 편집기 글을 첫 템플릿 줄 위의 자유 글(header), 템플릿 줄 목록,
// 빈 줄로 떨어진 아래쪽 자유 글(trailer)로 나눈 결과다.
type parsedPrompt struct {
	header      []string
	blocks      []templateBlock
	trailer     []string
	hasTemplate bool
}

func parsePrompt(existing string) parsedPrompt {
	var pp parsedPrompt
	const (
		modeHeader = iota
		modeBlock
		modeTrailer
	)
	mode := modeHeader
	cur := -1
	for _, line := range splitLines(existing) {
		if key, capID, isVid, note, ok := parseTemplateLine(line); ok {
			pp.hasTemplate = true
			pp.blocks = append(pp.blocks, templateBlock{key: key, captureID: capID, isVideo: isVid, block: promptBlock{note: note}})
			cur = len(pp.blocks) - 1
			mode = modeBlock
			continue
		}
		blank := strings.TrimSpace(line) == ""
		switch mode {
		case modeHeader:
			pp.header = append(pp.header, strings.TrimRight(line, " \t"))
		case modeBlock:
			if blank {
				mode = modeTrailer
				continue
			}
			pp.blocks[cur].block.cont = append(pp.blocks[cur].block.cont, strings.TrimRight(line, " \t"))
		case modeTrailer:
			pp.trailer = append(pp.trailer, strings.TrimRight(line, " \t"))
		}
	}
	pp.header = trimBlankLines(pp.header)
	pp.trailer = trimBlankLines(pp.trailer)
	return pp
}

// SyncPromptTemplate은 편집기 글을 지금 열린 캡처에 맞춘다.
//   - 닫힌 캡처의 템플릿 줄은 그 아래 메모 줄과 함께 지운다.
//   - 표시가 생긴 이미지는 "#N : " 줄 대신 "#N - K : " 줄만 갖는다.
//   - 아직 열린 캡처의 메모는 잃지 않는다. 표시를 그리거나 지우거나 되돌려 키가 바뀌면
//     ("#N" ↔ "#N - K", 영상 길이 변경) 사라지는 줄의 메모를 같은 캡처의 첫 줄로 옮긴다.
//   - 첫 템플릿 줄 위의 자유 글은 맨 위에, 빈 줄로 떨어진 자유 글은 템플릿 줄 아래에 남긴다.
func SyncPromptTemplate(existing string, items []Attachment) string {
	pp := parsePrompt(existing)
	entries := buildTemplateEntries(items)

	blocks := make([]promptBlock, len(entries))
	keyIndex := make(map[string]int, len(entries))
	firstOfCapture := make(map[int]int)
	for i, e := range entries {
		keyIndex[e.key] = i
		if _, ok := firstOfCapture[e.captureID]; !ok {
			firstOfCapture[e.captureID] = i
		}
	}
	used := make(map[string]bool)
	for _, tb := range pp.blocks {
		if i, ok := keyIndex[tb.key]; ok && !used[tb.key] {
			used[tb.key] = true
			blocks[i].absorb(tb.block)
			continue
		}
		// 키가 사라졌지만 캡처가 아직 열려 있으면 메모를 그 캡처의 첫 줄로 옮긴다.
		if i, ok := firstOfCapture[tb.captureID]; ok {
			blocks[i].absorb(tb.block)
		}
	}

	var out []string
	out = append(out, pp.header...)
	for i, e := range entries {
		b := blocks[i]
		if b.note != "" {
			out = append(out, e.key+" : "+b.note)
		} else {
			out = append(out, e.key+" : ")
		}
		out = append(out, b.cont...)
	}
	if len(pp.trailer) > 0 {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, pp.trailer...)
	}
	return strings.Join(out, "\r\n")
}

// FirstUnfilledCaretPos는 아직 메모가 없는 첫 템플릿 줄(예: "#1 - 1 : |")에서 " : " 바로 뒤의
// UTF-16 코드 유닛 오프셋을 돌려준다. Win32 EM_SETSEL 오프셋과 같은 기준이다.
// 템플릿 줄 아래에 메모 줄이 이어지면 채운 것으로 본다. 모든 줄에 내용이 있으면 문자열 전체의
// UTF-16 길이를 돌려준다.
func FirstUnfilledCaretPos(text string) int {
	if text == "" {
		return 0
	}
	// 줄마다 UTF-16 시작 오프셋을 원문에서 기록해 CRLF, LF, 단독 CR이 모두 올바르게 계산되게 한다.
	var lines []string
	var starts []int
	offset := 0
	i := 0
	for {
		lineStart := i
		for i < len(text) && text[i] != '\r' && text[i] != '\n' {
			i++
		}
		lines = append(lines, text[lineStart:i])
		starts = append(starts, offset)
		offset += utf16Len(text[lineStart:i])
		if i >= len(text) {
			break
		}
		if text[i] == '\r' {
			offset++
			i++
		}
		if i < len(text) && text[i] == '\n' {
			offset++
			i++
		}
		if i >= len(text) {
			lines = append(lines, "")
			starts = append(starts, offset)
			break
		}
	}
	for n, line := range lines {
		if _, _, _, note, ok := parseTemplateLine(line); ok && note == "" && !hasContinuation(lines, n) {
			return starts[n] + utf16Len(line)
		}
	}
	return utf16Len(text)
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}
