// memory_manage.go 提供面向设置页与管理界面的记忆单条列举、编辑、删除与撤销恢复能力，
// 覆盖用户记忆、项目教训（learned.md）与项目总结（MEMORY.md）三类并保证多文件投影一致。
package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

// ManagedEntries 汇总供界面展示的全部生效记忆条目（用户记忆、项目教训与项目总结）。
type ManagedEntries struct {
	CanonicalProject string
	UserEntries      []Entry
	ProjectLessons   []Entry
	ProjectSummaries []Entry
}

// UpdateEntryInput 描述编辑单条记忆正文时的定位参数、新内容与可选写权限策略。
type UpdateEntryInput struct {
	Scope      Scope
	ProjectCWD string
	ID         string
	Content    string
	Policy     WritePolicy
}

// DeleteEntryInput 描述删除单条记忆时的定位参数、显式确认与可选写权限策略。
type DeleteEntryInput struct {
	Scope      Scope
	ProjectCWD string
	ID         string
	Confirmed  bool
	Policy     WritePolicy
}

// DeletedEntrySnapshot 记录单条记忆被删除前的完整状态与原列表位置，供撤销删除原样还原。
type DeletedEntrySnapshot struct {
	Scope            Scope
	CanonicalProject string
	Entry            Entry
	Index            int
}

// DeleteEntryResult 汇总单条删除的撤销事件结果与可用于恢复的快照。
type DeleteEntryResult struct {
	Revocation RevocationResult
	Snapshot   DeletedEntrySnapshot
}

// RestoreEntryInput 描述恢复刚删除单条记忆所需的快照与权限上下文。
type RestoreEntryInput struct {
	ProjectCWD string
	Snapshot   DeletedEntrySnapshot
	Policy     WritePolicy
}

// ListManagedEntries 列出当前生效的全部用户记忆、项目教训与项目总结（先与磁盘 Markdown 双向同步）。
func (s *Store) ListManagedEntries(_ context.Context, projectCWD string) (ManagedEntries, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out ManagedEntries
	uDoc, err := s.loadAndSyncUserEntriesLocked()
	if err != nil {
		return ManagedEntries{}, err
	}
	for _, e := range uDoc.Entries {
		if e.Status == StatusActive {
			out.UserEntries = append(out.UserEntries, e)
		}
	}

	if strings.TrimSpace(projectCWD) != "" {
		canonical, dir, pErr := s.ProjectDir(projectCWD)
		if pErr == nil {
			out.CanonicalProject = canonical
			pDoc, lErr := s.loadAndSyncProjectEntriesLocked(canonical, dir)
			if lErr != nil {
				return ManagedEntries{}, lErr
			}
			for _, e := range pDoc.Entries {
				if e.Status != StatusActive {
					continue
				}
				switch e.Kind {
				case KindLesson, KindConvention:
					out.ProjectLessons = append(out.ProjectLessons, e)
				case KindSummary:
					out.ProjectSummaries = append(out.ProjectSummaries, e)
				}
			}
		}
	}
	return out, nil
}

// UpdateEntryContent 编辑单条记忆正文（覆盖用户记忆、项目教训与项目总结）：
// 执行脱敏与体积上限校验（超限时原内容与磁盘文件不变），更新保存时间并保持多文件一致，
// 同时失效会话冻结快照使同一会话下一条消息立即使用新内容。
func (s *Store) UpdateEntryContent(ctx context.Context, in UpdateEntryInput) (Entry, error) {
	if err := ValidateWrite(in.Policy); err != nil {
		return Entry{}, err
	}
	wantID := strings.TrimSpace(in.ID)
	if wantID == "" {
		return Entry{}, ErrEntryNotFound
	}
	raw := strings.ReplaceAll(in.Content, "\r\n", "\n")

	s.mu.Lock()
	now := s.clock().UnixMilli()
	var (
		updated   Entry
		canonical string
		policyVer uint64
		hooks     RevocationHooks
		err       error
	)
	switch in.Scope {
	case ScopeUser:
		updated, policyVer, hooks, err = s.updateUserEntryContentLocked(wantID, raw, now)
	case ScopeProject:
		updated, canonical, policyVer, hooks, err = s.updateProjectEntryContentLocked(in.ProjectCWD, wantID, raw, now)
	default:
		err = fmt.Errorf("memory: unsupported managed scope %q", in.Scope)
	}
	s.mu.Unlock()
	if err != nil {
		return Entry{}, err
	}
	if hooks.OnPolicyChanged != nil {
		if hErr := hooks.OnPolicyChanged(ctx, PolicyChangeEvent{
			PolicyVersion:    policyVer,
			Scope:            in.Scope,
			CanonicalProject: canonical,
		}); hErr != nil {
			return updated, hErr
		}
	}
	return updated, nil
}

// DeleteEntry 删除单条记忆（走现有 DeleteMemory 保证历史遮蔽照旧），并返回可用于原样恢复的快照。
func (s *Store) DeleteEntry(ctx context.Context, in DeleteEntryInput) (DeleteEntryResult, error) {
	if err := ValidateWrite(in.Policy); err != nil {
		return DeleteEntryResult{}, err
	}
	if !in.Confirmed {
		return DeleteEntryResult{}, ErrConfirmationRequired
	}
	wantID := strings.TrimSpace(in.ID)
	if wantID == "" {
		return DeleteEntryResult{}, ErrEntryNotFound
	}

	s.mu.Lock()
	snap, err := s.captureEntrySnapshotLocked(in.Scope, in.ProjectCWD, wantID)
	s.mu.Unlock()
	if err != nil {
		return DeleteEntryResult{}, err
	}

	rev, err := s.DeleteMemory(ctx, DeleteMemoryRequest{
		Scope:      in.Scope,
		ProjectCWD: in.ProjectCWD,
		EntryIDs:   []string{wantID},
		Confirmed:  true,
	})
	if err != nil {
		return DeleteEntryResult{}, err
	}
	return DeleteEntryResult{
		Revocation: rev,
		Snapshot:   snap,
	}, nil
}

// RestoreEntry 将刚删除的单条记忆按原内容、原保存时间与原列表位置恢复，并保持所有持久化文件一致；
// 恢复仅使下一次请求重新用上该条目，绝不回退 RevocationGen 或还原已经遮蔽的历史对话。
func (s *Store) RestoreEntry(ctx context.Context, in RestoreEntryInput) (Entry, error) {
	if err := ValidateWrite(in.Policy); err != nil {
		return Entry{}, err
	}
	snap := in.Snapshot
	wantID := strings.TrimSpace(snap.Entry.ID)
	if wantID == "" {
		return Entry{}, ErrEntryNotFound
	}
	if strings.TrimSpace(snap.Entry.Content) == "" {
		return Entry{}, ErrEmptyEntry
	}

	s.mu.Lock()
	var (
		restored  Entry
		canonical string
		policyVer uint64
		hooks     RevocationHooks
		err       error
	)
	switch snap.Scope {
	case ScopeUser:
		restored, policyVer, hooks, err = s.restoreUserEntryLocked(snap)
	case ScopeProject:
		restored, canonical, policyVer, hooks, err = s.restoreProjectEntryLocked(in.ProjectCWD, snap)
	default:
		err = fmt.Errorf("memory: unsupported managed scope %q", snap.Scope)
	}
	s.mu.Unlock()
	if err != nil {
		return Entry{}, err
	}
	if hooks.OnPolicyChanged != nil {
		if hErr := hooks.OnPolicyChanged(ctx, PolicyChangeEvent{
			PolicyVersion:    policyVer,
			Scope:            snap.Scope,
			CanonicalProject: canonical,
		}); hErr != nil {
			return restored, hErr
		}
	}
	return restored, nil
}

func (s *Store) updateUserEntryContentLocked(id, raw string, now int64) (Entry, uint64, RevocationHooks, error) {
	cleaned := strings.TrimSpace(redact.Text(raw))
	if cleaned == "" {
		return Entry{}, 0, RevocationHooks{}, ErrEmptyEntry
	}
	if n := utf8.RuneCountInString(cleaned); n > MaxLearnEntryRunes {
		return Entry{}, 0, RevocationHooks{}, fmt.Errorf("%w: got %d runes, max %d", ErrEntryTooLong, n, MaxLearnEntryRunes)
	}
	doc, err := s.loadAndSyncUserEntriesLocked()
	if err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	idx := findActiveEntryByID(doc.Entries, id)
	if idx < 0 {
		return Entry{}, 0, RevocationHooks{}, fmt.Errorf("%w: user entry %s", ErrEntryNotFound, id)
	}

	candidate := slices.Clone(doc.Entries)
	candidate[idx].Content = cleaned
	candidate[idx].UpdatedAt = now
	candidate[idx].Revision++
	candidate[idx].Ownership = max(candidate[idx].Ownership, OwnershipUserExplicit)
	if err := validateUserEntriesBudget(candidate); err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}

	doc.Entries = candidate
	if err := s.persistUserEntriesDocLocked(&doc); err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	policyVer, err := s.bumpPolicyVersionLocked()
	if err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	clear(s.frozen)
	return doc.Entries[idx], policyVer, s.revHooks, nil
}

func (s *Store) updateProjectEntryContentLocked(projectCWD, id, raw string, now int64) (Entry, string, uint64, RevocationHooks, error) {
	canonical, dir, err := s.ProjectDir(projectCWD)
	if err != nil {
		return Entry{}, "", 0, RevocationHooks{}, err
	}
	cleaned := sanitizeMemoryText(raw, canonical, projectCWD, s.homeDir)
	if cleaned == "" {
		return Entry{}, canonical, 0, RevocationHooks{}, ErrEmptyEntry
	}
	doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
	if err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	idx := findActiveEntryByID(doc.Entries, id)
	if idx < 0 {
		return Entry{}, canonical, 0, RevocationHooks{}, fmt.Errorf("%w: project entry %s", ErrEntryNotFound, id)
	}

	targetKind := doc.Entries[idx].Kind
	if targetKind == KindLesson || targetKind == KindConvention {
		if n := utf8.RuneCountInString(cleaned); n > MaxLearnEntryRunes {
			return Entry{}, canonical, 0, RevocationHooks{}, fmt.Errorf("%w: got %d runes, max %d", ErrEntryTooLong, n, MaxLearnEntryRunes)
		}
	}

	candidate := slices.Clone(doc.Entries)
	candidate[idx].Content = cleaned
	candidate[idx].UpdatedAt = now
	candidate[idx].Revision++
	candidate[idx].Ownership = max(candidate[idx].Ownership, OwnershipUserExplicit)
	if err := validateProjectEntriesBudget(candidate, targetKind); err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}

	doc.Entries = candidate
	if err := s.persistProjectEntriesDocLocked(canonical, dir, &doc); err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	policyVer, err := s.bumpPolicyVersionLocked()
	if err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	s.bumpProjectEpochLocked(canonical)
	s.invalidateProjectFrozenLocked(canonical)
	return doc.Entries[idx], canonical, policyVer, s.revHooks, nil
}

func (s *Store) captureEntrySnapshotLocked(scope Scope, projectCWD, id string) (DeletedEntrySnapshot, error) {
	switch scope {
	case ScopeUser:
		doc, err := s.loadAndSyncUserEntriesLocked()
		if err != nil {
			return DeletedEntrySnapshot{}, err
		}
		idx := findActiveEntryByID(doc.Entries, id)
		if idx < 0 {
			return DeletedEntrySnapshot{}, fmt.Errorf("%w: user entry %s", ErrEntryNotFound, id)
		}
		return DeletedEntrySnapshot{
			Scope: ScopeUser,
			Entry: doc.Entries[idx],
			Index: idx,
		}, nil
	case ScopeProject:
		canonical, dir, err := s.ProjectDir(projectCWD)
		if err != nil {
			return DeletedEntrySnapshot{}, err
		}
		doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
		if err != nil {
			return DeletedEntrySnapshot{}, err
		}
		idx := findActiveEntryByID(doc.Entries, id)
		if idx < 0 {
			return DeletedEntrySnapshot{}, fmt.Errorf("%w: project entry %s", ErrEntryNotFound, id)
		}
		return DeletedEntrySnapshot{
			Scope:            ScopeProject,
			CanonicalProject: canonical,
			Entry:            doc.Entries[idx],
			Index:            idx,
		}, nil
	default:
		return DeletedEntrySnapshot{}, fmt.Errorf("memory: unsupported managed scope %q", scope)
	}
}

func (s *Store) restoreUserEntryLocked(snap DeletedEntrySnapshot) (Entry, uint64, RevocationHooks, error) {
	doc, err := s.loadAndSyncUserEntriesLocked()
	if err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	restored, nextEntries, changed := applyEntryRestore(doc.Entries, snap)
	if !changed {
		return restored, 0, RevocationHooks{}, nil
	}
	if err := validateUserEntriesBudget(nextEntries); err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	doc.Entries = nextEntries
	if err := s.persistUserEntriesDocLocked(&doc); err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	policyVer, err := s.bumpPolicyVersionLocked()
	if err != nil {
		return Entry{}, 0, RevocationHooks{}, err
	}
	clear(s.frozen)
	return restored, policyVer, s.revHooks, nil
}

func (s *Store) restoreProjectEntryLocked(projectCWD string, snap DeletedEntrySnapshot) (Entry, string, uint64, RevocationHooks, error) {
	targetCWD := strings.TrimSpace(projectCWD)
	if targetCWD == "" {
		targetCWD = snap.CanonicalProject
	}
	canonical, dir, err := s.ProjectDir(targetCWD)
	if err != nil {
		return Entry{}, "", 0, RevocationHooks{}, err
	}
	if snap.CanonicalProject != "" && !sameCanonicalPath(canonical, snap.CanonicalProject) {
		return Entry{}, canonical, 0, RevocationHooks{}, fmt.Errorf("%w: snapshot belongs to another project", ErrEntryNotFound)
	}
	doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
	if err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	restored, nextEntries, changed := applyEntryRestore(doc.Entries, snap)
	if !changed {
		return restored, canonical, 0, RevocationHooks{}, nil
	}
	if err := validateProjectEntriesBudget(nextEntries, restored.Kind); err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	doc.Entries = nextEntries
	if err := s.persistProjectEntriesDocLocked(canonical, dir, &doc); err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	policyVer, err := s.bumpPolicyVersionLocked()
	if err != nil {
		return Entry{}, canonical, 0, RevocationHooks{}, err
	}
	s.bumpProjectEpochLocked(canonical)
	s.invalidateProjectFrozenLocked(canonical)
	return restored, canonical, policyVer, s.revHooks, nil
}

func applyEntryRestore(entries []Entry, snap DeletedEntrySnapshot) (Entry, []Entry, bool) {
	next := slices.Clone(entries)
	want := snap.Entry
	want.Scope = snap.Scope
	want.Status = StatusActive

	for i := range next {
		if next[i].ID != want.ID {
			continue
		}
		if next[i].Status == StatusActive {
			return next[i], entries, false
		}
		want.Revision = max(next[i].Revision, want.Revision) + 1
		next[i] = want
		return want, next, true
	}

	want.Revision = max(want.Revision, 1) + 1
	insertAt := snap.Index
	if insertAt < 0 || insertAt > len(next) {
		insertAt = len(next)
	}
	next = slices.Insert(next, insertAt, want)
	return want, next, true
}

func findActiveEntryByID(entries []Entry, id string) int {
	for i, e := range entries {
		if e.ID == id && e.Status == StatusActive {
			return i
		}
	}
	return -1
}

func validateUserEntriesBudget(entries []Entry) error {
	var active []string
	for _, e := range entries {
		if e.Status != StatusActive {
			continue
		}
		active = append(active, e.Content)
	}
	rendered := renderUserMemoryMarkdown(active)
	if len(rendered) > MaxLearnedFileBytes {
		return fmt.Errorf("%w: %d bytes exceeds max %d", ErrStorageLimitExceeded, len(rendered), MaxLearnedFileBytes)
	}
	return nil
}

func validateProjectEntriesBudget(entries []Entry, kind EntryKind) error {
	if kind == KindSummary {
		var summaryBlocks []string
		for _, e := range entries {
			if e.Status == StatusActive && e.Kind == KindSummary {
				if t := strings.TrimSpace(e.Content); t != "" {
					summaryBlocks = append(summaryBlocks, t)
				}
			}
		}
		summaryText := strings.TrimSpace(strings.Join(summaryBlocks, "\n\n"))
		if len(summaryText) > MaxMemoryFileBytes {
			return fmt.Errorf("%w: %d bytes exceeds max %d", ErrStorageLimitExceeded, len(summaryText), MaxMemoryFileBytes)
		}
		return nil
	}
	var lessons []string
	for _, e := range entries {
		if e.Status == StatusActive && (e.Kind == KindLesson || e.Kind == KindConvention) {
			lessons = append(lessons, e.Content)
		}
	}
	return validateLearnedBudget(lessons)
}

func (s *Store) bumpPolicyVersionLocked() (uint64, error) {
	st, err := s.loadStateLocked()
	if err != nil {
		return 0, err
	}
	st.PolicyVersion++
	if err := s.saveStateLocked(st); err != nil {
		return 0, err
	}
	return st.PolicyVersion, nil
}
