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
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil || p == nil || !p.enabled.Load() {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)
	cfg := p.currentSettings()
	kit.SettingsSectionBlock(c, m.SessionCardsSettingsSection(), pal, func() {
		kit.SettingsRow(c, m.SessionCardsShowTimerTitle(), m.SessionCardsShowTimerDetail(), pal, func() {
			kit.SettingsSwitch(c, "session-cards-show-timer", m.SessionCardsShowTimerTitle(), cfg.EffectiveShowTimer(), reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.ShowTimer = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
			})
		})
		kit.SettingsRow(c, m.SessionCardsClearOnViewTitle(), m.SessionCardsClearOnViewDetail(), pal, func() {
			kit.SettingsSwitch(c, "session-cards-clear-on-view", m.SessionCardsClearOnViewTitle(), cfg.EffectiveClearDoneOnView(), reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.ClearDoneOnView = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
			})
		})
	})
}
