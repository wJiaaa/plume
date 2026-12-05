// Package preview 实现 plume.preview（回复内交互网页，CanDisable: true）的 L3 原生桌面插件适配器：
// plume-preview 沙箱协议与严格 CSP、Ephemeral+Untrusted WebView 宿主、流式无脚本草稿、
// 静帧/激活/移入面板/失焦停帧/0.14s 拖宽防抖、plume.tweak 旋钮栏与 32767px 整页 PNG 拼接。
// plugin.go 定义 Plugin 主结构体、Manifest、生命周期 Activate/Deactivate、BridgeReceiver、线程安全会话状态表与事件订阅。
package preview

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	agentext "plume/internal/core/agent/tools/ext"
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

	sessMu        sync.RWMutex
	sessionStates map[string]sessionAccessState // 主线程维护的会话存在性与只读态缓存，供协议线程安全读取
}

// New 构造绑定指定共享应用内核的 plume.preview 插件实例。
func New(a *state.App) *Plugin {
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	st := domain.NewStore(dataDir)
	p := &Plugin{
		app:           a,
		store:         st,
		panelSnapMap:  map[string]string{},
		sessionStates: map[string]sessionAccessState{},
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

// Activate 激活交互网页预览插件：挂载协议桥接接收器、同步会话状态表并注册工具与钩子。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.mu.Lock()
	p.host = ctx
	p.mu.Unlock()

	p.hostMgr.SetActive(true)
	p.RefreshSessionStatesOnMain()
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
	p.sessMu.Lock()
	clear(p.sessionStates)
	p.sessMu.Unlock()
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

func (p *Plugin) AuthorizeCallerPage(snapshotID string, caller *mygo.Page, forSend bool) bool {
	return p.hostMgr.AuthorizeCallerPage(snapshotID, caller, forSend)
}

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

// OnBridgeSend 仅依赖 Go 原生侧真实用户手势时间戳与受锁保护的会话只读状态校验，彻底废弃前端可伪造的 trusted 字段。
func (p *Plugin) OnBridgeSend(snapshotID, text string) error {
	snap, ok := p.store.Get(snapshotID)
	if !ok {
		return domain.ErrSnapshotNotFound
	}
	trustedGesture := p.hostMgr.ConsumeRecentUserGesture(snapshotID, time.Now())
	readOnly := p.isSessionReadOnlyBridge(snap.SessionID)
	cleanText, err := domain.ValidateSend(text, trustedGesture, readOnly)
	if err != nil {
		return err
	}
	return p.sendMessageToSessionFromBridge(snap.SessionID, cleanText)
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
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return
	}
	switch ev.Kind {
	case stateplugins.EventSessionDeleted:
		snaps := p.store.ListForSession(sid)
		ids := make([]string, 0, len(snaps))
		for _, s := range snaps {
			ids = append(ids, s.ID)
		}
		p.hostMgr.DisposeSnapshots(ids...)
		p.hostMgr.ClearSessionFactory(sid)
		_ = p.store.DeleteSession(sid)
		p.mu.Lock()
		delete(p.panelSnapMap, sid)
		p.mu.Unlock()
		p.sessMu.Lock()
		delete(p.sessionStates, sid)
		p.sessMu.Unlock()
	case stateplugins.EventSessionOpened, stateplugins.EventSessionClosed, stateplugins.EventSessionArchived:
		p.RefreshSessionStatesOnMain()
	}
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
