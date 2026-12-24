// memory_revocation.go 实现务实严密的长期记忆撤销三态：
// 1) PauseMemory（暂停记忆：保留数据、递增策略版本、立即停止 S3 注入与 memory:// 读取）；
// 2) DeleteMemory（删除记忆：标记撤销、同步投影、递增 RevocationGen、回调屏蔽历史 memory:// 与二次读取 tool_result 并置外部 CLI PendingReset，严禁传染式清空压缩摘要）；
// 3) DeleteHistoryAndLinkedData（按用户显式选定范围清理聊天历史、压缩摘要与衍生快照）。
package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// PolicyChangeEvent 描述暂停或恢复记忆时向宿主会话广播的策略版本变更事件。
type PolicyChangeEvent struct {
	PolicyVersion    uint64
	Scope            Scope
	CanonicalProject string
	RoleKey          string
	Paused           bool
}

// RevocationEvent 描述删除记忆条目后向宿主会话广播的撤销与定向遮蔽事件。
type RevocationEvent struct {
	RevocationGen    uint64
	PolicyVersion    uint64
	Scope            Scope
	CanonicalProject string
	RoleKey          string
	EntryIDs         []string
	// ResourceURIs 列出被撤销条目对应的 memory://<scope>/<id> 与作用域根地址，供宿主精准遮蔽历史 tool_result。
	ResourceURIs []string
}

// HistoryDeleteRequest 描述用户显式选择的「删除历史与关联数据」清理范围。
type HistoryDeleteRequest struct {
	Confirmed        bool
	SessionIDs       []string
	CanonicalProject string
	ClearMessages    bool
	ClearCompactions bool
	ClearSnapshots   bool
	ClearMemory      bool
}

// PauseMemoryRequest 描述「暂停/恢复记忆」操作参数（留存磁盘数据，不删除条目）。
type PauseMemoryRequest struct {
	Scope      Scope // 空串表示全局暂停/恢复
	ProjectCWD string
	RoleKey    string
	EntryIDs   []string // 可选：仅暂停/恢复指定条目
	Paused     bool
}

// DeleteMemoryRequest 描述「删除记忆」操作参数（需 Confirmed=true）。
type DeleteMemoryRequest struct {
	Scope      Scope
	ProjectCWD string
	RoleKey    string
	EntryIDs   []string // 为空表示撤销该作用域全部生效条目
	Confirmed  bool
}

// RevocationResult 返回暂停或删除记忆后的新世代号与受影响条目 ID。
type RevocationResult struct {
	RevocationGen uint64
	PolicyVersion uint64
	AffectedIDs   []string
	ResourceURIs  []string
}

// RevocationHooks 解耦 memory.Store 与 session.Store，由壳层注入会话级 Epoch 推进、历史定向遮蔽、
// 外部 CLI PendingReset 标记及显式历史清理实现（严禁反向引入 core/session 依赖）。
type RevocationHooks struct {
	OnPolicyChanged  func(ctx context.Context, ev PolicyChangeEvent) error
	OnEntriesRevoked func(ctx context.Context, ev RevocationEvent) error
	OnDeleteHistory  func(ctx context.Context, req HistoryDeleteRequest) error
}

// SetRevocationHooks 注入宿主会话撤销与历史清理联动回调。
func (s *Store) SetRevocationHooks(hooks RevocationHooks) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.revHooks = hooks
	s.mu.Unlock()
}

// RevocationGen 返回当前存储的全局记忆撤销世代号。
func (s *Store) RevocationGen() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return 0
	}
	return st.RevocationGen
}

// PolicyVersion 返回当前存储的记忆策略版本号（暂停/恢复/删除均单调递增）。
func (s *Store) PolicyVersion() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return 0
	}
	return st.PolicyVersion
}

// IsPaused 报告指定作用域（或全局）记忆当前是否处于暂停态。
func (s *Store) IsPaused(scope Scope) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isScopePausedLocked(scope)
}

// PauseMemory 执行三态之一「暂停/恢复记忆」：完整保留磁盘数据，仅切换状态与递增 PolicyVersion，
// 暂停后下一拍立即停止 S3 注入与 memory:// 读取，并通知受影响会话推进策略版本。
func (s *Store) PauseMemory(ctx context.Context, req PauseMemoryRequest) (RevocationResult, error) {
	s.mu.Lock()
	st, err := s.loadStateLocked()
	if err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}

	var affected []string
	var canonical string
	if len(req.EntryIDs) > 0 {
		targetStatus := StatusPaused
		if !req.Paused {
			targetStatus = StatusActive
		}
		affected, canonical, err = s.updateEntriesStatusLocked(req.Scope, req.ProjectCWD, req.RoleKey, req.EntryIDs, targetStatus)
		if err != nil {
			s.mu.Unlock()
			return RevocationResult{}, err
		}
	} else if req.Scope != "" {
		if st.PausedScopes == nil {
			st.PausedScopes = make(map[Scope]bool)
		}
		if req.Paused {
			st.PausedScopes[req.Scope] = true
		} else {
			delete(st.PausedScopes, req.Scope)
		}
		if req.Scope == ScopeProject && strings.TrimSpace(req.ProjectCWD) != "" {
			canonical = ResolveCanonicalProject(req.ProjectCWD)
		}
	} else {
		st.Paused = req.Paused
	}

	st.PolicyVersion++
	if err := s.saveStateLocked(st); err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	clear(s.frozen)
	hooks := s.revHooks
	res := RevocationResult{
		RevocationGen: st.RevocationGen,
		PolicyVersion: st.PolicyVersion,
		AffectedIDs:   affected,
	}
	s.mu.Unlock()

	if hooks.OnPolicyChanged != nil {
		if hErr := hooks.OnPolicyChanged(ctx, PolicyChangeEvent{
			PolicyVersion:    res.PolicyVersion,
			Scope:            req.Scope,
			CanonicalProject: canonical,
			RoleKey:          strings.TrimSpace(req.RoleKey),
			Paused:           req.Paused,
		}); hErr != nil {
			return res, hErr
		}
	}
	return res, nil
}

// DeleteMemory 执行三态之二「删除记忆」：需 Confirmed=true，标记目标条目为 StatusRevoked、同步清理可读 Markdown 投影、
// 递增 RevocationGen 与 PolicyVersion，并通知宿主精准遮蔽历史 memory://<id>（含 recall/artifact:// 二次读取）
// 与置外部 CLI PendingReset，绝不传染式清空既有压缩摘要。
func (s *Store) DeleteMemory(ctx context.Context, req DeleteMemoryRequest) (RevocationResult, error) {
	if !req.Confirmed {
		return RevocationResult{}, ErrConfirmationRequired
	}
	if req.Scope == "" {
		return RevocationResult{}, fmt.Errorf("%w: scope is required", ErrEntryNotFound)
	}

	s.mu.Lock()
	st, err := s.loadStateLocked()
	if err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	affected, canonical, err := s.updateEntriesStatusLocked(req.Scope, req.ProjectCWD, req.RoleKey, req.EntryIDs, StatusRevoked)
	if err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	st.RevocationGen++
	st.PolicyVersion++
	if err := s.saveStateLocked(st); err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	if canonical != "" {
		s.bumpProjectEpochLocked(canonical)
		s.invalidateProjectFrozenLocked(canonical)
	} else {
		clear(s.frozen)
	}
	uris := buildRevokedResourceURIs(req.Scope, affected)
	hooks := s.revHooks
	res := RevocationResult{
		RevocationGen: st.RevocationGen,
		PolicyVersion: st.PolicyVersion,
		AffectedIDs:   affected,
		ResourceURIs:  uris,
	}
	s.mu.Unlock()

	if hooks.OnEntriesRevoked != nil {
		if hErr := hooks.OnEntriesRevoked(ctx, RevocationEvent{
			RevocationGen:    res.RevocationGen,
			PolicyVersion:    res.PolicyVersion,
			Scope:            req.Scope,
			CanonicalProject: canonical,
			RoleKey:          strings.TrimSpace(req.RoleKey),
			EntryIDs:         slices.Clone(affected),
			ResourceURIs:     slices.Clone(uris),
		}); hErr != nil {
			return res, hErr
		}
	}
	return res, nil
}

// DeleteHistoryAndLinkedData 执行三态之三「删除历史与关联数据」：需 Confirmed=true，
// 按用户显式选定范围可选清空关联记忆，并调用宿主回调清理聊天历史、压缩摘要与衍生快照。
func (s *Store) DeleteHistoryAndLinkedData(ctx context.Context, req HistoryDeleteRequest) error {
	if !req.Confirmed {
		return ErrConfirmationRequired
	}
	if req.ClearMemory {
		if strings.TrimSpace(req.CanonicalProject) != "" {
			if _, err := s.DeleteMemory(ctx, DeleteMemoryRequest{
				Scope:      ScopeProject,
				ProjectCWD: req.CanonicalProject,
				Confirmed:  true,
			}); err != nil {
				return err
			}
		} else {
			if _, err := s.DeleteMemory(ctx, DeleteMemoryRequest{
				Scope:     ScopeUser,
				Confirmed: true,
			}); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	hooks := s.revHooks
	s.mu.Unlock()
	if hooks.OnDeleteHistory != nil {
		return hooks.OnDeleteHistory(ctx, req)
	}
	return nil
}

func (s *Store) updateEntriesStatusLocked(
	scope Scope,
	projectCWD string,
	roleKey string,
	entryIDs []string,
	targetStatus EntryStatus,
) ([]string, string, error) {
	want := make(map[string]struct{}, len(entryIDs))
	for _, raw := range entryIDs {
		if id := strings.TrimSpace(raw); id != "" {
			want[id] = struct{}{}
		}
	}
	matchAll := len(want) == 0
	now := s.clock().UnixMilli()

	apply := func(entries []Entry) ([]string, bool) {
		var ids []string
		changed := false
		for i := range entries {
			if entries[i].Status == StatusRevoked && targetStatus != StatusRevoked {
				continue
			}
			if !matchAll {
				if _, ok := want[entries[i].ID]; !ok {
					continue
				}
			}
			if entries[i].Status != targetStatus {
				entries[i].Status = targetStatus
				entries[i].Revision++
				entries[i].UpdatedAt = now
				changed = true
			}
			ids = append(ids, entries[i].ID)
		}
		return ids, changed
	}

	switch scope {
	case ScopeUser:
		doc, err := s.loadAndSyncUserEntriesLocked()
		if err != nil {
			return nil, "", err
		}
		ids, changed := apply(doc.Entries)
		if !matchAll && len(ids) == 0 {
			return nil, "", fmt.Errorf("%w: user entries %v", ErrEntryNotFound, entryIDs)
		}
		if changed {
			if err := s.persistUserEntriesDocLocked(doc); err != nil {
				return nil, "", err
			}
		}
		return ids, "", nil
	case ScopeProject:
		canonical, dir, err := s.ProjectDir(projectCWD)
		if err != nil {
			return nil, "", err
		}
		doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
		if err != nil {
			return nil, "", err
		}
		ids, changed := apply(doc.Entries)
		if !matchAll && len(ids) == 0 {
			return nil, canonical, fmt.Errorf("%w: project entries %v", ErrEntryNotFound, entryIDs)
		}
		if changed {
			if err := s.persistProjectEntriesDocLocked(canonical, dir, doc); err != nil {
				return nil, canonical, err
			}
		}
		return ids, canonical, nil
	case ScopeRole:
		rk := strings.TrimSpace(roleKey)
		if rk == "" {
			return nil, "", fmt.Errorf("%w: role key is required", ErrProjectRequired)
		}
		doc, err := s.readRoleEntriesLocked(rk)
		if err != nil {
			return nil, "", err
		}
		ids, changed := apply(doc.Entries)
		if !matchAll && len(ids) == 0 {
			return nil, "", fmt.Errorf("%w: role entries %v", ErrEntryNotFound, entryIDs)
		}
		if changed {
			if err := s.writeRoleEntriesLocked(doc); err != nil {
				return nil, "", err
			}
		}
		return ids, "", nil
	default:
		return nil, "", fmt.Errorf("memory: unsupported scope %q", scope)
	}
}

func buildRevokedResourceURIs(scope Scope, entryIDs []string) []string {
	uris := make([]string, 0, len(entryIDs)+1)
	if scope != "" {
		uris = append(uris, fmt.Sprintf("memory://%s", scope))
	}
	for _, id := range entryIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			uris = append(uris, fmt.Sprintf("memory://%s/%s", scope, trimmed))
		}
	}
	return uris
}
