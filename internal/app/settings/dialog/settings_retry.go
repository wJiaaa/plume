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
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func formatRetryRuleSummary(m locales.Messages, rule llm.RetryRule) string {
	var count string
	switch {
	case rule.Retries == nil:
		count = m.SettingsRetryForever()
	case *rule.Retries == 0:
		return m.SettingsRetryNever()
	default:
		count = m.SettingsRetryCount(*rule.Retries)
	}
	fromSec := max(1, int(math.Round(float64(rule.IntervalMs)/1000.0)))
	maxSec := max(fromSec, int(math.Round(float64(rule.MaxIntervalMs)/1000.0)))
	pace := m.SettingsRetryEveryN(fromSec)
	if rule.Strategy == llm.RetryStrategyLinear {
		pace = m.SettingsRetryBackoff(fromSec, maxSec)
	}
	return count + " · " + pace
}

func (a *view) updateRetryRule(kind llm.FailureKind, mutate func(*llm.RetryRule)) {
	pol := a.Prefs.ResolvedRetryPolicy()
	if kind == llm.FailureNetwork {
		mutate(&pol.Network)
	} else {
		mutate(&pol.Upstream)
	}
	norm := llm.NormalizeRetryPolicy(pol)
	a.Prefs.RetryPolicy = &norm
	a.Prefs.RetryEnabled = nil
	a.Prefs.RetryMaxAttempts = 0
	a.SavePreferences()
	if a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
	a.Signals.Notify(kit.DomainSettings)
}

func (a *view) retryRuleFor(kind llm.FailureKind) llm.RetryRule {
	pol := a.Prefs.ResolvedRetryPolicy()
	if kind == llm.FailureNetwork {
		return pol.Network
	}
	return pol.Upstream
}

func (a *view) buildRetrySettingsSection(p theme.Palette, m locales.Messages) {
	faults := []struct {
		kind   llm.FailureKind
		title  string
		detail string
	}{
		{llm.FailureNetwork, m.SettingsRetryNetworkTitle(), m.SettingsRetryNetworkDetail()},
		{llm.FailureUpstream, m.SettingsRetryUpstreamTitle(), m.SettingsRetryUpstreamDetail()},
	}

	ui.DynamicOn(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainTheme)
		return a.ReduceMotion()
	}, func(reduced bool) {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text(m.SettingsGeneralRetryGroup()).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(p.InkMuted), s.Padding(0, 2))
			ui.Text(m.SettingsRetryIntro()).Style(s.FontSize(11.5), s.TextColor(p.InkFaint), s.Padding(0, 2))
			ui.Column().Style(
				s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip), s.Gap(1),
			).Dividers(s.Rule{Width: 1, Color: p.LineSoft}).Children(func() {
				for _, f := range faults {
					a.buildRetryFaultRow(p, m, f.kind, f.title, f.detail, reduced)
				}
			})
		})
	})
}

func (a *view) buildRetryFaultRow(
	p theme.Palette,
	m locales.Messages,
	kind llm.FailureKind,
	title, detail string,
	reduced bool,
) {
	keyPrefix := "set-retry-" + string(kind)
	openReader := func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		return a.Settings.RetryOpenKind == kind
	}
	hovered := ui.NewSignal(false)

	ui.Column().Key(keyPrefix).Style(s.Width(s.Fill)).Children(func() {
		// 悬停标题行不铺灰底色（对齐 Electron Disclosure），仅由箭头前景色平缓加深。
		hdr := ui.ButtonBase().Key(keyPrefix+"-hdr").Style(
			s.Width(s.Fill), s.Padding(12, 16), s.Cursor(s.CursorPointer),
		).Label(title).Expanded(openReader).OnHover(func(in bool) { hovered.Set(in) })

		arrowCol := ui.AnimateColorTo(func() s.Color {
			if hovered.Get() {
				return p.InkMuted
			}
			return p.InkFaint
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
		}, func() bool { return reduced })

		hdr.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(icons.Chevron).Style(
					s.Width(13), s.Height(13), s.NoShrink(true),
					s.TextColor(arrowCol.Get),
					ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }),
				)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(p.Ink))
					ui.Text(detail).Style(s.FontSize(11.5), s.TextColor(p.InkFaint))
				})
				ui.Text(func() string {
					_ = a.Signals.Watch(kit.DomainSettings)
					return formatRetryRuleSummary(m, a.retryRuleFor(kind))
				}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.InkMuted), s.NoShrink(true))
			})
		})
		hdr.OnClick(func() {
			if a.Settings.RetryOpenKind == kind {
				a.Settings.RetryOpenKind = ""
			} else {
				a.Settings.RetryOpenKind = kind
			}
			a.Signals.Notify(kit.DomainSettings)
		})

		anim.PlumeCollapse(keyPrefix+"-body", openReader, reduced, func() {
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainSettings)
				a.buildRetryFaultEditor(p, m, kind, keyPrefix, a.retryRuleFor(kind), reduced)
			})
		})
	})
}

func (a *view) buildRetryFaultEditor(p theme.Palette, m locales.Messages, kind llm.FailureKind, keyPrefix string, rule llm.RetryRule, reduced bool) {
	unlimited := rule.Retries == nil
	retriesVal := 0.0
	if rule.Retries != nil {
		retriesVal = float64(*rule.Retries)
	}
	intervalSec := max(1, int(math.Round(float64(rule.IntervalMs)/1000.0)))
	maxIntervalSec := max(intervalSec, int(math.Round(float64(rule.MaxIntervalMs)/1000.0)))
	linear := rule.Strategy == llm.RetryStrategyLinear

	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 16, 14, 37), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.End), s.Gap(16)).Children(func() {
			retryLabeledField(p, m.SettingsRetryTimes(), func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					form.NumberField(p, form.NumberFieldSpec{
						Key:      keyPrefix + "-times",
						Label:    m.SettingsRetryTimes(),
						Value:    ui.NewSignal(retriesVal),
						Empty:    unlimited,
						Disabled: unlimited,
						Min:      0,
						Max:      float64(llm.RetryMaxCount),
						Step:     1,
						Width:    76,
						Unit:     m.SettingsRetryTimesUnit(),
						OnChange: func(v float64) {
							n := int(math.Round(v))
							a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Retries = llm.RetryInt(n) })
						},
					})
					kit.SettingsSwitch(keyPrefix+"-unlimited", m.SettingsRetryUnlimited(), ui.NewSignal(unlimited), reduced, p, func(on bool) {
						a.updateRetryRule(kind, func(r *llm.RetryRule) {
							if on {
								r.Retries = nil
							} else {
								r.Retries = llm.RetryInt(10)
							}
						})
					})
					ui.Text(m.SettingsRetryUnlimited()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
				})
			})

			if unlimited || *rule.Retries > 0 {
				retryLabeledField(p, m.SettingsRetrySpacing(), func() {
					curLabel := m.SettingsRetryFixed()
					if linear {
						curLabel = m.SettingsRetryGrowing()
					}
					sel := form.Select(p, form.SelectSpec{
						Key:   keyPrefix + "-strategy",
						Label: m.SettingsRetrySpacing(),
						Value: curLabel,
						Width: 118,
					})
					sel.Menu(func(menu *ui.Menu) {
						menu.Item(m.SettingsRetryFixed()).Checked(!linear).OnClick(func() {
							a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Strategy = llm.RetryStrategyFixed })
						})
						menu.Item(m.SettingsRetryGrowing()).Checked(linear).OnClick(func() {
							a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Strategy = llm.RetryStrategyLinear })
						})
					})
				})

				waitTitle := m.SettingsRetryInterval()
				if linear {
					waitTitle = m.SettingsRetryFirstWait()
				}
				retryLabeledField(p, waitTitle, func() {
					form.NumberField(p, form.NumberFieldSpec{
						Key:   keyPrefix + "-interval",
						Label: waitTitle,
						Value: ui.NewSignal(float64(intervalSec)),
						Min:   1,
						Max:   3600,
						Step:  1,
						Width: 74,
						Unit:  m.SettingsRetrySecUnit(),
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

				if linear {
					retryLabeledField(p, m.SettingsRetryMaxWait(), func() {
						form.NumberField(p, form.NumberFieldSpec{
							Key:   keyPrefix + "-maxwait",
							Label: m.SettingsRetryMaxWait(),
							Value: ui.NewSignal(float64(maxIntervalSec)),
							Min:   float64(intervalSec),
							Max:   3600,
							Step:  1,
							Width: 74,
							Unit:  m.SettingsRetrySecUnit(),
							OnChange: func(v float64) {
								ms := int(math.Round(v)) * 1000
								a.updateRetryRule(kind, func(r *llm.RetryRule) { r.MaxIntervalMs = ms })
							},
						})
					})
				}
			}
		})

		note := m.SettingsRetryFixedDetail()
		switch {
		case !unlimited && *rule.Retries == 0:
			note = m.SettingsRetryFailFast()
		case linear:
			note = m.SettingsRetryGrowingDetail(intervalSec, min(maxIntervalSec, intervalSec*2), min(maxIntervalSec, intervalSec*3), maxIntervalSec)
		}
		ui.Text(note).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(p.InkFaint))
	})
}

func retryLabeledField(p theme.Palette, label string, control func()) {
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(label).Style(s.FontSize(11.5), s.TextColor(p.InkMuted))
		control()
	})
}
