// sidebar_shortcuts.go 定义侧栏顶部自定义快捷功能 ID 常量、默认列表及纯函数增删排序逻辑。
package prefs

import (
	"slices"
	"strings"
)

const (
	// SidebarShortcutExtensions 是侧栏「插件市场 / 扩展」快捷入口的固定标识。
	SidebarShortcutExtensions = "extensions"
	// SidebarShortcutScheduled 是内置定时任务独立页的默认快捷标识。
	SidebarShortcutScheduled = "scheduled"
	// SidebarShortcutGallery 是内置画廊独立页的默认快捷标识。
	SidebarShortcutGallery = "gallery"
)

// DefaultSidebarShortcuts 返回未自定义时「新对话」下方默认展示的 3 个高频功能入口顺序。
func DefaultSidebarShortcuts() []string {
	return []string{
		SidebarShortcutExtensions,
		SidebarShortcutScheduled,
		SidebarShortcutGallery,
	}
}

func normalizeShortcutIDs(ids []string) []string {
	if len(ids) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// ResolvedSidebarShortcuts 返回生效的侧栏快捷入口 ID 顺序：
// nil 表示从未自定义（自动采用默认集合），非 nil 空切片表示用户主动全部移出。
func (p Preferences) ResolvedSidebarShortcuts() []string {
	if p.SidebarShortcuts == nil {
		return DefaultSidebarShortcuts()
	}
	return normalizeShortcutIDs(*p.SidebarShortcuts)
}

// HasCustomSidebarShortcuts 报告用户是否偏离了默认侧栏快捷集合（用于决定是否展示「恢复默认」）。
func (p Preferences) HasCustomSidebarShortcuts() bool {
	if p.SidebarShortcuts == nil {
		return false
	}
	return !slices.Equal(normalizeShortcutIDs(*p.SidebarShortcuts), DefaultSidebarShortcuts())
}

// IsSidebarShortcutPinned 返回指定功能 ID 当前是否已固定在侧栏顶部。
func (p Preferences) IsSidebarShortcutPinned(id string) bool {
	target := strings.TrimSpace(id)
	if target == "" {
		return false
	}
	return slices.Contains(p.ResolvedSidebarShortcuts(), target)
}

// SetSidebarShortcuts 显式保存一组自定义快捷入口 ID 顺序（空切片会持久化为空而非回退默认）。
func (p *Preferences) SetSidebarShortcuts(ids []string) {
	if p == nil {
		return
	}
	next := normalizeShortcutIDs(ids)
	p.SidebarShortcuts = &next
}

// ToggleSidebarShortcut 切换指定功能在侧栏顶部的固定状态，返回切换后的最新固定态。
func (p *Preferences) ToggleSidebarShortcut(id string) bool {
	if p == nil {
		return false
	}
	target := strings.TrimSpace(id)
	if target == "" {
		return false
	}
	cur := p.ResolvedSidebarShortcuts()
	if idx := slices.Index(cur, target); idx >= 0 {
		next := append(cur[:idx:idx], cur[idx+1:]...)
		p.SetSidebarShortcuts(next)
		return false
	}
	next := append(cur, target)
	p.SetSidebarShortcuts(next)
	return true
}

// MoveSidebarShortcut 将可见有序快捷入口列表中下标 from 处的条目拖动至下标 to，并同步写回偏好顺序。
func (p *Preferences) MoveSidebarShortcut(visibleIDs []string, from, to int) bool {
	if p == nil || from == to || from < 0 || to < 0 || from >= len(visibleIDs) || to >= len(visibleIDs) {
		return false
	}
	reordered := make([]string, len(visibleIDs))
	copy(reordered, visibleIDs)
	moved := reordered[from]
	reordered = append(reordered[:from], reordered[from+1:]...)
	reordered = append(reordered[:to], append([]string{moved}, reordered[to:]...)...)

	// 保留当前被停用而暂不可见的已固定项，使重新启用插件时仍记得原固定状态。
	cur := p.ResolvedSidebarShortcuts()
	inVisible := make(map[string]struct{}, len(reordered))
	for _, id := range reordered {
		inVisible[id] = struct{}{}
	}
	for _, id := range cur {
		if _, ok := inVisible[id]; !ok {
			reordered = append(reordered, id)
		}
	}
	p.SetSidebarShortcuts(reordered)
	return true
}

// ResetSidebarShortcuts 恢复默认侧栏快捷入口集合。
func (p *Preferences) ResetSidebarShortcuts() {
	if p == nil {
		return
	}
	p.SidebarShortcuts = nil
}
