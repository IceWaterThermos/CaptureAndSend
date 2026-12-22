package macapp

import (
	"reflect"
	"testing"
)

func TestStatusLine(t *testing.T) {
	cases := []struct {
		name string
		st   MenuState
		want string
	}{
		{"hotkey unavailable", MenuState{OpenCount: 3}, "CaptureAgent — Hotkey unavailable"},
		{"ready", MenuState{HotkeyRegistered: true}, "CaptureAgent — Ready (⌘⇧A)"},
		{"one open", MenuState{OpenCount: 1, HotkeyRegistered: true}, "CaptureAgent — 1 capture open"},
		{"many open", MenuState{OpenCount: 12, HotkeyRegistered: true}, "CaptureAgent — 12 captures open"},
	}
	for _, tc := range cases {
		if got := statusLine(tc.st); got != tc.want {
			t.Errorf("%s: statusLine = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMenuItemsIdle(t *testing.T) {
	got := MenuItems(MenuState{NextNumber: 1, HotkeyRegistered: true, LoginItem: LoginItemOff})
	sep := MenuItem{Separator: true}
	want := []MenuItem{
		{Title: "CaptureAgent — Ready (⌘⇧A)"},
		sep,
		{Title: "Capture Region", Cmd: CmdCapture, Enabled: true, KeyEquivalent: "a", Shift: true},
		{Title: "Record Region Video (15s)", Cmd: CmdRecordVideo, Enabled: true},
		{Title: "Open Captures Folder", Cmd: CmdOpenFolder, Enabled: true},
		{Title: "Open Settings File", Cmd: CmdOpenConfig, Enabled: true},
		sep,
		{Title: "Close All Captures", Cmd: CmdCloseAll},
		{Title: "Reset Numbering (Next: #1)", Cmd: CmdResetNumber},
		sep,
		{Title: "Open at Login", Cmd: CmdAutoStart, Enabled: true},
		sep,
		{Title: "Quit CaptureAgent", Cmd: CmdExit, Enabled: true, KeyEquivalent: "q"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MenuItems idle:\n got  %+v\n want %+v", got, want)
	}
}

func findItem(t *testing.T, items []MenuItem, cmd int) MenuItem {
	t.Helper()
	for _, it := range items {
		if it.Cmd == cmd && !it.Separator {
			return it
		}
	}
	t.Fatalf("command %d not found", cmd)
	return MenuItem{}
}

func TestMenuItemsWithOpenCaptures(t *testing.T) {
	items := MenuItems(MenuState{OpenCount: 2, NextNumber: 3, HotkeyRegistered: true})
	if items[0].Title != "CaptureAgent — 2 captures open" || items[0].Enabled || items[0].Cmd != 0 {
		t.Errorf("status line = %+v", items[0])
	}
	closeAll := findItem(t, items, CmdCloseAll)
	if closeAll.Title != "Close All Captures (2)" || !closeAll.Enabled {
		t.Errorf("close all = %+v", closeAll)
	}
	reset := findItem(t, items, CmdResetNumber)
	if reset.Title != "Reset Numbering (Close All, Next #1)" || !reset.Enabled {
		t.Errorf("reset = %+v", reset)
	}
}

func TestMenuItemsResetAfterNumbersUsed(t *testing.T) {
	// 창을 모두 닫았어도 다음 번호가 #1을 넘었으면 번호를 초기화할 수 있다.
	items := MenuItems(MenuState{OpenCount: 0, NextNumber: 4, HotkeyRegistered: true})
	closeAll := findItem(t, items, CmdCloseAll)
	if closeAll.Title != "Close All Captures" || closeAll.Enabled {
		t.Errorf("close all = %+v", closeAll)
	}
	reset := findItem(t, items, CmdResetNumber)
	if reset.Title != "Reset Numbering (Close All, Next #1)" || !reset.Enabled {
		t.Errorf("reset = %+v", reset)
	}
}

// 녹화하는 동안 녹화 항목은 같은 자리에서 녹화를 멈추는 항목이 된다.
func TestMenuItemsWhileRecording(t *testing.T) {
	idle := MenuItems(MenuState{NextNumber: 2, HotkeyRegistered: true})
	recording := MenuItems(MenuState{NextNumber: 2, HotkeyRegistered: true, Recording: true})
	if len(idle) != len(recording) {
		t.Fatalf("menu has %d items while recording, want %d", len(recording), len(idle))
	}
	for i := range idle {
		want := idle[i]
		if want.Cmd == CmdRecordVideo {
			want.Title = "Stop Video Recording"
		}
		if recording[i] != want {
			t.Errorf("item %d while recording = %+v, want %+v", i, recording[i], want)
		}
	}
}

func TestMenuItemsLoginItem(t *testing.T) {
	cases := []struct {
		name             string
		state            LoginItemState
		title            string
		enabled, checked bool
	}{
		{"not an app bundle", LoginItemUnavailable, "Open at Login", false, false},
		{"off", LoginItemOff, "Open at Login", true, false},
		{"on", LoginItemOn, "Open at Login", true, true},
		{"needs approval", LoginItemNeedsApproval, "Open at Login (Allow in System Settings…)", true, false},
	}
	for _, tc := range cases {
		items := MenuItems(MenuState{NextNumber: 1, HotkeyRegistered: true, LoginItem: tc.state})
		want := MenuItem{Title: tc.title, Cmd: CmdAutoStart, Enabled: tc.enabled, Checked: tc.checked}
		if got := findItem(t, items, CmdAutoStart); got != want {
			t.Errorf("%s: item = %+v, want %+v", tc.name, got, want)
		}
		// 자리는 상태와 관계없이 번호 초기화와 Quit 사이이고, 앞뒤에 구분선이 있다.
		n := len(items)
		if n < 5 || items[n-5].Cmd != CmdResetNumber || !items[n-4].Separator || items[n-3].Cmd != CmdAutoStart ||
			!items[n-2].Separator || items[n-1].Cmd != CmdExit {
			t.Errorf("%s: menu does not end with reset, separator, open at login, separator, quit: %+v", tc.name, items)
		}
		// 다른 항목에는 체크가 없다.
		for _, it := range items {
			if it.Cmd != CmdAutoStart && it.Checked {
				t.Errorf("%s: %q is checked", tc.name, it.Title)
			}
		}
	}
}

func TestMenuItemsHotkeyUnavailable(t *testing.T) {
	items := MenuItems(MenuState{OpenCount: 1, NextNumber: 2})
	if items[0].Title != "CaptureAgent — Hotkey unavailable" {
		t.Errorf("status line = %q", items[0].Title)
	}
	// 단축키를 못 잡아도 메뉴로는 캡처할 수 있다.
	capture := findItem(t, items, CmdCapture)
	if !capture.Enabled {
		t.Errorf("capture should stay enabled: %+v", capture)
	}
}
