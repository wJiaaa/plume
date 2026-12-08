// settings.go 实现 plume.session-status-cards 在「设置 › 插件」中的原生配置表单。
package sessioncards

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/sessioncards"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsBody 在插件设置页展示运行计时与完成绿框留存两个原生开关。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	if p == nil || !p.enabled.Load() {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion()
	cfg := p.currentSettings()
	showTimerSig := ui.NewSignal(cfg.EffectiveShowTimer())
	clearOnViewSig := ui.NewSignal(cfg.EffectiveClearDoneOnView())
	kit.SettingsSectionBlock(m.SessionCardsSettingsSection(), pal, func() {
		kit.SettingsRow(m.SessionCardsShowTimerTitle(), m.SessionCardsShowTimerDetail(), pal, func() {
			kit.SettingsSwitch("session-cards-show-timer", m.SessionCardsShowTimerTitle(), showTimerSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.ShowTimer = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
			})
		})
		kit.SettingsRow(m.SessionCardsClearOnViewTitle(), m.SessionCardsClearOnViewDetail(), pal, func() {
			kit.SettingsSwitch("session-cards-clear-on-view", m.SessionCardsClearOnViewTitle(), clearOnViewSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.ClearDoneOnView = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
			})
		})
	})
}
