// menu.go 提供浮层菜单通用条目、分隔线、分组标题与空态提示组件。
package overlay

import (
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
	IconColor             ui.Color
	TitleSize             float32
	TitleWeight           int
	Monospace             bool
	Selected              bool
	Active                bool
	DisableHoverHighlight bool
	AccentIconActive      bool
	Danger                bool
	Disabled              bool
	TrailingIcon          *ui.SVG
	TrailingSize          float32
	TrailingColor         ui.Color
	TrailingText          string
	Badge                 string
	Anchor                *ui.Handle
	OnHover               func()
	OnClick               func()
}

// MenuItem 渲染浮层菜单项，自动处理同心圆角、悬停/按下/激活/危险/禁用五态与勾选标记。
func MenuItem(c *ui.Context, p theme.Palette, spec MenuItemSpec) ui.Element {
	rowRadius := PopoverRowRadius(p)
	label := spec.Label
	if label == "" {
		label = spec.Title
	}
	twoLine := spec.Subtitle != ""

	btn := ui.ButtonBase(c.Key(spec.Key)).FillWidth().Radius(rowRadius).
		Role(ui.RoleMenuItem).Label(label).Disabled(spec.Disabled)
	if twoLine {
		if spec.MultilineSubtitle {
			btn.Padding(7, 10)
		} else {
			btn.Padding(5, 8)
		}
	} else {
		btn.Height(PopoverMenuRowH).Padding(0, 8)
	}
	if !spec.Disabled {
		btn.Cursor(ui.CursorPointer)
		if spec.Tooltip != "" {
			btn.Tooltip(spec.Tooltip)
		}
	}
	if spec.Anchor != nil {
		btn.Bind(spec.Anchor)
	}

	hovered := !spec.Disabled && btn.Hovered()
	pressed := !spec.Disabled && btn.Pressed()
	if hovered && spec.OnHover != nil {
		spec.OnHover()
	}
	isActive := spec.Active || (!spec.DisableHoverHighlight && hovered)

	bg := ui.Transparent
	textCol := p.Ink
	iconCol := p.Icon
	switch {
	case spec.Disabled:
		btn.Opacity(0.45)
		textCol = p.InkMuted
		iconCol = p.InkFaint
	case spec.Danger:
		textCol = p.Danger
		iconCol = p.Danger
		if pressed {
			bg = p.Danger.Alpha(0.16)
		} else if isActive {
			bg = p.Danger.Alpha(0.12)
		}
	default:
		if pressed {
			bg = p.Elevated
			iconCol = p.Ink
		} else if isActive {
			bg = p.CardHover
			if spec.AccentIconActive {
				iconCol = p.Accent
			} else {
				iconCol = p.Ink
			}
		}
	}
	if spec.IconColor != (ui.Color{}) && !spec.Disabled {
		iconCol = spec.IconColor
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
	if titleWeight <= 0 && twoLine {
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
	trailingCol := spec.TrailingColor
	if trailingIcon == nil && spec.Selected {
		trailingIcon = icons.Check
		if trailingSize <= 0 {
			if twoLine {
				trailingSize = 14
			} else {
				trailingSize = 13.5
			}
		}
		if trailingCol == (ui.Color{}) {
			trailingCol = p.Accent
		}
	}
	if trailingIcon != nil {
		if trailingSize <= 0 {
			trailingSize = 13
		}
		if trailingCol == (ui.Color{}) {
			trailingCol = p.InkFaint
		}
	}

	p.Hover(btn.Background(bg))
	btn.Children(func() {
		align := ui.Center
		if spec.MultilineSubtitle {
			align = ui.Start
		}
		ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(align).Children(func() {
			if spec.Icon != nil {
				iconKey := spec.Key
				if iconKey == "" {
					iconKey = spec.Title
				}
				if slotW > 0 {
					ui.Box(c).Width(slotW).Shrink(0).Center().Children(func() {
						action.AnimatedIcon(c, iconKey+"-ico", spec.Icon, iconSize, iconCol, hovered, p.Reduced)
					})
				} else if spec.MultilineSubtitle {
					ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
						action.AnimatedIcon(c, iconKey+"-ico", spec.Icon, iconSize, iconCol, hovered, p.Reduced)
					})
				} else {
					action.AnimatedIcon(c, iconKey+"-ico", spec.Icon, iconSize, iconCol, hovered, p.Reduced)
				}
			}

			if twoLine {
				gap := float32(1)
				if spec.MultilineSubtitle {
					gap = 2
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(gap).Children(func() {
					t := ui.Text(c, spec.Title).FontSize(titleSize).TextColor(textCol).SingleLine()
					if titleWeight > 0 {
						t.FontWeight(titleWeight)
					}
					if spec.Monospace {
						t.Font("monospace")
					}
					sub := ui.Text(c, spec.Subtitle).TextColor(p.InkFaint)
					if spec.MultilineSubtitle {
						sub.FontSize(theme.FontCaption).LineHeight(1.4)
					} else {
						sub.FontSize(theme.FontLabel).SingleLine()
					}
				})
			} else {
				t := ui.Text(c, spec.Title).FontSize(titleSize).TextColor(textCol).SingleLine().Grow(1).MinWidth(0)
				if titleWeight > 0 {
					t.FontWeight(titleWeight)
				}
				if spec.Monospace {
					t.Font("monospace")
				}
			}

			if spec.TrailingText != "" {
				ui.Text(c, spec.TrailingText).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
			if spec.Badge != "" {
				ui.Box(c).Shrink(0).Padding(1, 5).Radius(p.RSM).Background(p.Card).Border(1, p.LineSoft).Children(func() {
					ui.Text(c, spec.Badge).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
				})
			}
			if trailingIcon != nil {
				if spec.MultilineSubtitle {
					ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, trailingIcon).Size(trailingSize, trailingSize).TextColor(trailingCol)
					})
				} else {
					ui.Icon(c, trailingIcon).Size(trailingSize, trailingSize).TextColor(trailingCol).Shrink(0)
				}
			}
		})
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}

// MenuSeparator 渲染菜单分组间的 1px 细分隔线。
func MenuSeparator(c *ui.Context, p theme.Palette) {
	ui.Box(c).FillWidth().Height(1).Margin(5, 8).Background(p.LineFloat.Alpha(0.60))
}

// MenuSection 渲染菜单分组小标题。
func MenuSection(c *ui.Context, p theme.Palette, key, title string, topPad float32) {
	if topPad <= 0 {
		topPad = theme.Space4
	}
	var box ui.Element
	if key != "" {
		box = ui.Row(c.Key(key))
	} else {
		box = ui.Row(c)
	}
	box.FillWidth().Padding(topPad, theme.Space8, theme.Space2, theme.Space8).Children(func() {
		ui.Text(c, title).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(p.InkFaint).SingleLine()
	})
}

// MenuEmpty 渲染浮层列表无数据或无匹配项时的居中提示。
func MenuEmpty(c *ui.Context, p theme.Palette, text string) {
	ui.Box(c).FillWidth().Padding(theme.Space20, theme.Space10).Center().Children(func() {
		ui.Text(c, text).FontSize(theme.FontControl).TextColor(p.InkFaint)
	})
}
