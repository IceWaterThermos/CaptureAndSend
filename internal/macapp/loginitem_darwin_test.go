//go:build darwin && !guitest

// 화면 테스트(guitest)는 앱 번들 안에서 돌므로, 번들이 아닐 때의 동작은 이 빌드에서만 확인한다.

package macapp

import "testing"

// 앱 번들로 실행하지 않으면(go test의 실행 파일) 로그인 항목을 쓸 수 없고, 시스템의 로그인 항목을 건드리지 않는다.
func TestLoginItemOutsideBundle(t *testing.T) {
	a := New(Callbacks{}, nil)
	if got := a.LoginItem(); got != LoginItemUnavailable {
		t.Fatalf("LoginItem outside an app bundle = %d, want LoginItemUnavailable", got)
	}
	const want = "open at login needs CaptureAgent to run from its app bundle"
	for _, on := range []bool{true, false} {
		if err := a.SetLoginItem(on); err == nil || err.Error() != want {
			t.Errorf("SetLoginItem(%v) outside an app bundle = %v, want %q", on, err, want)
		}
	}
}
