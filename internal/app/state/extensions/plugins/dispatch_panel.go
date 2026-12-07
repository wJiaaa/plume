// dispatch_panel.go 提供右侧工具面板扩展槽（PanelTabContributor / MetaProvider / CloseGuard）的确定性派发。
package plugins

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// PanelTabContributors 返回所有已启用的 PanelTabContributor（含内置与外部）。
func (r *Registry) PanelTabContributors() []PanelTabContributor {
	return collectMergedContributors[PanelTabContributor](r, false)
}

// PanelSpecs 聚合全部插件面板声明并按 (Order, Kind) 稳定排序。
func (r *Registry) PanelSpecs(m locales.Messages) []PluginPanelSpec {
	var out []PluginPanelSpec
	for _, pc := range r.PanelTabContributors() {
		out = append(out, pc.PanelSpecs(m)...)
	}
	slices.SortStableFunc(out, func(a, b PluginPanelSpec) int {
		if c := cmp.Compare(a.Order, b.Order); c != 0 {
			return c
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
	return out
}

// PanelTabContributorFor 返回声明了指定面板类型 kind 的首个已启用贡献者。
func (r *Registry) PanelTabContributorFor(kind string, m locales.Messages) PanelTabContributor {
	if kind == "" {
		return nil
	}
	for _, pc := range r.PanelTabContributors() {
		for _, spec := range pc.PanelSpecs(m) {
			if spec.Kind == kind {
				return pc
			}
		}
	}
	return nil
}

// CleanupPanelTab 通知所有实现 PanelTabContributor 的已注册插件（含已热停用插件）按 kind 回收目标标签页运行态资源。
// 不依赖禁用后返回 nil 的 PanelSpecs，由各插件在 CleanupPanelTab 内按 kind 过滤归属。
func (r *Registry) CleanupPanelTab(tabID int, kind string) {
	if r == nil || kind == "" {
		return
	}
	r.mu.RLock()
	all := make([]PanelTabContributor, 0, len(r.sorted))
	for _, e := range r.sorted {
		if pc, ok := e.plugin.(PanelTabContributor); ok {
			all = append(all, pc)
		}
	}
	r.mu.RUnlock()
	for _, pc := range all {
		pc.CleanupPanelTab(tabID, kind)
	}
	for _, entry := range snapshotExternalEntries(r) {
		if pc, ok := entry.contributor.(PanelTabContributor); ok {
			pc.CleanupPanelTab(tabID, kind)
		}
	}
}

// PanelConsumesEscape 询问目标面板类型的贡献者当前 Escape 是否应被面板内部消费。
func (r *Registry) PanelConsumesEscape(c *ui.Context, tabID int, kind string) bool {
	if pc := r.PanelTabContributorFor(kind, locales.Messages{}); pc != nil {
		return pc.PanelConsumesEscape(c, tabID, kind)
	}
	return false
}

// PanelTabMeta 查询目标面板类型贡献者为指定顶层标签页提供的动态标题与未读圆点状态。
func (r *Registry) PanelTabMeta(tabID int, kind string, m locales.Messages) (PanelTabMeta, bool) {
	pc := r.PanelTabContributorFor(kind, m)
	if pc == nil {
		return PanelTabMeta{}, false
	}
	if mp, ok := pc.(PanelTabMetaProvider); ok {
		return mp.PanelTabMeta(tabID, kind, m)
	}
	return PanelTabMeta{}, false
}

// InterceptClosePanelTab 询问目标面板类型贡献者是否接管顶层标签页关闭动作（如弹出关闭确认框）。
func (r *Registry) InterceptClosePanelTab(c *ui.Context, tabID int, kind string, confirmClose func(c *ui.Context)) bool {
	pc := r.PanelTabContributorFor(kind, locales.Messages{})
	if pc == nil {
		return false
	}
	if guard, ok := pc.(PanelTabCloseGuard); ok {
		return guard.InterceptClosePanelTab(c, tabID, kind, confirmClose)
	}
	return false
}

// BuildPanelTabOverlays 渲染所有已启用 PanelTabCloseGuard 挂起的全局确认浮层（含内置与外部插件的后台标签关闭确认框）。
func (r *Registry) BuildPanelTabOverlays(c *ui.Context, p theme.Palette, m locales.Messages) {
	for _, guard := range collectMergedContributors[PanelTabCloseGuard](r, false) {
		guard.BuildPanelTabOverlay(c, p, m)
	}
}
