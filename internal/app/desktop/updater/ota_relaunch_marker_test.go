// ota_relaunch_marker_test.go 验证 OTA 适配器触发重启前写入一次性重启标记，以及空工作目录下的安全性。
package updater

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/infra/locales"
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

// 旧进程没退、更新没装上的，下次启动说一句，只说一次。
func TestStartupTellsUserWhenLastSwapFailed(t *testing.T) {
	app, flush := newTestUpdaterApp(t, nil)
	var shown []string
	app.Host.PushPanelWindowToast = func(toast ui.Toast) bool {
		shown = append(shown, toast.Title)
		return true
	}
	workDir := filepath.Join(app.DataDir, "ota-cache")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(workDir, ".ota-swap-failed")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	CleanupOldFilesAsync(app)
	waitUntil(t, func() bool {
		flush()
		return len(shown) > 0
	})
	if len(shown) != 1 || shown[0] != locales.UpdaterSwapFailedToast() {
		t.Fatalf("提示不对：%q", shown)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("记号应已清掉：%v", err)
	}
}
