// prefs.go 定义环境卡片的持久化偏好（展开态、隐藏分区与收起分组）及纯函数切换辅助方法。
// 所有辅助方法均不修改原切片，确保状态更新可预测、可安全持久化。
package environment

import "strings"

// Prefs 记录环境卡片的展开开关、用户隐藏的分区列表与收起的分组列表。
type Prefs struct {
	Open      bool     `json:"open"`
	Hidden    []string `json:"hidden,omitempty"`
	Collapsed []string `json:"collapsed,omitempty"`
}

// Normalized 返回清洗后的新 Prefs 副本：去除空串与首尾空白，并按首次出现顺序稳定去重。
func (p Prefs) Normalized() Prefs {
	return Prefs{
		Open:      p.Open,
		Hidden:    dedupeStrings(p.Hidden),
		Collapsed: dedupeStrings(p.Collapsed),
	}
}

// IsHidden 判断指定分区是否处于隐藏状态。
func (p Prefs) IsHidden(id SectionID) bool {
	return containsString(p.Hidden, strings.TrimSpace(string(id)))
}

// ToggleHidden 切换指定分区的隐藏状态并返回规范化的新 Prefs，绝不修改原切片。
func (p Prefs) ToggleHidden(id SectionID) Prefs {
	out := p.Normalized()
	out.Hidden = toggleString(out.Hidden, strings.TrimSpace(string(id)))
	return out
}

// IsCollapsed 判断指定分组是否处于收起状态。
func (p Prefs) IsCollapsed(id SectionID) bool {
	return containsString(p.Collapsed, strings.TrimSpace(string(id)))
}

// ToggleCollapsed 切换指定分组的收起状态并返回规范化的新 Prefs，绝不修改原切片。
func (p Prefs) ToggleCollapsed(id SectionID) Prefs {
	out := p.Normalized()
	out.Collapsed = toggleString(out.Collapsed, strings.TrimSpace(string(id)))
	return out
}

func dedupeStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(src))
	out := make([]string, 0, len(src))
	for _, raw := range src {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, exists := seen[s]; exists {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func containsString(list []string, target string) bool {
	if target == "" {
		return false
	}
	for _, raw := range list {
		if strings.TrimSpace(raw) == target {
			return true
		}
	}
	return false
}

func toggleString(list []string, target string) []string {
	if target == "" {
		return list
	}
	found := false
	for _, s := range list {
		if s == target {
			found = true
			break
		}
	}
	if !found {
		next := make([]string, len(list)+1)
		copy(next, list)
		next[len(list)] = target
		return next
	}
	next := make([]string, 0, len(list)-1)
	for _, s := range list {
		if s != target {
			next = append(next, s)
		}
	}
	if len(next) == 0 {
		return nil
	}
	return next
}
