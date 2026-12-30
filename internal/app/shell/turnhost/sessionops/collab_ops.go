// collab_ops.go 承载 M2 多会话协作运行时接线辅助：同脉临时区计算、人类触发/插话来源记账与树级清理辅助。
package sessionops

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/core/workspace/scratch"
)

// SessionLinksFromSummaries 将存活会话摘要切片转换为 scratch.LineageDirs 所需的血缘连接列表。
func SessionLinksFromSummaries(sessions []session.Summary) []scratch.SessionLink {
	if len(sessions) == 0 {
		return nil
	}
	links := make([]scratch.SessionLink, 0, len(sessions))
	for _, s := range sessions {
		if strings.TrimSpace(s.ID) == "" {
			continue
		}
		links = append(links, scratch.SessionLink{
			ID:              s.ID,
			ParentSessionID: s.ParentSessionID,
			ParentID:        s.ParentID(),
			ForkedFrom:      s.ForkedFrom,
			SpawnedFrom:     s.SpawnOriginID(),
		})
	}
	return links
}

// ResolveLineageScratchDirs 结合当前存活会话集合与会话库计算 sessionID 同脉的全部临时区目录；
// 返回结果始终将 sessionID 自身临时区置于首位，保证写工具默认落点不变且断链后自动失效。
func ResolveLineageScratchDirs(mgr *scratch.Manager, store *session.Store, cached []session.Summary, sessionID string) []string {
	sid := strings.TrimSpace(sessionID)
	if mgr == nil || sid == "" {
		return nil
	}
	live := cached
	if store != nil {
		if listed, err := store.List(context.Background()); err == nil && len(listed) > 0 {
			live = listed
			found := false
			for _, s := range live {
				if s.ID == sid {
					found = true
					break
				}
			}
			if !found {
				for _, s := range cached {
					if s.ID == sid {
						live = append(live, s)
						break
					}
				}
			}
		}
	}
	dirs, err := scratch.LineageDirs(mgr, SessionLinksFromSummaries(live), sid)
	if err != nil {
		if own, ownErr := mgr.SessionDir(sid); ownErr == nil && own != "" {
			return []string{own}
		}
		return nil
	}
	return dirs
}

// PopulateLineageScratchDirs 将同脉临时区目录去重后写入 scope.ScratchDirs，并保持本会话临时区位于索引 0。
func PopulateLineageScratchDirs(mgr *scratch.Manager, store *session.Store, cached []session.Summary, scope *workspace.Scope, sessionID string, extraDirs ...string) {
	if scope == nil {
		return
	}
	lineage := ResolveLineageScratchDirs(mgr, store, cached, sessionID)
	seen := make(map[string]bool, len(lineage)+len(scope.ScratchDirs)+len(extraDirs))
	merged := make([]string, 0, len(lineage)+len(scope.ScratchDirs)+len(extraDirs))
	appendUnique := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		clean := filepath.Clean(raw)
		if clean == "" || clean == "." || seen[clean] {
			return
		}
		seen[clean] = true
		merged = append(merged, clean)
	}
	for _, d := range lineage {
		appendUnique(d)
	}
	for _, d := range scope.ScratchDirs {
		appendUnique(d)
	}
	for _, d := range extraDirs {
		appendUnique(d)
	}
	scope.ScratchDirs = merged
}

// IsHiddenSubsession 判断会话是否为不应在侧栏和主舞台单独打开的插件归属会话（真子会话或独立插件会话）。
func IsHiddenSubsession(s session.Summary) bool {
	return s.SessionKind() != session.SessionKindTop
}

// ResolveMainStageSessionID 将主舞台待打开的会话 ID 规整为顶层会话：隐藏子会话自动折回父会话，无有效父会话时返回 false 阻止劫持主舞台。
func ResolveMainStageSessionID(a *state.App, sessionID string) (string, bool) {
	if sessionID == "" || a == nil {
		return sessionID, true
	}
	s, ok := a.FindSession(sessionID)
	if !ok || !IsHiddenSubsession(s) {
		return sessionID, true
	}
	parent, ok := s.TopLevelAncestor(a.FindSession)
	if !ok {
		return "", false
	}
	return parent.ID, true
}

// ResolveDesktopNotifyTarget 解析系统桌面通知应归属的顶层会话：隐藏子会话折回未归档父会话，插件独立会话（Owner 非空）或无有效父会话时跳过。
func ResolveDesktopNotifyTarget(a *state.App, sessionID string) (session.Summary, bool) {
	if sessionID == "" || a == nil {
		return session.Summary{}, false
	}
	s, ok := a.FindSession(sessionID)
	if !ok {
		return session.Summary{ID: sessionID}, true
	}
	target := s
	if IsHiddenSubsession(s) {
		parent, found := s.TopLevelAncestor(a.FindSession)
		if !found {
			return session.Summary{}, false
		}
		target = parent
	}
	if target.Archived || strings.TrimSpace(target.Owner) != "" {
		return session.Summary{}, false
	}
	return target, true
}

func clearSessionSwitchOverlays(a *state.App, sessionID string) {
	mainWin := a.MainWindow()
	mainWin.CloseTransientPopovers()
	// 切会话时关闭绑定原会话的撤回确认弹窗，避免确认后将旧会话草稿覆写到新会话。
	if mainWin.Confirms.PeekRevert() != nil && mainWin.Confirms.PeekRevert().SessionID != sessionID {
		mainWin.Confirms.SetRevert(nil)
	}
	if rm := a.AgentRuntime.Workflow.RevertModal; rm != nil && rm.SessionID != sessionID && mainWin.OwnsSharedConfirm(rm.WindowID) {
		a.AgentRuntime.Workflow.RevertModal = nil
		a.AgentRuntime.Workflow.BumpRevertModal()
	}
	if uc := a.AgentRuntime.Workflow.UndoConfirm; uc != nil && uc.SessionID != sessionID && mainWin.OwnsSharedConfirm(uc.WindowID) {
		a.AgentRuntime.Workflow.UndoConfirm = nil
		a.AgentRuntime.Workflow.BumpUndoConfirm()
	}
}

// PrepareSessionSwitchQuiet 在复合切会话事务的阶段 1 静默退出扩展页与插件独立页、收起临时弹层并清理跨会话确认框；
// 严禁触发 OnRailPageChange、StageNav 或会话消息信号通知，避免半提交态闪旧舞台。
func PrepareSessionSwitchQuiet(a *state.App, sessionID string) {
	if a == nil {
		return
	}
	a.AgentRuntime.LeaveExtensions()
	a.LeavePluginRailPageQuiet()
	clearSessionSwitchOverlays(a, sessionID)
}

// PrepareSessionSwitch 在切换主舞台会话前退出扩展页/插件独立页、收起临时弹层、清理跨会话确认框并同步 StageNav。
func PrepareSessionSwitch(a *state.App, sessionID string) {
	if a == nil {
		return
	}
	a.AgentRuntime.LeaveExtensions()
	a.LeavePluginRailPage()
	clearSessionSwitchOverlays(a, sessionID)
	a.SyncStageNav()
	a.PluginsSignals().BumpUIMount()
}

// PrepareTurnWorkspace 统一协调本轮或恢复阶段的工作目录准备与会话库落盘：
// 1) 上下文已取消时直接返回原取消错误；
// 2) 若先前建树已落盘但写库失败，重试时先重读协调器复用既有工作树，绝不重复建树；
// 3) 只要文件系统已新建、恢复或回落出有效目录（即便随后初始化脚本失败），均使用脱离取消的上下文完成写库收尾；
// 4) 无目录变化时返回 nil 摘要；准备错误与持久化错误经 errors.Join 独立保留，互不掩盖。
func PrepareTurnWorkspace(
	ctx context.Context,
	coord *wt.Coordinator,
	store *session.Store,
	req wt.TurnWorkspaceRequest,
) (wt.TurnWorkspaceResult, *session.Summary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return wt.TurnWorkspaceResult{CWD: req.FallbackCWD}, nil, context.Canceled
		}
		return wt.TurnWorkspaceResult{CWD: req.FallbackCWD}, nil, err
	}
	if coord == nil {
		return wt.TurnWorkspaceResult{CWD: req.FallbackCWD}, nil, nil
	}

	sid := strings.TrimSpace(req.SessionID)
	if req.IsNewSession && sid != "" && hasExistingActiveWorktree(coord, sid) {
		// 因为先前建树已在协调器落盘但会话库写入失败，重试时消费项目勾选并切换为既有会话路径以复用同一工作树。
		if pid := strings.TrimSpace(req.ProjectID); pid != "" {
			if req.WorktreeSelected != nil {
				coord.SetPickForProject(pid, false)
			} else {
				_ = coord.ConsumePickForProject(pid)
			}
		}
		req.IsNewSession = false
	}

	res, prepErr := coord.PrepareTurnWorkspace(ctx, req)
	if prepErr != nil && (errors.Is(prepErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
		prepErr = context.Canceled
	}
	if prepErr == nil && strings.TrimSpace(res.CWD) == "" {
		res.CWD = req.FallbackCWD
	}

	var summary *session.Summary
	var persistErr error
	newCWD := strings.TrimSpace(res.CWD)
	fsChanged := res.Created || res.Restored || res.FellBack
	if newCWD != "" && store != nil && sid != "" && (fsChanged || (res.HasRecord && prepErr == nil)) {
		expected := session.Summary{ID: sid, ProjectID: strings.TrimSpace(req.ProjectID), CWD: strings.TrimSpace(req.FallbackCWD)}
		targetProj := cmp.Or(expected.ProjectID, strings.TrimSpace(res.Record.Project))
		updated, changed, pErr := store.SetWorktreeCWD(context.WithoutCancel(ctx), expected, targetProj, newCWD)
		persistErr = pErr
		if changed {
			summary = &updated
		}
	}

	if prepErr != nil && persistErr != nil {
		return res, summary, errors.Join(prepErr, persistErr)
	}
	if prepErr != nil {
		return res, summary, prepErr
	}
	if persistErr != nil {
		return res, summary, persistErr
	}
	return res, summary, nil
}

func hasExistingActiveWorktree(coord *wt.Coordinator, sessionID string) bool {
	if coord == nil || sessionID == "" {
		return false
	}
	if eng := coord.Engine(); eng != nil && eng.Store() != nil {
		if rec, ok, err := eng.Store().GetSession(sessionID); err == nil && ok && rec.HasActiveWorktree() {
			return true
		}
	}
	return coord.HasActiveWorktree(sessionID)
}

// CollectWorktreeSessionSets 从会话存储收集全部现存会话集合与未归档活跃会话集合。
func CollectWorktreeSessionSets(ctx context.Context, store *session.Store) (existing, active map[string]bool, err error) {
	existing, active = map[string]bool{}, map[string]bool{}
	if store == nil {
		return existing, active, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	list, err := store.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range list {
		if s.ID != "" {
			existing[s.ID] = true
			if !s.Archived {
				active[s.ID] = true
			}
		}
	}
	return existing, active, nil
}

// StartupMaintainWorktrees 执行启动期工作树孤儿裁剪（仅现存会话集非空时执行）与自动清理，返回是否发生变更。
func StartupMaintainWorktrees(ctx context.Context, coord *wt.Coordinator, store *session.Store) (bool, error) {
	if coord == nil || store == nil {
		return false, nil
	}
	existing, active, err := CollectWorktreeSessionSets(ctx, store)
	if err != nil {
		return false, err
	}
	pruned := 0
	var pruneErr error
	if len(existing) > 0 {
		pruned, pruneErr = coord.PruneOrphans(ctx, existing)
	}
	cleanRes, cleanErr := coord.AutoClean(ctx, active, false)
	return pruned > 0 || len(cleanRes.CleanedSessionIDs) > 0, errors.Join(pruneErr, cleanErr)
}

// AutoCleanArchivedWorktrees 基于会话库查询当前活跃会话集合后执行闲置干净工作树自动清理；
// 会话库缺失或查询失败时立即中止并返回错误，严禁用空活跃集误清仍在使用的工作树。
func AutoCleanArchivedWorktrees(ctx context.Context, coord *wt.Coordinator, store *session.Store) (wt.CleanResult, error) {
	if coord == nil {
		return wt.CleanResult{}, nil
	}
	if store == nil {
		return wt.CleanResult{}, errors.New("worktree auto-clean requires session store")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_, activeIDs, err := CollectWorktreeSessionSets(ctx, store)
	if err != nil {
		return wt.CleanResult{}, err
	}
	return coord.AutoClean(ctx, activeIDs, false)
}
