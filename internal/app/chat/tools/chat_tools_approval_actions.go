// chat_tools_approval_actions.go 渲染工具审批卡的添加备注抽屉、右对齐矩形动作栏以及允许一次/以后不再问分体主按钮与锚定菜单。
package tools

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildApprovalFeedbackBox(
	cp *state.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	isNarrow ui.Reader[bool],
	feedbackOpen *ui.Signal[bool],
	feedbackText *ui.Signal[string],
	feedbackFocused *ui.Signal[bool],
	feedbackFocusTarget *ui.Signal[string],
	feedbackInput *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, reqID := ui.Current(), pa.Req.ID
	ui.Show(feedbackOpen.Get, func() {
		ui.OnCleanup(func() {
			feedbackFocused.Set(false)
			*feedbackInput = ui.Element{}
		})
		ui.Row().Key(paneScopedKey(cp, "approve-fb-wrap-"+reqID)).Style(
			s.Width(s.Fill), s.Gap(8), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if isNarrow.Get() {
					return s.Padding(0, 12, 8, 12)
				}
				return s.Padding(0, 16, 8, 16)
			}),
		).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.Height(theme.HeightForm), s.Padding(0, theme.Space10), s.Align(s.Center), s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM), s.Background(cur.CodeBg), s.BorderColor(cur.Line),
						s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.7))),
						theme.HoverAttr(cur.Animating),
					)
				}),
			).Children(func() {
				inp := ui.TextInputBase(feedbackText).Placeholder(func() string {
					return locales.In(c.Locale()).ApprovalDenyReasonPlaceholder()
				}).OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						txt := strings.TrimSpace(k.Text())
						feedbackText.Set(k.Text())
						decide(agent.VerdictDeny, txt)
						return true
					}
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						feedbackOpen.Set(false)
						feedbackFocusTarget.Set("")
						return true
					}
					return false
				})
				inp.Key(paneScopedKey(cp, "approve-fb-in-"+reqID)).Style(
					s.Grow(1), s.MinWidth(0), s.Height(22), s.FontSize(theme.FontControl),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.TextColor(cur.Ink), s.PlaceholderColor(cur.InkFaint))
					}),
				).Ref(feedbackInput).FocusBind(feedbackFocusTarget, "deny-reason").Label(func() string {
					return locales.In(c.Locale()).ApprovalDenyWithReason()
				}).ContextMenu(theme.EditContextMenu).OnFocus(feedbackFocused.Set)
			})
			a.approvalActionButton(
				paneScopedKey(cp, "approve-fb-send-"+reqID),
				func() string { return locales.In(c.Locale()).ApprovalDenyReasonSubmit() },
				nil, action.ToneSoft, action.SizeLG, nil, pa.Answering,
				func() { decide(agent.VerdictDeny, feedbackText.Peek()) },
			)
		})
	})
}

func (a *view) buildApprovalCardActions(
	cp *state.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	isNarrow ui.Reader[bool],
	showKeys ui.Reader[bool],
	allowAlways bool,
	feedbackOpen *ui.Signal[bool],
	feedbackFocusTarget *ui.Signal[string],
	splitMenuOpen *ui.Signal[bool],
	allowOnceBtn *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, reqID := ui.Current(), pa.Req.ID
	var splitAnchor ui.Element

	ui.Row().Key(paneScopedKey(cp, "approve-actions-"+reqID)).Style(
		s.Width(s.Fill),
		s.Justify(s.End),
		s.Align(s.Center),
		s.Wrap(true),
		s.Gap(8),
		s.Dynamic(func() s.Attr {
			if isNarrow.Get() {
				return s.Padding(2, 12, 12, 12)
			}
			return s.Padding(2, 16, 14, 16)
		}),
	).Children(func() {
		if pa.AllowFeedback {
			a.approvalActionButton(
				paneScopedKey(cp, "approve-fb-toggle-"+reqID),
				func() string { return locales.In(c.Locale()).ApprovalDenyWithReason() },
				nil, action.ToneSoft, action.SizeLG, nil, pa.Answering,
				func() {
					splitMenuOpen.Set(false)
					next := !feedbackOpen.Peek()
					feedbackOpen.Set(next)
					if next {
						feedbackFocusTarget.Set("deny-reason")
					} else {
						feedbackFocusTarget.Set("")
					}
				},
			)
		}
		a.approvalActionButton(
			paneScopedKey(cp, "approve-deny-"+reqID),
			func() string { return locales.In(c.Locale()).ApprovalDeny() },
			nil, action.ToneSoft, action.SizeLG, nil, pa.Answering,
			func() { decide(agent.VerdictDeny, "") },
		)
		if !allowAlways {
			shellCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell })
			*allowOnceBtn = primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        paneScopedKey(cp, "approve-once-"+reqID),
				Label:      func() string { return locales.In(c.Locale()).ApprovalAllowOnce() },
				Tone:       primitive.TonePrimary,
				Radius:     primitive.RadiusSM,
				Height:     theme.HeightDefault,
				Padding:    s.Padding(0, 12),
				Gap:        6,
				ShrinkZero: true,
				Disabled:   func() bool { return pa.Answering },
				OnClick:    func() { decide(agent.VerdictAllowOnce, "") },
				Children: func(_ primitive.InteractiveState) {
					ui.Text(func() string { return locales.In(c.Locale()).ApprovalAllowOnce() }).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(shellCol), s.SingleLine(true),
					)
					ui.Show(showKeys.Get, func() {
						ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							for _, capTxt := range kit.ShortcutKeycaps(true, "cmd-enter") {
								txt := capTxt
								ui.Box().Style(
									s.MinWidth(16), s.Height(16), s.Padding(0, 3), s.BorderWidth(1),
									s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
									theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
										return s.Of(
											s.Radius(4),
											s.BorderColor(cur.Shell.Alpha(0.28)),
											s.Background(cur.Shell.Alpha(0.10)),
										)
									}),
								).Children(func() {
									ui.Text(txt).Style(s.FontSize(10), s.FontWeight(theme.WeightMedium), s.TextColor(shellCol), s.SingleLine(true))
								})
							}
						})
					})
				},
			})
			return
		}
		a.buildApprovalSplitPrimaryButton(cp, pa, pal, showKeys, splitMenuOpen, &splitAnchor, allowOnceBtn, decide)
	})
	if allowAlways {
		a.buildApprovalSplitMenu(cp, pa, pal, splitMenuOpen, &splitAnchor, decide)
	}
}

func (a *view) buildApprovalSplitPrimaryButton(
	cp *state.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	showKeys ui.Reader[bool],
	splitMenuOpen *ui.Signal[bool],
	splitAnchor *ui.Element,
	allowOnceBtn *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, reqID := ui.Current(), pa.Req.ID
	shellCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell })

	wrap := ui.Row().Key(paneScopedKey(cp, "approve-split-"+reqID)).Style(
		s.Height(theme.HeightDefault),
		s.Align(s.Stretch),
		s.NoShrink(true),
		s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := cur.Ink
			if pa.Answering {
				bg = cur.Ink.Alpha(0.45)
			}
			return s.Of(s.Radius(cur.RSM), s.Background(bg))
		}),
	).Ref(splitAnchor)

	wrap.Children(func() {
		*allowOnceBtn = primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        paneScopedKey(cp, "approve-once-"+reqID),
			Label:      func() string { return locales.In(c.Locale()).ApprovalAllowOnce() },
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusNone,
			Height:     theme.HeightDefault,
			Padding:    s.Padding(0, 10, 0, 12),
			Gap:        6,
			ShrinkZero: true,
			Disabled:   func() bool { return pa.Answering },
			ExtraStyle: []s.Attr{
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Hover(s.Background(cur.Shell.Alpha(0.12))),
						theme.HoverAttr(cur.Animating),
					)
				}),
			},
			OnClick: func() { decide(agent.VerdictAllowOnce, "") },
			Children: func(_ primitive.InteractiveState) {
				ui.Text(func() string { return locales.In(c.Locale()).ApprovalAllowOnce() }).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(shellCol), s.SingleLine(true),
				)
				ui.Show(showKeys.Get, func() {
					ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						for _, capTxt := range kit.ShortcutKeycaps(true, "cmd-enter") {
							txt := capTxt
							ui.Box().Style(
								s.MinWidth(16), s.Height(16), s.Padding(0, 3), s.BorderWidth(1),
								s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
								theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
									return s.Of(
										s.Radius(4),
										s.BorderColor(cur.Shell.Alpha(0.28)),
										s.Background(cur.Shell.Alpha(0.10)),
									)
								}),
							).Children(func() {
								ui.Text(txt).Style(s.FontSize(10), s.FontWeight(theme.WeightMedium), s.TextColor(shellCol), s.SingleLine(true))
							})
						}
					})
				})
			},
		})
		ui.Box().Style(
			s.Width(1), s.Margin(6, 0, 6, 0), s.NoShrink(true),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell.Alpha(0.22) })),
		)
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:         paneScopedKey(cp, "approve-more-btn-"+reqID),
			Label:       func() string { return locales.In(c.Locale()).ApprovalMoreOptionsAria() },
			Tooltip:     func() string { return locales.In(c.Locale()).ApprovalMoreOptionsAria() },
			Tone:        primitive.ToneBare,
			Radius:      primitive.RadiusNone,
			Width:       28,
			Height:      theme.HeightDefault,
			Justify:     s.Center,
			ShrinkZero:  true,
			HasExpanded: true,
			Expanded:    splitMenuOpen.Get,
			Disabled:    func() bool { return pa.Answering },
			ExtraStyle: []s.Attr{
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Hover(s.Background(cur.Shell.Alpha(0.12))),
						theme.HoverAttr(cur.Animating),
					)
				}),
			},
			OnClick: func() {
				splitMenuOpen.Set(!splitMenuOpen.Peek())
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(shellCol), s.NoShrink(true))
			},
		})
	})
}

func (a *view) buildApprovalSplitMenu(
	cp *state.ChatPane,
	pa *state.PendingApproval,
	pal ui.Reader[theme.Palette],
	splitMenuOpen *ui.Signal[bool],
	splitAnchor *ui.Element,
	decide func(agent.ApprovalVerdict, string),
) {
	c, req, reqID := ui.Current(), pa.Req, pa.Req.ID
	alwaysTip := func() string {
		m := locales.In(c.Locale())
		if req.Subject != "" {
			return m.ApprovalAllowAlwaysSubjectTooltip(req.Subject)
		}
		return m.ApprovalAllowAlwaysTooltip()
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:            paneScopedKey(cp, "approve-split-menu-"+reqID),
		Open:           splitMenuOpen.Get,
		Anchor:         *splitAnchor,
		AnchorRect:     func() ui.Rect { return splitAnchor.Bounds() },
		Placement:      overlay.PlacementTop,
		Align:          overlay.AlignEnd,
		MinWidth:       236,
		MaxWidth:       300,
		NoScroll:       true,
		HandleEscape:   true,
		SwallowOutside: true,
		Label:          func() string { return locales.In(c.Locale()).ApprovalMoreOptionsAria() },
		OnClose:        func() { splitMenuOpen.Set(false) },
		Body: func(_ ui.Element) {
			rowRadius := overlay.PopoverRowRadius()
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:       paneScopedKey(cp, "approve-always-"+reqID),
				Label:     func() string { return locales.In(c.Locale()).ApprovalAllowAlways() },
				Tone:      primitive.ToneBare,
				FillWidth: true,
				Align:     s.Stretch,
				Padding:   s.Padding(8, 10),
				ExtraStyle: []s.Attr{
					s.Dynamic(func() s.Attr {
						cur := pal.Get()
						return s.Of(
							s.Radius(rowRadius()),
							s.Hover(s.Background(cur.CardHover)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: func() { decide(agent.VerdictAllowAlways, "") },
				Children: func(_ primitive.InteractiveState) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(func() string { return locales.In(c.Locale()).ApprovalAllowAlways() }).Style(
								s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(pal)), s.Grow(1), s.MinWidth(0),
							)
							ui.Text(strings.Join(kit.ShortcutKeycaps(true, "shift-cmd-enter"), "")).Style(
								s.FontSize(theme.FontLabel), s.TextColor(palFaint(pal)), s.SingleLine(true), s.NoShrink(true),
							)
						})
						ui.Text(alwaysTip).Style(
							s.FontSize(theme.FontLabel), s.LineHeight(1.38), s.TextColor(palFaint(pal)),
						)
					})
				},
			})
		},
	})
}

func (a *view) approvalActionButton(
	key string,
	label, tip func() string,
	tone action.ButtonTone,
	size action.ButtonSize,
	keycaps []string,
	disabled bool,
	onClick func(),
) ui.Element {
	return action.Button(action.ButtonSpec{
		Key:        key,
		Label:      label,
		Tooltip:    tip,
		Tone:       tone,
		Size:       size,
		Keycaps:    keycaps,
		FontWeight: theme.WeightMedium,
		Disabled:   func() bool { return disabled },
		OnClick:    onClick,
	})
}
