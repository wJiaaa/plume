// p8_git_shortcuts_test.go 回归验证 Git 面板快捷键在 macOS 与 Windows（Ctrl+Shift+R）上的触发语义。
package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestIsGitPanelToggleShortcut_WindowsCtrlShiftR(t *testing.T) {
	var hitWinCtrl, hitWinCmd, hitDarwinCtrl, hitDarwinCmd bool
	tester := ui.NewTester(func(c *ui.Context) {
		if isGitPanelToggleShortcut(c, "windows") {
			hitWinCtrl = true
		}
		if isGitPanelToggleShortcut(c, "darwin") {
			hitDarwinCtrl = true
		}
	}, 200, 120)
	tester.Frame()
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyR)
	tester.Frame()
	if !hitWinCtrl {
		t.Fatal("Windows 平台应响应 Ctrl+Shift+R 切换 Git 面板")
	}
	if hitDarwinCtrl {
		t.Fatal("macOS 平台不应把 Ctrl+Shift+R 误判为 Git 面板快捷键")
	}

	// Cmd+Shift+R 在 macOS 与 Windows 上分别触发时均应命中（c.Shortcut 命中后即消费当前按键）。
	testerWin := ui.NewTester(func(c *ui.Context) {
		if isGitPanelToggleShortcut(c, "windows") {
			hitWinCmd = true
		}
	}, 200, 120)
	testerWin.Frame()
	testerWin.Key(ui.Cmd|ui.Shift, ui.KeyR)
	testerWin.Frame()

	testerMac := ui.NewTester(func(c *ui.Context) {
		if isGitPanelToggleShortcut(c, "darwin") {
			hitDarwinCmd = true
		}
	}, 200, 120)
	testerMac.Frame()
	testerMac.Key(ui.Cmd|ui.Shift, ui.KeyR)
	testerMac.Frame()

	if !hitDarwinCmd || !hitWinCmd {
		t.Fatalf("Cmd+Shift+R 应在双平台生效：darwin=%v windows=%v", hitDarwinCmd, hitWinCmd)
	}
}
