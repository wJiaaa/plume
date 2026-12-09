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
	ReserveCheckSlot      bool // 为 true 时右侧恒定预留 16px 勾选槽，避免未选中项与选中项右侧元数据错位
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

// MenuItem 渲染浮层菜单项，自动处理同心圆角、悬停/按下/激活/危险/禁用五态与勾选标记。
func MenuItem(p theme.Palette, spec MenuItemSpec) ui.Element {
	rowRadius := PopoverRowRadius(p)
	label := spec.Label
	if label == "" {
		label = spec.Title
	}
	twoLine := spec.Subtitle != ""

	baseBg := s.Transparent
	hoverBg := s.Color{}
	pressBg := s.Color{}
	textCol := p.Ink
	baseIconCol := p.Icon
	hoverIconCol := p.Ink
	pressIconCol := p.Ink

	switch {
	case spec.Disabled:
		textCol = p.InkMuted
		baseIconCol = p.InkFaint
		hoverIconCol = p.InkFaint
		pressIconCol = p.InkFaint
	case spec.Danger:
		textCol = p.Danger
		baseIconCol = p.Danger
		hoverIconCol = p.Danger
		pressIconCol = p.Danger
		if spec.Active {
			baseBg = p.Danger.Alpha(0.12)
		}
		if !spec.DisableHoverHighlight {
			hoverBg = p.Danger.Alpha(0.12)
		}
		pressBg = p.Danger.Alpha(0.16)
	default:
		if spec.Active {
			baseBg = p.CardHover
			if spec.AccentIconActive {
				baseIconCol = p.Accent
			} else {
				baseIconCol = p.Ink
			}
		}
		if !spec.DisableHoverHighlight {
			hoverBg = p.CardHover
			if spec.AccentIconActive {
				hoverIconCol = p.Accent
			}
		} else {
			hoverIconCol = baseIconCol
		}
		pressBg = p.Elevated
	}
	if spec.IconColor.IsSet() && !spec.Disabled {
		baseIconCol = spec.IconColor
		hoverIconCol = spec.IconColor
		pressIconCol = spec.IconColor
	}

	activeBg := p.CardHover
	if spec.Danger {
		activeBg = p.Danger.Alpha(0.12)
	} else if spec.Disabled {
		activeBg = s.Transparent
	}
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Radius(rowRadius),
		theme.HoverAttr(p.Animating),
	}
	if spec.ActiveFunc != nil {
		readActive := spec.ActiveFunc
		attrs = append(attrs, s.Background(func() s.Color {
			if readActive() {
				return activeBg
			}
			return baseBg
		}))
	} else {
		attrs = append(attrs, s.Background(baseBg))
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
		if hoverBg.IsSet() {
			attrs = append(attrs, s.Hover(s.Background(hoverBg)))
		}
		if pressBg.IsSet() {
			attrs = append(attrs, s.Pressed(s.Background(pressBg)))
		}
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
		if !trailingCol.IsSet() || trailingCol.A == 0 {
			trailingCol = p.Accent
		}
	}
	if trailingIcon != nil {
		if trailingSize <= 0 {
			trailingSize = 13
		}
		if !trailingCol.IsSet() || trailingCol.A == 0 {
			trailingCol = p.InkFaint
		}
	}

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
				iconBoxAttrs := []s.Attr{s.NoShrink(true), s.TextColor(baseIconCol)}
				if !spec.Disabled {
					if hoverIconCol != baseIconCol {
						iconBoxAttrs = append(iconBoxAttrs, s.GroupHover(s.TextColor(hoverIconCol)))
					}
					if pressIconCol != baseIconCol {
						iconBoxAttrs = append(iconBoxAttrs, s.GroupPressed(s.TextColor(pressIconCol)))
					}
				}
				if slotW > 0 {
					iconBoxAttrs = append(iconBoxAttrs, s.Width(slotW), s.Align(s.Center), s.Justify(s.Center))
				} else if spec.MultilineSubtitle {
					iconBoxAttrs = append(iconBoxAttrs, s.Padding(2, 0, 0, 0))
				}
				ui.Box().Style(iconBoxAttrs...).Children(func() {
					action.AnimatedIconGroup(iconKey+"-ico", spec.Icon, iconSize, s.Color{}, p.Reduced || spec.Disabled)
				})
			}

			titleAttrs := []s.Attr{s.FontSize(titleSize), s.TextColor(textCol), s.SingleLine(true)}
			if titleWeight > 0 {
				titleAttrs = append(titleAttrs, s.FontWeight(titleWeight))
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
					subAttrs := []s.Attr{s.TextColor(p.InkFaint)}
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
				ui.Text(spec.TrailingText).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
			}
			if spec.Badge != "" {
				ui.Box().Style(s.NoShrink(true), s.Padding(1, 5), s.Radius(p.RSM), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
					ui.Text(spec.Badge).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true))
				})
			}
			if trailingIcon != nil {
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
func MenuSeparator(p theme.Palette) {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(5, 8), s.Background(p.LineFloat.Alpha(0.60)))
}

// MenuSection 渲染菜单分组小标题。
func MenuSection(p theme.Palette, key, title string, topPad float32) {
	if topPad <= 0 {
		topPad = theme.Space4
	}
	box := ui.Row()
	if key != "" {
		box = box.Key(key)
	}
	box.Style(s.Width(s.Fill), s.Padding(topPad, theme.Space8, theme.Space2, theme.Space8)).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true))
	})
}

// MenuEmpty 渲染浮层列表无数据或无匹配项时的居中提示。
func MenuEmpty(p theme.Palette, text string) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space20, theme.Space10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(text).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkFaint))
	})
}
