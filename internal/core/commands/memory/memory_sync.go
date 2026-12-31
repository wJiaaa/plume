// memory_sync.go 实现结构化记忆存储与可编辑 Markdown（USER_MEMORY.md / learned.md / MEMORY.md）的双向同步投影，
// 自动识别用户手工编辑并吸纳为 OwnershipUserExplicit，同时保持角色私有记忆文件物理隔离。
package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// loadAndSyncUserEntriesLocked 加载用户结构化记忆并与 user.json / USER_MEMORY.md 做双向同步。
func (s *Store) loadAndSyncUserEntriesLocked() (userEntriesDoc, error) {
	path := filepath.Join(s.rootDir, userEntriesFileName)
	var doc userEntriesDoc
	docExisted := false
	if raw, err := os.ReadFile(path); err == nil {
		docExisted = true
		if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &doc); err != nil {
				return userEntriesDoc{}, fmt.Errorf("parse user entries: %w", err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return userEntriesDoc{}, fmt.Errorf("read user entries: %w", err)
	}

	legacy, err := s.readUserEntriesLocked()
	if err != nil {
		return userEntriesDoc{}, err
	}
	byID := make(map[string]int, len(doc.Entries))
	for i, e := range doc.Entries {
		byID[e.ID] = i
	}
	changed := false
	for _, u := range legacy {
		if idx, ok := byID[u.ID]; ok {
			if doc.Entries[idx].Status == StatusActive && doc.Entries[idx].Content != u.Content {
				doc.Entries[idx].Content = u.Content
				doc.Entries[idx].UpdatedAt = max(doc.Entries[idx].UpdatedAt, u.UpdatedAt)
				changed = true
			}
			if u.LastPromptedAt > doc.Entries[idx].LastPromptedAt {
				doc.Entries[idx].LastPromptedAt = u.LastPromptedAt
				changed = true
			}
			continue
		}
		ent := Entry{
			ID:             u.ID,
			Scope:          ScopeUser,
			Kind:           KindPreference,
			Revision:       1,
			Ownership:      OwnershipUserExplicit,
			Source:         "user_ui",
			Status:         StatusActive,
			CreatedAt:      u.CreatedAt,
			UpdatedAt:      u.UpdatedAt,
			LastPromptedAt: u.LastPromptedAt,
			Content:        u.Content,
		}
		byID[ent.ID] = len(doc.Entries)
		doc.Entries = append(doc.Entries, ent)
		changed = true
	}

	mdRaw, err := readOptionalText(s.UserMemoryFilePath())
	if err != nil {
		return userEntriesDoc{}, err
	}
	if docExisted && doc.MarkdownHash != "" && hashMarkdown(mdRaw) != doc.MarkdownHash {
		now := s.clock().UnixMilli()
		doc.Entries = reconcileBulletsWithMarkdown(doc.Entries, ScopeUser, KindPreference, parseLearnedMarkdown(mdRaw), OwnershipUserExplicit, "markdown_edit", now)
		changed = true
	}

	if changed {
		if err := s.persistUserEntriesDocLocked(doc); err != nil {
			return userEntriesDoc{}, err
		}
	}
	return doc, nil
}

func (s *Store) persistUserEntriesDocLocked(doc userEntriesDoc) error {
	var activeUsers []UserEntry
	var contents []string
	for _, e := range doc.Entries {
		if e.Status != StatusActive {
			continue
		}
		activeUsers = append(activeUsers, UserEntry{
			ID:             e.ID,
			Content:        e.Content,
			CreatedAt:      e.CreatedAt,
			UpdatedAt:      e.UpdatedAt,
			LastPromptedAt: e.LastPromptedAt,
		})
		contents = append(contents, e.Content)
	}
	mdText := renderUserMemoryMarkdown(contents)
	doc.MarkdownHash = hashMarkdown(mdText)

	rawDoc, err := json.MarshalIndent(doc, "", "\t")
	if err != nil {
		return err
	}
	rawDoc = append(rawDoc, '\n')
	if activeUsers == nil {
		activeUsers = []UserEntry{}
	}
	rawLegacy, err := json.MarshalIndent(activeUsers, "", "\t")
	if err != nil {
		return err
	}
	rawLegacy = append(rawLegacy, '\n')
	// 先写 Markdown、最后写结构化条目：中途失败时条目里的哈希仍是旧值，下次读取会按新的 Markdown 对齐，删掉的条目不会复活。
	if err := s.writeAtomic(s.UserMemoryFilePath(), []byte(mdText), 0o600); err != nil {
		return err
	}
	if err := s.writeAtomic(filepath.Join(s.rootDir, userJSONName), rawLegacy, 0o600); err != nil {
		return err
	}
	return s.writeAtomic(filepath.Join(s.rootDir, userEntriesFileName), rawDoc, 0o600)
}

// loadAndSyncProjectEntriesLocked 加载项目结构化条目并与磁盘 learned.md / MEMORY.md 做双向投影同步。
func (s *Store) loadAndSyncProjectEntriesLocked(canonical, dir string) (projectEntriesDoc, error) {
	entriesPath := filepath.Join(dir, projectEntriesName)
	learnedPath := filepath.Join(dir, learnedFileName)
	summaryPath := filepath.Join(dir, summaryFileName)

	var doc projectEntriesDoc
	docExisted := false
	if raw, err := os.ReadFile(entriesPath); err == nil {
		docExisted = true
		if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &doc); err != nil {
				return projectEntriesDoc{}, fmt.Errorf("parse project entries: %w", err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return projectEntriesDoc{}, fmt.Errorf("read project entries: %w", err)
	}
	if doc.CanonicalPath == "" {
		doc.CanonicalPath = canonical
	}

	learnedRaw, err := readOptionalText(learnedPath)
	if err != nil {
		return projectEntriesDoc{}, err
	}
	summaryRaw, err := readOptionalText(summaryPath)
	if err != nil {
		return projectEntriesDoc{}, err
	}

	now := s.clock().UnixMilli()
	dirty := false
	curLearnedHash := hashMarkdown(learnedRaw)
	if !docExisted {
		if lines := parseLearnedMarkdown(learnedRaw); len(lines) > 0 {
			for _, line := range lines {
				doc.Entries = append(doc.Entries, Entry{
					ID:        newEntryID(),
					Scope:     ScopeProject,
					Kind:      KindLesson,
					Revision:  1,
					Ownership: OwnershipProjectConvention,
					Source:    "learned_md",
					Status:    StatusActive,
					CreatedAt: now,
					UpdatedAt: now,
					Content:   line,
				})
			}
			doc.LearnedHash = curLearnedHash
			dirty = true
		}
	} else if curLearnedHash != doc.LearnedHash {
		// 磁盘 learned.md 被用户手工编辑：新增/改写行按 OwnershipUserExplicit 吸纳，删掉的行标记撤销。
		doc.Entries = reconcileBulletsWithMarkdown(doc.Entries, ScopeProject, KindLesson, parseLearnedMarkdown(learnedRaw), OwnershipUserExplicit, "markdown_edit", now)
		doc.LearnedHash = curLearnedHash
		dirty = true
	}

	curSummaryHash := hashMarkdown(summaryRaw)
	if !docExisted {
		if trimmed := strings.TrimSpace(summaryRaw); trimmed != "" {
			doc.Entries = append(doc.Entries, Entry{
				ID:        newEntryID(),
				Scope:     ScopeProject,
				Kind:      KindSummary,
				Revision:  1,
				Ownership: OwnershipModelInferred,
				Source:    "memory_md",
				Status:    StatusActive,
				CreatedAt: now,
				UpdatedAt: now,
				Content:   trimmed,
			})
			doc.SummaryHash = curSummaryHash
			dirty = true
		}
	} else if curSummaryHash != doc.SummaryHash {
		// 磁盘 MEMORY.md 被用户手工编辑：将新增或改写的行导入为 OwnershipUserExplicit，防止后台自动总结覆盖。
		doc.Entries = reconcileSummaryWithMarkdown(doc.Entries, summaryRaw, now)
		doc.SummaryHash = curSummaryHash
		dirty = true
	}

	if dirty && docExisted {
		rawDoc, err := json.MarshalIndent(doc, "", "\t")
		if err == nil {
			rawDoc = append(rawDoc, '\n')
			_ = atomicWriteFile(entriesPath, rawDoc, 0o600)
		}
	}
	return doc, nil
}

func (s *Store) persistProjectEntriesDocLocked(canonical, dir string, doc projectEntriesDoc) error {
	doc.CanonicalPath = canonical
	learnedPath := filepath.Join(dir, learnedFileName)
	summaryPath := filepath.Join(dir, summaryFileName)
	entriesPath := filepath.Join(dir, projectEntriesName)
	metaPath := filepath.Join(dir, projectMetaName)

	var lessons []string
	var summaryEntries []Entry
	for _, e := range doc.Entries {
		if e.Status != StatusActive {
			continue
		}
		switch e.Kind {
		case KindLesson, KindConvention:
			lessons = append(lessons, e.Content)
		case KindSummary:
			if strings.TrimSpace(e.Content) != "" {
				summaryEntries = append(summaryEntries, e)
			}
		}
	}
	// 渲染 MEMORY.md 时始终将高所有权（用户明示/纠正）条目排在最前，模型推断摘要排在后方；
	// learned.md 则严格保留 doc.Entries 的原列表顺序，避免单条编辑或删除恢复导致条序跳变。
	slices.SortStableFunc(summaryEntries, func(a, b Entry) int {
		if a.Ownership != b.Ownership {
			if a.Ownership > b.Ownership {
				return -1
			}
			return 1
		}
		return 0
	})
	summaryBlocks := make([]string, 0, len(summaryEntries))
	for _, e := range summaryEntries {
		summaryBlocks = append(summaryBlocks, strings.TrimSpace(e.Content))
	}

	learnedText := renderLearnedMarkdown(lessons)
	doc.LearnedHash = hashMarkdown(learnedText)
	if err := atomicWriteFile(learnedPath, []byte(learnedText), 0o600); err != nil {
		return err
	}

	summaryText := strings.TrimSpace(strings.Join(summaryBlocks, "\n\n"))
	doc.SummaryHash = hashMarkdown(summaryText)
	if summaryText == "" {
		if err := os.Remove(summaryPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err := atomicWriteFile(summaryPath, []byte(summaryText+"\n"), 0o600); err != nil {
			return err
		}
	}

	rawDoc, err := json.MarshalIndent(doc, "", "\t")
	if err != nil {
		return err
	}
	rawDoc = append(rawDoc, '\n')
	if err := atomicWriteFile(entriesPath, rawDoc, 0o600); err != nil {
		return err
	}
	return ensureProjectMetaCanonical(metaPath, canonical)
}

func (s *Store) readRoleEntriesLocked(roleKey string) (roleEntriesDoc, error) {
	path := roleStoragePath(s.rootDir, roleKey)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return roleEntriesDoc{RoleKey: roleKey}, nil
	}
	if err != nil {
		return roleEntriesDoc{}, fmt.Errorf("read role entries: %w", err)
	}
	var doc roleEntriesDoc
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return roleEntriesDoc{}, fmt.Errorf("parse role entries: %w", err)
		}
	}
	if doc.RoleKey == "" {
		doc.RoleKey = roleKey
	}
	return doc, nil
}

func (s *Store) writeRoleEntriesLocked(doc roleEntriesDoc) error {
	raw, err := json.MarshalIndent(doc, "", "\t")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomicWriteFile(roleStoragePath(s.rootDir, doc.RoleKey), raw, 0o600)
}

// reconcileBulletsWithMarkdown 将用户手工编辑后的 Markdown 列表行与结构化条目双向对齐。
func reconcileBulletsWithMarkdown(
	existing []Entry,
	scope Scope,
	kind EntryKind,
	diskLines []string,
	newOwnership Ownership,
	source string,
	now int64,
) []Entry {
	diskKeys := make(map[string]string, len(diskLines))
	for _, line := range diskLines {
		if k := normalizeMemoryKey(line); k != "" {
			diskKeys[k] = line
		}
	}
	matched := make(map[string]bool, len(diskLines))
	out := make([]Entry, 0, len(existing)+len(diskLines))
	for _, e := range existing {
		isTarget := e.Kind == kind || (kind == KindLesson && e.Kind == KindConvention)
		if !isTarget || e.Status != StatusActive {
			out = append(out, e)
			continue
		}
		k := normalizeMemoryKey(e.Content)
		if line, ok := diskKeys[k]; ok {
			matched[k] = true
			if e.Content != line {
				e.Content = line
				e.Ownership = max(e.Ownership, newOwnership)
				e.Revision++
				e.UpdatedAt = now
			}
			out = append(out, e)
		} else {
			e.Status = StatusRevoked
			e.Revision++
			e.UpdatedAt = now
			out = append(out, e)
		}
	}
	for _, line := range diskLines {
		k := normalizeMemoryKey(line)
		if k == "" || matched[k] {
			continue
		}
		matched[k] = true
		out = append(out, Entry{
			ID:        newEntryID(),
			Scope:     scope,
			Kind:      kind,
			Revision:  1,
			Ownership: newOwnership,
			Source:    source,
			Status:    StatusActive,
			CreatedAt: now,
			UpdatedAt: now,
			Content:   line,
		})
	}
	return out
}

// reconcileSummaryWithMarkdown 将用户手工编辑后的 MEMORY.md 与结构化 KindSummary 条目对齐：
// 既有条目里仍完整保留的维持原样；用户新增或修改的行吸纳为 OwnershipUserExplicit，防止被后台整理覆写；被删掉的条目标记撤销。
func reconcileSummaryWithMarkdown(existing []Entry, diskRaw string, now int64) []Entry {
	trimmedDisk := strings.TrimSpace(diskRaw)
	if trimmedDisk == "" {
		out := make([]Entry, len(existing))
		for i, e := range existing {
			if e.Kind == KindSummary && e.Status == StatusActive {
				e.Status = StatusRevoked
				e.Revision++
				e.UpdatedAt = now
			}
			out[i] = e
		}
		return out
	}

	diskLineSet := make(map[string]bool)
	diskLines := strings.Split(trimmedDisk, "\n")
	for _, l := range diskLines {
		if k := normalizeMemoryKey(l); k != "" {
			diskLineSet[k] = true
		}
	}

	covered := make(map[string]bool)
	out := make([]Entry, 0, len(existing)+1)
	for _, e := range existing {
		if e.Kind != KindSummary || e.Status != StatusActive {
			out = append(out, e)
			continue
		}
		var keptLines []string
		for _, l := range strings.Split(strings.TrimSpace(e.Content), "\n") {
			k := normalizeMemoryKey(l)
			if k == "" {
				continue
			}
			if diskLineSet[k] {
				keptLines = append(keptLines, l)
				covered[k] = true
			}
		}
		if len(keptLines) == 0 {
			e.Status = StatusRevoked
			e.Revision++
			e.UpdatedAt = now
			out = append(out, e)
			continue
		}
		joined := strings.Join(keptLines, "\n")
		if normalizeMemoryText(joined) != normalizeMemoryText(e.Content) {
			e.Content = joined
			e.Revision++
			e.UpdatedAt = now
		}
		out = append(out, e)
	}

	var userAdded []string
	for _, l := range diskLines {
		k := normalizeMemoryKey(l)
		if k == "" || covered[k] {
			continue
		}
		userAdded = append(userAdded, strings.TrimSpace(l))
		covered[k] = true
	}
	if len(userAdded) > 0 {
		out = append(out, Entry{
			ID:        newEntryID(),
			Scope:     ScopeProject,
			Kind:      KindSummary,
			Revision:  1,
			Ownership: OwnershipUserExplicit,
			Source:    "markdown_edit",
			Status:    StatusActive,
			CreatedAt: now,
			UpdatedAt: now,
			Content:   strings.Join(userAdded, "\n"),
		})
	}
	return out
}
