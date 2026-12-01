package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// composerModel 是输入框模型菜单里的一个模型，来自 Magpie 网关（见 app.setGateway）。
type composerModel struct {
	// id 是 `magpie/<modelID>`，和 Magpie 写的 defaultModel 同一种写法。
	id       string
	modelID  string
	name     string
	provider string
	window   string // 上下文窗口，旧 Plume formatWindow 的写法
}

// 对齐 Plume ModelMenu.tsx + Popover.tsx + theme.css 的常量。
const (
	modelMenuWideWidth  float32 = 272 // MENU_WIDTH.wide
	modelMenuRailWidth  float32 = 380 // MODEL_MENU_RAIL_WIDTH
	modelMenuMaxHeight  float32 = 420 // MODEL_MENU_MAX_HEIGHT
	modelMenuSearchFrom         = 8   // SEARCH_FROM
	modelMenuShortcuts          = 4   // SHORTCUTS
	modelMenuInset      float32 = 4   // --plume-menu-inset
	modelMenuRowHeight  float32 = 28  // --plume-menu-row
	modelMenuGap        float32 = 8   // Popover GAP
	modelMenuEdgeMargin float32 = 12  // Popover MARGIN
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
	fromSettings := a.modelMenuFromSettings
	a.modelMenuOpen = false
	if !fromSettings && !a.settingsOpen {
		a.inputHandle.Focus(c)
	}
	c.Invalidate()
}

// buildModelTrigger 对齐 Plume ModelTrigger：一个厂商标、一个名字、一个下拉箭头，其余在悬停提示里。
// 不带边框：输入框本身已经有一圈了。换模型时厂商标和名字一起翻落：新的从上面落下，旧的往下淡出。
func (a *app) buildModelTrigger(c *ui.Context, p design.Palette) {
	model := a.currentComposerModel(a.modelIdx)
	clashes := a.ambiguousModelNames(a.modelGroupsAll())
	label := model.name
	if clashes[strings.ToLower(strings.TrimSpace(model.name))] {
		label = model.provider + " · " + model.name
	}
	brand := brandOfModel(model.modelID, model.name)
	tip := fmt.Sprintf("%s · %s · %s 上下文", model.provider, model.name, model.window)

	btn := ui.ButtonBase(c.Key("composer-model-btn")).Height(28).MaxWidth(260).Padding(0, 6, 0, 8).Radius(p.RBtn).Gap(4).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(tip)
	background := ui.Transparent
	if (a.modelMenuOpen && !a.modelMenuFromSettings) || btn.Hovered() {
		background = p.CardHover
	}
	btn.Background(background).Transition(motion.HoverColors())

	// 厂商标和名字按模型换 key：换模型时旧的一组带着 Exit 退场，新的一组带着 Enter 进场，两者交叠成一次翻落。
	roll := ui.ElementTransition{
		Duration:     motion.DurationSmall,
		Ease:         motion.EaseOutStrong,
		ExitDuration: motion.DurationSmallOut,
		ExitEase:     motion.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: -7},
		Exit:         &ui.Motion{Y: 7},
	}
	btn.Children(func() {
		ui.Row(c.Key("composer-model-" + model.id)).Gap(4).AlignItems(ui.Center).MinWidth(0).Transition(roll).Children(func() {
			buildModelBrandIcon(c, brand, 13, p)
			ui.Text(c, label).FontSize(14).FontWeight(400).TextColor(p.Ink).SingleLine().MinWidth(0)
		})
		ui.Icon(c, design.IconChevronDown).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
	})
	a.modelBtnBounds = btn.Bounds()
	a.modelBtnHovered = btn.Hovered()
	if btn.Clicked() {
		if a.modelMenuOpen && !a.modelMenuFromSettings {
			a.closeModelMenu(c)
		} else {
			a.openModelMenu(c, false)
		}
	}
}

// buildSettingsModelSelect 对齐 Plume ModelSelect：设置页「默认模型」下拉按钮，点开共用同一份 ModelMenu。
func (a *app) buildSettingsModelSelect(c *ui.Context, p design.Palette) {
	model := a.currentComposerModel(a.modelIdx)
	clashes := a.ambiguousModelNames(a.modelGroupsAll())
	label := model.name
	if clashes[strings.ToLower(strings.TrimSpace(model.name))] {
		label = model.name + " · " + model.provider
	}
	tip := fmt.Sprintf("%s · %s · %s 上下文", model.provider, model.name, model.window)

	openHere := a.modelMenuOpen && a.modelMenuFromSettings
	btn := ui.ButtonBase(c.Key("settings-model-select")).Height(34).Width(240).Padding(0, 12, 0, 14).Radius(p.RBtn).Gap(8).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer).Tooltip(tip)
	bg := p.Card
	if openHere || btn.Hovered() {
		bg = p.CardHover
	}
	btn.Background(bg).Transition(motion.HoverColors())
	chevron := ui.Pose{}
	if openHere {
		chevron.Rotate = 180
	}
	btn.Children(func() {
		design.PlumeScrollText(c, "settings-model-select-label", label, 14, 400, p.Ink, btn.Hovered())
		ui.Icon(c, design.IconChevronDown).Size(12, 12).TextColor(p.InkFaint).Shrink(0).
			AnimatePose(chevron, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong})
	})
	a.modelSelectBounds = btn.Bounds()
	a.modelSelectHovered = btn.Hovered()
	if btn.Clicked() {
		if openHere {
			a.closeModelMenu(c)
		} else {
			a.openModelMenu(c, true)
		}
	}
}

// buildModelMenu 对齐 Plume ModelMenu + ModelRail + MenuSearch + Popover：
// - 模型 >= 8 时顶部固定 34px 搜索框（MenuSearch）+ 固定高度 420px 避免过滤时卡片上下跳动；
// - 厂商 >= 2 且可搜索时左侧加一列厂商标（ModelRail），卡片宽度 380px（否则 272px）；
// - 支持方向键 / 回车 / Escape（先清搜索再关闭）、鼠标悬停与键盘共享高亮且滚动不抢焦点、长模型名右边渐隐与悬停跑马灯、悬停窗口↔收藏星交换。
func (a *app) buildModelMenu(c *ui.Context, p design.Palette, forSettings bool) {
	// 关上时不再构建卡片，退场由卡片自己的过渡播完（只重绘）。
	if a.modelMenuFromSettings != forSettings || !a.modelMenuOpen {
		return
	}

	// 查询文字变化时把高亮和滚动位置重置回第一行（对齐 ModelMenu.tsx:309-312）。
	if a.modelMenuQuery != a.modelMenuPrevQuery {
		a.modelMenuPrevQuery = a.modelMenuQuery
		a.modelMenuActive = 0
		a.modelMenuScroll.Y = 0
	}

	groups := a.modelGroupsAll()
	clashes := a.ambiguousModelNames(groups)
	total := len(a.models)
	searchable := total >= modelMenuSearchFrom
	houses := a.housesOfGroups(groups)
	hasStarred := len(a.favouriteIndices(groups, a.prefs.StarredModels)) > 0
	railed := searchable && len(houses) >= 2

	// 选的那一项不在了（最后一颗星取消了、厂商不存在了）就回到全部。
	view := a.modelMenuPick
	if view == "" {
		view = railPickAll
	}
	if !railed {
		view = railPickAll
	} else if view == railPickFavourites {
		if !hasStarred {
			view = railPickAll
		}
	} else if view != railPickAll {
		found := false
		for _, h := range houses {
			if modelRailPick(h) == view {
				found = true
				break
			}
		}
		if !found {
			view = railPickAll
		}
	}
	a.modelMenuPick = view

	baseGroups := groups
	if view != railPickAll && view != railPickFavourites {
		baseGroups = a.filterModelHouse(groups, modelBrand(view))
	}
	shown := a.filterModelGroups(baseGroups, a.modelMenuQuery)

	var sections []modelMenuSection
	if view == railPickFavourites {
		if favs := a.favouriteIndices(shown, a.prefs.StarredModels); len(favs) > 0 {
			sections = append(sections, modelMenuSection{key: "__favourites__", title: "收藏", models: favs, foldable: false})
		}
	} else {
		if a.modelMenuQuery == "" && view == railPickAll {
			if favs := a.favouriteIndices(groups, a.prefs.StarredModels); len(favs) > 0 {
				sections = append(sections, modelMenuSection{key: "__favourites__", title: "收藏", models: favs, foldable: false})
			}
		}
		for _, g := range shown {
			sections = append(sections, modelMenuSection{key: g.provider, title: g.provider, models: g.models, foldable: true})
		}
	}

	opened := func(s modelMenuSection) bool {
		return !s.foldable || a.modelMenuQuery != "" || !a.modelMenuCollapsed[s.key]
	}

	var reachable []int
	starts := map[string]int{}
	for _, s := range sections {
		if !opened(s) {
			continue
		}
		starts[s.key] = len(reachable)
		reachable = append(reachable, s.models...)
	}

	at := a.modelMenuActive
	if len(reachable) == 0 {
		at = -1
	} else {
		if at < 0 {
			at = 0
		}
		if at >= len(reachable) {
			at = len(reachable) - 1
		}
	}

	// 计算弹层尺寸与定位（对齐 Popover.tsx:358-487）。
	winW, winH := c.Size()
	menuW := modelMenuWideWidth
	if railed {
		menuW = modelMenuRailWidth
	}
	maxW := max(float32(220), winW-modelMenuEdgeMargin*2)
	if menuW > maxW {
		menuW = maxW
	}

	anchor := a.modelBtnBounds
	triggerHovered := a.modelBtnHovered
	if forSettings {
		anchor = a.modelSelectBounds
		triggerHovered = a.modelSelectHovered
	}

	topEdge := max(modelMenuEdgeMargin, design.MainToolbarHeight+modelMenuGap)
	spaceAbove := max(float32(120), anchor.Y-modelMenuGap-topEdge)
	spaceBelow := max(float32(120), winH-(anchor.Y+anchor.H)-modelMenuGap-modelMenuEdgeMargin)

	placeBottom := forSettings
	if forSettings {
		if spaceBelow < min(modelMenuMaxHeight, spaceAbove) && spaceAbove > spaceBelow {
			placeBottom = false
		}
	} else {
		if spaceAbove < min(modelMenuMaxHeight, spaceBelow) && spaceBelow > spaceAbove {
			placeBottom = true
		}
	}

	availH := spaceAbove
	if placeBottom {
		availH = spaceBelow
	}
	cardMaxH := min(modelMenuMaxHeight, availH)

	var desiredLeft float32
	if forSettings {
		desiredLeft = anchor.X + anchor.W - menuW
	} else {
		desiredLeft = anchor.X
	}
	left := min(max(modelMenuEdgeMargin, desiredLeft), max(modelMenuEdgeMargin, winW-menuW-modelMenuEdgeMargin))
	originX := min(max(anchor.X+anchor.W/2-left, 0), menuW) / menuW
	originY := float32(1)
	if placeBottom {
		originY = 0
	}

	shadowAlpha := [2]float32{0.12, 0.08}
	if p.Dark {
		shadowAlpha = [2]float32{0.32, 0.20}
	}
	// 行圆角取卡片圆角减去 4px 内衬，与卡片同心（Plume: calc(--plume-radius-menu - --plume-menu-inset)）。
	rowRadius := max(float32(0), p.RCard-modelMenuInset)

	// satin 的浮层过渡：从触发按钮那一侧轻轻滑出、放大、淡入。卡片在按钮上方时往上出，在下方时往下出。
	pop := motion.Popover()
	enter, exit := *pop.Enter, *pop.Exit
	enter.Flip, exit.Flip = false, false
	if !placeBottom {
		enter.Y, exit.Y = -enter.Y, -exit.Y
	}
	pop.Enter, pop.Exit = &enter, &exit

	ui.Overlay(c, func() {
		card := ui.Column(c.Key("model-pop-card")).Absolute().Left(left).Width(menuW).
			Radius(p.RCard).Background(p.Float).Border(1, p.LineFloat).Clip().
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, shadowAlpha[0])).Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, shadowAlpha[1])).
			TransformOrigin(originX, originY).Transition(pop)
		if placeBottom {
			card.Top(anchor.Y + anchor.H + modelMenuGap)
		} else {
			card.Bottom(winH - anchor.Y + modelMenuGap)
		}
		if searchable {
			card.Height(cardMaxH)
		} else {
			card.MaxHeight(cardMaxH)
		}

		// 追踪卡片坐标系内的指针位移：只有指针真的动了才把高亮交给悬停行，避免方向键滚动把高亮拽回静止鼠标底下。
		pointerMoved := false
		if px, py, over := card.PointerPosition(); over {
			if px != a.modelMenuLastPtr.X || py != a.modelMenuLastPtr.Y {
				a.modelMenuLastPtr = ui.Point{X: px, Y: py}
				pointerMoved = true
			}
		}

		if card.PressedOutside() && !triggerHovered {
			a.closeModelMenu(c)
		}
		if card.OverlayShortcut(0, ui.KeyEscape) {
			if a.modelMenuQuery != "" {
				a.modelMenuQuery = ""
				a.modelMenuPrevQuery = ""
				a.modelMenuActive = 0
				a.modelMenuScroll.Y = 0
			} else {
				a.closeModelMenu(c)
			}
		}
		if searchable && len(reachable) > 0 {
			if card.OverlayShortcut(0, ui.KeyDown) {
				a.modelMenuActive = (at + 1) % len(reachable)
				a.modelMenuKeyed = true
			}
			if card.OverlayShortcut(0, ui.KeyUp) {
				a.modelMenuActive = (at + len(reachable) - 1) % len(reachable)
				a.modelMenuKeyed = true
			}
			if card.OverlayShortcut(0, ui.KeyEnter) && at >= 0 && at < len(reachable) {
				a.chooseModel(reachable[at])
				a.closeModelMenu(c)
			}
		}

		card.Children(func() {
			// 1. 顶部搜索框（Popover header 槽位，列表滚动时固定不动）
			if searchable {
				a.buildModelMenuSearch(c, p, reachable, at)
			}

			// 2. 主体：左侧厂商标（aside 槽位）+ 右侧滚动列表（Scroller + MenuBody）
			bodyRow := ui.Row(c.Key("model-menu-body")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch)
			bodyRow.Children(func() {
				if railed {
					a.buildModelRail(c, houses, hasStarred, view, p)
				}

				// Scroller 包装盒：四边 4px 外边距（.plume-menu-scroll），垂直溢出时加边缘渐隐与 12px 右内衬让开滑块。
				scrollWrap := ui.Box(c.Key("model-scroll-wrap")).Grow(1).MinWidth(0).MinHeight(0).Margin(modelMenuInset)
				overflowing := a.modelMenuScroll.MaxY > 0.5
				topFade := !searchable && a.modelMenuScroll.Y > 1
				bottomFade := overflowing && (a.modelMenuScroll.MaxY-a.modelMenuScroll.Y) > 1
				if wrapH := scrollWrap.Bounds().H; wrapH > 20 && (topFade || bottomFade) {
					tf := float32(0)
					if topFade {
						tf = min(min(float32(36), wrapH/5), a.modelMenuScroll.Y) / wrapH
					}
					bf := float32(0)
					if bottomFade {
						bf = min(min(float32(48), wrapH/5), a.modelMenuScroll.MaxY-a.modelMenuScroll.Y) / wrapH
					}
					scrollWrap.MaskLinearGradient(verticalFadeMask(tf, bf))
				}

				scrollWrap.Children(func() {
					scroller := ui.Scroll(c.Key("model-menu-scroll")).Fill().TrackScroll(&a.modelMenuScroll).
						ScrollbarStyle(ui.ScrollbarStyle{
							TrackWidth: 8,
							ThumbWidth: 4,
							MinLength:  24,
							Thumb:      p.Ink.Alpha(0.18),
							Hover:      p.Ink.Alpha(0.36),
							Active:     p.Ink.Alpha(0.50),
						})
					scroller.Children(func() {
						list := ui.Column(c.Key("model-menu-list")).FillWidth()
						if overflowing {
							list.Padding(0, 12, 0, 0)
						}
						list.Children(func() {
							if len(sections) == 0 {
								ui.Box(c).FillWidth().Padding(24, 8).Center().Children(func() {
									ui.Text(c, "没有匹配的模型").FontSize(13).TextColor(p.InkFaint)
								})
								return
							}
							for _, section := range sections {
								folded := !opened(section)
								a.buildModelSectionHead(c, section, folded, rowRadius, p)
								if folded {
									continue
								}
								baseIdx := starts[section.key]
								// 行与行之间留一丝空隙，填了底的那行读起来是一张自己的卡片。
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									for offset, modelIndex := range section.models {
										flatIdx := baseIdx + offset
										shortcut := 0
										if !searchable && a.modelMenuQuery == "" && flatIdx < modelMenuShortcuts {
											shortcut = flatIdx + 1
										}
										if a.buildModelMenuRow(c, section.key, modelIndex, flatIdx, at, searchable, pointerMoved, clashes, shortcut, rowRadius, p) {
											a.chooseModel(modelIndex)
											a.closeModelMenu(c)
										}
									}
								})
							}
						})
					})
				})
			})
		})
	})
}

// buildModelMenuSearch 对齐 Plume MenuSearch：34px 高、13px 放大镜、无内框单行输入、清除钮、方向键/回车/Esc。
func (a *app) buildModelMenuSearch(c *ui.Context, p design.Palette, reachable []int, at int) {
	ui.Row(c.Key("model-menu-search-bar")).FillWidth().Height(34).Shrink(0).Padding(0, 12).Gap(8).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat).Children(func() {
		ui.Icon(c, design.IconSearch).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key("model-menu-search-input"), &a.modelMenuQuery).
			Label("搜索模型或供应商").
			Placeholder("搜索模型或供应商").
			PlaceholderColor(p.InkFaint).
			FontSize(14).TextColor(p.Ink).
			Grow(1).MinWidth(0).
			Bind(&a.modelSearchHandle)
		if a.modelMenuOpen {
			in.AutoFocus()
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				if len(reachable) > 0 {
					a.modelMenuActive = (at + 1) % len(reachable)
					a.modelMenuKeyed = true
				}
				return true
			case ui.KeyUp:
				if len(reachable) > 0 {
					a.modelMenuActive = (at + len(reachable) - 1) % len(reachable)
					a.modelMenuKeyed = true
				}
				return true
			case ui.KeyEnter:
				if at >= 0 && at < len(reachable) {
					a.chooseModel(reachable[at])
					a.modelMenuOpen = false
					if !a.modelMenuFromSettings && !a.settingsOpen {
						a.inputHandle.Focus()
					}
				}
				return true
			case ui.KeyEscape:
				if k.Text() != "" {
					k.SetText("")
					a.modelMenuQuery = ""
					a.modelMenuPrevQuery = ""
					a.modelMenuActive = 0
					a.modelMenuScroll.Y = 0
					return true
				}
				return false
			}
			return false
		})
		if a.modelMenuQuery != "" {
			clr := ui.ButtonBase(c.Key("model-search-clear")).Size(16, 16).Radius(min(p.RSM, 8)).Center().
				Cursor(ui.CursorPointer).Label("清除搜索").Tooltip("清除搜索")
			bg := ui.Transparent
			fg := p.InkFaint
			if clr.Hovered() {
				bg = p.CardHover
				fg = p.Ink
			}
			clr.Background(bg).Transition(motion.HoverColors())
			clr.Children(func() {
				ui.Icon(c, design.IconClose).Size(10.5, 10.5).TextColor(fg)
			})
			if clr.Clicked() {
				a.modelMenuQuery = ""
				a.modelMenuPrevQuery = ""
				a.modelMenuActive = 0
				a.modelMenuScroll.Y = 0
				a.modelSearchHandle.Focus(c)
			}
		}
	})
}

// buildModelRail 对齐 Plume ModelRail：左侧一列厂商筛选标（全部、可选收藏、分隔线、各厂商标），隐藏滚动条仍支持滚轮。
func (a *app) buildModelRail(c *ui.Context, houses []modelBrand, hasStarred bool, view modelRailPick, p design.Palette) {
	ui.Box(c.Key("model-rail-aside")).Shrink(0).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.LineFloat).Children(func() {
		ui.Scroll(c.Key("model-rail-scroll")).FillHeight().Scrollbars(false).Children(func() {
			ui.Column(c).Padding(6).Gap(2).AlignItems(ui.Center).Children(func() {
				a.buildModelRailButton(c, "rail-all", "全部模型", view == railPickAll, p, func(fg ui.Color) {
					ui.Icon(c, design.IconGrid2x2).Size(15, 15).TextColor(fg)
				}, func() {
					a.modelMenuPick = railPickAll
				})
				if hasStarred {
					a.buildModelRailButton(c, "rail-fav", "收藏", view == railPickFavourites, p, func(fg ui.Color) {
						ui.Icon(c, design.IconStar).Size(15, 15).TextColor(fg)
					}, func() {
						a.modelMenuPick = railPickFavourites
					})
				}
				// 分隔线：my-1 h-px w-5 shrink-0 bg-line-float
				ui.Box(c).Margin(4, 0).Size(20, 1).Shrink(0).Background(p.LineFloat)

				for _, house := range houses {
					h := house
					a.buildModelRailButton(c, "rail-"+string(h), brandDisplayName(h), view == modelRailPick(h), p, func(_ ui.Color) {
						buildModelBrandIcon(c, h, 16, p)
					}, func() {
						a.modelMenuPick = modelRailPick(h)
					})
				}
			})
		})
	})
}

func (a *app) buildModelRailButton(c *ui.Context, key, label string, active bool, p design.Palette, icon func(fg ui.Color), onPress func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	bg := ui.Transparent
	fg := p.InkFaint
	if active {
		bg = p.CardHover
		fg = p.Ink
	} else if btn.Hovered() {
		bg = p.CardHover
		fg = p.Ink
	}
	btn.Background(bg).Transition(motion.HoverColors())
	fg = btn.AnimateColor("fg", fg, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
	btn.Children(func() {
		icon(fg)
	})
	if btn.Clicked() {
		onPress()
		a.modelMenuActive = 0
		a.modelMenuScroll.Y = 0
		a.modelSearchHandle.Focus(c)
	}
}

// buildModelSectionHead 对齐 Plume SectionHead：收藏列表是一行带实心星的小标题；供应商的标题也是它的折叠开关，
// 折起来时数量仍然显示，只有箭头会动。
func (a *app) buildModelSectionHead(c *ui.Context, section modelMenuSection, folded bool, rowRadius float32, p design.Palette) {
	count := fmt.Sprintf("%d", len(section.models))
	if !section.foldable {
		ui.Row(c).FillWidth().Padding(6, 8, 4, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, design.IconStarFilled).Size(10, 10).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, section.title).FontSize(12).TextColor(p.InkFaint)
			ui.Text(c, count).FontSize(12).TextColor(p.InkFaint.Alpha(0.7)).FontFeatures("tnum")
		})
		return
	}

	head := ui.ButtonBase(c.Key("model-section-"+section.key)).FillWidth().Padding(4, 8).Gap(6).Radius(rowRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer)
	color := p.InkFaint
	background := ui.Transparent
	if head.Hovered() {
		color = p.InkMuted
		background = p.CardHover
	}
	color = head.AnimateColor("color", color, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
	head.Background(background).Transition(motion.HoverColors())
	chevron := ui.Pose{Rotate: 90}
	if folded {
		chevron.Rotate = 0
	}
	head.Children(func() {
		ui.Icon(c, design.IconChevron).Size(11, 11).TextColor(color).Shrink(0).
			AnimatePose(chevron, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong})
		ui.Text(c, section.title).FontSize(12).TextColor(color).SingleLine().Grow(1).MinWidth(0)
		ui.Text(c, count).FontSize(12).TextColor(color).FontFeatures("tnum").Shrink(0)
	})
	if head.Clicked() {
		if a.modelMenuCollapsed == nil {
			a.modelMenuCollapsed = map[string]bool{}
		}
		a.modelMenuCollapsed[section.key] = !folded
	}
}

// buildModelMenuRow 对齐 Plume ModelItem + models.css：28px 一行，厂商标 · 名字（渐隐+悬停滚读）· 可选数字 · 上下文/收藏星。
// 返回这一行有没有被选中（点在星上不算）。
func (a *app) buildModelMenuRow(
	c *ui.Context,
	sectionKey string,
	modelIndex int,
	flatIdx int,
	activeIdx int,
	searchable bool,
	pointerMoved bool,
	clashes map[string]bool,
	shortcut int,
	rowRadius float32,
	p design.Palette,
) bool {
	model := a.models[modelIndex]
	selected := a.modelIdx == modelIndex
	key := fmt.Sprintf("model-row-%s-%d", sectionKey, modelIndex)

	row := ui.Row(c.Key(key)).FillWidth().Height(modelMenuRowHeight).Radius(rowRadius).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	if searchable && pointerMoved && hovered {
		a.modelMenuActive = flatIdx
		activeIdx = flatIdx
	}
	isActive := searchable && flatIdx == activeIdx
	if searchable && a.modelMenuKeyed && isActive {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
		a.modelMenuKeyed = false
	}

	background := ui.Transparent
	if searchable {
		switch {
		case selected && isActive:
			background = p.Accent.Alpha(0.20)
		case selected:
			background = p.Accent.Alpha(0.12)
		case isActive:
			background = p.CardHover
		}
	} else {
		switch {
		case selected && hovered:
			background = p.Accent.Alpha(0.20)
		case selected:
			background = p.Accent.Alpha(0.12)
		case hovered:
			background = p.CardHover
		}
	}

	row.Background(background).Transition(motion.HoverColors())
	// 悬停时上下文窗口往上淡出、收藏星从下面浮进来；用姿态做，只重绘。
	swapAnim := ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}
	windowPose := ui.Pose{}
	starPose := ui.Pose{Y: 4, Fade: 1}
	if hovered {
		windowPose = ui.Pose{Y: -4, Fade: 1}
		starPose = ui.Pose{}
	}

	displayLabel := model.name
	if clashes[strings.ToLower(strings.TrimSpace(model.name))] {
		displayLabel = model.name + " · " + model.provider
	}
	brand := brandOfModel(model.modelID, model.name)
	starred := a.isModelStarred(model.id)

	starClicked := false
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				buildModelBrandIcon(c, brand, 14, p)
			})
			design.PlumeScrollText(c, key+"-name", displayLabel, 14, 400, p.Ink, hovered)
		})

		if !searchable && a.modelMenuQuery == "" {
			digit := ""
			if shortcut > 0 {
				digit = fmt.Sprintf("%d", shortcut)
			}
			ui.Box(c).Width(13).FillHeight().Shrink(0).Center().Children(func() {
				if digit != "" {
					ui.Text(c, digit).Font("monospace").FontSize(12).TextColor(p.InkFaint)
				}
			})
		}

		// 一格两用：宽度由窗口那几个字决定，星叠在上面，每行右边缘仍在一条线上。
		ui.Box(c).FillHeight().Shrink(0).Padding(0, 12, 0, 10).Justify(ui.Center).Children(func() {
			ui.Text(c, model.window).Font("monospace").FontSize(12).TextColor(p.InkFaint).
				AnimatePose(windowPose, swapAnim).IgnoreInput(true)

			tip := "收藏"
			if starred {
				tip = "取消收藏"
			}
			star := ui.ButtonBase(c.Key(key+"-star")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(p.RSM).
				Padding(0, 12, 0, 0).AlignItems(ui.Center).Justify(ui.End).Cursor(ui.CursorPointer).
				Label(tip+" "+model.name).Tooltip(tip).
				AnimatePose(starPose, swapAnim)
			if !hovered {
				star.IgnoreInput(true)
			}
			starColor := p.InkFaint
			if starred {
				starColor = p.Accent
			} else if star.Hovered() {
				starColor = p.Ink
			}
			starIcon := design.IconStar
			if starred {
				starIcon = design.IconStarFilled
			}
			star.Children(func() {
				ui.Icon(c, starIcon).Size(12.5, 12.5).TextColor(starColor)
			})
			if star.Clicked() {
				a.toggleModelStar(model.id)
				starClicked = true
			}
		})
	})
	return row.Clicked() && !starClicked
}

// verticalFadeMask 生成与 Plume scroll.css .plume-fade-y 相同 ease-out 曲线的竖向遮罩。
func verticalFadeMask(topFrac, bottomFrac float32) ui.LinearGradient {
	solid := ui.RGB(0, 0, 0)
	stops := make([]ui.GradientStop, 0, 16)
	if topFrac > 0.002 {
		stops = append(stops,
			ui.GradientStop{Color: ui.Transparent, At: 0},
			ui.GradientStop{Color: solid.Alpha(0.19), At: topFrac * 0.26},
			ui.GradientStop{Color: solid.Alpha(0.60), At: topFrac * 0.57},
			ui.GradientStop{Color: solid.Alpha(0.94), At: topFrac * 0.86},
			ui.GradientStop{Color: solid, At: topFrac},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 0})
	}
	if bottomFrac > 0.002 {
		bStart := max(topFrac, 1-bottomFrac)
		stops = append(stops,
			ui.GradientStop{Color: solid, At: bStart},
			ui.GradientStop{Color: solid.Alpha(0.94), At: 1 - bottomFrac*0.86},
			ui.GradientStop{Color: solid.Alpha(0.60), At: 1 - bottomFrac*0.57},
			ui.GradientStop{Color: solid.Alpha(0.19), At: 1 - bottomFrac*0.26},
			ui.GradientStop{Color: ui.Transparent, At: 1},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 1})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}
