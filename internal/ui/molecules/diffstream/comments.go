// comments.go 实现按仓库 root 隔离的 Diff 行/段级评论内存存储、rowKey 防漂移重定位与动态反引号围栏 Prompt 拼接。
package diffstream

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// CommentSide 标识评论锚定在改动前（旧侧 -）还是改动后（新侧 +）。
type CommentSide uint8

const (
	// CommentSideOld 表示改动前（旧版本）行号侧，前缀 "-"。
	CommentSideOld CommentSide = iota
	// CommentSideNew 表示改动后（新版本）行号侧，前缀 "+"。
	CommentSideNew
)

// Prefix 返回该侧在 rowKey 与 diff 块中的单字符前缀（"-" 或 "+"）。
func (s CommentSide) Prefix() string {
	if s == CommentSideOld {
		return "-"
	}
	return "+"
}

// DiffComment 描述用户在某个文件某一段 Diff 行上留下的单条评审评论。
type DiffComment struct {
	ID         string
	Path       string
	Side       CommentSide
	StartLine  int      // 1-based 闭区间起始行
	EndLine    int      // 1-based 闭区间结束行（≥ StartLine）
	AnchorKey  string   // path\0(-old|+new)\0text 防漂移锚点键
	AnchorText string   // 锚点行原文（EndLine 对应文本，用于重定位比对）
	Excerpt    []string // 选中行带 diff 前缀（-/+/空格）的原文摘录
	Body       string   // 用户输入的评论正文
	Stale      bool     // 刷新后未能在最新文本中找到匹配锚点行
}

// BuildRowKey 构造防漂移锚点键：path\0(-old|+new)\0text。
func BuildRowKey(path string, side CommentSide, line1Based int, lineText string) string {
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	return cleanPath + "\x00" + side.Prefix() + strconv.Itoa(line1Based) + "\x00" + lineText
}

// LineRangeLabel 返回适合界面标签的紧凑行号范围文案（如 L12 或 L12-15）。
func (c DiffComment) LineRangeLabel() string {
	if c.StartLine <= 0 {
		return ""
	}
	if c.EndLine <= c.StartLine {
		return fmt.Sprintf("L%d", c.StartLine)
	}
	return fmt.Sprintf("L%d-%d", c.StartLine, c.EndLine)
}

// CommentStore 按仓库根目录隔离管理内存态 Diff 评论，支持确定性排序、文件级修订计数与刷新后防漂移重定位。
type CommentStore struct {
	mu           sync.RWMutex
	nextSeq      int64
	seqRev       uint64
	byRepo       map[string][]DiffComment
	repoClearRev map[string]uint64
	fileRev      map[string]map[string]uint64
}

// NewCommentStore 构造一个新的内存 Diff 评论仓库。
func NewCommentStore() *CommentStore {
	return &CommentStore{
		byRepo:       map[string][]DiffComment{},
		repoClearRev: map[string]uint64{},
		fileRev:      map[string]map[string]uint64{},
	}
}

func (s *CommentStore) bumpFileRevLocked(repoKey, cleanPath string) {
	s.seqRev++
	if s.fileRev == nil {
		s.fileRev = map[string]map[string]uint64{}
	}
	perFile := s.fileRev[repoKey]
	if perFile == nil {
		perFile = map[string]uint64{}
		s.fileRev[repoKey] = perFile
	}
	perFile[cleanPath] = s.seqRev
}

func normalizeRepoKey(repoRoot string) string {
	trimmed := strings.TrimSpace(repoRoot)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

// Add 向指定仓库追加一条评论（自动归一化行号区间并补齐 ID 与 AnchorKey）。
func (s *CommentStore) Add(repoRoot string, c DiffComment) DiffComment {
	key := normalizeRepoKey(repoRoot)
	if key == "" {
		return DiffComment{}
	}
	c.Path = filepath.ToSlash(strings.TrimSpace(c.Path))
	c.Body = strings.TrimSpace(c.Body)
	if c.Path == "" || c.Body == "" {
		return DiffComment{}
	}
	if c.StartLine < 1 {
		c.StartLine = 1
	}
	if c.EndLine < c.StartLine {
		c.EndLine = c.StartLine
	}
	if c.AnchorKey == "" {
		c.AnchorKey = BuildRowKey(c.Path, c.Side, c.EndLine, c.AnchorText)
	}
	c.Excerpt = append([]string(nil), c.Excerpt...)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byRepo == nil {
		s.byRepo = map[string][]DiffComment{}
	}
	s.nextSeq++
	if c.ID == "" {
		c.ID = fmt.Sprintf("dc-%d", s.nextSeq)
	}
	s.byRepo[key] = append(s.byRepo[key], c)
	s.bumpFileRevLocked(key, c.Path)
	return c
}

// Update 更新指定仓库中指定 ID 评论的正文，返回是否命中更新。
func (s *CommentStore) Update(repoRoot, id, body string) bool {
	key := normalizeRepoKey(repoRoot)
	trimmed := strings.TrimSpace(body)
	if key == "" || id == "" || trimmed == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	for i := range list {
		if list[i].ID == id {
			list[i].Body = trimmed
			s.bumpFileRevLocked(key, list[i].Path)
			return true
		}
	}
	return false
}

// Delete 删除指定仓库中指定 ID 的评论，返回是否删除成功。
func (s *CommentStore) Delete(repoRoot, id string) bool {
	key := normalizeRepoKey(repoRoot)
	if key == "" || id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	for i := range list {
		if list[i].ID == id {
			delPath := list[i].Path
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(s.byRepo, key)
			} else {
				s.byRepo[key] = list
			}
			s.bumpFileRevLocked(key, delPath)
			return true
		}
	}
	return false
}

// DeleteForFile 删除指定仓库中指定路径的全部评论，返回被删除的条数。
func (s *CommentStore) DeleteForFile(repoRoot, path string) int {
	key := normalizeRepoKey(repoRoot)
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	if key == "" || cleanPath == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	if len(list) == 0 {
		return 0
	}
	kept := list[:0]
	removed := 0
	for _, cm := range list {
		if cm.Path == cleanPath {
			removed++
			continue
		}
		kept = append(kept, cm)
	}
	if removed == 0 {
		return 0
	}
	if len(kept) == 0 {
		delete(s.byRepo, key)
	} else {
		s.byRepo[key] = kept
	}
	s.bumpFileRevLocked(key, cleanPath)
	return removed
}

// DeleteByPrefix 删除指定仓库中路径匹配给定前缀的全部评论，返回被删除的条数。
func (s *CommentStore) DeleteByPrefix(repoRoot, prefix string) int {
	key := normalizeRepoKey(repoRoot)
	if key == "" || prefix == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	if len(list) == 0 {
		return 0
	}
	kept := list[:0]
	removed := 0
	for _, cm := range list {
		if strings.HasPrefix(cm.Path, prefix) {
			removed++
			s.bumpFileRevLocked(key, cm.Path)
			continue
		}
		kept = append(kept, cm)
	}
	if removed == 0 {
		return 0
	}
	if len(kept) == 0 {
		delete(s.byRepo, key)
	} else {
		s.byRepo[key] = kept
	}
	return removed
}

// MoveFile 将指定仓库中 fromPath 下的评论迁移到 toPath，并同步更新防漂移 AnchorKey。
func (s *CommentStore) MoveFile(repoRoot, fromPath, toPath string) int {
	key := normalizeRepoKey(repoRoot)
	src := filepath.ToSlash(strings.TrimSpace(fromPath))
	dst := filepath.ToSlash(strings.TrimSpace(toPath))
	if key == "" || src == "" || dst == "" || src == dst {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	moved := 0
	for i := range list {
		if list[i].Path != src {
			continue
		}
		list[i].Path = dst
		list[i].AnchorKey = BuildRowKey(dst, list[i].Side, list[i].EndLine, list[i].AnchorText)
		moved++
	}
	if moved > 0 {
		s.bumpFileRevLocked(key, src)
		s.bumpFileRevLocked(key, dst)
	}
	return moved
}

// MoveByPrefix 将指定仓库中路径带 fromPrefix 的评论批量迁移为 toPrefix（fromPrefix 为空时迁移未带目标前缀的评论）。
func (s *CommentStore) MoveByPrefix(repoRoot, fromPrefix, toPrefix string) int {
	key := normalizeRepoKey(repoRoot)
	if key == "" || toPrefix == "" || fromPrefix == toPrefix {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	moved := 0
	for i := range list {
		oldPath := list[i].Path
		var tail string
		if fromPrefix != "" {
			var ok bool
			tail, ok = strings.CutPrefix(oldPath, fromPrefix)
			if !ok {
				continue
			}
		} else {
			if strings.HasPrefix(oldPath, toPrefix) {
				continue
			}
			tail = oldPath
		}
		newPath := toPrefix + tail
		list[i].Path = newPath
		list[i].AnchorKey = BuildRowKey(newPath, list[i].Side, list[i].EndLine, list[i].AnchorText)
		s.bumpFileRevLocked(key, oldPath)
		s.bumpFileRevLocked(key, newPath)
		moved++
	}
	return moved
}

// Clear 清空指定仓库的全部内存评论。
func (s *CommentStore) Clear(repoRoot string) {
	key := normalizeRepoKey(repoRoot)
	if key == "" {
		return
	}
	s.mu.Lock()
	delete(s.byRepo, key)
	if s.fileRev != nil {
		delete(s.fileRev, key)
	}
	s.seqRev++
	if s.repoClearRev == nil {
		s.repoClearRev = map[string]uint64{}
	}
	s.repoClearRev[key] = s.seqRev
	s.mu.Unlock()
}

// FileRev 返回指定仓库内单个文件的评论修订号（O(1)、零分配），供视图按文件精准感知评论变更。
func (s *CommentStore) FileRev(repoRoot, path string) uint64 {
	key := normalizeRepoKey(repoRoot)
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	if key == "" || cleanPath == "" {
		return 0
	}
	s.mu.RLock()
	rev := s.repoClearRev[key]
	if perFile := s.fileRev[key]; perFile != nil {
		if fr := perFile[cleanPath]; fr > rev {
			rev = fr
		}
	}
	s.mu.RUnlock()
	return rev
}

// Count 返回指定仓库当前的评论总数。
func (s *CommentStore) Count(repoRoot string) int {
	key := normalizeRepoKey(repoRoot)
	if key == "" {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byRepo[key])
}

// List 返回指定仓库全部评论的确定性排序快照（Path 升序 -> StartLine -> EndLine -> Side -> ID）。
func (s *CommentStore) List(repoRoot string) []DiffComment {
	key := normalizeRepoKey(repoRoot)
	if key == "" {
		return nil
	}
	s.mu.RLock()
	raw := s.byRepo[key]
	if len(raw) == 0 {
		s.mu.RUnlock()
		return nil
	}
	out := make([]DiffComment, len(raw))
	for i := range raw {
		out[i] = raw[i]
		out[i].Excerpt = append([]string(nil), raw[i].Excerpt...)
	}
	s.mu.RUnlock()
	sortDiffComments(out)
	return out
}

// ListForFile 返回指定仓库下单个文件的已排序评论列表。
func (s *CommentStore) ListForFile(repoRoot, path string) []DiffComment {
	key := normalizeRepoKey(repoRoot)
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	if key == "" || cleanPath == "" {
		return nil
	}
	s.mu.RLock()
	raw := s.byRepo[key]
	if len(raw) == 0 {
		s.mu.RUnlock()
		return nil
	}
	matched := 0
	for i := range raw {
		if raw[i].Path == cleanPath {
			matched++
		}
	}
	if matched == 0 {
		s.mu.RUnlock()
		return nil
	}
	out := make([]DiffComment, 0, matched)
	for i := range raw {
		if raw[i].Path != cleanPath {
			continue
		}
		cp := raw[i]
		if len(raw[i].Excerpt) > 0 {
			cp.Excerpt = append([]string(nil), raw[i].Excerpt...)
		} else {
			cp.Excerpt = nil
		}
		out = append(out, cp)
	}
	s.mu.RUnlock()
	if len(out) > 1 {
		sortDiffComments(out)
	}
	return out
}

// ReconcileFile 在文件 Diff 重新加载后按 rowKey 与原文重新锚定该文件全部评论，防止增删行导致行号漂移。
func (s *CommentStore) ReconcileFile(repoRoot, path string, oldLines, newLines []string) {
	key := normalizeRepoKey(repoRoot)
	cleanPath := filepath.ToSlash(strings.TrimSpace(path))
	if key == "" || cleanPath == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byRepo[key]
	changed := false
	for i := range list {
		c := &list[i]
		if c.Path != cleanPath {
			continue
		}
		lines := newLines
		if c.Side == CommentSideOld {
			lines = oldLines
		}
		prevStart := c.StartLine
		prevEnd := c.EndLine
		prevKey := c.AnchorKey
		prevStale := c.Stale
		reconcileSingleComment(c, lines)
		if c.StartLine != prevStart || c.EndLine != prevEnd || c.AnchorKey != prevKey || c.Stale != prevStale {
			changed = true
		}
	}
	if changed {
		s.bumpFileRevLocked(key, cleanPath)
	}
}

func reconcileSingleComment(c *DiffComment, lines []string) {
	if c == nil {
		return
	}
	span := max(0, c.EndLine-c.StartLine)
	if len(lines) == 0 {
		c.Stale = true
		return
	}
	// 1. 精确命中原 rowKey：行号和内容均未漂移。
	if c.EndLine >= 1 && c.EndLine <= len(lines) {
		curText := lines[c.EndLine-1]
		if BuildRowKey(c.Path, c.Side, c.EndLine, curText) == c.AnchorKey {
			c.Stale = false
			return
		}
	}
	// 2. 按锚点行原文就近搜索（优先同时匹配整个选区文本块，次选锚点行最近位置）。
	rawExcerpt := stripExcerptPrefixes(c.Excerpt)
	bestIdx := -1
	bestDist := len(lines) + 1
	bestBlockMatch := false
	targetIdx := c.EndLine - 1
	for idx, text := range lines {
		if text != c.AnchorText {
			continue
		}
		blockMatch := matchesBlockAtEnd(lines, idx, rawExcerpt)
		dist := idx - targetIdx
		if dist < 0 {
			dist = -dist
		}
		if bestIdx < 0 || (blockMatch && !bestBlockMatch) || (blockMatch == bestBlockMatch && dist < bestDist) {
			bestIdx = idx
			bestDist = dist
			bestBlockMatch = blockMatch
		}
	}
	if bestIdx < 0 {
		c.Stale = true
		return
	}
	newEnd := bestIdx + 1
	newStart := max(1, newEnd-span)
	c.StartLine = newStart
	c.EndLine = newEnd
	c.AnchorKey = BuildRowKey(c.Path, c.Side, newEnd, lines[bestIdx])
	c.Stale = false
}

func stripExcerptPrefixes(excerpt []string) []string {
	if len(excerpt) == 0 {
		return nil
	}
	out := make([]string, len(excerpt))
	for i, line := range excerpt {
		if len(line) > 0 && (line[0] == '+' || line[0] == '-' || line[0] == ' ') {
			out[i] = line[1:]
		} else {
			out[i] = line
		}
	}
	return out
}

func matchesBlockAtEnd(lines []string, endIdx int, rawBlock []string) bool {
	if len(rawBlock) == 0 {
		return false
	}
	startIdx := endIdx - len(rawBlock) + 1
	if startIdx < 0 || endIdx >= len(lines) {
		return false
	}
	for i, want := range rawBlock {
		if lines[startIdx+i] != want {
			return false
		}
	}
	return true
}

func sortDiffComments(list []DiffComment) {
	slices.SortStableFunc(list, func(a, b DiffComment) int {
		return cmp.Or(
			cmp.Compare(a.Path, b.Path),
			cmp.Compare(a.StartLine, b.StartLine),
			cmp.Compare(a.EndLine, b.EndLine),
			cmp.Compare(a.Side, b.Side),
			cmp.Compare(a.ID, b.ID),
		)
	})
}

// DynamicCodeFence 计算不会被 excerpt 内容中的反引号提前截断的最小围栏（至少 3 个反引号）。
func DynamicCodeFence(lines []string) string {
	maxRun := 0
	for _, line := range lines {
		run := 0
		for i := 0; i < len(line); i++ {
			if line[i] == '`' {
				run++
				maxRun = max(maxRun, run)
			} else {
				run = 0
			}
		}
	}
	return strings.Repeat("`", max(3, maxRun+1))
}

// FormatCommentsPrompt 将已排序的 Diff 评论列表拼接为发给 Agent 的结构化 Prompt。
// 每条格式：(1) `path:a-b` + 动态反引号围栏 diff 块 + 评论正文，并附带工作区路径。
func FormatCommentsPrompt(repoRoot string, comments []DiffComment) string {
	if len(comments) == 0 {
		return ""
	}
	sorted := make([]DiffComment, len(comments))
	copy(sorted, comments)
	sortDiffComments(sorted)

	var b strings.Builder
	cleanRoot := strings.TrimSpace(repoRoot)
	if cleanRoot != "" {
		b.WriteString("Workspace: `")
		b.WriteString(cleanRoot)
		b.WriteString("`\n\n")
	}
	for i, item := range sorted {
		if i > 0 {
			b.WriteString("\n\n")
		}
		loc := fmt.Sprintf("%s:%d-%d", item.Path, item.StartLine, item.EndLine)
		if item.StartLine == item.EndLine {
			loc = fmt.Sprintf("%s:%d", item.Path, item.StartLine)
		}
		fmt.Fprintf(&b, "(%d) `%s`\n", i+1, loc)
		if len(item.Excerpt) > 0 {
			fence := DynamicCodeFence(item.Excerpt)
			b.WriteString(fence)
			b.WriteString("diff\n")
			for _, line := range item.Excerpt {
				b.WriteString(line)
				b.WriteByte('\n')
			}
			b.WriteString(fence)
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimSpace(item.Body))
	}
	return b.String()
}
