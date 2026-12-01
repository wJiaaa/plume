// 模型选择器数据层：模型分组、收藏管理、模糊搜索、同名消歧与弹层开关状态。
package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// composerModel 是输入框模型菜单里的一个模型，来自 Magpie 网关（见 app.setGateway）。
type composerModel struct {
	// id 是 `magpie/<modelID>`，和 Magpie 写的 defaultModel 同一种写法。
	id            string
	modelID       string
	name          string
	provider      string
	window        string // 上下文窗口，旧 Plume formatWindow 的写法
	contextTokens int
}

// 对齐 Plume ModelMenu.tsx + Popover.tsx + theme.css 的常量。
const (
	modelMenuWideWidth          = popoverWidthWide // MENU_WIDTH.wide
	modelMenuRailWidth  float32 = 380              // MODEL_MENU_RAIL_WIDTH
	modelMenuMaxHeight  float32 = 420              // MODEL_MENU_MAX_HEIGHT
	modelMenuSearchFrom         = 8                // SEARCH_FROM
	modelMenuShortcuts          = 4                // SHORTCUTS
	modelMenuInset              = popoverMenuInset
	modelMenuRowHeight          = popoverMenuRowH
)

// modelRailPick 对应 Plume ModelRail 的筛选值："all" | "favourites" | modelBrand。
type modelRailPick string

const (
	railPickAll        modelRailPick = "all"
	railPickFavourites modelRailPick = "favourites"
)

type modelGroup struct {
	provider string
	models   []int
}

// modelMenuSection 是菜单里画出来的一块：收藏列表，或一个供应商。
type modelMenuSection struct {
	key      string
	title    string
	models   []int // a.models 的下标
	foldable bool  // 收藏列表不能折：它已经是短的那版了
}

func (a *app) currentComposerModel(idx int) composerModel {
	if idx < 0 || idx >= len(a.models) {
		idx = 0
	}
	return a.models[idx]
}

func (a *app) modelGroupsAll() []modelGroup {
	var groups []modelGroup
	byProvider := map[string]int{}
	for i, m := range a.models {
		if gi, ok := byProvider[m.provider]; ok {
			groups[gi].models = append(groups[gi].models, i)
			continue
		}
		byProvider[m.provider] = len(groups)
		groups = append(groups, modelGroup{provider: m.provider, models: []int{i}})
	}
	return groups
}

func (a *app) modelIndexByID(id string) int {
	for i, m := range a.models {
		if m.id == id {
			return i
		}
	}
	return -1
}

func (a *app) isModelStarred(id string) bool {
	for _, s := range a.prefs.StarredModels {
		if s == id {
			return true
		}
	}
	return false
}

// toggleModelStar 对齐 Plume toggleFavourite：加在末尾、取消保序，避免重排常用列表。
func (a *app) toggleModelStar(id string) {
	for i, s := range a.prefs.StarredModels {
		if s == id {
			a.prefs.StarredModels = append(a.prefs.StarredModels[:i], a.prefs.StarredModels[i+1:]...)
			a.savePreferences()
			return
		}
	}
	a.prefs.StarredModels = append(a.prefs.StarredModels, id)
	a.savePreferences()
}

func normalizeModelSearch(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '_' || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// filterModelGroups 对齐 Plume model-grouping.ts filterGroups：
// 不分大小写、忽略空格/下划线/连字符；供应商名命中保留整组，否则匹配模型显示名或 modelID。
func (a *app) filterModelGroups(groups []modelGroup, query string) []modelGroup {
	needle := normalizeModelSearch(query)
	if needle == "" {
		return groups
	}
	hit := func(text string) bool {
		return strings.Contains(normalizeModelSearch(text), needle)
	}
	var out []modelGroup
	for _, g := range groups {
		if hit(g.provider) {
			out = append(out, g)
			continue
		}
		var matched []int
		for _, idx := range g.models {
			m := a.models[idx]
			if hit(m.name) || hit(m.modelID) {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, modelGroup{provider: g.provider, models: matched})
		}
	}
	return out
}

// housesOfGroups 对齐 Plume housesOf：按首次出现顺序收集厂商，「其他」放最后。
func (a *app) housesOfGroups(groups []modelGroup) []modelBrand {
	seen := map[modelBrand]bool{}
	var houses []modelBrand
	hasOther := false
	for _, g := range groups {
		for _, idx := range g.models {
			m := a.models[idx]
			b := brandOfModel(m.modelID, m.name)
			if seen[b] {
				continue
			}
			seen[b] = true
			if b == brandOther {
				hasOther = true
			} else {
				houses = append(houses, b)
			}
		}
	}
	if hasOther {
		houses = append(houses, brandOther)
	}
	return houses
}

func (a *app) filterModelHouse(groups []modelGroup, house modelBrand) []modelGroup {
	var out []modelGroup
	for _, g := range groups {
		var matched []int
		for _, idx := range g.models {
			m := a.models[idx]
			if brandOfModel(m.modelID, m.name) == house {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, modelGroup{provider: g.provider, models: matched})
		}
	}
	return out
}

func (a *app) favouriteIndices(groups []modelGroup, starred []string) []int {
	if len(starred) == 0 {
		return nil
	}
	inGroups := map[string]int{}
	for _, g := range groups {
		for _, idx := range g.models {
			inGroups[a.models[idx].id] = idx
		}
	}
	var rows []int
	for _, id := range starred {
		if idx, ok := inGroups[id]; ok {
			rows = append(rows, idx)
		}
	}
	return rows
}

func (a *app) ambiguousModelNames(groups []modelGroup) map[string]bool {
	seen := map[string]string{}
	clashes := map[string]bool{}
	for _, g := range groups {
		for _, idx := range g.models {
			key := strings.ToLower(strings.TrimSpace(a.models[idx].name))
			owner, ok := seen[key]
			if !ok {
				seen[key] = g.provider
			} else if owner != g.provider {
				clashes[key] = true
			}
		}
	}
	return clashes
}

func (a *app) openModelMenu(c *ui.Context, fromSettings bool) {
	a.closeTransientPopovers()
	a.modelMenuOpen = true
	a.modelMenuFromSettings = fromSettings
	a.modelMenuQuery = ""
	a.modelMenuPrevQuery = ""
	a.modelMenuPick = railPickAll
	a.modelMenuActive = 0
	a.modelMenuKeyed = false
	a.modelMenuScroll = ui.ScrollState{}
	a.modelMenuLastPtr = ui.Point{X: -1, Y: -1}
	if len(a.models) >= modelMenuSearchFrom {
		a.modelSearchHandle.Focus(c)
	}
	c.Invalidate()
}

func (a *app) closeModelMenu(c *ui.Context) {
	if !a.modelMenuOpen {
		return
	}
	a.modelMenuOpen = false
	if c != nil {
		a.modelSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}
