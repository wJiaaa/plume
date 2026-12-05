// agent_runtime.go 集中承载 Phase 3 Agent 认知内核共享运行态（身份预设、临时目录、项目配置告警去重与上下文分段模型）。
package state

import (
	"time"

	statediag "plume/internal/app/state/diagnostics"
	envreg "plume/internal/app/state/environment/registry"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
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
}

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
