// memory_index.go 实现 S3 长期记忆薄索引构造（支持 E4 可调小记忆直联阈值）以及仅在请求经步骤 9 真实受理后
// 按逻辑请求 ID 去重推进 LastPromptedAt 的提交逻辑。
package memory

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// ThinIndexOptions 描述构造 S3 记忆薄索引（或小体积直联）的会话上下文与可调预算参数。
type ThinIndexOptions struct {
	SessionID            string
	ProjectCWD           string
	RoleKey              string
	MemoryAccess         string // "" | "none" | "read" | "readwrite"
	IsolatedContext      bool
	InlineThresholdBytes int // <= 0 时使用 Store 配置的阈值（默认 2048 字节）
	MaxIndexBytes        int // <= 0 时默认 4096 字节
}

// ThinIndexEntryRef 描述被纳入本轮 S3 记忆段或薄目录的单条生效记忆引用。
type ThinIndexEntryRef struct {
	ID        string
	Scope     Scope
	Kind      EntryKind
	Ownership Ownership
	URI       string
	Preview   string
	Bytes     int
}

// ThinIndexResult 汇总纯只读编译产出的 S3 记忆段文本、是否直联、引用条目 ID 与当前撤销世代号。
type ThinIndexResult struct {
	Text          string
	Inlined       bool
	TotalBytes    int
	EntryIDs      []string
	Refs          []ThinIndexEntryRef
	Files         []MemoryFileRef
	RevocationGen uint64
	PolicyVersion uint64
}

// SetInlineThresholdBytes 调整小体积记忆直接内联进 S3 的字节阈值（<= 0 回落至默认 2048 字节），供 E4 对照实验调优。
func (s *Store) SetInlineThresholdBytes(n int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if n <= 0 {
		s.inlineThreshold = DefaultInlineThresholdBytes
	} else {
		s.inlineThreshold = n
	}
	s.mu.Unlock()
}

// InlineThresholdBytes 返回当前生效的小记忆直联字节阈值。
func (s *Store) InlineThresholdBytes() int {
	if s == nil {
		return DefaultInlineThresholdBytes
	}
	s.mu.Lock()
	v := s.inlineThreshold
	s.mu.Unlock()
	if v <= 0 {
		return DefaultInlineThresholdBytes
	}
	return v
}

// BuildThinIndex 以纯只读方式构建本轮 S3 `<memory>` 段（绝不修改任何 LastPromptedAt）：
//   - 当处于 IsolatedContext、角色 MemoryAccess=="none" 或记忆暂停/开关关闭时返回空结果；
//   - 当全部生效记忆总字节数 <= InlineThresholdBytes 时直接内联正文，免额外读取；
//   - 超限时输出按四级所有权排序的薄索引目录，引导模型经只读 `memory://` 资源协议按需读取。
func (s *Store) BuildThinIndex(_ context.Context, opts ThinIndexOptions) (ThinIndexResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, err := s.loadStateLocked()
	if err != nil {
		return ThinIndexResult{}, err
	}
	res := ThinIndexResult{
		RevocationGen: st.RevocationGen,
		PolicyVersion: st.PolicyVersion,
	}
	if opts.IsolatedContext || strings.EqualFold(strings.TrimSpace(opts.MemoryAccess), "none") {
		return res, nil
	}
	cfg, err := s.readSettingsLocked()
	if err != nil {
		return ThinIndexResult{}, err
	}

	var active []Entry
	var files []MemoryFileRef
	if cfg.UserEnabled && !s.isScopePausedLocked(ScopeUser) {
		uDoc, uErr := s.loadAndSyncUserEntriesLocked()
		if uErr != nil {
			return ThinIndexResult{}, uErr
		}
		userChars := 0
		var maxPrompted int64
		for _, e := range uDoc.Entries {
			if e.Status != StatusActive {
				continue
			}
			active = append(active, e)
			userChars += utf8.RuneCountInString(e.Content) + 3
			maxPrompted = max(maxPrompted, e.LastPromptedAt)
		}
		if userChars > 0 {
			files = append(files, MemoryFileRef{
				Kind:           "user",
				Path:           s.UserMemoryFilePath(),
				Chars:          userChars,
				LastPromptedAt: maxPrompted,
			})
		}
	}

	if cfg.ProjectEnabled && strings.TrimSpace(opts.ProjectCWD) != "" && !s.isScopePausedLocked(ScopeProject) {
		canonical, dir, pErr := s.ProjectDir(opts.ProjectCWD)
		if pErr == nil {
			pDoc, loadErr := s.loadAndSyncProjectEntriesLocked(canonical, dir)
			if loadErr != nil {
				return ThinIndexResult{}, loadErr
			}
			learnedChars, summaryChars := 0, 0
			var learnedPrompted, summaryPrompted int64
			for _, e := range pDoc.Entries {
				if e.Status != StatusActive {
					continue
				}
				active = append(active, e)
				switch e.Kind {
				case KindLesson, KindConvention:
					learnedChars += utf8.RuneCountInString(e.Content) + 3
					learnedPrompted = max(learnedPrompted, e.LastPromptedAt)
				case KindSummary:
					summaryChars += utf8.RuneCountInString(e.Content)
					summaryPrompted = max(summaryPrompted, e.LastPromptedAt)
				}
			}
			if learnedChars > 0 {
				files = append(files, MemoryFileRef{
					Kind:           "learned",
					Path:           filepath.Join(dir, learnedFileName),
					Chars:          learnedChars,
					LastPromptedAt: learnedPrompted,
				})
			}
			if summaryChars > 0 {
				files = append(files, MemoryFileRef{
					Kind:           "summary",
					Path:           filepath.Join(dir, summaryFileName),
					Chars:          summaryChars,
					LastPromptedAt: summaryPrompted,
				})
			}
		}
	}

	if roleKey := strings.TrimSpace(opts.RoleKey); roleKey != "" && !s.isScopePausedLocked(ScopeRole) {
		rDoc, rErr := s.readRoleEntriesLocked(roleKey)
		if rErr != nil {
			return ThinIndexResult{}, rErr
		}
		for _, e := range rDoc.Entries {
			if e.Status != StatusActive {
				continue
			}
			active = append(active, e)
		}
	}

	if len(active) == 0 {
		return res, nil
	}

	// 按四级所有权从高到低、作用域（user -> project -> role）与稳定 ID 确定性排序，保护 Prompt 前缀稳定。
	slices.SortStableFunc(active, compareEntryPriority)

	threshold := opts.InlineThresholdBytes
	if threshold <= 0 {
		threshold = s.inlineThreshold
		if threshold <= 0 {
			threshold = DefaultInlineThresholdBytes
		}
	}
	maxIndex := opts.MaxIndexBytes
	if maxIndex <= 0 {
		maxIndex = DefaultThinIndexMaxBytes
	}

	totalBytes := 0
	refs := make([]ThinIndexEntryRef, 0, len(active))
	entryIDs := make([]string, 0, len(active))
	for _, e := range active {
		totalBytes += len(e.Content)
		entryIDs = append(entryIDs, e.ID)
		refs = append(refs, ThinIndexEntryRef{
			ID:        e.ID,
			Scope:     e.Scope,
			Kind:      e.Kind,
			Ownership: e.Ownership,
			URI:       entryResourceURI(e),
			Preview:   compactPreview(e.Content, 80),
			Bytes:     len(e.Content),
		})
	}

	res.TotalBytes = totalBytes
	res.EntryIDs = entryIDs
	res.Refs = refs
	res.Files = files

	if totalBytes <= threshold {
		res.Inlined = true
		res.Text = renderInlineMemorySection(active)
		return res, nil
	}

	res.Inlined = false
	res.Text = renderThinIndexSection(refs, maxIndex)
	return res, nil
}

// MarkPromptedOnAccept 仅在模型请求经步骤 9 真实受理后调用，按 logicalReqID 幂等去重更新被引用条目的 LastPromptedAt。
// 预览上下文面板、试算编译或被 RequestGate/上游拒绝的尝试绝不调用此方法。
func (s *Store) MarkPromptedOnAccept(_ context.Context, projectCWD string, entryIDs []string, logicalReqID string) error {
	if s == nil || len(entryIDs) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	st, err := s.loadStateLocked()
	if err != nil {
		return err
	}
	reqID := strings.TrimSpace(logicalReqID)
	if reqID != "" && st.PromptedReqs != nil {
		if _, dup := st.PromptedReqs[reqID]; dup {
			return nil
		}
	}

	want := make(map[string]struct{}, len(entryIDs))
	for _, raw := range entryIDs {
		if id := strings.TrimSpace(raw); id != "" {
			want[id] = struct{}{}
		}
	}
	if len(want) == 0 {
		return nil
	}
	nowMs := s.clock().UnixMilli()

	// 1. 更新用户记忆 LastPromptedAt。
	if uDoc, uErr := s.loadAndSyncUserEntriesLocked(); uErr == nil {
		changed := false
		for i := range uDoc.Entries {
			if uDoc.Entries[i].Status == StatusActive {
				if _, hit := want[uDoc.Entries[i].ID]; hit {
					uDoc.Entries[i].LastPromptedAt = nowMs
					changed = true
				}
			}
		}
		if changed {
			if err := s.persistUserEntriesDocLocked(uDoc); err != nil {
				return err
			}
		}
	}

	// 2. 更新项目记忆 LastPromptedAt（含 meta.json 兼容字段供 UI 展示）。
	if strings.TrimSpace(projectCWD) != "" {
		if canonical, dir, pErr := s.ProjectDir(projectCWD); pErr == nil {
			if pDoc, lErr := s.loadAndSyncProjectEntriesLocked(canonical, dir); lErr == nil {
				changed := false
				learnedTouched := false
				summaryTouched := false
				var touchedLessons []string
				for i := range pDoc.Entries {
					if pDoc.Entries[i].Status != StatusActive {
						continue
					}
					if _, hit := want[pDoc.Entries[i].ID]; !hit {
						continue
					}
					pDoc.Entries[i].LastPromptedAt = nowMs
					changed = true
					if pDoc.Entries[i].Kind == KindSummary {
						summaryTouched = true
					} else {
						learnedTouched = true
						touchedLessons = append(touchedLessons, pDoc.Entries[i].Content)
					}
				}
				if changed {
					if err := s.persistProjectEntriesDocLocked(canonical, dir, pDoc); err != nil {
						return err
					}
					metaPath := filepath.Join(dir, projectMetaName)
					if meta, mErr := readProjectMetaFile(metaPath); mErr == nil {
						meta.CanonicalPath = canonical
						if learnedTouched {
							meta.LearnedLastPromptedAt = nowMs
							if meta.LearnedEntryPrompted == nil {
								meta.LearnedEntryPrompted = make(map[string]int64, len(touchedLessons))
							}
							for _, content := range touchedLessons {
								meta.LearnedEntryPrompted[normalizeMemoryKey(content)] = nowMs
							}
						}
						if summaryTouched {
							meta.SummaryLastPromptedAt = nowMs
						}
						_ = writeProjectMetaFile(metaPath, meta)
					}
				}
			}
		}
	}

	if reqID != "" {
		if st.PromptedReqs == nil {
			st.PromptedReqs = make(map[string]int64)
		}
		st.PromptedReqs[reqID] = nowMs
		trimPromptedReqs(st.PromptedReqs, maxTrackedPromptReqs)
		if err := s.saveStateLocked(st); err != nil {
			return err
		}
	}
	return nil
}

func trimPromptedReqs(m map[string]int64, limit int) {
	if len(m) <= limit {
		return
	}
	type pair struct {
		id string
		ts int64
	}
	items := make([]pair, 0, len(m))
	for k, v := range m {
		items = append(items, pair{id: k, ts: v})
	}
	slices.SortFunc(items, func(a, b pair) int {
		if a.ts != b.ts {
			if a.ts < b.ts {
				return -1
			}
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
	for i := 0; i < len(items)-limit; i++ {
		delete(m, items[i].id)
	}
}

func compareEntryPriority(a, b Entry) int {
	if a.Ownership != b.Ownership {
		if a.Ownership > b.Ownership {
			return -1
		}
		return 1
	}
	if sr := scopeRank(a.Scope) - scopeRank(b.Scope); sr != 0 {
		return sr
	}
	return strings.Compare(a.ID, b.ID)
}

func scopeRank(sc Scope) int {
	switch sc {
	case ScopeUser:
		return 0
	case ScopeProject:
		return 1
	case ScopeRole:
		return 2
	default:
		return 3
	}
}

func entryResourceURI(e Entry) string {
	return fmt.Sprintf("memory://%s/%s", e.Scope, e.ID)
}

func compactPreview(content string, maxRunes int) string {
	flat := strings.Join(strings.Fields(strings.TrimSpace(content)), " ")
	runes := []rune(flat)
	if len(runes) <= maxRunes {
		return flat
	}
	return string(runes[:maxRunes]) + "…"
}

func renderInlineMemorySection(entries []Entry) string {
	var b strings.Builder
	b.WriteString("<memory>\n")
	writeGroup := func(title string, scope Scope) {
		var items []Entry
		for _, e := range entries {
			if e.Scope == scope {
				items = append(items, e)
			}
		}
		if len(items) == 0 {
			return
		}
		b.WriteString("## ")
		b.WriteString(title)
		b.WriteByte('\n')
		for _, e := range items {
			fmt.Fprintf(&b, "- [%s|%s] %s\n", e.ID, e.Ownership.String(), strings.TrimSpace(e.Content))
		}
		b.WriteByte('\n')
	}
	writeGroup("User Preferences & Global Memory", ScopeUser)
	writeGroup("Project Memory", ScopeProject)
	writeGroup("Role Memory", ScopeRole)
	b.WriteString("</memory>")
	return strings.TrimSpace(b.String())
}

func renderThinIndexSection(refs []ThinIndexEntryRef, maxBytes int) string {
	var b strings.Builder
	b.WriteString("<memory mode=\"thin-index\">\n")
	b.WriteString("Long-term memory is indexed below. Read full entries on demand via read/resources on `memory://user`, `memory://project`, `memory://role`, or `memory://<scope>/<id>[:start-end]`.\n\n")
	const notice = "\n(%d additional entries omitted above and available via `memory://`. This index is partial — do not assume a user preference, constraint, or past decision is absent; search or read `memory://` before guessing.)\n"
	const end = "</memory>"
	// 仅在完整索引超预算时回退到能容纳召回提示的最后一条，避免预留提示反而挤掉完整索引。
	reserve := len(fmt.Sprintf(notice, len(refs))) + len(end)
	cutoff := b.Len()
	omitted := len(refs)
	for i, r := range refs {
		fmt.Fprintf(&b, "- `%s` (%s, %s): %s\n", r.URI, r.Kind, r.Ownership.String(), r.Preview)
		if maxBytes > 0 && b.Len()+len(end) > maxBytes {
			return b.String()[:cutoff] + fmt.Sprintf(notice, omitted) + end
		}
		if b.Len()+reserve <= maxBytes {
			cutoff = b.Len()
			omitted = len(refs) - i - 1
		}
	}
	b.WriteString(end)
	return b.String()
}
