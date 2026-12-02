// popover_menu.go 提供浮层内通用搜索条、菜单项行、分割线、分组标签与空态视图组件。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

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

	applyHoverColors(btn.Background(bg), p)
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
