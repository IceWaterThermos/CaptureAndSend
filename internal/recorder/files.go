package recorder

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// clipFileRe는 이 버전이 만드는 임시 녹화 파일 이름(clip_<번호>_<날짜>_<시각>.<밀리초>.mp4)만 맞춘다.
// 이전 버전의 clip_<날짜>_<시각>.mp4는 사용자가 보관 중일 수 있어 자동 정리 대상에서 뺀다. 맥에서 영상을 쓰는 동안
// 옆에 생기는 중간 파일(<이름>.mp4.sb-<임의 문자>)도 함께 맞춘다.
var clipFileRe = regexp.MustCompile(`(?i)^clip_\d+_\d{8}_\d{6}\.\d{3}\.mp4(\.sb-[0-9a-z-]+)?$`)

// ClipFileName은 클립 번호와 시작 시각으로 겹치지 않는 녹화 파일 이름을 만든다.
func ClipFileName(id int, t time.Time) string {
	return fmt.Sprintf("clip_%d_%s.mp4", id, t.Format("20060102_150405.000"))
}

func isClipFileName(name string) bool {
	return clipFileRe.MatchString(name)
}

// recordingsDirOverride는 녹화 폴더를 다른 곳으로 돌린다. 테스트가 앱의 실제 폴더를 건드리지 않게 쓴다.
var recordingsDirOverride string

// RecordingsDirPath는 임시 녹화 폴더의 경로를 폴더를 만들지 않고 돌려준다. Windows는
// %LOCALAPPDATA%\CaptureAgent\recordings, 맥은 ~/Library/Caches/CaptureAgent/recordings다.
func RecordingsDirPath() string {
	if recordingsDirOverride != "" {
		return recordingsDirOverride
	}
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "CaptureAgent", "recordings")
}

// CleanupStaleClips는 dir에 남은 이 앱의 녹화 파일을 지우고, 지운 개수를 돌려준다.
func CleanupStaleClips(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if e.IsDir() || !isClipFileName(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if err := os.Remove(path); err != nil {
			log.Printf("[recorder] 남은 녹화 파일을 지우지 못했다(%s): %v", path, err)
			continue
		}
		removed++
	}
	return removed
}

// RemoveRecording은 녹화 파일을 지운다. 파일이 없어도 오류가 아니다.
func RemoveRecording(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		log.Printf("[recorder] 녹화 파일을 지우지 못했다(%s): %v", path, err)
	}
}
