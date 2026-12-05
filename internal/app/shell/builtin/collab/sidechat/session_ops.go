// session_ops.go 管理侧边聊天真子会话的创建、消息检查、永久删除（DeleteTree）、跳转打开与消息投递。
package sidechat

import (
	"context"
	"errors"
	"strings"
	"time"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/core/session"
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
func (p *Plugin) createSideChatSession(parentID string) (session.Summary, error) {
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

func (p *Plugin) sideSessionHasMessages(sideID string) bool {
	sid := strings.TrimSpace(sideID)
	if sid == "" || p.app == nil {
		return false
	}
	if v := p.app.Views[sid]; v != nil && len(v.Messages) > 0 {
		return true
	}
	if sum, ok := p.lookupSessionSync(sid); ok && sum.MessageCount > 0 {
		return true
	}
	if p.app.Store != nil {
		if msgs, err := p.app.Store.Messages(context.Background(), sid); err == nil && len(msgs) > 0 {
			return true
		}
	}
	return false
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

func (p *Plugin) ensureSessionView(sessionID string) *state.SessionView {
	a := p.app
	if a == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	if a.Views == nil {
		a.Views = map[string]*state.SessionView{}
	}
	if v := a.Views[sessionID]; v != nil {
		return v
	}
	v := &state.SessionView{
		Id:            sessionID,
		GroupExpanded: map[string]bool{},
		QnavHovered:   -1,
	}
	a.Views[sessionID] = v
	return v
}

func (p *Plugin) reconcileLiveSessions() {
	if p.app == nil {
		return
	}
	live := map[string]bool{}
	if p.app.Store != nil {
		if all, err := p.app.Store.List(context.Background()); err == nil {
			for _, s := range all {
				live[s.ID] = true
			}
		}
	}
	for _, s := range p.app.Sessions {
		if s.ID != "" {
			live[s.ID] = true
		}
	}
	if len(live) == 0 {
		return
	}
	p.mu.RLock()
	bs, ms := p.bindings, p.marks
	p.mu.RUnlock()
	if bs != nil {
		_, _ = bs.KeepOnly(live)
	}
	if ms != nil {
		_, _ = ms.KeepOnly(live)
	}
}

func (p *Plugin) hookStoreTruncation() {
	if p.app == nil || p.app.Store == nil {
		return
	}
	p.mu.Lock()
	if p.truncHooked {
		p.mu.Unlock()
		return
	}
	p.truncHooked = true
	p.mu.Unlock()

	store := p.app.Store
	store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
		sum, err := store.Get(context.Background(), sessionID)
		if err != nil {
			return
		}
		p.mu.RLock()
		ms, ch := p.marks, p.changes
		p.mu.RUnlock()
		if sum.IsChild() && sum.Owner == sidechatdomain.OwnerID {
			if ch != nil {
				ch.OnSideTruncated(sum.ParentSessionID, sum.ID)
			}
			p.cancelTasksForSideTruncatedCalls(sum.ParentSessionID, sum.ID, removedToolCallIDs)
			return
		}
		if ms != nil {
			if recs, rErr := store.Records(context.Background(), sessionID); rErr == nil {
				_ = ms.OnParentTruncated(sessionID, recs)
			}
		}
		p.cancelInFlightTasksOnParentTruncated(sessionID)
	})
}

func (p *Plugin) pruneOwnPanelTabs() {
	a := p.app
	if a == nil || len(a.PanelTabs) == 0 {
		return
	}
	kept := make([]*state.PanelTab, 0, len(a.PanelTabs))
	removedActive := false
	for _, tab := range a.PanelTabs {
		if tab != nil && tab.Kind == state.PanelTabKind(sidechatdomain.PanelKind) {
			if tab.Id == a.ActivePanelTabID {
				removedActive = true
			}
			continue
		}
		kept = append(kept, tab)
	}
	a.PanelTabs = kept
	if len(a.PanelTabs) == 0 {
		a.ActivePanelTabID = 0
		a.PanelOpen = false
	} else if removedActive {
		a.ActivePanelTabID = a.PanelTabs[0].Id
	}
}

func (p *Plugin) cancelInFlightTasksOnParentTruncated(parentID string) {
	if p.app == nil || strings.TrimSpace(parentID) == "" {
		return
	}
	ctx := context.Background()
	removedIDs := map[string]bool{}
	if p.app.AgentRuntime.ChildTasks != nil {
		for _, tk := range p.app.AgentRuntime.ChildTasks.ListForParent(parentID) {
			if tk.Status.IsTerminal() {
				continue
			}
			p.app.AgentRuntime.ChildTasks.Cancel(tk.ID, "parent_truncated")
			removedIDs[tk.ID] = true
		}
	}
	if p.app.Store != nil {
		if items, err := p.app.Store.ListQueue(ctx, parentID); err == nil {
			for _, it := range items {
				if removedIDs[it.ID] || (it.Origin == "child" && it.FromPlugin == sidechatdomain.PluginID) {
					_ = p.app.Store.RemoveQueueItem(ctx, parentID, it.ID)
					removedIDs[it.ID] = true
				}
			}
		}
	}
	if len(removedIDs) > 0 {
		p.runOnUI(func() {
			v := p.app.Views[parentID]
			if v == nil || len(v.Queue) == 0 {
				return
			}
			kept := make([]session.QueueItem, 0, len(v.Queue))
			for _, it := range v.Queue {
				if removedIDs[it.ID] || (it.Origin == "child" && it.FromPlugin == sidechatdomain.PluginID) {
					continue
				}
				kept = append(kept, it)
			}
			v.Queue = kept
		})
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
	}
}

func (p *Plugin) cancelTasksForSideTruncatedCalls(parentID, sideID string, removedCallIDs []string) {
	if len(removedCallIDs) == 0 {
		return
	}
	var taskIDs []string
	p.mu.Lock()
	for _, callID := range removedCallIDs {
		cardKey := "dispatch-" + sideID + "-" + callID
		if st, ok := p.dispatchCards[cardKey]; ok && st != nil {
			if st.DispatchedTask != "" {
				taskIDs = append(taskIDs, st.DispatchedTask)
			}
			delete(p.dispatchCards, cardKey)
		}
	}
	p.mu.Unlock()
	for _, tid := range taskIDs {
		p.cancelDispatchedTask(parentID, tid)
	}
}
