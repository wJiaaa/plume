// menu.go 提供浮层菜单通用条目、分隔线、分组标题与空态提示组件。
package overlay

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MenuItemSpec 描述浮层菜单里的单行或双行条目，供下拉、右键与补全菜单共用。
type MenuItemSpec struct {
	Key                   string
	Title                 string
	Subtitle              string
	MultilineSubtitle     bool
	Label                 string
	Tooltip               string
	Icon                  *ui.SVG
	IconSize              float32
	IconSlotWidth         float32 // 0 时单行默认 18，负值表示直接贴合图标宽度
	IconColor             s.Color
	TitleSize             float32
	TitleWeight           s.Weight
	Monospace             bool
	Selected              bool
	SelectedFunc          func() bool // 可选响应式勾选态判定（非空时零重建切换勾选图标与字重）
	ReserveCheckSlot      bool        // 为 true 时右侧恒定预留 16px 勾选槽，避免未选中项与选中项右侧元数据错位
	Active                bool
	ActiveFunc            func() bool // 可选响应式键盘激活判定（非空时零重建切换高亮）
	DisableHoverHighlight bool
	AccentIconActive      bool
	Danger                bool
	Disabled              bool
	TrailingIcon          *ui.SVG
	TrailingSize          float32
	TrailingColor         s.Color
	TrailingText          string
	Badge                 string
	Ref                   *ui.Element       // 可选元素引用捕获（替代 0.x 的 Anchor *ui.Handle）
	PointerGate           *PointerHoverGate // 可选键鼠防抢焦门控（启用后由行自身 OnPointerMove 判定真实位移，零冒泡依赖）
	OnHover               func()
	OnClick               func()
}

type menuItemColors struct {
	baseBg, activeBg, hoverBg, pressBg   s.Color
	textCol                              s.Color
	baseIconCol, hoverIconCol, pressIcon s.Color
}

func resolveMenuItemColors(cur theme.Palette, spec MenuItemSpec) menuItemColors {
	mc := menuItemColors{
		baseBg:       s.Transparent,
		activeBg:     cur.CardHover,
		textCol:      cur.Ink,
		baseIconCol:  cur.Icon,
		hoverIconCol: cur.Ink,
		pressIcon:    cur.Ink,
	}
	switch {
	case spec.Disabled:
		mc.activeBg = s.Transparent
		mc.textCol = cur.InkMuted
		mc.baseIconCol = cur.InkFaint
		mc.hoverIconCol = cur.InkFaint
		mc.pressIcon = cur.InkFaint
	case spec.Danger:
		mc.activeBg = cur.Danger.Alpha(0.12)
		mc.textCol = cur.Danger
		mc.baseIconCol = cur.Danger
		mc.hoverIconCol = cur.Danger
		mc.pressIcon = cur.Danger
		if spec.Active {
			mc.baseBg = cur.Danger.Alpha(0.12)
		}
		if !spec.DisableHoverHighlight {
			mc.hoverBg = cur.Danger.Alpha(0.12)
		}
		mc.pressBg = cur.Danger.Alpha(0.16)
	default:
		if spec.Active {
			mc.baseBg = cur.CardHover
			if spec.AccentIconActive {
				mc.baseIconCol = cur.Accent
			} else {
				mc.baseIconCol = cur.Ink
			}
		}
		if !spec.DisableHoverHighlight {
			mc.hoverBg = cur.CardHover
			if spec.AccentIconActive {
				mc.hoverIconCol = cur.Accent
			}
		} else {
			mc.hoverIconCol = mc.baseIconCol
		}
		mc.pressBg = cur.Elevated
	}
	if spec.IconColor.IsSet() && !spec.Disabled {
		mc.baseIconCol = spec.IconColor
		mc.hoverIconCol = spec.IconColor
		mc.pressIcon = spec.IconColor
	}
	return mc
}

// MenuItem 渲染浮层菜单项，自动处理同心圆角、悬停/按下/激活/危险/禁用五态与勾选标记。
func MenuItem(spec MenuItemSpec) ui.Element {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	label := spec.Label
	if label == "" {
		label = spec.Title
	}
	twoLine := spec.Subtitle != ""

	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Radius(PopoverRowRadius()),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			mc := resolveMenuItemColors(cur, spec)
			a := []s.Attr{theme.HoverAttr(cur.Animating)}
			if !spec.Disabled {
				if mc.hoverBg.IsSet() {
					a = append(a, s.Hover(s.Background(mc.hoverBg)))
				}
				if mc.pressBg.IsSet() {
					a = append(a, s.Pressed(s.Background(mc.pressBg)))
				}
			}
			return s.Of(a...)
		}),
	}
	if spec.ActiveFunc != nil {
		readActive := spec.ActiveFunc
		attrs = append(attrs, s.Background(func() s.Color {
			mc := resolveMenuItemColors(r.Get(), spec)
			if readActive() {
				return mc.activeBg
			}
			return mc.baseBg
		}))
	} else {
		attrs = append(attrs, s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			return resolveMenuItemColors(cur, spec).baseBg
		})))
	}
	if twoLine {
		if spec.MultilineSubtitle {
			attrs = append(attrs, s.Padding(7, 10))
		} else {
			attrs = append(attrs, s.Padding(5, 8))
		}
	} else {
		attrs = append(attrs, s.Height(PopoverMenuRowH), s.Padding(0, 8))
	}
	if spec.Disabled {
		attrs = append(attrs, s.Opacity(0.45))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...).Role(ui.RoleMenuItem).Label(label).Disabled(spec.Disabled)
	if !spec.Disabled {
		btn.Group()
		if spec.Tooltip != "" {
			btn.Tooltip(spec.Tooltip)
		}
		bindMenuItemHover(btn, spec.PointerGate, spec.OnHover)
	}
	if spec.Ref != nil {
		btn.Ref(spec.Ref)
	}

	titleSize := spec.TitleSize
	if titleSize <= 0 {
		if twoLine {
			titleSize = theme.FontControl
		} else {
			titleSize = theme.FontTitle
		}
	}
	titleWeight := spec.TitleWeight
	if titleWeight <= 0 && (twoLine || spec.Selected) {
		titleWeight = theme.WeightMedium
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

	trailingIcon := spec.TrailingIcon
	trailingSize := spec.TrailingSize
	defaultTrailingAccent := trailingIcon == nil && spec.Selected
	if defaultTrailingAccent {
		trailingIcon = icons.Check
		if trailingSize <= 0 {
			if twoLine {
				trailingSize = 14
			} else {
				trailingSize = 13.5
			}
		}
	}
	if trailingIcon != nil && trailingSize <= 0 {
		trailingSize = 13
	}
	trailingCol := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		if spec.TrailingColor.IsSet() && spec.TrailingColor.A > 0 {
			return spec.TrailingColor
		}
		if defaultTrailingAccent {
			return cur.Accent
		}
		return cur.InkFaint
	})

	btn.Children(func() {
		align := s.Center
		if spec.MultilineSubtitle {
			align = s.Start
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(align)).Children(func() {
			if spec.Icon != nil {
				iconKey := spec.Key
				if iconKey == "" {
					iconKey = spec.Title
				}
				iconBoxAttrs := []s.Attr{
					s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						mc := resolveMenuItemColors(cur, spec)
						a := []s.Attr{s.TextColor(mc.baseIconCol)}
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
					} else {
						action.AnimatedIconGroup(iconKey+"-ico", spec.Icon, iconSize, s.Color{})
					}
				})
			}

			titleAttrs := []s.Attr{
				s.FontSize(titleSize),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return resolveMenuItemColors(cur, spec).textCol })),
				s.SingleLine(true),
			}
			if titleWeight > 0 {
				titleAttrs = append(titleAttrs, s.FontWeight(titleWeight))
			} else if spec.SelectedFunc != nil {
				titleAttrs = append(titleAttrs, s.FontWeight(func() s.Weight {
					if spec.SelectedFunc() {
						return theme.WeightMedium
					}
					return theme.WeightRegular
				}))
			}
			if spec.Monospace {
				titleAttrs = append(titleAttrs, s.Font("monospace"))
			}

			if twoLine {
				gap := float32(1)
				if spec.MultilineSubtitle {
					gap = 2
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(gap)).Children(func() {
					ui.Text(spec.Title).Style(titleAttrs...)
					subAttrs := []s.Attr{s.TextColor(inkFaint)}
					if spec.MultilineSubtitle {
						subAttrs = append(subAttrs, s.FontSize(theme.FontCaption), s.LineHeight(1.4))
					} else {
						subAttrs = append(subAttrs, s.FontSize(theme.FontLabel), s.SingleLine(true))
					}
					ui.Text(spec.Subtitle).Style(subAttrs...)
				})
			} else {
				titleAttrs = append(titleAttrs, s.Grow(1), s.MinWidth(0))
				ui.Text(spec.Title).Style(titleAttrs...)
			}

			if spec.TrailingText != "" {
				ui.Text(spec.TrailingText).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
			}
			if spec.Badge != "" {
				ui.Box().Style(
					s.NoShrink(true), s.Padding(1, 5), s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
					}),
				).Children(func() {
					ui.Text(spec.Badge).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.SingleLine(true))
				})
			}
			if spec.TrailingIcon == nil && spec.SelectedFunc != nil {
				checkSize := spec.TrailingSize
				if checkSize <= 0 {
					checkSize = 13.5
					if twoLine {
						checkSize = 14
					}
				}
				checkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color {
					if spec.TrailingColor.IsSet() && spec.TrailingColor.A > 0 {
						return spec.TrailingColor
					}
					return cur.Accent
				})
				if spec.MultilineSubtitle {
					ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
						renderMenuCheckSlot(spec.ReserveCheckSlot, false, spec.SelectedFunc, checkSize, checkCol)
					})
				} else {
					renderMenuCheckSlot(spec.ReserveCheckSlot, false, spec.SelectedFunc, checkSize, checkCol)
				}
			} else if trailingIcon != nil {
				if spec.ReserveCheckSlot && spec.TrailingIcon == nil {
					slotAttrs := []s.Attr{s.Width(MenuCheckSlotWidth), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)}
					if spec.MultilineSubtitle {
						slotAttrs = append(slotAttrs, s.Padding(2, 0, 0, 0))
					}
					ui.Box().Style(slotAttrs...).Children(func() {
						ui.Icon(trailingIcon).Style(s.Width(trailingSize), s.Height(trailingSize), s.TextColor(trailingCol))
					})
				} else if spec.MultilineSubtitle {
					ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
						ui.Icon(trailingIcon).Style(s.Width(trailingSize), s.Height(trailingSize), s.TextColor(trailingCol))
					})
				} else {
					ui.Icon(trailingIcon).Style(s.Width(trailingSize), s.Height(trailingSize), s.TextColor(trailingCol), s.NoShrink(true))
				}
			} else if spec.ReserveCheckSlot {
				ui.Box().Style(s.Width(MenuCheckSlotWidth), s.NoShrink(true))
			}
		})
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}

// MenuSeparator 渲染菜单分组间的 1px 细分隔线。
func MenuSeparator() {
	r := theme.Reader()
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(5, 8), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineFloat.Alpha(0.60) })))
}

// MenuSection 渲染菜单分组小标题。
func MenuSection(key, title string, topPad float32) {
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

// MenuEmpty 渲染浮层列表无数据或无匹配项时的居中提示。
func MenuEmpty(text string) {
	r := theme.Reader()
	ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.FontControl), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
	})
}
