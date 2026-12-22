//go:build windows

package aichat

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15
	gmemMoveable  = 0x0002
	gmemZeroInit  = 0x0040

	inputMouse          = 0
	inputKeyboard       = 1
	keyeventfKeyUp      = 0x0002
	mouseeventfLeftDown = 0x0002
	mouseeventfLeftUp   = 0x0004

	vkShift = 0x10
	vkMenu  = 0x12 // Alt
	vkKeyV  = 0x56
)

// 붙여넣기 타이밍이다. Electron 채팅 앱(Antigravity, Claude, Codex)은 붙여넣은 이미지를
// 비동기로 처리하므로, 첨부가 등록될 시간을 준 뒤에 Enter를 보낸다.
const (
	focusTimeout       = 1500 * time.Millisecond
	imagePasteDelay    = 450 * time.Millisecond
	imagePastePerMB    = 150 * time.Millisecond
	imagePasteMaxDelay = 1500 * time.Millisecond
	videoPasteDelay    = 600 * time.Millisecond
	textPasteDelay     = 200 * time.Millisecond
	attachSettleDelay  = 700 * time.Millisecond
	// enterSettleDelay는 Enter를 보낸 뒤 채팅 창을 옮기거나 다른 창을 앞으로 가져오기까지 기다리는 시간이다.
	// 채팅 앱이 Enter를 처리하기 전에 창이 비활성이 되면 입력란이 포커스를 잃어 메시지가 전송되지 않을 수 있다.
	enterSettleDelay = 500 * time.Millisecond
	// moveSettleDelay는 화면 밖 채팅 창을 옮긴 뒤 앱이 배치를 다시 계산하기까지 기다리는 시간이다.
	moveSettleDelay = 250 * time.Millisecond
	// offScreenMargin은 화면 밖 입력란을 화면 안으로 옮길 때 작업 영역 가장자리에서 띄우는 거리(96 DPI 기준)다.
	offScreenMargin = 48
	// clipboardRestoreDelay는 Enter를 보낸 뒤 원래 클립보드 글을 되돌리기까지 기다리는 시간이다.
	// 대상 앱이 바빠 Ctrl+V를 늦게 처리할 때 되돌린 글이 대신 붙여져 전송되지 않도록 넉넉히 둔다.
	clipboardRestoreDelay = 3 * time.Second
)

// userError는 입력창 상태줄에 보일 짧은 문구와 툴팁에 보일 더 긴 설명을 함께 담는다.
type userError struct {
	short  string
	detail string
}

func (e *userError) Error() string {
	if e.detail == "" {
		return e.short
	}
	return e.short + ": " + e.detail
}

var (
	errFocusFailed = &userError{"Couldn't focus the chat window", "Windows did not let CaptureAgent bring the chat window to the front. Nothing was pasted."}
	errFocusLost   = &userError{"Stopped before Enter", "Another window took focus while pasting, so Enter was not pressed. Part of the message may already be in the chat input box: check it before sending again."}
	// errNoInputPoint는 입력란 위치 없이 보내려 할 때다. 입력창은 이 경우 클릭 지정을 먼저 시작하므로
	// 작업 스레드까지 오지 않는 것이 정상이다.
	errNoInputPoint = &userError{"Pick the input box first", "CaptureAgent clicks the chat's message box before pasting, so nothing lands in a terminal or editor inside the app. Nothing was pasted."}
	errInputHidden  = &userError{"Couldn't click the input box", "The saved input box spot is outside the chat window or covered by another window. Move the covering window, or choose Pick input box by clicking… again. Nothing was pasted."}
	// errInputOffScreen은 입력란이 화면 밖에 있고 채팅 창을 옮겨도 화면 안으로 들어오지 않는 경우다.
	errInputOffScreen = &userError{"The input box is off screen", "The chat's message box is outside the screen and CaptureAgent couldn't move the chat window into view. Move the chat window so its message box is on screen, then send again. Nothing was pasted."}
	errInputNoFocus   = &userError{"Input box didn't take focus", "After the click, the chat's message box did not get the keyboard focus, so nothing was pasted. If the app's layout changed, pick the input box again."}
	// errInputFocusLost는 붙여넣은 뒤 Enter 직전에 키보드 포커스가 입력란을 떠난 경우다(같은 앱 안).
	errInputFocusLost = &userError{"Stopped before Enter", "The keyboard focus left the chat's message box while pasting, so Enter was not pressed. Part of the message may already be in the chat input box: check it before sending again."}
	// errInputIsTerminal은 저장된 지점을 눌렀더니 포커스가 앱 안의 터미널로 간 경우다.
	errInputIsTerminal = &userError{"The input box spot is a terminal", "Clicking the saved spot put the keyboard focus in a terminal inside the app, so nothing was pasted. Pick the chat's message box again."}
)

func clipboardError(what string, err error) error {
	return &userError{"Clipboard busy — stopped", "Could not put the " + what + " on the clipboard: " + err.Error()}
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// inputStruct는 64비트 Windows의 키보드 입력용 Win32 INPUT과 같은 배치다
// (40바이트: type 4바이트 + 패딩 4바이트 + 공용체 32바이트).
type inputStruct struct {
	typ uint32
	_   uint32
	ki  keybdInput
	_   [8]byte
}

type mouseInput struct {
	dx          int32
	dy          int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	_           uint32
	dwExtraInfo uintptr
}

// mouseInputStruct는 64비트 Windows의 마우스 입력용 Win32 INPUT과 같은 배치다(40바이트).
type mouseInputStruct struct {
	typ uint32
	_   uint32
	mi  mouseInput
}

var (
	procGetForegroundWindow    = modUser32.NewProc("GetForegroundWindow")
	procBringWindowToTop       = modUser32.NewProc("BringWindowToTop")
	procGetAsyncKeyState       = modUser32.NewProc("GetAsyncKeyState")
	procSendInput              = modUser32.NewProc("SendInput")
	procSetCursorPos           = modUser32.NewProc("SetCursorPos")
	procOpenClipboard          = modUser32.NewProc("OpenClipboard")
	procCloseClipboard         = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard         = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData       = modUser32.NewProc("SetClipboardData")
	procGetClipboardData       = modUser32.NewProc("GetClipboardData")
	procIsClipboardFormatAvail = modUser32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFmtW  = modUser32.NewProc("RegisterClipboardFormatW")
	procGetClipboardSeqNumber  = modUser32.NewProc("GetClipboardSequenceNumber")

	procGlobalAlloc  = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock   = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock = modKernel32.NewProc("GlobalUnlock")
	procGlobalFree   = modKernel32.NewProc("GlobalFree")
	procGlobalSize   = modKernel32.NewProc("GlobalSize")

	procAttachThreadInput  = modUser32.NewProc("AttachThreadInput")
	procGetCurrentThreadId = modKernel32.NewProc("GetCurrentThreadId")
)

// pasteJob은 백그라운드 붙여넣기에 필요한 모든 값이다. 입력창의 상태는 건드리지 않는다.
type pasteJob struct {
	hwnd      uintptr // 대상 채팅 창
	clipOwner uintptr // 붙여넣는 동안 클립보드를 소유하는 CaptureAgent 창
	// returnFocus면 보낸 뒤 입력창으로 돌아간다. 그 전에 채팅 앱이 Enter를 처리할 시간을 준다.
	returnFocus bool
	target      TargetConfig
	input       InputPoint // 대상 앱의 입력란. 정체를 알면 창 안에서 다시 찾고 포커스를 확인한다
	images      [][]byte
	videos      []string
	text        string
}

// runPasteJob은 대상 창을 앞으로 가져오고, 저장된 채팅 입력란을 클릭한 뒤, 이미지와 영상 파일과
// 글을 클립보드로 차례로 붙여넣고 Enter를 누른다.
// 입력란을 클릭할 수 없으면 아무것도 붙여넣지 않는다. 앱은 맨 앞으로 올라올 때 그 앱 안에서
// 마지막으로 포커스가 있던 곳(Claude 앱의 터미널, Antigravity의 코드 편집기 등)으로 키 입력을
// 보내므로, 클릭 없이 붙여넣으면 글이 그곳에 들어가고 Enter가 명령으로 실행될 수 있기 때문이다.
// 붙여넣기마다, 그리고 Enter 전에 맨 앞 창을 다시 확인한다. 포커스가 다른 창으로 옮겨 갔으면
// Enter를 누르지 않고 작업을 멈춘다. 사용자의 클립보드 글은 되돌린다.
// 채팅 창을 화면 밖(예: 화면 아래)으로 내려 두어 입력란이 보이지 않으면 창을 잠시 화면 안으로 옮긴다.
// 보내기에 성공했거나 아무것도 붙여넣지 않았으면 창을 원래 자리로 되돌린다. 붙여넣은 뒤 멈췄으면 입력란을
// 확인할 수 있게 옮긴 자리에 둔다.
// checked는 클릭한 뒤 키보드 포커스가 입력란에 간 것을 UI Automation으로 확인했는지다.
func runPasteJob(job pasteJob) (checked bool, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if job.hwnd == 0 {
		return false, errTargetNotFound
	}
	if !job.target.HasPoint {
		return false, errNoInputPoint
	}
	// Ctrl+Enter의 Ctrl을 떼야 한다. 그렇지 않으면 Ctrl+V와 Enter가 Ctrl과 조합된다.
	waitModifiersReleased(800 * time.Millisecond)

	// 입력란을 찾고 포커스를 확인하는 UI Automation. 쓸 수 없으면 저장된 위치만 누른다.
	uia, uerr := newUIAClient()
	if uerr != nil {
		uia = nil
		if job.input.HasElement() {
			log.Printf("[aichat] UI Automation을 쓸 수 없어 입력란을 저장된 위치로만 누르고 포커스는 확인하지 않는다: %v", uerr)
		}
	} else {
		defer uia.Close()
	}
	input := job.input

	if !ensureForeground(job.hwnd, focusTimeout) {
		return false, errFocusFailed
	}
	time.Sleep(150 * time.Millisecond)

	var rc win32.Rect
	procGetWindowRect.Call(job.hwnd, uintptr(unsafe.Pointer(&rc)))
	spot, spotOK := targetClickPoint(job.target, rc, win32.GetWindowDPI(job.hwnd))
	hint := spot
	if !spotOK {
		hint = point{x: (rc.Left + rc.Right) / 2, y: rc.Bottom - 1}
	}
	pt, tracked := locateInputBox(uia, job.hwnd, input, rc, hint)
	if !tracked && !spotOK {
		log.Printf("[aichat] 저장된 입력 위치가 대상 창 밖이라 붙여넣지 않는다")
		return false, errInputHidden
	}
	pasted, moved := false, false
	if !pointOnScreen(pt) {
		// 화면 밖 지점을 누르면 커서가 화면 가장자리로 밀려 작업 표시줄 같은 다른 창을 누르게 된다.
		orig := rc
		if !moveIntoView(job.hwnd, rc, pt) {
			log.Printf("[aichat] 입력란이 화면 밖이고 채팅 창을 옮기지 못해 붙여넣지 않는다")
			return false, errInputOffScreen
		}
		log.Printf("[aichat] 입력란이 화면 밖이라 채팅 창을 잠시 화면 안으로 옮긴다")
		moved = true
		defer func() {
			if restoreMovedWindow(err, pasted) {
				moveWindowTo(job.hwnd, orig)
			}
		}()
		// relocate는 옮긴 창에서 입력란을 다시 찾는다.
		relocate := func() error {
			time.Sleep(moveSettleDelay)
			procGetWindowRect.Call(job.hwnd, uintptr(unsafe.Pointer(&rc)))
			spot, spotOK = targetClickPoint(job.target, rc, win32.GetWindowDPI(job.hwnd))
			hint = spot
			if !spotOK {
				hint = point{x: (rc.Left + rc.Right) / 2, y: rc.Bottom - 1}
			}
			pt, tracked = locateInputBox(uia, job.hwnd, input, rc, hint)
			if !tracked && !spotOK {
				log.Printf("[aichat] 옮긴 채팅 창에서 저장된 입력 위치가 창 밖이라 붙여넣지 않는다")
				return errInputHidden
			}
			if !pointOnScreen(pt) {
				log.Printf("[aichat] 채팅 창을 옮겨도 입력란이 화면 밖이라 붙여넣지 않는다")
				return errInputOffScreen
			}
			return nil
		}
		if err := relocate(); err != nil {
			return false, err
		}
		// 옮긴 자리를 맨 위에 고정한 창(입력창은 기본으로 화면 아래쪽에 있다, 고정한 캡처 창)이 가리면,
		// 입력란이 그 창 위(자리가 없으면 아래)에 오도록 한 번 더 옮긴다.
		if cover := rootWindowFromPoint(pt); cover != 0 && cover != job.hwnd {
			var cr win32.Rect
			procGetWindowRect.Call(cover, uintptr(unsafe.Pointer(&cr)))
			work, ok := win32.WorkAreaForRect(rc)
			margin := win32.ScaleDPI(offScreenMargin, win32.GetWindowDPI(job.hwnd))
			if dy, room := shiftAwayFrom(pt, cr, work, margin); ok && room &&
				moveWindowTo(job.hwnd, win32.Rect{Left: rc.Left, Top: rc.Top + dy, Right: rc.Right, Bottom: rc.Bottom + dy}) {
				log.Printf("[aichat] 옮긴 입력란을 다른 창이 가려 채팅 창을 한 번 더 옮긴다")
				if err := relocate(); err != nil {
					return false, err
				}
			}
		}
	}
	if uia != nil && !input.HasElement() {
		// 위치만 저장된 입력란이다(지정할 때 칸 정보를 읽지 못했다). 지금 그 자리의 칸을 읽을 수 있으면
		// 이번 전송에서는 그 칸으로 포커스를 확인한다. 저장하지는 않는다. 배치가 바뀌어 다른 칸이 와
		// 있을 수도 있기 때문이다. 앱을 다시 시작한 직후에는 접근성 트리가 아직 없을 수 있어 잠깐 다시 묻는다.
		if in, ok := inputAtPointWithin(uia, pt, spotReadWait); ok {
			if isTerminalInput(in.Name, in.ClassName) {
				log.Printf("[aichat] 저장된 입력 위치가 터미널이라 붙여넣지 않는다")
				return false, errInputIsTerminal
			}
			if id, ok := inputIdentity(in); ok {
				input = id
			}
		}
	}
	verify := uia != nil && input.HasElement()
	if !clickScreenPoint(job.hwnd, pt) {
		return false, errInputHidden
	}
	time.Sleep(150 * time.Millisecond)
	if !isForeground(job.hwnd) {
		return false, errFocusLost
	}
	// 어떤 경우든 포커스가 터미널로 갔으면 붙여넣지 않는다. 글이 명령으로 실행되기 때문이다.
	if focusedTerminal(uia) {
		log.Printf("[aichat] 클릭한 뒤 포커스가 터미널에 있어 붙여넣지 않는다")
		return false, errInputIsTerminal
	}
	var clicked uiaElementInfo
	if verify {
		var ok bool
		if clicked, ok = waitInputFocused(uia, input, pt, 600*time.Millisecond); !ok {
			log.Printf("[aichat] 클릭한 뒤 입력란에 포커스가 없어 붙여넣지 않는다(칸 추적 %v)", tracked)
			return false, errInputNoFocus
		}
	}

	saved := beginClipboardSession(job.clipOwner)
	defer endClipboardSession(job.clipOwner, saved)

	for _, pngBytes := range job.images {
		if len(pngBytes) == 0 {
			continue
		}
		if err := setClipboardImageFromPNG(job.clipOwner, pngBytes); err != nil {
			return verify, clipboardError("image", err)
		}
		if !isForeground(job.hwnd) {
			return verify, errFocusLost
		}
		pasted = true
		sendCtrlV()
		time.Sleep(imagePasteWait(len(pngBytes)))
	}

	if len(job.videos) > 0 {
		if err := setClipboardFileDrop(job.clipOwner, job.videos); err != nil {
			return verify, clipboardError("video file", err)
		}
		if !isForeground(job.hwnd) {
			return verify, errFocusLost
		}
		pasted = true
		sendCtrlV()
		time.Sleep(videoPasteDelay)
	}

	if text := strings.TrimSpace(job.text); text != "" {
		if err := setClipboardUnicodeText(job.clipOwner, text); err != nil {
			return verify, clipboardError("message", err)
		}
		if !isForeground(job.hwnd) {
			return verify, errFocusLost
		}
		pasted = true
		sendCtrlV()
		time.Sleep(textPasteDelay)
	}

	if len(job.images)+len(job.videos) > 0 {
		time.Sleep(attachSettleDelay)
	}
	if !isForeground(job.hwnd) {
		return verify, errFocusLost
	}
	if (verify && !inputStillFocused(uia, input, clicked)) || focusedTerminal(uia) {
		log.Printf("[aichat] Enter 직전에 입력란에 포커스가 없어 Enter를 누르지 않는다")
		return verify, errInputFocusLost
	}
	sendEnter()
	if job.returnFocus || moved {
		time.Sleep(enterSettleDelay)
	}
	return verify, nil
}

// pointOnScreen은 화면 좌표 pt가 어느 모니터의 작업 영역 안에 있는지 알려 준다.
func pointOnScreen(pt point) bool {
	_, ok := win32.WorkAreaAt(pt.x, pt.y)
	return ok
}

// shiftIntoView는 지점 pt를 작업 영역 work 안쪽 margin 거리까지 들여놓으려면 얼마나 옮겨야 하는지 돌려준다.
func shiftIntoView(pt point, work win32.Rect, margin int32) (dx, dy int32) {
	if m := (work.Right - work.Left) / 2; margin > m {
		margin = m
	}
	if m := (work.Bottom - work.Top) / 2; margin > m {
		margin = m
	}
	switch {
	case pt.x < work.Left+margin:
		dx = work.Left + margin - pt.x
	case pt.x >= work.Right-margin:
		dx = work.Right - margin - 1 - pt.x
	}
	switch {
	case pt.y < work.Top+margin:
		dy = work.Top + margin - pt.y
	case pt.y >= work.Bottom-margin:
		dy = work.Bottom - margin - 1 - pt.y
	}
	return dx, dy
}

// restoreMovedWindow는 화면 안으로 옮긴 채팅 창을 원래 자리로 되돌릴지 정한다. 보내기에 성공했거나
// 아무것도 붙여넣지 않았으면 되돌린다. 붙여넣은 뒤 멈췄으면 입력란을 확인할 수 있게 그대로 둔다.
func restoreMovedWindow(err error, pasted bool) bool {
	return err == nil || !pasted
}

// shiftAwayFrom은 지점 pt를 가리는 창 영역 cover의 위(자리가 없으면 아래)로 margin만큼 떨어뜨리려면 세로로
// 얼마나 옮겨야 하는지 돌려준다. 옮긴 자리도 작업 영역 work 안쪽 margin 안이어야 한다. 자리가 없으면 false다.
func shiftAwayFrom(pt point, cover, work win32.Rect, margin int32) (dy int32, ok bool) {
	if above := cover.Top - margin; above >= work.Top+margin {
		return above - pt.y, true
	}
	if below := cover.Bottom + margin; below < work.Bottom-margin {
		return below - pt.y, true
	}
	return 0, false
}

// moveIntoView는 창 hwnd(영역 rc)를 옮겨 화면 밖 지점 pt를 창이 가장 많이 걸친 모니터의 작업 영역 안에
// 들인다. 크기와 쌓임 순서는 그대로 둔다. 옮겼으면 true다.
func moveIntoView(hwnd uintptr, rc win32.Rect, pt point) bool {
	work, ok := win32.WorkAreaForRect(rc)
	if !ok {
		return false
	}
	dx, dy := shiftIntoView(pt, work, win32.ScaleDPI(offScreenMargin, win32.GetWindowDPI(hwnd)))
	if dx == 0 && dy == 0 {
		return false
	}
	return moveWindowTo(hwnd, win32.Rect{Left: rc.Left + dx, Top: rc.Top + dy, Right: rc.Right + dx, Bottom: rc.Bottom + dy})
}

// moveWindowTo는 창 hwnd의 왼쪽 위를 r의 왼쪽 위로 옮긴다. 크기·쌓임 순서·활성 상태는 바꾸지 않는다.
func moveWindowTo(hwnd uintptr, r win32.Rect) bool {
	ok, _, _ := procSetWindowPos.Call(hwnd, 0, uintptr(int64(r.Left)), uintptr(int64(r.Top)), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
	return ok != 0
}

// savedClipboard는 붙여넣기 전에 사용자가 클립보드에 두었던 글이다.
type savedClipboard struct {
	text string
	ok   bool
}

// clipRestore는 원래 클립보드 글을 늦게 되돌리기 위한 대기 상태다. 되돌리기 전에 다음 전송이
// 시작되면 그 전송이 원래 글을 넘겨받고, gen이 바뀌어 앞서 걸어 둔 타이머는 아무것도 하지 않는다.
var clipRestore struct {
	mu      sync.Mutex
	pending bool
	gen     uint64
	text    string
	seq     uintptr
	owner   uintptr
	due     time.Time
}

func clipboardSequence() uintptr {
	n, _, _ := procGetClipboardSeqNumber.Call()
	return n
}

// beginClipboardSession은 붙여넣기 전에 되돌릴 클립보드 글을 정한다.
func beginClipboardSession(owner uintptr) savedClipboard {
	clipRestore.mu.Lock()
	defer clipRestore.mu.Unlock()
	clipRestore.gen++
	if clipRestore.pending {
		clipRestore.pending = false
		// 앞 전송이 남긴 글이 그대로면, 아직 되돌리지 못한 사용자의 원래 글을 이어받는다.
		if clipboardSequence() == clipRestore.seq {
			return savedClipboard{text: clipRestore.text, ok: true}
		}
	}
	text, ok := readClipboardText(owner)
	return savedClipboard{text: text, ok: ok}
}

// endClipboardSession은 원래 글을 clipboardRestoreDelay 뒤에 되돌리도록 예약한다.
func endClipboardSession(owner uintptr, saved savedClipboard) {
	if !saved.ok {
		return
	}
	clipRestore.mu.Lock()
	defer clipRestore.mu.Unlock()
	clipRestore.gen++
	gen := clipRestore.gen
	clipRestore.pending = true
	clipRestore.text = saved.text
	clipRestore.seq = clipboardSequence()
	clipRestore.owner = owner
	clipRestore.due = time.Now().Add(clipboardRestoreDelay)
	time.AfterFunc(clipboardRestoreDelay, func() { restorePendingClipboard(gen) })
}

// flushClipboardRestore는 앱을 닫을 때 남은 복구를 처리한다. 예약 시각까지 기다린 뒤 되돌려,
// 종료 때문에 원래 글을 잃지 않게 한다. 기다리는 시간은 clipboardRestoreDelay를 넘지 않는다.
func flushClipboardRestore() {
	clipRestore.mu.Lock()
	pending, gen, wait := clipRestore.pending, clipRestore.gen, time.Until(clipRestore.due)
	clipRestore.mu.Unlock()
	if !pending {
		return
	}
	if wait > 0 {
		time.Sleep(min(wait, clipboardRestoreDelay))
	}
	restorePendingClipboard(gen)
}

// restorePendingClipboard는 예약된 복구를 실행한다. 그사이 사용자가 다른 것을 복사했으면
// 클립보드를 그대로 둔다.
func restorePendingClipboard(gen uint64) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	clipRestore.mu.Lock()
	defer clipRestore.mu.Unlock()
	if !clipRestore.pending || clipRestore.gen != gen {
		return
	}
	clipRestore.pending = false
	if clipboardSequence() != clipRestore.seq {
		return
	}
	if err := setClipboardUnicodeText(clipRestore.owner, clipRestore.text); err != nil {
		log.Printf("[aichat] 원래 클립보드 글을 되돌리지 못했다: %v", err)
	}
}

// markClipboardPrivate는 열린 클립보드에 ExcludeClipboardContentFromMonitorProcessing 형식을 더해
// 붙여넣기용 이미지와 글이 클립보드 기록과 클라우드 동기화에 남지 않게 한다.
// 클립보드가 열린 상태에서 EmptyClipboard 뒤에 부른다.
func markClipboardPrivate() {
	name, _ := syscall.UTF16PtrFromString("ExcludeClipboardContentFromMonitorProcessing")
	cf, _, _ := procRegisterClipboardFmtW.Call(uintptr(unsafe.Pointer(name)))
	if cf == 0 {
		return
	}
	h, err := allocGlobalBytes([]byte{0, 0, 0, 0})
	if err != nil {
		return
	}
	if r, _, _ := procSetClipboardData.Call(cf, h); r == 0 {
		procGlobalFree.Call(h)
	}
}

func imagePasteWait(pngLen int) time.Duration {
	d := imagePasteDelay + time.Duration(float64(imagePastePerMB)*float64(pngLen)/(1024*1024))
	if d > imagePasteMaxDelay {
		d = imagePasteMaxDelay
	}
	return d
}

// isForeground는 target(또는 그 자식 창)이 맨 앞 창인지 알려 준다.
func isForeground(target uintptr) bool {
	fg, _, _ := procGetForegroundWindow.Call()
	return fg != 0 && (fg == target || rootWindow(fg) == target)
}

// ensureForeground는 target을 활성화하고 Windows가 맨 앞 창으로 보고할 때까지 기다린다.
// SetForegroundWindow가 거부되면 먼저 합성 Alt 키 입력을 보낸다. Windows는 마지막 입력 이벤트를
// 만든 프로세스에 맨 앞 창을 바꾸는 것을 허용하기 때문이다.
func ensureForeground(target uintptr, timeout time.Duration) bool {
	return bringToForeground(target, timeout, true)
}

// bringToForeground는 ensureForeground와 같다. altFallback이 거짓이면 합성 Alt 키를 보내지 않는다.
// Alt 키는 지금 맨 앞 창이 받으므로, 채팅 앱에서 입력창으로 돌아올 때 보내면 앱의 메뉴 막대가 열릴 수 있다.
func bringToForeground(target uintptr, timeout time.Duration, altFallback bool) bool {
	deadline := time.Now().Add(timeout)
	for attempt := 0; ; attempt++ {
		if isForeground(target) {
			return true
		}
		if iconic, _, _ := procIsIconic.Call(target); iconic != 0 {
			procShowWindow.Call(target, swRestore)
			time.Sleep(120 * time.Millisecond)
		}
		if attempt > 0 && altFallback {
			sendAltTap()
		}
		// 현재 맨 앞 창의 스레드와 입력 상태를 공유하면, 이 스레드가 맨 앞 창을 소유하지 않아도
		// SetForegroundWindow가 성공한다.
		fg, _, _ := procGetForegroundWindow.Call()
		curTID, _, _ := procGetCurrentThreadId.Call()
		fgTID, _, _ := procGetWindowThreadProcessId.Call(fg, 0)
		attached := false
		if fg != 0 && fgTID != 0 && fgTID != curTID {
			r, _, _ := procAttachThreadInput.Call(curTID, fgTID, 1)
			attached = r != 0
		}
		procSetForegroundWindow.Call(target)
		procBringWindowToTop.Call(target)
		if attached {
			procAttachThreadInput.Call(curTID, fgTID, 0)
		}
		time.Sleep(60 * time.Millisecond)
		if isForeground(target) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// clickScreenPoint는 대상 창 hwnd의 화면 좌표 pt(채팅 입력란)를 클릭해 붙여넣는 내용이 입력란에
// 들어가게 한 뒤 마우스 커서를 원래 자리로 되돌린다. 그 지점이 다른 창에 가려져 있으면 클릭하지
// 않고 false를 돌려준다.
func clickScreenPoint(hwnd uintptr, pt point) bool {
	if !pointOnScreen(pt) {
		// 화면 밖 지점으로 커서를 옮기면 화면 가장자리에 멈춰 그 자리의 다른 창을 누르게 된다.
		log.Printf("[aichat] 대상 입력 위치가 화면 밖이라 누르지 않는다")
		return false
	}
	if rootWindowFromPoint(pt) != hwnd {
		log.Printf("[aichat] 대상 입력 위치가 다른 창에 가려져 있어 붙여넣지 않는다")
		return false
	}
	var orig point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&orig)))
	procSetCursorPos.Call(uintptr(int64(pt.x)), uintptr(int64(pt.y)))
	time.Sleep(20 * time.Millisecond)
	inputs := [2]mouseInputStruct{
		{typ: inputMouse, mi: mouseInput{dwFlags: mouseeventfLeftDown}},
		{typ: inputMouse, mi: mouseInput{dwFlags: mouseeventfLeftUp}},
	}
	procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	time.Sleep(30 * time.Millisecond)
	procSetCursorPos.Call(uintptr(int64(orig.x)), uintptr(int64(orig.y)))
	return true
}

func waitModifiersReleased(maxWait time.Duration) {
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		ctrl, _, _ := procGetAsyncKeyState.Call(vkControl)
		shift, _, _ := procGetAsyncKeyState.Call(vkShift)
		alt, _, _ := procGetAsyncKeyState.Call(vkMenu)
		if (uint16(ctrl)&0x8000) == 0 && (uint16(shift)&0x8000) == 0 && (uint16(alt)&0x8000) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func sendKeys(inputs []inputStruct) {
	if len(inputs) == 0 {
		return
	}
	procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
}

func sendCtrlV() {
	sendKeys([]inputStruct{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkControl}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkKeyV}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkKeyV, dwFlags: keyeventfKeyUp}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkControl, dwFlags: keyeventfKeyUp}},
	})
}

func sendEnter() {
	sendKeys([]inputStruct{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkReturn}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkReturn, dwFlags: keyeventfKeyUp}},
	})
}

func sendAltTap() {
	sendKeys([]inputStruct{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkMenu}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkMenu, dwFlags: keyeventfKeyUp}},
	})
}

func openClipboardWithRetry(owner uintptr) error {
	for i := 0; i < 20; i++ {
		ok, _, _ := procOpenClipboard.Call(owner)
		if ok != 0 {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return errors.New("clipboard is busy")
}

func allocGlobalBytes(data []byte) (uintptr, error) {
	size := len(data)
	if size == 0 {
		size = 1
	}
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, uintptr(size))
	if hMem == 0 {
		return 0, fmt.Errorf("GlobalAlloc(%d) failed: %v", size, err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return 0, fmt.Errorf("GlobalLock failed: %v", err)
	}
	copy(unsafe.Slice((*byte)(cPtr(ptr)), size), data)
	procGlobalUnlock.Call(hMem)
	return hMem, nil
}

// readClipboardText는 붙여넣은 뒤 되돌릴 수 있도록 현재 클립보드의 CF_UNICODETEXT 내용을
// 읽는다. 글이 아닌 클립보드 내용(예: 이미지)은 되돌릴 수 없다.
func readClipboardText(owner uintptr) (string, bool) {
	if avail, _, _ := procIsClipboardFormatAvail.Call(cfUnicodeText); avail == 0 {
		return "", false
	}
	if err := openClipboardWithRetry(owner); err != nil {
		return "", false
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", false
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	n := int(size / 2)
	if n <= 0 {
		return "", false
	}
	u := unsafe.Slice((*uint16)(cPtr(ptr)), n)
	return syscall.UTF16ToString(u), true
}

// encodeClipboardDIB는 이미지를 24비트 bottom-up CF_DIB 블록(BITMAPINFOHEADER + 픽셀)으로 바꾼다.
func encodeClipboardDIB(img image.Image) ([]byte, error) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty PNG image")
	}
	rowStride := (w*3 + 3) &^ 3
	imgBytes := rowStride * h
	const headerSize = 40
	dib := make([]byte, headerSize+imgBytes)
	binary.LittleEndian.PutUint32(dib[0:4], headerSize)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(w))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(h))
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 24)
	binary.LittleEndian.PutUint32(dib[16:20], biRGB)
	binary.LittleEndian.PutUint32(dib[20:24], uint32(imgBytes))

	pixDst := dib[headerSize:]
	switch src := img.(type) {
	case *image.NRGBA:
		// 뷰어가 내보내는 이미지(불투명 NRGBA)용 빠른 경로다. At() 대신 바이트에 직접 접근한다.
		for y := 0; y < h; y++ {
			srcRow := src.Pix[(h-1-y)*src.Stride:]
			dstRow := pixDst[y*rowStride:]
			for x := 0; x < w; x++ {
				dstRow[x*3+0] = srcRow[x*4+2]
				dstRow[x*3+1] = srcRow[x*4+1]
				dstRow[x*3+2] = srcRow[x*4+0]
			}
		}
	case *image.RGBA:
		for y := 0; y < h; y++ {
			srcRow := src.Pix[(h-1-y)*src.Stride:]
			dstRow := pixDst[y*rowStride:]
			for x := 0; x < w; x++ {
				dstRow[x*3+0] = srcRow[x*4+2]
				dstRow[x*3+1] = srcRow[x*4+1]
				dstRow[x*3+2] = srcRow[x*4+0]
			}
		}
	default:
		for y := 0; y < h; y++ {
			srcY := bounds.Min.Y + (h - 1 - y)
			dstRow := y * rowStride
			for x := 0; x < w; x++ {
				r, g, b, _ := img.At(bounds.Min.X+x, srcY).RGBA()
				di := dstRow + x*3
				pixDst[di+0] = uint8(b >> 8)
				pixDst[di+1] = uint8(g >> 8)
				pixDst[di+2] = uint8(r >> 8)
			}
		}
	}
	return dib, nil
}

// setClipboardImageFromPNG는 무손실 "PNG"와 범용 24비트 CF_DIB를 모두 클립보드에 올린다.
func setClipboardImageFromPNG(owner uintptr, pngBytes []byte) error {
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return err
	}
	dib, err := encodeClipboardDIB(img)
	if err != nil {
		return err
	}

	hDIB, err := allocGlobalBytes(dib)
	if err != nil {
		return err
	}
	hPNG, err := allocGlobalBytes(pngBytes)
	if err != nil {
		procGlobalFree.Call(hDIB)
		return err
	}

	if err := openClipboardWithRetry(owner); err != nil {
		procGlobalFree.Call(hDIB)
		procGlobalFree.Call(hPNG)
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	markClipboardPrivate()

	pngFmtName, _ := syscall.UTF16PtrFromString("PNG")
	cfPNG, _, _ := procRegisterClipboardFmtW.Call(uintptr(unsafe.Pointer(pngFmtName)))
	if cfPNG != 0 {
		if r, _, _ := procSetClipboardData.Call(cfPNG, hPNG); r == 0 {
			procGlobalFree.Call(hPNG)
		}
	} else {
		procGlobalFree.Call(hPNG)
	}

	if r, _, err := procSetClipboardData.Call(cfDIB, hDIB); r == 0 {
		procGlobalFree.Call(hDIB)
		return fmt.Errorf("SetClipboardData(CF_DIB) failed: %v", err)
	}
	return nil
}

// buildDropFilesBuffer는 Windows CF_HDROP용 DROPFILES 버퍼(20바이트 헤더 + 널 두 개로 끝나는
// UTF-16 경로)를 만든다.
func buildDropFilesBuffer(paths []string) []byte {
	var utf16Data []uint16
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		utf16Data = append(utf16Data, syscall.StringToUTF16(p)...)
	}
	utf16Data = append(utf16Data, 0) // 마지막 이중 널 종결자

	const dropFilesSize = 20
	buf := make([]byte, dropFilesSize+len(utf16Data)*2)
	binary.LittleEndian.PutUint32(buf[0:4], dropFilesSize) // pFiles 오프셋
	binary.LittleEndian.PutUint32(buf[16:20], 1)           // fWide = TRUE (UTF-16)
	for i, u := range utf16Data {
		binary.LittleEndian.PutUint16(buf[dropFilesSize+i*2:dropFilesSize+i*2+2], u)
	}
	return buf
}

func setClipboardFileDrop(owner uintptr, paths []string) error {
	data := buildDropFilesBuffer(paths)
	hMem, err := allocGlobalBytes(data)
	if err != nil {
		return err
	}
	if err := openClipboardWithRetry(owner); err != nil {
		procGlobalFree.Call(hMem)
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	markClipboardPrivate()
	if r, _, err := procSetClipboardData.Call(cfHDrop, hMem); r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData(CF_HDROP) failed: %v", err)
	}
	return nil
}

func setClipboardUnicodeText(owner uintptr, text string) error {
	u := syscall.StringToUTF16(text)
	raw := make([]byte, len(u)*2)
	for i, ch := range u {
		binary.LittleEndian.PutUint16(raw[i*2:i*2+2], ch)
	}
	hMem, err := allocGlobalBytes(raw)
	if err != nil {
		return err
	}
	if err := openClipboardWithRetry(owner); err != nil {
		procGlobalFree.Call(hMem)
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	markClipboardPrivate()
	if r, _, err := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData(CF_UNICODETEXT) failed: %v", err)
	}
	return nil
}
