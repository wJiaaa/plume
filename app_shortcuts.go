// app_shortcuts.go 集中处理主窗口全局快捷键与导航键位仲裁，避免与弹窗、设置页及面板内快捷键冲突。
package main

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

func (a *app) handleGlobalShortcuts(c *ui.Context) {
	if a.hasModalBackdropOpen() {
		if a.cmdKOpen && c.Shortcut(ui.Cmd, ui.KeyK) {
			a.toggleCmdK(c)
			return
		}
		// 与原生菜单栏对齐：仅在设置页开启且无子模态阻塞时，允许 Cmd/Ctrl+K 与 Cmd/Ctrl+N 切出设置页。
		if a.settingsOpen && !a.hasBlockingNavModal(true, true) {
			if c.Shortcut(ui.Cmd, ui.KeyK) {
				a.settingsOpen = false
				a.toggleCmdK(c)
				return
			}
			if c.Shortcut(ui.Cmd, ui.KeyN) {
				a.settingsOpen = false
				a.cmdKOpen = false
				a.closeTransientPopovers()
				a.openSession("")
				return
			}
		}
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		a.toggleCmdK(c)
	}
	if c.Shortcut(ui.Cmd, ui.KeyComma) {
		a.closeTransientPopovers()
		a.cmdKOpen = false
		a.settingsOpen = true
	}
	if c.Shortcut(ui.Cmd, ui.KeyB) && !a.cmdKOpen {
		a.toggleSidebarClean()
	}
	if c.Shortcut(ui.Cmd, ui.KeyN) && !a.cmdKOpen {
		a.openSession("")
	}
	if c.Shortcut(ui.Ctrl, ui.KeyBackquote) && !a.cmdKOpen {
		a.closeTransientPopovers()
		a.togglePanelKindShortcut(c, panelTerminal)
	}
	if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) && !a.cmdKOpen {
		a.closeTransientPopovers()
		a.focusPreviewPanel(c)
	} else if c.Shortcut(ui.Cmd, ui.KeyP) && !a.cmdKOpen {
		a.closeTransientPopovers()
		a.togglePanelKindShortcut(c, panelFiles)
	}
	if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) && !a.cmdKOpen {
		a.closeTransientPopovers()
		a.togglePanelKindShortcut(c, panelGit)
	}
	if !a.cmdKOpen && a.panelOpen {
		if tab := a.activePanelTab(); tab != nil && tab.kind == panelTerminal && tab.term != nil {
			if (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyF)) ||
				(runtime.GOOS != "darwin" && c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyF)) {
				a.openTerminalSearch(c, tab)
			}
		}
	}
	if !a.hasAnyOverlayOpen() {
		escapeHandled := false
		if a.panelOpen && a.panelHeader.maximized && !a.panelConsumesEscape(c) && c.Shortcut(0, ui.KeyEscape) {
			a.setPanelMaximized(c, false)
			escapeHandled = true
		}
		if !a.panelFocusWithin(c) {
			if c.Shortcut(0, ui.KeyBack) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketLeft)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyLeft)) {
				a.stepHistory(-1)
			}
			if c.Shortcut(0, ui.KeyForward) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketRight)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyRight)) {
				a.stepHistory(1)
			}
			if !escapeHandled && a.inputHistoryCursor < 0 && c.Shortcut(0, ui.KeyEscape) {
				a.stopCurrent()
			}
		}
	}
}
