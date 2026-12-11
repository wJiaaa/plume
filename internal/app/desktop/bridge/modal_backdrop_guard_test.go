// modal_backdrop_guard_test.go 验证设置页关闭时遗留模型设置子弹窗不会锁死主窗模态遮罩判断。
package bridge_test

import (
	"testing"

	deskbridge "plume/internal/app/desktop/bridge"
	"plume/internal/app/state"
)

func TestClosedSettingsDoesNotLockMainModalBackdrop(t *testing.T) {
	a := &state.App{}
	h := &deskbridge.Host{
		HasSettingsChildOverlay: func() bool {
			return a.Settings.SettingsModels.FetchModal != nil
		},
	}
	a.Settings.SettingsOpen = false
	a.Settings.SettingsModels.OpenFetchModal("custom", []string{"m1"})
	if deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("设置页已关闭时，遗留的模型设置子弹窗不应锁死主窗口 hasModalBackdropOpen")
	}
	a.Settings.SettingsOpen = true
	if !deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("设置页打开且有子模态时 hasModalBackdropOpen 应为 true")
	}
	a.Settings.SettingsOpen = false
	a.Overlays.Confirms.TerminalClose = &state.TerminalCloseConfirmState{TabID: 7}
	if !deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("运行中终端关闭确认框打开时 hasModalBackdropOpen 应为 true")
	}
	a.Overlays.Confirms.TerminalClose = nil
	if deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("关闭终端确认框后 hasModalBackdropOpen 应回落为 false")
	}
}
