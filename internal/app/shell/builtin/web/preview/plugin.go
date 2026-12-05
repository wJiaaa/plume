// Package preview 实现 plume.preview（回复内交互网页，CanDisable: true）的 L3 原生桌面插件适配器：
// plume-preview 沙箱协议与严格 CSP、Ephemeral+Untrusted WebView 宿主、流式无脚本草稿、
// 静帧/激活/移入面板/失焦停帧/0.14s 拖宽防抖、plume.tweak 旋钮栏与 32767px 整页 PNG 拼接。
// plugin.go 定义 Plugin 主结构体、Manifest、生命周期 Activate/Deactivate、BridgeReceiver 与会话事件订阅。
package preview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	agentext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/tokens/icons"
)

const previewPluginPriority = 45

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.AgentContributor       = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor    = (*Plugin)(nil)
	_ stateplugins.PanelTabContributor    = (*Plugin)(nil)
	_ stateplugins.PanelTabMetaProvider   = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
	_ BridgeReceiver                      = (*Plugin)(nil)
)

// Plugin 是 plume.preview 内置插件的 L3 原生宿主适配器（可热停用）。
type Plugin struct {
	app     *state.App
	store   *domain.Store
	hostMgr *WebViewHost
	tools   []agent.Tool
	hooks   []agent.Hook

	mu           sync.RWMutex
	host         stateplugins.HostContext
	enabled      atomic.Bool
	panelSnapMap map[string]string // sessionID -> 当前移入右侧面板的 snapshotID
}

// New 构造绑定指定共享应用内核的 plume.preview 插件实例。
func New(a *state.App) *Plugin {
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	st := domain.NewStore(dataDir)
	p := &Plugin{
		app:          a,
		store:        st,
		panelSnapMap: map[string]string{},
	}
	p.hostMgr = NewWebViewHost(a, p.requestRepaint)
	st.SetOnChange(func(_, _ string) { p.requestRepaint() })
	p.tools = []agent.Tool{
		domain.NewTool(st, domain.ToolOptions{
			DataDir: dataDir,
			Checker: p.hostMgr,
			OnPublished: func(_ domain.Snapshot) {
				p.requestRepaint()
			},
		}),
	}
	p.hooks = []agent.Hook{
		domain.NewStateInjectHook(st, agentext.SessionIDFromContext),
	}
	return p
}

// Store 返回底层纯领域快照存储（供单测与集成核验）。
func (p *Plugin) Store() *domain.Store { return p.store }

// HostManager 返回 WebView 生命周期管理器（供无头 UI 回归单测核验）。
func (p *Plugin) HostManager() *WebViewHost { return p.hostMgr }

// Manifest 声明 plume.preview 为可热停用（CanDisable: true）的内置交互预览插件。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.PreviewWebPluginName() },
		Desc:           func(m locales.Messages) string { return m.PreviewWebPluginDesc() },
		Category:       stateplugins.CategoryWorkspace,
		Icon:           icons.LayoutGrid,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"agent.tools", "agent.hooks", "chat.cards", "panel.tabs"},
	}
}

// Priority 返回确定性贡献派发顺序。
func (p *Plugin) Priority() int { return previewPluginPriority }

// Activate 激活交互网页预览插件：挂载协议桥接接收器、注册 preview 工具与下轮状态注入钩子。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.mu.Lock()
	p.host = ctx
	p.mu.Unlock()

	SetBridgeReceiver(p)
	if ctx != nil {
		for _, tl := range p.tools {
			ctx.RegisterAgentTool(tl)
		}
		for _, hk := range p.hooks {
			ctx.RegisterAgentHook(hk)
		}
	}
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用插件：解绑桥接、立即销毁全部沙箱 WebView 并刷新界面。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	if currentBridgeReceiver() == p {
		SetBridgeReceiver(nil)
	}
	p.hostMgr.DisposeAll()
	p.mu.Lock()
	h := p.host
	p.host = nil
	clear(p.panelSnapMap)
	p.mu.Unlock()
	if h != nil {
		h.RequestRepaint()
	}
	return nil
}

// --- AgentContributor ---

func (p *Plugin) AgentTools() []agent.Tool {
	if !p.enabled.Load() {
		return nil
	}
	return p.tools
}

func (p *Plugin) AgentHooks() []agent.Hook {
	if !p.enabled.Load() {
		return nil
	}
	return p.hooks
}

func (p *Plugin) AllowToolForSession(_ string, _ string) bool {
	return p.enabled.Load()
}

// --- BridgeReceiver ---

func (p *Plugin) ResolveSnapshot(id string) (domain.Snapshot, bool) {
	return p.store.Get(id)
}

func (p *Plugin) ResolveEntryHTML(snap domain.Snapshot) (string, error) {
	return p.store.ResolveEntryHTML(snap)
}

func (p *Plugin) OnBridgeState(snapshotID string, raw json.RawMessage) error {
	_, err := p.store.UpdateState(snapshotID, raw, true)
	return err
}

func (p *Plugin) OnBridgeTweak(snapshotID string, schema domain.TweakSchema) error {
	snap, err := p.store.UpdateTweak(snapshotID, schema)
	if err != nil {
		return err
	}
	p.hostMgr.mu.Lock()
	rt := p.hostMgr.ensureCardLocked(snapshotID)
	for _, g := range snap.Tweak.Groups {
		for _, ctrl := range g.Controls {
			if _, exists := rt.tweakValues[ctrl.Key]; !exists {
				rt.tweakValues[ctrl.Key] = ctrl.Value
			}
		}
	}
	p.hostMgr.mu.Unlock()
	p.requestRepaint()
	return nil
}

func (p *Plugin) OnBridgeSend(snapshotID, text string, trusted bool) error {
	snap, ok := p.store.Get(snapshotID)
	if !ok {
		return domain.ErrSnapshotNotFound
	}
	readOnly := p.isSessionReadOnly(snap.SessionID)
	cleanText, err := domain.ValidateSend(text, trusted, readOnly)
	if err != nil {
		return err
	}
	return p.sendMessageToSession(snap.SessionID, cleanText)
}

func (p *Plugin) OnBridgeError(snapshotID, msg string) {
	p.hostMgr.mu.Lock()
	rt := p.hostMgr.ensureCardLocked(snapshotID)
	rt.lastErr = strings.TrimSpace(msg)
	p.hostMgr.mu.Unlock()
	p.requestRepaint()
}

// --- SessionEventSubscriber ---

func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if strings.TrimSpace(ev.SessionID) == "" {
		return
	}
	if ev.Kind == stateplugins.EventSessionDeleted {
		snaps := p.store.ListForSession(ev.SessionID)
		ids := make([]string, 0, len(snaps))
		for _, s := range snaps {
			ids = append(ids, s.ID)
		}
		p.hostMgr.DisposeSnapshots(ids...)
		_ = p.store.DeleteSession(ev.SessionID)
		p.mu.Lock()
		delete(p.panelSnapMap, ev.SessionID)
		p.mu.Unlock()
	}
}

func (p *Plugin) isSessionReadOnly(sessionID string) bool {
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	if sum, ok := p.app.FindSession(sessionID); ok {
		if sum.Archived {
			return true
		}
		if sum.IsChild() || sum.IsSubsession() {
			return true
		}
	}
	if p.app.Store != nil {
		if rec, err := p.app.Store.Context(context.Background(), sessionID); err == nil && rec.PlanMode {
			return true
		}
	}
	return false
}

func (p *Plugin) sendMessageToSession(sessionID, text string) error {
	if p.app == nil {
		return fmt.Errorf("preview: app unavailable")
	}
	if p.isSessionReadOnly(sessionID) {
		return domain.ErrSendReadOnly
	}
	a := p.app
	dispatch := func() {
		if a.Bus.SendMessageToViewWithDelivery == nil {
			return
		}
		var view *state.SessionView
		if sessionID != "" && a.Views != nil {
			view = a.Views[sessionID]
		}
		if view == nil {
			view = a.CurrentView()
		}
		if view == nil {
			return
		}
		a.Bus.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.Delivery(""), false)
	}
	if a.Update != nil {
		a.Update(dispatch)
	} else {
		dispatch()
	}
	return nil
}

func (p *Plugin) lifeCtx() context.Context {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil && h.Context() != nil {
		return h.Context()
	}
	if p.app != nil && p.app.LifeCtx != nil {
		return p.app.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil {
		h.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func (p *Plugin) notifyToast(text string, isErr bool) {
	p.mu.RLock()
	h := p.host
	p.mu.RUnlock()
	if h != nil {
		h.NotifyToast(text, isErr)
		return
	}
	if p.app != nil {
		tp := ""
		if isErr {
			tp = "error"
		}
		p.app.PushToast(ui.Toast{Title: text, Type: tp})
	}
}
