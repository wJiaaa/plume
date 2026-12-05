// panel_tabs.go 管理面板开关、快捷键切换、顶栏全屏/瞬态状态以及多标签页的创建、激活与清理。
package frame

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/panel/files"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/skinstudio"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
)

func (a *view) flushPendingPanelHeaderActions(c *ui.Context) {
	a.pruneDisabledPluginTabs(c)
	if id := a.PanelHeader.PendingCloseTabID; id != 0 {
		a.PanelHeader.PendingCloseTabID = 0
		a.closePanelTab(c, id)
	}
}

func (a *view) resetPanelHeaderTransient() {
	a.PanelHeader.RevealActiveTab = true
	a.PanelHeader.WheelActive = false
	a.PanelHeader.NativeSideways = false
	a.PanelHeader.MiddleDownTabID = 0
	a.PanelHeader.PendingCloseTabID = 0
	a.PanelTabScroll.X = 0
}

func (a *view) setPanelMaximized(c *ui.Context, maximized bool) {
	if a.PanelHeader.Maximized == maximized {
		return
	}
	a.ClosePanelAddMenu()
	a.PanelHeader.Maximized = maximized
	a.PanelHeader.RevealActiveTab = true
	if a.SessionPanels != nil {
		if st := a.SessionPanels[a.CurrentID]; st != nil {
			st.Maximized = maximized
		}
	}
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) togglePanelMaximized(c *ui.Context) {
	a.setPanelMaximized(c, !a.PanelHeader.Maximized)
}

// panelConsumesEscape 判断当前面板内是否有优先处理 Escape 的聚焦控件（终端 PTY、文件筛选/新建输入框、Git 提交框）。
func (a *view) panelConsumesEscape(c *ui.Context) bool {
	tab := a.ActivePanelTab()
	if tab == nil {
		return false
	}
	switch tab.Kind {
	case state.PanelTerminal:
		return tab.Handle.Focused(c) || (tab.SearchOpen && tab.SearchHandle.Focused(c))
	case state.PanelFiles:
		if tab.Files != nil {
			if tab.Files.RenamingPath != "" && tab.Files.RenameInput.Focused(c) {
				return true
			}
			if tab.Files.CreatingFile && tab.Files.NewFileInput.Focused(c) {
				return true
			}
			if tab.Files.Query != "" && a.PanelHandle.FocusWithin(c) {
				return true
			}
		}
	case state.PanelGit:
		if tab.Git != nil && tab.Git.CommitInput.Focused(c) {
			return true
		}
	case state.PanelPlan:
		if tab.Plan != nil && (tab.Plan.PickerOpen || tab.Plan.CommentInputHandle.Focused(c)) {
			return true
		}
	case state.PanelTrace:
		if a.AgentRuntime.TracePanel.SearchHandle.Focused(c) || a.AgentRuntime.TracePanel.SelectedEntryID != "" {
			return true
		}
	default:
		if !isBuiltinPanelKind(tab.Kind) && a.AgentRuntime.Plugins != nil {
			return a.AgentRuntime.Plugins.PanelConsumesEscape(c, tab.Id, string(tab.Kind))
		}
	}
	return false
}

func (a *view) newStartTab() *state.PanelTab {
	a.NextPanelTabID++
	tab := &state.PanelTab{
		Id:   a.NextPanelTabID,
		Kind: state.PanelStart,
	}
	a.PanelTabs = append(a.PanelTabs, tab)
	a.ActivePanelTabID = tab.Id
	return tab
}

func (a *view) openPanel(c *ui.Context) {
	a.PanelOpen = true
	tab := a.ActivePanelTab()
	if tab == nil {
		tab = a.newStartTab()
	}
	a.syncPanelPersistence()
	if c != nil {
		if tab != nil && tab.Kind == state.PanelTerminal && tab.Term != nil {
			tab.Handle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *view) resetAllFilesDragStates() {
	for _, tab := range a.PanelTabs {
		if tab.Kind == state.PanelFiles && tab.Files != nil && tab.Files.DragActivePath != "" {
			files.ResetFilesDragState(tab.Files)
		}
		if tab.Kind == state.PanelPreview && tab.Preview != nil {
			tab.Preview.ImgView.Dragging = false
			tab.Preview.ImgView.Gliding = false
		}
	}
}

func (a *view) closePanel(c *ui.Context) {
	a.ClosePanelAddMenu()
	a.resetAllFilesDragStates()
	if !a.PanelOpen {
		return
	}
	wasFocused := false
	if c != nil {
		wasFocused = a.panelFocusWithin(c)
		if tab := a.ActivePanelTab(); tab != nil {
			tab.Handle.CancelFocus(c)
		}
	}
	a.PanelOpen = false
	a.PanelHeader.Maximized = false
	a.syncPanelPersistence()
	if c != nil {
		if wasFocused && !a.SettingsOpen && !a.ModelMenuOpen && !a.HasSessionDialog() && !a.HasProjectDialog() {
			a.focusActivePaneComposer(c)
		}
		c.Invalidate()
	}
}

func (a *view) togglePanel(c *ui.Context) {
	if a.PanelOpen {
		a.closePanel(c)
		return
	}
	a.openPanel(c)
}

func (a *view) newTerminalTab() *state.PanelTab {
	a.NextPanelTabID++
	a.NextTerminalNum++
	tab := &state.PanelTab{
		Id:     a.NextPanelTabID,
		Kind:   state.PanelTerminal,
		Number: a.NextTerminalNum,
	}
	a.InsertPanelTab(tab)
	terminal.StartTerminal(a.App, tab)
	return tab
}

func (a *view) addTerminalTab(c *ui.Context) {
	a.ClosePanelAddMenu()
	a.PanelOpen = true
	tab := a.newTerminalTab()
	a.syncPanelPersistence()
	if c != nil {
		if tab.Term != nil {
			tab.Handle.Focus(c)
		}
		c.Invalidate()
	}
}

// launchPanelKind 从开始页或「+」添加面板菜单打开指定类型的面板：
// 可多开面板新开一个标签；单实例面板已打开则切过去；当前停在开始页时原地替换它。
func (a *view) launchPanelKind(c *ui.Context, kind state.PanelTabKind) {
	a.ClosePanelAddMenu()
	switch kind {
	case state.PanelFiles:
		files.OpenFilesPanel(a.App, c)
	case state.PanelGit:
		git.OpenGitPanel(a.App, c)
	case state.PanelTerminal:
		a.addTerminalTab(c)
	case state.PanelSkinStudio:
		skinstudio.OpenSkinStudioPanel(a.App, c)
	case state.PanelTasks:
		a.openTasksPanel(c, "")
	case state.PanelTrace:
		a.openTracePanel(c, a.CurrentID)
	default:
		if !isBuiltinPanelKind(kind) {
			a.launchPluginPanelKind(c, kind)
		}
	}
}

// togglePanelKindShortcut 响应面板专属快捷键（⌃` / ⌘P / ⇧⌘G）：
// 面板区正打开且当前就在该面板时收起面板区，否则打开或切到对应面板（对齐旧 Plume app.tsx）。
func (a *view) togglePanelKindShortcut(c *ui.Context, kind state.PanelTabKind) {
	a.ClosePanelAddMenu()
	if a.PanelOpen {
		if cur := a.ActivePanelTab(); cur != nil && cur.Kind == kind {
			// 终端快捷键 ⌃` 仅在焦点正位于终端内时收起，否则优先聚焦终端输入（对齐 terminal-and-ssh.md）。
			if kind == state.PanelTerminal && c != nil && cur.Term != nil && !cur.Handle.Focused(c) {
				cur.Handle.Focus(c)
				c.Invalidate()
				return
			}
			a.closePanel(c)
			return
		}
	}
	switch kind {
	case state.PanelFiles:
		files.OpenFilesPanel(a.App, c)
	case state.PanelGit:
		git.OpenGitPanel(a.App, c)
	case state.PanelSkinStudio:
		skinstudio.OpenSkinStudioPanel(a.App, c)
	case state.PanelTasks:
		a.openTasksPanel(c, "")
	case state.PanelTrace:
		a.openTracePanel(c, a.CurrentID)
	case state.PanelTerminal:
		for i := len(a.PanelTabs) - 1; i >= 0; i-- {
			if a.PanelTabs[i].Kind == state.PanelTerminal {
				existing := a.PanelTabs[i]
				a.DropActiveStartTab()
				a.PanelOpen = true
				a.ActivePanelTabID = existing.Id
				if c != nil {
					if existing.Term != nil {
						existing.Handle.Focus(c)
					}
					c.Invalidate()
				}
				return
			}
		}
		a.addTerminalTab(c)
	default:
		if !isBuiltinPanelKind(kind) {
			a.launchPluginPanelKind(c, kind)
		}
	}
}

func (a *view) selectPanelTab(c *ui.Context, id int) {
	a.ClosePanelAddMenu()
	a.resetAllFilesDragStates()
	if a.ActivePanelTabID == id {
		a.PanelHeader.RevealActiveTab = true
		if c != nil {
			if tab := a.ActivePanelTab(); tab != nil && tab.Kind == state.PanelTerminal && tab.Term != nil {
				tab.Handle.Focus(c)
			}
			c.Invalidate()
		}
		return
	}
	for _, tab := range a.PanelTabs {
		if tab.Id == id {
			a.ActivePanelTabID = id
			a.Bus.SyncCurrentSessionPanelPersistence()
			if c != nil {
				if tab.Kind == state.PanelTerminal && tab.Term != nil {
					tab.Handle.Focus(c)
				}
				c.Invalidate()
			}
			return
		}
	}
}

func (a *view) closePanelTab(c *ui.Context, id int) {
	a.ClosePanelAddMenu()
	for _, tab := range a.PanelTabs {
		if tab.Id == id && terminal.PanelTabNeedsCloseConfirm(a.App, tab) {
			a.TerminalCloseConfirm = &state.TerminalCloseConfirmState{
				TabID: tab.Id,
				Title: PanelTabLabel(tab),
			}
			return
		}
	}
	a.forceClosePanelTab(c, id)
}

func (a *view) forceClosePanelTab(c *ui.Context, id int) {
	a.ClosePanelAddMenu()
	idx := -1
	for i, tab := range a.PanelTabs {
		if tab.Id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	wasFocused := false
	if c != nil {
		wasFocused = a.panelFocusWithin(c)
	}
	tab := a.PanelTabs[idx]
	if c != nil {
		tab.Handle.CancelFocus(c)
	}
	a.cleanupPanelTab(tab)
	a.PanelTabs = append(a.PanelTabs[:idx], a.PanelTabs[idx+1:]...)

	if len(a.PanelTabs) == 0 {
		a.ActivePanelTabID = 0
		a.PanelOpen = false
		a.PanelHeader.Maximized = false
		if a.Bus.SyncCurrentSessionPanelPersistence != nil {
			a.Bus.SyncCurrentSessionPanelPersistence()
		}
		if c != nil {
			if wasFocused && !a.SettingsOpen && !a.ModelMenuOpen && !a.HasSessionDialog() && !a.HasProjectDialog() {
				a.focusActivePaneComposer(c)
			}
			c.Invalidate()
		}
		return
	}
	if a.ActivePanelTabID == id {
		nextIdx := min(idx, len(a.PanelTabs)-1)
		next := a.PanelTabs[nextIdx]
		a.ActivePanelTabID = next.Id
		if c != nil && a.PanelOpen && next.Kind == state.PanelTerminal && next.Term != nil {
			next.Handle.Focus(c)
		}
	}
	a.syncPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

// focusActivePaneComposer 将焦点归还当前激活窗格的输入框（单屏兼容主窗格或无窗格时回落 a.InputHandle）。
func (a *view) focusActivePaneComposer(c *ui.Context) {
	if c == nil {
		return
	}
	if cp := a.ActivePane(); cp != nil && !a.IsLegacyPrimaryPane(cp) {
		cp.Composer.InputHandle.Focus(c)
		return
	}
	a.InputHandle.Focus(c)
}

func (a *view) cleanupPanelTab(tab *state.PanelTab) {
	if tab == nil {
		return
	}
	switch tab.Kind {
	case state.PanelTerminal:
		terminal.StopTerminal(a.App, tab)
	case state.PanelFiles:
		if tab.Files != nil {
			tab.Files.StopWatchers()
		}
	case state.PanelPreview:
		if tab.Preview != nil {
			tab.Preview.StopLoad()
			tab.Preview.CleanupMedia()
		}
	default:
		if !isBuiltinPanelKind(tab.Kind) && a.AgentRuntime.Plugins != nil {
			a.AgentRuntime.Plugins.CleanupPanelTab(tab.Id, string(tab.Kind))
		}
	}
}
