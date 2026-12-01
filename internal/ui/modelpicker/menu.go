package modelpicker

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// Model 是输入框和设置页共用的模型菜单条目。
type Model struct {
	// ID 是 `magpie/<modelID>`，和 Magpie 写的 defaultModel 同一种写法。
	ID       string
	ModelID  string
	Name     string
	Provider string
	Window   string // 上下文窗口，旧 Plume formatWindow 的写法
}

// FormatWindow 对齐旧 Plume 的 formatWindow：400K、1M。
func FormatWindow(tokens int) string {
	switch {
	case tokens <= 0:
		return ""
	case tokens >= 1_000_000 && tokens%100_000 == 0:
		return fmt.Sprintf("%gM", float64(tokens)/1_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	}
	return fmt.Sprintf("%dK", tokens/1000)
}

// 对齐 Plume ModelMenu.tsx + Popover.tsx + theme.css 的常量。
const (
	menuWideWidth  float32 = 272 // MENU_WIDTH.wide
	menuRailWidth  float32 = 380 // MODEL_MENU_RAIL_WIDTH
	menuMaxHeight  float32 = 420 // MODEL_MENU_MAX_HEIGHT
	menuSearchFrom         = 8   // SEARCH_FROM
	menuShortcuts          = 4   // SHORTCUTS
	menuInset      float32 = 4   // --plume-menu-inset
	menuRowHeight  float32 = 28  // --plume-menu-row
	menuGap        float32 = 8   // Popover GAP
	menuEdgeMargin float32 = 12  // Popover MARGIN
)

// railPick 对应 Plume ModelRail 的筛选值："all" | "favourites" | Brand。
type railPick string

const (
	railPickAll        railPick = "all"
	railPickFavourites railPick = "favourites"
)

type modelGroup struct {
	provider string
	models   []int
}

// menuSection 是菜单里画出来的一块：收藏列表，或一个供应商。
type menuSection struct {
	key      string
	title    string
	models   []int // models 切片的下标
	foldable bool  // 收藏列表不能折：它已经是短的那版了
}

// State 保管单个窗口内共用的模型选择器交互状态（打开来源、锚点、筛选、搜索与滚动）。
type State struct {
	open          bool
	fromSettings  bool
	btnBounds     ui.Rect
	btnHovered    bool
	selectBounds  ui.Rect
	selectHovered bool
	collapsed     map[string]bool
	query         string
	prevQuery     string
	pick          railPick
	active        int
	keyed         bool
	lastPtr       ui.Point
	scroll        ui.ScrollState
	searchHandle  ui.Handle
}

// NewState 返回默认关闭、指向全部厂商的初始选择器状态。
func NewState() State {
	return State{
		pick:    railPickAll,
		lastPtr: ui.Point{X: -1, Y: -1},
	}
}

// Open 返回当前模型选择器是否处于打开状态（供壳决定 Esc / 模态消费顺序）。
func (s *State) Open() bool {
	return s.open
}

// Close 关闭菜单（例如关闭设置弹窗时同步收起）。
func (s *State) Close() {
	s.open = false
}

// Props 汇总渲染模型触发器与弹层所需的只读真源数据和动作回调。
type Props struct {
	Models        []Model
	Selected      int
	Starred       []string
	SettingsOpen  bool
	OnSelect      func(index int)
	OnToggleStar  func(id string)
	OnReturnFocus func(window ...*ui.Context)
}

// Current 返回有效下标对应的模型。
func Current(models []Model, idx int) Model {
	if idx < 0 || idx >= len(models) {
		idx = 0
	}
	return models[idx]
}

// IndexByID 查找模型 ID 在列表中的位置；找不到返回 -1。
func IndexByID(models []Model, id string) int {
	for i, m := range models {
		if m.ID == id {
			return i
		}
	}
	return -1
}

func modelGroupsAll(models []Model) []modelGroup {
	var groups []modelGroup
	byProvider := map[string]int{}
	for i, m := range models {
		if gi, ok := byProvider[m.Provider]; ok {
			groups[gi].models = append(groups[gi].models, i)
			continue
		}
		byProvider[m.Provider] = len(groups)
		groups = append(groups, modelGroup{provider: m.Provider, models: []int{i}})
	}
	return groups
}

func isModelStarred(starred []string, id string) bool {
	for _, s := range starred {
		if s == id {
			return true
		}
	}
	return false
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
// 不分大小写、忽略空格/下划线/连字符；供应商名命中保留整组，否则匹配模型显示名或 ModelID。
func filterModelGroups(models []Model, groups []modelGroup, query string) []modelGroup {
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
			m := models[idx]
			if hit(m.Name) || hit(m.ModelID) {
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
func housesOfGroups(models []Model, groups []modelGroup) []Brand {
	seen := map[Brand]bool{}
	var houses []Brand
	hasOther := false
	for _, g := range groups {
		for _, idx := range g.models {
			m := models[idx]
			b := BrandOfModel(m.ModelID, m.Name)
			if seen[b] {
				continue
			}
			seen[b] = true
			if b == BrandOther {
				hasOther = true
			} else {
				houses = append(houses, b)
			}
		}
	}
	if hasOther {
		houses = append(houses, BrandOther)
	}
	return houses
}

func filterModelHouse(models []Model, groups []modelGroup, house Brand) []modelGroup {
	var out []modelGroup
	for _, g := range groups {
		var matched []int
		for _, idx := range g.models {
			m := models[idx]
			if BrandOfModel(m.ModelID, m.Name) == house {
				matched = append(matched, idx)
			}
		}
		if len(matched) > 0 {
			out = append(out, modelGroup{provider: g.provider, models: matched})
		}
	}
	return out
}

func favouriteIndices(models []Model, groups []modelGroup, starred []string) []int {
	if len(starred) == 0 {
		return nil
	}
	inGroups := map[string]int{}
	for _, g := range groups {
		for _, idx := range g.models {
			inGroups[models[idx].ID] = idx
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

func ambiguousModelNames(models []Model, groups []modelGroup) map[string]bool {
	seen := map[string]string{}
	clashes := map[string]bool{}
	for _, g := range groups {
		for _, idx := range g.models {
			key := strings.ToLower(strings.TrimSpace(models[idx].Name))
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

func (s *State) openMenu(c *ui.Context, modelCount int, fromSettings bool) {
	s.open = true
	s.fromSettings = fromSettings
	s.query = ""
	s.prevQuery = ""
	s.pick = railPickAll
	s.active = 0
	s.keyed = false
	s.scroll = ui.ScrollState{}
	s.lastPtr = ui.Point{X: -1, Y: -1}
	if modelCount >= menuSearchFrom {
		s.searchHandle.Focus(c)
	}
	c.Invalidate()
}

func (s *State) closeMenu(c *ui.Context, props Props) {
	if !s.open {
		return
	}
	fromSettings := s.fromSettings
	s.open = false
	if !fromSettings && !props.SettingsOpen && props.OnReturnFocus != nil {
		props.OnReturnFocus(c)
	}
	c.Invalidate()
}

// BuildTrigger 对齐 Plume ModelTrigger：一个厂商标、一个名字、一个下拉箭头，其余在悬停提示里。
// 不带边框：输入框本身已经有一圈了。换模型时厂商标和名字一起翻落：新的从上面落下，旧的往下淡出。
func (s *State) BuildTrigger(c *ui.Context, p design.Palette, props Props) {
	model := Current(props.Models, props.Selected)
	clashes := ambiguousModelNames(props.Models, modelGroupsAll(props.Models))
	label := model.Name
	if clashes[strings.ToLower(strings.TrimSpace(model.Name))] {
		label = model.Provider + " · " + model.Name
	}
	brand := BrandOfModel(model.ModelID, model.Name)
	tip := fmt.Sprintf("%s · %s · %s 上下文", model.Provider, model.Name, model.Window)

	btn := ui.ButtonBase(c.Key("composer-model-btn")).Height(28).MaxWidth(260).Padding(0, 6, 0, 8).Radius(p.RBtn).Gap(4).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(tip)
	background := ui.Transparent
	if (s.open && !s.fromSettings) || btn.Hovered() {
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
		ui.Row(c.Key("composer-model-" + model.ID)).Gap(4).AlignItems(ui.Center).MinWidth(0).Transition(roll).Children(func() {
			BuildBrandIcon(c, brand, 13, p)
			ui.Text(c, label).FontSize(14).FontWeight(400).TextColor(p.Ink).SingleLine().MinWidth(0)
		})
		ui.Icon(c, design.IconChevronDown).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
	})
	s.btnBounds = btn.Bounds()
	s.btnHovered = btn.Hovered()
	if btn.Clicked() {
		if s.open && !s.fromSettings {
			s.closeMenu(c, props)
		} else {
			s.openMenu(c, len(props.Models), false)
		}
	}
}

// BuildSettingsSelect 对齐 Plume ModelSelect：设置页「默认模型」下拉按钮，点开共用同一份 ModelMenu。
func (s *State) BuildSettingsSelect(c *ui.Context, p design.Palette, props Props) {
	model := Current(props.Models, props.Selected)
	clashes := ambiguousModelNames(props.Models, modelGroupsAll(props.Models))
	label := model.Name
	if clashes[strings.ToLower(strings.TrimSpace(model.Name))] {
		label = model.Name + " · " + model.Provider
	}
	tip := fmt.Sprintf("%s · %s · %s 上下文", model.Provider, model.Name, model.Window)

	openHere := s.open && s.fromSettings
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
	s.selectBounds = btn.Bounds()
	s.selectHovered = btn.Hovered()
	if btn.Clicked() {
		if openHere {
			s.closeMenu(c, props)
		} else {
			s.openMenu(c, len(props.Models), true)
		}
	}
}

// BuildMenu 对齐 Plume ModelMenu + ModelRail + MenuSearch + Popover：
// - 模型 >= 8 时顶部固定 34px 搜索框（MenuSearch）+ 固定高度 420px 避免过滤时卡片上下跳动；
// - 厂商 >= 2 且可搜索时左侧加一列厂商标（ModelRail），卡片宽度 380px（否则 272px）；
// - 支持方向键 / 回车 / Escape（先清搜索再关闭）、鼠标悬停与键盘共享高亮且滚动不抢焦点、长模型名右边渐隐与悬停跑马灯、悬停窗口↔收藏星交换。
func (s *State) BuildMenu(c *ui.Context, p design.Palette, forSettings bool, props Props) {
	// 关上时不再构建卡片，退场由卡片自己的过渡播完（只重绘）。
	if s.fromSettings != forSettings || !s.open {
		return
	}

	// 查询文字变化时把高亮和滚动位置重置回第一行（对齐 ModelMenu.tsx:309-312）。
	if s.query != s.prevQuery {
		s.prevQuery = s.query
		s.active = 0
		s.scroll.Y = 0
	}

	groups := modelGroupsAll(props.Models)
	clashes := ambiguousModelNames(props.Models, groups)
	total := len(props.Models)
	searchable := total >= menuSearchFrom
	houses := housesOfGroups(props.Models, groups)
	hasStarred := len(favouriteIndices(props.Models, groups, props.Starred)) > 0
	railed := searchable && len(houses) >= 2

	// 选的那一项不在了（最后一颗星取消了、厂商不存在了）就回到全部。
	view := s.pick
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
			if railPick(h) == view {
				found = true
				break
			}
		}
		if !found {
			view = railPickAll
		}
	}
	s.pick = view

	baseGroups := groups
	if view != railPickAll && view != railPickFavourites {
		baseGroups = filterModelHouse(props.Models, groups, Brand(view))
	}
	shown := filterModelGroups(props.Models, baseGroups, s.query)

	var sections []menuSection
	if view == railPickFavourites {
		if favs := favouriteIndices(props.Models, shown, props.Starred); len(favs) > 0 {
			sections = append(sections, menuSection{key: "__favourites__", title: "收藏", models: favs, foldable: false})
		}
	} else {
		if s.query == "" && view == railPickAll {
			if favs := favouriteIndices(props.Models, groups, props.Starred); len(favs) > 0 {
				sections = append(sections, menuSection{key: "__favourites__", title: "收藏", models: favs, foldable: false})
			}
		}
		for _, g := range shown {
			sections = append(sections, menuSection{key: g.provider, title: g.provider, models: g.models, foldable: true})
		}
	}

	opened := func(sec menuSection) bool {
		return !sec.foldable || s.query != "" || !s.collapsed[sec.key]
	}

	var reachable []int
	starts := map[string]int{}
	for _, sec := range sections {
		if !opened(sec) {
			continue
		}
		starts[sec.key] = len(reachable)
		reachable = append(reachable, sec.models...)
	}

	at := s.active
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
	menuW := menuWideWidth
	if railed {
		menuW = menuRailWidth
	}
	maxW := max(float32(220), winW-menuEdgeMargin*2)
	if menuW > maxW {
		menuW = maxW
	}

	anchor := s.btnBounds
	triggerHovered := s.btnHovered
	if forSettings {
		anchor = s.selectBounds
		triggerHovered = s.selectHovered
	}

	topEdge := max(menuEdgeMargin, design.MainToolbarHeight+menuGap)
	spaceAbove := max(float32(120), anchor.Y-menuGap-topEdge)
	spaceBelow := max(float32(120), winH-(anchor.Y+anchor.H)-menuGap-menuEdgeMargin)

	placeBottom := forSettings
	if forSettings {
		if spaceBelow < min(menuMaxHeight, spaceAbove) && spaceAbove > spaceBelow {
			placeBottom = false
		}
	} else {
		if spaceAbove < min(menuMaxHeight, spaceBelow) && spaceBelow > spaceAbove {
			placeBottom = true
		}
	}

	availH := spaceAbove
	if placeBottom {
		availH = spaceBelow
	}
	cardMaxH := min(menuMaxHeight, availH)

	var desiredLeft float32
	if forSettings {
		desiredLeft = anchor.X + anchor.W - menuW
	} else {
		desiredLeft = anchor.X
	}
	left := min(max(menuEdgeMargin, desiredLeft), max(menuEdgeMargin, winW-menuW-menuEdgeMargin))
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
	rowRadius := max(float32(0), p.RCard-menuInset)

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
			card.Top(anchor.Y + anchor.H + menuGap)
		} else {
			card.Bottom(winH - anchor.Y + menuGap)
		}
		if searchable {
			card.Height(cardMaxH)
		} else {
			card.MaxHeight(cardMaxH)
		}

		// 追踪卡片坐标系内的指针位移：只有指针真的动了才把高亮交给悬停行，避免方向键滚动把高亮拽回静止鼠标底下。
		pointerMoved := false
		if px, py, over := card.PointerPosition(); over {
			if px != s.lastPtr.X || py != s.lastPtr.Y {
				s.lastPtr = ui.Point{X: px, Y: py}
				pointerMoved = true
			}
		}

		if card.PressedOutside() && !triggerHovered {
			s.closeMenu(c, props)
		}
		if card.OverlayShortcut(0, ui.KeyEscape) {
			if s.query != "" {
				s.query = ""
				s.prevQuery = ""
				s.active = 0
				s.scroll.Y = 0
			} else {
				s.closeMenu(c, props)
			}
		}
		if searchable && len(reachable) > 0 {
			if card.OverlayShortcut(0, ui.KeyDown) {
				s.active = (at + 1) % len(reachable)
				s.keyed = true
			}
			if card.OverlayShortcut(0, ui.KeyUp) {
				s.active = (at + len(reachable) - 1) % len(reachable)
				s.keyed = true
			}
			if card.OverlayShortcut(0, ui.KeyEnter) && at >= 0 && at < len(reachable) {
				if props.OnSelect != nil {
					props.OnSelect(reachable[at])
				}
				s.closeMenu(c, props)
			}
		}

		card.Children(func() {
			// 1. 顶部搜索框（Popover header 槽位，列表滚动时固定不动）
			if searchable {
				s.buildSearch(c, p, props, reachable, at)
			}

			// 2. 主体：左侧厂商标（aside 槽位）+ 右侧滚动列表（Scroller + MenuBody）
			bodyRow := ui.Row(c.Key("model-menu-body")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch)
			bodyRow.Children(func() {
				if railed {
					s.buildRail(c, houses, hasStarred, view, p)
				}

				// Scroller 包装盒：四边 4px 外边距（.plume-menu-scroll），垂直溢出时加边缘渐隐与 12px 右内衬让开滑块。
				scrollWrap := ui.Box(c.Key("model-scroll-wrap")).Grow(1).MinWidth(0).MinHeight(0).Margin(menuInset)
				overflowing := s.scroll.MaxY > 0.5
				topFade := !searchable && s.scroll.Y > 1
				bottomFade := overflowing && (s.scroll.MaxY-s.scroll.Y) > 1
				if wrapH := scrollWrap.Bounds().H; wrapH > 20 && (topFade || bottomFade) {
					tf := float32(0)
					if topFade {
						tf = min(min(float32(36), wrapH/5), s.scroll.Y) / wrapH
					}
					bf := float32(0)
					if bottomFade {
						bf = min(min(float32(48), wrapH/5), s.scroll.MaxY-s.scroll.Y) / wrapH
					}
					scrollWrap.MaskLinearGradient(verticalFadeMask(tf, bf))
				}

				scrollWrap.Children(func() {
					scroller := ui.Scroll(c.Key("model-menu-scroll")).Fill().TrackScroll(&s.scroll).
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
								s.buildSectionHead(c, section, folded, rowRadius, p)
								if folded {
									continue
								}
								baseIdx := starts[section.key]
								// 行与行之间留一丝空隙，填了底的那行读起来是一张自己的卡片。
								ui.Column(c).FillWidth().Gap(2).Children(func() {
									for offset, modelIndex := range section.models {
										flatIdx := baseIdx + offset
										shortcut := 0
										if !searchable && s.query == "" && flatIdx < menuShortcuts {
											shortcut = flatIdx + 1
										}
										if s.buildMenuRow(c, props, section.key, modelIndex, flatIdx, at, searchable, pointerMoved, clashes, shortcut, rowRadius, p) {
											if props.OnSelect != nil {
												props.OnSelect(modelIndex)
											}
											s.closeMenu(c, props)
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

// buildSearch 对齐 Plume MenuSearch：34px 高、13px 放大镜、无内框单行输入、清除钮、方向键/回车/Esc。
func (s *State) buildSearch(c *ui.Context, p design.Palette, props Props, reachable []int, at int) {
	ui.Row(c.Key("model-menu-search-bar")).FillWidth().Height(34).Shrink(0).Padding(0, 12).Gap(8).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat).Children(func() {
		ui.Icon(c, design.IconSearch).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key("model-menu-search-input"), &s.query).
			Label("搜索模型或供应商").
			Placeholder("搜索模型或供应商").
			PlaceholderColor(p.InkFaint).
			FontSize(14).TextColor(p.Ink).
			Grow(1).MinWidth(0).
			Bind(&s.searchHandle)
		if s.open {
			in.AutoFocus()
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				if len(reachable) > 0 {
					s.active = (at + 1) % len(reachable)
					s.keyed = true
				}
				return true
			case ui.KeyUp:
				if len(reachable) > 0 {
					s.active = (at + len(reachable) - 1) % len(reachable)
					s.keyed = true
				}
				return true
			case ui.KeyEnter:
				if at >= 0 && at < len(reachable) {
					if props.OnSelect != nil {
						props.OnSelect(reachable[at])
					}
					s.open = false
					if !s.fromSettings && !props.SettingsOpen && props.OnReturnFocus != nil {
						props.OnReturnFocus()
					}
				}
				return true
			case ui.KeyEscape:
				if k.Text() != "" {
					k.SetText("")
					s.query = ""
					s.prevQuery = ""
					s.active = 0
					s.scroll.Y = 0
					return true
				}
				return false
			}
			return false
		})
		if s.query != "" {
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
				s.query = ""
				s.prevQuery = ""
				s.active = 0
				s.scroll.Y = 0
				s.searchHandle.Focus(c)
			}
		}
	})
}

// buildRail 对齐 Plume ModelRail：左侧一列厂商筛选标（全部、可选收藏、分隔线、各厂商标），隐藏滚动条仍支持滚轮。
func (s *State) buildRail(c *ui.Context, houses []Brand, hasStarred bool, view railPick, p design.Palette) {
	ui.Box(c.Key("model-rail-aside")).Shrink(0).FillHeight().BorderWidth(0, 1, 0, 0).BorderColor(p.LineFloat).Children(func() {
		ui.Scroll(c.Key("model-rail-scroll")).FillHeight().Scrollbars(false).Children(func() {
			ui.Column(c).Padding(6).Gap(2).AlignItems(ui.Center).Children(func() {
				s.buildRailButton(c, "rail-all", "全部模型", view == railPickAll, p, func(fg ui.Color) {
					ui.Icon(c, design.IconGrid2x2).Size(15, 15).TextColor(fg)
				}, func() {
					s.pick = railPickAll
				})
				if hasStarred {
					s.buildRailButton(c, "rail-fav", "收藏", view == railPickFavourites, p, func(fg ui.Color) {
						ui.Icon(c, design.IconStar).Size(15, 15).TextColor(fg)
					}, func() {
						s.pick = railPickFavourites
					})
				}
				// 分隔线：my-1 h-px w-5 shrink-0 bg-line-float
				ui.Box(c).Margin(4, 0).Size(20, 1).Shrink(0).Background(p.LineFloat)

				for _, house := range houses {
					h := house
					s.buildRailButton(c, "rail-"+string(h), BrandDisplayName(h), view == railPick(h), p, func(_ ui.Color) {
						BuildBrandIcon(c, h, 16, p)
					}, func() {
						s.pick = railPick(h)
					})
				}
			})
		})
	})
}

func (s *State) buildRailButton(c *ui.Context, key, label string, active bool, p design.Palette, icon func(fg ui.Color), onPress func()) {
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
		s.active = 0
		s.scroll.Y = 0
		s.searchHandle.Focus(c)
	}
}

// buildSectionHead 对齐 Plume SectionHead：收藏列表是一行带实心星的小标题；供应商的标题也是它的折叠开关，
// 折起来时数量仍然显示，只有箭头会动。
func (s *State) buildSectionHead(c *ui.Context, section menuSection, folded bool, rowRadius float32, p design.Palette) {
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
		if s.collapsed == nil {
			s.collapsed = map[string]bool{}
		}
		s.collapsed[section.key] = !folded
	}
}

// buildMenuRow 对齐 Plume ModelItem + models.css：28px 一行，厂商标 · 名字（渐隐+悬停滚读）· 可选数字 · 上下文/收藏星。
// 返回这一行有没有被选中（点在星上不算）。
func (s *State) buildMenuRow(
	c *ui.Context,
	props Props,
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
	model := props.Models[modelIndex]
	selected := props.Selected == modelIndex
	key := fmt.Sprintf("model-row-%s-%d", sectionKey, modelIndex)

	row := ui.Row(c.Key(key)).FillWidth().Height(menuRowHeight).Radius(rowRadius).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	if searchable && pointerMoved && hovered {
		s.active = flatIdx
		activeIdx = flatIdx
	}
	isActive := searchable && flatIdx == activeIdx
	if searchable && s.keyed && isActive {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
		s.keyed = false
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

	displayLabel := model.Name
	if clashes[strings.ToLower(strings.TrimSpace(model.Name))] {
		displayLabel = model.Name + " · " + model.Provider
	}
	brand := BrandOfModel(model.ModelID, model.Name)
	starred := isModelStarred(props.Starred, model.ID)

	starClicked := false
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).FillHeight().Padding(0, 4, 0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
				BuildBrandIcon(c, brand, 14, p)
			})
			design.PlumeScrollText(c, key+"-name", displayLabel, 14, 400, p.Ink, hovered)
		})

		if !searchable && s.query == "" {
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
			ui.Text(c, model.Window).Font("monospace").FontSize(12).TextColor(p.InkFaint).
				AnimatePose(windowPose, swapAnim).IgnoreInput(true)

			tip := "收藏"
			if starred {
				tip = "取消收藏"
			}
			star := ui.ButtonBase(c.Key(key+"-star")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(p.RSM).
				Padding(0, 12, 0, 0).AlignItems(ui.Center).Justify(ui.End).Cursor(ui.CursorPointer).
				Label(tip+" "+model.Name).Tooltip(tip).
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
				if props.OnToggleStar != nil {
					props.OnToggleStar(model.ID)
				}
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
