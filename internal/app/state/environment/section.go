// section.go 定义环境卡片分区位置、内置分区标识、渲染快照及纯计算排序/过滤/提醒聚合函数。
package environment

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// Place 表示环境卡片内分区的垂直落位区域，顺序固定为 head → vcs → background → output → foot。
type Place string

const (
	PlaceHead       Place = "head"
	PlaceVCS        Place = "vcs"
	PlaceBackground Place = "background"
	PlaceOutput     Place = "output"
	PlaceFoot       Place = "foot"
)

// SectionID 唯一标识环境卡片内的一个独立分区，用于显隐偏好、折叠记忆与右键菜单目录。
type SectionID string

const (
	SectionOpenIn     SectionID = "openIn"
	SectionGitBranch  SectionID = "git/branch"
	SectionGitActions SectionID = "git/actions"
	SectionPlans      SectionID = "plans"
	SectionReferences SectionID = "references"
)

// SectionMeta 描述右键「显示哪些内容」菜单中的单条分区元信息。
type SectionMeta struct {
	ID    SectionID
	Place Place
	Order int
	Label string
}

// SectionSnapshot 汇总单帧渲染期某一个环境分区的展示元信息、状态信号与渲染闭包。
type SectionSnapshot struct {
	ID         SectionID
	Place      Place
	Order      int
	Label      string
	ShowCount  bool
	ItemCount  int
	HasContent bool
	Running    bool
	Attention  string
	Render     func(c *ui.Context, p theme.Palette)
}

func placeRank(place Place) int {
	switch place {
	case PlaceHead:
		return 0
	case PlaceVCS:
		return 1
	case PlaceBackground:
		return 2
	case PlaceOutput:
		return 3
	case PlaceFoot:
		return 4
	default:
		return 5
	}
}

// SortSections 按 Place 固定顺序与同区 Order 升序返回新的分区切片副本，不修改入参。
func SortSections(sections []SectionSnapshot) []SectionSnapshot {
	if len(sections) == 0 {
		return nil
	}
	out := make([]SectionSnapshot, len(sections))
	copy(out, sections)
	slices.SortStableFunc(out, func(a, b SectionSnapshot) int {
		if c := cmp.Compare(placeRank(a.Place), placeRank(b.Place)); c != 0 {
			return c
		}
		return cmp.Compare(a.Order, b.Order)
	})
	return out
}

// VisibleSectionsByPlace 返回指定 Place 下未被隐藏且有实际内容的分区，按 Order 稳定升序排列。
func VisibleSectionsByPlace(prefs Prefs, sections []SectionSnapshot, place Place) []SectionSnapshot {
	if len(sections) == 0 {
		return nil
	}
	out := make([]SectionSnapshot, 0, len(sections))
	for _, sec := range sections {
		if sec.Place != place || !sec.HasContent || prefs.IsHidden(sec.ID) {
			continue
		}
		out = append(out, sec)
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortStableFunc(out, func(a, b SectionSnapshot) int {
		return cmp.Compare(a.Order, b.Order)
	})
	return out
}

// CollectAttention 按排序顺序收集未隐藏分区的顶栏提醒短语，自动忽略已隐藏分区与空白文案。
func CollectAttention(prefs Prefs, sections []SectionSnapshot) []string {
	sorted := SortSections(sections)
	if len(sorted) == 0 {
		return nil
	}
	out := make([]string, 0, len(sorted))
	for _, sec := range sorted {
		if prefs.IsHidden(sec.ID) {
			continue
		}
		if note := strings.TrimSpace(sec.Attention); note != "" {
			out = append(out, note)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MenuCatalog 按卡片分区顺序提取右键「显示哪些内容」菜单目录并按 ID 去重。
func MenuCatalog(sections []SectionSnapshot) []SectionMeta {
	sorted := SortSections(sections)
	if len(sorted) == 0 {
		return nil
	}
	seen := make(map[SectionID]struct{}, len(sorted))
	out := make([]SectionMeta, 0, len(sorted))
	for _, sec := range sorted {
		if sec.ID == "" {
			continue
		}
		if _, exists := seen[sec.ID]; exists {
			continue
		}
		seen[sec.ID] = struct{}{}
		out = append(out, SectionMeta{
			ID:    sec.ID,
			Place: sec.Place,
			Order: sec.Order,
			Label: sec.Label,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// HasAnyVisibleContent 判断当前偏好下是否至少存在一个未隐藏且有内容的分区；
// 返回 false 时卡片展示空态并露出「选择显示的内容」恢复入口。
func HasAnyVisibleContent(prefs Prefs, sections []SectionSnapshot) bool {
	for _, sec := range sections {
		if sec.HasContent && !prefs.IsHidden(sec.ID) {
			return true
		}
	}
	return false
}

// CardSurfaceColor 计算环境卡片的实底表面色（55% Float + 45% Shell），
// 对齐 Electron 版 color-mix(in srgb, var(--plume-float) 55%, var(--plume-shell))。
func CardSurfaceColor(p theme.Palette) ui.Color {
	return p.Float.Mix(p.Shell, 0.45)
}
