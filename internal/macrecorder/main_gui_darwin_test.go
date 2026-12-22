//go:build darwin && guitest

package macrecorder

import (
	"testing"

	"github.com/IceWaterThermos/CaptureAndSend/internal/macguitest"
)

func TestMain(m *testing.M) {
	macguitest.Main(m)
}
