// visibility.go 实现会话互通可见性隔离（同项目、同 Git CommonDir、同源 SpawnOriginID 连通链）、同源组 BFS 与目标地址解析。
package sessions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

var (
	// ErrEmptyTarget 表示调用方未提供目标会话标识。
	ErrEmptyTarget = errors.New("sessions: target session cannot be empty")
	// ErrTargetNotFound 表示目标会话不存在或不在当前会话的可见隔离范围内。
	ErrTargetNotFound = errors.New("sessions: target session not found or not visible")
	// ErrAmbiguousTarget 表示短名或标题前缀命中了多个可见会话，须改用精确 ID。
	ErrAmbiguousTarget = errors.New("sessions: target session reference is ambiguous")
)

// IsTopLevelVisible 报告会话是否为可参与会话互通的未归档顶层会话（排除已归档、真子会话、历史子会话与插件独立助手）。
func IsTopLevelVisible(s session.Summary) bool {
	if strings.TrimSpace(s.ID) == "" {
		return false
	}
	if s.Archived || s.IsChild() || s.IsSubsession() {
		return false
	}
	return s.SessionKind() == session.SessionKindTop
}

// SpawnName 返回派生会话设置的短名（如 "worker-a"），未设置时返回空串。
func SpawnName(s session.Summary) string {
	if s.SpawnedFromMeta == nil {
		return ""
	}
	return strings.TrimSpace(s.SpawnedFromMeta.Name)
}

// SessionLabel 返回会话面向人类与模型的首选展示称呼（优先短名，其次标题，最后回退会话 ID）。
func SessionLabel(s session.Summary) string {
	if name := SpawnName(s); name != "" {
		return name
	}
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	return strings.TrimSpace(s.ID)
}

// SessionAddress 格式化会话地址为 `name [ref]`（ref 为完整会话 ID，确保可直接回填且零歧义）。
func SessionAddress(s session.Summary) string {
	label := SessionLabel(s)
	id := strings.TrimSpace(s.ID)
	if id == "" {
		return label
	}
	if label == "" || label == id {
		return fmt.Sprintf("[%s]", id)
	}
	return fmt.Sprintf("%s [%s]", label, id)
}

// LinkedGroup 沿 SpawnOriginID 双向 BFS 找出 self 所在的同源未归档顶层会话连通组，按 CreatedAt 升序稳定排序（同值按 ID 升序）。
func LinkedGroup(self session.Summary, all []session.Summary) []session.Summary {
	if !IsTopLevelVisible(self) {
		return nil
	}
	byID := make(map[string]session.Summary, len(all)+1)
	for _, s := range all {
		if !IsTopLevelVisible(s) {
			continue
		}
		byID[s.ID] = s
	}
	byID[self.ID] = self

	adj := make(map[string][]string, len(byID))
	for id, s := range byID {
		origin := s.SpawnOriginID()
		if origin == "" || origin == id {
			continue
		}
		if _, ok := byID[origin]; !ok {
			continue
		}
		adj[id] = append(adj[id], origin)
		adj[origin] = append(adj[origin], id)
	}

	visited := map[string]bool{self.ID: true}
	queue := []string{self.ID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if visited[nxt] {
				continue
			}
			visited[nxt] = true
			queue = append(queue, nxt)
		}
	}

	group := make([]session.Summary, 0, len(visited))
	for id := range visited {
		group = append(group, byID[id])
	}
	slices.SortStableFunc(group, func(a, b session.Summary) int {
		if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return group
}

// VisiblePeers 返回对 self 可见的所有其他未归档顶层会话（不含 self 本身）。
// 满足以下任一条件即可见：① 同非空 ProjectID；② 同 Git CommonDir（覆盖主仓/worktree/子目录）；③ 属于同一 SpawnOriginID 连通链。
// 散聊或主目录无项目且无共同 Git 仓库的会话互相严格不可见。
func VisiblePeers(ctx context.Context, self session.Summary, all []session.Summary, commonDirFn CommonDirFunc) []session.Summary {
	if !IsTopLevelVisible(self) {
		return nil
	}
	if commonDirFn == nil {
		commonDirFn = gitutil.CommonDir
	}

	linked := LinkedGroup(self, all)
	linkedSet := make(map[string]bool, len(linked))
	for _, s := range linked {
		if s.ID != self.ID {
			linkedSet[s.ID] = true
		}
	}

	selfProject := strings.TrimSpace(self.ProjectID)
	dirCache := map[string]string{}
	resolveCommon := func(rawCWD string) string {
		cwd := strings.TrimSpace(rawCWD)
		if cwd == "" {
			return ""
		}
		key := filepath.Clean(cwd)
		if cached, ok := dirCache[key]; ok {
			return cached
		}
		common, err := commonDirFn(ctx, cwd)
		if err != nil {
			dirCache[key] = ""
			return ""
		}
		norm := normalizeCommonDir(common)
		dirCache[key] = norm
		return norm
	}

	selfCommon := resolveCommon(self.CWD)
	seen := make(map[string]bool, len(all))
	var out []session.Summary

	for _, cand := range all {
		if cand.ID == self.ID || seen[cand.ID] || !IsTopLevelVisible(cand) {
			continue
		}
		seen[cand.ID] = true

		visible := linkedSet[cand.ID]
		if !visible && selfProject != "" && strings.TrimSpace(cand.ProjectID) == selfProject {
			visible = true
		}
		if !visible && selfCommon != "" {
			if peerCommon := resolveCommon(cand.CWD); peerCommon != "" && sameCommonDir(selfCommon, peerCommon) {
				visible = true
			}
		}
		if visible {
			out = append(out, cand)
		}
	}

	slices.SortStableFunc(out, func(a, b session.Summary) int {
		al, bl := linkedSet[a.ID], linkedSet[b.ID]
		if al != bl {
			if al {
				return -1
			}
			return 1
		}
		if al {
			if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		}
		if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
			return c
		}
		if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// ResolveTarget 在可见会话集合中解析目标会话：
// 按顺序支持精确 ID（含 `name [id]` 括号内 ID）、短名 SpawnedFromMeta.Name、精确标题、唯一标题前缀与唯一 ID 前缀；
// 命中多个候选时返回携带全部候选地址的清晰歧义错误。
func ResolveTarget(to string, visible []session.Summary) (session.Summary, error) {
	query := strings.TrimSpace(to)
	if query == "" {
		return session.Summary{}, ErrEmptyTarget
	}

	// 1. 精确 ID 或 `name [id]` 中的括号 ID 匹配。
	bracketID := extractBracketRef(query)
	for _, s := range visible {
		if s.ID == query || (bracketID != "" && s.ID == bracketID) {
			return s, nil
		}
	}

	// 2. 短名精确匹配（大小写不敏感）。
	var nameHits []session.Summary
	for _, s := range visible {
		if name := SpawnName(s); name != "" && strings.EqualFold(name, query) {
			nameHits = append(nameHits, s)
		}
	}
	if len(nameHits) == 1 {
		return nameHits[0], nil
	}
	if len(nameHits) > 1 {
		return session.Summary{}, ambiguousError(query, nameHits)
	}

	// 3. 精确标题匹配（大小写不敏感）。
	var exactTitleHits []session.Summary
	for _, s := range visible {
		if title := strings.TrimSpace(s.Title); title != "" && strings.EqualFold(title, query) {
			exactTitleHits = append(exactTitleHits, s)
		}
	}
	if len(exactTitleHits) == 1 {
		return exactTitleHits[0], nil
	}
	if len(exactTitleHits) > 1 {
		return session.Summary{}, ambiguousError(query, exactTitleHits)
	}

	// 4. 唯一标题前缀或短名前缀匹配（大小写不敏感）。
	lowerQ := strings.ToLower(query)
	var prefixHits []session.Summary
	for _, s := range visible {
		title := strings.ToLower(strings.TrimSpace(s.Title))
		name := strings.ToLower(SpawnName(s))
		if (title != "" && strings.HasPrefix(title, lowerQ)) || (name != "" && strings.HasPrefix(name, lowerQ)) {
			prefixHits = append(prefixHits, s)
		}
	}
	if len(prefixHits) == 1 {
		return prefixHits[0], nil
	}
	if len(prefixHits) > 1 {
		return session.Summary{}, ambiguousError(query, prefixHits)
	}

	// 5. 至少 4 字符时支持唯一 ID 前缀匹配。
	if len(query) >= 4 {
		var idHits []session.Summary
		for _, s := range visible {
			if strings.HasPrefix(s.ID, query) {
				idHits = append(idHits, s)
			}
		}
		if len(idHits) == 1 {
			return idHits[0], nil
		}
		if len(idHits) > 1 {
			return session.Summary{}, ambiguousError(query, idHits)
		}
	}

	return session.Summary{}, fmt.Errorf("%w: %q (visible peers: %d)", ErrTargetNotFound, query, len(visible))
}

func extractBracketRef(raw string) string {
	if !strings.HasSuffix(raw, "]") {
		return ""
	}
	idx := strings.LastIndexByte(raw, '[')
	if idx < 0 || idx+1 >= len(raw)-1 {
		return ""
	}
	return strings.TrimSpace(raw[idx+1 : len(raw)-1])
}

func ambiguousError(query string, candidates []session.Summary) error {
	labels := make([]string, 0, len(candidates))
	for _, c := range candidates {
		labels = append(labels, SessionAddress(c))
	}
	return fmt.Errorf("%w: %q matched %d sessions (%s); specify exact session id", ErrAmbiguousTarget, query, len(candidates), strings.Join(labels, ", "))
}

func normalizeCommonDir(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

func sameCommonDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
