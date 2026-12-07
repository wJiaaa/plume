// contracts_welcome.go 定义欢迎页扩展副标题槽位 WelcomeLineContributor 及其注册表派发方法。
package plugins

import "context"

// WelcomeLineContributor 向新对话欢迎页问候下方贡献异步替换的通用副标题文案（对应外部插件 welcome_line 槽位）。
// 只要有已启用插件实现本接口且 HasWelcomeLine 返回 true，欢迎页先留 1 行空占位防输入框跳动，加载完成后原地淡入。
type WelcomeLineContributor interface {
	HasWelcomeLine() bool
	CurrentWelcomeLine(locale string) (text string, ready bool)
	RefreshWelcomeLine(ctx context.Context, locale string)
}

// WelcomeLineContributors 返回所有已启用的欢迎页副标题贡献者（含内置与外部）。
func (r *Registry) WelcomeLineContributors() []WelcomeLineContributor {
	return collectMergedContributors[WelcomeLineContributor](r, false)
}

// ActiveWelcomeLineContributor 返回首个声明接管欢迎页副标题的已启用插件。
func (r *Registry) ActiveWelcomeLineContributor() WelcomeLineContributor {
	for _, wc := range r.WelcomeLineContributors() {
		if wc.HasWelcomeLine() {
			return wc
		}
	}
	return nil
}

// RailNavSlot 表示侧栏两大自定义导航入口槽位：顶部横向胶囊栏与新对话下方快捷列表。
type RailNavSlot string

const (
	// RailNavSlotTopBar 表示入口一（「新对话」上方横向胶囊图标导航栏）。
	RailNavSlotTopBar RailNavSlot = "top_bar"
	// RailNavSlotShortcutList 表示入口二（「新对话」下方纵向快捷功能列表）。
	RailNavSlotShortcutList RailNavSlot = "shortcut_list"
)

// RailNavPlacement 表示插件页面声明允许挂载的导航入口策略（空值等同 any）。
type RailNavPlacement string

const (
	// RailNavPlacementAny 允许用户自由分配到入口一或入口二（全局互斥不重复）。
	RailNavPlacementAny RailNavPlacement = "any"
	// RailNavPlacementTopBar 唯一入口位置：仅允许出现在入口一（顶部横向胶囊导航栏）。
	RailNavPlacementTopBar RailNavPlacement = "top_bar"
	// RailNavPlacementShortcutList 唯一入口位置：仅允许出现在入口二（新对话下方快捷列表）。
	RailNavPlacementShortcutList RailNavPlacement = "shortcut_list"
)

// NormalizedPlacement 将空值或未知值归一化为标准 RailNavPlacement。
func NormalizedRailNavPlacement(p RailNavPlacement) RailNavPlacement {
	switch p {
	case RailNavPlacementTopBar, RailNavPlacementShortcutList:
		return p
	default:
		return RailNavPlacementAny
	}
}

// AllowsSlot 报告该入口策略是否允许页面挂载到目标导航槽位。
func (p RailNavPlacement) AllowsSlot(slot RailNavSlot) bool {
	switch NormalizedRailNavPlacement(p) {
	case RailNavPlacementTopBar:
		return slot == RailNavSlotTopBar
	case RailNavPlacementShortcutList:
		return slot == RailNavSlotShortcutList
	default:
		return slot == RailNavSlotTopBar || slot == RailNavSlotShortcutList
	}
}

// EffectiveDefaultSlot 综合入口策略与默认槽位声明，返回该插件页面偏好的默认落点（未指定时返回空）。
func EffectiveRailNavDefaultSlot(p RailNavPlacement, def RailNavSlot) RailNavSlot {
	switch NormalizedRailNavPlacement(p) {
	case RailNavPlacementTopBar:
		return RailNavSlotTopBar
	case RailNavPlacementShortcutList:
		return RailNavSlotShortcutList
	default:
		if def == RailNavSlotTopBar || def == RailNavSlotShortcutList {
			return def
		}
		return ""
	}
}
