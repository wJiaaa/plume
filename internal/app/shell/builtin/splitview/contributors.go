// contributors.go 实现 plume.split-view 的 SidebarContributor 与 SessionEventSubscriber 扩展契约。
package splitview

import (
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/icons"
)

// --- SidebarContributor ---

// SessionBadges 返回 nil：对齐 Electron 旧版 Sidebar.tsx，侧栏仅对双屏会话做同等高亮，不叠加「左/右」角标。
func (p *Plugin) SessionBadges(_ stateplugins.SidebarSessionReq, _ locales.Messages) []stateplugins.SidebarBadge {
	return nil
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
		OnClick: func() {
			p.OpenSplit(sid)
		},
	}}
}

// InterceptSessionClick 返回 false：对齐 Electron 旧版，不拦截侧栏修饰键点击，仅通过会话菜单「打开方式 › 分屏」进入分屏。
func (p *Plugin) InterceptSessionClick(_ string, _ ui.Modifiers) bool {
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
		if !p.app.Composer.Panes.IsSplit() {
			p.ctrl.Reset()
			p.app.ChatSplit.Share = 0.5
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
		if active := a.Composer.Panes.Active(); active != nil && active.SessionID == removedID {
			curID = removedID
		}
	}
	res := p.ctrl.OnSessionRemoved(curID, removedID, archived, false)
	switch res.Action {
	case splitdomain.ActionCollapse:
		discardSessionID := removedID
		if archived {
			discardSessionID = ""
		}
		snap := p.captureDraftSnapshot(discardSessionID)
		p.drag.reset()
		a.ChatSplit.Share = p.ctrl.Share()
		p.syncPanesFromController(p.app.CurrentID)
		p.restoreDraftsAfterTransition(snap)
		p.bumpUI()
	case splitdomain.ActionClearFocused:
		mgr := a.EnsurePanes()
		if mgr != nil {
			if active := mgr.Active(); active != nil {
				active.SessionID = ""
			}
		}
		p.bumpUI()
	}
}

func (p *Plugin) syncOnExternalFocusOrOpen(sessionID string) {
	if !p.ctrl.Active() || sessionID == "" {
		return
	}
	st := p.ctrl.State()
	if sessionID != st.OtherSessionID {
		p.syncPanesFromController(p.app.CurrentID)
		p.bumpUI()
		return
	}
	// 宿主（如 openSession）直接切到了另一屏会话：从另一窗格读取原焦点会话并原子同步控制器，幂等防重复对调。
	snap := p.captureDraftSnapshot("")
	prevFocused := p.otherPaneSessionFromApp(sessionID)
	p.ctrl.SelectSession(prevFocused, sessionID)
	p.syncPanesFromController(p.app.CurrentID)
	p.restoreDraftsAfterTransition(snap)
	p.bumpUI()
}

func (p *Plugin) otherPaneSessionFromApp(focusedID string) string {
	a := p.app
	if a == nil {
		return ""
	}
	if a.Composer.Panes.Primary != nil && a.Composer.Panes.Primary.SessionID != focusedID {
		return a.Composer.Panes.Primary.SessionID
	}
	if a.Composer.Panes.Secondary != nil && a.Composer.Panes.Secondary.SessionID != focusedID {
		return a.Composer.Panes.Secondary.SessionID
	}
	return ""
}
