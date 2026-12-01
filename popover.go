package main

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
)

// popover.go 提供全应用共用的锚点浮层组件（对齐旧 Plume packages/client/ui/src/overlay/Popover.tsx）：
// - 基于 MyGo 原生 AttachTo 在单次布局中按卡片真实宽高定位，杜绝手写 estH 估算导致的遮挡触发器或跳动；
// - 统一四档标准宽度（compact / default / wide / panel）、8px 呼吸缝、12px 窗口边缘留白与 340px 列表上限；
// - 自动在窗口边界翻边（上↔下、右↔左）与避边，支持主对话列边界约束，不让输入框弹层跨进右侧面板；
// - 统一 header / aside / body / footer 槽位、内置可缩高滚动区与渐隐边、自适应方向的缩放/位移进出场动效，
//   以及点击外部（原生排除锚点触发器）与 Escape 关闭。

const (
	popoverGap        float32 = 8   // 弹层与锚点控件之间的呼吸缝（Popover GAP）
	popoverEdgeMargin float32 = 12  // 弹层与窗口四边的最小留白（Popover MARGIN）
	popoverMenuInset  float32 = 4   // 菜单正文四边内衬（--plume-menu-inset）
	popoverMenuRowH   float32 = 28  // 标准菜单行高（--plume-menu-row）
	popoverMaxHeight  float32 = 340 // 普通列表菜单默认上限（MENU_MAX_HEIGHT）

	// 标准宽度四档（对齐 Popover.tsx MENU_WIDTH）。
	popoverWidthCompact float32 = 190 // 纯动作菜单（会话菜单、项目菜单）
	popoverWidthDefault float32 = 224 // 普通下拉/单选菜单（思考档位）
	popoverWidthWide    float32 = 272 // 带搜索框、两行说明或滚动列表（权限模式、项目/分支选择、无 rail 模型菜单）
	popoverWidthPanel   float32 = 300 // 读数与详情面板（通知、上下文用量）
)

type popoverPlacement uint8

const (
	popoverTop popoverPlacement = iota
	popoverBottom
	popoverRight
)

type popoverAlign uint8

const (
	popoverAlignStart popoverAlign = iota
	popoverAlignCenter
	popoverAlignEnd
)

type popoverSurface uint8

const (
	// popoverSurfaceMenu 给滚动正文加四边 4px 内衬（popoverMenuInset）、细滚动条和边缘渐隐。
	popoverSurfaceMenu popoverSurface = iota
	// popoverSurfacePanel 把正文整块交给内容，不加外圈 4px 内衬和上下渐隐。
	popoverSurfacePanel
)

type popoverSpec struct {
	key string

	// 锚点：控件弹层传 anchorHandle；右键菜单等点锚点设 fromPoint=true 并传 point。
	anchorHandle ui.Handle
	fromPoint    bool
	point        ui.Point

	placement popoverPlacement
	align     popoverAlign
	// noGap 为 true 时不留呼吸缝（默认点锚点为 0、控件锚点为 popoverGap）。
	noGap     bool
	width     float32
	height    float32
	maxHeight float32

	// 可选所属列（如主对话区 chatPaneHandle）：列够宽时让弹层留在列内，不溢进右侧面板。
	columnHandle ui.Handle

	surface popoverSurface
	role    ui.Role
	label   string

	// 可选外部滚动状态；未传时由卡片内部 ui.Local 托管。
	scrollState *ui.ScrollState

	header func()
	aside  func()
	body   func(card ui.Element)
	footer func()

	// handleEscape 为 true 时由 onCard 自行处理 Escape（如先清空搜索词再关闭）。
	handleEscape bool
	onClose      func()
	onCard       func(card ui.Element)
}

// popoverRowRadius 返回与浮层卡片同心的行圆角（卡片圆角减去 4px 内衬）。
func popoverRowRadius(p palette) float32 {
	return max(float32(0), p.rCard-popoverMenuInset)
}

// applyPopoverShadow 施加轻盈贴合的浮层阴影（避免双层高透明度阴影在底边叠出灰带）。
func applyPopoverShadow(el ui.Element, p palette) {
	if p.dark {
		el.Shadow(0, 4, 14, -2, ui.RGBA(0, 0, 0, 0.22)).Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.14))
		return
	}
	el.Shadow(0, 4, 12, -2, ui.RGBA(0, 0, 0, 0.06)).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.04))
}

func popoverAnchors(placement popoverPlacement, align popoverAlign) (at, self ui.Anchor) {
	switch placement {
	case popoverBottom:
		switch align {
		case popoverAlignCenter:
			return ui.AnchorBottom, ui.AnchorTop
		case popoverAlignEnd:
			return ui.AnchorBottomEnd, ui.AnchorTopEnd
		default:
			return ui.AnchorBottomStart, ui.AnchorTopStart
		}
	case popoverRight:
		switch align {
		case popoverAlignCenter:
			return ui.AnchorEnd, ui.AnchorStart
		case popoverAlignEnd:
			return ui.AnchorBottomEnd, ui.AnchorBottomStart
		default:
			return ui.AnchorTopEnd, ui.AnchorTopStart
		}
	default: // popoverTop
		switch align {
		case popoverAlignCenter:
			return ui.AnchorTop, ui.AnchorBottom
		case popoverAlignEnd:
			return ui.AnchorTopEnd, ui.AnchorBottomEnd
		default:
			return ui.AnchorTopStart, ui.AnchorBottomStart
		}
	}
}

// popoverMotion 返回与首选方向匹配且可随 AttachTo 翻边自动镜像的 satin 浮层过渡。
func popoverMotion(placement popoverPlacement) ui.ElementTransition {
	pop := motion.Popover()
	enter, exit := *pop.Enter, *pop.Exit
	enter.Flip, exit.Flip = true, true
	switch placement {
	case popoverTop:
		// 向上展开：从下方 6px 轻轻浮起；翻到下方时 MyGo 自动镜像为 -6px。
		enter.X, exit.X = 0, 0
		enter.Y, exit.Y = 6, 6
	case popoverRight:
		// 向右展开：从左侧 6px 轻轻滑出；翻到左侧时 MyGo 自动镜像为 +6px。
		enter.X, exit.X = -6, -6
		enter.Y, exit.Y = 0, 0
	default: // popoverBottom
		enter.X, exit.X = 0, 0
		enter.Y, exit.Y = -6, -6
	}
	pop.Enter, pop.Exit = &enter, &exit
	return pop
}

// predictAttachAlongAxis 镜像 MyGo layout.go alongTarget 的一维定位逻辑，
// 用于在需要列边界约束时算出水平偏移修正量。
func predictAttachAlongAxis(t0, tsize, at, self, size, limit, edge float32) float32 {
	pos := func(a, s float32) float32 { return t0 + a*tsize - s*size }
	over := func(v float32) float32 {
		return max(float32(0), edge-v) + max(float32(0), v+size-(limit-edge))
	}
	p := pos(at, self)
	if over(p) > 0 {
		if q := pos(1-at, 1-self); over(q) < over(p) {
			p = q
		}
	}
	if over(p) > 0 {
		p = max(edge, min(p, limit-edge-size))
	}
	return p
}

func alignFraction(align popoverAlign) float32 {
	switch align {
	case popoverAlignCenter:
		return 0.5
	case popoverAlignEnd:
		return 1
	default:
		return 0
	}
}

// buildPopover 在顶层 Overlay 中构建并定位一个锚点浮层。
func (a *app) buildPopover(c *ui.Context, p palette, spec popoverSpec) {
	var anchorEl ui.Element
	if !spec.fromPoint {
		anchorEl = c.Resolve(spec.anchorHandle)
		if !anchorEl.Valid() {
			// 触发元素已不在本帧视图中（例如侧栏收起或切换会话），安静收起避免漂到左上角。
			if spec.onClose != nil {
				spec.onClose()
			}
			return
		}
	}

	winW, winH := c.Size()
	availW := max(float32(160), winW-popoverEdgeMargin*2)
	cardW := spec.width
	if cardW <= 0 && (spec.role == 0 || spec.role == ui.RoleMenu || spec.role == ui.RoleList) {
		cardW = popoverWidthCompact
	}
	if cardW > 0 {
		cardW = min(cardW, availW)
	}

	gap := popoverGap
	if spec.fromPoint || spec.noGap {
		gap = 0
	}

	role := spec.role
	if role == 0 {
		role = ui.RoleMenu
	}

	at, self := popoverAnchors(spec.placement, spec.align)
	popTrans := popoverMotion(spec.placement)

	ui.Overlay(c, func() {
		target := anchorEl
		if spec.fromPoint {
			px := min(max(float32(0), spec.point.X), max(float32(0), winW))
			py := min(max(float32(0), spec.point.Y), max(float32(0), winH))
			target = ui.Box(c.Key(spec.key+"-pt")).Absolute().Left(px).Top(py).Size(0, 0).IgnoreInput(true)
		}

		card := ui.Column(c.Key(spec.key)).
			AlignItems(ui.Stretch).
			AttachTo(target, at, self).
			AttachEdgeMargin(popoverEdgeMargin).
			AttachedOrigin().
			Radius(p.rCard).
			Background(p.float).
			Border(1, p.lineFloat).
			Clip().
			Transition(popTrans).
			Role(role).
			Label(spec.label)
		applyPopoverShadow(card, p)

		if cardW > 0 {
			card.Width(cardW)
		} else {
			card.MaxWidth(availW)
		}
		if spec.height > 0 {
			card.Height(spec.height)
		} else if spec.maxHeight > 0 {
			card.MaxHeight(spec.maxHeight)
		}

		// 按方向加外边距：MyGo AttachTo 在翻边时会自动取反该方向偏移，保持双侧等距呼吸缝。
		if gap > 0 {
			switch spec.placement {
			case popoverTop:
				card.Margin(0, 0, gap, 0)
			case popoverBottom:
				card.Margin(gap, 0, 0, 0)
			case popoverRight:
				bottomMargin := float32(0)
				if spec.align == popoverAlignStart && spec.surface == popoverSurfaceMenu && spec.header == nil {
					// 补偿卡片 1px 边框 + 4px 内衬，使右侧弹出的菜单首行与触发行水平平齐；
					// 靠近窗口底边翻边时 AttachTo 会对称镜像该偏移。
					bottomMargin = popoverMenuInset + 1
				}
				card.Margin(0, 0, bottomMargin, gap)
			}
		}

		// 垂直方向弹层若有列边界且列足够宽，保持留在所属列内，不压过隔壁侧面板（对齐 Popover.tsx columnBounds）。
		if !spec.fromPoint && spec.placement != popoverRight && cardW > 0 {
			col := spec.columnHandle.Bounds(c)
			t := target.Bounds()
			if col.W > 0 && t.W > 0 && col.W-8 >= cardW {
				colLeft := max(popoverEdgeMargin, col.X+4)
				colRight := min(winW-popoverEdgeMargin, col.X+col.W-4)
				if colRight-colLeft >= cardW {
					f := alignFraction(spec.align)
					predicted := predictAttachAlongAxis(t.X, t.W, f, f, cardW, winW, popoverEdgeMargin)
					want := min(max(colLeft, predicted), colRight-cardW)
					if dx := want - predicted; math.Abs(float64(dx)) > 0.5 {
						card.Left(dx)
					}
				}
			}
		}

		if spec.onClose != nil {
			if card.PressedOutside() || (!spec.handleEscape && card.OverlayShortcut(0, ui.KeyEscape)) {
				spec.onClose()
			}
		}
		if spec.onCard != nil {
			spec.onCard(card)
		}

		scrollState := spec.scrollState
		if scrollState == nil {
			scrollState = ui.Local(card, "popover-scroll", func() ui.ScrollState { return ui.ScrollState{} })
		}

		buildScrollBody := func() {
			scrollWrap := ui.Column(c.Key(spec.key + "-scroll-wrap")).Grow(1).Shrink(1).MinWidth(0).MinHeight(0)
			if spec.surface == popoverSurfaceMenu {
				scrollWrap.Margin(popoverMenuInset)
			}
			overflowing := scrollState.MaxY > 0.5
			if spec.surface == popoverSurfaceMenu {
				topFade := spec.header == nil && scrollState.Y > 1
				bottomFade := overflowing && spec.footer == nil && (scrollState.MaxY-scrollState.Y) > 1
				if wrapH := scrollWrap.Bounds().H; wrapH > 20 && (topFade || bottomFade) {
					tf := float32(0)
					if topFade {
						tf = min(min(float32(36), wrapH/5), scrollState.Y) / wrapH
					}
					bf := float32(0)
					if bottomFade {
						bf = min(min(float32(48), wrapH/5), scrollState.MaxY-scrollState.Y) / wrapH
					}
					scrollWrap.MaskLinearGradient(verticalFadeMask(tf, bf))
				}
			}

			scrollWrap.Children(func() {
				scroller := ui.Scroll(c.Key(spec.key + "-scroll")).FillWidth().Grow(1).Shrink(1).MinHeight(0).
					TrackScroll(scrollState).
					ScrollbarStyle(plumeSubtleScrollbarStyle(p, 8))
				scroller.Children(func() {
					content := ui.Column(c.Key(spec.key + "-body")).FillWidth()
					if spec.surface == popoverSurfaceMenu && overflowing {
						content.Padding(0, 12, 0, 0)
					}
					content.Children(func() {
						if spec.body != nil {
							spec.body(card)
						}
					})
				})
			})
		}

		card.Children(func() {
			if spec.header != nil {
				ui.Column(c.Key(spec.key+"-header")).FillWidth().Shrink(0).
					BorderWidth(0, 0, 1, 0).BorderColor(p.lineFloat).Children(spec.header)
			}
			if spec.aside != nil {
				ui.Row(c.Key(spec.key + "-middle")).FillWidth().Grow(1).Shrink(1).MinHeight(0).
					AlignItems(ui.Stretch).Children(func() {
					spec.aside()
					buildScrollBody()
				})
			} else {
				buildScrollBody()
			}
			if spec.footer != nil {
				ui.Column(c.Key(spec.key+"-footer")).FillWidth().Shrink(0).
					BorderWidth(1, 0, 0, 0).BorderColor(p.lineFloat).Children(spec.footer)
			}
		})
	})
}

// popoverSearchBarSpec 描述浮层顶部 34px 无内框搜索栏（对齐旧 Plume MenuSearch）。
type popoverSearchBarSpec struct {
	barKey      string
	inputKey    string
	clearKey    string
	query       *string
	handle      *ui.Handle
	placeholder string
	clearLabel  string
	fontSize    float32
	autoFocus   bool
	onKey       func(ui.TextKey) bool // 可选自定义按键处理；返回 true 时吞掉按键
	onEscape    func()                // 查询为空按 Esc 时触发（仅在 onKey 未拦截时）
	onClear     func()                // 点击清除按钮时的额外重置逻辑
}

// buildPopoverSearchBar 画浮层 header 槽位里的 34px 无内框搜索栏（对齐旧 Plume MenuSearch）。
// 下方的分隔线由 buildPopover 的 header 槽位统一绘制，这里不重复画边。
func buildPopoverSearchBar(c *ui.Context, key string, query *string, handle *ui.Handle, placeholder string, p palette, onEscape func()) {
	buildPopoverSearchBarEx(c, p, popoverSearchBarSpec{
		barKey:      key + "-bar",
		inputKey:    key + "-input",
		clearKey:    key + "-clear",
		query:       query,
		handle:      handle,
		placeholder: placeholder,
		clearLabel:  locales.In(c.Locale()).CommonClearSearch(),
		fontSize:    13.5,
		autoFocus:   true,
		onEscape:    onEscape,
	})
}

func buildPopoverSearchBarEx(c *ui.Context, p palette, spec popoverSearchBarSpec) {
	fontSize := spec.fontSize
	if fontSize <= 0 {
		fontSize = 13.5
	}
	clearLabel := spec.clearLabel
	if clearLabel == "" {
		clearLabel = locales.In(c.Locale()).CommonClearSearch()
	}
	ui.Row(c.Key(spec.barKey)).FillWidth().Height(34).Shrink(0).Padding(0, 12).Gap(8).
		AlignItems(ui.Center).Children(func() {
		ui.Icon(c, iconSearch).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(spec.inputKey), spec.query).
			Label(spec.placeholder).Placeholder(spec.placeholder).PlaceholderColor(p.inkFaint).
			FontSize(fontSize).TextColor(p.ink).Grow(1).MinWidth(0)
		if spec.handle != nil {
			in.Bind(spec.handle)
		}
		if spec.autoFocus {
			in.AutoFocus()
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if spec.onKey != nil && spec.onKey(k) {
				return true
			}
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				if *spec.query != "" {
					k.SetText("")
					*spec.query = ""
					if spec.onClear != nil {
						spec.onClear()
					}
					return true
				}
				if spec.onEscape != nil {
					spec.onEscape()
					return true
				}
			}
			return false
		})
		if *spec.query != "" {
			iconButton(c, p, iconButtonSpec{
				key:      spec.clearKey,
				icon:     iconClose,
				label:    clearLabel,
				size:     18,
				iconSize: 11,
				radius:   p.rSM,
				onClick: func() {
					*spec.query = ""
					if spec.onClear != nil {
						spec.onClear()
					}
					if spec.handle != nil {
						spec.handle.Focus(c)
					}
				},
			})
		}
	})
}

// popoverMenuItemSpec 描述浮层菜单里的单行或双行条目，供会话、项目、分支、权限、面板添加与自动补全菜单共用。
type popoverMenuItemSpec struct {
	key               string
	title             string
	subtitle          string
	multilineSubtitle bool
	label             string
	tooltip           string
	icon              *ui.SVG
	iconSize          float32
	iconSlotWidth     float32 // 0 时单行默认 18，负值表示直接贴合图标宽度
	iconColor         ui.Color
	titleSize         float32
	titleWeight       int
	monospace         bool
	selected          bool
	active            bool
	accentIconActive  bool
	danger            bool
	disabled          bool
	trailingIcon      *ui.SVG
	trailingSize      float32
	trailingColor     ui.Color
	trailingText      string
	badge             string
	anchor            *ui.Handle
	onHover           func()
	onClick           func()
}

func popoverMenuItem(c *ui.Context, p palette, spec popoverMenuItemSpec) ui.Element {
	rowRadius := popoverRowRadius(p)
	label := spec.label
	if label == "" {
		label = spec.title
	}
	twoLine := spec.subtitle != ""

	btn := ui.ButtonBase(c.Key(spec.key)).FillWidth().Radius(rowRadius).
		Role(ui.RoleMenuItem).Label(label).Disabled(spec.disabled)
	if twoLine {
		if spec.multilineSubtitle {
			btn.Padding(7, 10)
		} else {
			btn.Padding(5, 8)
		}
	} else {
		btn.Height(popoverMenuRowH).Padding(0, 8)
	}
	if !spec.disabled {
		btn.Cursor(ui.CursorPointer)
		if spec.tooltip != "" {
			btn.Tooltip(spec.tooltip)
		}
	}
	if spec.anchor != nil {
		btn.Bind(spec.anchor)
	}

	hovered := !spec.disabled && btn.Hovered()
	pressed := !spec.disabled && btn.Pressed()
	if hovered && spec.onHover != nil {
		spec.onHover()
	}
	isActive := spec.active || hovered

	bg := ui.Transparent
	textCol := p.ink
	iconCol := p.inkMuted
	switch {
	case spec.disabled:
		btn.Opacity(0.45)
		textCol = p.inkMuted
		iconCol = p.inkFaint
	case spec.danger:
		textCol = p.danger
		iconCol = p.danger
		if pressed {
			bg = p.danger.Alpha(0.16)
		} else if isActive {
			bg = p.danger.Alpha(0.12)
		}
	default:
		if pressed {
			bg = p.elevated
			iconCol = p.ink
		} else if isActive {
			bg = p.cardHover
			if spec.accentIconActive {
				iconCol = p.accent
			} else {
				iconCol = p.ink
			}
		}
	}
	if spec.iconColor != (ui.Color{}) && !spec.disabled {
		iconCol = spec.iconColor
	}

	titleSize := spec.titleSize
	if titleSize <= 0 {
		if twoLine {
			titleSize = 13
		} else {
			titleSize = 14
		}
	}
	titleWeight := spec.titleWeight
	if titleWeight <= 0 && twoLine {
		titleWeight = 500
	}
	iconSize := spec.iconSize
	if iconSize <= 0 {
		if twoLine {
			iconSize = 14
		} else {
			iconSize = 15
		}
	}
	slotW := spec.iconSlotWidth
	if slotW == 0 && !twoLine {
		slotW = 18
	}

	trailingIcon := spec.trailingIcon
	trailingSize := spec.trailingSize
	trailingCol := spec.trailingColor
	if trailingIcon == nil && spec.selected {
		trailingIcon = iconCheck
		if trailingSize <= 0 {
			if twoLine {
				trailingSize = 14
			} else {
				trailingSize = 13.5
			}
		}
		if trailingCol == (ui.Color{}) {
			trailingCol = p.accent
		}
	}
	if trailingIcon != nil {
		if trailingSize <= 0 {
			trailingSize = 13
		}
		if trailingCol == (ui.Color{}) {
			trailingCol = p.inkFaint
		}
	}

	btn.Background(bg).Transition(motion.HoverColors())
	btn.Children(func() {
		align := ui.Center
		if spec.multilineSubtitle {
			align = ui.Start
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(align).Children(func() {
			if spec.icon != nil {
				if slotW > 0 {
					ui.Box(c).Width(slotW).Shrink(0).Center().Children(func() {
						ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(iconCol)
					})
				} else if spec.multilineSubtitle {
					ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(iconCol)
					})
				} else {
					ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(iconCol).Shrink(0)
				}
			}

			if twoLine {
				gap := float32(1)
				if spec.multilineSubtitle {
					gap = 2
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(gap).Children(func() {
					t := ui.Text(c, spec.title).FontSize(titleSize).TextColor(textCol).SingleLine()
					if titleWeight > 0 {
						t.FontWeight(titleWeight)
					}
					if spec.monospace {
						t.Font("monospace")
					}
					sub := ui.Text(c, spec.subtitle).TextColor(p.inkFaint)
					if spec.multilineSubtitle {
						sub.FontSize(12).LineHeight(1.4)
					} else {
						sub.FontSize(11.5).SingleLine()
					}
				})
			} else {
				t := ui.Text(c, spec.title).FontSize(titleSize).TextColor(textCol).SingleLine().Grow(1).MinWidth(0)
				if titleWeight > 0 {
					t.FontWeight(titleWeight)
				}
				if spec.monospace {
					t.Font("monospace")
				}
			}

			if spec.trailingText != "" {
				ui.Text(c, spec.trailingText).FontSize(12).TextColor(p.inkFaint).SingleLine().Shrink(0)
			}
			if spec.badge != "" {
				ui.Box(c).Shrink(0).Padding(1, 5).Radius(p.rSM).Background(p.card).Border(1, p.lineSoft).Children(func() {
					ui.Text(c, spec.badge).FontSize(10.5).TextColor(p.inkFaint).SingleLine()
				})
			}
			if trailingIcon != nil {
				if spec.multilineSubtitle {
					ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, trailingIcon).Size(trailingSize, trailingSize).TextColor(trailingCol)
					})
				} else {
					ui.Icon(c, trailingIcon).Size(trailingSize, trailingSize).TextColor(trailingCol).Shrink(0)
				}
			}
		})
	})
	if !spec.disabled && spec.onClick != nil {
		btn.OnClick(spec.onClick)
	}
	return btn
}

// popoverMenuSeparator 画菜单分组间的 1px 细分隔线。
func popoverMenuSeparator(c *ui.Context, p palette) {
	ui.Box(c).FillWidth().Height(1).Margin(5, 8).Background(p.lineFloat.Alpha(0.60))
}

// popoverMenuSectionLabel 画菜单分组小标题。
func popoverMenuSectionLabel(c *ui.Context, key, title string, topPad float32, p palette) {
	if topPad <= 0 {
		topPad = 4
	}
	var box ui.Element
	if key != "" {
		box = ui.Row(c.Key(key))
	} else {
		box = ui.Row(c)
	}
	box.FillWidth().Padding(topPad, 8, 2, 8).Children(func() {
		ui.Text(c, title).FontSize(11.5).FontWeight(500).TextColor(p.inkFaint).SingleLine()
	})
}

// popoverMenuEmpty 画浮层列表无数据或无匹配项时的居中提示。
func popoverMenuEmpty(c *ui.Context, text string, p palette) {
	ui.Box(c).FillWidth().Padding(20, 10).Center().Children(func() {
		ui.Text(c, text).FontSize(13).TextColor(p.inkFaint)
	})
}
