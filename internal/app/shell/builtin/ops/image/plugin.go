// Package image 实现 plume.image（AI 生图与画廊）内置插件的 L3 原生宿主适配：
// 提供 image_generate 工具、对话流生图卡（流光占位/悬停动作/右键5项/错误卡）、
// 活动栏「画廊」页（按天非子会话汇总、衍生谱系、页内改图回送、停轮、跳回定位闪烁）及会话删除事件订阅。
// plugin.go 定义 Plugin 生命周期、AgentContributor 与 SessionEventSubscriber。
package image

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	imgclient "plume/internal/core/llm/images"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/icons"
)

const (
	imagePluginPriority = 55
	galleryRailPageID   = "gallery"
)

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.AgentContributor       = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor    = (*Plugin)(nil)
	_ stateplugins.RailPageContributor    = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
)

type hostConfigSnapshot struct {
	ready          bool
	imageModel     string
	providers      []llm.ProviderConfig
	gatewayBaseURL string
	gatewayAPIKey  string
	sessions       map[string]domain.SessionMeta
}

// Plugin 是 plume.image 内置插件的 L3 宿主适配器。
type Plugin struct {
	app *state.App

	mu       sync.RWMutex
	host     stateplugins.HostContext
	store    *domain.Store
	client   *imgclient.Client
	tool     *domain.Tool
	running  map[string]bool
	hostSnap hostConfigSnapshot
	enabled  atomic.Bool

	uiMu          sync.Mutex
	galleryScroll ui.ScrollState
	detailScroll  ui.ScrollState
	searchQuery   string
	selectedID    string
	editDraft     string
	editHandle    ui.Handle
	flashCallID   string
	flashMedia    string
	flashUntil    time.Time
	scrolledCall  string
}

// New 构造绑定指定应用状态内核的 AI 生图与画廊内置插件实例。
func New(a *state.App) *Plugin {
	return &Plugin{
		app:     a,
		client:  imgclient.NewClient(nil),
		running: map[string]bool{},
	}
}

// Manifest 声明 plume.image 的保留 ID、双语文案、工作流分类与图标。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.ImgGenPluginName() },
		Desc:           func(m locales.Messages) string { return m.ImgGenPluginDesc() },
		Category:       stateplugins.CategoryWorkflow,
		Icon:           icons.FileImage,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"agent.tool", "chat.card", "rail.page"},
	}
}

// Priority 返回插件贡献派发优先级。
func (p *Plugin) Priority() int { return imagePluginPriority }

// Activate 激活生图与画廊插件：打开持久化谱系索引并构建 image_generate 原生工具。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	dataDir := p.resolveDataDir(ctx)
	st, err := domain.NewStore(dataDir)
	if err != nil {
		return err
	}
	p.mu.Lock()
	if p.client == nil {
		p.client = imgclient.NewClient(nil)
	}
	p.host = ctx
	p.store = st
	p.tool = domain.NewTool(domain.ToolHost{
		DataDir:        dataDir,
		Store:          st,
		Client:         p.client,
		ResolveModel:   p.resolveModelEndpoint,
		SessionMetaFor: p.sessionMetaFor,
		OnSaved: func([]domain.Record) {
			p.requestRepaint()
		},
	})
	p.mu.Unlock()
	p.syncHostSnapshotOnUI()
	p.enabled.Store(true)
	p.requestRepaint()
	return nil
}

// Deactivate 停用插件并清理瞬态 UI 状态。
func (p *Plugin) Deactivate(context.Context) error {
	p.enabled.Store(false)
	p.mu.Lock()
	host := p.host
	p.host = nil
	p.tool = nil
	clear(p.running)
	p.hostSnap = hostConfigSnapshot{}
	p.mu.Unlock()

	p.uiMu.Lock()
	p.selectedID = ""
	p.editDraft = ""
	p.flashCallID = ""
	p.flashMedia = ""
	p.uiMu.Unlock()

	if p.app != nil && p.app.ActivePluginRailPage == galleryRailPageID {
		p.app.ActivePluginRailPage = ""
	}
	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// Store 返回当前画廊谱系存储句柄（未 Activate 时按 DataDir 惰性打开）。
func (p *Plugin) Store() *domain.Store {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	st := p.store
	p.mu.RUnlock()
	if st != nil {
		return st
	}
	loaded, err := domain.NewStore(p.resolveDataDir(nil))
	if err != nil {
		return nil
	}
	p.mu.Lock()
	if p.store == nil {
		p.store = loaded
	}
	st = p.store
	p.mu.Unlock()
	return st
}

// AgentTools 向核心 Agent 注册 image_generate 工具。
func (p *Plugin) AgentTools() []agent.Tool {
	if p == nil || !p.enabled.Load() {
		return nil
	}
	p.mu.RLock()
	t := p.tool
	p.mu.RUnlock()
	if t == nil {
		return nil
	}
	return []agent.Tool{t}
}

// AgentHooks 返回空列表（生图插件无需额外循环钩子）。
func (p *Plugin) AgentHooks() []agent.Hook { return nil }

// AllowToolForSession 允许所有会话调用 image_generate。
func (p *Plugin) AllowToolForSession(string, string) bool {
	return p != nil && p.enabled.Load()
}

// OnSessionEvent 跟踪会话运行态并在会话删除时自动清理对应画廊索引记录。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if p == nil || !p.enabled.Load() || strings.TrimSpace(ev.SessionID) == "" {
		return
	}
	p.syncHostSnapshotOnUI()
	sid := strings.TrimSpace(ev.SessionID)
	switch ev.Kind {
	case stateplugins.EventTurnStarted:
		p.mu.Lock()
		p.running[sid] = true
		p.mu.Unlock()
		p.requestRepaint()
	case stateplugins.EventTurnFinished:
		p.mu.Lock()
		delete(p.running, sid)
		p.mu.Unlock()
		p.requestRepaint()
	case stateplugins.EventSessionDeleted:
		p.mu.Lock()
		delete(p.running, sid)
		p.mu.Unlock()
		if st := p.Store(); st != nil {
			_, _ = st.DeleteBySession(sid)
		}
		p.requestRepaint()
	}
}

func (p *Plugin) isSessionRunning(sessionID string) bool {
	if sid := strings.TrimSpace(sessionID); sid != "" {
		p.mu.RLock()
		on := p.running[sid]
		p.mu.RUnlock()
		if on {
			return true
		}
		if p.app != nil && p.app.Views != nil {
			if v := p.app.Views[sid]; v != nil && v.Cancel != nil {
				return true
			}
		}
	}
	return false
}

func (p *Plugin) resolveDataDir(ctx stateplugins.HostContext) string {
	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" {
		return ctx.DataDir()
	}
	if p.app != nil {
		return p.app.DataDir
	}
	return ""
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func cloneProviderConfigs(src []llm.ProviderConfig) []llm.ProviderConfig {
	if len(src) == 0 {
		return nil
	}
	out := make([]llm.ProviderConfig, len(src))
	for i, prov := range src {
		cp := prov
		if len(prov.Models) > 0 {
			cp.Models = append([]llm.ProviderModel(nil), prov.Models...)
		}
		out[i] = cp
	}
	return out
}

// syncHostSnapshotOnUI 仅在 UI 主线程抓取生图所需的配置、供应商与会话元数据只读快照，
// 彻底避免 Tool.Execute 后台 goroutine 无锁读 p.app 引发 Data Race。
func (p *Plugin) syncHostSnapshotOnUI() {
	if p == nil || p.app == nil {
		return
	}
	var all []llm.ProviderConfig
	if p.app.Bus.AllDisplayProviders != nil {
		all = p.app.Bus.AllDisplayProviders()
	} else {
		all = make([]llm.ProviderConfig, 0, len(p.app.Providers)+len(p.app.ChatgptProviders))
		all = append(all, p.app.Providers...)
		all = append(all, p.app.ChatgptProviders...)
	}
	sessMap := make(map[string]domain.SessionMeta, len(p.app.Sessions))
	for _, s := range p.app.Sessions {
		sessMap[s.ID] = domain.SessionMeta{Title: s.Title, ParentID: s.ParentID()}
	}
	snap := hostConfigSnapshot{
		ready:          true,
		imageModel:     strings.TrimSpace(p.app.Prefs.ImageModel),
		providers:      cloneProviderConfigs(all),
		gatewayBaseURL: strings.TrimSpace(p.app.Gateway.BaseURL),
		gatewayAPIKey:  p.app.Gateway.APIKey,
		sessions:       sessMap,
	}
	p.mu.Lock()
	p.hostSnap = snap
	p.mu.Unlock()
}

func (p *Plugin) readHostSnapshot() hostConfigSnapshot {
	p.mu.RLock()
	snap := p.hostSnap
	p.mu.RUnlock()
	return snap
}

func (p *Plugin) sampleHostSnapshot(ctx context.Context) hostConfigSnapshot {
	if p == nil || p.app == nil {
		return hostConfigSnapshot{}
	}
	if p.app.Update != nil {
		done := make(chan struct{})
		p.app.Update(func() {
			defer close(done)
			p.syncHostSnapshotOnUI()
		})
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		if ctx != nil {
			select {
			case <-done:
			case <-ctx.Done():
			case <-timer.C:
			}
		} else {
			select {
			case <-done:
			case <-timer.C:
			}
		}
		return p.readHostSnapshot()
	}
	snap := p.readHostSnapshot()
	if !snap.ready {
		p.syncHostSnapshotOnUI()
		snap = p.readHostSnapshot()
	}
	return snap
}

func (p *Plugin) sessionMetaFor(sessionID string) domain.SessionMeta {
	if p == nil || p.app == nil || strings.TrimSpace(sessionID) == "" {
		return domain.SessionMeta{}
	}
	snap := p.readHostSnapshot()
	if snap.ready {
		if meta, ok := snap.sessions[sessionID]; ok {
			return meta
		}
	}
	snap = p.sampleHostSnapshot(nil)
	if meta, ok := snap.sessions[sessionID]; ok {
		return meta
	}
	return domain.SessionMeta{}
}
