// agent_runtime.go 集中承载 Phase 3 Agent 认知内核共享运行态、审批认领管理器与多会话协作运行时句柄。
package state

import (
	"time"

	statediag "plume/internal/app/state/diagnostics"
	envreg "plume/internal/app/state/environment/registry"
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/market"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/core/workspace/scratch"
)

// WorkspaceScope 转发自 core/workspace.Scope，便于 shell/turnhost 透传完整工作区边界而无需越层新增导入。
type WorkspaceScope = workspace.Scope

// PersonalizationPrefs 转发自 state/prefs，便于垂直业务域直接引用全局个性化偏好结构。
type PersonalizationPrefs = prefs.PersonalizationPrefs

// ContextSegment 描述上下文用量多色分段条与图例中的单个来源段落。
type ContextSegment struct {
	Key    string // "systemPrompt" | "memoryFiles" | "tools" | "mcpTools" | "skills" | "messages" | "free"
	Tokens int
}

// RepoScriptsCacheState 缓存仓库根目录 .plume/scripts.json 的只读扫描结果，避免环境卡片 60Hz 渲染每帧扫盘。
type RepoScriptsCacheState struct {
	Root    string
	At      time.Time
	Loading bool
	Gen     uint64
	Scripts []corescripts.ProjectScript
}

// StewardBannerState 保存主会话顶部展示的插件代管会话（Steward）只读快照（零 pluginhost 依赖）。
type StewardBannerState struct {
	Active      bool
	PluginID    string
	DisplayName string
	RelayNotice string
}

// AgentRuntimeState 汇聚 Prompt 预设存储、临时区管理器、项目告警缓存、Phase 4 工作流运行态与 Phase 5 诊断/脚本运行态。
type AgentRuntimeState struct {
	PromptPresets     *prompt.PresetStore
	ScratchMgr        *scratch.Manager
	ProjectNoticeSigs map[string]string
	Workflow          statewf.Runtime

	// Phase 5 运行时引擎与界面状态
	BgJobs           *bgjobs.Manager
	Wakeups          *wakeups.Manager
	Diagnostics      *corediag.Store
	Scripts          *corescripts.Store
	WorktreeInit     corescripts.WorktreeInitRunner
	TermExec         bgjobs.TerminalExecutor
	JobsPanel        statediag.JobsPanelState
	TracePanel       statediag.TracePanelState
	ScriptsSettings  statediag.ScriptsSettingsState
	SetupBar         statediag.SetupStatusBar
	EnvRegistry      *envreg.Registry
	EnvRuntime       envreg.RuntimeState
	RunningScripts   map[string]*envreg.RunningScriptInfo
	RepoScriptsCache RepoScriptsCacheState

	// Phase 6 / Phase 10 扩展生态运行时与界面状态
	ExtBundle         *toolsext.Bundle
	MarketClient      *market.Client
	MarketStore       *market.Store
	MarketAutoUpdater *market.AutoUpdater
	Steward           StewardBannerState
	IsStewardActiveFn func() bool
	ExtHubCache       any
	SidebarNav        stateext.SidebarNavState
	ExtensionsHub     stateext.HubState
	Elicitation       stateext.ElicitationState
	PendingHooks      stateext.PendingHooksState
	HookRunsModal     stateext.HookRunsModalState
	MemoryPreview     stateext.MemoryPreviewState
	SettingsHooks     any
	SettingsWebSearch any
	SettingsIndex     any
	SettingsMemory    any

	// 内置插件微内核与设置页运行态
	Plugins               *stateplugins.Registry
	SettingsPlugins       any // 惰性持有 *settings/dialog/plugins.State，经 StateFor 强类型访问
	SettingsPluginsActive bool
	PluginToggleFn        func(id string, enabled bool) error // 由 shell/builtin 装配的热启停入口

	// M2 多会话协作运行时句柄（惰性经 EnsureCollabRuntime 初始化）
	ApprovalClaims *ApprovalClaims
	CollabHub      *delivery.CollabHub
	TurnCauses     *delivery.CauseTracker
	LetterLedger   *delivery.LetterLedger
	SpawnedReports *delivery.SpawnedReportTracker
	ChildTasks     *delivery.ChildTaskTracker
	PeerPacer      *guard.PeerPacer
	Waiters        guard.PendingWaiters
}

// EnsureCollabRuntime 惰性初始化多会话协作运行时的全部线程安全核心句柄，已装配字段保持不变。
func (r *AgentRuntimeState) EnsureCollabRuntime() {
	if r == nil {
		return
	}
	if r.ApprovalClaims == nil {
		r.ApprovalClaims = NewApprovalClaims()
	}
	if r.TurnCauses == nil {
		r.TurnCauses = delivery.NewCauseTracker()
	}
	if r.LetterLedger == nil {
		r.LetterLedger = delivery.NewLetterLedger()
	}
	if r.SpawnedReports == nil {
		r.SpawnedReports = delivery.NewSpawnedReportTracker()
	}
	if r.ChildTasks == nil {
		r.ChildTasks = delivery.NewChildTaskTracker()
	}
	if r.CollabHub == nil {
		r.CollabHub = delivery.NewCollabHub(delivery.CollabHubOptions{Ledger: r.LetterLedger})
	}
	if r.PeerPacer == nil {
		r.PeerPacer = guard.NewPeerPacer()
	}
	if r.Waiters == nil {
		r.Waiters = r.ChildTasks
	}
}

// OnSessionStopped 在会话主动停止时切换 CollabHub 停止态（保信至 held）并取消该父会话的未终结子任务。
func (r *AgentRuntimeState) OnSessionStopped(sessionID string) {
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

// OnSessionArchived 在会话归档时结清协作中枢在途投递与未读来信（不杀活跃轮次）。
func (r *AgentRuntimeState) OnSessionArchived(sessionID string) {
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

// OnSessionDeleted 在会话删除时彻底结清协作中枢、未读来信、子任务、互通限流器、审批认领与轮次来源状态。
func (r *AgentRuntimeState) OnSessionDeleted(sessionID string) {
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

// ApprovalClaims 与 NewApprovalClaims 转发自 state/workflow，保持跨包调用签名零改动。
type ApprovalClaims = statewf.ApprovalClaims

var NewApprovalClaims = statewf.NewApprovalClaims

// LeaveExtensions 若当前处于活动栏「扩展」页则切回「对话」页。
func (r *AgentRuntimeState) LeaveExtensions() {
	if r != nil && r.SidebarNav.IsExtensions() {
		r.SidebarNav.SwitchTo(stateext.PageChats)
	}
}

// IsStewardActiveNow 实时判断宿主当前是否处于插件代管会话状态（优先直查线程安全宿主回调，回退 UI 快照）。
func (a *App) IsStewardActiveNow() bool {
	if a == nil {
		return false
	}
	if a.AgentRuntime.IsStewardActiveFn != nil && a.AgentRuntime.IsStewardActiveFn() {
		return true
	}
	return a.AgentRuntime.Steward.Active
}

// GlobalProjectSnapshot 将应用全局偏好转换为供 project.LoadProjectConfigWithGlobal 对比的纯值快照。
func (a *App) GlobalProjectSnapshot() project.GlobalSnapshot {
	inst, tone := a.Prefs.ResolvedPersonalization()
	rp := a.Prefs.ResolvedRetryPolicy()
	return project.GlobalSnapshot{
		PermissionMode:     string(a.Prefs.ResolvedPermissionMode()),
		DefaultModel:       a.Prefs.Model,
		FavoriteModels:     a.Prefs.StarredModels,
		ImageModel:         a.Prefs.ImageModel,
		Thinking:           a.Prefs.ThinkingEffort,
		CustomInstructions: inst,
		Tone:               tone,
		RetryPolicy:        retryPolicyToProjectConfig(rp),
	}
}

// ApplyProjectRetryPolicy 将项目级重试策略覆写片段深合并至全局重试策略并做合法性归一化。
func ApplyProjectRetryPolicy(base llm.RetryPolicy, ov *project.RetryPolicyConfig) llm.RetryPolicy {
	out := llm.NormalizeRetryPolicy(base)
	if ov == nil {
		return out
	}
	if ov.Network != nil {
		out.Network = applyProjectRetryRule(out.Network, ov.Network)
	}
	if ov.Upstream != nil {
		out.Upstream = applyProjectRetryRule(out.Upstream, ov.Upstream)
	}
	return llm.NormalizeRetryPolicy(out)
}

func applyProjectRetryRule(base llm.RetryRule, ov *project.RetryRuleConfig) llm.RetryRule {
	if ov == nil {
		return base
	}
	if ov.HasRetries {
		if ov.Retries == nil {
			base.Retries = nil
		} else {
			base.Retries = llm.RetryInt(*ov.Retries)
		}
	}
	if ov.Strategy != nil {
		base.Strategy = llm.RetryStrategy(*ov.Strategy)
	}
	if ov.IntervalMs != nil {
		base.IntervalMs = *ov.IntervalMs
	}
	if ov.MaxIntervalMs != nil {
		base.MaxIntervalMs = *ov.MaxIntervalMs
	}
	return base
}

func retryPolicyToProjectConfig(rp llm.RetryPolicy) *project.RetryPolicyConfig {
	n := llm.NormalizeRetryPolicy(rp)
	return &project.RetryPolicyConfig{
		Network:  retryRuleToProjectConfig(n.Network),
		Upstream: retryRuleToProjectConfig(n.Upstream),
	}
}

func retryRuleToProjectConfig(r llm.RetryRule) *project.RetryRuleConfig {
	strat := string(r.Strategy)
	iv := r.IntervalMs
	maxIv := r.MaxIntervalMs
	out := &project.RetryRuleConfig{
		HasRetries:    true,
		Strategy:      &strat,
		IntervalMs:    &iv,
		MaxIntervalMs: &maxIv,
	}
	if r.Retries != nil {
		v := *r.Retries
		out.Retries = &v
	}
	return out
}
