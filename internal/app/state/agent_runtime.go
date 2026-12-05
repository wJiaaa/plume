// agent_runtime.go 集中承载 Phase 3 Agent 认知内核共享运行态、审批认领管理器与多会话协作运行时句柄。
package state

import (
	"sync"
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

	// Phase 6 扩展生态运行时与界面状态
	ExtBundle         *toolsext.Bundle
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

type approvalClaimEntry struct {
	id       uint64
	ownerKey string
}

// ApprovalClaims 以引用计数方式管理子会话的审批展示归属，防止切换面板标签时出现审批闪烁或重复弹窗。
type ApprovalClaims struct {
	mu        sync.RWMutex
	nextID    uint64
	bySession map[string][]approvalClaimEntry
}

// NewApprovalClaims 创建线程安全的引用计数审批认领管理器。
func NewApprovalClaims() *ApprovalClaims {
	return &ApprovalClaims{bySession: map[string][]approvalClaimEntry{}}
}

// Claim 为指定会话登记一条由 ownerKey 持有的审批认领，返回幂等释放函数；
// 多个面板/标签同时认领时引用计数累加，仅当全部释放后才解除认领。
func (c *ApprovalClaims) Claim(sessionID, ownerKey string) func() {
	if c == nil || sessionID == "" || ownerKey == "" {
		return func() {}
	}
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.bySession[sessionID] = append(c.bySession[sessionID], approvalClaimEntry{id: id, ownerKey: ownerKey})
	c.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() { c.releaseByID(sessionID, id) })
	}
}

func (c *ApprovalClaims) releaseByID(sessionID string, id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries := c.bySession[sessionID]
	for i, e := range entries {
		if e.id == id {
			entries = append(entries[:i], entries[i+1:]...)
			if len(entries) == 0 {
				delete(c.bySession, sessionID)
			} else {
				c.bySession[sessionID] = entries
			}
			return
		}
	}
}

// IsClaimed 报告指定会话当前是否存在至少一个有效审批认领。
func (c *ApprovalClaims) IsClaimed(sessionID string) bool {
	if c == nil || sessionID == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.bySession[sessionID]) > 0
}

// Owner 返回指定会话当前生效的认领者标识（存在多个叠加认领时返回最近一次认领者），未认领返回空串。
func (c *ApprovalClaims) Owner(sessionID string) string {
	if c == nil || sessionID == "" {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	entries := c.bySession[sessionID]
	if len(entries) == 0 {
		return ""
	}
	return entries[len(entries)-1].ownerKey
}

// RefCount 返回指定会话当前的活跃认领引用计数。
func (c *ApprovalClaims) RefCount(sessionID string) int {
	if c == nil || sessionID == "" {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.bySession[sessionID])
}

// ReleaseOwner 一次性释放指定 ownerKey 在所有会话上持有的全部审批认领（如关闭整个插件面板时）。
func (c *ApprovalClaims) ReleaseOwner(ownerKey string) {
	if c == nil || ownerKey == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for sid, entries := range c.bySession {
		kept := entries[:0]
		for _, e := range entries {
			if e.ownerKey != ownerKey {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(c.bySession, sid)
		} else {
			c.bySession[sid] = kept
		}
	}
}

// ForgetSession 清除指定会话的全部审批认领记录（用于会话归档或删除）。
func (c *ApprovalClaims) ForgetSession(sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.bySession, sessionID)
}

// LeaveExtensions 若当前处于活动栏「扩展」页则切回「对话」页。
func (r *AgentRuntimeState) LeaveExtensions() {
	if r != nil && r.SidebarNav.IsExtensions() {
		r.SidebarNav.SwitchTo(stateext.PageChats)
	}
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
