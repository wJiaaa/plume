// parent_ops.go 实现 L1 ParentController 的宿主状态适配与会话/偏好基础查询辅助。
package sidechat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
)

func (p *Plugin) toolDeps() sidechatdomain.ToolDeps {
	a := p.app
	var store *session.Store
	if a != nil {
		a.AgentRuntime.EnsureCollabRuntime()
		store = a.Store
	}
	deps := sidechatdomain.ToolDeps{
		Store: store,
		SessionLookup: func(_ context.Context, sid string) (session.Summary, bool) {
			return p.lookupSessionSync(sid)
		},
		ListSessions: func(ctx context.Context) ([]session.Summary, error) {
			return p.allSessions(ctx), nil
		},
		Parent: &appParentController{plugin: p},
	}
	if a != nil {
		deps.ChildTasks = a.AgentRuntime.ChildTasks
		deps.LetterLedger = a.AgentRuntime.LetterLedger
		deps.CollabHub = a.AgentRuntime.CollabHub
		deps.PeerPacer = a.AgentRuntime.PeerPacer
	}
	return deps
}

func (p *Plugin) allSessions(ctx context.Context) []session.Summary {
	if p.app == nil {
		return nil
	}
	if p.app.Store != nil {
		listed, err := p.app.Store.List(ctx)
		if err != nil {
			return nil
		}
		return listed
	}
	out := make([]session.Summary, len(p.app.Sessions))
	copy(out, p.app.Sessions)
	return out
}

func (p *Plugin) nextTabID(parentID string) string {
	p.mu.Lock()
	p.tabSeq++
	seq := p.tabSeq
	p.mu.Unlock()
	return fmt.Sprintf("sc-%s-%d", strings.TrimSpace(parentID), seq)
}

func (p *Plugin) savePrefsLocked() {
	prefs := p.prefs
	host := p.host
	p.mu.Unlock()
	if host != nil && host.Prefs() != nil {
		_ = host.Prefs().Save(prefs)
	}
	p.mu.Lock()
}

func (p *Plugin) lookupSessionUI(sessionID string) (session.Summary, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.app == nil {
		return session.Summary{}, false
	}
	if s, ok := p.app.FindSession(sid); ok {
		return s, true
	}
	if p.app.Store != nil {
		if s, err := p.app.Store.Get(context.Background(), sid); err == nil {
			return s, true
		}
	}
	return session.Summary{}, false
}

func (p *Plugin) lookupSessionSync(sessionID string) (session.Summary, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.app == nil {
		return session.Summary{}, false
	}
	if p.app.Store != nil {
		if s, err := p.app.Store.Get(context.Background(), sid); err == nil {
			return s, true
		}
		return session.Summary{}, false
	}
	return p.app.FindSession(sid)
}

func (p *Plugin) isSessionPlanMode(sessionID string) bool {
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	if p.app.Store != nil {
		if rec, err := p.app.Store.Context(context.Background(), sessionID); err == nil {
			return rec.PlanMode
		}
	}
	ch := make(chan bool, 1)
	if !p.runOnUISync(context.Background(), func() {
		ch <- p.app.AgentRuntime.Workflow.PlanModeBySess != nil && p.app.AgentRuntime.Workflow.PlanModeBySess[sessionID]
	}) {
		return false
	}
	return <-ch
}

func (p *Plugin) runOnUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(fn)
		return
	}
	fn()
}

func (p *Plugin) runOnUISync(ctx context.Context, fn func()) bool {
	if fn == nil {
		return true
	}
	if p.app == nil || p.app.Update == nil {
		fn()
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	life := p.app.LifeCtx
	if life == nil {
		life = context.Background()
	}
	if ctx.Err() != nil || life.Err() != nil {
		return false
	}
	done := make(chan struct{})
	p.app.Update(func() {
		fn()
		close(done)
	})
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	case <-life.Done():
		return false
	}
}

func newUIID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

type appParentController struct {
	plugin *Plugin
}

func (c *appParentController) Status(parentID string) sidechatdomain.ParentStatus {
	a := c.plugin.app
	if a == nil {
		return sidechatdomain.ParentStatus{}
	}
	st := sidechatdomain.ParentStatus{PlanMode: c.plugin.isSessionPlanMode(parentID)}
	if s, ok := c.plugin.lookupSessionSync(parentID); ok {
		st.Title = s.Title
	}
	type uiSnap struct {
		running, plan bool
		queued, apps  int
	}
	ch := make(chan uiSnap, 1)
	if c.plugin.runOnUISync(context.Background(), func() {
		snap := uiSnap{running: a.IsRunning(parentID)}
		if a.AgentRuntime.Workflow.PlanModeBySess != nil {
			snap.plan = a.AgentRuntime.Workflow.PlanModeBySess[parentID]
		}
		if v := a.Views[parentID]; v != nil {
			snap.queued = len(v.Queue)
		}
		for _, pa := range a.Approvals {
			if pa != nil && pa.Req.SessionID == parentID {
				snap.apps++
			}
		}
		ch <- snap
	}) {
		snap := <-ch
		st.Running = snap.running
		st.PlanMode = st.PlanMode || snap.plan
		st.QueuedCount = snap.queued
		st.PendingApprovals = snap.apps
	}
	return st
}

func (c *appParentController) Stop(_ context.Context, parentID string) error {
	a := c.plugin.app
	if a == nil {
		return errors.New("app unavailable")
	}
	c.plugin.runOnUI(func() {
		if a.Bus.StopSession != nil {
			a.Bus.StopSession(parentID)
		} else if v := a.Views[parentID]; v != nil && v.Cancel != nil {
			v.Cancel()
			v.Cancel = nil
		}
		a.AgentRuntime.OnSessionStopped(parentID)
	})
	return nil
}

func (c *appParentController) Resume(_ context.Context, parentID string) error {
	a := c.plugin.app
	if a == nil {
		return errors.New("app unavailable")
	}
	c.plugin.runOnUI(func() {
		if a.Bus.ContinueSession != nil {
			a.Bus.ContinueSession(parentID)
		}
	})
	return nil
}

func (c *appParentController) EnqueueFromChild(ctx context.Context, parentID, childID, title, instruction string) (session.QueueItem, error) {
	a := c.plugin.app
	if a == nil {
		return session.QueueItem{}, errors.New("app unavailable")
	}
	item := session.QueueItem{
		ID:          newUIID("sctask"),
		Text:        instruction,
		Preview:     title,
		DisplayText: instruction,
		Origin:      "child",
		ChildID:     childID,
		FromPlugin:  sidechatdomain.PluginID,
		CreatedAt:   time.Now().UnixMilli(),
	}
	if a.Store != nil {
		saved, err := a.Store.Enqueue(ctx, parentID, item)
		if err != nil {
			return session.QueueItem{}, err
		}
		item = saved
	}
	c.plugin.runOnUI(func() {
		if v := c.plugin.ensureSessionView(parentID); v != nil {
			v.Queue = append(v.Queue, item)
		}
	})
	return item, nil
}

func (c *appParentController) ClearChildQueue(ctx context.Context, parentID string) (int, error) {
	a := c.plugin.app
	if a == nil {
		return 0, nil
	}
	cleared := 0
	if a.Store != nil {
		if items, err := a.Store.ListQueue(ctx, parentID); err == nil {
			for _, it := range items {
				if it.Origin == "child" && a.Store.RemoveQueueItem(ctx, parentID, it.ID) == nil {
					cleared++
				}
			}
		}
	}
	ch := make(chan int, 1)
	if c.plugin.runOnUISync(ctx, func() {
		v := a.Views[parentID]
		if v == nil || len(v.Queue) == 0 {
			ch <- 0
			return
		}
		kept := make([]session.QueueItem, 0, len(v.Queue))
		n := 0
		for _, it := range v.Queue {
			if it.Origin == "child" {
				n++
				continue
			}
			kept = append(kept, it)
		}
		v.Queue = kept
		ch <- n
	}) && cleared == 0 {
		cleared = <-ch
	}
	return cleared, nil
}

func (c *appParentController) AppendSyntheticNote(ctx context.Context, parentID, text string) error {
	a := c.plugin.app
	if a == nil || a.Store == nil {
		return nil
	}
	_, err := a.Store.AppendRecord(ctx, parentID, session.Record{
		Origin:     "child",
		FromPlugin: sidechatdomain.PluginID,
		Message: llm.Message{
			Role:      llm.RoleUser,
			Synthetic: true,
			Timestamp: time.Now().UnixMilli(),
			Content:   []llm.Content{{Type: "text", Text: text}},
		},
	})
	return err
}
