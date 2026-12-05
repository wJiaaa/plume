// settings_retry.go 渲染常规页的「请求重试」双规则折叠面板（网络中断与上游故障独立配置次数、不限开关、退避方式与间隔）。
package dialog

import (
	"math"
	"plume/internal/app/state/kit"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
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
	a.host.NotifyPopoutWindows()
}

func (a *view) buildRetrySettingsSection(c *ui.Context, p theme.Palette, m locales.Messages) {
	pol := a.Prefs.ResolvedRetryPolicy()
	reduced := a.ReduceMotion(c)
	faults := []struct {
		kind   llm.FailureKind
		title  string
		detail string
		rule   llm.RetryRule
	}{
		{llm.FailureNetwork, m.SettingsRetryNetworkTitle(), m.SettingsRetryNetworkDetail(), pol.Network},
		{llm.FailureUpstream, m.SettingsRetryUpstreamTitle(), m.SettingsRetryUpstreamDetail(), pol.Upstream},
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, m.SettingsGeneralRetryGroup()).FontSize(12).FontWeight(500).TextColor(p.InkMuted).Padding(0, 2)
		ui.Text(c, m.SettingsRetryIntro()).FontSize(11.5).TextColor(p.InkFaint).Padding(0, 2)
		ui.Column(c).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().
			Dividers(1, p.LineSoft).Gap(1).Children(func() {
			for _, f := range faults {
				fault := f
				open := a.Settings.RetryOpenKind == fault.kind
				a.buildRetryFaultRow(c, p, m, fault.kind, fault.title, fault.detail, fault.rule, open, reduced)
			}
		})
	})
}

func (a *view) buildRetryFaultRow(
	c *ui.Context,
	p theme.Palette,
	m locales.Messages,
	kind llm.FailureKind,
	title, detail string,
	rule llm.RetryRule,
	open, reduced bool,
) {
	keyPrefix := "set-retry-" + string(kind)
	ui.Column(c.Key(keyPrefix)).FillWidth().Children(func() {
		hdr := ui.ButtonBase(c.Key(keyPrefix+"-hdr")).FillWidth().Padding(12, 16).
			Cursor(ui.CursorPointer).Label(title).Expanded(open)
		arrowTarget := p.InkFaint
		if hdr.Hovered() {
			arrowTarget = p.InkMuted
		}
		arrowCol := p.AnimateColor(hdr, "retry-chevron-col", arrowTarget, ui.Animation{
			Duration:  anim.PlumeDurationBase,
			Ease:      theme.EasePlumeOut,
			NonMotion: true,
		})
		hdr.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				anim.RotatingChevron(c, open, 13, arrowCol, 0, reduced)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.Ink)
					ui.Text(c, detail).FontSize(11.5).TextColor(p.InkFaint)
				})
				ui.Text(c, formatRetryRuleSummary(m, rule)).FontSize(12).FontFeatures("tnum").TextColor(p.InkMuted).Shrink(0)
			})
		})
		hdr.OnClick(func() {
			if a.Settings.RetryOpenKind == kind {
				a.Settings.RetryOpenKind = ""
			} else {
				a.Settings.RetryOpenKind = kind
			}
		})

		anim.PlumeCollapse(c, keyPrefix+"-body", open, reduced, func() {
			a.buildRetryFaultEditor(c, p, m, kind, keyPrefix, rule)
		})
	})
}

func (a *view) buildRetryFaultEditor(c *ui.Context, p theme.Palette, m locales.Messages, kind llm.FailureKind, keyPrefix string, rule llm.RetryRule) {
	unlimited := rule.Retries == nil
	retriesVal := 0.0
	if rule.Retries != nil {
		retriesVal = float64(*rule.Retries)
	}
	intervalSec := max(1, int(math.Round(float64(rule.IntervalMs)/1000.0)))
	maxIntervalSec := max(intervalSec, int(math.Round(float64(rule.MaxIntervalMs)/1000.0)))
	linear := rule.Strategy == llm.RetryStrategyLinear

	ui.Column(c).FillWidth().Padding(0, 16, 14, 37).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.End).Gap(16).Children(func() {
			retryLabeledField(c, p, m.SettingsRetryTimes(), func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					form.NumberField(c, p, form.NumberFieldSpec{
						Key:      keyPrefix + "-times",
						Label:    m.SettingsRetryTimes(),
						Value:    retriesVal,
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
					kit.SettingsSwitch(c, keyPrefix+"-unlimited", m.SettingsRetryUnlimited(), unlimited, a.ReduceMotion(c), p, func(on bool) {
						a.updateRetryRule(kind, func(r *llm.RetryRule) {
							if on {
								r.Retries = nil
							} else {
								r.Retries = llm.RetryInt(10)
							}
						})
					})
					ui.Text(c, m.SettingsRetryUnlimited()).FontSize(12).TextColor(p.InkMuted)
				})
			})

			if unlimited || *rule.Retries > 0 {
				retryLabeledField(c, p, m.SettingsRetrySpacing(), func() {
					curLabel := m.SettingsRetryFixed()
					if linear {
						curLabel = m.SettingsRetryGrowing()
					}
					sel := form.Select(c, p, form.SelectSpec{
						Key:   keyPrefix + "-strategy",
						Label: m.SettingsRetrySpacing(),
						Value: curLabel,
						Width: 118,
					})
					sel.Menu(func(menu *ui.Menu) {
						if menu.Item(m.SettingsRetryFixed()).Checked(!linear).Chosen() {
							a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Strategy = llm.RetryStrategyFixed })
						}
						if menu.Item(m.SettingsRetryGrowing()).Checked(linear).Chosen() {
							a.updateRetryRule(kind, func(r *llm.RetryRule) { r.Strategy = llm.RetryStrategyLinear })
						}
					})
				})

				waitTitle := m.SettingsRetryInterval()
				if linear {
					waitTitle = m.SettingsRetryFirstWait()
				}
				retryLabeledField(c, p, waitTitle, func() {
					form.NumberField(c, p, form.NumberFieldSpec{
						Key:   keyPrefix + "-interval",
						Label: waitTitle,
						Value: float64(intervalSec),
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
					retryLabeledField(c, p, m.SettingsRetryMaxWait(), func() {
						form.NumberField(c, p, form.NumberFieldSpec{
							Key:   keyPrefix + "-maxwait",
							Label: m.SettingsRetryMaxWait(),
							Value: float64(maxIntervalSec),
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
		ui.Text(c, note).FontSize(11.5).LineHeight(1.45).TextColor(p.InkFaint)
	})
}

func retryLabeledField(c *ui.Context, p theme.Palette, label string, control func()) {
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, label).FontSize(11.5).TextColor(p.InkMuted)
		control()
	})
}
