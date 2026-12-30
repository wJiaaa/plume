// sessions.go 渲染原生会话互通模块（plume.sessions）设置详情页：
// 实时脱敏回执与限流对计数、3 条可见性隔离规则与 5 条限流防循环护栏。
package collab

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

const (
	// SessionsPluginID 是原生会话互通模块在设置目录中的唯一标识。
	SessionsPluginID = "plume.sessions"

	defaultSessionsMaxFates = 200
	defaultSessionsMaxPairs = 256
)

// SessionsHost 由设置宿主在主线程注入只读统计读口与可选响应式版本信号（直接消费 collabdata.PeerStatsSnapshot 单一真源）。
type SessionsHost struct {
	Stats    func() collabdata.PeerStatsSnapshot
	WatchRev func() uint64 `wire:"optional"`
}

// BuildSessionsPage 渲染「设置 › 模块 › 会话互通」原生详情页。
func BuildSessionsPage(host SessionsHost) {
	readStats := func() collabdata.PeerStatsSnapshot {
		if host.WatchRev != nil {
			_ = host.WatchRev()
		}
		var st collabdata.PeerStatsSnapshot
		if host.Stats != nil {
			st = host.Stats()
		}
		if st.MaxFates <= 0 {
			st.MaxFates = defaultSessionsMaxFates
		}
		if st.MaxPairs <= 0 {
			st.MaxPairs = defaultSessionsMaxPairs
		}
		return st
	}
	statsMemo := ui.NewMemo(readStats)

	ui.Column().Key("sessions-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		table.SectionBlock(locales.SessionsSettingsStatsTitle, nil, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
					display.Badge(display.BadgeSpec{
						Key: "sessions-stat-total",
						Text: func() string {
							st := statsMemo.Get()
							return locales.SessionsSettingsTotalBadge(st.Total, st.MaxFates)
						},
						Tone: display.BadgeNeutral,
					})
					display.Badge(display.BadgeSpec{
						Key: "sessions-stat-pairs",
						Text: func() string {
							st := statsMemo.Get()
							return locales.SessionsSettingsPairsBadge(st.ActivePairs, st.MaxPairs)
						},
						Tone: display.BadgeNeutral,
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
					buildSessionsStateBadge("sessions-st-queued", locales.SessionsStateQueued, func() int { return statsMemo.Get().Queued }, display.BadgeInfo)
					buildSessionsStateBadge("sessions-st-awaiting", locales.SessionsStateAwaiting, func() int { return statsMemo.Get().Awaiting }, display.BadgeWarning)
					buildSessionsStateBadge("sessions-st-held", locales.SessionsStateHeld, func() int { return statsMemo.Get().Held }, display.BadgeWarning)
					buildSessionsStateBadge("sessions-st-delivered", locales.SessionsStateDelivered, func() int { return statsMemo.Get().Delivered }, display.BadgeSuccess)
					buildSessionsStateBadge("sessions-st-replied", locales.SessionsStateReplied, func() int { return statsMemo.Get().Replied }, display.BadgeSuccess)
					buildSessionsStateBadge("sessions-st-refused", locales.SessionsStateRefused, func() int { return statsMemo.Get().Refused }, display.BadgeDanger)
					buildSessionsStateBadge("sessions-st-undelivered", locales.SessionsStateUndelivered, func() int { return statsMemo.Get().Undelivered }, display.BadgeDanger)
				})
			})
		})

		table.SectionBlock(locales.SessionsSettingsVisibilityTitle, nil, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space6)).Children(func() {
				buildSessionsRuleLine("sessions-vis-1", locales.SessionsSettingsVisibilityRule1)
				buildSessionsRuleLine("sessions-vis-2", locales.SessionsSettingsVisibilityRule2)
				buildSessionsRuleLine("sessions-vis-3", locales.SessionsSettingsVisibilityRule3)
			})
		})

		table.SectionBlock(locales.SessionsSettingsLimitsTitle, nil, func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				display.Badge(display.BadgeSpec{Key: "sessions-lim-chars", Text: locales.SessionsSettingsLimitMaxChars, Tone: display.BadgeNeutral})
				display.Badge(display.BadgeSpec{Key: "sessions-lim-dedup", Text: locales.SessionsSettingsLimitDedup, Tone: display.BadgeNeutral})
				display.Badge(display.BadgeSpec{Key: "sessions-lim-bucket", Text: locales.SessionsSettingsLimitBucket, Tone: display.BadgeNeutral})
				display.Badge(display.BadgeSpec{Key: "sessions-lim-wake", Text: locales.SessionsSettingsLimitAutoWake, Tone: display.BadgeNeutral})
				display.Badge(display.BadgeSpec{Key: "sessions-lim-page", Text: locales.SessionsSettingsLimitReadPage, Tone: display.BadgeNeutral})
			})
		})
	})
}

func buildSessionsStateBadge(key string, label func() string, count func() int, tone display.BadgeTone) {
	display.Badge(display.BadgeSpec{
		Key: key,
		Text: func() string {
			return fmt.Sprintf("%s %d", label(), count())
		},
		Tone: tone,
	})
}

func buildSessionsRuleLine(key string, text func() string) {
	ui.Text(func() string {
		return "• " + text()
	}).Key(key).Style(
		s.FontSize(theme.FontCaption),
		s.LineHeight(1.48),
		s.TextColor(s.Palette.TextMuted),
	)
}
