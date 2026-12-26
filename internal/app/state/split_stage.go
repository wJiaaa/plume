// split_stage.go 维护主舞台双会话分屏控制器状态联动，以及会话环境投影与工作区/脚本/后台任务细粒度修订信号入口（主线程独占零锁）。
package state

import (
	"slices"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
)

// SplitDraftSnapshot 记录单/双屏形态切换前的可见窗格与对应会话绑定，供切换后按目标窗格精准迁回草稿。
type SplitDraftSnapshot struct {
	WasSplit        bool
	PrevPrimaryID   string
	PrevSecondaryID string
}

// EnsureSplitStage 惰性初始化并返回挂在状态内核上的主舞台双会话分屏控制器。
func (a *App) EnsureSplitStage() *pane.SplitController {
	if a == nil {
		return nil
	}
	if a.SplitStage == nil {
		share := a.ChatSplit.Share
		if share <= 0 {
			share = pane.SplitDefaultShare
		}
		a.SplitStage = pane.NewSplitController(share)
	}
	if a.ChatSplit.Share <= 0 {
		a.ChatSplit.Share = a.SplitStage.Share()
	}
	return a.SplitStage
}

// IsSplitViewEnabled 报告用户当前是否在常规设置中启用了内建双会话分屏能力。
func (a *App) IsSplitViewEnabled() bool {
	return a != nil && a.Prefs.IsSplitViewEnabled()
}

// IsSplitStageActive 报告主舞台双会话分屏当前是否处于激活接管态（含窄屏临时退化保活期）。
func (a *App) IsSplitStageActive() bool {
	return a != nil && a.SplitStage != nil && a.SplitStage.Active() && a.Prefs.IsSplitViewEnabled()
}

// IsSplitVisibleNow 报告双会话分屏在最近已知窗口与舞台尺寸下是否实际并排渲染双屏。
func (a *App) IsSplitVisibleNow() bool {
	if !a.IsSplitStageActive() {
		return false
	}
	winW := a.MainWindow().LastWinW
	if winW <= 0 {
		winW = pane.SplitCompactMaxWidth
	}
	stageW := a.ChatSplit.LastStageW
	if stageW <= 0 {
		stageW = pane.MinSplitStageWidth
	}
	return a.SplitStage.ComputeLayout(a.CurrentID, winW, stageW).SplitRendered
}

// IsSplitStageRendered 报告在给定窗口与舞台宽度下当前帧是否实际并排渲染双屏（未因窄窗退化）。
func (a *App) IsSplitStageRendered(winW, stageW float32) bool {
	if !a.IsSplitStageActive() {
		return false
	}
	if winW <= 0 {
		winW = stageW
	}
	return a.SplitStage.ComputeLayout(a.CurrentID, winW, stageW).SplitRendered
}

// ActiveStageSessionID 返回双会话分屏激活时主舞台当前聚焦的会话 ID；未处于分屏接管态时返回空串。
func (a *App) ActiveStageSessionID() string {
	if !a.IsSplitStageActive() {
		return ""
	}
	return a.CurrentID
}

// VisibleStageSessionIDs 返回双会话分屏激活时屏上实际可见的非空会话 ID（窄屏退化单屏时仅返回焦点会话；未激活返回 nil）。
func (a *App) VisibleStageSessionIDs() []string {
	if !a.IsSplitStageActive() {
		return nil
	}
	if !a.IsSplitVisibleNow() {
		if a.CurrentID == "" {
			return nil
		}
		return []string{a.CurrentID}
	}
	return a.SplitStage.VisibleSessionIDs(a.CurrentID)
}

// SetSplitShare 更新主舞台分屏内存比例并同步回 ChatSplit.Share，返回归一化后的实际比例。
func (a *App) SetSplitShare(share float32) float32 {
	if a == nil {
		return pane.SplitDefaultShare
	}
	norm := a.EnsureSplitStage().SetShare(share)
	a.ChatSplit.Share = norm
	a.SyncStageNav()
	return norm
}

// SyncSplitPanesFromController 将 SplitStage 当前左右会话绑定同步回 Composer.Panes，保持主副窗格槽位与焦点一致。
func (a *App) SyncSplitPanesFromController(focusedID string) {
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if mgr == nil {
		return
	}
	st := a.EnsureSplitStage().State()
	if !st.Active {
		if mgr.IsSplit() {
			if mgr.ActiveID == pane.SecondaryID {
				mgr.ClosePane(pane.PrimaryID)
			} else {
				mgr.ClosePane(pane.SecondaryID)
			}
			a.MainWindow().DisposePane(pane.SecondaryID)
		}
		if mgr.Primary != nil {
			mgr.Primary.SessionID = focusedID
			mgr.ActiveID = mgr.Primary.ID
		}
		return
	}

	if mgr.Secondary == nil {
		mgr.Secondary = pane.NewChatPaneWithComposer(pane.SecondaryID, pane.ModeFull, pane.PaneSplit, pane.NewComposerUIState())
	} else {
		mgr.Secondary.Kind = pane.PaneSplit
		mgr.Secondary.EnsureComposer()
	}
	if st.OtherSide == pane.SplitSideLeft {
		mgr.Primary.SessionID = st.OtherSessionID
		mgr.Secondary.SessionID = focusedID
		mgr.SetActive(pane.SecondaryID)
	} else {
		mgr.Primary.SessionID = focusedID
		mgr.Secondary.SessionID = st.OtherSessionID
		mgr.SetActive(pane.PrimaryID)
	}
}

// CaptureSplitDraftSnapshot 在单/双屏形态切换前保存可见窗格草稿；discardSessionID 非空时放弃该已删会话的草稿。
func (a *App) CaptureSplitDraftSnapshot(discardSessionID string) SplitDraftSnapshot {
	if a == nil {
		return SplitDraftSnapshot{}
	}
	mgr := a.EnsurePanes()
	snap := SplitDraftSnapshot{
		WasSplit: mgr.IsSplit(),
	}
	if mgr.Primary != nil {
		snap.PrevPrimaryID = mgr.Primary.SessionID
	}
	if mgr.Secondary != nil {
		snap.PrevSecondaryID = mgr.Secondary.SessionID
	}
	for _, cp := range []*ChatPane{mgr.Primary, mgr.Secondary} {
		if cp == nil || (discardSessionID != "" && cp.SessionID == discardSessionID) {
			continue
		}
		a.SavePaneDraft(cp)
	}
	return snap
}

// RestoreSplitDraftsAfterTransition 按形态切换结果将草稿迁入目标窗格，同会话原地切焦不覆盖活输入框状态。
func (a *App) RestoreSplitDraftsAfterTransition(snap SplitDraftSnapshot) {
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if !mgr.IsSplit() {
		if a.CurrentID != snap.PrevPrimaryID {
			a.RestorePaneDraft(mgr.Primary)
		}
		return
	}
	if mgr.Primary.SessionID != snap.PrevPrimaryID {
		a.RestorePaneDraft(mgr.Primary)
	}
	if !snap.WasSplit || mgr.Secondary.SessionID != snap.PrevSecondaryID {
		a.RestorePaneDraft(mgr.Secondary)
	}
}

// CollapseSplitToActiveSinglePane 保留当前激活会话与双屏草稿并安全收拢回单屏，重置分屏控制器与内存比例。
func (a *App) CollapseSplitToActiveSinglePane() {
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if mgr != nil {
		snap := a.CaptureSplitDraftSnapshot("")
		if mgr.IsSplit() {
			if mgr.ActiveID == pane.SecondaryID {
				mgr.ClosePane(pane.PrimaryID)
			} else {
				mgr.ClosePane(pane.SecondaryID)
			}
			a.MainWindow().DisposePane(pane.SecondaryID)
		}
		if mgr.Primary != nil {
			mgr.Primary.SessionID = a.CurrentID
			mgr.ActiveID = mgr.Primary.ID
		}
		a.RestoreSplitDraftsAfterTransition(snap)
	}
	if a.SplitStage != nil {
		a.SplitStage.Reset()
	}
	a.ChatSplit.Share = pane.SplitDefaultShare
	a.ChatSplit.LastStageW = 0
}

// HandleSplitSessionRemovalQuiet 在会话被删除或归档时静默同步双会话分屏状态并保护剩余会话草稿，
// 不主动推送 StageNav，供归档/删除复合事务与会话重置合并为单次原子提交。
func (a *App) HandleSplitSessionRemovalQuiet(removedID string, archived bool) (changed bool, collapsed bool) {
	if a == nil || !a.IsSplitStageActive() || removedID == "" {
		return false, false
	}
	curID := a.CurrentID
	if curID != removedID {
		if active := a.Composer.Panes.Active(); active != nil && active.SessionID == removedID {
			curID = removedID
		}
	}
	res := a.SplitStage.OnSessionRemoved(curID, removedID, archived, false)
	switch res.Action {
	case pane.SplitActionCollapse:
		discardSessionID := removedID
		if archived {
			discardSessionID = ""
		}
		snap := a.CaptureSplitDraftSnapshot(discardSessionID)
		a.ChatSplit.Share = a.SplitStage.Share()
		a.ChatSplit.LastStageW = 0
		a.SyncSplitPanesFromController(a.CurrentID)
		a.RestoreSplitDraftsAfterTransition(snap)
		return true, true
	case pane.SplitActionClearFocused:
		if mgr := a.EnsurePanes(); mgr != nil {
			if active := mgr.Active(); active != nil {
				if active.SessionID == "" {
					return false, false
				}
				active.SessionID = ""
			}
		}
		return true, false
	default:
		return false, false
	}
}

// HandleSplitSessionRemoval 在会话被删除或归档时同步双会话分屏状态并保护剩余会话草稿，返回是否发生变化与是否收起分屏。
func (a *App) HandleSplitSessionRemoval(removedID string, archived bool) (changed bool, collapsed bool) {
	changed, collapsed = a.HandleSplitSessionRemovalQuiet(removedID, archived)
	if changed {
		a.SyncStageNav()
	}
	return changed, collapsed
}

// SyncSplitOnPaneFocusChangedQuiet 在宿主切焦或打开另一屏会话时静默同步分屏控制器与窗格草稿，
// 不主动推送 StageNav，供 focusPane 阶段 1 在单次原子提交前消除 CurrentID == OtherSessionID 半提交态。
func (a *App) SyncSplitOnPaneFocusChangedQuiet(sessionID string) (changed bool, collapsed bool) {
	if a == nil || !a.IsSplitStageActive() || sessionID == "" {
		return false, false
	}
	st := a.SplitStage.State()
	if sessionID != st.OtherSessionID {
		a.SyncSplitPanesFromController(a.CurrentID)
		return true, false
	}
	// 宿主（如 openSession / FocusPane）切到了另一屏会话：从另一窗格读取原焦点会话并原子同步控制器，幂等防重复对调。
	snap := a.CaptureSplitDraftSnapshot("")
	prevFocused := a.otherSplitPaneSession(sessionID)
	res := a.SplitStage.SelectSession(prevFocused, sessionID)
	collapsed = res.Action == pane.SplitActionCollapse
	if collapsed {
		a.ChatSplit.Share = a.SplitStage.Share()
		a.ChatSplit.LastStageW = 0
	}
	a.SyncSplitPanesFromController(a.CurrentID)
	a.RestoreSplitDraftsAfterTransition(snap)
	return true, collapsed
}

// SyncSplitOnPaneFocusChanged 在宿主外部切焦或打开另一屏会话时原子同步分屏控制器与窗格草稿。
func (a *App) SyncSplitOnPaneFocusChanged(sessionID string) (changed bool, collapsed bool) {
	changed, collapsed = a.SyncSplitOnPaneFocusChangedQuiet(sessionID)
	if changed {
		a.SyncStageNav()
	}
	return changed, collapsed
}

// SyncSplitOnSessionOpened 在宿主打开新会话或从空白页切离收起分屏后同步 SplitStage 与窗格绑定。
func (a *App) SyncSplitOnSessionOpened(sessionID string) (changed bool, collapsed bool) {
	if a == nil || !a.IsSplitStageActive() {
		return false, false
	}
	if !a.Composer.Panes.IsSplit() {
		a.SplitStage.Reset()
		a.ChatSplit.Share = pane.SplitDefaultShare
		a.ChatSplit.LastStageW = 0
		a.SyncStageNav()
		return true, true
	}
	return a.SyncSplitOnPaneFocusChanged(sessionID)
}

func (a *App) otherSplitPaneSession(focusedID string) string {
	if a == nil {
		return ""
	}
	if a.Composer.Panes.Primary != nil && a.Composer.Panes.Primary.SessionID != focusedID {
		return a.Composer.Panes.Primary.SessionID
	}
	if a.Composer.Panes.Secondary != nil && a.Composer.Panes.Secondary.SessionID != focusedID {
		return a.Composer.Panes.Secondary.SessionID
	}
	return ""
}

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
	if e == nil {
		return
	}
	bumpRevSignal(&e.gitRev)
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
	if a.Workspace.branchSwitchingSig == nil {
		a.Workspace.branchSwitchingSig = ui.NewSignal(a.Workspace.BranchSwitching)
	}
	return a.Workspace.branchSwitchingSig.Get()
}

// SetBranchSwitching 在主线程更新 Git 分支切换忙碌态并同步细粒度信号。
func (a *App) SetBranchSwitching(switching bool) {
	if a == nil {
		return
	}
	a.Workspace.BranchSwitching = switching
	if a.Workspace.branchSwitchingSig != nil && a.Workspace.branchSwitchingSig.Peek() != switching {
		a.Workspace.branchSwitchingSig.Set(switching)
	}
}

// EnvPrefs 响应式读取环境卡片偏好快照（基于 EnvPrefsSig + slices.Equal 抑制无效重绘）。
func (a *App) EnvPrefs() envview.Prefs {
	if a == nil {
		return envview.Prefs{}
	}
	return a.AgentRuntime.envPrefs.Get(a.Prefs.EnvironmentCardPrefs())
}

// SyncEnvPrefs 仅在 EnvPrefsSig 已被订阅初始化时将当前 Prefs.EnvironmentCard 同步推送至信号。
func (a *App) SyncEnvPrefs() {
	if a == nil {
		return
	}
	snap := a.Prefs.Snapshot()
	a.AgentRuntime.envPrefs.Sync(snap.EnvironmentCardPrefs())
}

// SetEnvironmentCardPrefs 归一化并写入 Prefs.EnvironmentCard，同时推送 EnvPrefsSig。
func (a *App) SetEnvironmentCardPrefs(next envview.Prefs) {
	if a == nil {
		return
	}
	norm := envview.ClonePrefs(next)
	a.Prefs.SetEnvironmentCard(&norm)
	a.AgentRuntime.envPrefs.Set(norm)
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
	if a == nil {
		return
	}
	bumpRevSignal(&a.AgentRuntime.bgJobsAndWakeupsRev)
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
	if a == nil {
		return
	}
	bumpRevSignal(&a.AgentRuntime.scriptsRev)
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
	if a == nil {
		return
	}
	bumpRevSignal(&a.AgentRuntime.runningScriptsRev)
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
	if a == nil {
		return
	}
	bumpRevSignal(&a.AgentRuntime.repoScriptsRev)
}
