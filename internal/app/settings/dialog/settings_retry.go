// settings_retry.go 渲染常规页的「请求重试」双规则折叠面板（网络中断与上游故障独立配置次数、不限开关、退避方式与间隔）。
package dialog

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func formatRetryRuleSummary(rule llm.RetryRule) string {
	var count string
	switch {
	case rule.Retries == nil:
		count = locales.SettingsRetryForever()
	case *rule.Retries == 0:
		return locales.SettingsRetryNever()
	default:
		count = locales.SettingsRetryCount(*rule.Retries)
	}
	fromSec := max(1, int(math.Round(float64(rule.IntervalMs)/1000.0)))
	maxSec := max(fromSec, int(math.Round(float64(rule.MaxIntervalMs)/1000.0)))
	pace := locales.SettingsRetryEveryN(fromSec)
	if rule.Strategy == llm.RetryStrategyLinear {
		pace = locales.SettingsRetryBackoff(fromSec, maxSec)
	}
	return count + " · " + pace
}

func (a *view) updateRetryRule(kind llm.FailureKind, mutate func(*llm.RetryRule)) {
	pol := ui.Untrack(a.app.Prefs.ResolvedRetryPolicy)
	if kind == llm.FailureNetwork {
		mutate(&pol.Network)
	} else {
		mutate(&pol.Upstream)
	}
	norm := llm.NormalizeRetryPolicy(pol)
	a.app.Prefs.SetRetryPolicy(&norm)
	a.app.SavePreferences()
	if a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
}

func (a *view) retryRuleFor(kind llm.FailureKind) llm.RetryRule {
	pol := a.app.Prefs.ResolvedRetryPolicy()
	if kind == llm.FailureNetwork {
		return pol.Network
	}
	return pol.Upstream
}

func (a *view) buildRetrySettingsSection() {
	faults := []struct {
		kind   llm.FailureKind
		icon   *ui.SVG
		title  func() string
		detail func() string
	}{
		{llm.FailureNetwork, icons.RefreshCw, locales.SettingsRetryNetworkTitle, locales.SettingsRetryNetworkDetail},
		{llm.FailureUpstream, icons.ShieldAlert, locales.SettingsRetryUpstreamTitle, locales.SettingsRetryUpstreamDetail},
	}
	r := theme.Reader()
	reducedFn := func() bool {
		_ = a.app.Prefs.ReduceMotionMode()
		return a.app.WatchReduceMotion()
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		table.SectionHeader(locales.SettingsGeneralRetryGroup, nil)
		ui.Column().Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space4, 0), s.Gap(theme.Space2), s.Overflow(s.Clip),
			table.SectionCardStyle(r),
		).Children(func() {
			for _, f := range faults {
				a.buildRetryFaultRow(f.kind, f.icon, f.title, f.detail, reducedFn)
			}
		})
	})
}

func (a *view) buildRetryFaultRow(
	kind llm.FailureKind,
	icon *ui.SVG,
	title, detail func() string,
	reducedFn func() bool,
) {
	keyPrefix := "set-retry-" + string(kind)
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	openReader := func() bool {
		return a.app.Settings.WatchRetryOpenKind() == kind
	}
	hovered := ui.NewSignal(false)

	ui.Column().Key(keyPrefix).Style(s.Width(s.Fill)).Children(func() {
		arrowCol := theme.AnimateColorTo(r, func() s.Color {
			cur := r.Get()
			if hovered.Get() {
				return cur.InkMuted
			}
			return cur.InkFaint
		}, ui.Animation{
			Duration:  anim.PlumeDurationBase,
			Ease:      theme.EasePlumeOut,
			NonMotion: true,
		})
		rot := theme.AnimateToOrJump(func() float32 {
			if openReader() {
				return 90
			}
			return 0
		}, ui.Animation{
			Duration: anim.PlumeDurationBase,
			Ease:     theme.EasePlumeOut,
		}, reducedFn)

		// 悬停标题行不铺灰底色（对齐 Electron Disclosure），仅由箭头前景色平缓加深。
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:       keyPrefix + "-hdr",
			Label:     title,
			Tone:      primitive.ToneBare,
			Radius:    primitive.RadiusNone,
			FillWidth: true,
			Padding:   s.Padding(12, 16),
			Expanded:  openReader,
			OnHover:   func(in bool) { hovered.Set(in) },
			OnClick: func() {
				if a.app.Settings.RetryOpenKind == kind {
					a.app.Settings.SetRetryOpenKind("")
				} else {
					a.app.Settings.SetRetryOpenKind(kind)
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(icons.Chevron).Style(
						s.Width(13), s.Height(13), s.NoShrink(true),
						s.TextColor(arrowCol.Get),
						ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }),
					)
					ui.Box().Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						ui.Icon(icon).Style(
							s.Width(16), s.Height(16),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })),
						)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Margin(0, 0, 0, theme.Space2), s.Gap(3)).Children(func() {
						ui.Text(title).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
						ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(inkFaint))
					})
					ui.Text(func() string {
						return formatRetryRuleSummary(a.retryRuleFor(kind))
					}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})
			},
		})

		anim.PlumeCollapseDynamic(keyPrefix+"-body", openReader, reducedFn, func() {
			a.buildRetryFaultEditor(kind, keyPrefix, reducedFn)
		})
	})
}

func retryRuleValues(rule llm.RetryRule) (unlimited bool, retries float64, intervalSec, maxWaitSec int, linear bool) {
	unlimited = rule.Retries == nil
	if rule.Retries != nil {
		retries = float64(*rule.Retries)
	}
	intervalSec = max(1, int(math.Round(float64(rule.IntervalMs)/1000.0)))
	maxWaitSec = max(intervalSec, int(math.Round(float64(rule.MaxIntervalMs)/1000.0)))
	linear = rule.Strategy == llm.RetryStrategyLinear
	return
}

func (a *view) buildRetryFaultEditor(kind llm.FailureKind, keyPrefix string, reducedFn func() bool) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	initRule := ui.Untrack(func() llm.RetryRule { return a.retryRuleFor(kind) })
	initUnlim, initRetries, initInterval, initMaxWait, initLinear := retryRuleValues(initRule)
	unlimitedSig := ui.NewSignal(initUnlim)
	retriesSig := ui.NewSignal(initRetries)
	intervalSig := ui.NewSignal(float64(initInterval))
	maxWaitSig := ui.NewSignal(float64(initMaxWait))
	linearSig := ui.NewSignal(initLinear)

	type retryRuleSnap struct {
		unlim   bool
		retries float64
		iv, mv  int
		lin     bool
	}
	readSnap := func() retryRuleSnap {
		unlim, rv, iv, mv, lin := retryRuleValues(a.retryRuleFor(kind))
		return retryRuleSnap{unlim, rv, iv, mv, lin}
	}
	firstSync := true
	ui.Watch(readSnap, func(next, _ retryRuleSnap) {
		if firstSync {
			firstSync = false
			return
		}
		if unlimitedSig.Peek() != next.unlim {
			unlimitedSig.Set(next.unlim)
		}
		if retriesSig.Peek() != next.retries {
			retriesSig.Set(next.retries)
		}
		if intervalSig.Peek() != float64(next.iv) {
			intervalSig.Set(float64(next.iv))
		}
		if maxWaitSig.Peek() != float64(next.mv) {
			maxWaitSig.Set(float64(next.mv))
		}
		if linearSig.Peek() != next.lin {
			linearSig.Set(next.lin)
		}
	})

	showSpacing := ui.NewMemo(func() bool {
		return unlimitedSig.Get() || int(math.Round(retriesSig.Get())) > 0
	})

	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 16, 14, 37), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.End), s.Gap(16)).Children(func() {
			retryLabeledField(locales.SettingsRetryTimes, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.DynamicOn(unlimitedSig.Get, func(unlimited bool) {
						form.NumberField(form.NumberFieldSpec{
							Key:      keyPrefix + "-times",
							Label:    locales.SettingsRetryTimes,
							Value:    retriesSig,
							Empty:    unlimited,
							Disabled: unlimited,
							Min:      0,
							Max:      float64(llm.RetryMaxCount),
							Step:     1,
							Width:    76,
							Unit:     locales.SettingsRetryTimesUnit(),
							OnChange: func(v float64) {
								n := int(math.Round(v))
								a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Retries = llm.RetryInt(n) })
							},
						})
					})
					kit.SettingsSwitch(keyPrefix+"-unlimited", locales.SettingsRetryUnlimited, unlimitedSig, func(on bool) {
						a.updateRetryRule(kind, func(r *llm.RetryRule) {
							if on {
								r.Retries = nil
							} else {
								r.Retries = llm.RetryInt(10)
							}
						})
					})
					ui.Text(locales.SettingsRetryUnlimited).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})

			ui.Show(showSpacing, func() {
				retryLabeledField(locales.SettingsRetrySpacing, func() {
					form.SelectMenu(form.SelectMenuSpec{
						Select: form.SelectSpec{
							Key: keyPrefix + "-strategy",
							Value: func() string {
								if linearSig.Get() {
									return locales.SettingsRetryGrowing()
								}
								return locales.SettingsRetryFixed()
							},
							Width: 118,
						},
						Options: func() []form.SelectOption {
							lin := linearSig.Peek()
							return []form.SelectOption{
								{Key: "fixed", Title: locales.SettingsRetryFixed(), Selected: !lin, OnClick: func() {
									a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Strategy = llm.RetryStrategyFixed })
								}},
								{Key: "linear", Title: locales.SettingsRetryGrowing(), Selected: lin, OnClick: func() {
									a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Strategy = llm.RetryStrategyLinear })
								}},
							}
						},
					}).Label(locales.SettingsRetrySpacing)
				})

				ui.Column().Style(s.Gap(5)).Children(func() {
					ui.Text(func() string {
						if linearSig.Get() {
							return locales.SettingsRetryFirstWait()
						}
						return locales.SettingsRetryInterval()
					}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					form.NumberField(form.NumberFieldSpec{
						Key:   keyPrefix + "-interval",
						Label: locales.SettingsRetryInterval,
						Value: intervalSig,
						Min:   1,
						Max:   3600,
						Step:  1,
						Width: 74,
						Unit:  locales.SettingsRetrySecUnit(),
						OnChange: func(v float64) {
							ms := int(math.Round(v)) * 1000
							a.updateRetryRule(kind, func(r *llm.RetryRule) {
								r.IntervalMs = ms
								if r.MaxIntervalMs < ms {
									r.MaxIntervalMs = ms
								}
							})
						},
					})
				})

				ui.Show(linearSig, func() {
					retryLabeledField(locales.SettingsRetryMaxWait, func() {
						form.NumberField(form.NumberFieldSpec{
							Key:   keyPrefix + "-maxwait",
							Label: locales.SettingsRetryMaxWait,
							Value: maxWaitSig,
							Min:   1,
							Max:   3600,
							Step:  1,
							Width: 74,
							Unit:  locales.SettingsRetrySecUnit(),
							OnChange: func(v float64) {
								iv := intervalSig.Peek()
								if v < iv {
									v = iv
									maxWaitSig.Set(v)
								}
								ms := int(math.Round(v)) * 1000
								a.updateRetryRule(kind, func(r *llm.RetryRule) { r.MaxIntervalMs = ms })
							},
						})
					})
				})
			})
		})

		ui.Text(func() string {
			unlim := unlimitedSig.Get()
			retries := int(math.Round(retriesSig.Get()))
			iv := max(1, int(math.Round(intervalSig.Get())))
			mv := max(iv, int(math.Round(maxWaitSig.Get())))
			switch {
			case !unlim && retries == 0:
				return locales.SettingsRetryFailFast()
			case linearSig.Get():
				return locales.SettingsRetryGrowingDetail(iv, min(mv, iv*2), min(mv, iv*3), mv)
			default:
				return locales.SettingsRetryFixedDetail()
			}
		}).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(inkFaint))
	})
}

func retryLabeledField(label func() string, control func()) {
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(label).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		control()
	})
}
