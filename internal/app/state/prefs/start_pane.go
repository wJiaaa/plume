// start_pane.go 定义右侧面板「开始」页动态分区的显隐偏好持久化模型与纯值切换辅助函数。
package prefs

import "strings"

// StartPanePrefs 持久化右侧面板「开始」页自定义分区的显隐偏好。
// 采用隐藏列表（HiddenSections）而非白名单，确保默认全部 11 个分区勾选可见，且新增分区自动默认启用。
type StartPanePrefs struct {
	HiddenSections []string `json:"hiddenSections,omitempty"`
}

// Normalized 返回清洗去重后的新 StartPanePrefs 副本，不修改原切片。
func (sp StartPanePrefs) Normalized() StartPanePrefs {
	if len(sp.HiddenSections) == 0 {
		return StartPanePrefs{}
	}
	seen := make(map[string]struct{}, len(sp.HiddenSections))
	out := make([]string, 0, len(sp.HiddenSections))
	for _, raw := range sp.HiddenSections {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return StartPanePrefs{}
	}
	return StartPanePrefs{HiddenSections: out}
}

// IsSectionHidden 判断指定开始页分区是否被用户手动隐藏。
func (sp StartPanePrefs) IsSectionHidden(sectionID string) bool {
	target := strings.TrimSpace(sectionID)
	if target == "" {
		return false
	}
	for _, raw := range sp.HiddenSections {
		if strings.TrimSpace(raw) == target {
			return true
		}
	}
	return false
}

// ToggleSectionHidden 切换指定开始页分区的隐藏状态并返回规范化新副本，绝不修改原切片。
func (sp StartPanePrefs) ToggleSectionHidden(sectionID string) StartPanePrefs {
	target := strings.TrimSpace(sectionID)
	norm := sp.Normalized()
	if target == "" {
		return norm
	}
	found := false
	for _, cur := range norm.HiddenSections {
		if cur == target {
			found = true
			break
		}
	}
	if !found {
		next := make([]string, len(norm.HiddenSections)+1)
		copy(next, norm.HiddenSections)
		next[len(norm.HiddenSections)] = target
		return StartPanePrefs{HiddenSections: next}
	}
	next := make([]string, 0, len(norm.HiddenSections)-1)
	for _, cur := range norm.HiddenSections {
		if cur != target {
			next = append(next, cur)
		}
	}
	if len(next) == 0 {
		return StartPanePrefs{}
	}
	return StartPanePrefs{HiddenSections: next}
}

// ShowAllSections 返回清空隐藏列表的新 StartPanePrefs（全部恢复可见）。
func (sp StartPanePrefs) ShowAllSections() StartPanePrefs {
	return StartPanePrefs{}
}

// HiddenCount 返回当前隐藏分区的去重数量。
func (sp StartPanePrefs) HiddenCount() int {
	return len(sp.Normalized().HiddenSections)
}

// StartPanePrefs 返回归一化后的右侧面板开始页分区偏好配置。
func (p Preferences) StartPanePrefs() StartPanePrefs {
	if p.StartPane == nil {
		return StartPanePrefs{}
	}
	return p.StartPane.Normalized()
}
