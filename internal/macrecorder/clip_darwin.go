package macrecorder

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/IceWaterThermos/CaptureAndSend/internal/recorder"
)

// Clip은 녹화를 마친 영상 하나다.
type Clip struct {
	ID         int
	FilePath   string
	CapturedAt time.Time
	Width      int // 영상의 픽셀 크기
	Height     int
	Duration   time.Duration
	Thumb      []byte // 첫 장면. 위 줄부터 놓인 Width×Height RGBA(알파 255)이고, 없을 수 있다
	Region     rect   // 녹화한 영역
	// Saved는 파일을 캡처 폴더로 옮겨 보관했는지 알려 준다. 보관한 클립은 카드를 닫아도 파일을 지우지 않는다. 옮기지
	// 못한 클립은 임시 녹화 폴더에 남아 카드를 닫을 때 지운다.
	Saved bool
}

// discardFile은 보관하지 않은 임시 클립 파일을 지운다. 보관한 파일은 그대로 둔다.
func (c *Clip) discardFile() {
	if !c.Saved {
		removeTempRecording(c.FilePath)
	}
}

// removeTempRecording은 임시 녹화 파일 path를 지운다. AVFoundation이 영상을 쓰는 동안 옆에 두는 중간 파일
// (<path>.sb-<임의 문자>)도 지운다. 중간 파일은 AVFoundation이 곧 지우지만, 앱이 먼저 끝나면 남는다.
func removeTempRecording(path string) {
	recorder.RemoveRecording(path)
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), filepath.Base(path)+".sb-") {
			recorder.RemoveRecording(filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
}
