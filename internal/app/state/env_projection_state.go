// env_projection_state.go 维护会话环境卡片增量投影同步入口、工作区 Git/分支切换修订信号，以及环境偏好与后台任务/脚本细粒度信号。
package state

import (
	"slices"

	envview "plume/internal/app/state/environment"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
)

func toProjectionMessage(m *ChatMessage) envview.ProjectionMessage {
	if m == nil {
		return envview.ProjectionMessage{}
	}
	var calls []envview.ProjectionToolCall
	if !m.Mine && len(m.ToolCalls) > 0 {
		for _, tc := range m.ToolCalls {
			if tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
				continue
			}
			calls = append(calls, envview.ProjectionToolCall{
				ID:      tc.Id,
				Name:    tc.Name,
				IsError: tc.IsError,
				Details: tc.Details,
			})
		}
	}
	return envview.ProjectionMessage{
		Mine:       m.Mine,
		FileRefs:   m.FileRefs,
		Images:     m.Images,
		ToolImages: m.ToolImages,
		ToolCalls:  calls,
	}
}

func toProjectionMessages(msgs []*ChatMessage) []envview.ProjectionMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]envview.ProjectionMessage, 0, len(msgs))
	for _, m := range msgs {
		if m != nil {
			out = append(out, toProjectionMessage(m))
		}
	}
	return out
}

// EnsureEnvProjection 返回会话的环境投影句柄；首次读取未初始化夹具时静默水合，零构建期信号写入。
func (v *SessionView) EnsureEnvProjection() *envview.SessionEnvProjection {
	if v == nil {
		return nil
	}
	if !v.EnvProj.Initialized() {
		v.EnvProj.HydrateQuiet(toProjectionMessages(v.Messages), len(v.CompactionRuns))
	}
	return &v.EnvProj
}

// RebuildEnvProjection 按当前消息与压缩记录全量重建会话环境投影，仅推进实际发生变化的细粒度修订号。
func (v *SessionView) RebuildEnvProjection() {
	if v == nil {
		return
	}
	v.EnvProj.Rebuild(toProjectionMessages(v.Messages), len(v.CompactionRuns))
}

// RecordEnvProjectionMessage 增量合入新增消息至会话环境投影；未初始化时先执行全量重建确保历史不遗漏。
func (v *SessionView) RecordEnvProjectionMessage(m *ChatMessage) {
	if v == nil || m == nil {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.RecordMessage(toProjectionMessage(m))
}

// RecordEnvProjectionToolImages 增量合入工具返回图片至会话环境投影。
func (v *SessionView) RecordEnvProjectionToolImages(images []llm.Content) {
	if v == nil || len(images) == 0 {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.RecordToolImages(images)
}

// RecordEnvProjectionApprovedPlan 增量合入已完成的 submit_plan 工具结果至会话环境投影。
func (v *SessionView) RecordEnvProjectionApprovedPlan(tc *ToolCallEntry) {
	if v == nil || tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.RecordApprovedPlanTool(tc.Id, tc.Name, tc.IsError, tc.Details)
}

// SyncEnvCompactionCount 将当前会话 CompactionRuns 数量同步至环境投影并按需推进 CompactionRev。
func (v *SessionView) SyncEnvCompactionCount() {
	if v == nil {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.SyncCompactionCount(len(v.CompactionRuns))
}

// ApprovedPlans 从会话环境投影读取已批准计划快照列表（首次读取自动静默水合）。
func (v *SessionView) ApprovedPlans() []statewf.ApprovedPlanEntry {
	if v == nil {
		return nil
	}
	return v.EnsureEnvProjection().ApprovedPlans()
}

// EnvRefs 从会话环境投影读取去重后的文件与图片引用快照（首次读取自动静默水合）。
func (v *SessionView) EnvRefs() ([]envview.ReferenceFile, []llm.Content) {
	if v == nil {
		return nil, nil
	}
	proj := v.EnsureEnvProjection()
	return proj.FileRefs(), proj.ImageRefs()
}

// EnvCompactionCount 从会话环境投影读取压缩记录计数（首次读取自动静默水合）。
func (v *SessionView) EnvCompactionCount() int {
	if v == nil {
		return 0
	}
	return v.EnsureEnvProjection().CompactionCount()
}

// GitRev 响应式读取并订阅当前工作目录 Git 状态缓存的修订号。
func (e *WorkspaceCacheEntry) GitRev() uint64 {
	if e == nil {
		return 0
	}
	return ensureRevSignal(&e.gitRev).Get()
}

func (e *WorkspaceCacheEntry) bumpGitRev() {
	if e != nil {
		bumpRevSignal(&e.gitRev)
	}
}

func gitStatusEqual(a, b gitutil.Status) bool {
	if a.IsRepo != b.IsRepo || a.Root != b.Root || a.Branch != b.Branch ||
		a.Added != b.Added || a.Removed != b.Removed ||
		a.Upstream != b.Upstream || a.Ahead != b.Ahead || a.Behind != b.Behind ||
		a.RemoteState != b.RemoteState || a.Remote != b.Remote ||
		a.Operation != b.Operation || a.Head != b.Head ||
		a.HasHead != b.HasHead || a.IsDefaultBranch != b.IsDefaultBranch ||
		a.ErrReason != b.ErrReason {
		return false
	}
	if (a.Unpushed == nil) != (b.Unpushed == nil) {
		return false
	}
	if a.Unpushed != nil && *a.Unpushed != *b.Unpushed {
		return false
	}
	return slices.Equal(a.Changes, b.Changes)
}

// GitStatusRevFor 响应式读取并订阅指定工作目录 Git 状态缓存的修订号；空目录返回 0。
func (a *App) GitStatusRevFor(cwd string) uint64 {
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return 0
	}
	return e.GitRev()
}

// WatchBranchSwitching 响应式读取并订阅全局 Git 分支切换忙碌态。
func (a *App) WatchBranchSwitching() bool {
	if a == nil {
		return false
	}
	return watchLazySignal(&a.Workspace.branchSwitchingSig, a.Workspace.BranchSwitching)
}

// SetBranchSwitching 在主线程更新 Git 分支切换忙碌态并同步细粒度信号。
func (a *App) SetBranchSwitching(switching bool) {
	if a != nil {
		setLazySignal(&a.Workspace.BranchSwitching, &a.Workspace.branchSwitchingSig, switching)
	}
}

// SetEnvironmentCardPrefs 归一化并写入 Prefs.EnvironmentCard 细粒度信号（唯一事实源）。
func (a *App) SetEnvironmentCardPrefs(next envview.Prefs) {
	if a == nil {
		return
	}
	norm := envview.ClonePrefs(next)
	a.Prefs.SetEnvironmentCard(&norm)
}

// BgJobsAndWakeupsRev 响应式读取并订阅后台任务与定时唤醒变更修订号。
func (a *App) BgJobsAndWakeupsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.bgJobsAndWakeupsRev).Get()
}

// BumpBgJobsAndWakeupsRev 在主线程递增后台任务与定时唤醒修订号。
func (a *App) BumpBgJobsAndWakeupsRev() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.bgJobsAndWakeupsRev)
	}
}

// ScriptsRev 响应式读取并订阅项目脚本配置变更修订号。
func (a *App) ScriptsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.scriptsRev).Get()
}

// BumpScriptsRev 在主线程递增项目脚本配置修订号。
func (a *App) BumpScriptsRev() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.scriptsRev)
	}
}

// RunningScriptsRev 响应式读取并订阅运行中项目脚本映射变更修订号。
func (a *App) RunningScriptsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.runningScriptsRev).Get()
}

// BumpRunningScriptsRev 在主线程递增运行中项目脚本修订号。
func (a *App) BumpRunningScriptsRev() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.runningScriptsRev)
	}
}

// RepoScriptsRev 响应式读取并订阅仓库可导入脚本缓存修订号。
func (a *App) RepoScriptsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.repoScriptsRev).Get()
}

// BumpRepoScriptsRev 在主线程递增仓库可导入脚本缓存修订号。
func (a *App) BumpRepoScriptsRev() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.repoScriptsRev)
	}
}
