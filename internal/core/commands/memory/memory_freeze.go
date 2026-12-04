// memory_freeze.go 实现会话级记忆快照冻结、最后进入提示词时间追踪、`learn` 工具可见性控制
// 与系统提示词 `<memory>` 语义段构造。
package memory

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ShouldExposeLearnTool 报告在当前开关与项目目录下是否应向模型暴露 `learn` 工具。
// 关闭项目记忆或未处于具体项目目录时必须返回 false（完全隐藏 `learn` 工具）。
func (s *Store) ShouldExposeLearnTool(projectCWD string) (bool, error) {
	cfg, err := s.Settings()
	if err != nil {
		return false, err
	}
	if !cfg.ProjectEnabled {
		return false, nil
	}
	return strings.TrimSpace(ResolveCanonicalProject(projectCWD)) != "", nil
}

// SnapshotForSession 获取指定会话的生效记忆快照。
// 会话首轮调用时从磁盘读取当前生效的用户与项目双源记忆并冻结在内存中，同时记录「最后进入提示词时间」；
// 同一会话后续轮次直接复用冻结快照（保护 Prompt 前缀缓存），直至压缩/撤回/重开或设置页删改触发解冻。
func (s *Store) SnapshotForSession(sessionID, projectCWD string) (SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if sessionID != "" {
		if existing, ok := s.frozen[sessionID]; ok {
			return cloneSnapshot(existing), nil
		}
	}

	cfg, err := s.readSettingsLocked()
	if err != nil {
		return SessionSnapshot{}, err
	}

	nowMs := s.clock().UnixMilli()
	snap := SessionSnapshot{
		SessionID: sessionID,
		FrozenAt:  nowMs,
	}

	if cfg.UserEnabled {
		entries, err := s.readUserEntriesLocked()
		if err != nil {
			return SessionSnapshot{}, err
		}
		if len(entries) > 0 {
			for i := range entries {
				entries[i].LastPromptedAt = nowMs
			}
			if err := s.writeUserEntriesLocked(entries); err != nil {
				return SessionSnapshot{}, err
			}
			snap.UserEntries = entries
			snap.UserFilePath = s.UserMemoryFilePath()
			snap.Files = append(snap.Files, MemoryFileRef{
				Kind:           "user",
				Path:           snap.UserFilePath,
				Chars:          countUserEntriesChars(entries),
				LastPromptedAt: nowMs,
			})
		}
	}

	if cfg.ProjectEnabled && strings.TrimSpace(projectCWD) != "" {
		pm, err := s.loadProjectMemoryLocked(projectCWD)
		if err != nil {
			return SessionSnapshot{}, err
		}
		snap.CanonicalProject = pm.CanonicalPath
		metaPath := filepath.Join(pm.StorageDir, projectMetaName)
		meta, err := readProjectMetaFile(metaPath)
		if err != nil {
			return SessionSnapshot{}, err
		}
		meta.CanonicalPath = pm.CanonicalPath
		metaChanged := false

		if pm.LearnedRaw != "" {
			snap.LearnedRaw = pm.LearnedRaw
			snap.LearnedPath = pm.LearnedPath
			meta.LearnedLastPromptedAt = nowMs
			if meta.LearnedEntryPrompted == nil {
				meta.LearnedEntryPrompted = make(map[string]int64, len(pm.LearnedEntries))
			}
			for _, item := range pm.LearnedEntries {
				meta.LearnedEntryPrompted[normalizeMemoryKey(item.Content)] = nowMs
			}
			metaChanged = true
			snap.Files = append(snap.Files, MemoryFileRef{
				Kind:           "learned",
				Path:           pm.LearnedPath,
				Chars:          utf8.RuneCountInString(pm.LearnedRaw),
				LastPromptedAt: nowMs,
			})
		}
		if pm.SummaryRaw != "" {
			snap.SummaryRaw = pm.SummaryRaw
			snap.SummaryPath = pm.SummaryPath
			meta.SummaryLastPromptedAt = nowMs
			metaChanged = true
			snap.Files = append(snap.Files, MemoryFileRef{
				Kind:           "summary",
				Path:           pm.SummaryPath,
				Chars:          utf8.RuneCountInString(pm.SummaryRaw),
				LastPromptedAt: nowMs,
			})
		}
		if metaChanged {
			if err := writeProjectMetaFile(metaPath, meta); err != nil {
				return SessionSnapshot{}, err
			}
		}
	}

	if sessionID != "" {
		s.frozen[sessionID] = cloneSnapshot(snap)
	}
	return snap, nil
}

// InvalidateSession 解除单个会话的冻结快照（用于上下文压缩、撤回、重新载入或换模型重建历史后重新读取）。
func (s *Store) InvalidateSession(sessionID string) {
	if sessionID == "" {
		return
	}
	s.mu.Lock()
	delete(s.frozen, sessionID)
	s.mu.Unlock()
}

// InvalidateAllSessions 解除全部会话的冻结快照（设置页修改记忆后调用，下一次请求生效）。
func (s *Store) InvalidateAllSessions() {
	s.mu.Lock()
	clear(s.frozen)
	s.mu.Unlock()
}

// DeleteSession 在会话删除时释放内存快照。
func (s *Store) DeleteSession(sessionID string) {
	s.InvalidateSession(sessionID)
}

// PromptSection 表示可拼接进系统提示词的记忆语义段及关联文件列表。
type PromptSection struct {
	ID    string
	Text  string
	Files []MemoryFileRef
}

// FormatPromptSection 将会话冻结快照渲染为系统提示词 `<memory>` 语义段；快照为空时返回空段。
func FormatPromptSection(snap SessionSnapshot) PromptSection {
	if snap.IsEmpty() {
		return PromptSection{}
	}
	var b strings.Builder
	b.WriteString("<memory>\n")
	if len(snap.UserEntries) > 0 {
		b.WriteString("## User Preferences & Global Memory\n")
		for _, e := range snap.UserEntries {
			b.WriteString("- ")
			b.WriteString(e.Content)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	if snap.LearnedRaw != "" {
		b.WriteString("## Project Learned Lessons (learned.md)\n")
		b.WriteString(snap.LearnedRaw)
		b.WriteString("\n\n")
	}
	if snap.SummaryRaw != "" {
		b.WriteString("## Project Memory Summary (MEMORY.md)\n")
		b.WriteString(snap.SummaryRaw)
		b.WriteByte('\n')
	}
	b.WriteString("</memory>")

	files := make([]MemoryFileRef, len(snap.Files))
	copy(files, snap.Files)
	return PromptSection{
		ID:    "memory",
		Text:  strings.TrimSpace(b.String()),
		Files: files,
	}
}

func countUserEntriesChars(entries []UserEntry) int {
	total := 0
	for _, e := range entries {
		total += utf8.RuneCountInString(e.Content) + 3
	}
	return total
}

func cloneSnapshot(src SessionSnapshot) SessionSnapshot {
	out := src
	if len(src.UserEntries) > 0 {
		out.UserEntries = make([]UserEntry, len(src.UserEntries))
		copy(out.UserEntries, src.UserEntries)
	}
	if len(src.Files) > 0 {
		out.Files = make([]MemoryFileRef, len(src.Files))
		copy(out.Files, src.Files)
	}
	return out
}
