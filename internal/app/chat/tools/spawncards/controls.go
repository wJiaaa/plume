// controls.go 提供 spawncards 共享的浮卡动效、按钮原语、工作树开关、24px 无框过程行、
// 直调 kit/modelpicker 的模型与思考选择器接线，以及 Offer 倒计时 Memo。
package spawncards

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	floatCardEnterDuration = 200 * time.Millisecond
	floatCardExitDuration  = 150 * time.Millisecond
)

func floatCardTransition(reduced bool) motion.Spec {
	if reduced {
		return motion.Spec{
			Transition: ui.Transition{
				Animation:    ui.Animation{Duration: -1},
				Opacity:      true,
				Pose:         true,
				ExitDuration: -1,
			},
		}
	}
	return motion.Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: floatCardEnterDuration, Ease: theme.EasePlumeOut},
			Opacity:      true,
			Pose:         true,
			ExitDuration: floatCardExitDuration,
			ExitEase:     motion.EaseIn,
		},
		Enter:    s.Of(s.Y(10), s.Opacity(0)),
		Exit:     s.Of(s.Y(8), s.Opacity(0)),
		HasEnter: true,
		HasExit:  true,
	}
}

type spawnBtnSpec struct {
	key      string
	label    func() string
	tooltip  func() string
	icon     *ui.SVG
	iconSize float32
	height   float32
	fontSize float32
	primary  bool
	disabled func() bool
	onClick  func()
}

func buildSpawnActionBtn(r ui.Reader[theme.Palette], spec spawnBtnSpec) {
	h := spec.height
	if h <= 0 {
		h = theme.HeightForm
	}
	fs := spec.fontSize
	if fs <= 0 {
		fs = theme.FontBody
	}
	weight := theme.WeightRegular
	if spec.primary {
		weight = theme.WeightMedium
	}
	enabledFn := func() bool {
		return spec.disabled == nil || !spec.disabled()
	}

	btnStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		var bg s.Color
		var fg s.Color
		var hoverBg s.Color
		var pressBg s.Color
		var hoverFg s.Color
		var pressFg s.Color
		if spec.primary {
			bg = cur.Ink
			fg = cur.Shell
			hoverBg = cur.Ink.Mix(cur.Shell, 0.14)
			pressBg = cur.Ink.Mix(cur.Shell, 0.24)
			hoverFg = cur.Shell
			pressFg = cur.Shell
		} else {
			bg = s.Transparent
			fg = cur.InkMuted
			hoverBg = cur.CardHover
			pressBg = cur.Elevated
			hoverFg = cur.Ink
			pressFg = cur.Ink
		}
		return s.Of(
			s.Background(bg),
			s.TextColor(fg),
			s.When(enabledFn,
				s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
				s.Focused(s.Background(hoverBg), s.TextColor(hoverFg)),
				s.Pressed(s.Background(pressBg), s.TextColor(pressFg)),
			),
		)
	})

	fgStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		if spec.primary {
			return s.TextColor(cur.Shell)
		}
		return s.Of(
			s.TextColor(cur.InkMuted),
			s.When(enabledFn,
				s.GroupHover(s.TextColor(cur.Ink)),
				s.GroupFocusWithin(s.TextColor(cur.Ink)),
				s.GroupPressed(s.TextColor(cur.Ink)),
			),
		)
	})

	extra := []s.Attr{btnStyle, theme.HoverOf(r)}
	if spec.disabled != nil {
		extra = append(extra, s.Disabled(s.Opacity(0.42)))
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        spec.key,
		Label:      spec.label,
		Tooltip:    spec.tooltip,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusSM,
		Height:     h,
		Padding:    s.Padding(0, theme.Space12),
		Align:      s.Center,
		Justify:    s.Center,
		ShrinkZero: true,
		Disabled:   spec.disabled,
		ExtraStyle: extra,
		OnClick:    spec.onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				if spec.icon != nil {
					sz := spec.iconSize
					if sz <= 0 {
						sz = 14
					}
					ui.Icon(spec.icon).Style(s.Width(sz), s.Height(sz), s.NoShrink(true), fgStyle)
				}
				if spec.label != nil {
					ui.Text(spec.label).Style(s.FontSize(fs), s.FontWeight(weight), s.SingleLine(true), fgStyle)
				}
			})
		},
	})
}

func buildWorktreeToggle(
	r ui.Reader[theme.Palette],
	key string,
	onFn, disabledFn func() bool,
	onChange func(bool),
) {
	enabledFn := func() bool { return disabledFn == nil || !disabledFn() }
	fgStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		if onFn() {
			return s.TextColor(cur.Accent)
		}
		if !enabledFn() {
			return s.TextColor(cur.InkMuted)
		}
		return s.Of(
			s.TextColor(cur.InkMuted),
			s.GroupHover(s.TextColor(cur.Ink)),
			s.GroupFocusWithin(s.TextColor(cur.Ink)),
		)
	})
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:   key,
		Label: locales.WtToggleLabel,
		Tooltip: func() string {
			if onFn() {
				return locales.WtToggleTipOn()
			}
			return locales.WtToggleTipOff()
		},
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusBtn,
		Height:     theme.HeightMD,
		Padding:    s.Padding(0, theme.Space10, 0, theme.Space8),
		Align:      s.Center,
		ShrinkZero: true,
		Disabled:   disabledFn,
		ExtraStyle: []s.Attr{
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				on := onFn()
				var bg s.Color
				var border s.Color
				var hoverBg s.Color
				var pressBg s.Color
				var borderW float32
				if on {
					bg = cur.AccentDim
					border = cur.Accent.Alpha(theme.Lerp(0.28, 0.36, cur.DarkMix))
					borderW = 1
					hoverBg = cur.Accent.Alpha(theme.Lerp(0.14, 0.22, cur.DarkMix))
					pressBg = cur.Accent.Alpha(theme.Lerp(0.18, 0.28, cur.DarkMix))
				} else {
					bg = cur.Ink.Alpha(theme.Lerp(0.04, 0.06, cur.DarkMix))
					hoverBg = cur.CardHover
					pressBg = cur.Elevated
				}
				attrs := []s.Attr{s.Background(bg)}
				if borderW > 0 {
					attrs = append(attrs, s.BorderWidth(borderW), s.BorderColor(border))
				}
				if enabledFn() {
					attrs = append(attrs,
						s.Hover(s.Background(hoverBg)),
						s.Focused(s.Background(hoverBg)),
						s.Pressed(s.Background(pressBg)),
					)
				}
				return s.Of(attrs...)
			}),
			theme.HoverOf(r),
			s.Disabled(s.Opacity(0.42)),
		},
		OnClick: func() {
			if !enabledFn() || onChange == nil {
				return
			}
			onChange(!onFn())
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(icons.GitFork).Style(s.Width(13), s.Height(13), s.NoShrink(true), fgStyle, theme.HoverOf(r))
				ui.Text(locales.WtToggleLabel).Style(
					s.FontSize(theme.FontControl),
					s.SingleLine(true),
					s.FontWeight(func() s.Weight {
						if onFn() {
							return theme.WeightMedium
						}
						return theme.WeightRegular
					}),
					fgStyle,
					theme.HoverOf(r),
				)
			})
		},
	})
}

type spawnFlowRowSpec struct {
	key            string
	verb           func() string
	summary        string
	trailing       func() string
	trailingDanger bool
	running        bool
	showChevron    bool
	label          func() string
	onClick        func()
}

func buildFlowRow(r ui.Reader[theme.Palette], spec spawnFlowRowSpec) {
	reducedFn := theme.ReducedOf(r)
	hasVerb := spec.verb != nil
	hasTrailing := spec.trailing != nil

	renderInner := func(interactive bool) {
		fgAttr := func(base, hover func(theme.Palette) s.Color) s.Attr {
			if !interactive {
				return s.TextColor(theme.ColorOf(r, base))
			}
			return s.Of(
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					hc := hover(cur)
					return s.Of(
						s.TextColor(base(cur)),
						s.GroupHover(s.TextColor(hc)),
						s.GroupFocusWithin(s.TextColor(hc)),
					)
				}),
				theme.HoverOf(r),
			)
		}
		faintFn := func(cur theme.Palette) s.Color { return cur.InkFaint }
		mutedFn := func(cur theme.Palette) s.Color { return cur.InkMuted }

		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MaxWidth(s.Percent(100))).Children(func() {
			ui.Icon(icons.SquarePen).Style(s.Width(13), s.Height(13), fgAttr(faintFn, mutedFn), s.NoShrink(true))
			if spec.verb != nil {
				ui.Text(spec.verb).Style(s.FontSize(theme.FontControl), fgAttr(faintFn, mutedFn), s.SingleLine(true), s.NoShrink(true))
			}
			if hasVerb && spec.summary != "" {
				ui.Box().Style(
					s.Width(2), s.Height(2), s.Radius(1), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						if interactive {
							return s.Of(
								s.Background(cur.InkFaint.Alpha(0.45)),
								s.GroupHover(s.Background(cur.InkMuted.Alpha(0.45))),
							)
						}
						return s.Background(cur.InkFaint.Alpha(0.45))
					}),
				)
			}
			if spec.summary != "" {
				if spec.running {
					summary := spec.summary
					ui.Box().Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
						primitive.Text(primitive.TextSpec{
							Value:         func() string { return summary },
							FontSize:      theme.FontControl,
							Color:         theme.ColorOf(r, faintFn),
							GlideLitColor: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }),
							TabularNums:   true,
							SingleLine:    true,
							Glide:         func() bool { return !reducedFn() },
						})
					})
				} else {
					ui.Text(spec.summary).Style(
						s.FontSize(theme.FontControl), fgAttr(faintFn, mutedFn),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				}
			}
			if hasTrailing {
				trailAttr := fgAttr(faintFn, mutedFn)
				if spec.trailingDanger {
					trailAttr = s.TextColor(s.Palette.Danger)
				}
				ui.Text(spec.trailing).Style(
					s.FontSize(theme.FontControl), trailAttr,
					s.Margin(0, 0, 0, theme.Space2), s.SingleLine(true), s.NoShrink(true),
				)
			}
			if spec.showChevron {
				ui.Icon(icons.Chevron).Style(
					s.Width(12), s.Height(12),
					fgAttr(
						func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.80) },
						func(cur theme.Palette) s.Color { return cur.InkMuted.Alpha(0.80) },
					),
					s.NoShrink(true),
				)
			}
		})
	}

	if spec.onClick == nil {
		ui.Row().Key(spec.key).Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(theme.HeightSM), s.Align(s.Center),
		).Role(ui.RoleStatus).Children(func() {
			renderInner(false)
		})
		return
	}

	labelFn := spec.label
	if labelFn == nil {
		if aria := strings.TrimSpace(spec.summary); aria != "" {
			labelFn = func() string { return aria }
		} else if spec.verb != nil {
			labelFn = spec.verb
		}
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:    spec.key,
		Label:  labelFn,
		Tone:   primitive.ToneBare,
		Radius: primitive.RadiusSM,
		Height: theme.HeightSM,
		Align:  s.Center,
		ExtraStyle: []s.Attr{
			s.AlignSelf(s.Start),
			s.MaxWidth(s.Percent(100)),
			theme.HoverOf(r),
		},
		OnClick: spec.onClick,
		Children: func(_ primitive.InteractiveState) {
			renderInner(true)
		},
	})
}

func resolveThinkingInfo(host Host, sessionID, modelID string) modelpicker.ModelThinkingInfo {
	var models []kit.ModelPickerOption
	if host.Models != nil {
		models = host.Models()
	}
	var fallbackModels []string
	var fallbackEfforts []string
	if host.ThinkingContext != nil {
		fallbackModels, fallbackEfforts = host.ThinkingContext(sessionID)
	}
	return modelpicker.ResolveModelThinking(modelpicker.ThinkingResolveRequest{
		Models:           models,
		ModelID:          strings.TrimSpace(modelID),
		FallbackModelIDs: fallbackModels,
		FallbackEfforts:  fallbackEfforts,
		Locale:           locales.ActiveLocale(),
	})
}

func buildSpawnModelPicker(
	r ui.Reader[theme.Palette],
	host Host,
	key, sessionID string,
	modelSig, effortSig *ui.Signal[string],
	disabledFn func() bool,
	preferTop bool,
	onModelChoose func(string),
	onEffortChoose func(string),
) {
	reducedFn := theme.ReducedOf(r)
	modelpicker.BuildPicker(modelpicker.Options{
		Key:                key,
		Selected:           modelSig.Get,
		Models:             host.Models,
		Compact:            true,
		Width:              240,
		PreferTop:          preferTop,
		FollowDefaultLabel: locales.SpawnCardModelDefault,
		FollowDefaultHint: func() string {
			return resolveThinkingInfo(host, sessionID, "").DefaultModelName
		},
		ThinkingOptions: func() []modelpicker.ThinkingOption {
			info := resolveThinkingInfo(host, sessionID, modelSig.Get())
			if !info.SupportsThinking || len(info.Options) <= 1 {
				return nil
			}
			return info.Options
		},
		SelectedThinking: func() string {
			info := resolveThinkingInfo(host, sessionID, modelSig.Get())
			return modelpicker.EffectiveThinkingSelection(effortSig.Get(), info)
		},
		OnSelectThinking: func(val string) {
			norm := modelpicker.NormalizeThinkingEffort(val)
			effortSig.Set(norm)
			if onEffortChoose != nil {
				onEffortChoose(norm)
			}
		},
		Disabled: disabledFn,
		Reduced:  ui.Untrack(reducedFn),
		OnSelect: func(chosen string) {
			next := strings.TrimSpace(chosen)
			if onModelChoose != nil {
				onModelChoose(next)
			}
		},
	})
}

func resolveOfferExpiry(viewExpiry time.Time, payloadMs int64) time.Time {
	if !viewExpiry.IsZero() {
		return viewExpiry
	}
	if payloadMs > 0 {
		return time.UnixMilli(payloadMs)
	}
	return time.Time{}
}

func uiNow(c *ui.Context) time.Time {
	if c != nil {
		return c.Now()
	}
	return time.Time{}
}

func mountOfferExpiryMemo(
	expiresAtSig *ui.Signal[time.Time],
	expiredSig *ui.Signal[bool],
	disposed *bool,
	onExpired func(),
) *ui.Memo[string] {
	c := ui.Current()
	tickSig := ui.NewSignal[uint64](0)
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var arm func(time.Time)
	arm = func(target time.Time) {
		stopTimer()
		if target.IsZero() || (disposed != nil && *disposed) {
			return
		}
		rem := target.Sub(c.Now())
		if rem <= 0 {
			return
		}
		wait := rem % time.Second
		if wait <= 0 {
			wait = time.Second
		}
		cancel = c.After(wait, func() {
			if disposed != nil && *disposed {
				return
			}
			tickSig.Update(func(v uint64) uint64 { return v + 1 })
			if !c.Now().Before(target) {
				expiredSig.Set(true)
				stopTimer()
				if onExpired != nil {
					onExpired()
				}
				return
			}
			arm(target)
		})
	}

	arm(ui.Untrack(expiresAtSig.Get))
	first := true
	ui.Watch(expiresAtSig.Get, func(next, _ time.Time) {
		// 跳过 ui.Watch 挂载首帧同步触发，仅响应后续截止时间变更。
		if first {
			first = false
			return
		}
		if next.IsZero() {
			stopTimer()
			return
		}
		if !c.Now().Before(next) {
			stopTimer()
			expiredSig.Set(true)
			if onExpired != nil {
				onExpired()
			}
			return
		}
		expiredSig.Set(false)
		arm(next)
	})
	ui.OnCleanup(stopTimer)

	return ui.NewMemo(func() string {
		_ = tickSig.Get()
		exp := expiresAtSig.Get()
		if exp.IsZero() {
			return ""
		}
		rem := exp.Sub(c.Now())
		if rem <= 0 {
			return ""
		}
		secs := int(rem.Seconds())
		return locales.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60))
	})
}
