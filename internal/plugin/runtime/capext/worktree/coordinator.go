// coordinator.go 定义 WorktreeOps 纯领域契约与基于 *wt.Coordinator 的默认适配器、记录查询及启动维护原语。
package worktree

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
)

// WorktreeOps 抽象宿主侧受管工作树能力（workspace.worktree）的全部 9 个领域操作。
type WorktreeOps interface {
	Status(ctx context.Context, req pluginapi.WorktreeStatusRequest) (pluginapi.WorktreeStatusResponse, error)
	List(ctx context.Context, req pluginapi.WorktreeListRequest) (pluginapi.WorktreeListResponse, error)
	GetConfig(ctx context.Context) (pluginapi.WorktreeConfigResponse, error)
	SaveConfig(ctx context.Context, req pluginapi.WorktreeSaveConfigRequest) (pluginapi.WorktreeConfigResponse, error)
	SetProjectPick(ctx context.Context, req pluginapi.WorktreeSetProjectPickRequest) (pluginapi.WorktreeSetProjectPickResponse, error)
	Sync(ctx context.Context, req pluginapi.WorktreeSyncRequest) (pluginapi.WorktreeSyncResponse, error)
	Merge(ctx context.Context, req pluginapi.WorktreeMergeRequest) (pluginapi.WorktreeMergeResponse, error)
	Remove(ctx context.Context, req pluginapi.WorktreeRemoveRequest) (pluginapi.WorktreeRemoveResponse, error)
	Clean(ctx context.Context, req pluginapi.WorktreeCleanRequest) (pluginapi.WorktreeCleanResponse, error)
}

// CoordinatorWorktreeHooks 配置基于 *wt.Coordinator 的默认 WorktreeOps 适配器所需的运行态回调。
type CoordinatorWorktreeHooks struct {
	Store             *session.Store
	IsSessionRunning  func(ctx context.Context, sessionID string) bool
	IsSessionArchived func(ctx context.Context, sessionID string) bool
	ActiveSessionIDs  func(ctx context.Context) map[string]bool
	ProjectNames      func(ctx context.Context) map[string]string
	OnChanged         func(ctx context.Context, sessionID string)
}

type coordinatorWorktreeOps struct {
	coord *wt.Coordinator
	hooks CoordinatorWorktreeHooks
}

// NewCoordinatorWorktreeOps 基于宿主 *wt.Coordinator 与可选运行态回调构造默认 WorktreeOps 实现。
func NewCoordinatorWorktreeOps(coord *wt.Coordinator, hooks CoordinatorWorktreeHooks) WorktreeOps {
	if coord == nil {
		return nil
	}
	return &coordinatorWorktreeOps{coord: coord, hooks: hooks}
}

func (o *coordinatorWorktreeOps) Status(ctx context.Context, req pluginapi.WorktreeStatusRequest) (pluginapi.WorktreeStatusResponse, error) {
	resp := pluginapi.WorktreeStatusResponse{SessionID: req.SessionID, ProjectID: req.ProjectID}
	if req.ProjectID != "" {
		resp.ProjectPicked = o.coord.PickForProject(req.ProjectID)
	}
	if req.SessionID == "" {
		return resp, nil
	}
	resp.Running = o.isSessionRunning(ctx, req.SessionID)
	resp.Archived = o.isSessionArchived(ctx, req.SessionID)
	var (
		snap wt.WorktreeRiskSnapshot
		ok   bool
		err  error
	)
	if req.Refresh {
		if snap, ok, err = o.coord.ProbeAndCache(ctx, req.SessionID); err != nil {
			return pluginapi.WorktreeStatusResponse{}, err
		}
		// 建树失败记录没有活跃工作树，ProbeAndCache 会写入快照但返回 ok=false，补读快照保留错误详情。
		if !ok {
			snap, ok = o.coord.SnapshotOf(req.SessionID)
		}
	} else if snap, ok = o.coord.SnapshotOf(req.SessionID); !ok {
		if rec, exists := LookupWorktreeRecord(o.coord, req.SessionID); exists {
			o.coord.SetRecordSnapshot(req.SessionID, rec, nil)
			snap, ok = o.coord.SnapshotOf(req.SessionID)
		}
	}
	if !ok {
		return resp, nil
	}
	rec, st := snap.Record, snap.Probe
	if resp.ProjectID == "" && rec.Project != "" {
		resp.ProjectID, resp.ProjectPicked = rec.Project, o.coord.PickForProject(rec.Project)
	}
	return pluginapi.WorktreeStatusResponse{
		SessionID:         req.SessionID,
		ProjectID:         resp.ProjectID,
		ProjectPicked:     resp.ProjectPicked,
		HasActiveWorktree: rec.HasActiveWorktree(),
		Branch:            rec.Branch,
		Base:              rec.Base,
		Root:              rec.Root,
		CWD:               rec.CWD,
		RepoRoot:          rec.RepoRoot,
		SubDir:            rec.SubDir,
		Detached:          snap.Detached,
		Error:             rec.Error,
		Exists:            st.Exists,
		Dirty:             snap.Dirty,
		Uncommitted:       append([]string(nil), snap.Uncommitted...),
		UnmergedCount:     snap.UnmergedCount,
		BehindCount:       snap.BehindCount,
		Conflicted:        snap.Conflicted,
		ConflictFiles:     append([]string(nil), st.ConflictFiles...),
		CurrentBranch:     st.CurrentBranch,
		BranchExists:      st.BranchExists,
		BaseExists:        st.BaseExists,
		Running:           resp.Running,
		Archived:          resp.Archived,
		CreatedAt:         rec.CreatedAt,
		UpdatedAt:         rec.UpdatedAt,
	}, nil
}

func (o *coordinatorWorktreeOps) List(ctx context.Context, req pluginapi.WorktreeListRequest) (pluginapi.WorktreeListResponse, error) {
	cfg, err := o.coord.Config()
	if err != nil {
		return pluginapi.WorktreeListResponse{}, err
	}
	list := o.coord.CachedManaged()
	if req.Refresh || list == nil {
		list, err = o.coord.RefreshManaged(ctx, o.activeSessionIDs(ctx))
		if err != nil {
			return pluginapi.WorktreeListResponse{}, err
		}
	}
	var projNames map[string]string
	if o.hooks.ProjectNames != nil && len(list) > 0 {
		projNames = o.hooks.ProjectNames(ctx)
	}
	items := make([]pluginapi.WorktreeManagedItem, 0, len(list))
	for _, it := range list {
		rec, st := it.Record, it.Probe
		items = append(items, pluginapi.WorktreeManagedItem{
			SessionID:         it.SessionID,
			ProjectID:         rec.Project,
			ProjectName:       strings.TrimSpace(projNames[rec.Project]),
			HasActiveWorktree: rec.HasActiveWorktree(),
			Branch:            rec.Branch,
			Base:              rec.Base,
			Root:              rec.Root,
			CWD:               rec.CWD,
			RepoRoot:          rec.RepoRoot,
			SubDir:            rec.SubDir,
			Detached:          rec.Detached,
			Error:             rec.Error,
			Exists:            st.Exists,
			Dirty:             st.Dirty,
			Uncommitted:       append([]string(nil), st.Uncommitted...),
			UnmergedCount:     st.UnmergedCount,
			BehindCount:       st.BehindCount,
			Conflicted:        st.Conflicted,
			ConflictFiles:     append([]string(nil), st.ConflictFiles...),
			CurrentBranch:     st.CurrentBranch,
			BranchExists:      st.BranchExists,
			BaseExists:        st.BaseExists,
			CreatedAt:         rec.CreatedAt,
			UpdatedAt:         rec.UpdatedAt,
			Active:            it.Active,
		})
	}
	return pluginapi.WorktreeListResponse{
		Items:           items,
		Config:          pluginapi.WorktreeConfig(cfg),
		ResolvedRootDir: o.coord.ResolvedRootDir(cfg),
	}, nil
}

func (o *coordinatorWorktreeOps) GetConfig(_ context.Context) (pluginapi.WorktreeConfigResponse, error) {
	cfg, err := o.coord.Config()
	if err != nil {
		return pluginapi.WorktreeConfigResponse{}, err
	}
	return pluginapi.WorktreeConfigResponse{
		Config:          pluginapi.WorktreeConfig(cfg),
		ResolvedRootDir: o.coord.ResolvedRootDir(cfg),
	}, nil
}

func (o *coordinatorWorktreeOps) SaveConfig(ctx context.Context, req pluginapi.WorktreeSaveConfigRequest) (pluginapi.WorktreeConfigResponse, error) {
	norm := wt.Config(req.Config).Normalize()
	if err := o.coord.SaveConfig(norm); err != nil {
		return pluginapi.WorktreeConfigResponse{}, err
	}
	o.notifyChanged(ctx, "")
	return pluginapi.WorktreeConfigResponse{
		Config:          pluginapi.WorktreeConfig(norm),
		ResolvedRootDir: o.coord.ResolvedRootDir(norm),
	}, nil
}

func (o *coordinatorWorktreeOps) SetProjectPick(ctx context.Context, req pluginapi.WorktreeSetProjectPickRequest) (pluginapi.WorktreeSetProjectPickResponse, error) {
	o.coord.SetPickForProject(req.ProjectID, req.Enabled)
	o.notifyChanged(ctx, "")
	return pluginapi.WorktreeSetProjectPickResponse{
		ProjectID: req.ProjectID,
		Enabled:   o.coord.PickForProject(req.ProjectID),
	}, nil
}

func (o *coordinatorWorktreeOps) Sync(ctx context.Context, req pluginapi.WorktreeSyncRequest) (pluginapi.WorktreeSyncResponse, error) {
	running := o.isSessionRunning(ctx, req.SessionID)
	if req.Abort {
		if running {
			return pluginapi.WorktreeSyncResponse{}, wt.ErrSessionRunning
		}
		base := ""
		if snap, ok := o.coord.SnapshotOf(req.SessionID); ok {
			base = snap.Record.Base
		}
		if err := o.coord.AbortSync(ctx, req.SessionID); err != nil {
			return pluginapi.WorktreeSyncResponse{}, err
		}
		o.notifyChanged(ctx, req.SessionID)
		return pluginapi.WorktreeSyncResponse{Aborted: true, BaseBranch: base}, nil
	}
	res, err := o.coord.SyncFromBase(ctx, req.SessionID, running)
	o.notifyChanged(ctx, req.SessionID)
	if err != nil {
		if errors.Is(err, wt.ErrWorktreeDirty) {
			return pluginapi.WorktreeSyncResponse{
				UncommittedCount: max(res.UncommittedCount, 1),
				BaseBranch:       res.BaseBranch,
			}, nil
		}
		return pluginapi.WorktreeSyncResponse{}, err
	}
	return pluginapi.WorktreeSyncResponse{
		AlreadyUpToDate:  res.AlreadyUpToDate,
		Commits:          res.Commits,
		UncommittedCount: res.UncommittedCount,
		Conflicted:       res.Conflicted,
		ConflictFiles:    append([]string(nil), res.ConflictFiles...),
		BaseBranch:       res.BaseBranch,
	}, nil
}

func (o *coordinatorWorktreeOps) Merge(ctx context.Context, req pluginapi.WorktreeMergeRequest) (pluginapi.WorktreeMergeResponse, error) {
	res, err := o.coord.MergeToBase(ctx, req.SessionID, o.isSessionRunning(ctx, req.SessionID))
	o.notifyChanged(ctx, req.SessionID)
	if err != nil {
		switch {
		case errors.Is(err, wt.ErrWorktreeDirty):
			return pluginapi.WorktreeMergeResponse{}, fmt.Errorf("%w (%d uncommitted files)", err, max(res.UncommittedCount, 1))
		case errors.Is(err, wt.ErrMergeConflict) && len(res.ConflictFiles) > 0:
			return pluginapi.WorktreeMergeResponse{
				ConflictFiles: append([]string(nil), res.ConflictFiles...),
				BaseBranch:    res.BaseBranch,
				SourceBranch:  res.SourceBranch,
			}, nil
		case errors.Is(err, wt.ErrBaseCheckedOutElsewhere) && strings.TrimSpace(res.ElsewherePath) != "":
			return pluginapi.WorktreeMergeResponse{
				ElsewherePath: strings.TrimSpace(res.ElsewherePath),
				BaseBranch:    res.BaseBranch,
				SourceBranch:  res.SourceBranch,
			}, nil
		}
		return pluginapi.WorktreeMergeResponse{}, err
	}
	return pluginapi.WorktreeMergeResponse{
		AlreadyUpToDate:  res.AlreadyUpToDate,
		Commits:          res.Commits,
		UncommittedCount: res.UncommittedCount,
		ConflictFiles:    append([]string(nil), res.ConflictFiles...),
		ElsewherePath:    res.ElsewherePath,
		MergedCommit:     res.MergedCommit,
		Method:           res.Method,
		BaseBranch:       res.BaseBranch,
		SourceBranch:     res.SourceBranch,
	}, nil
}

func (o *coordinatorWorktreeOps) Remove(ctx context.Context, req pluginapi.WorktreeRemoveRequest) (pluginapi.WorktreeRemoveResponse, error) {
	rec, _ := LookupWorktreeRecord(o.coord, req.SessionID)
	if !req.ClearErrorOnly && o.isSessionRunning(ctx, req.SessionID) {
		return pluginapi.WorktreeRemoveResponse{}, wt.ErrSessionRunning
	}
	var err error
	switch {
	case req.ClearErrorOnly:
		err = o.coord.ClearError(req.SessionID)
	case req.Force:
		err = o.coord.RemoveOnDelete(ctx, req.SessionID)
	default:
		err = o.coord.RemoveSafe(ctx, req.SessionID)
	}
	if err != nil {
		return pluginapi.WorktreeRemoveResponse{}, err
	}
	o.notifyChanged(ctx, req.SessionID)
	return pluginapi.WorktreeRemoveResponse{OK: true, SessionID: req.SessionID, Branch: rec.Branch}, nil
}

func (o *coordinatorWorktreeOps) Clean(ctx context.Context, req pluginapi.WorktreeCleanRequest) (pluginapi.WorktreeCleanResponse, error) {
	res, err := o.coord.AutoClean(ctx, o.activeSessionIDs(ctx), req.IgnoreAutoCleanFlag)
	if err != nil {
		return pluginapi.WorktreeCleanResponse{}, err
	}
	o.notifyChanged(ctx, "")
	return pluginapi.WorktreeCleanResponse{
		CleanedSessionIDs: append([]string(nil), res.CleanedSessionIDs...),
		SkippedDirty:      res.SkippedDirty,
		SkippedActive:     res.SkippedActive,
	}, nil
}

// LookupWorktreeRecord 优先从协调器快照、其次从持久化工作树索引查询指定会话的工作树记录。
func LookupWorktreeRecord(coord *wt.Coordinator, sid string) (wt.SessionRecord, bool) {
	if coord == nil || sid == "" {
		return wt.SessionRecord{}, false
	}
	if snap, ok := coord.SnapshotOf(sid); ok {
		return snap.Record, true
	}
	if eng := coord.Engine(); eng != nil {
		rec, ok, err := eng.Store().GetSession(sid)
		return rec, err == nil && ok
	}
	return wt.SessionRecord{}, false
}

// CollectWorktreeSessionSets 从会话存储收集全部现存会话集合与未归档活跃会话集合。
func CollectWorktreeSessionSets(ctx context.Context, store *session.Store) (existing, active map[string]bool, err error) {
	existing, active = map[string]bool{}, map[string]bool{}
	if store == nil {
		return existing, active, nil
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

func (o *coordinatorWorktreeOps) isSessionRunning(ctx context.Context, sessionID string) bool {
	return o.hooks.IsSessionRunning != nil && o.hooks.IsSessionRunning(ctx, sessionID)
}

func (o *coordinatorWorktreeOps) isSessionArchived(ctx context.Context, sessionID string) bool {
	if o.hooks.Store != nil && sessionID != "" {
		if sum, err := o.hooks.Store.Get(ctx, sessionID); err == nil {
			return sum.Archived
		}
	}
	return sessionID != "" && o.hooks.IsSessionArchived != nil && o.hooks.IsSessionArchived(ctx, sessionID)
}

func (o *coordinatorWorktreeOps) activeSessionIDs(ctx context.Context) map[string]bool {
	if o.hooks.ActiveSessionIDs != nil {
		return o.hooks.ActiveSessionIDs(ctx)
	}
	if _, active, err := CollectWorktreeSessionSets(ctx, o.hooks.Store); err == nil {
		return active
	}
	return map[string]bool{}
}

func (o *coordinatorWorktreeOps) notifyChanged(ctx context.Context, sessionID string) {
	if o.hooks.OnChanged != nil {
		o.hooks.OnChanged(ctx, sessionID)
	}
}
