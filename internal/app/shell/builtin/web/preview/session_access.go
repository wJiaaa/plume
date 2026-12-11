// session_access.go 实现交互网页预览的线程安全会话只读态缓存、主线程同步查询与精确会话投递：
// 协议线程绝不无锁遍历 a.Sessions；找不到目标会话时 fail-closed 视为只读；严禁回退 a.CurrentView() 跨会话投递。
package preview

import (
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/commands"
	domain "plume/internal/plugin/builtin/web/preview"
)

const bridgeMainSyncTimeout = 2 * time.Second

type sessionAccessState struct {
	exists   bool
	readOnly bool
}

// RefreshSessionStatesOnMain 在主线程把 a.Sessions 的存在性与只读态快照原子发布到无锁状态表。
func (p *Plugin) RefreshSessionStatesOnMain() {
	if p == nil || p.app == nil {
		return
	}
	next := make(map[string]sessionAccessState, len(p.app.Sessions))
	for _, sum := range p.app.Sessions {
		id := strings.TrimSpace(sum.ID)
		if id == "" {
			continue
		}
		ro := sum.Archived || sum.IsChild() || sum.IsSubsession()
		next[id] = sessionAccessState{exists: true, readOnly: ro}
	}
	p.sessionStates.Store(&next)
}

func (p *Plugin) deleteSessionState(sid string) {
	for {
		cur := p.sessionStates.Load()
		if cur == nil {
			return
		}
		if _, ok := (*cur)[sid]; !ok {
			return
		}
		next := make(map[string]sessionAccessState, len(*cur))
		for k, v := range *cur {
			if k != sid {
				next[k] = v
			}
		}
		if p.sessionStates.CompareAndSwap(cur, &next) {
			return
		}
	}
}

// isSessionReadOnlyMain 仅由 UI 主线程调用：直读主线程会话列表并同步刷新缓存；找不到会话默认返回 true（fail-closed）。
func (p *Plugin) isSessionReadOnlyMain(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if p.app == nil || sid == "" {
		return true
	}
	p.RefreshSessionStatesOnMain()
	sum, ok := p.app.FindSession(sid)
	if !ok {
		return true
	}
	if sum.Archived || sum.IsChild() || sum.IsSubsession() {
		return true
	}
	return p.isPlanModeReadOnly(sid)
}

// isSessionReadOnlyBridge 由协议回调线程调用：绝不无锁遍历 a.Sessions，统一经 RT.CallUI 在主线程同步查询；
// 找不到目标会话或主线程超时/关闭时 fail-closed 默认返回 true。
func (p *Plugin) isSessionReadOnlyBridge(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if p.app == nil || sid == "" {
		return true
	}
	a := p.app
	tCtx, cancel := context.WithTimeout(p.lifeCtx(), bridgeMainSyncTimeout)
	defer cancel()
	var st sessionAccessState
	ok := a.RT.CallUI(tCtx, func() {
		p.RefreshSessionStatesOnMain()
		if sum, found := a.FindSession(sid); found {
			st = sessionAccessState{
				exists:   true,
				readOnly: sum.Archived || sum.IsChild() || sum.IsSubsession(),
			}
		} else {
			st = sessionAccessState{exists: false, readOnly: true}
		}
	})
	if !ok || !st.exists || st.readOnly {
		return true
	}
	return p.isPlanModeReadOnly(sid)
}

func (p *Plugin) isPlanModeReadOnly(sessionID string) bool {
	if p.app == nil || p.app.RT == nil || p.app.RT.Data == nil || p.app.RT.Data.Store == nil {
		return false
	}
	if rec, err := p.app.RT.Data.Store.Context(context.Background(), sessionID); err == nil && rec.PlanMode {
		return true
	}
	return false
}

// sendMessageToSessionOnMain 在主线程仅向精确匹配的 a.Views[sessionID] 发消息，严禁回退 a.CurrentView()。
func (p *Plugin) sendMessageToSessionOnMain(sessionID, text string) error {
	sid := strings.TrimSpace(sessionID)
	if p.app == nil || sid == "" {
		return fmt.Errorf("preview: target session unavailable")
	}
	if p.isSessionReadOnlyMain(sid) {
		return domain.ErrSendReadOnly
	}
	a := p.app
	if p.shellHost.SendMessageToViewWithDelivery == nil {
		return fmt.Errorf("preview: message delivery host unavailable")
	}
	var view *state.SessionView
	if a.Views != nil {
		view = a.Views[sid]
	}
	if view == nil {
		return fmt.Errorf("preview: target session %q is not open", sid)
	}
	p.shellHost.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.Delivery(""), false)
	return nil
}

func (p *Plugin) sendMessageToSessionFromBridge(sessionID, text string) error {
	if p.app == nil {
		return fmt.Errorf("preview: app unavailable")
	}
	tCtx, cancel := context.WithTimeout(p.lifeCtx(), bridgeMainSyncTimeout)
	defer cancel()
	var sendErr error
	ok := p.app.RT.CallUI(tCtx, func() {
		sendErr = p.sendMessageToSessionOnMain(sessionID, text)
	})
	if !ok {
		if p.lifeCtx().Err() != nil {
			return fmt.Errorf("preview: plugin shutting down")
		}
		return fmt.Errorf("preview: timed out dispatching message to session")
	}
	return sendErr
}
