// engine_lock.go 实现已有会话的外部执行引擎路由锁定判定、菜单候选过滤与底部锁定提示条渲染。
package modelmenu

import (
	"cmp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// sessionEngineLock 描述指定会话在当前状态下的跨引擎切换约束。
type sessionEngineLock struct {
	Locked       bool   // 仅在会话已有消息且当前绑定模型可用时为 true
	IsPlugin     bool   // true 表示锁定在单个外部插件引擎内；false 表示锁定在原生模型集合内
	ProviderID   string // 锁定的外部引擎 ProviderID（IsPlugin=true 时有效）
	ProviderName string // 用于 UI 提示的外部引擎名称
}

// Allows 判断目标模型是否允许在当前会话的锁定约束下使用。
func (l sessionEngineLock) Allows(m state.ComposerModel) bool {
	if !l.Locked {
		return true
	}
	if l.IsPlugin {
		return m.Route == llm.ProviderRoutePluginEngine && m.ProviderID == l.ProviderID
	}
	return m.Route != llm.ProviderRoutePluginEngine
}

// sessionHasStarted 判断目标会话（或空白页草稿）是否已产生消息，未发过消息的新会话不施加引擎锁定。
func (a *view) sessionHasStarted(sessionID string) bool {
	if sessionID == "" {
		return a.Draft != nil && len(a.Draft.Messages) > 0
	}
	if s, ok := a.FindSession(sessionID); ok && s.MessageCount > 0 {
		return true
	}
	if v := a.Views[sessionID]; v != nil && len(v.Messages) > 0 {
		return true
	}
	return false
}

// sessionEngineLockFor 解析目标会话当前的引擎锁定策略：
// - 未产生消息的新会话不锁定，原生模型与外部引擎可自由选择；
// - 已有消息的外部引擎会话仅允许在同一外部引擎内切换模型；
// - 已有消息的原生模型会话仅允许在原生模型之间切换，禁止中途切入外部引擎；
// - 若原绑定模型已不可用（如插件被卸载），解除锁定避免会话卡死。
func (a *view) sessionEngineLockFor(sessionID string) sessionEngineLock {
	if !a.sessionHasStarted(sessionID) {
		return sessionEngineLock{}
	}
	if explicitID := a.explicitSessionModelIDFor(sessionID); explicitID != "" && a.ModelIndexByID(explicitID) < 0 {
		// 原绑定模型已下线或对应插件已卸载，不按回退默认模型施加锁定，避免会话卡死。
		return sessionEngineLock{}
	}
	curIdx := a.modelIndexForSession(sessionID)
	if curIdx < 0 || curIdx >= len(a.Models) {
		return sessionEngineLock{}
	}
	cur := a.Models[curIdx]
	if cur.Route == llm.ProviderRoutePluginEngine {
		return sessionEngineLock{
			Locked:       true,
			IsPlugin:     true,
			ProviderID:   cur.ProviderID,
			ProviderName: cmp.Or(strings.TrimSpace(cur.Provider), cur.ProviderID),
		}
	}
	return sessionEngineLock{Locked: true}
}

// modelMenuScope 保存经会话引擎锁定过滤后的菜单候选分组、厂商轨与收藏列表。
type modelMenuScope struct {
	groups       []state.ModelGroup
	houses       []kit.ModelBrand
	byHouse      map[kit.ModelBrand][]state.ModelGroup
	allFavs      []int
	allowedCount int
	hiddenCount  int
}

func (a *view) scopeModelMenuForLock(cache *state.ModelMenuCache, lock sessionEngineLock, starred []string) modelMenuScope {
	if !lock.Locked {
		return modelMenuScope{
			groups:       cache.Groups,
			houses:       cache.Houses,
			byHouse:      cache.ByHouse,
			allFavs:      favouriteIndicesFromMap(cache.IndexMap, starred),
			allowedCount: len(a.Models),
		}
	}

	var (
		groups       = make([]state.ModelGroup, 0, len(cache.Groups))
		seenHouse    = make(map[kit.ModelBrand]bool, len(cache.Houses))
		houses       = make([]kit.ModelBrand, 0, len(cache.Houses))
		hasOther     bool
		allowedCount int
		hiddenCount  int
	)
	for _, g := range cache.Groups {
		var matched []int
		for _, idx := range g.Models {
			m := a.Models[idx]
			if !lock.Allows(m) {
				hiddenCount++
				continue
			}
			matched = append(matched, idx)
			allowedCount++
			brand := modelBrandOf(m)
			if !seenHouse[brand] {
				seenHouse[brand] = true
				if brand == kit.BrandOther {
					hasOther = true
				} else {
					houses = append(houses, brand)
				}
			}
		}
		if len(matched) > 0 {
			groups = append(groups, state.ModelGroup{
				Provider:     g.Provider,
				NormProvider: g.NormProvider,
				Models:       matched,
			})
		}
	}
	if hasOther {
		houses = append(houses, kit.BrandOther)
	}

	byHouse := make(map[kit.ModelBrand][]state.ModelGroup, len(houses))
	for _, h := range houses {
		var filtered []state.ModelGroup
		for _, g := range groups {
			var matched []int
			for _, idx := range g.Models {
				if modelBrandOf(a.Models[idx]) == h {
					matched = append(matched, idx)
				}
			}
			if len(matched) > 0 {
				filtered = append(filtered, state.ModelGroup{
					Provider:     g.Provider,
					NormProvider: g.NormProvider,
					Models:       matched,
				})
			}
		}
		byHouse[h] = filtered
	}

	rawFavs := favouriteIndicesFromMap(cache.IndexMap, starred)
	var allFavs []int
	for _, idx := range rawFavs {
		if lock.Allows(a.Models[idx]) {
			allFavs = append(allFavs, idx)
		}
	}

	return modelMenuScope{
		groups:       groups,
		houses:       houses,
		byHouse:      byHouse,
		allFavs:      allFavs,
		allowedCount: allowedCount,
		hiddenCount:  hiddenCount,
	}
}

func modelMenuLockNotice(m locales.Messages, lock sessionEngineLock, hiddenCount int) string {
	if !lock.Locked {
		return ""
	}
	if lock.IsPlugin {
		return m.ModelMenuLockedToEngine(lock.ProviderName)
	}
	if hiddenCount > 0 {
		return m.ModelMenuNativeLockedEnginesHidden()
	}
	return ""
}

func buildModelMenuLockFooter(p theme.Palette, notice string) {
	ui.Row().Key("model-menu-lock-footer").Style(
		s.Width(s.Fill), s.Padding(8, 12), s.Gap(6), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icons.Lock).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
		ui.Text(notice).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.Grow(1), s.MinWidth(0))
	})
}
