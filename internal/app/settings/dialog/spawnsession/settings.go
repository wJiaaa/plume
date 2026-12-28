// settings.go 渲染 plume.spawn-session 的常规设置嵌入行（BuildGeneralRow）与模块详情页（BuildPage）。
package spawnsession

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// PluginID 是原生开新会话模块在设置目录中的唯一标识。
	PluginID = "plume.spawn-session"

	defaultMaxDismissed = 200
)

// Host 由设置宿主在主线程提供偏好读写、已忽略建议清理、响应式版本与 Toast 通知回调（直接消费 collabdata.SpawnModuleStats 单一真源）。
type Host struct {
	OffersEnabled    func() bool
	SetOffersEnabled func(bool)
	Stats            func() collabdata.SpawnModuleStats
	ClearDismissed   func() bool
	WatchRev         func() uint64
	NotifyToast      func(level, title, body string)
}

// BuildGeneralRow 渲染嵌入「设置 › 常规 › 行为」分组的「另开会话前先问我」单行开关。
func BuildGeneralRow(host Host) {
	readOffers := func() bool {
		if host.WatchRev != nil {
			_ = host.WatchRev()
		}
		if host.OffersEnabled != nil {
			return host.OffersEnabled()
		}
		if host.Stats != nil {
			return host.Stats().OffersEnabled
		}
		return true
	}
	offersSig := kit.WatchDerivedSignal(readOffers)
	table.SettingRow(icons.MessageSquarePlus, locales.SpawnSettingsOffersLabel, locales.SpawnSettingsOffersDesc, func() {
		form.Switch("spawnsession-offers-enabled", locales.SpawnSettingsOffersLabel, offersSig, func(on bool) {
			if host.SetOffersEnabled != nil {
				host.SetOffersEnabled(on)
			}
		})
	})
}

// BuildPage 渲染「设置 › 模块 › 开新会话与移交」原生详情页（含开关行、状态计数徽标与清空已忽略建议按钮）。
func BuildPage(host Host) {
	readStats := func() collabdata.SpawnModuleStats {
		if host.WatchRev != nil {
			_ = host.WatchRev()
		}
		var st collabdata.SpawnModuleStats
		if host.Stats != nil {
			st = host.Stats()
		}
		if st.MaxDismissed <= 0 {
			st.MaxDismissed = defaultMaxDismissed
		}
		return st
	}
	statsMemo := ui.NewMemo(readStats)

	ui.Column().Key("spawnsession-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		table.SectionBlock(locales.SpawnPluginName, nil, func() {
			BuildGeneralRow(host)
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(theme.Space12, theme.Space16),
				s.Align(s.Center),
				s.Gap(theme.Space8),
				s.Wrap(true),
			).Children(func() {
				display.Badge(display.BadgeSpec{
					Key: "spawnsession-stat-dismissed",
					Text: func() string {
						st := statsMemo.Get()
						return locales.SpawnSettingsDismissedCount(st.DismissedCount, st.MaxDismissed)
					},
					Tone: display.BadgeNeutral,
				})
				display.Badge(display.BadgeSpec{
					Key: "spawnsession-stat-links",
					Text: func() string {
						return locales.SpawnSettingsActiveLinks(statsMemo.Get().ActiveLinks)
					},
					Tone: display.BadgeInfo,
				})
				ui.Spacer()
				action.Button(action.ButtonSpec{
					Key:   "spawnsession-clear-dismissed",
					Label: locales.SpawnSettingsClearDismissed,
					Icon:  icons.Trash2,
					Tone:  action.ToneOutline,
					Size:  action.SizeXS,
					Disabled: func() bool {
						return statsMemo.Get().DismissedCount <= 0
					},
					OnClick: func() {
						if host.ClearDismissed == nil {
							return
						}
						if host.ClearDismissed() && host.NotifyToast != nil {
							host.NotifyToast("info", locales.SpawnPluginName(), locales.SpawnSettingsClearedToast())
						}
					},
				})
			})
		})
	})
}
