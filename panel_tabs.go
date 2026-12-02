// panel_tabs.go 管理面板开关、快捷键切换、顶栏全屏/瞬态状态以及多标签页的创建、激活与清理。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// panelHeaderState 聚合右侧面板顶栏的瞬态交互状态：全屏开关、自动滚入视野、横滚渐隐同步、普通滚轮平滑与中键关闭。
type panelHeaderState struct {
	maximized         bool
	revealActiveTab   bool
	lastActiveTabID   int
	lastTabCount      int
	lastActiveLabel   string
	lastPanelOpen     bool
	lastMaximized     bool
	lastScrollMaxX    float32
	lastScrollViewW   float32
	lastWheelAt       time.Time
	nativeSideways    bool
	wheelTargetX      float32
	wheelActive       bool
	middleDownTabID   int
	pendingCloseTabID int
}

func (a *app) flushPendingPanelHeaderActions(c *ui.Context) {
	if id := a.panelHeader.pendingCloseTabID; id != 0 {
		a.panelHeader.pendingCloseTabID = 0
		a.closePanelTab(c, id)
	}
}

func (a *app) resetPanelHeaderTransient() {
	a.panelHeader.revealActiveTab = true
	a.panelHeader.wheelActive = false
	a.panelHeader.nativeSideways = false
	a.panelHeader.middleDownTabID = 0
	a.panelHeader.pendingCloseTabID = 0
	a.panelTabScroll.X = 0
}

func (a *app) setPanelMaximized(c *ui.Context, maximized bool) {
	if a.panelHeader.maximized == maximized {
		return
	}
	a.closePanelAddMenu()
	a.panelHeader.maximized = maximized
	a.panelHeader.revealActiveTab = true
	if a.sessionPanels != nil {
		if st := a.sessionPanels[a.currentID]; st != nil {
			st.maximized = maximized
		}
	}
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) togglePanelMaximized(c *ui.Context) {
	a.setPanelMaximized(c, !a.panelHeader.maximized)
}

// panelConsumesEscape 判断当前面板内是否有优先处理 Escape 的聚焦控件（终端 PTY、文件筛选/新建输入框、Git 提交框）。
func (a *app) panelConsumesEscape(c *ui.Context) bool {
	tab := a.activePanelTab()
	if tab == nil {
		return false
	}
	switch tab.kind {
	case panelTerminal:
		return tab.handle.Focused(c) || (tab.searchOpen && tab.searchHandle.Focused(c))
	case panelFiles:
		if tab.files != nil {
			if tab.files.renamingPath != "" && tab.files.renameInput.Focused(c) {
				return true
			}
			if tab.files.creatingFile && tab.files.newFileInput.Focused(c) {
				return true
			}
			if tab.files.query != "" && a.panelHandle.FocusWithin(c) {
				return true
			}
		}
	case panelGit:
		if tab.git != nil && tab.git.commitInput.Focused(c) {
			return true
		}
	}
	return false
}

func (a *app) newStartTab() *panelTab {
	a.nextPanelTabID++
	tab := &panelTab{
		id:   a.nextPanelTabID,
		kind: panelStart,
	}
	a.panelTabs = append(a.panelTabs, tab)
	a.activePanelTabID = tab.id
	return tab
}

// insertPanelTab 插入一个新建面板标签：若当前停在开始页（或只剩开始页），原地替换它，不并排留空开始页。
func (a *app) insertPanelTab(tab *panelTab) {
	if cur := a.activePanelTab(); cur != nil && cur.kind == panelStart {
		for i, existing := range a.panelTabs {
			if existing.id == cur.id {
				a.panelTabs[i] = tab
				a.activePanelTabID = tab.id
				return
			}
		}
	}
	if len(a.panelTabs) == 1 && a.panelTabs[0].kind == panelStart {
		a.panelTabs[0] = tab
		a.activePanelTabID = tab.id
		return
	}
	a.panelTabs = append(a.panelTabs, tab)
	a.activePanelTabID = tab.id
}

// dropActiveStartTab 在从开始页切换到已打开的单实例面板时顺手移除该开始页标签。
func (a *app) dropActiveStartTab() {
	cur := a.activePanelTab()
	if cur == nil || cur.kind != panelStart {
		return
	}
	for i, existing := range a.panelTabs {
		if existing.id == cur.id {
			a.panelTabs = append(a.panelTabs[:i], a.panelTabs[i+1:]...)
			return
		}
	}
}

func (a *app) openPanel(c *ui.Context) {
	a.panelOpen = true
	tab := a.activePanelTab()
	if tab == nil {
		tab = a.newStartTab()
	}
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if tab != nil && tab.kind == panelTerminal && tab.term != nil {
			tab.handle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *app) resetAllFilesDragStates() {
	for _, tab := range a.panelTabs {
		if tab.kind == panelFiles && tab.files != nil && tab.files.dragActivePath != "" {
			resetFilesDragState(tab.files)
		}
	}
}

func (a *app) closePanel(c *ui.Context) {
	a.closePanelAddMenu()
	a.resetAllFilesDragStates()
	if !a.panelOpen {
		return
	}
	wasFocused := false
	if c != nil {
		wasFocused = a.panelFocusWithin(c)
		if tab := a.activePanelTab(); tab != nil {
			tab.handle.CancelFocus(c)
		}
	}
	a.panelOpen = false
	a.panelHeader.maximized = false
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if wasFocused && !a.settingsOpen && !a.modelMenuOpen && !a.hasSessionDialog() && !a.hasProjectDialog() {
			a.inputHandle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *app) togglePanel(c *ui.Context) {
	if a.panelOpen {
		a.closePanel(c)
		return
	}
	a.openPanel(c)
}

func (a *app) newTerminalTab() *panelTab {
	a.nextPanelTabID++
	a.nextTerminalNum++
	tab := &panelTab{
		id:     a.nextPanelTabID,
		kind:   panelTerminal,
		number: a.nextTerminalNum,
	}
	a.insertPanelTab(tab)
	a.startTerminal(tab)
	return tab
}

func (a *app) addTerminalTab(c *ui.Context) {
	a.closePanelAddMenu()
	a.panelOpen = true
	tab := a.newTerminalTab()
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if tab.term != nil {
			tab.handle.Focus(c)
		}
		c.Invalidate()
	}
}

// launchPanelKind 从开始页或「+」添加面板菜单打开指定类型的面板：
// 可多开面板新开一个标签；单实例面板已打开则切过去；当前停在开始页时原地替换它。
func (a *app) launchPanelKind(c *ui.Context, kind panelTabKind) {
	a.closePanelAddMenu()
	switch kind {
	case panelFiles:
		a.openFilesPanel(c)
	case panelGit:
		a.openGitPanel(c)
	case panelTerminal:
		a.addTerminalTab(c)
	case panelSkinStudio:
		a.openSkinStudioPanel(c)
	}
}

// togglePanelKindShortcut 响应面板专属快捷键（⌃` / ⌘P / ⇧⌘G）：
// 面板区正打开且当前就在该面板时收起面板区，否则打开或切到对应面板（对齐旧 Plume app.tsx）。
func (a *app) togglePanelKindShortcut(c *ui.Context, kind panelTabKind) {
	a.closePanelAddMenu()
	if a.panelOpen {
		if cur := a.activePanelTab(); cur != nil && cur.kind == kind {
			// 终端快捷键 ⌃` 仅在焦点正位于终端内时收起，否则优先聚焦终端输入（对齐 terminal-and-ssh.md）。
			if kind == panelTerminal && c != nil && cur.term != nil && !cur.handle.Focused(c) {
				cur.handle.Focus(c)
				c.Invalidate()
				return
			}
			a.closePanel(c)
			return
		}
	}
	switch kind {
	case panelFiles:
		a.openFilesPanel(c)
	case panelGit:
		a.openGitPanel(c)
	case panelSkinStudio:
		a.openSkinStudioPanel(c)
	case panelTerminal:
		for i := len(a.panelTabs) - 1; i >= 0; i-- {
			if a.panelTabs[i].kind == panelTerminal {
				existing := a.panelTabs[i]
				a.dropActiveStartTab()
				a.panelOpen = true
				a.activePanelTabID = existing.id
				if c != nil {
					if existing.term != nil {
						existing.handle.Focus(c)
					}
					c.Invalidate()
				}
				return
			}
		}
		a.addTerminalTab(c)
	}
}

func (a *app) selectPanelTab(c *ui.Context, id int) {
	a.closePanelAddMenu()
	a.resetAllFilesDragStates()
	if a.activePanelTabID == id {
		a.panelHeader.revealActiveTab = true
		if c != nil {
			if tab := a.activePanelTab(); tab != nil && tab.kind == panelTerminal && tab.term != nil {
				tab.handle.Focus(c)
			}
			c.Invalidate()
		}
		return
	}
	for _, tab := range a.panelTabs {
		if tab.id == id {
			a.activePanelTabID = id
			a.syncCurrentSessionPanelPersistence()
			if c != nil {
				if tab.kind == panelTerminal && tab.term != nil {
					tab.handle.Focus(c)
				}
				c.Invalidate()
			}
			return
		}
	}
}

func (a *app) closePanelTab(c *ui.Context, id int) {
	a.closePanelAddMenu()
	for _, tab := range a.panelTabs {
		if tab.id == id && a.panelTabNeedsCloseConfirm(tab) {
			a.terminalCloseConfirm = &terminalCloseConfirmState{
				tabID: tab.id,
				title: tab.label(),
			}
			return
		}
	}
	a.forceClosePanelTab(c, id)
}

func (a *app) forceClosePanelTab(c *ui.Context, id int) {
	a.closePanelAddMenu()
	idx := -1
	for i, tab := range a.panelTabs {
		if tab.id == id {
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
	tab := a.panelTabs[idx]
	if c != nil {
		tab.handle.CancelFocus(c)
	}
	a.cleanupPanelTab(tab)
	a.panelTabs = append(a.panelTabs[:idx], a.panelTabs[idx+1:]...)

	if len(a.panelTabs) == 0 {
		a.activePanelTabID = 0
		a.panelOpen = false
		a.panelHeader.maximized = false
		a.syncCurrentSessionPanelPersistence()
		if c != nil {
			if wasFocused && !a.settingsOpen && !a.modelMenuOpen && !a.hasSessionDialog() && !a.hasProjectDialog() {
				a.inputHandle.Focus(c)
			}
			c.Invalidate()
		}
		return
	}
	if a.activePanelTabID == id {
		nextIdx := min(idx, len(a.panelTabs)-1)
		next := a.panelTabs[nextIdx]
		a.activePanelTabID = next.id
		if c != nil && a.panelOpen && next.kind == panelTerminal && next.term != nil {
			next.handle.Focus(c)
		}
	}
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) cleanupPanelTab(tab *panelTab) {
	if tab == nil {
		return
	}
	switch tab.kind {
	case panelTerminal:
		a.stopTerminal(tab)
	case panelFiles:
		if tab.files != nil {
			tab.files.stopWatchers()
		}
	case panelPreview:
		if tab.preview != nil {
			tab.preview.stopLoad()
			tab.preview.cleanupMedia()
		}
	}
}
