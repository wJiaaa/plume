// dispatch_rows.go 实现任务交办确认卡的四种派单去向行、派生会话列表、
// 新会话内联控制（做完送回开关、受控模型选择、思考档位弹出菜单）及失败错误横幅。
package sidechat

import (
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (c *dispatchController) buildDestinationRows() {
	anyBusy := func() bool { return c.busyDestSig.Get() != "" }
	isBusy := func(dest string) func() bool {
		return func() bool { return c.busyDestSig.Get() == dest }
	}
	peersMemo := ui.NewMemoFunc(func() []dispatchPeer {
		return c.detailsSig.Get().eligiblePeers()
	}, slices.Equal)

	ui.Column().Key(c.cardKey+"-dests").Style(
		s.Width(s.Fill), s.Margin(theme.Space10, 0, 0, 0), s.Gap(theme.Space4),
	).Children(func() {
		// 去向 1：交给主会话。
		c.buildDestRow(c.cardKey+"-to-main", icons.Forward,
			textDispatchToMain, textDispatchToMainTip,
			isBusy("main"), anyBusy, nil, func() {
				c.submitDispatch(dispatchAttempt{
					destKey: "main",
					action:  "enqueue",
				})
			})

		// 去向 2：交给本侧聊派生的未归档顶层会话接着做。
		ui.For(peersMemo, func(p dispatchPeer) string { return p.ID }, func(peer dispatchPeer) {
			p := peer
			c.buildDestRow(c.cardKey+"-peer-"+sanitizeKey(p.ID), icons.Repeat,
				func() string { return textDispatchContinue(p.Title) },
				textDispatchContinueTip,
				isBusy("existing:"+p.ID), anyBusy, nil, func() {
					c.submitDispatch(dispatchAttempt{
						destKey:     "existing:" + p.ID,
						action:      "peer",
						target:      p.ID,
						targetTitle: p.Title,
					})
				})
		})

		// 去向 3：开新会话（行尾内联做完送回开关、受控模型选择与思考档位选择）。
		c.buildNewSessionDestRow(isBusy("new"), anyBusy)

		// 去向 4：在这里做。
		c.buildDestRow(c.cardKey+"-do-here", icons.MessageCircle,
			textDispatchDoHere, textDispatchDoHereTip,
			isBusy("here"), anyBusy, nil, func() {
				c.submitDispatch(dispatchAttempt{
					destKey: "here",
					action:  "here",
				})
			})
	})
}

func (c *dispatchController) buildNewSessionDestRow(busyFn, disabledFn func() bool) {
	enabledFn := func() bool { return !disabledFn() }
	reportOn := c.reportBackSig.Get

	c.buildDestRow(c.cardKey+"-to-new", icons.SquarePen,
		textDispatchToNew, textDispatchToNewTip,
		busyFn, disabledFn, func() {
			ui.Row().Key(c.cardKey+"-new-controls").Style(
				s.NoShrink(true), s.Align(s.Center), s.Gap(2),
			).Children(func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:   c.cardKey + "-report-back",
					Label: textDispatchReportBack,
					Tooltip: func() string {
						if reportOn() {
							return textDispatchReportBackOnTip()
						}
						return textDispatchReportBackOffTip()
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
		}, func() {
			c.submitDispatch(dispatchAttempt{
				destKey:    "new",
				action:     "new",
				model:      c.modelIDSig.Peek(),
				effort:     c.effortSig.Peek(),
				reportBack: c.reportBackSig.Peek(),
			})
		})
}

func (c *dispatchController) resolveDispatchThinking(modelID string) (supports bool, defEffort string, opts []ThinkingOption) {
	sid := firstNonEmpty(c.detailsSig.Peek().ParentID, c.view.OwnerSessionID, c.view.SessionID)
	if c.deps.ResolveThinking != nil {
		info := c.deps.ResolveThinking(sid, strings.TrimSpace(modelID))
		if !info.SupportsThinking {
			return false, "off", nil
		}
		if len(info.Options) > 0 {
			return true, strings.ToLower(strings.TrimSpace(info.DefaultEffort)), info.Options
		}
	}
	fallback := make([]ThinkingOption, 0, len(thinkingEffortOptions))
	for _, item := range thinkingEffortOptions {
		if item.value == "" {
			continue
		}
		fallback = append(fallback, ThinkingOption{
			ID:        item.value,
			Label:     ui.Untrack(item.label),
			IsDefault: item.value == "medium",
		})
	}
	return true, "medium", fallback
}

func (c *dispatchController) buildModelPickerControl(disabledFn func() bool) {
	if c.deps.ModelPicker != nil {
		var defaultHint func() string
		if c.deps.ResolveThinking != nil {
			defaultHint = func() string {
				sid := firstNonEmpty(c.detailsSig.Get().ParentID, c.view.OwnerSessionID, c.view.SessionID)
				return strings.TrimSpace(c.deps.ResolveThinking(sid, "").DefaultModelName)
			}
		}
		ui.DynamicOn(c.modelIDSig.Get, func(sel string) {
			thinkingOptsFn := func() []ThinkingOption {
				supports, _, opts := c.resolveDispatchThinking(sel)
				if !supports || len(opts) <= 1 {
					return nil
				}
				return opts
			}
			selectedThinkingFn := func() string {
				if cur := strings.ToLower(strings.TrimSpace(c.effortSig.Get())); cur != "" {
					return cur
				}
				supports, defEff, opts := c.resolveDispatchThinking(sel)
				if !supports {
					return "off"
				}
				if defEff != "" {
					return defEff
				}
				if len(opts) > 0 {
					return opts[0].ID
				}
				return ""
			}
			c.deps.ModelPicker(ModelPickerOptions{
				Key:                c.cardKey + "-model",
				Selected:           sel,
				Compact:            true,
				Width:              240,
				FollowDefaultLabel: textDispatchModelInherit,
				FollowDefaultHint:  defaultHint,
				ThinkingOptions:    thinkingOptsFn,
				SelectedThinking:   selectedThinkingFn,
				OnSelectThinking: func(val string) {
					if c.busyDestSig.Peek() != "" {
						return
					}
					c.effortSig.Set(strings.ToLower(strings.TrimSpace(val)))
				},
				Disabled:     disabledFn,
				OnOpenChange: c.syncOverlayState,
				OnSelect: func(picked string) {
					if c.busyDestSig.Peek() != "" {
						return
					}
					next := strings.TrimSpace(picked)
					c.modelIDSig.Set(next)
					if cur := strings.ToLower(strings.TrimSpace(c.effortSig.Peek())); cur != "" && c.deps.ResolveThinking != nil {
						supports, _, opts := c.resolveDispatchThinking(next)
						valid := supports && slices.ContainsFunc(opts, func(o ThinkingOption) bool {
							return strings.EqualFold(o.ID, cur)
						})
						if !valid {
							c.effortSig.Set("")
						}
					}
				},
			})
		})
		return
	}
	labelFn := func() string {
		if id := strings.TrimSpace(c.modelIDSig.Get()); id != "" {
			return id
		}
		return textDispatchModelInherit()
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      c.cardKey + "-model-fallback",
		Label:    labelFn,
		Tooltip:  textDispatchModelLabel,
		Tone:     primitive.ToneGhost,
		Radius:   primitive.RadiusBtn,
		Height:   26,
		Padding:  s.Padding(0, 6),
		Align:    s.Center,
		Disabled: func() bool { return true },
		Children: func(_ primitive.InteractiveState) {
			ui.Text(labelFn).Style(
				s.FontSize(12.5), s.TextColor(theme.ColorOf(c.r, palInk)),
				s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(96),
			)
		},
	})
}

func (c *dispatchController) buildDestRow(
	key string,
	icon *ui.SVG,
	labelFn, tipFn func() string,
	busyFn, disabledFn func() bool,
	trailing func(),
	onPick func(),
) {
	enabledFn := func() bool { return !disabledFn() }
	mutedCol := theme.ColorOf(c.r, palMuted)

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
			OnClick: func() {
				if onPick != nil {
					onPick()
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Show(busyFn, func() {
						buildStatusSpinner(c.r, 15, palMuted)
					}, func() {
						ui.Icon(icon).Style(
							s.Width(15), s.Height(15), s.TextColor(mutedCol), s.NoShrink(true),
						)
					})
					ui.Text(labelFn).Style(
						s.FontSize(theme.FontSmall), s.TextColor(theme.ColorOf(c.r, palInk)),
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

// buildStatusSpinner 绘制与原版 StatusSpinner 一致的 6 段圆头虚线旋转指示器（1100ms 匀速旋转）；
// 减少动效开启时退化为半透明静态圆环，不在视图层引入 internal/app/state/anim。
func buildStatusSpinner(r ui.Reader[theme.Palette], size float32, pickCol func(theme.Palette) s.Color) {
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	box.Draw(func(painter *ui.Painter, rect ui.Rect) {
		cur := r.Peek()
		col := pickCol(cur)
		cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
		boxSize := min(rect.W, rect.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		if cur.Reduced {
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

func (c *dispatchController) buildPendingErrorNotice() {
	ui.Show(func() bool { return strings.TrimSpace(c.errTextSig.Get()) != "" }, func() {
		ui.Box().Key(c.cardKey+"-err-box").Style(s.Width(s.Fill), s.Margin(theme.Space8, 0, 0, 0)).Children(func() {
			feedback.Banner(feedback.BannerSpec{
				Key:    c.cardKey + "-err",
				Tone:   feedback.BannerDanger,
				Icon:   icons.TriangleAlert,
				Detail: c.errTextSig.Get,
				Actions: func() {
					ui.Show(func() bool { return c.lastAttempt != nil }, func() {
						action.Button(action.ButtonSpec{
							Key:      c.cardKey + "-retry",
							Label:    locales.CommonRetry,
							Icon:     icons.RotateCcw,
							Tone:     action.ToneSecondary,
							Size:     action.SizeXS,
							Disabled: func() bool { return c.busyDestSig.Get() != "" },
							OnClick: func() {
								if c.lastAttempt != nil {
									c.submitDispatch(*c.lastAttempt)
								}
							},
						})
					})
				},
			})
		})
	})
}
