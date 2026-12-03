// toast_card.go 提供标准化提示条卡片（ToastCard），支持语义图标、同类分组计数、22px 强调色图标按钮与关闭按钮。
package feedback

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ToastActionSpec 描述提示条右侧的一个紧凑动作按钮（图标按钮或文本动作按钮）。
type ToastActionSpec struct {
	Key     string
	Label   string
	Tooltip string
	Icon    *ui.SVG
	Accent  bool
	OnClick func()
}

// ToastCardSpec 描述单条顶部居中提示条的展示与交互参数。
// 当嵌入 ui.ToastViewportBase 时，可传入 Root/ActionButton/CloseButton 复用宿主 ToastBase 节点与原生定时/关闭生命周期。
type ToastCardSpec struct {
	Key          string
	Tone         BannerTone
	Icon         *ui.SVG
	CloseIcon    *ui.SVG
	CloseLabel   string
	Title        string
	Detail       string
	Count        int // >1 时显示同类合并计数徽章（×N）
	Actions      []ToastActionSpec
	OnHover      func(bool)
	OnDismiss    func()
	Root         func() ui.Element
	ActionButton func() ui.Element
	CloseButton  func() ui.Element
}

// ToastCard 渲染克制浮层提示条卡片，严守主题过渡与无硬编码色值规范。
func ToastCard(c *ui.Context, p theme.Palette, spec ToastCardSpec) ui.Element {
	var iconCol ui.Color
	switch spec.Tone {
	case BannerSuccess:
		iconCol = p.Ok
	case BannerWarning:
		iconCol = p.Warning
	case BannerDanger:
		iconCol = p.Danger
	default:
		iconCol = p.InkMuted
	}

	var card ui.Element
	if spec.Root != nil {
		card = spec.Root().Row()
	} else {
		card = ui.Row(c.Key(spec.Key))
	}
	card.MaxWidth(480).Padding(theme.Space8, theme.Space8, theme.Space8, theme.Space12).Gap(theme.Space8).
		Radius(p.RCard).Background(p.Float).Border(1, p.LineFloat).AlignItems(ui.Center)
	p.ApplyDialogShadow(card)
	if spec.OnHover != nil {
		spec.OnHover(card.Hovered())
	}

	card.Children(func() {
		if spec.Icon != nil {
			ui.Icon(c, spec.Icon).Size(14, 14).TextColor(iconCol).Shrink(0)
		}
		ui.Column(c).Shrink(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Row(c).Gap(theme.Space6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				ui.Text(c, spec.Title).FontSize(theme.FontControl).
					TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
				if spec.Count > 1 {
					ui.Box(c).Height(18).Padding(0, theme.Space6).Radius(p.RSM).Center().Shrink(0).
						Background(p.CardHover).Children(func() {
						ui.Text(c, fmt.Sprintf("×%d", spec.Count)).FontSize(theme.FontMicro).
							FontWeight(theme.WeightMedium).TextColor(p.InkMuted).FontFeatures("tnum").SingleLine()
					})
				}
			})
			if spec.Detail != "" {
				ui.Text(c, spec.Detail).FontSize(theme.FontCaption).LineHeight(1.4).
					TextColor(p.InkMuted).MaxLines(2)
			}
		})
		for idx, act := range spec.Actions {
			a := act
			var btn ui.Element
			useHostBtn := idx == 0 && spec.ActionButton != nil
			if useHostBtn {
				btn = spec.ActionButton()
			} else {
				btn = ui.ButtonBase(c.Key(a.Key))
			}
			if a.Icon != nil {
				// Toast 已位于 coreOverlay 内，严禁在此对子按钮追加 .Tooltip(...) 触发嵌套 Overlay。
				btn.Size(theme.HeightXS, theme.HeightXS).Radius(p.RSM).Center().
					Cursor(ui.CursorPointer).Shrink(0).Label(a.Label)
				bg := ui.Transparent
				fg := p.InkMuted
				if a.Accent {
					bg = p.Accent.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))
					fg = p.Accent
					if btn.Hovered() {
						bg = p.Accent.Alpha(theme.Lerp(0.20, 0.28, p.DarkMix))
					}
				} else if btn.Hovered() {
					bg = p.CardHover
					fg = p.Ink
				}
				p.Hover(btn.Background(bg)).Children(func() {
					ui.Icon(c, a.Icon).Size(13, 13).TextColor(fg)
				})
				if !useHostBtn && a.OnClick != nil {
					btn.OnClick(a.OnClick)
				}
			} else if a.Label != "" {
				btn.Height(theme.HeightSM).Padding(0, theme.Space8).Radius(p.RSM).Center().
					Cursor(ui.CursorPointer).Shrink(0).Label(a.Label)
				bg := p.Card
				fg := p.Ink
				if a.Accent {
					bg = p.AccentDim
					fg = p.Accent
				} else if btn.Hovered() {
					bg = p.CardHover
				}
				p.Hover(btn.Background(bg)).Children(func() {
					ui.Text(c, a.Label).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
				})
				if !useHostBtn && a.OnClick != nil {
					btn.OnClick(a.OnClick)
				}
			}
		}
		if spec.CloseIcon != nil && (spec.CloseButton != nil || spec.OnDismiss != nil) {
			var closeBtn ui.Element
			if spec.CloseButton != nil {
				closeBtn = spec.CloseButton()
			} else {
				closeBtn = ui.ButtonBase(c.Key(spec.Key + "-close"))
			}
			closeBtn.Size(theme.HeightXS, theme.HeightXS).Radius(p.RSM).Center().
				Cursor(ui.CursorPointer).Shrink(0).Label(spec.CloseLabel)
			bg := ui.Transparent
			fg := p.InkFaint
			if closeBtn.Hovered() {
				bg = p.CardHover
				fg = p.Ink
			}
			p.Hover(closeBtn.Background(bg)).Children(func() {
				ui.Icon(c, spec.CloseIcon).Size(11.5, 11.5).TextColor(fg)
			})
			if spec.CloseButton == nil && spec.OnDismiss != nil {
				closeBtn.OnClick(spec.OnDismiss)
			}
		}
	})
	return card
}
