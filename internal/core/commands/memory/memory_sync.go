// memory_sync.go 实现结构化记忆存储与可编辑 Markdown（USER_MEMORY.md / learned.md / MEMORY.md）的双向同步投影，
// 自动识别用户手工编辑并吸纳为 OwnershipUserExplicit，同时保持角色私有记忆文件物理隔离。
package memory

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
			doc.Entries[idx].LastPromptedAt = max(doc.Entries[idx].LastPromptedAt, u.LastPromptedAt)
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

	doc.markdown, err = readOptionalRaw(s.UserMemoryFilePath())
	if err != nil {
		return userEntriesDoc{}, err
	}
	if docExisted && doc.MarkdownHash != "" && hashMarkdown(doc.markdown) != doc.MarkdownHash {
		now := s.clock().UnixMilli()
		doc.Entries = reconcileBulletsWithMarkdown(doc.Entries, ScopeUser, KindPreference, parseLearnedMarkdown(doc.markdown), OwnershipUserExplicit, "markdown_edit", now)
		changed = true
	}
	s.adoptPromptedLocked(doc.Entries)
	doc.synced = entriesInMarkdown(doc.markdown, activeEntries(doc.Entries))

	if changed {
		if err := s.persistUserEntriesDocLocked(&doc); err != nil {
			return userEntriesDoc{}, err
		}
	}
	return doc, nil
}

// persistUserEntriesDocLocked 写回用户记忆；USER_MEMORY.md 只在条目真的变化时改动对应的行，用户手写的其余内容不动。
func (s *Store) persistUserEntriesDocLocked(doc *userEntriesDoc) error {
	active := activeEntries(doc.Entries)
	mdText, mdChanged := updateMarkdown(doc.markdown, userMemoryHeader, doc.synced, active)
	doc.MarkdownHash = hashMarkdown(mdText)

	users := make([]UserEntry, 0, len(active))
	for _, e := range withoutPromptedAt(active) {
		users = append(users, userEntryOf(e))
	}
	rawUsers, err := json.MarshalIndent(users, "", "\t")
	if err != nil {
		return err
	}
	rawDoc, err := json.MarshalIndent(userEntriesDoc{Entries: withoutPromptedAt(doc.Entries), MarkdownHash: doc.MarkdownHash}, "", "\t")
	if err != nil {
		return err
	}
	// 先写 Markdown、最后写结构化条目：中途失败时条目里的哈希仍是旧值，下次读取会按新的 Markdown 对齐，删掉的条目不会复活。
	if mdChanged {
		if err := s.writeIfChanged(s.UserMemoryFilePath(), []byte(mdText)); err != nil {
			return err
		}
	}
	if err := s.writeIfChanged(filepath.Join(s.rootDir, userJSONName), append(rawUsers, '\n')); err != nil {
		return err
	}
	if err := s.writeIfChanged(filepath.Join(s.rootDir, userEntriesFileName), append(rawDoc, '\n')); err != nil {
		return err
	}
	doc.markdown, doc.synced = mdText, active
	return nil
}

func userEntryOf(e Entry) UserEntry {
	return UserEntry{
		ID:             e.ID,
		Content:        e.Content,
		CreatedAt:      e.CreatedAt,
		UpdatedAt:      e.UpdatedAt,
		LastPromptedAt: e.LastPromptedAt,
	}
}

// activeEntries 返回生效条目的独立副本；kinds 为空表示不限类型。
func activeEntries(entries []Entry, kinds ...EntryKind) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.Status == StatusActive && (len(kinds) == 0 || slices.Contains(kinds, e.Kind)) {
			out = append(out, e)
		}
	}
	return out
}

// loadAndSyncProjectEntriesLocked 加载项目结构化条目并与磁盘 learned.md / MEMORY.md 做双向投影同步。
func (s *Store) loadAndSyncProjectEntriesLocked(canonical, dir string) (projectEntriesDoc, error) {
	entriesPath := filepath.Join(dir, projectEntriesName)
	learnedPath := filepath.Join(dir, learnedFileName)
	summaryPath := filepath.Join(dir, summaryFileName)

	var doc projectEntriesDoc
	var err error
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

	doc.learned, err = readOptionalRaw(learnedPath)
	if err != nil {
		return projectEntriesDoc{}, err
	}
	summaryRaw, err := readOptionalText(summaryPath)
	if err != nil {
		return projectEntriesDoc{}, err
	}

	now := s.clock().UnixMilli()
	dirty := false
	curLearnedHash := hashMarkdown(doc.learned)
	newID := importedEntryIDs(canonical)
	if !docExisted {
		if lines := parseLearnedMarkdown(doc.learned); len(lines) > 0 {
			for _, line := range lines {
				doc.Entries = append(doc.Entries, Entry{
					ID:        newID(KindLesson, line),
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
		doc.Entries = reconcileBulletsWithMarkdown(doc.Entries, ScopeProject, KindLesson, parseLearnedMarkdown(doc.learned), OwnershipUserExplicit, "markdown_edit", now)
		doc.LearnedHash = curLearnedHash
		dirty = true
	}

	curSummaryHash := hashMarkdown(summaryRaw)
	if !docExisted {
		if trimmed := strings.TrimSpace(summaryRaw); trimmed != "" {
			doc.Entries = append(doc.Entries, Entry{
				ID:        newID(KindSummary, trimmed),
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

	s.adoptPromptedLocked(doc.Entries)
	doc.syncedLessons = entriesInMarkdown(doc.learned, activeEntries(doc.Entries, KindLesson, KindConvention))
	doc.syncedSummary = renderSummaryMarkdown(doc.Entries)
	if dirty && docExisted {
		// 登记手改内容失败时下次读取会重来一遍，所以只记日志，不拦住发消息。
		if err := s.saveProjectEntriesLocked(entriesPath, doc); err != nil {
			log.Printf("plume: record edited project memory: %v", err)
		}
	}
	return doc, nil
}

// importedEntryIDs 返回首次从 Markdown 读入条目时的编号函数。因为只读的预览不落盘，每次读取都会重新导入，
// 所以编号由项目与正文算出，保证使用时间与 memory:// 地址前后对得上。
func importedEntryIDs(canonical string) func(kind EntryKind, content string) string {
	seen := make(map[string]int)
	return func(kind EntryKind, content string) string {
		key := string(kind) + "\x00" + normalizeMemoryKey(content)
		seen[key]++
		sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", ProjectStorageKey(canonical), key, seen[key]))
		return "mem-" + hex.EncodeToString(sum[:8])
	}
}

func (s *Store) saveProjectEntriesLocked(path string, doc projectEntriesDoc) error {
	doc.Entries = withoutPromptedAt(doc.Entries)
	raw, err := json.MarshalIndent(doc, "", "\t")
	if err != nil {
		return err
	}
	return s.writeIfChanged(path, append(raw, '\n'))
}

// persistProjectEntriesDocLocked 写回项目记忆；learned.md 与 MEMORY.md 只在各自的条目真的变化时才改动。
func (s *Store) persistProjectEntriesDocLocked(canonical, dir string, doc *projectEntriesDoc) error {
	doc.CanonicalPath = canonical
	lessons := activeEntries(doc.Entries, KindLesson, KindConvention)
	learnedText, learnedChanged := updateMarkdown(doc.learned, learnedHeader, doc.syncedLessons, lessons)
	if learnedChanged {
		if err := s.writeIfChanged(filepath.Join(dir, learnedFileName), []byte(learnedText)); err != nil {
			return err
		}
	}
	doc.LearnedHash = hashMarkdown(learnedText)

	if summaryText := renderSummaryMarkdown(doc.Entries); summaryText != doc.syncedSummary {
		summaryPath := filepath.Join(dir, summaryFileName)
		if summaryText == "" {
			if err := os.Remove(summaryPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else if err := s.writeIfChanged(summaryPath, []byte(summaryText+"\n")); err != nil {
			return err
		}
		doc.SummaryHash = hashMarkdown(summaryText)
		doc.syncedSummary = summaryText
	}

	if err := s.saveProjectEntriesLocked(filepath.Join(dir, projectEntriesName), *doc); err != nil {
		return err
	}
	doc.learned, doc.syncedLessons = learnedText, lessons
	return ensureProjectMetaCanonical(filepath.Join(dir, projectMetaName), canonical)
}

// renderSummaryMarkdown 渲染 MEMORY.md：高所有权（用户明示/纠正）条目排在最前，模型推断摘要排在后方。
func renderSummaryMarkdown(entries []Entry) string {
	summaries := activeEntries(entries, KindSummary)
	slices.SortStableFunc(summaries, func(a, b Entry) int {
		return cmp.Compare(b.Ownership, a.Ownership)
	})
	blocks := make([]string, 0, len(summaries))
	for _, e := range summaries {
		if block := strings.TrimSpace(e.Content); block != "" {
			blocks = append(blocks, block)
		}
	}
	return strings.Join(blocks, "\n\n")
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
	isTarget := func(e Entry) bool {
		return e.Status == StatusActive && (e.Kind == kind || (kind == KindLesson && e.Kind == KindConvention))
	}
	edited := pairEditedLines(existing, isTarget, diskLines)
	matched := make(map[string]bool, len(diskLines))
	out := make([]Entry, 0, len(existing)+len(diskLines))
	for i, e := range existing {
		if !isTarget(e) {
			out = append(out, e)
			continue
		}
		k := normalizeMemoryKey(e.Content)
		if line, ok := edited[i]; ok {
			matched[normalizeMemoryKey(line)] = true
			e.Content = line
			e.Ownership = max(e.Ownership, newOwnership)
			e.Revision++
			e.UpdatedAt = now
			out = append(out, e)
		} else if line, ok := diskKeys[k]; ok {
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

// editedLineSimilarity 是把一行当成「改过的旧条目」所需的最低相似度；够不着的按删旧、加新处理。
const editedLineSimilarity = 0.6

// pairEditedLines 给没有原样留下的条目找改写后的那一行，返回条目下标到新文字的对应；最像的先配，一行只配一次。
func pairEditedLines(existing []Entry, isTarget func(Entry) bool, diskLines []string) map[int]string {
	unclaimed := make(map[string]string, len(diskLines))
	for _, line := range diskLines {
		if k := normalizeMemoryKey(line); k != "" {
			unclaimed[k] = line
		}
	}
	var lost []int
	kept := make(map[string]bool)
	for i, e := range existing {
		if !isTarget(e) {
			continue
		}
		k := normalizeMemoryKey(e.Content)
		if _, onDisk := unclaimed[k]; onDisk {
			kept[k] = true
		} else {
			lost = append(lost, i)
		}
	}
	for k := range kept {
		delete(unclaimed, k)
	}
	type pair struct {
		entry int
		key   string
		score float64
	}
	var pairs []pair
	for _, i := range lost {
		grams := textBigrams(normalizeMemoryKey(existing[i].Content))
		for key := range unclaimed {
			if score := bigramSimilarity(grams, textBigrams(key)); score >= editedLineSimilarity {
				pairs = append(pairs, pair{i, key, score})
			}
		}
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.entry, b.entry), strings.Compare(a.key, b.key))
	})
	out := make(map[int]string)
	for _, p := range pairs {
		line, free := unclaimed[p.key]
		if _, taken := out[p.entry]; taken || !free {
			continue
		}
		out[p.entry] = line
		delete(unclaimed, p.key)
	}
	return out
}

func textBigrams(s string) map[[2]rune]int {
	runes := []rune(s)
	out := make(map[[2]rune]int, len(runes))
	for i := 1; i < len(runes); i++ {
		out[[2]rune{runes[i-1], runes[i]}]++
	}
	return out
}

// bigramSimilarity 返回两段文字相邻字对的重合度，0 到 1；中文没有空格，按字对比按词比可靠。
func bigramSimilarity(a, b map[[2]rune]int) float64 {
	total, shared := 0, 0
	for g, n := range a {
		total += n
		shared += min(n, b[g])
	}
	for _, n := range b {
		total += n
	}
	if total == 0 {
		return 0
	}
	return 2 * float64(shared) / float64(total)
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
