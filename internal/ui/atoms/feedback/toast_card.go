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

func toastIconColor(p theme.Palette, tone BannerTone) s.Color {
	switch tone {
	case BannerSuccess:
		return p.Ok
	case BannerWarning:
		return p.Warning
	case BannerDanger:
		return p.Danger
	default:
		return p.InkMuted
	}
}

// ToastCard 渲染克制浮层提示条卡片，严守主题过渡与无硬编码色值规范。
func ToastCard(spec ToastCardSpec) ui.Element {
	r := theme.Reader()
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })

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
		s.BorderWidth(1),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Float),
				s.BorderColor(cur.LineFloat),
				theme.DialogShadowAttr(cur.DarkMix),
			)
		}),
	)
	if spec.OnHover != nil {
		card.OnHover(spec.OnHover)
	}

	card.Children(func() {
		if spec.Icon != nil {
			ui.Icon(spec.Icon).Style(
				s.Width(14), s.Height(14),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return toastIconColor(cur, spec.Tone) })),
				s.NoShrink(true),
			)
		}
		ui.Column().Style(s.Shrink(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Row().Style(s.Gap(theme.Space6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Text(spec.Title).Style(
					s.FontSize(theme.FontControl), s.TextColor(inkCol),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
				if spec.Count > 1 {
					ui.Box().Style(
						s.Height(18), s.Padding(0, theme.Space6),
						s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RSM), s.Background(cur.CardHover))
						}),
					).Children(func() {
						ui.Textf("×%d", spec.Count).Style(
							s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium),
							s.TextColor(inkMutedCol), s.FontFeatures("tnum"), s.SingleLine(true),
						)
					})
				}
			})
			if spec.Detail != "" {
				ui.Text(spec.Detail).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4),
					s.TextColor(inkMutedCol), s.MaxLines(2),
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
				aAccent := a.Accent
				btn.Label(a.Label).Style(
					s.Width(theme.HeightXS), s.Height(theme.HeightXS),
					s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						bg := s.Transparent
						hoverBg := cur.CardHover
						fg := cur.InkMuted
						hoverFg := cur.Ink
						if aAccent {
							bg = cur.Accent.Alpha(theme.Lerp(0.12, 0.18, cur.DarkMix))
							hoverBg = cur.Accent.Alpha(theme.Lerp(0.20, 0.28, cur.DarkMix))
							fg = cur.Accent
							hoverFg = cur.Accent
						}
						return s.Of(
							s.Radius(cur.RSM),
							s.Background(bg), s.TextColor(fg),
							s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				).Children(func() {
					ui.Icon(a.Icon).Style(s.Width(13), s.Height(13))
				})
				if !useHostBtn && a.OnClick != nil {
					btn.OnClick(a.OnClick)
				}
			} else if a.Label != "" {
				aAccent := a.Accent
				btn.Label(a.Label).Style(
					s.Height(theme.HeightSM), s.Padding(0, theme.Space8),
					s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						bg, hoverBg, fg := cur.Card, cur.CardHover, cur.Ink
						if aAccent {
							bg, hoverBg, fg = cur.AccentDim, cur.AccentDim, cur.Accent
						}
						return s.Of(
							s.Radius(cur.RSM),
							s.Background(bg), s.TextColor(fg),
							s.Hover(s.Background(hoverBg)),
							theme.HoverAttr(cur.Animating),
						)
					}),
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
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.NoShrink(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM),
						s.Background(s.Transparent), s.TextColor(cur.InkFaint),
						s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
						theme.HoverAttr(cur.Animating),
					)
				}),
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
