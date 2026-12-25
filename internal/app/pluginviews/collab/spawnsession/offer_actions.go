// offer_actions.go 渲染 OfferCard 底部右对齐 30px 决策栏（「就在这里做 ▾」分体次按钮、
// 锚定「以后不再问」下拉菜单与「开新会话」主按钮），与新版内联工具审批卡保持一致交互语言。
package spawnsession

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildOfferDecisionBar(r ui.Reader[theme.Palette], spec offerCardSpec) {
	moreOpen := ui.NewSignal(false)
	var staySplitAnchor ui.Element

	if spec.disabledFn != nil {
		// 因为 ui.Watch 挂载首帧会同步回调，所以跳过首帧，仅在卡片切为忙碌/过期时收起下拉菜单。
		first := true
		ui.Watch(spec.disabledFn, func(disabled, _ bool) {
			if first {
				first = false
				return
			}
			if disabled && moreOpen.Peek() {
				moreOpen.Set(false)
			}
		})
	}

	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	faintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	shellCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })
	isDisabled := func() bool { return spec.disabledFn != nil && spec.disabledFn() }

	ui.Row().Key(spec.key+"-actions").Style(
		s.Width(s.Fill),
		s.Padding(theme.Space2, 0, 0, 0),
		s.Justify(s.End),
		s.Align(s.Center),
		s.Gap(theme.Space8),
		s.Wrap(true),
	).Children(func() {
		buildOfferStaySplitButton(r, spec, moreOpen, &staySplitAnchor, isDisabled)

		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        spec.key + "-open",
			Label:      textOfferOpenNew,
			Tooltip:    textOfferNewTip,
			Tone:       primitive.TonePrimary,
			Radius:     primitive.RadiusSM,
			Height:     theme.HeightDefault,
			Padding:    s.Padding(0, theme.Space12),
			ShrinkZero: true,
			Disabled:   spec.disabledFn,
			OnClick: func() {
				moreOpen.Set(false)
				spec.onDecision(rpcOfferAccept)
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Text(textOfferOpenNew).Style(
					s.FontSize(theme.FontControl),
					s.FontWeight(theme.WeightMedium),
					s.TextColor(shellCol),
					s.SingleLine(true),
				)
			},
		})
	})

	overlay.Popover(overlay.PopoverSpec{
		Key:            spec.key + "-stay-menu",
		Open:           moreOpen.Get,
		Anchor:         staySplitAnchor,
		AnchorRect:     func() ui.Rect { return staySplitAnchor.Bounds() },
		Placement:      overlay.PlacementTop,
		Align:          overlay.AlignEnd,
		MinWidth:       260,
		MaxWidth:       300,
		NoScroll:       true,
		HandleEscape:   true,
		SwallowOutside: true,
		Label:          textOfferMoreOptions,
		OnClose:        func() { moreOpen.Set(false) },
		Body: func(_ ui.Element) {
			rowRadius := overlay.PopoverRowRadius()
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:       spec.key + "-never",
				Label:     textOfferNeverAsk,
				Tone:      primitive.ToneBare,
				FillWidth: true,
				Align:     s.Stretch,
				Padding:   s.Padding(theme.Space8, theme.Space10),
				Disabled:  spec.disabledFn,
				ExtraStyle: []s.Attr{
					s.Dynamic(func() s.Attr {
						cur := r.Get()
						return s.Of(
							s.Radius(rowRadius()),
							s.Hover(s.Background(cur.CardHover)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: func() {
					moreOpen.Set(false)
					spec.onDecision(rpcOfferNeverAsk)
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
						ui.Text(textOfferNeverAsk).Style(
							s.FontSize(theme.FontControl),
							s.FontWeight(theme.WeightMedium),
							s.TextColor(inkCol),
						)
						ui.Text(textOfferNeverTip).Style(
							s.FontSize(theme.FontLabel),
							s.LineHeight(1.38),
							s.TextColor(faintCol),
						)
					})
				},
			})
		},
	})
}

func buildOfferStaySplitButton(
	r ui.Reader[theme.Palette],
	spec offerCardSpec,
	moreOpen *ui.Signal[bool],
	anchorOut *ui.Element,
	isDisabled func() bool,
) {
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	partHoverStyle := func(activeFn func() bool) s.Attr {
		return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			if isDisabled() {
				return s.Background(s.Transparent)
			}
			bg := s.Transparent
			if activeFn != nil && activeFn() {
				bg = cur.Elevated
			}
			return s.Of(
				s.Background(bg),
				s.Hover(s.Background(cur.Elevated)),
				s.Focused(s.Background(cur.Elevated)),
				s.Pressed(s.Background(cur.Ink.Alpha(theme.Lerp(0.09, 0.15, cur.DarkMix)))),
				theme.HoverAttr(cur.Animating),
			)
		})
	}

	wrap := ui.Row().Key(spec.key+"-stay-split").Style(
		s.Height(theme.HeightDefault),
		s.Align(s.Stretch),
		s.NoShrink(true),
		s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			attrs := []s.Attr{
				s.Radius(cur.RSM),
				s.Background(cur.CardHover),
			}
			if isDisabled() {
				attrs = append(attrs, s.Opacity(0.42))
			}
			return s.Of(attrs...)
		}),
	).Ref(anchorOut)

	wrap.Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        spec.key + "-stay",
			Label:      textOfferStayHere,
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusNone,
			Height:     theme.HeightDefault,
			Padding:    s.Padding(0, theme.Space10, 0, theme.Space12),
			ShrinkZero: true,
			Disabled:   spec.disabledFn,
			ExtraStyle: []s.Attr{partHoverStyle(nil)},
			OnClick: func() {
				moreOpen.Set(false)
				spec.onDecision(rpcOfferDecline)
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Text(textOfferStayHere).Style(
					s.FontSize(theme.FontControl),
					s.FontWeight(theme.WeightMedium),
					s.TextColor(inkCol),
					s.SingleLine(true),
				)
			},
		})
		ui.Box().Style(
			s.Width(1),
			s.Margin(6, 0, 6, 0),
			s.NoShrink(true),
			s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Line })),
		)
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:         spec.key + "-stay-more",
			Label:       textOfferMoreOptions,
			Tooltip:     textOfferMoreOptions,
			Tone:        primitive.ToneBare,
			Radius:      primitive.RadiusNone,
			Width:       26,
			Height:      theme.HeightDefault,
			Justify:     s.Center,
			ShrinkZero:  true,
			HasExpanded: true,
			Expanded:    moreOpen.Get,
			Disabled:    spec.disabledFn,
			ExtraStyle:  []s.Attr{partHoverStyle(moreOpen.Get)},
			OnClick: func() {
				moreOpen.Set(!moreOpen.Peek())
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Icon(icons.ChevronDown).Style(
					s.Width(12),
					s.Height(12),
					s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						if moreOpen.Get() {
							return s.TextColor(cur.Ink)
						}
						return s.Of(
							s.TextColor(cur.InkMuted),
							s.GroupHover(s.TextColor(cur.Ink)),
							s.GroupFocusWithin(s.TextColor(cur.Ink)),
						)
					}),
					theme.HoverOf(r),
				)
			},
		})
	})
}
