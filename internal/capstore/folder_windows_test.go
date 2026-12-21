//go:build windows

package capstore

import "testing"

// 연결이 없는 확장자는 "앱 선택" 창(HKCR\Unknown)으로 풀리지만, 그것을 연결된 앱으로 보면 메모장으로
// 넘어가지 않고 선택 창이 뜬다. 레지스트리만 읽으므로 창은 뜨지 않는다.
func TestHasOpenAppIgnoresTheOpenWithDialog(t *testing.T) {
	if hasOpenApp(".captureagent-no-such-extension") {
		t.Fatal("an extension without an app counted as having one")
	}
	// Windows는 보통 아래 확장자 중 하나 이상을 여는 앱(메모장, 사진 앱, 브라우저)을 둔다. 하나도 없는 PC면 건너뛴다.
	for _, ext := range []string{".txt", ".png", ".htm"} {
		if hasOpenApp(ext) {
			return
		}
	}
	t.Skip("no app opens .txt, .png or .htm on this PC")
}
