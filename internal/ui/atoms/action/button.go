// button.go 提供全应用统一的动作按钮原语（扁平克制：无渐变、无彩色阴影、七档语义色 × 五档尺寸）。
package action

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ButtonTone 定义按钮的视觉强弱层级（一个操作区域建议至多放置一个 Primary）。
type ButtonTone uint8

const (
	ToneOutline       ButtonTone = iota // 透明底 + Line 描边 + Ink 字
	ToneCard                            // Card 底 + LineFloat/LineSoft 描边
	ToneSoft                            // Card 浅底 + Ink 字（无描边，对齐 Electron button.variant.soft）
	ToneSecondary                       // CardHover 底 + Ink 字（弹窗次操作钮）
	TonePrimary                         // Ink 实底 + Shell 字（主操作钮）
	ToneAccent                          // Accent 实底 + 白字（插件或特定强调动作）
	ToneDanger                          // Danger 实底 + 白字（不可逆危险主操作）
	ToneDangerOutline                   // 透明底 + Line→Danger 描边 + Danger 字
	ToneGhost                           // 透明底 + InkMuted→Ink（无框轻操作）
)

// ButtonSize 定义按钮五档高度刻度。
type ButtonSize uint8

const (
	SizeMD ButtonSize = iota // 28px（默认：设置与面板常规按钮）
	SizeXS                   // 22px，RSM（内联紧凑小按钮）
	SizeSM                   // 24px，RSM（行内小操作钮）
	SizeLG                   // 30px（审批条与提交按钮）
	SizeXL                   // 34px（弹窗底部动作按钮）
)

// ButtonSpec 描述文字或图标+文字动作按钮的外观、状态与点击回调。
type ButtonSpec struct {
	Key          string
	Label        string
	Tooltip      string
	Icon         *ui.SVG
	TrailingIcon *ui.SVG
	IconSize     float32
	Tone         ButtonTone
	Size         ButtonSize
	FontWeight   int
	MaxWidth     float32
	Keycaps      []string
	Pill         bool // 为真时采用全局 RPill 全胶囊圆角（对齐审批/对话框主次胶囊按钮规范）
	Disabled     bool
	OnClick      func()
}

// Button 渲染统一尺寸节奏、悬停/按下反馈与禁用态的扁平动作按钮。
func Button(c *ui.Context, p theme.Palette, spec ButtonSpec) ui.Element {
	var h, padX, fontSize, radius, gap, iconSize float32
	defaultWeight := theme.WeightRegular
	switch spec.Size {
	case SizeXS:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightXS, theme.Space8, theme.FontLabel, p.RSM, theme.Space4, 12
	case SizeSM:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightSM, theme.Space8, theme.FontLabel, p.RSM, theme.Space4, 12
	case SizeLG:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightDefault, theme.Space12, theme.FontControl, p.RBtn, 5, 14
		defaultWeight = theme.WeightMedium
	case SizeXL:
		h, padX, fontSize, radius, gap, iconSize = theme.HeightLG, theme.Space16, theme.FontTitle, p.RBtn, theme.Space6, 14
		defaultWeight = theme.WeightMedium
	default: // SizeMD
		h, padX, fontSize, radius, gap, iconSize = theme.HeightMD, theme.Space10, theme.FontSmall, p.RBtn, theme.Space6, 13.5
		if spec.Tone == ToneCard {
			padX = theme.Space12
			defaultWeight = theme.WeightMedium
		}
	}
	if spec.IconSize > 0 {
		iconSize = spec.IconSize
	}
	weight := spec.FontWeight
	if weight <= 0 {
		weight = defaultWeight
	}

	if spec.Pill {
		radius = p.RPill
		switch spec.Size {
		case SizeXS, SizeSM:
			if padX < theme.Space10 {
				padX = theme.Space10
			}
		case SizeMD:
			if padX < theme.Space12 {
				padX = theme.Space12
			}
		case SizeLG:
			if padX < 14 {
				padX = 14
			}
		default:
			if padX < theme.Space16 {
				padX = theme.Space16
			}
		}
	}
	btn := ui.ButtonBase(c.Key(spec.Key)).Height(h).Padding(0, padX).Radius(radius).
		Center().Label(spec.Label).Disabled(spec.Disabled)
	if spec.MaxWidth > 0 {
		btn.MaxWidth(spec.MaxWidth).Shrink(1).MinWidth(0).Clip()
	}
	if !spec.Disabled {
		btn.Cursor(ui.CursorPointer)
	}
	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	hovered := btn.Hovered()
	pressed := btn.Pressed()
	var bg, fg, border ui.Color
	hasBorder := false

	switch spec.Tone {
	case TonePrimary:
		bg, fg = p.Ink, p.Shell
		if !spec.Disabled {
			if pressed {
				bg = p.Ink.Mix(p.Shell, 0.26)
			} else if hovered {
				bg = p.Ink.Mix(p.Shell, 0.16)
			}
		}
	case ToneAccent:
		bg, fg = p.Accent, ui.RGB(255, 255, 255)
		if !spec.Disabled {
			if pressed {
				bg = p.Accent.Mix(ui.RGB(0, 0, 0), 0.20)
			} else if hovered {
				bg = p.Accent.Mix(ui.RGB(0, 0, 0), 0.10)
			}
		}
	case ToneDanger:
		bg, fg = p.Danger, ui.RGB(255, 255, 255)
		if !spec.Disabled {
			if pressed {
				bg = p.Danger.Mix(ui.RGB(0, 0, 0), 0.22)
			} else if hovered {
				bg = p.Danger.Mix(ui.RGB(0, 0, 0), 0.12)
			}
		}
	case ToneSoft:
		bg, fg = p.Card, p.Ink
		if !spec.Disabled {
			if pressed {
				bg = p.Elevated
			} else if hovered {
				bg = p.CardHover
			}
		}
	case ToneSecondary:
		bg, fg = p.CardHover, p.Ink
		if !spec.Disabled {
			if pressed {
				bg = p.Ink.Alpha(theme.Lerp(0.16, 0.22, p.DarkMix))
			} else if hovered {
				bg = p.Elevated
			}
		}
	case ToneCard:
		hasBorder = true
		bg = p.Card
		if spec.Size == SizeXS {
			border = p.LineSoft
			fg = p.InkMuted
		} else {
			border = p.LineFloat
			fg = p.Ink
		}
		if spec.Disabled {
			fg = p.InkFaint
		} else if hovered {
			bg = p.CardHover
			fg = p.Ink
		}
	case ToneDangerOutline:
		hasBorder = true
		bg, fg, border = ui.Transparent, p.Danger, p.Line
		if !spec.Disabled {
			if pressed {
				bg = p.Danger.Alpha(0.15)
				border = p.Danger.Alpha(0.50)
			} else if hovered {
				bg = p.Danger.Alpha(0.10)
				border = p.Danger.Alpha(0.50)
			}
		}
	case ToneGhost:
		bg, fg = ui.Transparent, p.Icon
		if !spec.Disabled {
			if pressed {
				bg = p.Elevated
				fg = p.Ink
			} else if hovered {
				bg = p.CardHover
				fg = p.Ink
			}
		}
	default: // ToneOutline
		hasBorder = true
		bg, fg, border = ui.Transparent, p.Ink, p.Line
		if !spec.Disabled {
			if pressed {
				bg = p.Elevated
			} else if hovered {
				bg = p.CardHover
			}
		}
	}

	if spec.Disabled {
		btn.Opacity(0.42)
	}
	p.Hover(btn.Background(bg))
	if !spec.Disabled {
		theme.ApplyPressMotion(btn, pressed, p.Reduced)
	}
	if hasBorder {
		btn.Border(1, border)
	}
	btn.Children(func() {
		if spec.Icon != nil || spec.TrailingIcon != nil || len(spec.Keycaps) > 0 {
			row := ui.Row(c).AlignItems(ui.Center).Gap(gap)
			if spec.MaxWidth > 0 {
				row.Shrink(1).MinWidth(0)
			}
			row.Children(func() {
				if spec.Icon != nil {
					iconKey := spec.Key
					if iconKey == "" {
						iconKey = spec.Label
					}
					AnimatedIcon(c, iconKey+"-ico", spec.Icon, iconSize, fg, !spec.Disabled && hovered, p.Reduced)
				}
				lbl := ui.Text(c, spec.Label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine()
				if spec.MaxWidth > 0 {
					lbl.Shrink(1).MinWidth(0)
				}
				if spec.TrailingIcon != nil {
					trailSize := max(float32(11), iconSize-1)
					ui.Icon(c, spec.TrailingIcon).Size(trailSize, trailSize).TextColor(fg.Alpha(0.84)).Shrink(0)
				}
				if len(spec.Keycaps) > 0 {
					ui.Row(c).AlignItems(ui.Center).Gap(3).Margin(0, 0, 0, 2).Shrink(0).Children(func() {
						for _, k := range spec.Keycaps {
							ui.Box(c).Height(18).MinWidth(18).Padding(0, 4).Radius(p.RSM).
								Border(1, fg.Alpha(0.30)).Center().Shrink(0).Children(func() {
								ui.Text(c, k).FontSize(theme.FontLabel).TextColor(fg.Alpha(0.70)).SingleLine()
							})
						}
					})
				}
			})
			return
		}
		lbl := ui.Text(c, spec.Label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine()
		if spec.MaxWidth > 0 {
			lbl.Shrink(1).MinWidth(0)
		}
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
