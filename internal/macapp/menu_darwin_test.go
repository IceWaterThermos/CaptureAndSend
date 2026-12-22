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
	got := MenuItems(MenuState{NextNumber: 1, HotkeyRegistered: true})
	sep := MenuItem{Separator: true}
	want := []MenuItem{
		{Title: "CaptureAgent — Ready (⌘⇧A)"},
		sep,
		{Title: "Capture Region", Cmd: CmdCapture, Enabled: true, KeyEquivalent: "a", Shift: true},
		{Title: "Open Captures Folder", Cmd: CmdOpenFolder, Enabled: true},
		{Title: "Open Settings File", Cmd: CmdOpenConfig, Enabled: true},
		sep,
		{Title: "Close All Captures", Cmd: CmdCloseAll},
		{Title: "Reset Numbering (Next: #1)", Cmd: CmdResetNumber},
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
