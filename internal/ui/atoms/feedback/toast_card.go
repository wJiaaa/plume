// toast_card.go 提供标准化提示条卡片（ToastCard），支持语义图标、同类分组计数、22px 强调色图标按钮与关闭按钮。
package feedback

import (
	s "github.com/egoist/mygo/style"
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
func ToastCard(p theme.Palette, spec ToastCardSpec) ui.Element {
	var iconCol s.Color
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
		card = spec.Root().Style(s.Direction(s.Horizontal))
	} else {
		card = ui.Row().Key(spec.Key)
	}
	card.Style(
		s.MaxWidth(480),
		s.Padding(theme.Space8, theme.Space8, theme.Space8, theme.Space12),
		s.Gap(theme.Space8),
		s.Radius(p.RCard),
		s.Background(p.Float),
		s.BorderWidth(1),
		s.BorderColor(p.LineFloat),
		s.Align(s.Center),
		theme.DialogShadowAttr(p.DarkMix),
	)
	if spec.OnHover != nil {
		card.OnHover(spec.OnHover)
	}

	hoverAttr := theme.HoverAttr(p.Animating)

	card.Children(func() {
		if spec.Icon != nil {
			ui.Icon(spec.Icon).Style(s.Width(14), s.Height(14), s.TextColor(iconCol), s.NoShrink(true))
		}
		ui.Column().Style(s.Shrink(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Row().Style(s.Gap(theme.Space6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(spec.Title).Style(
					s.FontSize(theme.FontControl), s.TextColor(p.Ink),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
				if spec.Count > 1 {
					ui.Box().Style(
						s.Height(18), s.Padding(0, theme.Space6), s.Radius(p.RSM),
						s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						s.Background(p.CardHover),
					).Children(func() {
						ui.Textf("×%d", spec.Count).Style(
							s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium),
							s.TextColor(p.InkMuted), s.FontFeatures("tnum"), s.SingleLine(true),
						)
					})
				}
			})
			if spec.Detail != "" {
				ui.Text(spec.Detail).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4),
					s.TextColor(p.InkMuted), s.MaxLines(2),
				)
			}
		})
		for idx, act := range spec.Actions {
			a := act
			var btn ui.Element
			useHostBtn := idx == 0 && spec.ActionButton != nil
			if useHostBtn {
				btn = spec.ActionButton()
			} else {
				btn = ui.ButtonBase().Key(a.Key)
			}
			if a.Icon != nil {
				// Toast 已位于 coreOverlay 内，严禁在此对子按钮追加提示气泡触发嵌套 Overlay。
				bg := s.Transparent
				hoverBg := p.CardHover
				fg := p.InkMuted
				hoverFg := p.Ink
				if a.Accent {
					bg = p.Accent.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))
					hoverBg = p.Accent.Alpha(theme.Lerp(0.20, 0.28, p.DarkMix))
					fg = p.Accent
					hoverFg = p.Accent
				}
				btn.Label(a.Label).Style(
					s.Width(theme.HeightXS), s.Height(theme.HeightXS),
					s.Radius(p.RSM), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					s.Background(bg), s.TextColor(fg),
					s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
					hoverAttr,
				).Children(func() {
					ui.Icon(a.Icon).Style(s.Width(13), s.Height(13))
				})
				if !useHostBtn && a.OnClick != nil {
					btn.OnClick(a.OnClick)
				}
			} else if a.Label != "" {
				bg := p.Card
				hoverBg := p.CardHover
				fg := p.Ink
				if a.Accent {
					bg = p.AccentDim
					hoverBg = p.AccentDim
					fg = p.Accent
				}
				btn.Label(a.Label).Style(
					s.Height(theme.HeightSM), s.Padding(0, theme.Space8),
					s.Radius(p.RSM), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					s.Background(bg), s.TextColor(fg),
					s.Hover(s.Background(hoverBg)),
					hoverAttr,
				).Children(func() {
					ui.Text(a.Label).Style(
						s.FontSize(theme.FontCaption),
						s.FontWeight(theme.WeightMedium),
						s.SingleLine(true),
					)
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
				closeBtn = ui.ButtonBase().Key(spec.Key + "-close")
			}
			closeBtn.Label(spec.CloseLabel).Style(
				s.Width(theme.HeightXS), s.Height(theme.HeightXS),
				s.Radius(p.RSM), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.NoShrink(true),
				s.Background(s.Transparent), s.TextColor(p.InkFaint),
				s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
				hoverAttr,
			).Children(func() {
				ui.Icon(spec.CloseIcon).Style(s.Width(11.5), s.Height(11.5))
			})
			if spec.CloseButton == nil && spec.OnDismiss != nil {
				closeBtn.OnClick(spec.OnDismiss)
			}
		}
	})
	return card
}
