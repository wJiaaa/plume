// memory_revocation.go 实现务实严密的长期记忆撤销三态：
// 1) PauseMemory（暂停记忆：保留数据、递增策略版本、立即停止 S3 注入与 memory:// 读取）；
// 2) DeleteMemory（删除记忆：先递增 RevocationGen，再标记撤销并同步投影，回调屏蔽历史 memory:// 与二次读取 tool_result 并置外部 CLI PendingReset，严禁传染式清空压缩摘要）；
// 3) DeleteHistoryAndLinkedData（按用户显式选定范围清理聊天历史、压缩摘要与衍生快照）。
package memory

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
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
	EntryIDs   []string    // 为空表示撤销该作用域全部条目
	Kinds      []EntryKind // 为空表示不限类型
	Confirmed  bool
	// RemoveProjectDir 在撤销项目全部记忆后，连同元数据删掉该项目的记忆目录；只能用于不限条目与类型的 ScopeProject。
	RemoveProjectDir bool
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
		change, planErr := s.planEntryStatusLocked(entrySelection{
			scope: req.Scope, projectCWD: req.ProjectCWD, roleKey: req.RoleKey, entryIDs: req.EntryIDs,
		}, targetStatus)
		if planErr == nil {
			planErr = change.commit()
		}
		if planErr != nil {
			s.mu.Unlock()
			return RevocationResult{}, planErr
		}
		affected, canonical = change.ids, change.canonical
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

// DeleteMemory 执行三态之二「删除记忆」：需 Confirmed=true，先递增 RevocationGen 与 PolicyVersion，再标记目标条目为 StatusRevoked、
// 同步清理可读 Markdown 投影，并通知宿主精准遮蔽历史 memory://<id>（含 recall/artifact:// 二次读取）
// 与置外部 CLI PendingReset，绝不传染式清空既有压缩摘要。任何一步失败都返回错误，重试是安全的。
func (s *Store) DeleteMemory(ctx context.Context, req DeleteMemoryRequest) (RevocationResult, error) {
	if !req.Confirmed {
		return RevocationResult{}, ErrConfirmationRequired
	}
	if req.Scope == "" {
		return RevocationResult{}, fmt.Errorf("%w: scope is required", ErrEntryNotFound)
	}
	if req.RemoveProjectDir && (req.Scope != ScopeProject || len(req.EntryIDs) > 0 || len(req.Kinds) > 0) {
		return RevocationResult{}, errors.New("memory: removing the project directory requires deleting all project entries")
	}

	s.mu.Lock()
	st, err := s.loadStateLocked()
	if err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	change, err := s.planEntryStatusLocked(entrySelection{
		scope: req.Scope, projectCWD: req.ProjectCWD, roleKey: req.RoleKey, entryIDs: req.EntryIDs, kinds: req.Kinds,
	}, StatusRevoked)
	if err != nil && req.RemoveProjectDir && change.dir != "" {
		// 因为条目文件坏掉时也要能整个删掉，所以读不出编号就不逐条撤销，历史改由 memory://project 根地址遮蔽。
		log.Printf("plume: memory entries unreadable, removing the whole project memory: %v", err)
		err = nil
	}
	if err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	// 先记撤销、后删内容：中途失败时宁可世代号多走一格，也不能内容没了却没有撤销记录。
	st.RevocationGen++
	st.PolicyVersion++
	if err := s.saveStateLocked(st); err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	if change.canonical != "" {
		s.bumpProjectEpochLocked(change.canonical)
		s.invalidateProjectFrozenLocked(change.canonical)
	} else {
		clear(s.frozen)
	}
	if err := change.commit(); err != nil {
		s.mu.Unlock()
		return RevocationResult{}, err
	}
	var dirErr error
	if req.RemoveProjectDir {
		dirErr = os.RemoveAll(change.dir)
	}
	uris := buildRevokedResourceURIs(req.Scope, change.ids)
	hooks := s.revHooks
	res := RevocationResult{
		RevocationGen: st.RevocationGen,
		PolicyVersion: st.PolicyVersion,
		AffectedIDs:   change.ids,
		ResourceURIs:  uris,
	}
	s.mu.Unlock()

	// 条目已经撤销，目录没删干净也要照常通知会话遮蔽历史，再把错误一起报上去。
	var hookErr error
	if hooks.OnEntriesRevoked != nil {
		hookErr = hooks.OnEntriesRevoked(ctx, RevocationEvent{
			RevocationGen:    res.RevocationGen,
			PolicyVersion:    res.PolicyVersion,
			Scope:            req.Scope,
			CanonicalProject: change.canonical,
			RoleKey:          strings.TrimSpace(req.RoleKey),
			EntryIDs:         slices.Clone(change.ids),
			ResourceURIs:     slices.Clone(uris),
		})
	}
	return res, errors.Join(dirErr, hookErr)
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

// entrySelection 圈定一次状态变更涉及的条目：entryIDs 与 kinds 为空时分别表示不限条目与不限类型。
type entrySelection struct {
	scope      Scope
	projectCWD string
	roleKey    string
	entryIDs   []string
	kinds      []EntryKind
}

// entryStatusChange 是一次已在内存算好、尚未落盘的状态变更，调用 commit 才写入磁盘。
type entryStatusChange struct {
	ids       []string
	canonical string
	dir       string
	commit    func() error
}

// mark 就地把选中的条目改成 target，返回命中的编号以及是否真的有变化；指定了编号却一条都没命中时报错。
func (sel entrySelection) mark(entries []Entry, target EntryStatus, now int64) (ids []string, changed bool, err error) {
	want := make(map[string]struct{}, len(sel.entryIDs))
	for _, raw := range sel.entryIDs {
		want[strings.TrimSpace(raw)] = struct{}{}
	}
	for i := range entries {
		e := &entries[i]
		if e.Status == StatusRevoked && target != StatusRevoked {
			continue
		}
		if len(sel.kinds) > 0 && !slices.Contains(sel.kinds, e.Kind) {
			continue
		}
		if _, ok := want[e.ID]; !ok && len(want) > 0 {
			continue
		}
		if e.Status != target {
			e.Status = target
			e.Revision++
			e.UpdatedAt = now
			changed = true
		}
		ids = append(ids, e.ID)
	}
	if len(want) > 0 && len(ids) == 0 {
		return nil, false, fmt.Errorf("%w: %s entries %v", ErrEntryNotFound, sel.scope, sel.entryIDs)
	}
	return ids, changed, nil
}

// planEntryStatusLocked 选中目标条目并算好新状态，但不写入新状态，让调用方能先把撤销世代落盘。
func (s *Store) planEntryStatusLocked(sel entrySelection, target EntryStatus) (entryStatusChange, error) {
	clearing := target == StatusRevoked && len(sel.entryIDs) == 0
	change := entryStatusChange{commit: func() error { return nil }}
	plan := func(entries []Entry, persist func() error) error {
		ids, changed, err := sel.mark(entries, target, s.clock().UnixMilli())
		if changed {
			change.commit = persist
		}
		change.ids = ids
		return err
	}

	switch sel.scope {
	case ScopeUser:
		doc, err := s.loadAndSyncUserEntriesLocked()
		if err != nil {
			return change, err
		}
		err = plan(doc.Entries, func() error { return s.persistUserEntriesDocLocked(&doc) })
		if clearing && len(sel.kinds) == 0 {
			change.commit = s.clearMarkdownBefore(s.UserMemoryFilePath(), &doc.markdown, change.commit)
		}
		return change, err
	case ScopeProject:
		canonical, dir, err := s.ProjectDir(sel.projectCWD)
		if err != nil {
			return change, err
		}
		change.canonical, change.dir = canonical, dir
		doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
		if err != nil {
			return change, err
		}
		err = plan(doc.Entries, func() error { return s.persistProjectEntriesDocLocked(canonical, dir, &doc) })
		if clearing && (len(sel.kinds) == 0 || slices.Contains(sel.kinds, KindLesson)) {
			change.commit = s.clearMarkdownBefore(filepath.Join(dir, learnedFileName), &doc.learned, change.commit)
		}
		return change, err
	case ScopeRole:
		rk := strings.TrimSpace(sel.roleKey)
		if rk == "" {
			return change, fmt.Errorf("%w: role key is required", ErrProjectRequired)
		}
		doc, err := s.readRoleEntriesLocked(rk)
		if err != nil {
			return change, err
		}
		err = plan(doc.Entries, func() error { return s.writeRoleEntriesLocked(doc) })
		return change, err
	default:
		return change, fmt.Errorf("memory: unsupported scope %q", sel.scope)
	}
}

// clearMarkdownBefore 让整类清空先把 Markdown 置空：用户自己写的标题也在清空范围内，不能像单条删除那样留下。
func (s *Store) clearMarkdownBefore(path string, raw *string, commit func() error) func() error {
	return func() error {
		if *raw != "" {
			if err := s.writeAtomic(path, nil, 0o600); err != nil {
				return err
			}
			*raw = ""
		}
		return commit()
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
