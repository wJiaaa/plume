// rows.go 实现侧聊派单确认卡的四类派单去向行（主会话、派生同伴会话、开新会话与在这里做）、
// 开新会话内联控制（做完送回开关与共享 modelpicker + 推理强度滑杆）以及错误重试横幅。
package sidechatcards

import (
	"cmp"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (c *cardController) buildDestinationRows() {
	anyBusy := func() bool { return c.busyDestSig.Get() != "" }
	isBusy := func(dest string) func() bool {
		return func() bool { return c.busyDestSig.Get() == dest }
	}

	ui.Column().Key(c.cardKey+"-dests").Style(
		s.Width(s.Fill), s.Margin(theme.Space10, 0, 0, 0), s.Gap(theme.Space4),
	).Children(func() {
		// 去向 1：交给主会话。
		c.buildDestRow(
			c.cardKey+"-to-main",
			icons.Forward,
			locales.SideChatDispatchToMain,
			locales.SideChatDispatchToMainTip,
			isBusy("main"),
			anyBusy,
			nil,
			func() {
				c.submitDispatch(dispatchAttempt{
					destKey: "main",
					action:  "enqueue",
				})
			},
		)

		// 去向 2：交给本侧聊派生的未归档顶层同伴会话接着做。
		ui.For(c.peersSig, func(p collabdata.SideChatPeerOption) string { return p.SessionID }, func(peer collabdata.SideChatPeerOption) {
			p := peer
			c.buildDestRow(
				c.cardKey+"-peer-"+collabdata.SanitizeKey(p.SessionID),
				icons.Repeat,
				func() string { return locales.SideChatDispatchContinue(p.Title) },
				locales.SideChatDispatchContinueTip,
				isBusy("existing:"+p.SessionID),
				anyBusy,
				nil,
				func() {
					c.submitDispatch(dispatchAttempt{
						destKey:     "existing:" + p.SessionID,
						action:      "peer",
						target:      p.SessionID,
						targetTitle: p.Title,
					})
				},
			)
		})

		// 去向 3：开新会话（内联做完送回开关 + 共享 modelpicker 与推理强度）。
		c.buildNewSessionDestRow(isBusy("new"), anyBusy)

		// 去向 4：在这里做。
		c.buildDestRow(
			c.cardKey+"-do-here",
			icons.MessageCircle,
			locales.SideChatDispatchDoHere,
			locales.SideChatDispatchDoHereTip,
			isBusy("here"),
			anyBusy,
			nil,
			func() {
				c.submitDispatch(dispatchAttempt{
					destKey: "here",
					action:  "here",
				})
			},
		)
	})
}

func (c *cardController) buildNewSessionDestRow(busyFn, disabledFn func() bool) {
	enabledFn := func() bool { return !disabledFn() }
	reportOn := c.reportBackSig.Get

	c.buildDestRow(
		c.cardKey+"-to-new",
		icons.SquarePen,
		locales.SideChatDispatchToNew,
		locales.SideChatDispatchToNewTip,
		busyFn,
		disabledFn,
		func() {
			ui.Row().Key(c.cardKey+"-new-controls").Style(
				s.NoShrink(true), s.Align(s.Center), s.Gap(2),
			).Children(func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:   c.cardKey + "-report-back",
					Label: locales.SideChatDispatchReportBack,
					Tooltip: func() string {
						if reportOn() {
							return locales.SideChatDispatchReportBackOnTip()
						}
						return locales.SideChatDispatchReportBackOffTip()
					},
					Tone:       primitive.ToneBare,
					Radius:     primitive.RadiusBtn,
					Width:      26,
					Height:     26,
					Justify:    s.Center,
					ShrinkZero: true,
					Disabled:   disabledFn,
					ExtraStyle: []s.Attr{
						theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
							on := reportOn()
							en := enabledFn()
							attrs := make([]s.Attr, 0, 2)
							if on {
								attrs = append(attrs, s.Background(cur.AccentDim))
							}
							if en {
								hoverBg := cur.Elevated
								if on {
									hoverBg = cur.Accent.Alpha(0.15)
								}
								attrs = append(attrs, s.Hover(s.Background(hoverBg)))
							}
							return s.Of(attrs...)
						}),
						theme.HoverOf(c.r),
						s.Disabled(s.Opacity(0.42)),
					},
					OnClick: func() {
						c.reportBackSig.Set(!c.reportBackSig.Peek())
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Icon(icons.CornerDownLeft).Style(
							s.Width(16), s.Height(16),
							theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
								if reportOn() {
									return s.TextColor(cur.Accent)
								}
								if enabledFn() {
									return s.Of(s.TextColor(cur.InkFaint), s.GroupHover(s.TextColor(cur.Ink)))
								}
								return s.TextColor(cur.InkFaint)
							}),
							theme.HoverOf(c.r),
						)
					},
				})

				c.buildModelPickerControl(disabledFn)
			})
		},
		func() {
			c.submitDispatch(dispatchAttempt{
				destKey:    "new",
				action:     "new",
				model:      c.modelIDSig.Peek(),
				effort:     c.effortSig.Peek(),
				reportBack: c.reportBackSig.Peek(),
			})
		},
	)
}

func (c *cardController) resolveThinkingInfo(modelID string) modelpicker.ModelThinkingInfo {
	var models []kit.ModelPickerOption
	if c.host.Models != nil {
		models = c.host.Models()
	}
	var fallbacks []string
	if c.host.FallbackModelIDs != nil {
		sid := cmp.Or(c.itemSig.Peek().ParentSessionID, c.spec.SessionID)
		fallbacks = c.host.FallbackModelIDs(sid)
	}
	return modelpicker.ResolveModelThinking(modelpicker.ThinkingResolveRequest{
		Models:           models,
		ModelID:          strings.TrimSpace(modelID),
		FallbackModelIDs: fallbacks,
	})
}

func (c *cardController) buildModelPickerControl(disabledFn func() bool) {
	var followHint func() string
	if c.host.DefaultModelName != nil {
		followHint = func() string {
			sid := cmp.Or(c.itemSig.Get().ParentSessionID, c.spec.SessionID)
			return strings.TrimSpace(c.host.DefaultModelName(sid))
		}
	}

	modelpicker.BuildPicker(modelpicker.Options{
		Key:                c.cardKey + "-model",
		Scope:              c.scope,
		Selected:           c.modelIDSig.Get,
		Models:             c.host.Models,
		Compact:            true,
		Width:              240,
		PreferTop:          true,
		Label:              locales.SideChatDispatchModelLabel,
		FollowDefaultLabel: locales.SettingsSideChatModelFollow,
		FollowDefaultHint:  followHint,
		ThinkingOptions: func() []modelpicker.ThinkingOption {
			info := c.resolveThinkingInfo(c.modelIDSig.Get())
			if !info.SupportsThinking || len(info.Options) <= 1 {
				return nil
			}
			return info.Options
		},
		SelectedThinking: func() string {
			info := c.resolveThinkingInfo(c.modelIDSig.Get())
			return modelpicker.EffectiveThinkingSelection(c.effortSig.Get(), info)
		},
		OnSelectThinking: func(val string) {
			if c.busyDestSig.Peek() != "" {
				return
			}
			c.effortSig.Set(modelpicker.NormalizeThinkingEffort(val))
		},
		Disabled:     disabledFn,
		OnOpenChange: c.syncOverlayState,
		OnSelect: func(picked string) {
			if c.busyDestSig.Peek() != "" {
				return
			}
			next := strings.TrimSpace(picked)
			c.modelIDSig.Set(next)
			if cur := modelpicker.NormalizeThinkingEffort(c.effortSig.Peek()); cur != "" {
				info := c.resolveThinkingInfo(next)
				valid := info.SupportsThinking && slices.ContainsFunc(info.Options, func(o modelpicker.ThinkingOption) bool {
					return strings.EqualFold(o.ID, cur)
				})
				if !valid {
					c.effortSig.Set("")
				}
			}
		},
	})
}

func (c *cardController) buildDestRow(
	key string,
	icon *ui.SVG,
	labelFn func() string,
	tipFn func() string,
	busyFn func() bool,
	disabledFn func() bool,
	trailing func(),
	onClick func(),
) {
	enabledFn := func() bool { return !disabledFn() }

	row := ui.Row().Key(key).Group().Style(
		s.Width(s.Fill), s.Height(34), s.Align(s.Center),
		s.Padding(0, theme.Space4, 0, theme.Space10), s.Gap(theme.Space8),
		theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn), s.Background(cur.Card),
				s.When(enabledFn,
					s.Hover(s.Background(cur.CardHover)),
					s.Pressed(s.Background(cur.Elevated)),
				),
			)
		}),
		theme.HoverOf(c.r),
	)

	row.Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:      key + "-pick",
			Label:    labelFn,
			Tooltip:  tipFn,
			Tone:     primitive.ToneBare,
			Align:    s.Center,
			Disabled: disabledFn,
			ExtraStyle: []s.Attr{
				s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
				s.Disabled(s.Opacity(0.42)),
			},
			OnClick: onClick,
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Show(busyFn, func() {
						c.buildRowSpinner(key + "-spin")
					}, func() {
						ui.Icon(icon).Style(
							s.Width(15), s.Height(15), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
						)
					})
					ui.Text(labelFn).Style(
						s.FontSize(theme.FontSmall), s.TextColor(s.Palette.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
				})
			},
		})
		if trailing != nil {
			trailing()
			return
		}
		ui.Box().Style(
			s.Margin(0, theme.Space4, 0, 0), s.NoShrink(true),
			s.Opacity(0),
			s.When(enabledFn, s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1))),
			theme.HoverOf(c.r),
		).Children(func() {
			ui.Icon(icons.Chevron).Style(
				s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(c.r, palFaint)),
			)
		})
	})
}

func (c *cardController) buildRowSpinner(key string) {
	reducedFn := theme.ReducedOf(c.r)
	mutedCol := theme.ColorOf(c.r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	box := ui.Box().Key(key).Style(s.Width(15), s.Height(15), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	box.Draw(func(painter *ui.Painter, rect ui.Rect) {
		col := ui.Untrack(mutedCol)
		cx := rect.X + rect.W/2
		cy := rect.Y + rect.H/2
		boxSize := min(rect.W, rect.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		if ui.Untrack(reducedFn) {
			trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			painter.Border(trackRect, col.Alpha(0.5), strokeW, rad)
			return
		}
		painter.AnimationFrameRate(60)
		ms := math.Mod(float64(painter.Now().UnixMilli()), 1100.0)
		if ms < 0 {
			ms += 1100.0
		}
		progress := float32(ms / 1100.0)
		circum := float32(2 * math.Pi * float64(rad))
		dash := circum / 12.0
		ring := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-progress*circum, dash, dash)
		painter.StrokePath(ring, strokeW, col)
	})
}

func (c *cardController) buildPendingErrorNotice() {
	ui.Show(func() bool { return strings.TrimSpace(c.errTextSig.Get()) != "" }, func() {
		ui.Box().Key(c.cardKey+"-err-wrap").Style(s.Width(s.Fill), s.Margin(theme.Space8, 0, 0, 0)).Children(func() {
			feedback.Banner(feedback.BannerSpec{
				Key:    c.cardKey + "-err",
				Tone:   feedback.BannerDanger,
				Icon:   icons.TriangleAlert,
				Detail: c.errTextSig.Get,
				Actions: func() {
					action.Button(action.ButtonSpec{
						Key:   c.cardKey + "-retry",
						Label: locales.CommonRetry,
						Icon:  icons.RotateCcw,
						Tone:  action.ToneSecondary,
						Size:  action.SizeXS,
						OnClick: func() {
							if c.lastAttempt != nil {
								c.submitDispatch(*c.lastAttempt)
							}
						},
					})
				},
			})
		})
	})
}
