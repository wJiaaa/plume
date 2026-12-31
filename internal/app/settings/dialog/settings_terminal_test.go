// settings_terminal_test.go 验证常规设置页的内置终端精简偏好展示、交互写盘、跨平台 Shell 枚举与中英文零重建热切换。
package dialog

import (
	"errors"
	"runtime"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestGeneralTerminalSettingsInteractionAndLocaleRoundTrip(t *testing.T) {
	app := newNarrowSettingsApp(t)
	host := newNarrowSettingsHost()
	popouts := 0
	app.Host.NotifyPopoutWindows = func() { popouts++ }

	zh := locales.In("zh-Hans")
	en := locales.In("en")
	rootBuilds := 0

	tt := ui.NewTester(func() {
		rootBuilds++
		pal := theme.Compute(false, theme.AccentBlue, 0.5)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		ui.ScrollView().Key("term-settings-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(24)).Children(func() {
				newView(app, host).buildTerminalSettingsSection()
			})
		})
	}, 920, 900)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()

	for _, want := range []string{
		zh.SettingsGeneralTerminalGroup(),
		zh.SettingsTerminalShellTitle(),
		zh.SettingsTerminalShellAuto(),
		zh.SettingsTerminalCursorStyleTitle(),
		zh.SettingsTerminalCursorBlock(),
		zh.SettingsTerminalCursorBar(),
		zh.SettingsTerminalCursorUnderline(),
		zh.SettingsTerminalCursorBlinkTitle(),
		zh.SettingsTerminalCopyOnSelectTitle(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("中文态终端设置分组缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}
	if runtime.GOOS == "darwin" && !tt.HasText(zh.SettingsTerminalOptionAsAltTitle()) {
		t.Fatalf("macOS 终端设置应显示 OptionAsAlt 词条，texts=%v", tt.Texts())
	}

	// 1. 切换光标样式为竖线，立即写入偏好并通知弹出窗。
	if err := tt.Click(zh.SettingsTerminalCursorBar()); err != nil {
		t.Fatalf("点击竖线光标选项失败：%v", err)
	}
	tt.Frame()
	if got := app.Prefs.ResolvedTerminalCursorStyle(); got != prefs.TerminalCursorBar {
		t.Fatalf("点击竖线后光标偏好应更新为 bar，got=%q", got)
	}
	if popouts == 0 {
		t.Fatal("修改终端偏好后应通知弹出窗同步刷新")
	}

	// 2. 切换英文并切回中文：零根视图重建且无残留中文。
	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{
		en.SettingsGeneralTerminalGroup(),
		en.SettingsTerminalShellTitle(),
		en.SettingsTerminalShellAuto(),
		en.SettingsTerminalCursorStyleTitle(),
		en.SettingsTerminalCursorBlock(),
		en.SettingsTerminalCursorBar(),
		en.SettingsTerminalCursorUnderline(),
		en.SettingsTerminalCursorBlinkTitle(),
		en.SettingsTerminalCopyOnSelectTitle(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后终端设置缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	assertCleanDialogInternalSignals(t, tt)
}

func TestDetectTerminalShellChoicesAcrossPlatforms(t *testing.T) {
	winLook := func(name string) (string, error) {
		switch name {
		case "pwsh.exe":
			return `C:\Program Files\PowerShell\7\pwsh.exe`, nil
		case "powershell.exe":
			return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, nil
		case "cmd.exe":
			return `C:\Windows\System32\cmd.exe`, nil
		default:
			return "", errors.New("not found")
		}
	}
	winChoices := detectTerminalShellChoicesFor("windows", winLook, nil)
	if len(winChoices) != 3 || winChoices[0].Value != `C:\Program Files\PowerShell\7\pwsh.exe` || winChoices[2].Value != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("Windows Shell 选项枚举异常：%+v", winChoices)
	}

	unixExists := func(p string) bool {
		return p == "/bin/zsh" || p == "/bin/bash" || p == "/opt/homebrew/bin/fish"
	}
	unixChoices := detectTerminalShellChoicesFor("darwin", func(string) (string, error) {
		return "", errors.New("not found")
	}, unixExists)
	if len(unixChoices) != 3 || unixChoices[0].Value != "/bin/zsh" || unixChoices[2].Value != "/opt/homebrew/bin/fish" {
		t.Fatalf("Unix Shell 选项枚举异常：%+v", unixChoices)
	}
}
