// ota_relaunch_marker_test.go 验证 OTA 适配器触发重启前写入一次性重启标记，以及空工作目录下的安全性。
package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
)

func TestOTAUpdaterAdapterRelaunchWritesMarker(t *testing.T) {
	workDir := t.TempDir()
	relaunched := 0
	ad := NewOTAUpdaterAdapter(OTAUpdaterConfig{
		WorkDir:    workDir,
		OnRelaunch: func() { relaunched++ },
	})
	ad.Relaunch()
	if relaunched != 1 {
		t.Fatalf("OnRelaunch 应被调用 1 次，实际=%d", relaunched)
	}
	if !ota.ConsumeRelaunchMarker(workDir, time.Now()) {
		t.Fatal("OTA Relaunch 触发后应写出可供新进程识别的重启标记")
	}
	if ota.ConsumeRelaunchMarker(workDir, time.Now()) {
		t.Fatal("重启标记应为一次性消费")
	}
}

func TestOTAUpdaterAdapterDisabledWithoutConfigOrVersion(t *testing.T) {
	unconfigured := NewOTAUpdaterAdapter(OTAUpdaterConfig{WorkDir: t.TempDir()})
	if unconfigured.Enabled() {
		t.Fatal("未配置 OTA Feed 与公钥时 Enabled 必须返回 false")
	}
	if _, err := unconfigured.CheckForChannel(context.Background(), "stable"); !errors.Is(err, mygo.ErrUpdatesDisabled) {
		t.Fatalf("未配置 OTA 时应返回 ErrUpdatesDisabled，实际=%v", err)
	}

	pub, _, _, _, err := ota.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair failed: %v", err)
	}
	noVersion := NewOTAUpdaterAdapter(OTAUpdaterConfig{
		FeedURL:   "https://example.com/update.json",
		PublicKey: pub,
		WorkDir:   t.TempDir(),
	})
	if !noVersion.Enabled() {
		t.Fatal("已配置有效 OTA Feed 与公钥时 Enabled 应返回 true")
	}
	if _, err := noVersion.CheckForChannel(context.Background(), "stable"); !errors.Is(err, mygo.ErrUpdatesDisabled) {
		t.Fatalf("未提供真实版本号且未打包时应返回 ErrUpdatesDisabled，实际=%v", err)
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
