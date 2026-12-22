package macapp

import "fmt"

// 메뉴 명령 번호다. Windows 트레이 메뉴(internal/tray)와 같은 번호를 쓴다.
const (
	CmdCapture     = 1001
	CmdCloseAll    = 1002
	CmdAutoStart   = 1003
	CmdResetNumber = 1004
	CmdRecordVideo = 1005
	CmdOpenFolder  = 1007
	CmdOpenConfig  = 1008
	CmdExit        = 1099
)

// HotkeyLabel은 메뉴 문구에 쓰는 전역 단축키 표시다.
const HotkeyLabel = "⌘⇧A"

// MenuState는 메뉴를 열 때마다 앱에서 받아 오는 상태다.
type MenuState struct {
	OpenCount        int
	NextNumber       int
	Recording        bool // 영상을 녹화하는 중인지
	HotkeyRegistered bool
	LoginItem        LoginItemState
}

// MenuItem은 메뉴 막대 메뉴의 항목 하나다.
type MenuItem struct {
	Title   string
	Cmd     int // 0이면 누를 수 없는 항목
	Enabled bool
	Checked bool // 앞에 체크 표시가 있는지
	// Separator가 true면 구분선이고 다른 필드는 쓰지 않는다.
	Separator bool
	// KeyEquivalent는 메뉴 오른쪽에 보일 단축키 글자(예: "a", "q")다. 없으면 ""다.
	KeyEquivalent string
	// Shift는 KeyEquivalent에 Shift도 붙는지다. Command는 늘 붙는다.
	Shift bool
}

// MenuItems는 상태 s에 맞는 메뉴 항목을 위에서 아래 순서로 돌려준다.
func MenuItems(s MenuState) []MenuItem {
	sep := MenuItem{Separator: true}

	closeAll := MenuItem{Title: "Close All Captures", Cmd: CmdCloseAll}
	if s.OpenCount > 0 {
		closeAll.Title = fmt.Sprintf("Close All Captures (%d)", s.OpenCount)
		closeAll.Enabled = true
	}

	// 번호 초기화는 모든 캡처 창을 닫고 번호를 #1부터 다시 매기므로, 창이 열려 있거나 다음 번호가
	// #1을 넘었을 때만 쓸 수 있다.
	reset := MenuItem{Title: "Reset Numbering (Next: #1)", Cmd: CmdResetNumber}
	if s.OpenCount > 0 || s.NextNumber > 1 {
		reset.Title = "Reset Numbering (Close All, Next #1)"
		reset.Enabled = true
	}

	record := MenuItem{Title: "Record Region Video (15s)", Cmd: CmdRecordVideo, Enabled: true}
	if s.Recording {
		record.Title = "Stop Video Recording"
	}

	return []MenuItem{
		{Title: statusLine(s)},
		sep,
		{Title: "Capture Region", Cmd: CmdCapture, Enabled: true, KeyEquivalent: "a", Shift: true},
		record,
		{Title: "Open Captures Folder", Cmd: CmdOpenFolder, Enabled: true},
		{Title: "Open Settings File", Cmd: CmdOpenConfig, Enabled: true},
		sep,
		closeAll,
		reset,
		sep,
		autoStartItem(s.LoginItem),
		sep,
		{Title: "Quit CaptureAgent", Cmd: CmdExit, Enabled: true, KeyEquivalent: "q"},
	}
}

// autoStartItem은 로그인할 때 자동 시작 항목이다. 켜져 있으면 체크가 보이고, 앱 번들이 아니면 누를 수 없다.
// 시스템 설정에서 허용해야 하는 상태면 체크 없이 문구로 알리며, 누르면 시스템 설정을 연다.
func autoStartItem(state LoginItemState) MenuItem {
	it := MenuItem{
		Title:   "Open at Login",
		Cmd:     CmdAutoStart,
		Enabled: state != LoginItemUnavailable,
		Checked: state == LoginItemOn,
	}
	if state == LoginItemNeedsApproval {
		it.Title = "Open at Login (Allow in System Settings…)"
	}
	return it
}

// statusLine은 메뉴 맨 위의 비활성 상태 줄이다.
func statusLine(s MenuState) string {
	switch {
	case !s.HotkeyRegistered:
		return "CaptureAgent — Hotkey unavailable"
	case s.OpenCount == 1:
		return "CaptureAgent — 1 capture open"
	case s.OpenCount > 1:
		return fmt.Sprintf("CaptureAgent — %d captures open", s.OpenCount)
	}
	return "CaptureAgent — Ready (" + HotkeyLabel + ")"
}
