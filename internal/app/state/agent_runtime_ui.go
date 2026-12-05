// agent_runtime_ui.go 定义主线程 UI 独占的 AgentRuntimeState、上下文分段与仓库脚本缓存状态（零锁）。
package state

import (
	"sync"
	"time"

	statediag "plume/internal/app/state/diagnostics"
	envreg "plume/internal/app/state/environment/registry"
	stateext "plume/internal/app/state/extensions"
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
