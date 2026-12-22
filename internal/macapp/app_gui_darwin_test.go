//go:build darwin && guitest

package macapp

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

// 이 파일은 화면 테스트다. build/macos/guitest.sh로 로그인 세션에서 돌린다. App.Run은 스스로 실행 루프를 돌리므로
// 메인 스레드는 세션 순환(runSessions)이 맡고, 테스트는 다른 고루틴에서 세션을 맡긴다. 알림(ShowNotification)과
// 실제 키 입력은 쓰지 않는다. 단축키는 Carbon 이벤트를 앱 안에서 만들어 보낸다.

const (
	nsEventModifierShift   = 1 << 17
	nsEventModifierCommand = 1 << 20
	nsTerminateNow         = 1
	eventNotHandledErr     = -9874
)

// recorded는 메인 스레드에서 불린 콜백 하나다.
type recorded struct {
	main bool
	cmd  int
	err  error
}

// harness는 App 하나와 그 콜백이 불린 기록이다.
type harness struct {
	app  *App
	done chan error // Run이 돌려준 값

	ready    chan recorded
	hotkey   chan recorded
	commands chan recorded

	readyCount atomic.Int32
	exitCount  atomic.Int32
	exitMain   atomic.Bool

	stateCalls     atomic.Int32
	stateCallsMain atomic.Int32 // 메인 스레드에서 불린 GetMenuState 수

	mu    sync.Mutex
	state MenuState
}

func newHarness(icon []byte) *harness {
	h := &harness{
		done:     make(chan error, 1),
		ready:    make(chan recorded, 8),
		hotkey:   make(chan recorded, 8),
		commands: make(chan recorded, 8),
	}
	h.app = New(Callbacks{
		OnReady: func(err error) {
			h.readyCount.Add(1)
			h.ready <- recorded{main: gtIsMainThread(), err: err}
		},
		OnHotkey: func() { h.hotkey <- recorded{main: gtIsMainThread()} },
		GetMenuState: func() MenuState {
			h.stateCalls.Add(1)
			if gtIsMainThread() {
				h.stateCallsMain.Add(1)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.state
		},
		OnMenuCommand: func(cmd int) { h.commands <- recorded{main: gtIsMainThread(), cmd: cmd} },
		OnExit: func() {
			h.exitCount.Add(1)
			h.exitMain.Store(gtIsMainThread())
		},
	}, icon)
	return h
}

func (h *harness) setState(s MenuState) {
	h.mu.Lock()
	h.state = s
	h.mu.Unlock()
}

var (
	sessions = make(chan *harness)
	stopCh   = make(chan struct{})
	current  atomic.Pointer[harness]
)

// runSessions는 메인 스레드에서 맡겨진 세션의 Run을 하나씩 돌린다. 이 안에서 Run이 돌아오면 실행 루프가 멈추므로,
// 테스트는 세션이 끝난 뒤에는 macguitest.OnMain을 부르지 않는다.
func runSessions() {
	for {
		select {
		case h := <-sessions:
			current.Store(h)
			err := h.app.Run()
			current.Store(nil)
			h.done <- err
		case <-stopCh:
			return
		}
	}
}

func stopSessions() {
	close(stopCh)
	if h := current.Load(); h != nil {
		h.app.Quit()
	}
}

func TestMain(m *testing.M) {
	macguitest.MainFunc(m, runSessions, stopSessions)
}

// icon36은 메뉴 막대 아이콘으로 쓰는 36px PNG와 같은 크기의 그림이다.
func icon36() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 36, 36))
	for y := 0; y < 36; y++ {
		for x := 0; x < 36; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 7), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// start는 세션을 메인 스레드에 맡기고 OnReady가 불릴 때까지 기다린다.
func start(t *testing.T, h *harness) recorded {
	t.Helper()
	select {
	case sessions <- h:
	case <-time.After(10 * time.Second):
		t.Fatal("main thread did not take the session")
	}
	select {
	case r := <-h.ready:
		return r
	case err := <-h.done:
		t.Fatalf("Run returned before OnReady: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("OnReady was not called")
	}
	return recorded{}
}

func waitDone(t *testing.T, h *harness) error {
	t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	return nil
}

func onMainStatus() (info statusInfo, ok bool) {
	macguitest.OnMain(func() { info, ok = gtStatusItem() })
	return
}

func onMainItems() (items []gtMenuItem) {
	macguitest.OnMain(func() { items = gtMenuItems() })
	return
}

var (
	primary     *harness
	primaryOnce sync.Once
	primaryErr  recorded
)

// primaryApp은 앞 테스트들이 함께 쓰는 앱이다. 처음 부를 때 Run을 시작한다. Run 전에 SetTooltip을 불러 둔다.
func primaryApp(t *testing.T) *harness {
	t.Helper()
	primaryOnce.Do(func() {
		primary = newHarness(icon36())
		primary.app.SetTooltip("before run")
		primaryErr = start(t, primary)
	})
	if primary == nil {
		t.Fatal("primary app did not start")
	}
	return primary
}

// 1. Run이 상태 항목을 만들고 OnReady가 단축키 오류 없이 한 번 불린다.
func TestGUIRunCreatesStatusItem(t *testing.T) {
	h := primaryApp(t)
	if primaryErr.err != nil {
		t.Fatalf("OnReady hotkeyErr = %v, want nil", primaryErr.err)
	}
	if !primaryErr.main {
		t.Error("OnReady was not called on the main thread")
	}
	macguitest.Settle(200 * time.Millisecond)
	if n := h.readyCount.Load(); n != 1 {
		t.Errorf("OnReady called %d times, want 1", n)
	}

	var registered bool
	macguitest.OnMain(func() { registered = gtHotkeyRegistered() })
	if !registered {
		t.Error("global hotkey is not registered")
	}

	info, ok := onMainStatus()
	if !ok {
		t.Fatal("no status item after Run")
	}
	t.Logf("status item: %+v", info)
	if !info.HasImage {
		t.Error("status item button has no image")
	}
	if info.IconW != 18 || info.IconH != 18 {
		t.Errorf("icon size = %gx%g pt, want 18x18", info.IconW, info.IconH)
	}
	if info.PixelsW != 36 || info.PixelsH != 36 {
		t.Errorf("icon pixels = %dx%d, want 36x36", info.PixelsW, info.PixelsH)
	}
	if info.IsTemplate {
		t.Error("icon is a template image, want the colored icon as is")
	}
	if !info.Visible {
		t.Error("status item is not visible")
	}
	if !info.HasMenu {
		t.Error("status item has no menu")
	}
	if !info.HasWindow || info.WinW <= 0 || info.WinH <= 0 {
		t.Errorf("status item has no window with a size: %+v", info)
	}
	// Run 전에 부른 SetTooltip이 아이콘을 만들 때 적용된다.
	if info.Tooltip != "before run" {
		t.Errorf("tooltip = %q, want the one set before Run", info.Tooltip)
	}
}

// Run을 두 번 부르거나 아이콘이 없거나 메인 스레드가 아니면 상태 항목을 만들기 전에 오류를 돌려준다.
func TestGUIRunErrors(t *testing.T) {
	h := primaryApp(t)
	if err := h.app.Run(); err == nil {
		t.Error("second Run returned nil, want an error")
	}
	if err := New(Callbacks{}, nil).Run(); err == nil {
		t.Error("Run with an empty icon returned nil, want an error")
	}
	// 테스트 고루틴은 메인 스레드가 아니다.
	if err := New(Callbacks{}, icon36()).Run(); err == nil {
		t.Error("Run off the main thread returned nil, want an error")
	}
	if info, ok := onMainStatus(); !ok || info.Tooltip != "before run" {
		t.Errorf("the failed Run calls changed the running app: ok=%v info=%+v", ok, info)
	}
}

// 2. SetTooltip이 상태 항목 단추의 툴팁을 바꾼다.
func TestGUISetTooltip(t *testing.T) {
	h := primaryApp(t)
	// 테스트 고루틴(메인 스레드가 아님)에서 부르면 메인 스레드로 넘겨 적용한다.
	h.app.SetTooltip("CaptureAgent — 한글 tooltip")
	macguitest.WaitUntil(t, 5*time.Second, "tooltip from a goroutine", func() bool {
		info, _ := gtStatusItem()
		return info.Tooltip == "CaptureAgent — 한글 tooltip"
	})
	// 메인 스레드에서 부르면 바로 적용한다.
	var got string
	macguitest.OnMain(func() {
		h.app.SetTooltip("from main")
		info, _ := gtStatusItem()
		got = info.Tooltip
	})
	if got != "from main" {
		t.Errorf("tooltip right after SetTooltip on the main thread = %q, want %q", got, "from main")
	}
	h.app.SetTooltip("")
	macguitest.WaitUntil(t, 5*time.Second, "empty tooltip", func() bool {
		info, _ := gtStatusItem()
		return info.Tooltip == ""
	})
}

// checkMenu는 MenuItems(s)가 정한 항목과 화면의 NSMenuItem이 같은지 비교한다.
func checkMenu(t *testing.T, s MenuState, got []gtMenuItem) {
	t.Helper()
	want := MenuItems(s)
	if len(got) != len(want) {
		t.Fatalf("menu has %d items, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Separator != w.Separator {
			t.Errorf("item %d: separator = %v, want %v", i, g.Separator, w.Separator)
			continue
		}
		if w.Separator {
			continue
		}
		if g.Title != w.Title {
			t.Errorf("item %d: title = %q, want %q", i, g.Title, w.Title)
		}
		if g.Enabled != w.Enabled {
			t.Errorf("item %d (%s): enabled = %v, want %v", i, w.Title, g.Enabled, w.Enabled)
		}
		if g.Checked != w.Checked {
			t.Errorf("item %d (%s): checked = %v, want %v", i, w.Title, g.Checked, w.Checked)
		}
		if g.Tag != w.Cmd {
			t.Errorf("item %d (%s): tag = %d, want %d", i, w.Title, g.Tag, w.Cmd)
		}
		if g.HasAction != (w.Cmd != 0) || g.TargetIsController != (w.Cmd != 0) {
			t.Errorf("item %d (%s): action=%v target=%v, want both %v", i, w.Title, g.HasAction, g.TargetIsController, w.Cmd != 0)
		}
		if g.Key != w.KeyEquivalent {
			t.Errorf("item %d (%s): key = %q, want %q", i, w.Title, g.Key, w.KeyEquivalent)
		}
		if w.KeyEquivalent != "" {
			wantMods := uint(nsEventModifierCommand)
			if w.Shift {
				wantMods |= nsEventModifierShift
			}
			if g.Mods&(nsEventModifierCommand|nsEventModifierShift|1<<19|1<<18) != wantMods {
				t.Errorf("item %d (%s): modifiers = %#x, want %#x", i, w.Title, g.Mods, wantMods)
			}
		}
	}
}

// 3. 메뉴를 열 때 GetMenuState가 불리고 항목이 MenuItems(state)와 같다. 상태를 바꾸면 다음에 열 때 반영된다.
func TestGUIMenuReflectsState(t *testing.T) {
	h := primaryApp(t)

	// 첫 항목은 Run이 OnReady 뒤에 만든 것이다. 그 상태는 기본값이다.
	checkMenu(t, MenuState{}, onMainItems())

	states := []MenuState{
		{NextNumber: 1, HotkeyRegistered: true},
		{OpenCount: 1, NextNumber: 2, HotkeyRegistered: true},
		{OpenCount: 12, NextNumber: 30, HotkeyRegistered: true},
		{NextNumber: 5, HotkeyRegistered: true},
		{NextNumber: 5, HotkeyRegistered: true, Recording: true},
		{NextNumber: 1, HotkeyRegistered: true, LoginItem: LoginItemOff},
		{NextNumber: 1, HotkeyRegistered: true, LoginItem: LoginItemOn},
		{NextNumber: 1, HotkeyRegistered: true, LoginItem: LoginItemNeedsApproval},
		// 켜짐에서 꺼짐으로 바뀌면 체크가 사라진다.
		{NextNumber: 1, HotkeyRegistered: true, LoginItem: LoginItemOn},
		{NextNumber: 1, HotkeyRegistered: true, LoginItem: LoginItemOff},
		{OpenCount: 2},
	}
	for i, s := range states {
		h.setState(s)
		before := h.stateCalls.Load()
		beforeMain := h.stateCallsMain.Load()
		var n int
		macguitest.OnMain(func() { n = gtOpenMenu(300 * time.Millisecond) })
		if n != len(MenuItems(s)) {
			t.Errorf("state %d: opening the menu left %d items, want %d", i, n, len(MenuItems(s)))
		}
		if d := h.stateCalls.Load() - before; d < 1 {
			t.Errorf("state %d: opening the menu did not call GetMenuState", i)
		}
		if d := h.stateCallsMain.Load() - beforeMain; d < 1 {
			t.Errorf("state %d: GetMenuState was not called on the main thread", i)
		}
		checkMenu(t, s, onMainItems())
	}

	// 상태를 바꿔도 메뉴를 다시 열기 전에는 화면의 메뉴가 그대로다.
	last := states[len(states)-1]
	h.setState(MenuState{OpenCount: 9, NextNumber: 9, HotkeyRegistered: true})
	macguitest.Settle(100 * time.Millisecond)
	checkMenu(t, last, onMainItems())
}

// 4. 메뉴 항목을 고르면 OnMenuCommand가 그 명령 번호로 메인 스레드에서 한 번 불린다. 메뉴가 닫힌 뒤(다음 실행 루프
// 차례)에 불린다.
func TestGUIMenuCommand(t *testing.T) {
	h := primaryApp(t)
	h.setState(MenuState{OpenCount: 2, NextNumber: 3, HotkeyRegistered: true, LoginItem: LoginItemOn})
	macguitest.OnMain(func() { gtOpenMenu(300 * time.Millisecond) })

	items := onMainItems()
	index := func(cmd int) int {
		for i, it := range items {
			if !it.Separator && it.Tag == cmd {
				return i
			}
		}
		t.Fatalf("no menu item with command %d", cmd)
		return -1
	}

	for _, cmd := range []int{CmdCapture, CmdRecordVideo, CmdCloseAll, CmdResetNumber, CmdAutoStart, CmdExit} {
		var calledInside int
		// index는 실패하면 t.Fatalf를 부르므로 메인 스레드 밖에서 구한다.
		i := index(cmd)
		macguitest.OnMain(func() {
			if !gtPerform(i) {
				calledInside = -1
				return
			}
			calledInside = len(h.commands)
		})
		if calledInside != 0 {
			t.Errorf("cmd %d: OnMenuCommand was called %d times before the menu action returned, want 0", cmd, calledInside)
		}
		select {
		case r := <-h.commands:
			if r.cmd != cmd {
				t.Errorf("OnMenuCommand cmd = %d, want %d", r.cmd, cmd)
			}
			if !r.main {
				t.Errorf("cmd %d: OnMenuCommand was not called on the main thread", cmd)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("cmd %d: OnMenuCommand was not called", cmd)
		}
		macguitest.Settle(100 * time.Millisecond)
		if n := len(h.commands); n != 0 {
			t.Errorf("cmd %d: OnMenuCommand was called %d more times", cmd, n)
		}
	}

	// 구분선과 상태 줄에는 동작이 없다.
	for i, it := range items {
		if it.Separator || it.Tag == 0 {
			macguitest.OnMain(func() { gtPerform(i) })
		}
	}
	macguitest.Settle(100 * time.Millisecond)
	if n := len(h.commands); n != 0 {
		t.Errorf("separators and the status line fired %d commands, want 0", n)
	}
}

// 로그인 항목을 켜고 끄고, 실패와 승인 필요 상태를 읽는다. guitest 빌드의 가짜를 쓰므로 실제 로그인 항목은
// 건드리지 않고 시스템 설정도 열지 않는다.
func TestGUILoginItem(t *testing.T) {
	h := primaryApp(t)
	defer macguitest.OnMain(func() { GTSetLoginItem(GTLoginItem{State: LoginItemOff}) })

	cases := []struct {
		name    string
		fake    GTLoginItem
		on      bool
		want    LoginItemState // 부른 뒤의 상태
		wantErr string
		calls   GTLoginCalls
	}{
		{"turn on", GTLoginItem{State: LoginItemOff}, true, LoginItemOn, "", GTLoginCalls{Register: 1}},
		{"turn off", GTLoginItem{State: LoginItemOn}, false, LoginItemOff, "", GTLoginCalls{Unregister: 1}},
		{"turn on, needs approval", GTLoginItem{State: LoginItemOff, After: LoginItemNeedsApproval}, true,
			LoginItemNeedsApproval, "", GTLoginCalls{Register: 1}},
		{"turn on fails", GTLoginItem{State: LoginItemOff, Err: "Operation not permitted"}, true, LoginItemOff,
			"couldn't turn on open at login: Operation not permitted", GTLoginCalls{Register: 1}},
		{"turn off fails", GTLoginItem{State: LoginItemOn, Err: "Operation not permitted"}, false, LoginItemOn,
			"couldn't turn off open at login: Operation not permitted", GTLoginCalls{Unregister: 1}},
	}
	for _, tc := range cases {
		var (
			before, after LoginItemState
			err           error
			calls         GTLoginCalls
		)
		macguitest.OnMain(func() {
			GTSetLoginItem(tc.fake)
			before = h.app.LoginItem()
			err = h.app.SetLoginItem(tc.on)
			after = h.app.LoginItem()
			calls = GTLoginItemCalls()
		})
		if before != tc.fake.State || after != tc.want {
			t.Errorf("%s: state %d -> %d, want %d -> %d", tc.name, before, after, tc.fake.State, tc.want)
		}
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if gotErr != tc.wantErr {
			t.Errorf("%s: error = %q, want %q", tc.name, gotErr, tc.wantErr)
		}
		if calls != tc.calls {
			t.Errorf("%s: calls = %+v, want %+v", tc.name, calls, tc.calls)
		}
	}

	var calls GTLoginCalls
	macguitest.OnMain(func() {
		GTSetLoginItem(GTLoginItem{State: LoginItemNeedsApproval})
		h.app.OpenLoginItemsSettings()
		calls = GTLoginItemCalls()
	})
	if want := (GTLoginCalls{OpenSettings: 1}); calls != want {
		t.Errorf("OpenLoginItemsSettings: calls = %+v, want %+v", calls, want)
	}
}

// 전역 단축키 ⌘⇧A를 누른 것과 같은 Carbon 이벤트를 앱 안에서 보내, 처리기가 OnHotkey를 메인 스레드에서 한 번 부르는지
// 확인한다. 등록하지 않은 식별자는 처리하지 않는다.
func TestGUIHotkeyHandler(t *testing.T) {
	h := primaryApp(t)

	var st int32
	macguitest.OnMain(func() { st = gtPostHotkey(true) })
	if st != 0 {
		t.Fatalf("SendEventToEventTarget (registered id) = %d, want 0 (handled)", st)
	}
	select {
	case r := <-h.hotkey:
		if !r.main {
			t.Error("OnHotkey was not called on the main thread")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnHotkey was not called")
	}
	macguitest.Settle(100 * time.Millisecond)
	if n := len(h.hotkey); n != 0 {
		t.Errorf("OnHotkey was called %d more times", n)
	}

	macguitest.OnMain(func() { st = gtPostHotkey(false) })
	if st != eventNotHandledErr {
		t.Errorf("SendEventToEventTarget (unknown id) = %d, want eventNotHandledErr (%d)", st, eventNotHandledErr)
	}
	macguitest.Settle(100 * time.Millisecond)
	if n := len(h.hotkey); n != 0 {
		t.Errorf("OnHotkey was called %d times for an unknown hotkey id", n)
	}
}

// 5. Invoke는 어느 고루틴에서 불러도 메인 스레드에서, 부른 순서대로 돈다.
func TestGUIInvokeOrder(t *testing.T) {
	h := primaryApp(t)
	h.app.Invoke(nil) // 아무 일도 하지 않는다.

	const goroutines, perGoroutine = 8, 100
	type step struct {
		g, i int
		main bool
	}
	var steps []step // 메인 스레드에서만 덧붙이므로 잠금이 필요 없다.
	done := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				h.app.Invoke(func() { steps = append(steps, step{g, i, gtIsMainThread()}) })
			}
		}()
	}
	wg.Wait()
	h.app.Invoke(func() { close(done) }) // 앞의 호출이 모두 끝난 뒤에 돈다.
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Invoke callbacks did not finish")
	}
	if len(steps) != goroutines*perGoroutine {
		t.Fatalf("ran %d Invoke callbacks, want %d", len(steps), goroutines*perGoroutine)
	}
	next := make([]int, goroutines)
	for _, s := range steps {
		if !s.main {
			t.Fatalf("goroutine %d call %d did not run on the main thread", s.g, s.i)
		}
		if s.i != next[s.g] {
			t.Fatalf("goroutine %d: call %d ran when call %d was expected", s.g, s.i, next[s.g])
		}
		next[s.g]++
	}

	// 한 고루틴이 연달아 부르면 부른 순서 그대로다. 메인 스레드 안에서 부른 것은 현재 일이 끝난 뒤에 돈다.
	var order []int
	var innerRanInline bool
	finished := make(chan struct{})
	h.app.Invoke(func() {
		order = append(order, 1)
		h.app.Invoke(func() { order = append(order, 3) })
		innerRanInline = len(order) > 1
		order = append(order, 2)
	})
	h.app.Invoke(func() { order = append(order, 4) })
	h.app.Invoke(func() {
		h.app.Invoke(func() { close(finished) })
	})
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("nested Invoke did not finish")
	}
	if innerRanInline {
		t.Error("an Invoke made on the main thread ran before the calling function returned")
	}
	if want := []int{1, 2, 4, 3}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

// 6a. 시스템 종료 경로(applicationShouldTerminate:)와 Quit이 겹쳐도 OnExit는 한 번만 불리고, Run이 돌아온 뒤에는
// 상태 항목과 단축키가 거두어져 있다. 이 테스트가 primaryApp의 마지막 사용이다.
func TestGUIQuitAfterSystemTerminate(t *testing.T) {
	h := primaryApp(t)
	if n := h.exitCount.Load(); n != 0 {
		t.Fatalf("OnExit was called %d times before any exit", n)
	}

	var reply int
	macguitest.OnMain(func() { reply = gtShouldTerminate() })
	if reply != nsTerminateNow {
		t.Errorf("applicationShouldTerminate: = %d, want NSTerminateNow (%d)", reply, nsTerminateNow)
	}
	if n := h.exitCount.Load(); n != 1 {
		t.Fatalf("OnExit called %d times by the system terminate path, want 1", n)
	}
	if !h.exitMain.Load() {
		t.Error("OnExit was not called on the main thread by the system terminate path")
	}
	// 시스템 종료가 또 와도 다시 부르지 않는다.
	macguitest.OnMain(func() { gtShouldTerminate() })

	h.app.Quit()
	h.app.Quit() // 두 번째 Quit은 아무 일도 하지 않는다.
	if err := waitDone(t, h); err != nil {
		t.Errorf("Run returned %v after Quit, want nil", err)
	}
	// 이 뒤로는 메인 스레드가 실행 루프를 돌리지 않으므로 OnMain을 쓰지 않는다.
	if n := h.exitCount.Load(); n != 1 {
		t.Errorf("OnExit called %d times in total, want 1", n)
	}
	if _, ok := gtStatusItem(); ok {
		t.Error("status item is still there after Run returned")
	}
	if gtHotkeyRegistered() {
		t.Error("global hotkey is still registered after Run returned")
	}
	h.app.Quit() // Run이 돌아온 뒤의 Quit도 안전하다.
}

// 6b. Quit만으로 Run이 돌아오고 OnExit가 메인 스레드에서 한 번 불린다. 앞 앱이 끝난 뒤 새 앱을 띄워 본다.
func TestGUIQuit(t *testing.T) {
	h := newHarness(icon36())
	if r := start(t, h); r.err != nil {
		t.Fatalf("OnReady hotkeyErr = %v, want nil (the previous app should have released the hotkey)", r.err)
	}
	if n := h.exitCount.Load(); n != 0 {
		t.Fatalf("OnExit was called %d times before Quit", n)
	}

	// 다른 고루틴에서 Quit을 불러도 메인 스레드의 실행 루프가 멈춘다.
	h.app.Quit()
	if err := waitDone(t, h); err != nil {
		t.Errorf("Run returned %v after Quit, want nil", err)
	}
	if n := h.exitCount.Load(); n != 1 {
		t.Errorf("OnExit called %d times, want 1", n)
	}
	if !h.exitMain.Load() {
		t.Error("OnExit was not called on the main thread")
	}
	if _, ok := gtStatusItem(); ok {
		t.Error("status item is still there after Run returned")
	}
	if gtHotkeyRegistered() {
		t.Error("global hotkey is still registered after Run returned")
	}
}

// Run을 시작하기 전에 Quit을 불러 두면 Run은 준비를 마치고 실행 루프를 돌리지 않은 채 OnExit를 한 번 부르고 돌아온다.
func TestGUIQuitBeforeRun(t *testing.T) {
	h := newHarness(icon36())
	h.app.Quit()
	if r := start(t, h); r.err != nil {
		t.Fatalf("OnReady hotkeyErr = %v, want nil", r.err)
	}
	if err := waitDone(t, h); err != nil {
		t.Errorf("Run returned %v, want nil", err)
	}
	if n := h.exitCount.Load(); n != 1 {
		t.Errorf("OnExit called %d times, want 1", n)
	}
	if _, ok := gtStatusItem(); ok {
		t.Error("status item is still there after Run returned")
	}
}

// 이미지를 읽지 못하면 Run은 오류를 돌려주고 OnReady와 OnExit를 부르지 않는다.
func TestGUIRunBadIcon(t *testing.T) {
	h := newHarness([]byte("not a png"))
	select {
	case sessions <- h:
	case <-time.After(10 * time.Second):
		t.Fatal("main thread did not take the session")
	}
	if err := waitDone(t, h); err == nil {
		t.Error("Run with a broken icon returned nil, want an error")
	}
	if h.readyCount.Load() != 0 || h.exitCount.Load() != 0 {
		t.Errorf("callbacks ran for a failed Run: ready=%d exit=%d", h.readyCount.Load(), h.exitCount.Load())
	}
	if _, ok := gtStatusItem(); ok {
		t.Error("status item exists after a failed Run")
	}
}
