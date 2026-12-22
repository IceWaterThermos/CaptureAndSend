//go:build windows

package aichat

import (
	"errors"
	"math"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/IceWaterThermos/CaptureAndSend/internal/win32"
)

// UI Automation으로 대상 앱의 채팅 입력란을 찾는다.
//
// 입력란을 지정할 때 그 칸의 접근성 정보(종류, 이름, 클래스)와 칸 안에서 누른 위치를 기억해 두고,
// 보낼 때마다 창 안에서 같은 칸을 다시 찾는다. 그래서 앱 안의 배치가 바뀌어(옆 패널을 열고 닫는
// 등) 입력란이 옮겨 가도 다시 지정하지 않아도 된다. 클릭한 뒤에는 키보드 포커스가 그 칸에 있는지
// 확인한 뒤에만 붙여넣는다. 접근성 정보를 주지 않는 앱은 저장한 창 기준 위치만 쓴다.
//
// Chromium 기반 앱(Claude, Antigravity, Codex)은 접근성 도구가 처음 물어볼 때 접근성 트리를 만든다.
// 그래서 첫 조회는 빈 요소를 돌려줄 수 있고, 잠깐 뒤 다시 물으면 실제 요소가 나온다.

const (
	uiaControlTypeComboBox = 50003
	uiaControlTypeEdit     = 50004
	uiaControlTypeDocument = 50030

	uiaControlTypePropertyID     = 30003
	uiaIsTextPatternPropertyID   = 30040
	uiaValueIsReadOnlyPropertyID = 30046

	treeScopeDescendants = 4

	coinitMultithreaded = 0x0
	rpcEChangedMode     = 0x80010106
	clsctxInprocServer  = 0x1

	vtI4   = 3
	vtBool = 11

	// uiaWarmup은 접근성 트리가 준비될 때까지 다시 묻는 최대 시간이다.
	uiaWarmup = 1200 * time.Millisecond
	// uiaParentSteps는 누른 지점의 요소에서 입력란을 찾아 위로 올라가는 최대 단계다.
	uiaParentSteps = 4
)

// IUIAutomation과 IUIAutomationElement 등의 vtable 순서(UIAutomationClient.h).
const (
	vtRelease = 2

	uaElementFromHandle      = 6
	uaElementFromPoint       = 7
	uaGetFocusedElement      = 8
	uaControlViewWalker      = 14
	uaCreatePropertyCondtion = 23

	elFindAll                  = 6
	elGetCurrentPropertyValue  = 10
	elCurrentControlType       = 21
	elCurrentName              = 23
	elCurrentIsKeyboardFocusbl = 27
	elCurrentClassName         = 30
	elCurrentIsOffscreen       = 38
	elCurrentBoundingRectangle = 43

	arrLength     = 3
	arrGetElement = 4

	walkerGetParent = 3
)

var (
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modOleAut32 = syscall.NewLazyDLL("oleaut32.dll")

	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procSysFreeString    = modOleAut32.NewProc("SysFreeString")
	procSysStringLen     = modOleAut32.NewProc("SysStringLen")

	clsidCUIAutomation = comGUID{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation   = comGUID{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}

	errUIAUnavailable = errors.New("UI Automation unavailable")
)

type comGUID struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

// comVariant는 64비트 Windows의 VARIANT와 같은 배치다(24바이트).
type comVariant struct {
	vt         uint16
	r1, r2, r3 uint16
	v1, v2     uintptr
}

// uiaElementInfo는 입력란 후보를 고르는 데 쓰는 요소 정보다.
type uiaElementInfo struct {
	ControlType int32
	Name        string
	ClassName   string
	Rect        win32.Rect
	Focusable   bool
	Offscreen   bool
	Editable    bool // 콤보 상자에서만 읽는다. 글을 직접 쓸 수 있는 콤보 상자인지다
}

// uiaClient는 한 스레드에서 쓰는 IUIAutomation 객체다. 만든 스레드에서만 쓰고 그 스레드에서 Close한다.
type uiaClient struct {
	ua     uintptr
	uninit bool
}

// comCall은 COM 객체 obj의 idx번째 메서드를 부른다. uintptrescapes는 호출하는 쪽이 uintptr로 바꿔 넘긴 변수를
// 힙에 두게 한다. 스택에 두면 호출 도중 스택이 옮겨졌을 때 COM이 옛 주소에 값을 쓴다.
//
//go:uintptrescapes
func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(cPtr(obj))
	fn := *(*uintptr)(cPtr(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, vtRelease)
	}
}

// newUIAClient는 이 스레드에서 COM을 시작하고 IUIAutomation을 만든다. 호출한 쪽은 OS 스레드를
// 고정해 둔 상태여야 한다.
func newUIAClient() (*uiaClient, error) {
	if procCoCreateInstance.Find() != nil {
		return nil, errUIAUnavailable
	}
	c := &uiaClient{}
	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	switch uint32(hr) {
	case 0, 1: // S_OK, S_FALSE: 짝을 맞춰 CoUninitialize를 불러야 한다
		c.uninit = true
	case rpcEChangedMode: // 이미 다른 방식으로 시작된 스레드다. 그대로 쓴다
	default:
		return nil, errUIAUnavailable
	}
	hr, _, _ = procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&c.ua)))
	if hr != 0 || c.ua == 0 {
		c.Close()
		return nil, errUIAUnavailable
	}
	return c, nil
}

func (c *uiaClient) Close() {
	if c == nil {
		return
	}
	comRelease(c.ua)
	c.ua = 0
	if c.uninit {
		procCoUninitialize.Call()
		c.uninit = false
	}
}

func bstrString(b uintptr) string {
	if b == 0 {
		return ""
	}
	n, _, _ := procSysStringLen.Call(b)
	s := syscall.UTF16ToString(unsafe.Slice((*uint16)(cPtr(b)), int(n)))
	procSysFreeString.Call(b)
	return s
}

func (c *uiaClient) info(el uintptr) uiaElementInfo {
	var in uiaElementInfo
	var ct, foc, off int32
	comCall(el, elCurrentControlType, uintptr(unsafe.Pointer(&ct)))
	comCall(el, elCurrentIsKeyboardFocusbl, uintptr(unsafe.Pointer(&foc)))
	comCall(el, elCurrentIsOffscreen, uintptr(unsafe.Pointer(&off)))
	var name, cls uintptr
	if comCall(el, elCurrentName, uintptr(unsafe.Pointer(&name))) == 0 {
		in.Name = bstrString(name)
	}
	if comCall(el, elCurrentClassName, uintptr(unsafe.Pointer(&cls))) == 0 {
		in.ClassName = bstrString(cls)
	}
	comCall(el, elCurrentBoundingRectangle, uintptr(unsafe.Pointer(&in.Rect)))
	in.ControlType, in.Focusable, in.Offscreen = ct, foc != 0, off != 0
	if ct == uiaControlTypeComboBox {
		in.Editable = c.takesText(el)
	}
	return in
}

// takesText는 콤보 상자에 글을 직접 쓸 수 있는지 알려 준다. Chromium은 고르기만 하는 목록의 값도 고칠 수 있다고
// 답하므로, 글을 쓰는 칸에만 있는 글 패턴(TextPattern)도 함께 확인한다.
func (c *uiaClient) takesText(el uintptr) bool {
	readOnly, known := c.boolProperty(el, uiaValueIsReadOnlyPropertyID)
	hasText, _ := c.boolProperty(el, uiaIsTextPatternPropertyID)
	return comboTakesText(readOnly, known, hasText)
}

// comboTakesText는 takesText의 판정이다. known은 값이 읽기 전용인지를 읽었는지다.
func comboTakesText(readOnly, known, hasText bool) bool {
	return known && !readOnly && hasText
}

// boolProperty는 요소의 참·거짓 속성 id를 읽는다. 읽지 못하면 ok가 거짓이다.
func (c *uiaClient) boolProperty(el uintptr, id int) (value, ok bool) {
	var v comVariant
	if comCall(el, elGetCurrentPropertyValue, uintptr(id), uintptr(unsafe.Pointer(&v))) != 0 || v.vt != vtBool {
		return false, false
	}
	return uint16(v.v1) != 0, true
}

// elementFromPoint는 화면 좌표 pt의 요소를 돌려준다. POINT는 8바이트라 값 하나로 넘긴다.
func (c *uiaClient) elementFromPoint(pt point) uintptr {
	var el uintptr
	if comCall(c.ua, uaElementFromPoint, uintptr(uint32(pt.x))|uintptr(uint32(pt.y))<<32, uintptr(unsafe.Pointer(&el))) != 0 {
		return 0
	}
	return el
}

func (c *uiaClient) focusedInfo() (uiaElementInfo, bool) {
	var el uintptr
	if comCall(c.ua, uaGetFocusedElement, uintptr(unsafe.Pointer(&el))) != 0 || el == 0 {
		return uiaElementInfo{}, false
	}
	defer comRelease(el)
	return c.info(el), true
}

// inputAtPoint는 pt의 요소부터 위로 올라가며 처음 만나는 입력란 후보의 정보를 돌려준다.
func (c *uiaClient) inputAtPoint(pt point) (uiaElementInfo, bool) {
	el := c.elementFromPoint(pt)
	if el == 0 {
		return uiaElementInfo{}, false
	}
	var walker uintptr
	comCall(c.ua, uaControlViewWalker, uintptr(unsafe.Pointer(&walker)))
	defer comRelease(walker)
	for step := 0; ; step++ {
		in := c.info(el)
		if isInputCandidate(in) {
			comRelease(el)
			return in, true
		}
		var parent uintptr
		if step >= uiaParentSteps || walker == 0 || comCall(walker, walkerGetParent, el, uintptr(unsafe.Pointer(&parent))) != 0 || parent == 0 {
			comRelease(el)
			return uiaElementInfo{}, false
		}
		comRelease(el)
		el = parent
	}
}

// maxInputCandidates는 findInputs가 읽는 요소 수의 상한이다. 글 상자가 아주 많은 화면에서 조회가 끝없이 길어지는
// 것을 막는다.
const maxInputCandidates = 256

// findInputs는 창 hwnd 안에서 종류가 controlType인 요소를 돌려준다. 어느 것이 저장된 입력란인지는 chooseInput이
// 가린다. 클래스로 미리 거르지 않는다. 포커스를 받아 클래스에 토큰이 붙은 칸(ProseMirror-focused 등)이 빠지기
// 때문이다.
func (c *uiaClient) findInputs(hwnd uintptr, controlType int32) []uiaElementInfo {
	var root uintptr
	if comCall(c.ua, uaElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root))) != 0 || root == 0 {
		return nil
	}
	defer comRelease(root)
	cond := c.propertyCondition(uiaControlTypePropertyID, comVariant{vt: vtI4, v1: uintptr(uint32(controlType))})
	if cond == 0 {
		return nil
	}
	defer comRelease(cond)
	var arr uintptr
	if comCall(root, elFindAll, treeScopeDescendants, cond, uintptr(unsafe.Pointer(&arr))) != 0 || arr == 0 {
		return nil
	}
	defer comRelease(arr)
	var n int32
	comCall(arr, arrLength, uintptr(unsafe.Pointer(&n)))
	out := make([]uiaElementInfo, 0, n)
	for i := int32(0); i < n && i < maxInputCandidates; i++ {
		var el uintptr
		if comCall(arr, arrGetElement, uintptr(i), uintptr(unsafe.Pointer(&el))) == 0 && el != 0 {
			out = append(out, c.info(el))
			comRelease(el)
		}
	}
	return out
}

// propertyCondition은 CreatePropertyCondition을 부른다. VARIANT는 8바이트보다 커서 x64 호출 규약에
// 따라 복사본의 주소로 넘긴다.
func (c *uiaClient) propertyCondition(id int, v comVariant) uintptr {
	var cond uintptr
	if comCall(c.ua, uaCreatePropertyCondtion, uintptr(id), uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&cond))) != 0 {
		return 0
	}
	return cond
}

// ---- 판단 규칙(창 없이 테스트한다) ----

// isInputCandidate는 요소가 글을 받는 입력란인지 알려 준다. 입력하는 동안 목록을 띄우는 입력란은 콤보 상자로
// 나온다(Antigravity의 "Message input"). 고르기만 하는 콤보 상자는 글을 받지 않으므로 뺀다.
func isInputCandidate(in uiaElementInfo) bool {
	if !in.Focusable || in.Rect.Width() <= 0 || in.Rect.Height() <= 0 {
		return false
	}
	switch in.ControlType {
	case uiaControlTypeEdit, uiaControlTypeDocument:
		return true
	case uiaControlTypeComboBox:
		return in.Editable
	}
	return false
}

// inputIdentity는 입력란 후보에서 다시 찾을 때 쓸 정체를 만든다. 이름도 클래스도 없으면 다른
// 칸과 구별할 수 없으므로 ok가 false다.
func inputIdentity(in uiaElementInfo) (InputPoint, bool) {
	if !isInputCandidate(in) || (in.Name == "" && in.ClassName == "") {
		return InputPoint{}, false
	}
	return InputPoint{ControlType: in.ControlType, Name: in.Name, ClassName: in.ClassName}, true
}

// matchesInput은 요소가 저장된 입력란과 같은 종류의 칸인지 알려 준다. 클래스는 포커스 상태를 나타내는 토큰을
// 빼고 비교한다(sameClass). 이름은 클래스가 없을 때만 비교한다. 안내 글을 이름으로 내주는 앱에서는 화면 상태에
// 따라 이름이 바뀌기 때문이다(Codex의 "무엇이든 요청하세요"와 "Codex와 함께 작업하세요").
func matchesInput(in uiaElementInfo, p InputPoint) bool {
	if !p.HasElement() || in.ControlType != p.ControlType || !sameClass(in.ClassName, p.ClassName) {
		return false
	}
	return in.Name == p.Name || len(classTokens(p.ClassName)) > 0
}

// classTokens는 클래스에서 "focus"가 들어간 토큰을 뺀 집합이다.
func classTokens(s string) map[string]bool {
	set := map[string]bool{}
	for _, t := range strings.Fields(s) {
		if !strings.Contains(strings.ToLower(t), "focus") {
			set[t] = true
		}
	}
	return set
}

// sameClass는 두 클래스 문자열이 같은 칸을 가리키는지 알려 준다. 웹 기반 앱의 클래스는 HTML class
// 속성이라, 포커스를 받으면 "ProseMirror-focused" 같은 토큰이 붙었다 떨어질 수 있다. 그래서 "focus"가
// 들어간 토큰을 빼고, 남은 토큰의 집합이 같은지 본다. 순서는 따지지 않는다.
func sameClass(a, b string) bool {
	if a == b {
		return true
	}
	sa, sb := classTokens(a), classTokens(b)
	if len(sa) != len(sb) {
		return false
	}
	for t := range sa {
		if !sb[t] {
			return false
		}
	}
	return true
}

// isTerminalInput은 요소가 앱 안의 터미널 입력칸인지 알려 준다. Claude 앱과 Antigravity(VS Code 기반)의
// 터미널은 xterm.js이며, 키 입력을 받는 칸은 "xterm-helper-textarea" 클래스의 글 상자다. 이 칸에
// 붙여넣고 Enter를 누르면 글이 명령으로 실행되므로 입력란으로 받지 않는다. 이름은 앱의 표시 언어를
// 따르므로("Terminal input", "터미널 입력") 클래스로 먼저 가린다.
func isTerminalInput(name, className string) bool {
	for _, t := range strings.Fields(className) {
		if strings.EqualFold(t, "xterm-helper-textarea") {
			return true
		}
	}
	switch n := strings.TrimSpace(name); {
	case strings.EqualFold(n, "Terminal input"), n == "터미널 입력":
		return true
	}
	return false
}

// relativeInRect는 rect 안에서 pt의 상대 위치(0~1)다.
func relativeInRect(rect win32.Rect, pt point) (float64, float64) {
	if rect.Width() <= 0 || rect.Height() <= 0 {
		return 0.5, 0.5
	}
	return clamp01(float64(pt.x-rect.Left) / float64(rect.Width())), clamp01(float64(pt.y-rect.Top) / float64(rect.Height()))
}

// clickPointInRect는 rect 안의 상대 위치(relX, relY)를 화면 좌표로 바꾼다. 가장자리 2px 안쪽으로 둔다.
func clickPointInRect(rect win32.Rect, relX, relY float64) point {
	x := rect.Left + int32(math.Round(clamp01(relX)*float64(rect.Width())))
	y := rect.Top + int32(math.Round(clamp01(relY)*float64(rect.Height())))
	clampI := func(v, lo, hi int32) int32 {
		if hi < lo {
			return (lo + hi) / 2
		}
		return max(lo, min(v, hi))
	}
	return point{x: clampI(x, rect.Left+2, rect.Right-3), y: clampI(y, rect.Top+2, rect.Bottom-3)}
}

// chooseInput은 저장된 입력란과 같은 칸 중에서 화면에 보이고 창 안에 있는 칸을 고른다. 이름까지 같은 칸이
// 먼저이고, 여럿이면 저장된 위치(hint)에 가장 가까운 칸이다. 이름이 같은 칸이 없으면 hint가 놓인 칸을, 그것도
// 없으면 하나뿐인 칸을 고른다. 어느 칸인지 정할 수 없으면 -1이다.
func chooseInput(cands []uiaElementInfo, p InputPoint, window win32.Rect, hint point) int {
	best, bestD := -1, math.MaxFloat64
	renamed, renamedAtHint, renamedCount := -1, -1, 0
	for i, in := range cands {
		if !matchesInput(in, p) || in.Offscreen || in.Rect.Width() <= 0 || in.Rect.Height() <= 0 {
			continue
		}
		c := clickPointInRect(in.Rect, p.RelX, p.RelY)
		if c.x <= window.Left || c.x >= window.Right-1 || c.y <= window.Top || c.y >= window.Bottom-1 {
			continue
		}
		if in.Name != p.Name {
			renamed = i
			renamedCount++
			if rectHas(in.Rect, hint) {
				renamedAtHint = i
			}
			continue
		}
		dx, dy := float64(c.x-hint.x), float64(c.y-hint.y)
		if d := dx*dx + dy*dy; d < bestD {
			best, bestD = i, d
		}
	}
	switch {
	case best >= 0:
		return best
	case renamedAtHint >= 0:
		return renamedAtHint
	case renamedCount == 1:
		return renamed
	}
	return -1
}

// isClickedInput은 포커스를 받은 요소가 pt를 눌러 고른 저장된 입력란인지 알려 준다. 종류와 클래스가 같은 다른 칸을
// 거르도록, 이름이 저장된 이름과 다르면 누른 지점이 그 칸 안에 있어야 한다.
func isClickedInput(in uiaElementInfo, p InputPoint, pt point) bool {
	return matchesInput(in, p) && (in.Name == p.Name || rectHas(in.Rect, pt))
}

func rectHas(r win32.Rect, pt point) bool {
	return pt.x >= r.Left && pt.x < r.Right && pt.y >= r.Top && pt.y < r.Bottom
}

// ---- 지정할 때와 보낼 때 ----

// captureInputElement는 사용자가 누른 지점 pt의 입력란 정체와 그 칸 안의 누른 위치를 읽는다. 별도
// OS 스레드에서 읽고 최대 timeout까지 기다린다. 읽지 못하면 ok가 false이며, 그때는 위치만 쓴다.
func captureInputElement(pt point, timeout time.Duration) (InputPoint, bool) {
	type result struct {
		p  InputPoint
		ok bool
	}
	ch := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		c, err := newUIAClient()
		if err != nil {
			ch <- result{}
			return
		}
		defer c.Close()
		deadline := time.Now().Add(uiaWarmup)
		for {
			if in, ok := c.inputAtPoint(pt); ok {
				if p, ok := inputIdentity(in); ok {
					p.RelX, p.RelY = relativeInRect(in.Rect, pt)
					ch <- result{p, true}
					return
				}
			}
			if time.Now().After(deadline) {
				ch <- result{}
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	}()
	select {
	case r := <-ch:
		return r.p, r.ok
	case <-time.After(timeout):
		return InputPoint{}, false
	}
}

// locateInputBox는 보낼 때 누를 지점을 정한다. 저장된 입력란 정체가 있으면 창 안에서 그 칸을 찾아
// 칸 안의 저장된 위치를 쓰고, 찾지 못하면 창 기준 위치(fallback)를 쓴다. tracked는 칸을 찾았는지다.
func locateInputBox(c *uiaClient, hwnd uintptr, p InputPoint, window win32.Rect, fallback point) (pt point, tracked bool) {
	if c == nil || !p.HasElement() {
		return fallback, false
	}
	deadline := time.Now().Add(uiaWarmup)
	for {
		// 빠른 길: 저장된 위치에 그 칸이 그대로 있다. 이름이 바뀌었으면 창 안의 다른 칸과 견주어 고른다.
		if in, ok := c.inputAtPoint(fallback); ok && in.Name == p.Name && matchesInput(in, p) {
			return clickPointInRect(in.Rect, p.RelX, p.RelY), true
		}
		cands := c.findInputs(hwnd, p.ControlType)
		if i := chooseInput(cands, p, window, fallback); i >= 0 {
			return clickPointInRect(cands[i].Rect, p.RelX, p.RelY), true
		}
		if time.Now().After(deadline) {
			return fallback, false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// waitInputFocused는 키보드 포커스가 pt를 눌러 고른 입력란에 갈 때까지 최대 wait 동안 기다리고, 포커스를 받은
// 칸의 정보를 돌려준다.
func waitInputFocused(c *uiaClient, p InputPoint, pt point, wait time.Duration) (uiaElementInfo, bool) {
	deadline := time.Now().Add(wait)
	for {
		if in, ok := c.focusedInfo(); ok && isClickedInput(in, p, pt) {
			return in, true
		}
		if time.Now().After(deadline) {
			return uiaElementInfo{}, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// inputStillFocused는 붙여넣은 뒤에도 포커스가 붙여넣기를 시작한 칸 before에 있는지 알려 준다.
func inputStillFocused(c *uiaClient, p InputPoint, before uiaElementInfo) bool {
	in, ok := c.focusedInfo()
	return ok && isSameInput(in, p, before)
}

// isSameInput은 in이 붙여넣기를 시작한 칸 before와 같은 칸인지 알려 준다. 붙여넣으면 칸이 커지고 안내 글(이름)도
// 바뀔 수 있으므로, 이름이 다르면 before가 있던 자리와 겹치는지 본다.
func isSameInput(in uiaElementInfo, p InputPoint, before uiaElementInfo) bool {
	if !matchesInput(in, p) {
		return false
	}
	a, b := in.Rect, before.Rect
	return in.Name == before.Name || (a.Left < b.Right && b.Left < a.Right && a.Top < b.Bottom && b.Top < a.Bottom)
}

// spotReadWait는 위치만 저장된 입력란의 칸 정보를 보낼 때 다시 묻는 최대 시간이다. 칸을 주지 않는
// 앱에서는 보낼 때마다 이만큼 늦어지므로 짧게 둔다.
const spotReadWait = 450 * time.Millisecond

// inputAtPointWithin은 pt의 입력란 후보를 최대 wait 동안 150ms 간격으로 다시 묻는다.
func inputAtPointWithin(c *uiaClient, pt point, wait time.Duration) (uiaElementInfo, bool) {
	deadline := time.Now().Add(wait)
	for {
		if in, ok := c.inputAtPoint(pt); ok {
			return in, true
		}
		if time.Now().After(deadline) {
			return uiaElementInfo{}, false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// focusedTerminal은 지금 키보드 포커스가 앱 안의 터미널 입력칸에 있는지 알려 준다.
func focusedTerminal(c *uiaClient) bool {
	if c == nil {
		return false
	}
	in, ok := c.focusedInfo()
	return ok && isTerminalInput(in.Name, in.ClassName)
}

// warmUpAccessibility는 창들에 UI Automation으로 한 번 물어 둔다. Chromium 기반 앱은 이때 접근성 트리를
// 만들기 시작하므로, 사용자가 입력란을 클릭할 즈음에는 그 칸의 정보를 바로 읽을 수 있다. 별도 OS
// 스레드에서 돌고 결과를 기다리지 않는다.
func warmUpAccessibility(hwnds []uintptr) {
	if len(hwnds) == 0 {
		return
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		c, err := newUIAClient()
		if err != nil {
			return
		}
		defer c.Close()
		for _, h := range hwnds {
			var root uintptr
			if comCall(c.ua, uaElementFromHandle, h, uintptr(unsafe.Pointer(&root))) == 0 && root != 0 {
				var name uintptr
				if comCall(root, elCurrentName, uintptr(unsafe.Pointer(&name))) == 0 {
					bstrString(name)
				}
				comRelease(root)
			}
		}
	}()
}
