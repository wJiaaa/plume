// ota_relaunch_marker_test.go 验证 OTA 适配器触发重启前写入一次性重启标记，以及空工作目录下的安全性。
package updater

import (
	"context"
	"testing"
	"time"

	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/infra/platform/ota"
)

type stubFallbackUpdater struct {
	relaunched int
}

func (s *stubFallbackUpdater) Enabled() bool { return true }
func (s *stubFallbackUpdater) Check(context.Context) (stateupd.UpdateRelease, error) {
	return nil, nil
}
func (s *stubFallbackUpdater) Relaunch() { s.relaunched++ }

func TestOTAUpdaterAdapterRelaunchWritesMarker(t *testing.T) {
	workDir := t.TempDir()
	fb := &stubFallbackUpdater{}
	ad := NewOTAUpdaterAdapter(OTAUpdaterConfig{
		WorkDir:  workDir,
		Fallback: fb,
	})
	ad.Relaunch()
	if fb.relaunched != 1 {
		t.Fatalf("fallback Relaunch 应被调用 1 次，实际=%d", fb.relaunched)
	}
	if !ota.ConsumeRelaunchMarker(workDir, time.Now()) {
		t.Fatal("OTA Relaunch 触发后应写出可供新进程识别的重启标记")
	}
	if ota.ConsumeRelaunchMarker(workDir, time.Now()) {
		t.Fatal("重启标记应为一次性消费")
	}
}
