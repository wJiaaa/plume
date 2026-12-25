// menu.go 提供浮层菜单通用条目、分隔线、分组标题与空态提示组件。
package overlay

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// MenuItemSpec 描述浮层菜单里的单行或双行条目，供下拉、右键与补全菜单共用。
type MenuItemSpec struct {
	Key                   string
	Title                 func() string
	Subtitle              func() string
	MultilineSubtitle     bool
	Label                 func() string
	Tooltip               func() string
	Icon                  *ui.SVG
	IconSize              float32
	LeadingImage          ui.ImageSource // 可选前置位图/矢量图像（如外部编辑器应用图标），优先于 Icon
	LeadingImageSize      float32        // 0 时默认 15
	IconSlotWidth         float32        // 0 时单行默认 18，负值表示直接贴合图标宽度
	IconColor             func(theme.Palette) s.Color
	TitleSize             float32
	TitleWeight           s.Weight
	Monospace             bool
	Selected              func() bool // 可选勾选态判定（nil 表示未选中；非空时零重建切换勾选图标与字重）
	ReserveCheckSlot      bool        // 为 true 时右侧恒定预留 16px 勾选槽，避免未选中项与选中项右侧元数据错位
	Active                func() bool // 可选键盘激活判定（nil 表示未激活；非空时零重建切换高亮）
	DisableHoverHighlight bool
	AccentIconActive      bool
	Danger                bool
	Disabled              bool
	TrailingIcon          *ui.SVG
	TrailingSize          float32
	TrailingText          func() string
	Badge                 func() string
	Ref                   *ui.Element       // 可选元素引用捕获（替代 0.x 的 Anchor *ui.Handle）
	PointerGate           *PointerHoverGate // 可选键鼠防抢焦门控（启用后由行自身 OnPointerMove 判定真实位移，零冒泡依赖）
	OnHover               func()
	OnClick               func()
}

type menuItemColors struct {
	baseBg, activeBg, hoverBg, pressBg                  s.Color
	textCol                                             s.Color
	baseIconCol, activeIconCol, hoverIconCol, pressIcon s.Color
}

func resolveMenuItemColors(cur theme.Palette, spec MenuItemSpec) menuItemColors {
	tone := primitive.ToneGhost
	if spec.Danger {
		tone = primitive.ToneDangerGhost
	}
	col := primitive.ResolveBoxColors(cur, tone, true, false, spec.Disabled)
	mc := menuItemColors{
		baseBg:        s.Transparent,
		activeBg:      col.Bg,
		hoverBg:       col.HoverBg,
		pressBg:       col.PressBg,
		textCol:       col.Fg,
		baseIconCol:   cur.Icon,
		activeIconCol: cur.Ink,
		hoverIconCol:  cur.Ink,
		pressIcon:     cur.Ink,
	}
	switch {
	case spec.Disabled:
		mc.textCol = cur.InkMuted
		mc.baseIconCol = cur.InkFaint
		mc.activeIconCol = cur.InkFaint
		mc.hoverIconCol = cur.InkFaint
		mc.pressIcon = cur.InkFaint
	case spec.Danger:
		mc.baseIconCol = col.Fg
		mc.activeIconCol = col.Fg
		mc.hoverIconCol = col.Fg
		mc.pressIcon = col.Fg
		if spec.DisableHoverHighlight {
			mc.hoverBg = s.Color{}
		}
	default:
		if spec.AccentIconActive {
			mc.activeIconCol = cur.Accent
		}
		if spec.DisableHoverHighlight {
			mc.hoverBg = s.Color{}
			mc.hoverIconCol = mc.baseIconCol
		} else if spec.AccentIconActive {
			mc.hoverIconCol = cur.Accent
		}
	}
	if spec.IconColor != nil && !spec.Disabled {
		if ic := spec.IconColor(cur); ic.IsSet() {
			mc.baseIconCol = ic
			mc.activeIconCol = ic
			mc.hoverIconCol = ic
			mc.pressIcon = ic
		}
	}
	return mc
}

func menuItemLook(r ui.Reader[theme.Palette], spec MenuItemSpec) (primitive.BoxTone, []s.Attr) {
	extra := []s.Attr{s.Radius(PopoverRowRadius())}
	if spec.Disabled {
		extra = append(extra, s.Opacity(0.45))
	}
	if !spec.DisableHoverHighlight {
		tone := primitive.ToneGhost
		if spec.Danger {
			tone = primitive.ToneDangerGhost
		}
		return tone, extra
	}
	extra = append(extra, theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		mc := resolveMenuItemColors(cur, spec)
		parts := []s.Attr{theme.HoverAttr(cur.Animating)}
		if !spec.Disabled && mc.pressBg.IsSet() {
			parts = append(parts, s.Pressed(s.Background(mc.pressBg)))
		}
		return s.Of(parts...)
	}))
	if spec.Active != nil {
		readActive := spec.Active
		extra = append(extra, s.Background(func() s.Color {
			mc := resolveMenuItemColors(r.Get(), spec)
			if readActive() {
				return mc.activeBg
			}
			return mc.baseBg
		}))
	}
	return primitive.ToneBare, extra
}

func menuItemRowMetrics(spec MenuItemSpec, twoLine bool) (height float32, pad s.Attr) {
	if !twoLine {
		return PopoverMenuRowH, s.Padding(0, 8)
	}
	if spec.MultilineSubtitle {
		return 0, s.Padding(7, 10)
	}
	return 0, s.Padding(5, 8)
}

func hasValidMenuImage(src ui.ImageSource) bool {
	if src == nil {
		return false
	}
	switch img := src.(type) {
	case *ui.Bitmap:
		return img != nil
	case *ui.SVG:
		return img != nil
	default:
		w, h := ui.ImageSize(src)
		return w > 0 && h > 0
	}
}

func renderMenuItemLeadingIcon(r ui.Reader[theme.Palette], spec MenuItemSpec, twoLine bool) {
	if hasValidMenuImage(spec.LeadingImage) {
		imgSize := spec.LeadingImageSize
		if imgSize <= 0 {
			imgSize = 15
		}
		slotW := spec.IconSlotWidth
		if slotW == 0 && !twoLine {
			slotW = 18
		}
		boxAttrs := []s.Attr{s.NoShrink(true)}
		if slotW > 0 {
			boxAttrs = append(boxAttrs, s.Width(slotW), s.Align(s.Center), s.Justify(s.Center))
		}
		src := spec.LeadingImage
		ui.Box().Style(boxAttrs...).Children(func() {
			ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Style(s.Width(imgSize), s.Height(imgSize), s.NoShrink(true))
		})
		return
	}
	if spec.Icon == nil {
		return
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		if twoLine {
			iconSize = 14
		} else {
			iconSize = 15
		}
	}
	slotW := spec.IconSlotWidth
	if slotW == 0 && !twoLine {
		slotW = 18
	}
	iconKey := spec.Key
	if iconKey == "" && spec.Title != nil {
		iconKey = ui.Untrack(spec.Title)
	}
	iconBoxAttrs := []s.Attr{
		s.NoShrink(true),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			mc := resolveMenuItemColors(cur, spec)
			a := []s.Attr{s.TextColor(mc.baseIconCol)}
			if spec.Active != nil && mc.activeIconCol != mc.baseIconCol {
				a = append(a, s.When(spec.Active, s.TextColor(mc.activeIconCol)))
			}
			if !spec.Disabled {
				if mc.hoverIconCol != mc.baseIconCol {
					a = append(a, s.GroupHover(s.TextColor(mc.hoverIconCol)))
				}
				if mc.pressIcon != mc.baseIconCol {
					a = append(a, s.GroupPressed(s.TextColor(mc.pressIcon)))
				}
			}
			return s.Of(a...)
		}),
	}
	if slotW > 0 {
		iconBoxAttrs = append(iconBoxAttrs, s.Width(slotW), s.Align(s.Center), s.Justify(s.Center))
	} else if spec.MultilineSubtitle {
		iconBoxAttrs = append(iconBoxAttrs, s.Padding(2, 0, 0, 0))
	}
	ui.Box().Style(iconBoxAttrs...).Children(func() {
		if spec.Disabled {
			ui.Icon(spec.Icon).Style(s.Width(iconSize), s.Height(iconSize))
			return
		}
		action.AnimatedIconGroup(iconKey+"-ico", spec.Icon, iconSize, s.Color{})
	})
}

func renderMenuItemLabels(r ui.Reader[theme.Palette], spec MenuItemSpec, twoLine bool, inkFaint func() s.Color) {
	titleSize := spec.TitleSize
	if titleSize <= 0 {
		if twoLine {
			titleSize = theme.FontControl
		} else {
			titleSize = theme.FontTitle
		}
	}
	titleWeight := spec.TitleWeight
	if titleWeight <= 0 && twoLine {
		titleWeight = theme.WeightMedium
	}
	titleAttrs := []s.Attr{
		s.FontSize(titleSize),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			return resolveMenuItemColors(cur, spec).textCol
		})),
		s.SingleLine(true),
	}
	if titleWeight > 0 {
		titleAttrs = append(titleAttrs, s.FontWeight(titleWeight))
	} else if spec.Selected != nil {
		titleAttrs = append(titleAttrs, s.FontWeight(func() s.Weight {
			if spec.Selected() {
				return theme.WeightMedium
			}
			return theme.WeightRegular
		}))
	}
	if spec.Monospace {
		titleAttrs = append(titleAttrs, s.Font("monospace"))
	}
	titleFn := spec.Title
	if titleFn == nil {
		titleFn = spec.Label
	}
	if titleFn == nil {
		titleFn = func() string { return "" }
	}
	if !twoLine {
		titleAttrs = append(titleAttrs, s.Grow(1), s.MinWidth(0))
		ui.Text(titleFn).Style(titleAttrs...)
		return
	}
	gap := float32(1)
	if spec.MultilineSubtitle {
		gap = 2
	}
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(gap)).Children(func() {
		ui.Text(titleFn).Style(titleAttrs...)
		subAttrs := []s.Attr{s.TextColor(inkFaint)}
		if spec.MultilineSubtitle {
			subAttrs = append(subAttrs, s.FontSize(theme.FontCaption), s.LineHeight(1.4))
		} else {
			subAttrs = append(subAttrs, s.FontSize(theme.FontLabel), s.SingleLine(true))
		}
		ui.Text(spec.Subtitle).Style(subAttrs...)
	})
}

func renderMenuItemTrailing(r ui.Reader[theme.Palette], spec MenuItemSpec, twoLine bool, inkFaint func() s.Color) {
	if spec.TrailingText != nil {
		ui.Show(func() bool { return spec.TrailingText() != "" }, func() {
			ui.Text(spec.TrailingText).Style(
				s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true),
			)
		})
	}
	if spec.Badge != nil {
		ui.Show(func() bool { return spec.Badge() != "" }, func() {
			ui.Box().Style(
				s.NoShrink(true), s.Padding(1, 5), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
				}),
			).Children(func() {
				ui.Text(spec.Badge).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.SingleLine(true))
			})
		})
	}
	if spec.TrailingIcon == nil && spec.Selected != nil {
		checkSize := spec.TrailingSize
		if checkSize <= 0 {
			checkSize = 13.5
			if twoLine {
				checkSize = 14
			}
		}
		checkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
		if spec.MultilineSubtitle {
			ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
				renderMenuCheckSlot(spec.ReserveCheckSlot, spec.Selected, checkSize, checkCol)
			})
			return
		}
		renderMenuCheckSlot(spec.ReserveCheckSlot, spec.Selected, checkSize, checkCol)
		return
	}
	if spec.TrailingIcon != nil {
		trailingSize := spec.TrailingSize
		if trailingSize <= 0 {
			trailingSize = 13
		}
		trailingCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
		if spec.MultilineSubtitle {
			ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
				ui.Icon(spec.TrailingIcon).Style(s.Width(trailingSize), s.Height(trailingSize), s.TextColor(trailingCol))
			})
			return
		}
		ui.Icon(spec.TrailingIcon).Style(
			s.Width(trailingSize), s.Height(trailingSize), s.TextColor(trailingCol), s.NoShrink(true),
		)
		return
	}
	if spec.ReserveCheckSlot {
		ui.Box().Style(s.Width(MenuCheckSlotWidth), s.NoShrink(true))
	}
}

func resolveMenuItemTexts(spec *MenuItemSpec) (labelFn func() string, twoLine bool) {
	if spec.Title == nil && spec.Label != nil {
		spec.Title = spec.Label
	}
	if spec.Title == nil {
		spec.Title = func() string { return "" }
	}
	labelFn = spec.Label
	if labelFn == nil {
		labelFn = spec.Title
	}
	twoLine = spec.Subtitle != nil && ui.Untrack(spec.Subtitle) != ""
	return labelFn, twoLine
}

// MenuItem 渲染浮层菜单项，自动处理同心圆角、悬停/按下/激活/危险/禁用五态与勾选标记。
func MenuItem(spec MenuItemSpec) ui.Element {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	labelFn, twoLine := resolveMenuItemTexts(&spec)
	tone, extra := menuItemLook(r, spec)
	height, pad := menuItemRowMetrics(spec, twoLine)

	var tooltipFn func() string
	if !spec.Disabled && spec.Tooltip != nil {
		tooltipFn = spec.Tooltip
	}
	var disFn func() bool
	if spec.Disabled {
		disFn = func() bool { return true }
	}
	var activeFn func() bool
	if tone != primitive.ToneBare {
		activeFn = spec.Active
	}
	var onClick func()
	if !spec.Disabled {
		onClick = spec.OnClick
	}
	rowAlign := s.Center
	if spec.MultilineSubtitle {
		rowAlign = s.Start
	}

	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        spec.Key,
		Label:      labelFn,
		Tooltip:    tooltipFn,
		Tone:       tone,
		Radius:     primitive.RadiusMenuItem,
		Height:     height,
		FillWidth:  true,
		Padding:    pad,
		Role:       ui.RoleMenuItem,
		Active:     activeFn,
		Disabled:   disFn,
		ExtraStyle: extra,
		Ref:        spec.Ref,
		OnHover:    menuItemHoverHandler(spec.Disabled, spec.PointerGate, spec.OnHover),
		OnClick:    onClick,
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(rowAlign)).Children(func() {
				renderMenuItemLeadingIcon(r, spec, twoLine)
				renderMenuItemLabels(r, spec, twoLine, inkFaint)
				renderMenuItemTrailing(r, spec, twoLine, inkFaint)
			})
		},
	})
	bindMenuItemPointerMove(btn, spec.Disabled, spec.PointerGate, spec.OnHover)
	return btn
}

// BindMenuItem 为既有菜单项宿主元素（如 MyGo MenuBase 返回的 m.Item()）绑定 Plume 统一菜单外观、
// 焦点/按下反馈、图标文字排布与右侧勾选槽；保留宿主自带的 OnHover 焦点跟随与选后关层语义。
func BindMenuItem(el ui.Element, spec MenuItemSpec) ui.Element {
	if !el.Valid() {
		return el
	}
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	labelFn, twoLine := resolveMenuItemTexts(&spec)
	height, pad := menuItemRowMetrics(spec, twoLine)
	controlCursor := theme.ControlCursor()

	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Align(s.Center),
		pad,
		s.Radius(PopoverRowRadius()),
		s.Cursor(func() s.CursorShape {
			if spec.Disabled {
				return s.CursorDefault
			}
			return controlCursor()
		}),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			mc := resolveMenuItemColors(cur, spec)
			parts := []s.Attr{
				s.Background(mc.baseBg),
				s.TextColor(mc.textCol),
				theme.HoverAttr(cur.Animating),
			}
			if !spec.Disabled {
				// 因为 MenuBase 悬停与方向键统一通过移动焦点驱动高亮，所以仅用 Focused 着色，避免键鼠双重高亮。
				if mc.hoverBg.IsSet() {
					parts = append(parts, s.Focused(s.Background(mc.hoverBg)))
				}
				if mc.pressBg.IsSet() {
					parts = append(parts, s.Pressed(s.Background(mc.pressBg)))
				}
			}
			return s.Of(parts...)
		}),
	}
	if height > 0 {
		attrs = append(attrs, s.Height(height))
	}
	if spec.Disabled {
		attrs = append(attrs, s.Opacity(0.45))
	}

	if spec.Key != "" {
		el.Key(spec.Key)
	}
	// MenuBase 菜单项以 Satin 背景填充表达焦点高亮，关闭默认外轮廓聚焦环。
	el.Style(attrs...).Label(labelFn).Group().FocusRing(false)
	if spec.Disabled {
		el.Disabled(true).DimDisabled(false)
	}
	if spec.Selected != nil {
		el.Checked(spec.Selected)
	}
	if !spec.Disabled && spec.Tooltip != nil {
		el.Tooltip(spec.Tooltip)
	}
	if spec.Ref != nil {
		el.Ref(spec.Ref)
	}
	// 仅在存在业务点击回调时覆写 OnClick，避免清空 m.Item() 默认 clickable 行为；
	// m.Item() 的选后关层挂在内部 choose 钩子中，始终先于 OnClick 执行。
	if !spec.Disabled && spec.OnClick != nil {
		el.OnClick(spec.OnClick)
	}
	// 因为 MyGo popupBase.key 导航滚动触发 rehover 时不会刷新 p.rest，静止鼠标下条目会经 OnHover 抢走焦点，
	// 所以改由真实指针移动（OnPointerMove）同步焦点高亮，彻底免疫滚动重算抢焦。
	el.OnHover(nil)
	if !spec.Disabled {
		el.OnPointerMove(func(_, _ float32) {
			el.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
		})
	}
	rowAlign := s.Center
	if spec.MultilineSubtitle {
		rowAlign = s.Start
	}
	el.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(rowAlign)).Children(func() {
			renderMenuItemLeadingIcon(r, spec, twoLine)
			renderMenuItemLabels(r, spec, twoLine, inkFaint)
			renderMenuItemTrailing(r, spec, twoLine, inkFaint)
		})
	})
	return el
}

// StyleMenuSeparator 为菜单分隔线元素（如 MenuBase 的 m.Separator()）应用统一 1px 细分隔线样式。
func StyleMenuSeparator(el ui.Element) ui.Element {
	if !el.Valid() {
		return el
	}
	r := theme.Reader()
	return el.Style(
		s.Width(s.Fill),
		s.Height(1),
		s.Margin(5, 8),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineFloat.Alpha(0.60) })),
	)
}

// MenuSeparator 渲染菜单分组间的 1px 细分隔线。
func MenuSeparator() {
	StyleMenuSeparator(ui.Box().Role(ui.RoleSeparator))
}

// MenuSection 渲染菜单分组小标题，title 支持静态字符串与响应式读取器。
func MenuSection[L ui.StringValue](key string, title L, topPad float32) {
	r := theme.Reader()
	if topPad <= 0 {
		topPad = theme.Space4
	}
	box := ui.Row()
	if key != "" {
		box = box.Key(key)
	}
	box.Style(s.Width(s.Fill), s.Padding(topPad, theme.Space8, theme.Space2, theme.Space8)).Children(func() {
		ui.Text(title).Style(
			s.FontSize(theme.FontLabel),
			s.FontWeight(theme.WeightMedium),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			s.SingleLine(true),
		)
	})
}

// MenuEmpty 渲染浮层列表无数据或无匹配项时的居中提示，text 支持静态字符串与响应式读取器。
func MenuEmpty[L ui.StringValue](text L) {
	r := theme.Reader()
	ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.FontControl), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
	})
}
