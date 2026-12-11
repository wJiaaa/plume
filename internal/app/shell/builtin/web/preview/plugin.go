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
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	agentext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/tokens/icons"
)

// Host 声明 plume.preview 与桌面壳层的最小显式回调契约。
type Host struct {
	HasAnyWindowFocused           func() bool
	SendMessageToViewWithDelivery func(
		v *state.SessionView, allowCreate bool, raw string,
		atts []state.PendingAttachment, qs []state.DraftQuote,
		deliver commands.Delivery, later bool,
	)
	SyncCurrentSessionPanelPersistence func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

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

type previewHostRef struct {
	host stateplugins.HostContext
}

// Plugin 是 plume.preview 内置插件的 L3 原生宿主适配器（可热停用）。
type Plugin struct {
	app       *state.App
	shellHost *Host
	store     *domain.Store
	hostMgr   *WebViewHost
	tools     []agent.Tool
	hooks     []agent.Hook

	host          atomic.Pointer[previewHostRef]
	enabled       atomic.Bool
	panelSnapMap  sync.Map                                      // sessionID -> 当前移入右侧面板的 snapshotID
	sessionStates atomic.Pointer[map[string]sessionAccessState] // 主线程维护的会话存在性与只读态快照
	uiNotif       previewUINotifier

	// 以下均为 UI 主线程独占状态（零锁）。
	inBuild        bool
	uiRev          *ui.Signal[uint64]
	tweakBoolSigs  map[string]*ui.Signal[bool]
	tweakFloatSigs map[string]*ui.Signal[float64]
	tweakTextSigs  map[string]*ui.Signal[string]
}

// New 构造绑定指定共享应用内核与最小显式宿主回调的 plume.preview 插件实例。
func New(a *state.App, h *Host) *Plugin {
	sh := h.orEmpty()
	dataDir := ""
	if a != nil {
		if a.RT != nil && a.RT.Data != nil && a.RT.Data.DataDir != "" {
			dataDir = a.RT.Data.DataDir
		} else {
			dataDir = a.DataDir
		}
	}
	st := domain.NewStore(dataDir)
	p := &Plugin{
		app:            a,
		shellHost:      sh,
		store:          st,
		uiRev:          ui.NewSignal[uint64](0),
		tweakBoolSigs:  map[string]*ui.Signal[bool]{},
		tweakFloatSigs: map[string]*ui.Signal[float64]{},
		tweakTextSigs:  map[string]*ui.Signal[string]{},
	}
	emptyStates := map[string]sessionAccessState{}
	p.sessionStates.Store(&emptyStates)
	p.hostMgr = NewWebViewHost(a, sh.HasAnyWindowFocused, p.requestRepaint)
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
	p.host.Store(&previewHostRef{host: ctx})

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
	p.uiNotif.Clear()
	old := p.host.Swap(nil)
	p.panelSnapMap.Range(func(k, _ any) bool {
		p.panelSnapMap.Delete(k)
		return true
	})
	emptyStates := map[string]sessionAccessState{}
	p.sessionStates.Store(&emptyStates)
	clear(p.tweakBoolSigs)
	clear(p.tweakFloatSigs)
	clear(p.tweakTextSigs)
	if old != nil && old.host != nil {
		old.host.RequestRepaint()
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
	p.hostMgr.mergeTweakDefaults(snapshotID, snap)
	p.requestRepaint()
	return nil
}

// OnBridgeSend 仅依赖 Go 原生侧真实用户手势时间戳与主线程同步的会话只读状态校验，彻底废弃前端可伪造的 trusted 字段。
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
	p.hostMgr.setLastError(snapshotID, strings.TrimSpace(msg))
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
		p.clearTweakSignalsForSnapshots(ids...)
		_ = p.store.DeleteSession(sid)
		p.panelSnapMap.Delete(sid)
		p.deleteSessionState(sid)
		p.bumpUI()
	case stateplugins.EventSessionOpened, stateplugins.EventSessionClosed, stateplugins.EventSessionArchived:
		p.RefreshSessionStatesOnMain()
	}
}

func (p *Plugin) currentHost() stateplugins.HostContext {
	if ref := p.host.Load(); ref != nil {
		return ref.host
	}
	return nil
}

func (p *Plugin) lifeCtx() context.Context {
	if h := p.currentHost(); h != nil && h.Context() != nil {
		return h.Context()
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.LifeCtx != nil {
		return p.app.RT.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	p.uiNotif.Notify()
	if h := p.currentHost(); h != nil {
		h.RequestRepaint()
		return
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		p.app.RT.PostUI(func() {
			p.app.Signals.Notify(kit.DomainPanel, kit.DomainChat, kit.DomainPlugins)
		})
	}
}

func (p *Plugin) notifyToast(text string, isErr bool) {
	if h := p.currentHost(); h != nil {
		h.NotifyToast(text, isErr)
		return
	}
	if p.app != nil {
		tp := ""
		if isErr {
			tp = "error"
		}
		p.dispatchUI(func() {
			p.app.PushToast(ui.Toast{Title: text, Type: tp})
		})
	}
}
