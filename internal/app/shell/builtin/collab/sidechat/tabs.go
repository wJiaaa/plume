// tabs.go 管理侧边聊天多标签与真子会话的创建、关闭删除（DeleteTree）、面板开关、审批认领同步与消息投递。
package sidechat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
)

func (p *Plugin) resolveTopParentID(rawID string) string {
	sid := strings.TrimSpace(rawID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	if sid == "" {
		return ""
	}
	if sum, ok := p.lookupSessionSync(sid); ok && sum.IsChild() {
		return strings.TrimSpace(sum.ParentSessionID)
	}
	return sid
}

func (p *Plugin) resolvedDefaultModelFor(parent session.Summary) string {
	p.mu.RLock()
	prefModel := strings.TrimSpace(p.prefs.DefaultModelID)
	p.mu.RUnlock()
	if prefModel != "" {
		return prefModel
	}
	if strings.TrimSpace(parent.Model) != "" {
		return parent.Model
	}
	if p.app != nil {
		if m, ok := p.app.ActiveModel(); ok {
			return m.Id
		}
	}
	return ""
}

// createSideChatSession 为指定顶层主会话立即创建真子会话（Owner == "plume.side-chat"），同步入库与内存视图。
func (p *Plugin) createSideChatSession(parentID, tabTitle string) (session.Summary, error) {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return session.Summary{}, errors.New("sidechat: parent session required")
	}
	parent, _ := p.lookupSessionSync(pid)
	modelID := p.resolvedDefaultModelFor(parent)

	var created session.Summary
	if p.app != nil && p.app.Store != nil {
		sum, err := p.app.Store.CreateWithOptions(context.Background(), session.CreateOptions{
			ProjectID:      parent.ProjectID,
			CWD:            parent.CWD,
			ParentID:       pid,
			Owner:          sidechatdomain.OwnerID,
			Title:          tabTitle,
			Model:          modelID,
			ThinkingEffort: parent.ThinkingEffort,
			Kind:           "sidechat",
		})
		if err != nil {
			return session.Summary{}, err
		}
		created = sum
	} else {
		now := time.Now().UnixMilli()
		created = session.Summary{
			ID:              newUIID("side"),
			Title:           tabTitle,
			ProjectID:       parent.ProjectID,
			CWD:             parent.CWD,
			ParentSessionID: pid,
			Owner:           sidechatdomain.OwnerID,
			Model:           modelID,
			ThinkingEffort:  parent.ThinkingEffort,
			Kind:            "sidechat",
			CreatedAt:       now,
			UpdatedAt:       now,
		}
	}

	if p.app != nil {
		p.app.Sessions = append(p.app.Sessions, created)
		p.ensureSessionView(created.ID)
	}
	return created, nil
}

// openNewSideTab 为父会话新开一个侧边聊天标签：立即创建真子会话、写入 bindings.json 并切换激活。
func (p *Plugin) openNewSideTab(parentID string, m sideMessages) (tabID, sideID string, err error) {
	pid := p.resolveTopParentID(parentID)
	if pid == "" {
		return "", "", errors.New("sidechat: no active main session")
	}
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	if bs == nil {
		return "", "", errors.New("sidechat: binding store unavailable")
	}

	tabIndex := len(bs.TabsForParent(pid)) + 1
	tabID = p.nextTabID(pid)
	title := m.TabDefaultTitle(tabIndex)

	child, err := p.createSideChatSession(pid, title)
	if err != nil {
		return "", "", err
	}
	if _, err := bs.Bind(tabID, pid, child.ID); err != nil {
		p.deleteSideChatSession(child.ID)
		return "", "", err
	}

	p.mu.Lock()
	p.activeTabByParent[pid] = tabID
	delete(p.unreadSideIDs, child.ID)
	p.mu.Unlock()
	return tabID, child.ID, nil
}

// ensureActiveSideTab 确保父会话存在至少一个激活的侧边聊天标签；reuseVisible=false 时始终新建一个标签。
func (p *Plugin) ensureActiveSideTab(parentID string, reuseVisible bool, m sideMessages) (tabID, sideID string, err error) {
	pid := p.resolveTopParentID(parentID)
	if pid == "" {
		return "", "", errors.New("sidechat: no active main session")
	}
	p.mu.RLock()
	bs := p.bindings
	curTabID := p.activeTabByParent[pid]
	p.mu.RUnlock()
	if bs == nil {
		return "", "", errors.New("sidechat: binding store unavailable")
	}

	tabs := bs.TabsForParent(pid)
	if reuseVisible && len(tabs) > 0 {
		for _, entry := range tabs {
			if entry.TabID == curTabID && entry.Binding.SideID() != "" {
				p.selectSideTab(pid, entry.TabID, entry.Binding.SideID())
				return entry.TabID, entry.Binding.SideID(), nil
			}
		}
		for _, entry := range tabs {
			if entry.Binding.SideID() != "" {
				p.selectSideTab(pid, entry.TabID, entry.Binding.SideID())
				return entry.TabID, entry.Binding.SideID(), nil
			}
		}
	}
	return p.openNewSideTab(pid, m)
}

func (p *Plugin) selectSideTab(parentID, tabID, sideID string) {
	p.mu.Lock()
	p.activeTabByParent[parentID] = tabID
	if sideID != "" {
		delete(p.unreadSideIDs, sideID)
	}
	p.mu.Unlock()
}

// closeSideTab 立即关闭标签、记入 bindings.closed 防止迟到复活，并调用 DeleteTree 永久删除子会话。
func (p *Plugin) closeSideTab(parentID, tabID string) {
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	if bs == nil {
		return
	}
	removed, _, _ := bs.Close(tabID)
	sideID := removed.SideID()
	if sideID != "" {
		p.deleteSideChatSession(sideID)
	}

	remaining := bs.TabsForParent(parentID)
	p.mu.Lock()
	if p.activeTabByParent[parentID] == tabID {
		if len(remaining) > 0 {
			p.activeTabByParent[parentID] = remaining[0].TabID
			if sid := remaining[0].Binding.SideID(); sid != "" {
				delete(p.unreadSideIDs, sid)
			}
		} else {
			delete(p.activeTabByParent, parentID)
		}
	}
	p.mu.Unlock()
	p.SyncApprovalClaims()
}

func (p *Plugin) deleteSideChatSession(sideID string) {
	sid := strings.TrimSpace(sideID)
	if sid == "" {
		return
	}
	a := p.app
	if a != nil {
		if a.Bus.StopSession != nil {
			a.Bus.StopSession(sid)
		} else if v := a.Views[sid]; v != nil && v.Cancel != nil {
			v.Cancel()
			v.Cancel = nil
		}
		a.DismissApprovalsForSession(sid)
		a.AgentRuntime.OnSessionDeleted(sid)
		if a.Store != nil {
			_, _ = a.Store.DeleteTree(context.Background(), sid)
		}
		delete(a.Views, sid)
		kept := a.Sessions[:0]
		for _, s := range a.Sessions {
			if s.ID != sid {
				kept = append(kept, s)
			}
		}
		a.Sessions = kept
	}
	p.mu.Lock()
	ms, ch := p.marks, p.changes
	delete(p.unreadSideIDs, sid)
	p.mu.Unlock()
	if ms != nil {
		_ = ms.ForgetSession(sid)
	}
	if ch != nil {
		ch.ForgetSession(sid)
	}
}

// EnsurePanelOpen 打开右侧面板并切换至 side-chat 标签页。
func (p *Plugin) EnsurePanelOpen(c *ui.Context, m sideMessages) *state.PanelTab {
	a := p.app
	if a == nil {
		return nil
	}
	kind := state.PanelTabKind(sidechatdomain.PanelKind)
	if existing := a.FindPanelTabByKind(kind); existing != nil {
		a.DropActiveStartTab()
		a.PanelOpen = true
		a.ActivePanelTabID = existing.Id
		existing.Title = m.PanelTitle()
		if a.Bus.SyncCurrentSessionPanelPersistence != nil {
			a.Bus.SyncCurrentSessionPanelPersistence()
		}
		if c != nil {
			c.Invalidate()
		}
		return existing
	}
	a.NextPanelTabID++
	tab := &state.PanelTab{
		Id:    a.NextPanelTabID,
		Kind:  kind,
		Title: m.PanelTitle(),
	}
	a.PanelOpen = true
	a.InsertPanelTab(tab)
	if a.Bus.SyncCurrentSessionPanelPersistence != nil {
		a.Bus.SyncCurrentSessionPanelPersistence()
	}
	if c != nil {
		c.Invalidate()
	}
	return tab
}

// ToggleSideChatPanel 响应 ⌥⌘S 与 Cmd+K 开关侧边聊天面板；收起时立即释放审批认领退回主输入框上方。
func (p *Plugin) ToggleSideChatPanel(c *ui.Context, activeSessionID string) {
	a := p.app
	if a == nil || !p.enabled.Load() {
		return
	}
	kind := state.PanelTabKind(sidechatdomain.PanelKind)
	if a.PanelOpen {
		if cur := a.ActivePanelTab(); cur != nil && cur.Kind == kind {
			a.PanelOpen = false
			p.childPane.ReleaseAll()
			if a.Bus.SyncCurrentSessionPanelPersistence != nil {
				a.Bus.SyncCurrentSessionPanelPersistence()
			}
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	m := msgFor(c, locales.Messages{})
	tab := p.EnsurePanelOpen(c, m)
	if pid := p.resolveTopParentID(activeSessionID); pid != "" {
		_, _, _ = p.ensureActiveSideTab(pid, true, m)
	}
	if c != nil && tab != nil {
		p.childPane.FocusComposer(c, sideChatPaneID(tab.Id))
	}
}

// SyncApprovalClaims 在面板收起或切到非侧边聊天标签时释放全部审批认领，使审批卡立即退回主输入框上方。
func (p *Plugin) SyncApprovalClaims() {
	if !p.isSideChatPanelShowing() {
		p.childPane.ReleaseAll()
	}
}

func (p *Plugin) isSideChatPanelShowing() bool {
	if !p.enabled.Load() || p.app == nil || !p.app.PanelOpen {
		return false
	}
	cur := p.app.ActivePanelTab()
	return cur != nil && cur.Kind == state.PanelTabKind(sidechatdomain.PanelKind)
}

func (p *Plugin) isSideSessionVisibleOnScreen(parentID, sideID string) bool {
	if !p.isSideChatPanelShowing() || p.app == nil {
		return false
	}
	if p.resolveTopParentID(p.app.ActiveSessionID()) != parentID {
		return false
	}
	return p.ActiveSideSession(parentID) == sideID
}

func (p *Plugin) openSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.OpenSession(sid, stateplugins.OpenSessionOptions{
			Target:   stateplugins.OpenTargetDefault,
			Focus:    true,
			MarkRead: true,
		})
		return
	}
	if p.app != nil && p.app.Bus.OpenSession != nil {
		p.app.Bus.OpenSession(sid)
	}
}

func (p *Plugin) sendToSessionView(sessionID, text string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	a := p.app
	if a == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	v := p.ensureSessionView(sessionID)
	if a.Bus.SendMessageToViewWithDelivery != nil {
		a.Bus.SendMessageToViewWithDelivery(v, false, text, atts, quotes, commands.DeliveryDefault, false)
		return
	}
	v.Queue = append(v.Queue, session.QueueItem{
		ID:          newUIID("q"),
		Text:        text,
		Preview:     text,
		DisplayText: text,
		CreatedAt:   time.Now().UnixMilli(),
	})
}
