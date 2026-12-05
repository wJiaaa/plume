// contributors.go 实现 plume.split-view 的 SidebarContributor、CommandContributor 与 SessionEventSubscriber 扩展契约。
package splitview

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// --- SidebarContributor ---

// SessionBadges 在分屏可见时为左右两屏对应的侧栏会话行提供语义轻徽标（焦点屏使用强调色，非焦点屏柔淡显示）。
func (p *Plugin) SessionBadges(req stateplugins.SidebarSessionReq, pal theme.Palette, m locales.Messages) []stateplugins.SidebarBadge {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil || req.SessionID == "" {
		return nil
	}
	if !p.isSplitVisibleNow() {
		return nil
	}
	st := p.ctrl.State()
	leftID, leftFocused := p.app.CurrentID, true
	rightID, rightFocused := st.OtherSessionID, false
	if st.OtherSide == splitdomain.SideLeft {
		leftID, leftFocused = st.OtherSessionID, false
		rightID, rightFocused = p.app.CurrentID, true
	}

	switch req.SessionID {
	case leftID:
		col, muted := pal.InkFaint, true
		if leftFocused {
			col, muted = pal.Accent, false
		}
		return []stateplugins.SidebarBadge{{
			Key:     "split-left",
			Label:   m.SplitBadgeLeft(),
			Tooltip: m.SplitBadgeLeftTooltip(),
			Color:   col,
			Muted:   muted,
		}}
	case rightID:
		col, muted := pal.InkFaint, true
		if rightFocused {
			col, muted = pal.Accent, false
		}
		return []stateplugins.SidebarBadge{{
			Key:     "split-right",
			Label:   m.SplitBadgeRight(),
			Tooltip: m.SplitBadgeRightTooltip(),
			Color:   col,
			Muted:   muted,
		}}
	default:
		return nil
	}
}

// SessionMenuItems 在侧栏会话「打开方式」子菜单注入「分屏」项；标题栏菜单（InTitleBar == true）省略。
func (p *Plugin) SessionMenuItems(req stateplugins.SidebarSessionReq, m locales.Messages) []stateplugins.SidebarMenuItem {
	if !p.enabled.Load() || req.InTitleBar || req.SessionID == "" {
		return nil
	}
	sid := req.SessionID
	return []stateplugins.SidebarMenuItem{{
		Key:       "splitview-open-in",
		Placement: stateplugins.SidebarMenuOpenIn,
		Icon:      icons.Columns,
		Title:     m.SplitMenuOpenIn(),
		OnClick: func(c *ui.Context) {
			p.OpenSplit(c, sid)
		},
	}}
}

// InterceptSessionClick 在用户按住 Cmd 或 Alt 点击侧栏会话时直接拦截并在分屏中打开。
func (p *Plugin) InterceptSessionClick(c *ui.Context, sessionID string, mods ui.Modifiers) bool {
	if !p.enabled.Load() || sessionID == "" {
		return false
	}
	if mods&(ui.Cmd|ui.Alt) == 0 {
		return false
	}
	p.OpenSplit(c, sessionID)
	return true
}

// --- CommandContributor ---

// CmdKEntries 向 Cmd+K 命令面板注册开关分屏、切换分屏焦点、关闭当前分屏与重置分屏比例四项快捷命令。
func (p *Plugin) CmdKEntries(_ string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() {
		return nil
	}
	toggleTitle := m.SplitCmdToggle()
	if p.ctrl.Active() {
		toggleTitle = m.SplitCmdCloseOther()
	}
	return []stateplugins.PluginCmdKEntry{
		{
			ID:       "splitview-toggle",
			Group:    m.CmdKGroupAction(),
			Title:    toggleTitle,
			Subtitle: kit.ShortcutLabel("\\"),
			Keywords: []string{"split", "split view", "分屏", "双屏", "toggle", m.SplitCmdToggle(), m.SplitCmdOpen()},
			Icon:     icons.Columns,
			Run:      func(c *ui.Context) { p.ToggleSplit(c) },
		},
		{
			ID:       "splitview-focus-other",
			Group:    m.CmdKGroupAction(),
			Title:    m.SplitCmdFocusOther(),
			Subtitle: focusShortcutLabel(),
			Keywords: []string{"split", "focus", "switch", "分屏", "焦点", "切换"},
			Icon:     icons.ArrowRightLeft,
			Run:      func(c *ui.Context) { p.FocusOther(c) },
		},
		{
			ID:       "splitview-close-current",
			Group:    m.CmdKGroupAction(),
			Title:    m.SplitCmdCloseCurrent(),
			Keywords: []string{"split", "close", "分屏", "关闭"},
			Icon:     icons.Close,
			Run: func(c *ui.Context) {
				if p.app != nil {
					p.CloseScreen(c, p.app.CurrentID)
				}
			},
		},
		{
			ID:       "splitview-reset-ratio",
			Group:    m.CmdKGroupAction(),
			Title:    m.SplitCmdResetRatio(),
			Subtitle: m.SplitSettingsPreset5050(),
			Keywords: []string{"split", "ratio", "reset", "50", "分屏", "比例", "重置"},
			Icon:     icons.RotateCcw,
			Run:      func(_ *ui.Context) { p.persistShare(splitdomain.DefaultShare) },
		},
	}
}

// SlashCommands 双会话分屏不注册斜杠命令。
func (p *Plugin) SlashCommands(_ locales.Messages) []commands.Entry {
	return nil
}

// HandleGlobalShortcut 响应 Cmd+\（开关分屏）与 Cmd+Alt+Left/Right（左右焦点切换）。
func (p *Plugin) HandleGlobalShortcut(c *ui.Context, _ string) bool {
	if !p.enabled.Load() || c == nil {
		return false
	}
	if c.Shortcut(ui.Cmd, ui.KeyBackslash) {
		p.ToggleSplit(c)
		return true
	}
	if p.ctrl.Active() {
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyLeft) {
			p.FocusPane(c, splitdomain.PaneLeftID)
			return true
		}
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyRight) {
			p.FocusPane(c, splitdomain.PaneRightID)
			return true
		}
	}
	return false
}

// --- SessionEventSubscriber ---

// OnSessionEvent 监听会话删除、归档、打开与窗格焦点变更事件，确保控制器状态与 a.Panes 严格同步。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || p.app == nil {
		return
	}
	switch ev.Kind {
	case stateplugins.EventSessionDeleted:
		p.handleSessionRemoval(ev.SessionID, false)
	case stateplugins.EventSessionArchived:
		if ev.Archived {
			p.handleSessionRemoval(ev.SessionID, true)
		}
	case stateplugins.EventPaneFocusChanged:
		p.syncOnExternalFocusOrOpen(ev.SessionID)
	case stateplugins.EventSessionOpened:
		if !p.ctrl.Active() {
			return
		}
		if !p.app.Panes.IsSplit() {
			p.ctrl.Reset()
			p.drag.reset()
			return
		}
		p.syncOnExternalFocusOrOpen(ev.SessionID)
	}
}

func (p *Plugin) handleSessionRemoval(removedID string, archived bool) {
	if removedID == "" || !p.ctrl.Active() {
		return
	}
	a := p.app
	curID := a.CurrentID
	if curID != removedID {
		if active := a.Panes.Active(); active != nil && active.SessionID == removedID {
			curID = removedID
		}
	}
	res := p.ctrl.OnSessionRemoved(curID, removedID, archived, false)
	switch res.Action {
	case splitdomain.ActionCollapse:
		snap := p.captureDraftSnapshot()
		p.drag.reset()
		p.syncPanesFromController()
		p.restoreDraftsAfterTransition(snap)
	case splitdomain.ActionClearFocused:
		mgr := a.EnsurePanes()
		if mgr != nil {
			if active := mgr.Active(); active != nil {
				active.SessionID = ""
			}
		}
	}
}

func (p *Plugin) syncOnExternalFocusOrOpen(sessionID string) {
	if !p.ctrl.Active() || sessionID == "" {
		return
	}
	st := p.ctrl.State()
	if sessionID != st.OtherSessionID {
		p.syncPanesFromController()
		return
	}
	// 宿主（如 openSession）直接切到了另一屏会话：从另一窗格读取原焦点会话并原子同步控制器，幂等防重复对调。
	snap := p.captureDraftSnapshot()
	prevFocused := p.otherPaneSessionFromApp(sessionID)
	p.ctrl.SelectSession(prevFocused, sessionID)
	p.syncPanesFromController()
	p.restoreDraftsAfterTransition(snap)
}

func (p *Plugin) otherPaneSessionFromApp(focusedID string) string {
	a := p.app
	if a == nil {
		return ""
	}
	if a.Panes.Primary != nil && a.Panes.Primary.SessionID != focusedID {
		return a.Panes.Primary.SessionID
	}
	if a.Panes.Secondary != nil && a.Panes.Secondary.SessionID != focusedID {
		return a.Panes.Secondary.SessionID
	}
	return ""
}

func focusShortcutLabel() string {
	if runtime.GOOS == "darwin" {
		return "⌥⌘← / ⌥⌘→"
	}
	return "Ctrl+Alt+← / →"
}
