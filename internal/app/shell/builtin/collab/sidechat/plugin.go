// plugin.go 定义 plume.side-chat 内置插件主结构体、清单声明、Activate/Deactivate 生命周期、AgentContributor 与 SessionEventSubscriber。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
package sidechat

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/tokens/icons"
)

const sideChatPluginPriority = 30

var (
	_ stateplugins.BuiltinPlugin              = (*Plugin)(nil)
	_ stateplugins.Prioritized                = (*Plugin)(nil)
	_ stateplugins.AgentContributor           = (*Plugin)(nil)
	_ stateplugins.PanelTabContributor        = (*Plugin)(nil)
	_ stateplugins.PanelTabMetaProvider       = (*Plugin)(nil)
	_ stateplugins.PanelTabCloseGuard         = (*Plugin)(nil)
	_ stateplugins.ChatCardContributor        = (*Plugin)(nil)
	_ stateplugins.CommandContributor         = (*Plugin)(nil)
	_ stateplugins.SlashCommandExecutor       = (*Plugin)(nil)
	_ stateplugins.SelectionActionContributor = (*Plugin)(nil)
	_ stateplugins.QueueActionContributor     = (*Plugin)(nil)
	_ stateplugins.SettingsContributor        = (*Plugin)(nil)
	_ stateplugins.SettingsOverlayContributor = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber     = (*Plugin)(nil)
)

// PluginPrefs 保存侧边聊天插件持久化配置（默认模型与关标签确认开关）。
type PluginPrefs struct {
	DefaultModelID  string `json:"defaultModelId,omitempty"`
	ConfirmCloseTab *bool  `json:"confirmCloseTab,omitempty"`
}

func (pr PluginPrefs) confirmCloseEnabled() bool {
	if pr.ConfirmCloseTab == nil {
		return true
	}
	return *pr.ConfirmCloseTab
}

type closeTabConfirmState struct {
	PanelTabID   int
	BindingTabID string
	ParentID     string
	SideID       string
	Title        string
	DontAsk      bool
	ConfirmClose func(c *ui.Context)
}

type dispatchCardUIState struct {
	Destination     string // "" | "main" | "existing" | "new" | "here"
	TargetSessionID string
	TargetTitle     string
	ReportBack      bool
	ModelID         string
	ModelMenuOpen   bool
	ModelBtnHandle  ui.Handle
	ThinkingEffort  string
	EffortMenuOpen  bool
	EffortBtnHandle ui.Handle
	LaunchError     string
	DispatchedTask  string
}

// Plugin 是 plume.side-chat 侧边聊天内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app       *state.App
	bindings  *sidechatdomain.BindingStore
	marks     *sidechatdomain.MarkStore
	changes   *sidechatdomain.ChangeTracker
	childPane *childchat.ChildPane

	mu                sync.RWMutex
	host              stateplugins.HostContext
	prefs             PluginPrefs
	panelTabBindings  map[int]string
	unreadSideIDs     map[string]bool
	dismissedTasks    map[string]bool
	spawnedBySide     map[string][]string
	tabSeq            uint64
	closeConfirm      *closeTabConfirmState
	dispatchCards     map[string]*dispatchCardUIState
	settingsModelOpen bool
	settingsModelBtn  ui.Handle
	truncHooked       bool
	enabled           atomic.Bool
}

// New 构造绑定指定共享状态内核的侧边聊天内置插件实例。
func New(a *state.App) *Plugin {
	bs, _ := sidechatdomain.NewBindingStore("")
	ms, _ := sidechatdomain.NewMarkStore("")
	return &Plugin{
		app:              a,
		bindings:         bs,
		marks:            ms,
		changes:          sidechatdomain.NewChangeTracker(),
		childPane:        childchat.New(),
		panelTabBindings: map[int]string{},
		unreadSideIDs:    map[string]bool{},
		dismissedTasks:   map[string]bool{},
		spawnedBySide:    map[string][]string{},
		dispatchCards:    map[string]*dispatchCardUIState{},
	}
}

// Manifest 声明 plume.side-chat 的插件 ID、双语名称与简介、协作分类与热停用元数据。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             sidechatdomain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return msgFromLocale(m).PluginName() },
		Desc:           func(m locales.Messages) string { return msgFromLocale(m).PluginDesc() },
		Category:       stateplugins.CategoryCollaboration,
		Icon:           icons.MessagesSquare,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities: []string{
			"agent.tools", "agent.hooks", "panel.tab", "chat.cards",
			"commands", "selection.actions", "queue.actions", "settings",
		},
	}
}

// Priority 返回侧边聊天插件的确定性派发优先级。
func (p *Plugin) Priority() int { return sideChatPluginPriority }

// Activate 激活侧边聊天插件：加载绑定与水位存储、读取偏好、执行孤儿对账并监听会话截断事件。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	dataDir := ""
	if ctx != nil {
		dataDir = ctx.DataDir()
	}
	if dataDir == "" && p.app != nil {
		dataDir = p.app.DataDir
	}

	bs, err := sidechatdomain.NewBindingStore(dataDir)
	if err != nil {
		return err
	}
	ms, err := sidechatdomain.NewMarkStore(dataDir)
	if err != nil {
		return err
	}

	var loadedPrefs PluginPrefs
	if ctx != nil && ctx.Prefs() != nil {
		_ = ctx.Prefs().Load(&loadedPrefs)
	}

	p.mu.Lock()
	p.host = ctx
	p.bindings = bs
	p.marks = ms
	p.prefs = loadedPrefs
	p.mu.Unlock()

	if p.app != nil {
		p.app.AgentRuntime.EnsureCollabRuntime()
		p.reconcileLiveSessions()
		p.hookStoreTruncation()
	}
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用侧边聊天插件：立即释放所有审批认领、清理弹窗态并退场右侧面板标签。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.childPane.ReleaseAll()

	p.mu.Lock()
	host := p.host
	p.host = nil
	p.closeConfirm = nil
	p.settingsModelOpen = false
	clear(p.panelTabBindings)
	p.mu.Unlock()

	p.pruneOwnPanelTabs()
	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// --- AgentContributor ---

// AgentTools 返回 4 个仅侧边聊天子会话可用的原生 Agent 工具。
func (p *Plugin) AgentTools() []agent.Tool {
	return sidechatdomain.NewTools(p.toolDeps())
}

// AgentHooks 返回负责主会话增量、净改动提醒与 Plan 只读同步的 Agent 循环钩子。
func (p *Plugin) AgentHooks() []agent.Hook {
	p.mu.RLock()
	ms, ch := p.marks, p.changes
	p.mu.RUnlock()
	var store *session.Store
	if p.app != nil {
		store = p.app.Store
	}
	return []agent.Hook{
		sidechatdomain.NewHook(sidechatdomain.HookDeps{
			Store:         store,
			SessionLookup: p.lookupSessionSync,
			Marks:         ms,
			Changes:       ch,
			IsPlanMode:    p.isSessionPlanMode,
		}),
	}
}

// AllowToolForSession 严格仅向 Owner == "plume.side-chat" 的真子会话暴露侧边聊天专属工具。
func (p *Plugin) AllowToolForSession(sessionID, toolName string) bool {
	if !sidechatdomain.IsSideChatTool(toolName) {
		return true
	}
	if !p.enabled.Load() {
		return false
	}
	var store *session.Store
	if p.app != nil {
		store = p.app.Store
	}
	return sidechatdomain.AllowToolForSession(store, p.lookupSessionSync, sessionID, toolName)
}

// --- SessionEventSubscriber ---

// OnSessionEvent 响应会话删除/归档清理绑定与水位，并在后台侧边聊天回复完成后点亮对应顶栏标签未读点。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() || ev.SessionID == "" {
		return
	}
	switch ev.Kind {
	case stateplugins.EventSessionDeleted:
		p.forgetSessionState(ev.SessionID)
	case stateplugins.EventSessionArchived:
		if ev.Archived {
			p.forgetSessionState(ev.SessionID)
		}
	case stateplugins.EventTurnFinished:
		p.handleTurnFinished(ev.SessionID)
	case stateplugins.EventSessionOpened, stateplugins.EventPaneFocusChanged, stateplugins.EventSessionClosed:
		p.SyncApprovalClaims()
	}
}

func (p *Plugin) forgetSessionState(sessionID string) {
	p.mu.Lock()
	bs, ms, ch := p.bindings, p.marks, p.changes
	delete(p.unreadSideIDs, sessionID)
	delete(p.spawnedBySide, sessionID)
	for panelTabID, bindingTabID := range p.panelTabBindings {
		if bs != nil {
			if b, ok := bs.Get(bindingTabID); ok && (b.Parent == sessionID || b.SideID() == sessionID) {
				delete(p.panelTabBindings, panelTabID)
			}
		}
	}
	if p.closeConfirm != nil && (p.closeConfirm.ParentID == sessionID || p.closeConfirm.SideID == sessionID) {
		p.closeConfirm = nil
	}
	p.mu.Unlock()

	if bs != nil {
		_, _ = bs.ForgetSession(sessionID)
	}
	if ms != nil {
		_ = ms.ForgetSession(sessionID)
	}
	if ch != nil {
		ch.ForgetSession(sessionID)
	}
	if p.app != nil && p.app.AgentRuntime.ApprovalClaims != nil {
		p.app.AgentRuntime.ApprovalClaims.ForgetSession(sessionID)
	}
	p.SyncApprovalClaims()
}

func (p *Plugin) handleTurnFinished(sessionID string) {
	sum, ok := p.lookupSessionSync(sessionID)
	if ok && sum.IsChild() && sum.Owner == sidechatdomain.OwnerID {
		if !p.isSideSessionVisibleOnScreen(sum.ParentSessionID, sum.ID) {
			p.mu.Lock()
			p.unreadSideIDs[sum.ID] = true
			host := p.host
			p.mu.Unlock()
			if host != nil {
				host.RequestRepaint()
			}
		}
		return
	}
	if p.app != nil && p.app.AgentRuntime.ChildTasks != nil {
		for _, task := range p.app.AgentRuntime.ChildTasks.ListForParent(sessionID) {
			if task.Status == "running" {
				p.app.AgentRuntime.ChildTasks.Complete(task.ID)
			}
		}
	}
}

// Bindings 返回当前插件持有的绑定存储（供测试与诊断核验）。
func (p *Plugin) Bindings() *sidechatdomain.BindingStore {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.bindings
}

// IsUnread 报告指定侧边子会话当前是否带有未读完成圆点。
func (p *Plugin) IsUnread(sideID string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.unreadSideIDs[strings.TrimSpace(sideID)]
}

// ActiveSideSession 返回指定主会话当前激活顶层面板标签对应的侧边子会话 ID。
func (p *Plugin) ActiveSideSession(parentID string) string {
	if p.app != nil {
		if cur := p.app.ActivePanelTab(); cur != nil && cur.Kind == state.PanelTabKind(sidechatdomain.PanelKind) {
			if sid := p.sideIDForPanelTab(cur.Id); sid != "" {
				return sid
			}
		}
	}
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	if bs == nil {
		return ""
	}
	if first, ok := bs.FirstTab(parentID); ok {
		return first.Binding.SideID()
	}
	return ""
}
