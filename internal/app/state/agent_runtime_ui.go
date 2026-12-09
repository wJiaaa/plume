// agent_runtime_ui.go 定义主线程 UI 独占的 AgentRuntimeState、上下文分段与仓库脚本缓存状态（零锁）。
package state

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	statediag "plume/internal/app/state/diagnostics"
	envreg "plume/internal/app/state/environment/registry"
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
	corescripts "plume/internal/core/workspace/project/scripts"
)

// ContextSegment 表示上下文窗口统计条中的单个分段及其 token 计数。
type ContextSegment struct {
	Key    string
	Tokens int
}

// RepoScriptsCacheState 缓存当前工作区仓库脚本扫描结果（主线程独占）。
type RepoScriptsCacheState struct {
	Root    string
	At      time.Time
	Loading bool
	Gen     uint64
	Scripts []corescripts.ProjectScript
}

// ApprovalClaims 与 NewApprovalClaims 转发自 state/workflow，保持跨包调用签名零改动。
type ApprovalClaims = statewf.ApprovalClaims

var NewApprovalClaims = statewf.NewApprovalClaims

// StewardBannerState 保存主会话顶部展示的插件代管会话（Steward）只读快照（零 pluginhost 依赖）。
type StewardBannerState struct {
	Active                             bool
	PluginID, DisplayName, RelayNotice string
}

// AgentRuntimeState 承载主线程 UI 独占的工作流、诊断、扩展中心与插件设置界面状态。
type AgentRuntimeState struct {
	ProjectNoticeSigs     map[string]string
	Workflow              statewf.Runtime
	JobsPanel             statediag.JobsPanelState
	TracePanel            statediag.TracePanelState
	ScriptsSettings       statediag.ScriptsSettingsState
	SetupBar              statediag.SetupStatusBar
	EnvRuntime            envreg.RuntimeState
	RunningScripts        map[string]*envreg.RunningScriptInfo
	RepoScriptsCache      RepoScriptsCacheState
	Steward               StewardBannerState
	ExtHubCache           any
	SidebarNav            stateext.SidebarNavState
	ExtensionsHub         stateext.HubState
	Elicitation           stateext.ElicitationState
	PendingHooks          stateext.PendingHooksState
	HookRunsModal         stateext.HookRunsModalState
	MemoryPreview         stateext.MemoryPreviewState
	SettingsHooks         any
	SettingsWebSearch     any
	SettingsIndex         any
	SettingsMemory        any
	SettingsPlugins       any
	SettingsPluginsActive bool
	PluginToggleFn        func(id string, enabled bool) error
}

// LeaveExtensions 若当前处于活动栏「扩展」页则切回「对话」页。
func (r *AgentRuntimeState) LeaveExtensions() {
	if r != nil && r.SidebarNav.IsExtensions() {
		r.SidebarNav.SwitchTo(stateext.PageChats)
	}
}

// IsStewardActiveNow 实时判断宿主当前是否处于插件代管会话状态（优先直查线程安全 Runtime 回调，回退 UI 快照）。
func (a *App) IsStewardActiveNow() bool {
	if a == nil {
		return false
	}
	if a.RT != nil && a.RT.IsStewardActiveFn != nil {
		return a.RT.IsStewardActiveFn()
	}
	return a.AgentRuntime.Steward.Active
}

// GlobalProjectSnapshot 将应用全局偏好转换为供 project.LoadProjectConfigWithGlobal 对比的纯值快照。
func (a *App) GlobalProjectSnapshot() project.GlobalSnapshot {
	return prefs.GlobalProjectSnapshot(a.Prefs)
}

// ApplyProjectRetryPolicy 将项目级重试策略覆写片段深合并至全局重试策略并做合法性归一化。
func ApplyProjectRetryPolicy(base llm.RetryPolicy, ov *project.RetryPolicyConfig) llm.RetryPolicy {
	return prefs.ApplyProjectRetryPolicy(base, ov)
}

// Closed 返回在 Runtime.Close 开始关停时关闭的信号通道；零值 Runtime 返回 nil。
func (r *Runtime) Closed() <-chan struct{} {
	if r == nil {
		return nil
	}
	return r.closedCh
}

// PublishConfig 向后台协程单向发布最新的只读运行时配置快照。
func (r *Runtime) PublishConfig(cfg RuntimeConfig) {
	if r == nil {
		return
	}
	snap := cfg
	r.config.Store(&snap)
}

// Config 读取最近一次由主线程发布的运行时只读配置快照。
func (r *Runtime) Config() RuntimeConfig {
	if r != nil {
		if p := r.config.Load(); p != nil {
			return *p
		}
	}
	return RuntimeConfig{RetryPolicy: llm.DefaultRetryPolicy()}
}

// RetryPolicy 返回当前生效的全局重试策略快照。
func (r *Runtime) RetryPolicy() llm.RetryPolicy {
	return r.Config().RetryPolicy
}

// SetCurrentSessionID 由主线程在打开或切换会话时原子发布当前活跃会话 ID，供后台协程无锁安全读取。
func (r *Runtime) SetCurrentSessionID(id string) {
	if r == nil {
		return
	}
	r.currentSessionID.Store(id)
}

// CurrentSessionID 无锁读取最近一次由主线程发布的当前活跃会话 ID；未设置或零值 Runtime 返回空串。
func (r *Runtime) CurrentSessionID() string {
	if r == nil {
		return ""
	}
	if v, ok := r.currentSessionID.Load().(string); ok {
		return v
	}
	return ""
}

// Spawn 在受 Runtime 生命周期追踪的后台协程中执行 fn。
func (r *Runtime) Spawn(fn func()) {
	if r == nil || fn == nil {
		return
	}
	r.turnWG.Add(1)
	go func() {
		defer r.turnWG.Done()
		fn()
	}()
}

// TrackTurn 手动登记一个后台任务生命周期并返回幂等结束回调。
func (r *Runtime) TrackTurn() func() {
	if r == nil {
		return func() {}
	}
	r.turnWG.Add(1)
	var once sync.Once
	return func() { once.Do(r.turnWG.Done) }
}

// WaitTurns 阻塞等待全部经 Spawn/TrackTurn 登记的在途后台任务完成。
func (r *Runtime) WaitTurns() {
	if r != nil {
		r.turnWG.Wait()
	}
}

// FlushDB 阻塞等待此前提交至 DBWriter 的全部串行写库任务执行完毕。
func (r *Runtime) FlushDB() {
	if r != nil && r.DBWriter != nil {
		r.DBWriter.Flush()
	}
}

// TriggerMediaGC 将最新活跃草稿媒体保留集合提交给防抖单工作协程执行孤儿媒体清理。
func (r *Runtime) TriggerMediaGC(keep map[string]bool) {
	if r != nil && r.MediaGC != nil {
		r.MediaGC.Trigger(keep)
	}
}

// OnSessionStopped 在会话被用户停止时同步通知协作中枢与子任务追踪器（零锁委托）。
func (r *Runtime) OnSessionStopped(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	if r.CollabHub != nil {
		r.CollabHub.SetStopped(sessionID, true)
	}
	if r.ChildTasks != nil {
		r.ChildTasks.CancelByParentStop(sessionID)
	}
}

// OnSessionArchived 在会话归档时结清协作中枢投递与来信账本（零锁委托）。
func (r *Runtime) OnSessionArchived(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	if r.CollabHub != nil {
		r.CollabHub.CancelSession(sessionID, delivery.CancelClosed)
	}
	if r.LetterLedger != nil {
		r.LetterLedger.CloseForSession(sessionID, "session_archived")
	}
}

// OnSessionDeleted 在会话永久删除时清理全部协作、审批认领与流控运行态（零锁委托）。
func (r *Runtime) OnSessionDeleted(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	if r.CollabHub != nil {
		r.CollabHub.CancelSession(sessionID, delivery.CancelClosed)
	}
	if r.LetterLedger != nil {
		r.LetterLedger.CloseForSession(sessionID, "session_deleted")
	}
	if r.ChildTasks != nil {
		r.ChildTasks.ForgetSession(sessionID)
	}
	if r.PeerPacer != nil {
		r.PeerPacer.ForgetSession(sessionID)
	}
	if r.ApprovalClaims != nil {
		r.ApprovalClaims.ForgetSession(sessionID)
	}
	if r.TurnCauses != nil {
		r.TurnCauses.Clear(sessionID)
	}
	if r.SpawnedReports != nil {
		r.SpawnedReports.ForgetSession(sessionID)
	}
}

// ResolveDesktopNotifySessionID 将系统桌面通知会话折回到未归档顶层父会话；独立插件会话或找不到有效父会话时返回 false。
func (a *App) ResolveDesktopNotifySessionID(sessionID string) (string, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || a == nil {
		return "", false
	}
	s, ok := a.FindSession(sid)
	if !ok {
		return sid, true
	}
	target := s
	if s.IsChild() || s.IsSubsession() {
		seen := map[string]bool{s.ID: true}
		cur := s
		for cur.IsChild() || cur.IsSubsession() {
			pid := strings.TrimSpace(cur.ParentSessionID)
			if pid == "" || seen[pid] {
				return "", false
			}
			seen[pid] = true
			parent, found := a.FindSession(pid)
			if !found {
				return "", false
			}
			cur = parent
		}
		target = cur
	}
	if target.Archived || strings.TrimSpace(target.Owner) != "" {
		return "", false
	}
	return target.ID, true
}

// DrawActionSpinner 绘制动作按钮与状态条的统一旋转指示器，并自动遵循当前减弱动效偏好。
func (a *App) DrawActionSpinner(size float32, col s.Color) {
	anim.DrawActionSpinner(size, col, a.ReduceMotion())
}

// WrapWebViewFactory 将返回 (*mygo.WebView, error) 的宿主工厂统一包装为外部插件槽位所需的无错工厂。
func WrapWebViewFactory(fn func(mygo.WebViewOptions) (*mygo.WebView, error)) func(mygo.WebViewOptions) *mygo.WebView {
	if fn == nil {
		return nil
	}
	return func(opts mygo.WebViewOptions) *mygo.WebView {
		wv, err := fn(opts)
		if err != nil {
			return nil
		}
		return wv
	}
}

// ExtractPopoutWebViewFactory 从独立弹出窗口句柄中提取兼容两类签名的 WebView 构造工厂。
func ExtractPopoutWebViewFactory(win PopoutWindow) func(mygo.WebViewOptions) *mygo.WebView {
	if win == nil {
		return nil
	}
	if f, ok := win.(interface {
		NewWebView(mygo.WebViewOptions) *mygo.WebView
	}); ok {
		return f.NewWebView
	}
	if f, ok := win.(interface {
		NewWebView(mygo.WebViewOptions) (*mygo.WebView, error)
	}); ok {
		return WrapWebViewFactory(f.NewWebView)
	}
	return nil
}

// ResolveSessionWebViewTarget 解析当前对话流/审批/代码块所属窗口（主窗或独立会话弹出窗）及其 WebView 构造工厂。
func ResolveSessionWebViewTarget(a *App, cp *ChatPane) (popout bool, windowID string, newWV func(mygo.WebViewOptions) *mygo.WebView) {
	windowID = "main"
	if sw := a.WindowPopout(); sw != nil {
		return true, "session-" + sw.SessionID, ExtractPopoutWebViewFactory(sw.Win)
	}
	if a != nil {
		for _, cand := range []*ChatPane{a.Overlays.RenderPane, cp} {
			if cand == nil || !cand.IsPopout() {
				continue
			}
			if sw := a.PopoutWindowForPane(cand.ID); sw != nil {
				return true, "session-" + sw.SessionID, ExtractPopoutWebViewFactory(sw.Win)
			}
			if cand.SessionID != "" {
				if sw := a.Panels.SessionWindows[cand.SessionID]; sw != nil {
					return true, "session-" + sw.SessionID, ExtractPopoutWebViewFactory(sw.Win)
				}
				return true, "session-" + cand.SessionID, nil
			}
			return true, "session-", nil
		}
		newWV = WrapWebViewFactory(a.Host.NewWebView)
	}
	return false, windowID, newWV
}

// ResolvePanelWebViewTarget 解析右侧面板或独立弹出面板窗所属窗口、归属会话与 WebView 构造工厂。
func ResolvePanelWebViewTarget(
	a *App,
	tab *PanelTab,
	override func(mygo.WebViewOptions) (*mygo.WebView, error),
) (popout bool, windowID, sessionID string, newWV func(mygo.WebViewOptions) *mygo.WebView) {
	windowID = "main"
	if a != nil {
		sessionID = a.CurrentID
	}
	rawFactory := override
	if a != nil && tab != nil {
		for _, pw := range a.Panels.PanelWindows {
			if pw != nil && pw.Tab == tab {
				popout = true
				windowID = fmt.Sprintf("panel-%d", tab.Id)
				if pw.OwnerSessionID != "" {
					sessionID = pw.OwnerSessionID
				}
				if rawFactory != nil {
					return popout, windowID, sessionID, WrapWebViewFactory(rawFactory)
				}
				return popout, windowID, sessionID, ExtractPopoutWebViewFactory(pw.Win)
			}
		}
		if rawFactory == nil {
			rawFactory = a.Host.NewWebView
		}
	}
	return popout, windowID, sessionID, WrapWebViewFactory(rawFactory)
}

// RailMeterPopoverState 记录侧栏环形配额指示器的悬停详情卡状态（主线程独占，零锁）。
type RailMeterPopoverState struct {
	HoveredID, ShownID, Suppressed string
	HoverSince, LeaveSince         time.Time
	Handles                        map[string]ui.Element
	TopRight                       bool
	VisibleCount                   int
}

// 侧栏环形指标与自定义页侧栏纯值类型别名，供 sidebar/rail 域直接消费而无需引用插件扩展注册表包。
type (
	RailMeterRing              = stateplugins.RailMeterRing
	RailMeterKV                = stateplugins.RailMeterKV
	RailMeterItem              = stateplugins.RailMeterItem
	PageSidebarReq             = stateplugins.PageSidebarReq
	RailPageSidebarContributor = stateplugins.RailPageSidebarContributor
)
