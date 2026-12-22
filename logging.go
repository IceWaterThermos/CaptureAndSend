//go:build windows || darwin

package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
)

// bestEffortWriter는 쓰기를 그대로 전달하고 오류를 보고하지 않는다.
type bestEffortWriter struct{ w io.Writer }

func (b bestEffortWriter) Write(p []byte) (int, error) {
	_, _ = b.w.Write(p)
	return len(p), nil
}

// setupLogging은 로그를 logDir()의 captureagent.log에 쓴다. 파일이 2MB를 넘으면 지우고 새로 쓴다.
// console이면 stderr에도 쓴다. 돌려준 함수는 로그 파일을 닫는다.
func setupLogging(console bool) func() {
	logPath := filepath.Join(logDir(), "captureagent.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() > 2*1024*1024 {
		_ = os.Remove(logPath)
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return func() {}
	}
	if console {
		// 파일을 먼저 두고 stderr 오류는 무시한다. GUI 서브시스템 빌드에는 유효한 stderr가 없고,
		// io.MultiWriter는 처음 실패한 writer에서 멈추기 때문이다.
		log.SetOutput(io.MultiWriter(f, bestEffortWriter{os.Stderr}))
	} else {
		log.SetOutput(f)
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	return func() { _ = f.Close() }
}
