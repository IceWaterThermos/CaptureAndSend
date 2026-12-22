package main

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

// 잠금 파일을 잡고 있는 동안에는 두 번째 실행이 errAlreadyRunning을 받고, 앞 실행이 끝나면 다시 잡을 수 있다.
func TestAcquireSingleInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	first, err := acquireSingleInstance()
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if second, err := acquireSingleInstance(); !errors.Is(err, errAlreadyRunning) {
		_ = second.Close()
		t.Errorf("second run = %v, want errAlreadyRunning", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := acquireSingleInstance()
	if err != nil {
		t.Fatalf("run after the first one ended: %v", err)
	}
	_ = again.Close()
}

// kill 등으로 받은 종료 신호는 Quit 경로(quit)로 이어져야 한다. 신호를 받지 않으면 프로세스가 정리 없이 끝나
// 아직 쓰지 않은 캡처를 잃는다. 두 번째 신호는 기본 동작(바로 끝남)이라 테스트 프로세스가 끝나므로 보내지 않는다.
func TestQuitOnSignalCallsQuitOnce(t *testing.T) {
	quits := make(chan struct{}, 2)
	quitOnSignal(func() { quits <- struct{}{} })
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-quits:
	case <-time.After(3 * time.Second):
		t.Fatal("SIGTERM did not lead to quit; the app would end without saving pending captures")
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(quits); n != 0 {
		t.Fatalf("quit was called %d more times, want once", n)
	}
}
