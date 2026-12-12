// Package sessions 实现 plume.sessions 会话互通内置插件的 L3 原生 MyGo UI 贡献、Agent 工具装配与生命周期事件联动。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
// plugin.go 定义统一构造入口 New(a *state.App)、插件清单、AgentContributor、SessionEventSubscriber 与目标会话跳转逻辑。
package sessions

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sessionsdomain "plume/internal/plugin/builtin/collab/sessions"
	"plume/internal/ui/tokens/icons"
)

const sessionsPluginPriority = 30

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.AgentContributor       = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor    = (*Plugin)(nil)
	_ stateplugins.CommandContributor     = (*Plugin)(nil)
	_ stateplugins.SettingsContributor    = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
)

// Plugin 是 plume.sessions 会话互通内置插件的 L3 原生宿主适配器。
// Host 定义会话互通插件对主壳层的显式回调依赖。
type Host struct {
	OpenSession func(sessionID string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type Plugin struct {
	app       *state.App
	shellHost *Host
	svc       *sessionsdomain.Service
	tools     []agent.Tool
	hooks     []agent.Hook
	mu        sync.RWMutex
	host      stateplugins.HostContext
	uiMounts  kit.UIMountHub
	live      map[string]sessionsdomain.SessionLiveInfo
	seenIDs   []string
	seenSet   map[string]struct{}
	enabled   atomic.Bool
}

// New 构造绑定指定应用状态内核的会话互通内置插件实例。
func New(a *state.App, h *Host) *Plugin {
	p := &Plugin{
		app:       a,
		shellHost: h.orEmpty(),
		live:      map[string]sessionsdomain.SessionLiveInfo{},
		seenSet:   map[string]struct{}{},
	}

	var deps sessionsdomain.HostDeps
	if a != nil {
		deps = sessionsdomain.HostDeps{
			Store:        a.RT.Data.Store,
			ListSessions: p.listSessionsSafe,
			Hub:          a.RT.Collab.Hub(),
			Ledger:       a.RT.Collab.Ledger(),
			Causes:       a.RT.Collab.Causes(),
			Pacer:        a.RT.Collab.PeerPacer,
			LiveStatus:   p.liveStatusSafe,
			OnLetterSent: func(letter delivery.PeerLetter, _ delivery.LetterReceipt) {
				p.trackLetterID(letter.ID)
				p.requestRepaint()
			},
		}
	}
	p.svc = sessionsdomain.NewService(deps)
	p.tools = p.svc.Tools()
	p.hooks = []agent.Hook{{
		Name:       "plume.sessions.prompt",
		PromptHook: p.svc.PromptHook(),
	}}
	return p
}

// Service 返回底层 L1 纯领域会话互通服务（供测试与集成核验）。
func (p *Plugin) Service() *sessionsdomain.Service {
	return p.svc
}

// Manifest 声明 plume.sessions 的保留 ID、双语展示文案、协作分类、图标与热停用能力。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             sessionsdomain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return messagesFromLocales(m).PluginName },
		Desc:           func(m locales.Messages) string { return messagesFromLocales(m).PluginDesc },
		Category:       stateplugins.CategoryCollaboration,
		Icon:           icons.MessagesSquare,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"agent.tools", "agent.hooks", "chat.cards", "commands", "settings", "events"},
	}
}

// Priority 返回会话互通插件的确定性贡献派发优先级。
func (p *Plugin) Priority() int {
	return sessionsPluginPriority
}

// Activate 激活会话互通插件：确保协作运行时就绪、挂接 LetterLedger 实时重绘通知并进入启用态。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.mu.Lock()
	p.host = ctx
	p.mu.Unlock()

	if p.app != nil {
		if ledger := p.app.RT.Collab.Ledger(); ledger != nil {
			ledger.SetOnChange(p.handleLedgerChange)
		}
	}
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用会话互通插件：解除账本回调、清空瞬态缓存并触发宿主重绘优雅退场。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)

	p.mu.Lock()
	host := p.host
	p.host = nil
	clear(p.live)
	p.mu.Unlock()

	if p.app != nil && p.app.RT.Collab.Ledger() != nil {
		p.app.RT.Collab.Ledger().SetOnChange(nil)
	}
	p.notifyUIMounts()
	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// --- AgentContributor ---

// AgentTools 返回 list_sessions、read_session 与 send_message 三个仅顶层会话可用的原生工具。
func (p *Plugin) AgentTools() []agent.Tool {
	return p.tools
}

// AgentHooks 返回承载静态 ORIGIN_SECTION 与缓存安全 ROSTER_SECTION 的系统提示词钩子。
func (p *Plugin) AgentHooks() []agent.Hook {
	return p.hooks
}

// AllowToolForSession 对本插件的三个工具严格限制仅未归档顶层会话可用；非本插件工具一律放行。
func (p *Plugin) AllowToolForSession(sessionID string, toolName string) bool {
	if !sessionsdomain.IsSessionTool(toolName) {
		return true
	}
	if !p.enabled.Load() {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return true
	}
	if sum, ok := p.findSessionSafe(sid); ok {
		return sessionsdomain.IsTopLevelVisible(sum)
	}
	return true
}

// --- SessionEventSubscriber ---

// OnSessionEvent 监听轮次起止、汇报交回及会话删除/归档事件，维护实时状态、自动结清已回复回执并清理停用态。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || p.app == nil {
		return
	}
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return
	}

	switch ev.Kind {
	case stateplugins.EventTurnStarted:
		p.mu.Lock()
		info := p.live[sid]
		info.Running = true
		p.live[sid] = info
		p.mu.Unlock()

	case stateplugins.EventTurnFinished:
		p.mu.Lock()
		info := p.live[sid]
		info.Running = false
		info.WaitingApproval = false
		p.live[sid] = info
		p.mu.Unlock()

		p.markRepliedOnTurnFinished(ev)

	case stateplugins.EventSessionDeleted:
		p.cleanupSessionState(sid, "session_deleted", true)

	case stateplugins.EventSessionArchived:
		if ev.Archived {
			p.cleanupSessionState(sid, "session_archived", false)
		}
	}
}

func (p *Plugin) markRepliedOnTurnFinished(ev stateplugins.SessionEvent) {
	ledger := p.ledger()
	if ledger == nil {
		return
	}
	outcome := strings.ToLower(strings.TrimSpace(ev.Outcome))
	if outcome != "" && outcome != "completed" && outcome != "done" {
		return
	}

	replied := 0
	if sum, ok := p.findSessionSafe(ev.SessionID); ok {
		if originID := sessionsdomain.ReportsTo(sum); originID != "" {
			replied += sessionsdomain.MarkLettersReplied(ledger, sum.ID, originID, ev.TurnID)
		}
	}
	if len(ev.Metadata) > 0 {
		if target := strings.TrimSpace(ev.Metadata["peerTo"]); target != "" {
			replied += sessionsdomain.MarkLettersReplied(ledger, ev.SessionID, target, strings.TrimSpace(ev.Metadata["letterId"]))
		}
		if target := strings.TrimSpace(ev.Metadata["reportTo"]); target != "" {
			replied += sessionsdomain.MarkLettersReplied(ledger, ev.SessionID, target, ev.TurnID)
		}
	}
	if replied > 0 {
		p.requestRepaint()
	}
}

func (p *Plugin) cleanupSessionState(sessionID, reason string, deleted bool) {
	p.mu.Lock()
	delete(p.live, sessionID)
	p.mu.Unlock()

	if p.app == nil {
		return
	}
	if hub := p.app.RT.Collab.Hub(); hub != nil {
		hub.CancelSession(sessionID, delivery.CancelClosed)
	}
	if ledger := p.app.RT.Collab.Ledger(); ledger != nil {
		ledger.CloseForSession(sessionID, reason)
	}
	if deleted && p.app.RT.Collab.PeerPacer != nil {
		p.app.RT.Collab.PeerPacer.ForgetSession(sessionID)
	}
	p.requestRepaint()
}

func (p *Plugin) handleLedgerChange(rec delivery.LetterReceipt) {
	if !p.enabled.Load() {
		return
	}
	p.trackLetterID(rec.Letter.ID)
	// 新来信入队时，同步把收件方此前发给发件方的未终结来信标记为已回复（覆盖其他插件经账本发信的路径）。
	if rec.Fate == delivery.LetterQueued {
		if ledger := p.ledger(); ledger != nil {
			sessionsdomain.MarkLettersReplied(ledger, rec.Letter.FromSessionID, rec.Letter.ToSessionID, rec.Letter.ID)
		}
	}
	p.requestRepaint()
}

func (p *Plugin) trackLetterID(letterID string) {
	id := strings.TrimSpace(letterID)
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.seenSet[id]; exists {
		return
	}
	p.seenSet[id] = struct{}{}
	p.seenIDs = append(p.seenIDs, id)
	for len(p.seenIDs) > delivery.FatesKept {
		old := p.seenIDs[0]
		p.seenIDs = p.seenIDs[1:]
		delete(p.seenSet, old)
	}
}

func (p *Plugin) ledger() *delivery.LetterLedger {
	if p == nil || p.app == nil {
		return nil
	}
	return p.app.RT.Collab.Ledger()
}

func (p *Plugin) requestRepaint() {
	p.notifyUIMounts()
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Dispatch(func() {})
	}
}

func (p *Plugin) openTargetSession(sessionID string) {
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
	if p.app == nil {
		return
	}
	if p.shellHost.OpenSession != nil {
		p.shellHost.OpenSession(sid)
		return
	}
	// 无 OpenSession 回调时的双分屏原地切焦兜底（生产环境由 shell 注入 sessions.OpenSession）。
	if p.app.Composer.Panes.IsSplit() {
		if other := p.app.Composer.Panes.PaneForSession(sid); other != nil {
			p.app.Composer.Panes.SetActive(other.ID)
			p.app.CommitActiveSession(sid)
		}
	}
}

func (p *Plugin) listSessionsSafe(ctx context.Context) ([]session.Summary, error) {
	if p == nil || p.app == nil {
		return nil, nil
	}
	if p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
		return p.app.RT.Data.Store.List(ctx)
	}
	if p.app.RT != nil && p.app.RT.HasDispatch() {
		return nil, nil
	}
	out := make([]session.Summary, len(p.app.Sessions))
	copy(out, p.app.Sessions)
	return out, nil
}

func (p *Plugin) findSessionSafe(sessionID string) (session.Summary, bool) {
	if p == nil || p.app == nil || sessionID == "" {
		return session.Summary{}, false
	}
	if p.app.RT != nil && p.app.RT.Data != nil && p.app.RT.Data.Store != nil {
		if s, err := p.app.RT.Data.Store.Get(context.Background(), sessionID); err == nil {
			return s, true
		}
		return session.Summary{}, false
	}
	if p.app.RT != nil && p.app.RT.HasDispatch() {
		return session.Summary{}, false
	}
	return p.app.FindSession(sessionID)
}

func (p *Plugin) liveStatusSafe(sessionID string) sessionsdomain.SessionLiveInfo {
	p.mu.RLock()
	info := p.live[sessionID]
	p.mu.RUnlock()
	return info
}
