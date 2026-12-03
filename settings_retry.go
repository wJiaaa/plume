// settings_retry.go 渲染常规页的「请求重试」双规则折叠面板（网络中断与上游故障独立配置次数、不限开关、退避方式与间隔）。
package main

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/form"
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

func (a *app) updateRetryRule(kind llm.FailureKind, mutate func(*llm.RetryRule)) {
	pol := a.prefs.retryPolicy()
	if kind == llm.FailureNetwork {
		mutate(&pol.Network)
	} else {
		mutate(&pol.Upstream)
	}
	norm := llm.NormalizeRetryPolicy(pol)
	a.prefs.RetryPolicy = &norm
	a.prefs.RetryEnabled = nil
	a.prefs.RetryMaxAttempts = 0
	a.savePreferences()
	a.notifyPopoutWindows()
}

func (a *app) buildRetrySettingsSection(c *ui.Context, p palette, m locales.Messages) {
	pol := a.prefs.retryPolicy()
	reduced := a.reduceMotion(c)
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
		ui.Text(c, m.SettingsGeneralRetryGroup()).FontSize(12).FontWeight(500).TextColor(p.inkMuted).Padding(0, 2)
		ui.Text(c, m.SettingsRetryIntro()).FontSize(11.5).TextColor(p.inkFaint).Padding(0, 2)
		ui.Column(c).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).
			Dividers(1, p.lineSoft).Gap(1).Children(func() {
			for _, f := range faults {
				fault := f
				open := a.retryOpenKind == fault.kind
				a.buildRetryFaultRow(c, p, m, fault.kind, fault.title, fault.detail, fault.rule, open, reduced)
			}
		})
	})
}

func (a *app) buildRetryFaultRow(
	c *ui.Context,
	p palette,
	m locales.Messages,
	kind llm.FailureKind,
	title, detail string,
	rule llm.RetryRule,
	open, reduced bool,
) {
	keyPrefix := "set-retry-" + string(kind)
	ui.Column(c.Key(keyPrefix)).FillWidth().Children(func() {
		hdr := ui.ButtonBase(c.Key(keyPrefix+"-hdr")).FillWidth().Padding(14, 16).
			Cursor(ui.CursorPointer).Label(title)
		bg := ui.Transparent
		if hdr.Hovered() {
			bg = p.cardHover
		}
		p.hover(hdr.Background(bg))
		hdr.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				chevron := iconChevron
				if open {
					chevron = iconChevronDown
				}
				ui.Icon(c, chevron).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink)
					ui.Text(c, detail).FontSize(11.5).TextColor(p.inkFaint)
				})
				ui.Text(c, formatRetryRuleSummary(m, rule)).FontSize(12).FontFeatures("tnum").TextColor(p.inkMuted).Shrink(0)
			})
		})
		hdr.OnClick(func() {
			if a.retryOpenKind == kind {
				a.retryOpenKind = ""
			} else {
				a.retryOpenKind = kind
			}
		})

		plumeCollapsibleBlock(c, keyPrefix+"-body", open, reduced, func() {
			a.buildRetryFaultEditor(c, p, m, kind, keyPrefix, rule)
		})
	})
}

func (a *app) buildRetryFaultEditor(c *ui.Context, p palette, m locales.Messages, kind llm.FailureKind, keyPrefix string, rule llm.RetryRule) {
	unlimited := rule.Retries == nil
	retriesVal := 0.0
	if rule.Retries != nil {
		retriesVal = float64(*rule.Retries)
	}
	intervalSec := max(1, int(math.Round(float64(rule.IntervalMs)/1000.0)))
	maxIntervalSec := max(intervalSec, int(math.Round(float64(rule.MaxIntervalMs)/1000.0)))
	linear := rule.Strategy == llm.RetryStrategyLinear

	ui.Column(c).FillWidth().Padding(4, 16, 14, 38).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.End).Gap(16).Children(func() {
			retryLabeledField(c, p, m.SettingsRetryTimes(), func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					form.NumberField(c, p.core, form.NumberFieldSpec{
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
					a.settingsSwitch(c, keyPrefix+"-unlimited", m.SettingsRetryUnlimited(), unlimited, p, func(on bool) {
						a.updateRetryRule(kind, func(r *llm.RetryRule) {
							if on {
								r.Retries = nil
							} else {
								r.Retries = llm.RetryInt(10)
							}
						})
					})
					ui.Text(c, m.SettingsRetryUnlimited()).FontSize(12).TextColor(p.inkMuted)
				})
			})

			if unlimited || *rule.Retries > 0 {
				retryLabeledField(c, p, m.SettingsRetrySpacing(), func() {
					curLabel := m.SettingsRetryFixed()
					if linear {
						curLabel = m.SettingsRetryGrowing()
					}
					sel := form.Select(c, p.core, form.SelectSpec{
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
					form.NumberField(c, p.core, form.NumberFieldSpec{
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
						form.NumberField(c, p.core, form.NumberFieldSpec{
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
		ui.Text(c, note).FontSize(11.5).LineHeight(1.45).TextColor(p.inkFaint)
	})
}

func retryLabeledField(c *ui.Context, p palette, label string, control func()) {
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, label).FontSize(11.5).TextColor(p.inkMuted)
		control()
	})
}
