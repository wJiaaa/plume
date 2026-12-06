// plugin.go 定义 plume.subagents L3 原生内置插件主结构体、清单、生命周期 Activate/Deactivate、
// AgentContributor 与 SessionEventSubscriber 实现。
package subagents

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/icons"
)

const pluginPriority = 20

var (
	_ stateplugins.BuiltinPlugin                 = (*Plugin)(nil)
	_ stateplugins.Prioritized                   = (*Plugin)(nil)
	_ stateplugins.AgentContributor              = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber        = (*Plugin)(nil)
	_ stateplugins.PanelTabContributor           = (*Plugin)(nil)
	_ stateplugins.PanelTabMetaProvider          = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor           = (*Plugin)(nil)
	_ stateplugins.ComposerAboveContributor      = (*Plugin)(nil)
	_ stateplugins.MentionContributor            = (*Plugin)(nil)
	_ stateplugins.EnvironmentSectionContributor = (*Plugin)(nil)
	_ stateplugins.CommandContributor            = (*Plugin)(nil)
	_ stateplugins.SettingsContributor           = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor    = (*Plugin)(nil)
)

// Host 定义子智能体插件对主壳层的显式回调依赖。
type Host struct {
	ChildChat                          *childchat.Host
	HasPendingApprovalForSession       func(sessionID string) bool
	ModelForSession                    func(sessionID string) (state.ComposerModel, bool)
	PushDraftToSessionWindow           func(sessionID, text string)
	StartTurn                          func(v *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment)
	StopSession                        func(sessionID string)
	SyncCurrentSessionPanelPersistence func()
	TogglePanelKindShortcut            func(c *ui.Context, kind state.PanelTabKind)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// Plugin 是 plume.subagents 内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app       *state.App
	shellHost *Host
	mu        sync.RWMutex
	host      stateplugins.HostContext
	store     *domain.Store
	reg       *domain.Registry
	childPane *childchat.ChildPane
	enabled   atomic.Bool

	selectedTask map[string]string
	ui           *panelUIState
	manualClosed map[string]bool
	truncHooked  bool
	settings     *settingsUIState
}

// New 构造绑定指定应用状态内核的子智能体内置插件实例。
func New(a *state.App, h *Host) *Plugin {
	sh := h.orEmpty()
	homeDir, _ := os.UserHomeDir()
	st := domain.NewMemoryStore()
	var hubOpts domain.RegistryOptions
	hubOpts.Store = st
	hubOpts.UserHomeDir = homeDir
	if a != nil {
		hubOpts.CollabHub = a.RT.CollabHub
		hubOpts.ChildTasks = a.RT.ChildTasks
	}
	p := &Plugin{
		app:          a,
		shellHost:    sh,
		store:        st,
		childPane:    childchat.New(sh.ChildChat),
		selectedTask: map[string]string{},
		ui:           newPanelUIState(),
		manualClosed: map[string]bool{},
		settings:     newSettingsUIState(),
	}
	hubOpts.Runner = &appRunner{plugin: p}
	p.reg = domain.NewRegistry(hubOpts)
	p.reg.SetToolsProvider(p.availableToolOptions)
	return p
}

// Registry 返回底层 L1 纯领域子智能体调度器（供测试与诊断核验）。
func (p *Plugin) Registry() *domain.Registry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.reg
}

// Manifest 声明 plume.subagents 的保留 ID、双语展示文案、分类、图标与热停用元数据。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return bundleFor(nil, m).PluginName },
		Desc:           func(m locales.Messages) string { return bundleFor(nil, m).PluginDesc },
		Category:       stateplugins.CategoryCollaboration,
		Icon:           icons.Bot,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities: []string{
			"agent.tools", "agent.hooks", "panel.tab", "chat.cards",
			"composer.above", "composer.mentions", "environment.section",
			"commands", "settings",
		},
	}
}

// Priority 返回子智能体插件的确定性贡献派发顺序。
func (p *Plugin) Priority() int { return pluginPriority }

// Activate 激活子智能体插件：打开原子持久化库、执行启动 Reconcile、注册 agent:// 资源协议并同步运行时句柄。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	dataDir := ""
	if ctx != nil {
		dataDir = strings.TrimSpace(ctx.DataDir())
	}
	if dataDir == "" && p.app != nil {
		dataDir = strings.TrimSpace(p.app.DataDir)
	}

	var st *domain.Store
	if dataDir != "" {
		opened, err := domain.OpenStore(dataDir)
		if err != nil {
			st = domain.NewMemoryStore()
		} else {
			st = opened
		}
	} else {
		st = domain.NewMemoryStore()
	}

	homeDir, _ := os.UserHomeDir()
	opts := domain.RegistryOptions{
		Store:       st,
		Runner:      &appRunner{plugin: p},
		UserHomeDir: homeDir,
	}
	if p.app != nil {
		opts.CollabHub = p.app.RT.CollabHub
		opts.ChildTasks = p.app.RT.ChildTasks
	}
	reg := domain.NewRegistry(opts)
	reg.SetToolsProvider(p.availableToolOptions)
	reg.SetOnChange(func() { p.requestRepaint() })

	// 启动兜底对账：清孤儿任务、把遗留 queued/running 转为 stopped(interrupted) 并校对 resumable。
	if liveIDs := p.collectLiveSessionIDs(); liveIDs != nil {
		_, _ = st.Reconcile(liveIDs)
	}

	p.mu.Lock()
	p.host = ctx
	p.store = st
	p.reg = reg
	p.mu.Unlock()

	p.hookStoreTruncation()

	if p.app != nil && p.app.RT.Agent != nil {
		if router := p.app.RT.Agent.ResourceRouter(); router != nil {
			baseHandler := reg.ResourceHandler()
			// 通过稳定代理处理器动态委派到当前 p.Registry()，确保热停用/重新启用后仍路由到最新调度器。
			_ = router.Register(&resources.FuncHandler{
				SchemeName: baseHandler.Scheme(),
				Desc:       baseHandler.Description(),
				ListFn: func(ctx context.Context, scope resources.Scope) ([]resources.Entry, error) {
					if !p.enabled.Load() {
						return nil, nil
					}
					if cur := p.Registry(); cur != nil {
						return cur.ResourceHandler().List(ctx, scope)
					}
					return nil, nil
				},
				ResolveFn: func(ctx context.Context, parsed resources.ParsedURL, scope resources.Scope) (resources.Resource, error) {
					if !p.enabled.Load() {
						return resources.Resource{}, resources.ErrNotFound
					}
					if cur := p.Registry(); cur != nil {
						return cur.ResourceHandler().Resolve(ctx, parsed, scope)
					}
					return resources.Resource{}, resources.ErrNotFound
				},
			})
		}
	}

	p.enabled.Store(true)
	p.requestRepaint()
	return nil
}

// Deactivate 热停用子智能体插件：取消在途子任务、释放所有 ChildPane 审批认领与暂态状态。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)

	p.mu.Lock()
	host := p.host
	reg := p.reg
	p.host = nil
	p.mu.Unlock()

	if reg != nil {
		reg.SetOnChange(nil)
		reg.StopAll()
	}
	if p.childPane != nil {
		p.childPane.ReleaseAll()
	}
	clear(p.selectedTask)
	p.ui = newPanelUIState()
	clear(p.manualClosed)
	p.ResetSettingsOverlays()

	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// --- AgentContributor ---

// AgentTools 贡献 task、stop_subagent、yield 三个原生子智能体工具。
func (p *Plugin) AgentTools() []agent.Tool {
	reg := p.Registry()
	if reg == nil {
		return nil
	}
	return reg.Tools()
}

// AgentHooks 贡献子智能体会话提示词与父会话防空转监控钩子。
func (p *Plugin) AgentHooks() []agent.Hook {
	reg := p.Registry()
	if reg == nil {
		return nil
	}
	return []agent.Hook{reg.AgentHook()}
}

// AllowToolForSession 按角色工具白名单与子会话安全规则过滤可见工具。
func (p *Plugin) AllowToolForSession(sessionID, toolName string) bool {
	if !p.enabled.Load() {
		return true
	}
	reg := p.Registry()
	if reg == nil {
		return true
	}
	return reg.AllowToolForSession(sessionID, toolName)
}

// --- SessionEventSubscriber ---

// OnSessionEvent 监听 session.deleted、session.archived 与 turn.finished 生命周期事件并驱动清理/状态推进。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || ev.SessionID == "" {
		return
	}
	reg := p.Registry()
	if reg == nil {
		return
	}
	switch ev.Kind {
	case stateplugins.EventSessionDeleted:
		reg.OnParentRemoved(ev.SessionID, true)
		delete(p.selectedTask, ev.SessionID)
		delete(p.manualClosed, ev.SessionID)
		p.requestRepaint()
	case stateplugins.EventSessionArchived:
		if ev.Archived {
			reg.OnParentRemoved(ev.SessionID, false)
			p.requestRepaint()
		}
	case stateplugins.EventTurnFinished:
		if _, isChild := reg.Store().FindBySession(ev.SessionID); isChild {
			errMsg := ""
			if p.app != nil {
				if v := p.app.Views[ev.SessionID]; v != nil && v.LastStop != nil {
					errMsg = strings.TrimSpace(v.LastStop.Error)
				}
			}
			reg.OnChildTurnFinished(ev.SessionID, ev.Outcome, errMsg)
			return
		}
		if ev.Outcome == "cancelled" {
			reg.OnParentStopped(ev.SessionID)
		}
	}
}

func (p *Plugin) collectLiveSessionIDs() map[string]bool {
	if p.app == nil {
		return nil
	}
	live := map[string]bool{}
	if p.app.RT.Store != nil {
		if ids, err := p.app.RT.Store.ListLiveIDs(context.Background()); err == nil {
			for _, id := range ids {
				live[id] = true
			}
			return live
		}
	}
	if len(p.app.Sessions) == 0 && len(p.app.Views) == 0 {
		return nil
	}
	for _, s := range p.app.Sessions {
		if s.ID != "" {
			live[s.ID] = true
		}
	}
	for id := range p.app.Views {
		if id != "" {
			live[id] = true
		}
	}
	return live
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

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		toastType := ""
		if isError {
			toastType = "error"
		}
		p.dispatchUI(func() {
			p.app.PushToast(ui.Toast{Title: text, Type: toastType})
		})
	}
}

func (p *Plugin) hasPendingApproval(sessionID string) bool {
	if p.app == nil || sessionID == "" || p.shellHost.HasPendingApprovalForSession == nil {
		return false
	}
	return p.shellHost.HasPendingApprovalForSession(sessionID)
}
