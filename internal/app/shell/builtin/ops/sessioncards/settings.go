// settings.go 实现 plume.session-status-cards 在「设置 › 插件」中的原生配置表单。
package sessioncards

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/sessioncards"
)

// BuildSettingsBody 在插件设置页展示运行计时与完成绿框留存两个原生开关。
func (p *Plugin) BuildSettingsBody(m locales.Messages) {
	if p == nil || !p.enabled.Load() {
		return
	}
	c := ui.Current()
	cfg := p.currentSettings()
	showTimerSig := ui.NewSignal(cfg.EffectiveShowTimer())
	clearOnViewSig := ui.NewSignal(cfg.EffectiveClearDoneOnView())
	build := func(lm locales.Messages) {
		kit.SettingsSectionBlock(lm.SessionCardsSettingsSection(), func() {
			kit.SettingsRow(lm.SessionCardsShowTimerTitle(), lm.SessionCardsShowTimerDetail(), func() {
				kit.SettingsSwitch("session-cards-show-timer", lm.SessionCardsShowTimerTitle(), showTimerSig, func(on bool) {
					updated := p.updateSettings(func(s *domain.Settings) {
						s.ShowTimer = domain.BoolPtr(on)
					})
					p.saveSettings(updated)
				})
			})
			kit.SettingsRow(lm.SessionCardsClearOnViewTitle(), lm.SessionCardsClearOnViewDetail(), func() {
				kit.SettingsSwitch("session-cards-clear-on-view", lm.SessionCardsClearOnViewTitle(), clearOnViewSig, func(on bool) {
					updated := p.updateSettings(func(s *domain.Settings) {
						s.ClearDoneOnView = domain.BoolPtr(on)
					})
					p.saveSettings(updated)
				})
			})
		})
	}
	if c != nil {
		ui.DynamicOn(c.Locale, func(loc string) {
			build(locales.In(loc))
		})
		return
	}
	build(m)
}
