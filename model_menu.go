// model_menu.go 管理模型元数据分组、收藏过滤、检索逻辑以及输入框/设置页模型触发器。
package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
)

// composerModel 是输入框模型菜单里的一个可用模型，来自用户配置的供应商或 Magpie 网关（见 app.rebuildModels）。
type composerModel struct {
	// id 是 `<providerID>/<modelID>`（Magpie 为 `magpie/<modelID>`）。
	id               string
	providerID       string
	modelID          string
	name             string
	provider         string
	window           string // 上下文窗口，旧 Plume formatWindow 的写法
	contextTokens    int
	api              llm.APIFormat
	baseURL          string
	apiKey           string
	maxOutputTokens  int
	supportsThinking bool
	thinkingOptions  []llm.ThinkingOption
	supportsImages   bool
	supportsTools    bool
	managedBy        string

	// 以下字段由 ensureModelMenuCache 按模型目录版本预计算，避免渲染热路径重复跑正则与归一化。
	brand       modelBrand
	lowerName   string
	normName    string
	normModelID string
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
	provider     string
	normProvider string
	models       []int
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
	var out []modelGroup
	for _, g := range groups {
		normProv := g.normProvider
		if normProv == "" && g.provider != "" {
			normProv = normalizeModelSearch(g.provider)
		}
		if strings.Contains(normProv, needle) {
			out = append(out, g)
			continue
		}
		var matched []int
		for _, idx := range g.models {
			m := a.models[idx]
			normName := m.normName
			if normName == "" && m.name != "" {
				normName = normalizeModelSearch(m.name)
			}
			normID := m.normModelID
			if normID == "" && m.modelID != "" {
				normID = normalizeModelSearch(m.modelID)
			}
			if strings.Contains(normName, needle) || strings.Contains(normID, needle) {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, modelGroup{provider: g.provider, normProvider: normProv, models: matched})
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

// buildModelTrigger 对齐 Plume ModelTrigger：一个厂商标、一个名字、一个下拉箭头，其余在悬停提示里。
// 不带边框：输入框本身已经有一圈了。换模型时厂商标和名字一起翻落：新的从上面落下，旧的往下淡出。
func (a *app) buildModelTrigger(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	cache := a.ensureModelMenuCache()
	model := a.currentComposerModel(a.modelIdx)
	label := model.name
	if cache.clashes[modelLowerName(model)] {
		label = model.provider + " · " + model.name
	}
	brand := modelBrandOf(model)
	tip := m.ModelTooltipWithWindow(model.provider, model.name, model.window)

	// ButtonBase 默认 Shrink(0)；输入框变窄时要由模型名先截断让位，否则发送按钮会被挤出卡片。
	btn := ui.ButtonBase(c.Key("composer-model-btn")).Height(28).Shrink(1).MaxWidth(260).Padding(0, 6, 0, 8).Radius(p.rBtn).Gap(4).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(tip).Bind(&a.modelBtnHandle)
	background := ui.Transparent
	if (a.modelMenuOpen && !a.modelMenuFromSettings) || btn.Hovered() {
		background = p.cardHover
	}
	p.hover(btn.Background(background))

	// 厂商标和名字按模型换 key：换模型时旧的一组带着 Exit 退场，新的一组带着 Enter 进场，两者交叠成一次翻落。
	roll := verticalRollTransition()
	btn.Children(func() {
		p.motion(ui.Row(c.Key("composer-model-"+model.id)).Gap(4).AlignItems(ui.Center).MinWidth(0), roll).Children(func() {
			buildModelBrandIcon(c, brand, 13, p)
			ui.Text(c, label).FontSize(14).FontWeight(400).TextColor(p.ink).SingleLine().MinWidth(0)
		})
		ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
	})
	if btn.Clicked() {
		if a.modelMenuOpen && !a.modelMenuFromSettings {
			a.closeModelMenu(c)
		} else {
			a.openModelMenu(c, false)
		}
	}
}

// buildSettingsModelSelect 对齐 Plume ModelSelect：设置页「当前模型」下拉按钮，点开共用同一份 ModelMenu。
func (a *app) buildSettingsModelSelect(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	cache := a.ensureModelMenuCache()
	model := a.currentComposerModel(a.modelIdx)
	label := model.name
	if cache.clashes[modelLowerName(model)] {
		label = model.name + " · " + model.provider
	}
	brand := modelBrandOf(model)
	tip := m.ModelTooltipWithWindow(model.provider, model.name, model.window)

	openHere := a.modelMenuOpen && a.modelMenuFromSettings
	btn := ui.ButtonBase(c.Key("settings-model-select")).Height(34).Width(240).Padding(0, 10, 0, 11).Radius(p.rBtn).Gap(8).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).
		Label(m.ModelCurrentPrefix(label)).Tooltip(tip).Bind(&a.modelSelectHandle)
	bg := p.input
	border := p.line
	switch {
	case btn.Pressed():
		bg = p.elevated
	case openHere:
		bg = p.cardHover
		border = p.accent.Alpha(0.55)
	case btn.Hovered():
		bg = p.cardHover
	}
	p.hover(btn.Background(bg).Border(1, border))
	reduced := a.reduceMotion(c)
	btn.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(7).Children(func() {
			buildModelBrandIcon(c, brand, 14, p)
			plumeScrollText(c, "settings-model-select-label", label, 13.5, 500, p.ink, btn.Hovered(), reduced)
		})
		rotatingDropdownChevron(c, openHere, 12, p.inkFaint, reduced)
	})
	if btn.Clicked() {
		if openHere {
			a.closeModelMenu(c)
		} else {
			a.openModelMenu(c, true)
		}
	}
}
