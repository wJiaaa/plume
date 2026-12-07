// panel_tabs.go 管理面板开关、快捷键切换、顶栏全屏/瞬态状态以及多标签页的创建、激活与清理。
package frame

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"plume/internal/app/panel/files"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
)

func (a *view) flushPendingPanelHeaderActions(c *ui.Context) {
	a.pruneDisabledPluginTabs(c)
	if id := a.Panels.PanelHeader.PendingCloseTabID; id != 0 {
		a.Panels.PanelHeader.PendingCloseTabID = 0
		a.closePanelTab(c, id)
	}
}

func (a *view) resetPanelHeaderTransient() {
	a.Panels.PanelHeader.RevealActiveTab = true
	a.Panels.PanelHeader.WheelActive = false
	a.Panels.PanelHeader.NativeSideways = false
	a.Panels.PanelHeader.MiddleDownTabID = 0
	a.Panels.PanelHeader.PendingCloseTabID = 0
	a.Panels.PanelTabScroll.X = 0
}

func (a *view) setPanelMaximized(c *ui.Context, maximized bool) {
	if a.Panels.PanelHeader.Maximized == maximized {
		return
	}
	a.ClosePanelAddMenu()
	a.Panels.PanelHeader.Maximized = maximized
	a.Panels.PanelHeader.RevealActiveTab = true
	if a.Panels.SessionPanels != nil {
		if st := a.Panels.SessionPanels[a.CurrentID]; st != nil {
			st.Maximized = maximized
		}
	}
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) togglePanelMaximized(c *ui.Context) {
	a.setPanelMaximized(c, !a.Panels.PanelHeader.Maximized)
}

// panelConsumesEscape 判断当前面板内是否有优先处理 Escape 的聚焦控件（终端 PTY、文件筛选/新建输入框、Git 提交框）。
func (a *view) panelConsumesEscape(c *ui.Context) bool {
	tab := a.ActivePanelTab()
	if tab == nil {
		return false
	}
	switch tab.Kind {
	case state.PanelStart:
		return a.Panels.StartPane.HasOpenMenu() || (a.Panels.StartPane.Query != "" && a.Panels.StartPane.QueryHandle.Focused(c))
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
			if tab.Files.Query != "" && a.Panels.PanelHandle.FocusWithin(c) {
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
		if !isBuiltinPanelKind(tab.Kind) && a.RT != nil && a.RT.Plugins != nil {
			return a.RT.Plugins.PanelConsumesEscape(c, tab.Id, string(tab.Kind))
		}
	}
	return false
}

func (a *view) newStartTab() *state.PanelTab {
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:   a.Panels.NextPanelTabID,
		Kind: state.PanelStart,
	}
	a.Panels.PanelTabs = append(a.Panels.PanelTabs, tab)
	a.Panels.ActivePanelTabID = tab.Id
	return tab
}

func (a *view) openPanel(c *ui.Context) {
	a.Panels.PanelOpen = true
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
	for _, tab := range a.Panels.PanelTabs {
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
	if !a.Panels.PanelOpen {
		return
	}
	wasFocused := false
	if c != nil {
		wasFocused = a.panelFocusWithin(c)
		if tab := a.ActivePanelTab(); tab != nil {
			tab.Handle.CancelFocus(c)
		}
	}
	a.Panels.PanelOpen = false
	a.Panels.PanelHeader.Maximized = false
	a.syncPanelPersistence()
	if c != nil {
		if wasFocused && !a.Settings.SettingsOpen && !a.Overlays.ModelMenuOpen && !a.HasSessionDialog() && !a.HasProjectDialog() {
			a.focusActivePaneComposer(c)
		}
		c.Invalidate()
	}
}

func (a *view) togglePanel(c *ui.Context) {
	if a.Panels.PanelOpen {
		a.closePanel(c)
		return
	}
	a.openPanel(c)
}

func (a *view) newTerminalTab() *state.PanelTab {
	a.Panels.NextPanelTabID++
	a.Panels.NextTerminalNum++
	tab := &state.PanelTab{
		Id:     a.Panels.NextPanelTabID,
		Kind:   state.PanelTerminal,
		Number: a.Panels.NextTerminalNum,
	}
	a.InsertPanelTab(tab)
	terminal.StartTerminal(a.App, a.host.Terminal, tab)
	return tab
}

func (a *view) addTerminalTab(c *ui.Context) {
	a.ClosePanelAddMenu()
	if a.RT != nil && a.RT.Plugins != nil {
		if handled, err := a.RT.Plugins.OpenTerminal(stateplugins.TerminalOpenReq{SessionID: a.CurrentID, CWD: a.CurrentSessionCWD()}); handled {
			if err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.Panels.PanelOpen = true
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
	if !a.canOpenPanelKind(c, kind) {
		return
	}
	switch kind {
	case state.PanelFiles:
		files.OpenFilesPanel(a.App, a.host.Files, c)
	case state.PanelGit:
		git.OpenGitPanel(a.App, a.host.Git, c)
	case state.PanelTerminal:
		a.addTerminalTab(c)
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
	if a.Panels.PanelOpen {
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
	if !a.canOpenPanelKind(c, kind) {
		return
	}
	switch kind {
	case state.PanelFiles:
		files.OpenFilesPanel(a.App, a.host.Files, c)
	case state.PanelGit:
		git.OpenGitPanel(a.App, a.host.Git, c)
	case state.PanelTasks:
		a.openTasksPanel(c, "")
	case state.PanelTrace:
		a.openTracePanel(c, a.CurrentID)
	case state.PanelTerminal:
		for i := len(a.Panels.PanelTabs) - 1; i >= 0; i-- {
			if a.Panels.PanelTabs[i].Kind == state.PanelTerminal {
				existing := a.Panels.PanelTabs[i]
				a.DropActiveStartTab()
				a.Panels.PanelOpen = true
				a.Panels.ActivePanelTabID = existing.Id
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
	if a.Panels.ActivePanelTabID == id {
		a.Panels.PanelHeader.RevealActiveTab = true
		if c != nil {
			if tab := a.ActivePanelTab(); tab != nil && tab.Kind == state.PanelTerminal && tab.Term != nil {
				tab.Handle.Focus(c)
			}
			c.Invalidate()
		}
		return
	}
	for _, tab := range a.Panels.PanelTabs {
		if tab.Id == id {
			a.Panels.ActivePanelTabID = id
			a.host.SyncCurrentSessionPanelPersistence()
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
	for _, tab := range a.Panels.PanelTabs {
		if tab.Id != id {
			continue
		}
		if terminal.PanelTabNeedsCloseConfirm(a.App, tab) {
			a.Overlays.TerminalCloseConfirm = &state.TerminalCloseConfirmState{
				TabID: tab.Id,
				Title: PanelTabLabel(tab),
			}
			return
		}
		if a.interceptPluginPanelClose(c, tab) {
			return
		}
	}
	a.forceClosePanelTab(c, id)
}

func (a *view) forceClosePanelTab(c *ui.Context, id int) {
	a.ClosePanelAddMenu()
	idx := -1
	for i, tab := range a.Panels.PanelTabs {
		if tab.Id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	wasFocused := c != nil && a.panelFocusWithin(c)
	tab := a.Panels.PanelTabs[idx]
	if c != nil {
		tab.Handle.CancelFocus(c)
	}
	a.cleanupPanelTab(tab)
	a.Panels.PanelTabs = append(a.Panels.PanelTabs[:idx], a.Panels.PanelTabs[idx+1:]...)

	if len(a.Panels.PanelTabs) == 0 {
		a.Panels.ActivePanelTabID, a.Panels.PanelOpen, a.Panels.PanelHeader.Maximized = 0, false, false
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		if c != nil {
			if wasFocused && !a.Settings.SettingsOpen && !a.Overlays.ModelMenuOpen && !a.HasSessionDialog() && !a.HasProjectDialog() {
				a.focusActivePaneComposer(c)
			}
			c.Invalidate()
		}
		return
	}
	if a.Panels.ActivePanelTabID == id {
		nextIdx := min(idx, len(a.Panels.PanelTabs)-1)
		next := a.Panels.PanelTabs[nextIdx]
		a.Panels.ActivePanelTabID = next.Id
		if c != nil && a.Panels.PanelOpen && next.Kind == state.PanelTerminal && next.Term != nil {
			next.Handle.Focus(c)
		}
	}
	a.syncPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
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
		if a.RT != nil && a.RT.Plugins != nil {
			a.RT.Plugins.CleanupDocumentViewer(fmt.Sprintf("tab-%d", tab.Id))
		}
	default:
		if !isBuiltinPanelKind(tab.Kind) && a.RT != nil && a.RT.Plugins != nil {
			a.RT.Plugins.CleanupPanelTab(tab.Id, string(tab.Kind))
		}
	}
}
