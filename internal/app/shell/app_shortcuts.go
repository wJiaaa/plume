// app_shortcuts.go 集中处理主窗口全局快捷键与导航键位仲裁，避免与弹窗、设置页及面板内快捷键冲突。
package shell

import (
	"runtime"

	"github.com/egoist/mygo/ui"
	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"

	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
)

// resolveActiveRailPage 解析当前激活的插件活动栏独立页；若处于扩展中心页或对应插件已热停用，则自动清零回退聊天。
func (a *app) resolveActiveRailPage(m locales.Messages) stateplugins.RailPageContributor {
	if a.AgentRuntime.SidebarNav.IsExtensions() {
		a.ActivePluginRailPage = ""
		return nil
	}
	if a.ActivePluginRailPage == "" {
		return nil
	}
	if a.AgentRuntime.Plugins != nil {
		if rc := a.AgentRuntime.Plugins.RailPageContributorFor(a.ActivePluginRailPage, m); rc != nil {
			return rc
		}
	}
	a.ActivePluginRailPage = ""
	return nil
}

// 与原生菜单栏对齐：仅在设置页开启且无子模态阻塞时，允许 Cmd/Ctrl+K 与 Cmd/Ctrl+N 切出设置页。
func (a *app) handleGlobalShortcuts(c *ui.Context) {
	leaveStandalonePages := func() {
		a.AgentRuntime.LeaveExtensions()
		a.LeavePluginRailPage()
	}
	if deskbridge.HasModalBackdropOpen(&a.App) {
		if a.CmdKOpen && c.Shortcut(ui.Cmd, ui.KeyK) {
			deskoverlays.ToggleCmdK(&a.App, c)
			return
		}

		if a.SettingsOpen && !deskbridge.HasBlockingNavModal(&a.App, true, true) {
			if c.Shortcut(ui.Cmd, ui.KeyK) {
				a.SettingsOpen = false
				deskoverlays.ToggleCmdK(&a.App, c)
				return
			}
			if c.Shortcut(ui.Cmd, ui.KeyN) {
				a.SettingsOpen = false
				a.CmdKOpen = false
				a.CloseTransientPopovers()
				leaveStandalonePages()
				a.openSession("")
				return
			}
		}
		return
	}
	inPluginPage := a.ActivePluginRailPage != ""
	if !inPluginPage && a.AgentRuntime.Plugins != nil && a.AgentRuntime.Plugins.HandleGlobalShortcut(c, a.ActiveSessionID()) {
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		deskoverlays.ToggleCmdK(&a.App, c)
	}
	if c.Shortcut(ui.Cmd, ui.KeyComma) {
		a.CloseTransientPopovers()
		a.CmdKOpen = false
		a.SettingsOpen = true
	}
	if c.Shortcut(ui.Cmd, ui.KeyB) && !a.CmdKOpen {
		leaveStandalonePages()
		deskbridge.ToggleSidebarClean(&a.App)
	}
	if c.Shortcut(ui.Cmd, ui.KeyN) && !a.CmdKOpen {
		leaveStandalonePages()
		a.openSession("")
	}
	if c.Shortcut(ui.Ctrl, ui.KeyBackquote) && !a.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, c, state.PanelTerminal)
	}
	if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) && !a.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelpreview.FocusPreviewPanel(&a.App, c)
	} else if c.Shortcut(ui.Cmd, ui.KeyP) && !a.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, c, state.PanelFiles)
	}
	if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) && !a.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, c, state.PanelGit)
	}
	if c.Shortcut(ui.Cmd, ui.KeyJ) && !a.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, c, state.PanelTasks)
	}
	if c.Shortcut(ui.Cmd, ui.KeyL) && !a.CmdKOpen {
		a.CloseTransientPopovers()
		leaveStandalonePages()
		panelframe.TogglePanelKindShortcut(&a.App, c, state.PanelTrace)
	}
	inPluginPage = a.ActivePluginRailPage != ""
	if !a.CmdKOpen && !a.AgentRuntime.SidebarNav.IsExtensions() && !inPluginPage && a.PanelOpen {
		if tab := a.ActivePanelTab(); tab != nil && tab.Kind == state.PanelTerminal && tab.Term != nil {
			if (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyF)) ||
				(runtime.GOOS != "darwin" && c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyF)) {
				panelterminal.OpenTerminalSearch(&a.App, c, tab)
			}
		}
	}
	if !a.hasAnyOverlayOpen() {
		inExt := a.AgentRuntime.SidebarNav.IsExtensions()
		escapeHandled := false
		if inPluginPage && c.Shortcut(0, ui.KeyEscape) {
			a.LeavePluginRailPage()
			escapeHandled = true
		}
		if !escapeHandled && !inExt && !inPluginPage && a.PanelOpen && a.PanelHeader.Maximized && !panelframe.PanelConsumesEscape(&a.App, c) && c.Shortcut(0, ui.KeyEscape) {
			panelframe.SetPanelMaximized(&a.App, c, false)
			escapeHandled = true
		}
		if !panelframe.PanelFocusWithin(&a.App, c) {
			if !inPluginPage {
				if c.Shortcut(0, ui.KeyBack) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketLeft)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyLeft)) {
					a.stepHistory(-1)
				}
				if c.Shortcut(0, ui.KeyForward) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketRight)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyRight)) {
					a.stepHistory(1)
				}
			}
			if !escapeHandled && !inExt && !inPluginPage && a.InputHistoryCursor < 0 && !chattools.HasActiveHumanCardForCurrent(&a.App) && c.Shortcut(0, ui.KeyEscape) {
				a.stopCurrent()
			}
		}
	}
}
