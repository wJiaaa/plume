// skills_search.go 提供 `@`/`$` 技能模糊搜索索引（生成 `$名` 插入文本）。
package skills

import (
	"sort"
	"strings"
)

// SearchHit 表示 `@` 或 `$` 触发补全时匹配到的一条技能候选项。
type SearchHit struct {
	Skill       Skill
	InsertText  string // 统一生成 `$<name>` 供输入框插入
	DisplayName string
	Score       int // 越小越靠前：0 精确 > 1 前缀 > 2 连字符段前缀 > 3 包含 > 4 模糊子序列 > 5 描述包含
}

// SearchIndex 对一组已启用技能提供 `@` / `$` 模糊检索与相关性排序。
type SearchIndex struct {
	skills []Skill
}

// NewSearchIndex 从当前启用技能列表构建搜索索引。
func NewSearchIndex(enabledSkills []Skill) *SearchIndex {
	list := make([]Skill, 0, len(enabledSkills))
	for _, s := range enabledSkills {
		if s.Builtin || s.Enabled {
			list = append(list, s)
		}
	}
	return &SearchIndex{skills: list}
}

// Search 按查询词模糊匹配技能，支持空查询返回全部已启用技能（按名称字典序）。
// 返回的每条命中都携带 InsertText = "$<name>"，便于 `@` 弹窗选中后直接插入 `$技能名`。
func (idx *SearchIndex) Search(query string, limit int) []SearchHit {
	if idx == nil || len(idx.skills) == 0 {
		return nil
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	needle = strings.TrimLeft(needle, "@$")

	hits := make([]SearchHit, 0, len(idx.skills))
	for _, s := range idx.skills {
		if needle == "" {
			hits = append(hits, SearchHit{
				Skill:       s,
				InsertText:  "$" + s.Name,
				DisplayName: s.Name,
				Score:       0,
			})
			continue
		}
		score := rankSkillMatch(s, needle)
		if score >= 0 {
			hits = append(hits, SearchHit{
				Skill:       s,
				InsertText:  "$" + s.Name,
				DisplayName: s.Name,
				Score:       score,
			})
		}
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score < hits[j].Score
		}
		return hits[i].Skill.Name < hits[j].Skill.Name
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func rankSkillMatch(s Skill, needle string) int {
	name := strings.ToLower(s.Name)
	if name == needle {
		return 0
	}
	if strings.HasPrefix(name, needle) {
		return 1
	}
	for _, seg := range strings.Split(name, "-") {
		if strings.HasPrefix(seg, needle) {
			return 2
		}
	}
	if strings.Contains(name, needle) {
		return 3
	}
	if isSubsequence(needle, name) {
		return 4
	}
	if strings.Contains(strings.ToLower(s.Description), needle) {
		return 5
	}
	return -1
}

func isSubsequence(needle, haystack string) bool {
	nr := []rune(needle)
	hr := []rune(haystack)
	if len(nr) == 0 {
		return true
	}
	ni := 0
	for _, ch := range hr {
		if ch == nr[ni] {
			ni++
			if ni == len(nr) {
				return true
			}
		}
	}
	return false
}
