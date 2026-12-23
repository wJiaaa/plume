// speed_footer.go 提供模型选择器共用的闭合态内联闪电图标与浮层底部「速度（标准 / 快速）」独立紧凑行组件。
package overlay

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// SpeedFootHeight 是模型弹层底部速度档位行（含 1px 顶部分隔线）的标准高度，供虚拟列表扣减视口。
const SpeedFootHeight float32 = 38

// SpeedFooterSpec 配置模型选择浮层底部的「速度 + 标准/快速分段胶囊」独立紧凑行。
type SpeedFooterSpec struct {
	Key           string        // 组件树稳定键前缀（空串默认 "menu-speed"）
	Title         func() string // 左侧标题文案读取器（如「速度」）
	StandardLabel func() string // 标准档位文案读取器（如「标准」）
	FastLabel     func() string // 快速档位文案读取器（如「快速」）
	FastTooltip   func() string // 快速档位悬停说明读取器（说明加速响应与更高额度消耗）
	IsFast        func() bool   // 当前是否处于快速模式
	OnChange      func(fast bool)
}

// InlineFastBolt 在模型触发器或只读徽章内绘制主题琥珀色闪电图标（稳态 0fps）。
func InlineFastBolt(pal ui.Reader[theme.Palette], size float32) {
	if size <= 0 {
		size = 11.5
	}
	warnCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Warning })
	ui.Icon(icons.Zap).Style(
		s.Width(size), s.Height(size),
		s.TextColor(warnCol),
		s.NoShrink(true),
	)
}

// BuildSpeedFooter 渲染模型弹层底部的「速度 + 标准/快速分段胶囊」独立紧凑行。
func BuildSpeedFooter(spec SpeedFooterSpec) {
	pal := theme.Reader()
	keyPrefix := strings.TrimSpace(spec.Key)
	if keyPrefix == "" {
		keyPrefix = "menu-speed"
	}

	lineFloat := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineFloat })
	inkMutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	isFastMemo := ui.NewMemo(func() bool {
		return spec.IsFast != nil && spec.IsFast()
	})

	pick := func(nextFast bool) {
		if spec.OnChange != nil && isFastMemo.Peek() != nextFast {
			spec.OnChange(nextFast)
		}
	}

	ui.Row().Key(keyPrefix+"-footer").Style(
		s.Width(s.Fill),
		s.Padding(6, 12, 6, 12),
		s.Gap(10),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(lineFloat),
	).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if spec.Title != nil {
				ui.Text(spec.Title).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(inkMutedCol),
					s.SingleLine(true),
				)
			}
			if spec.FastTooltip != nil {
				ui.Box().Key(keyPrefix+"-info").Style(
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Tooltip(spec.FastTooltip).Children(func() {
					ui.Icon(icons.Info).Style(
						s.Width(12), s.Height(12),
						s.TextColor(inkFaintCol),
					)
				})
			}
		})

		ui.Row().Key(keyPrefix+"-seg").Role(ui.RoleRadioGroup).Style(
			s.Height(theme.HeightSM),
			s.Padding(2),
			s.Gap(2),
			s.Align(s.Center),
			s.NoShrink(true),
			s.BorderWidth(0.5),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				d := cur.DarkMix
				return s.Of(
					s.Radius(primitive.ResolveRadius(cur, primitive.RadiusSM)),
					s.Background(cur.Ink.Alpha(theme.Lerp(0.065, 0.09, d))),
					s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.05, 0.06, d))),
				)
			}),
		).Children(func() {
			buildSpeedSegmentBtn(pal, keyPrefix+"-standard", spec.StandardLabel, nil, false, func() bool {
				return !isFastMemo.Get()
			}, func() { pick(false) })
			buildSpeedSegmentBtn(pal, keyPrefix+"-fast", spec.FastLabel, spec.FastTooltip, true, isFastMemo.Get, func() {
				pick(true)
			})
		})
	})
}

func buildSpeedSegmentBtn(
	pal ui.Reader[theme.Palette],
	key string,
	label func() string,
	tooltip func() string,
	isFastOpt bool,
	activeFn func() bool,
	onClick func(),
) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      label,
		Tooltip:    tooltip,
		Tone:       primitive.ToneBare,
		Role:       ui.RoleRadio,
		Radius:     primitive.RadiusXS,
		Height:     20,
		Padding:    s.Padding(0, theme.Space8),
		Gap:        3,
		ShrinkZero: true,
		Active:     activeFn,
		ExtraStyle: []s.Attr{
			theme.HoverOf(pal),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				if !activeFn() {
					return s.Of(s.Background(s.Transparent))
				}
				d := cur.DarkMix
				pillBg := cur.Float.MixOklab(cur.Ink, 0.16*d)
				return s.Of(
					s.Background(pillBg),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, theme.Lerp(0.09, 0.26, d))}),
				)
			}),
		},
		OnClick: onClick,
		Children: func(st primitive.InteractiveState) {
			fgFn := func() s.Color {
				cur := pal.Get()
				if activeFn() {
					if isFastOpt {
						return cur.Warning
					}
					return cur.Ink
				}
				if st.Hovered() {
					return cur.Ink
				}
				return cur.InkMuted
			}
			if isFastOpt {
				ui.Icon(icons.Zap).Style(
					s.Width(11), s.Height(11),
					s.TextColor(fgFn),
					s.NoShrink(true),
				)
			}
			if label != nil {
				ui.Text(label).Style(
					s.FontSize(theme.FontLabel),
					s.FontWeight(theme.WeightMedium),
					s.TextColor(fgFn),
					s.SingleLine(true),
				)
			}
		},
	})
}
