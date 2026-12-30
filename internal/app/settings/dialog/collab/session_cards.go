// session_cards.go 组合会话状态卡片（plume.session-status-cards）的耗时与完成提示开关设置页。
package collab

import (
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

// SessionCardsPluginID 是会话状态卡片在内置模块目录中的唯一标识。
const SessionCardsPluginID = "plume.session-status-cards"

// SessionCardsHost 由设置宿主在主线程提供偏好存储及保存入口。
type SessionCardsHost struct {
	Prefs           *prefs.Store
	SavePreferences func()
}

// BuildSessionCardsPage 渲染会话状态卡片原生设置页，开关即时生效并通过宿主保存。
func BuildSessionCardsPage(host SessionCardsHost) {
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
