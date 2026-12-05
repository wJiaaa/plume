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

// lookupSessionUI 仅在 UI 主线程调用：优先读取内存最新标题（a.Sessions），未命中再查 SQLite Store。
func (p *Plugin) lookupSessionUI(sessionID string) (session.Summary, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.app == nil {
		return session.Summary{}, false
	}
	if s, ok := p.app.FindSession(sid); ok {
		return s, true
	}
	if p.app.RT != nil && p.app.RT.Store != nil {
		if s, err := p.app.RT.Store.Get(context.Background(), sid); err == nil {
			return s, true
		}
	}
	return session.Summary{}, false
}

func (p *Plugin) resolveTopParentID(rawID string) string {
	sid := strings.TrimSpace(rawID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	if sid == "" {
		return ""
	}
	if sum, ok := p.lookupSessionUI(sid); ok && sum.IsChild() {
		return strings.TrimSpace(sum.ParentSessionID)
	}
	return sid
}

func (p *Plugin) resolvedDefaultModelFor(parent session.Summary) string {
	prefModel := strings.TrimSpace(p.prefs.DefaultModelID)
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
	parent, _ := p.lookupSessionUI(pid)
	modelID := p.resolvedDefaultModelFor(parent)

	var created session.Summary
	if p.app != nil && p.app.RT.Store != nil {
		sum, err := p.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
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
	if sum, ok := p.lookupSessionUI(sid); ok && sum.MessageCount > 0 {
		return true
	}
	if p.app.RT.Store != nil {
		if msgs, err := p.app.RT.Store.Messages(context.Background(), sid); err == nil && len(msgs) > 0 {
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
		if p.shellHost.StopSession != nil {
			p.shellHost.StopSession(sid)
		} else if v := a.Views[sid]; v != nil && v.Cancel != nil {
			v.Cancel()
			v.Cancel = nil
		}
		a.DismissApprovalsForSession(sid)
		a.RT.OnSessionDeleted(sid)
		if a.RT.Store != nil {
			_, _ = a.RT.Store.DeleteTree(context.Background(), sid)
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
	delete(p.unreadSideIDs, sid)
	p.mu.RLock()
	ms, ch := p.marks, p.changes
	p.mu.RUnlock()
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
	if p.app != nil && p.shellHost.OpenSession != nil {
		p.shellHost.OpenSession(sid)
	}
}

func (p *Plugin) sendToSessionView(sessionID, text string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	a := p.app
	if a == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	v := p.ensureSessionView(sessionID)
	if p.shellHost.SendMessageToViewWithDelivery != nil {
		p.shellHost.SendMessageToViewWithDelivery(v, false, text, atts, quotes, commands.DeliveryDefault, false)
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

func (p *Plugin) cancelInFlightTasksOnParentTruncated(parentID string) {
	if p.app == nil || strings.TrimSpace(parentID) == "" {
		return
	}
	ctx := context.Background()
	removedIDs := map[string]bool{}
	if p.app.RT.ChildTasks != nil {
		for _, tk := range p.app.RT.ChildTasks.ListForParent(parentID) {
			if tk.Status.IsTerminal() {
				continue
			}
			p.app.RT.ChildTasks.Cancel(tk.ID, "parent_truncated")
			removedIDs[tk.ID] = true
		}
	}
	if p.app.RT.Store != nil {
		if items, err := p.app.RT.Store.ListQueue(ctx, parentID); err == nil {
			for _, it := range items {
				if removedIDs[it.ID] || (it.Origin == "child" && it.FromPlugin == sidechatdomain.PluginID) {
					_ = p.app.RT.Store.RemoveQueueItem(ctx, parentID, it.ID)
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
	copied := append([]string(nil), removedCallIDs...)
	// store.OnTruncated 来自后台截断协程，统一派发回 UI 主线程清理 dispatchCards 与内存队列，零锁零竞态。
	p.runOnUI(func() {
		var taskIDs []string
		for _, callID := range copied {
			cardKey := "dispatch-" + sideID + "-" + callID
			if st, ok := p.dispatchCards[cardKey]; ok && st != nil {
				if st.DispatchedTask != "" {
					taskIDs = append(taskIDs, st.DispatchedTask)
				}
				delete(p.dispatchCards, cardKey)
			}
		}
		for _, tid := range taskIDs {
			p.cancelDispatchedTask(parentID, tid)
		}
	})
}
