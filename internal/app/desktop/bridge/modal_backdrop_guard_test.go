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
	a.MainWindow().Confirms.TerminalClose = &state.TerminalCloseConfirmState{TabID: 7}
	if !deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("运行中终端关闭确认框打开时 hasModalBackdropOpen 应为 true")
	}
	a.MainWindow().Confirms.TerminalClose = nil
	if deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("关闭终端确认框后 hasModalBackdropOpen 应回落为 false")
	}
}

func TestRetryBackdropAndNavigationFollowWindowOwner(t *testing.T) {
	a := &state.App{}
	a.RequestRetryConfirmation("popout:session", "session")
	if deskbridge.HasModalBackdropOpen(a, nil) || deskbridge.HasBlockingNavModal(a, nil, false, false) {
		t.Fatal("独立窗的重试确认应仅阻塞所属窗，主窗应保持导航和标题按钮可用")
	}
	if !a.HasPopoutModalOpen("popout:session") || a.HasPopoutModalOpen("popout:other") {
		t.Fatal("独立窗的模态遮挡应与重试归属匹配")
	}
	a.RequestRetryConfirmation("primary", "main-session")
	if !deskbridge.HasModalBackdropOpen(a, nil) || !deskbridge.HasBlockingNavModal(a, nil, false, false) {
		t.Fatal("主窗的重试确认应压暗标题按钮并阻塞主窗导航")
	}
}

// 启动时的「找回 v0.3.11 保存的密钥」说明弹窗是全局模态：开着时压暗标题按钮，菜单、托盘、深链与 Cmd+, 都不能把它顶掉。
func TestVaultRecoveryDialogBlocksNavigation(t *testing.T) {
	a := &state.App{}
	open := false
	h := &deskbridge.Host{HasVaultRecoveryDialog: func() bool { return open }}
	if deskbridge.HasModalBackdropOpen(a, h) || deskbridge.HasBlockingNavModal(a, h, true, true) {
		t.Fatal("说明弹窗没开时不应阻塞")
	}
	open = true
	if !deskbridge.HasModalBackdropOpen(a, h) || !deskbridge.HasBlockingNavModal(a, h, true, true) {
		t.Fatal("说明弹窗开着时应压暗标题按钮并阻塞导航")
	}
}
