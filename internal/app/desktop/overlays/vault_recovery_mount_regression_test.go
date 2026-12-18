// vault_recovery_mount_regression_test.go 验证「找回 v0.3.11 保存的密钥」说明弹窗挂在主窗常驻浮层：启动时设置没开也弹得出来，关掉后随即卸载。
// 之前它挂在只有设置打开才挂载的那组浮层里，启动时根本弹不出来。
package overlays

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func TestVaultRecoveryDialogShowsWithoutSettingsOpen(t *testing.T) {
	a := &state.App{Prefs: state.DefaultPreferences()}
	a.Prefs.ReduceMotion = "on"
	open := true
	const marker = "vault-recovery-dialog-marker"
	host := &Host{}
	host.Builders = &OverlayBuilders{
		IsVaultRecoveryOpen:      func() bool { return open },
		BuildVaultRecoveryDialog: func() { ui.Text(marker) },
	}
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		theme.With(theme.Compute(false, theme.AccentBlue, 0.5), func() {
			BuildGlobalOverlaysLive(a, host, nil)
		})
	}, 800, 600)
	t.Cleanup(tester.Close)
	tester.Frame()
	if a.Settings.SettingsOpen || !tester.HasText(marker) {
		t.Fatalf("设置没开时说明弹窗也应挂上，texts=%q", tester.Texts())
	}

	c.Post(func() {
		open = false
		a.Signals.Notify(kit.DomainOverlays)
	})
	tester.Frame()
	if tester.HasText(marker) {
		t.Fatal("弹窗关掉后应随即卸载")
	}
}
