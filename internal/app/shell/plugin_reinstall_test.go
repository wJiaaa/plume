// plugin_reinstall_test.go 守护外部插件在同一次运行内卸载后重装：协作停用位必须随真实启停状态解除，
// 否则重装的插件看似可用，派生会话却一直被拒绝。
package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turncollab "plume/internal/app/shell/turnctl/collab"
	pluginhost "plume/internal/plugin/host"
	pluginruntime "plume/internal/plugin/runtime"
)

// idleLauncher 声明启动能力可用但从不真正拉起进程：本用例只关心插件的启停状态。
type idleLauncher struct{}

func (idleLauncher) Available() bool { return true }
func (idleLauncher) Launch(context.Context, pluginhost.VerifiedImage, pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "not launched in reinstall test")
}

// writeReinstallPlugin 在本地插件目录写入一份清单与产物完整的最小插件。
func writeReinstallPlugin(t *testing.T, dir, id string) {
	t.Helper()
	target := runtime.GOOS + "-" + runtime.GOARCH
	artPath := "bin/" + target + "/plugin"
	if runtime.GOOS == "windows" {
		artPath += ".exe"
	}
	bin := []byte("reinstall-stub\n")
	full := filepath.Join(dir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatalf("mkdir plugin: %v", err)
	}
	if err := os.WriteFile(full, bin, 0o700); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	sum := sha256.Sum256(bin)
	raw, err := json.Marshal(pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         "1.0.0",
		DisplayName:     "Reinstall",
		Description:     "验证卸载后重装",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Artifacts: map[string]pluginapi.Artifact{
			target: {Path: artPath, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(bin))},
		},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func TestReinstalledPluginCanLaunchSessions(t *testing.T) {
	const id = "vendor.reinstall"
	h := newHarness(t)
	pluginRT := pluginruntime.NewWithConfig(pluginhost.Config{
		DataDir:          h.app.DataDir,
		Launcher:         idleLauncher{},
		InitialEnabledFn: func(string) bool { return true },
	}, h.app.RT.Dispatch)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	if err := h.app.initPluginUIManager(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("initPluginUIManager failed: %v", err)
	}

	ctx := context.Background()
	dir := filepath.Join(h.app.DataDir, "local-plugins", id)
	sync := func(step string, wantEnabled bool) {
		t.Helper()
		if err := pluginRT.RefreshAndSync(ctx); err != nil {
			t.Fatalf("%s：刷新插件目录失败: %v", step, err)
		}
		h.settle()
		if got := pluginRT.IsPluginEnabled(id); got != wantEnabled {
			t.Fatalf("%s：插件启用态应为 %v，实际 %v", step, wantEnabled, got)
		}
		if got := h.app.nativeCollab.IsModuleDisabled(id); got == wantEnabled {
			t.Fatalf("%s：协作停用位应为 %v，实际 %v", step, !wantEnabled, got)
		}
	}
	launch := func() (err error) {
		// 派生会话会等待主线程回执，必须离开主线程执行。
		h.runOffUI(func() {
			_, err = h.app.nativeCollab.Launch(ctx, turncollab.LaunchRequest{CallerOwner: id, Owner: id, Title: "重装后新建"})
		})
		return err
	}

	writeReinstallPlugin(t, dir, id)
	sync("首次安装", true)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove plugin: %v", err)
	}
	sync("卸载", false)
	if err := launch(); !errors.Is(err, turncollab.ErrPermissionDenied) {
		t.Fatalf("卸载后的插件不得再派生会话，err=%v", err)
	}
	writeReinstallPlugin(t, dir, id)
	sync("重装", true)
	if err := launch(); err != nil {
		t.Fatalf("重装后的插件应能派生会话: %v", err)
	}
}
