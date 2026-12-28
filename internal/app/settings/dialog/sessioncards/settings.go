// settings.go 组合会话状态卡片的耗时与完成提示开关。
package sessioncards

import (
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

// PluginID 是会话状态卡片在内置模块目录中的标识。
const PluginID = "plume.session-status-cards"

// Host 由设置宿主在主线程提供偏好存储及保存入口。
type Host struct {
	Prefs           *prefs.Store
	SavePreferences func()
}

// BuildPage 渲染原生设置，开关即时生效并通过宿主保存。
func BuildPage(host Host) {
	table.SectionBlock(locales.SessionCardsSettingsSection, nil, func() {
		table.SettingRow(icons.Clock, locales.SessionCardsShowTimerTitle, locales.SessionCardsShowTimerDetail, func() {
			timer := kit.WatchDerivedSignal(host.Prefs.SessionCardsShowTimer)
			form.Switch("session-cards-timer", locales.SessionCardsShowTimerTitle, timer, func(on bool) {
				host.Prefs.SetSessionCardsShowTimer(on)
				host.SavePreferences()
			})
		})
		table.SettingRow(icons.CheckCircle, locales.SessionCardsClearOnViewTitle, locales.SessionCardsClearOnViewDetail, func() {
			clearDone := kit.WatchDerivedSignal(host.Prefs.SessionCardsClearDoneOnView)
			form.Switch("session-cards-clear", locales.SessionCardsClearOnViewTitle, clearDone, func(on bool) {
				host.Prefs.SetSessionCardsClearDoneOnView(on)
				host.SavePreferences()
			})
		})
	})
}
