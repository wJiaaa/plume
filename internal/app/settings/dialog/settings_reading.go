// settings_reading.go 承载设置页「阅读排版」分组的宿主接线，同步阅读排版偏好、皮肤建议、草稿信号与跨窗口通知。
package dialog

import (
	readingview "plume/internal/app/settings/dialog/reading"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	coreappearance "plume/internal/core/appearance"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

func (a *view) readingState() *readingview.State {
	return a.host.readingState()
}

func (a *view) deactivateReadingSettings() {
	if a.host != nil && a.host.reading != nil {
		a.host.reading.Deactivate()
	}
}

func (a *view) readingHost() readingview.Host {
	notify := func() {
		a.app.SavePreferences()
		if a.host != nil && a.host.NotifyPopoutWindows != nil {
			a.host.NotifyPopoutWindows()
		}
	}
	return readingview.Host{
		ReadPref: func() prefs.MarkdownStylePref {
			return a.app.Prefs.ResolvedMarkdownStyle()
		},
		SavePref: func(pref prefs.MarkdownStylePref) {
			a.app.Prefs.SetMarkdownStyle(pref)
			notify()
		},
		ResetPref: func() {
			a.app.Prefs.ResetMarkdownStyle()
			notify()
		},
		ReadInlineSpec: func() codetheme.InlineSpec {
			return a.app.Prefs.InlineCodeSpec()
		},
		SaveInlineColors: func(lightBg, lightFg, darkBg, darkFg string) {
			a.app.Prefs.SetInlineCodeLightBg(lightBg)
			a.app.Prefs.SetInlineCodeLightFg(lightFg)
			a.app.Prefs.SetInlineCodeDarkBg(darkBg)
			a.app.Prefs.SetInlineCodeDarkFg(darkFg)
			notify()
		},
		ReadCodeStyle: func() prefs.CodeStyle {
			return a.app.Prefs.CodeStyle()
		},
		ReadBodyFontSize: func() float32 {
			return a.app.Prefs.FontSizeValue()
		},
		ReadUIFont: func(dark bool) string {
			return a.app.Prefs.UiFontStackFor(dark)
		},
		ReadSkinView: func() coreappearance.View {
			return a.app.Appearance.View
		},
		WatchSkinRev: func() uint64 {
			return kit.FnvMixUint64(a.app.Appearance.SkinRev(), a.app.Signals.Watch(kit.DomainPlugins))
		},
		InitialDark: func() bool {
			return theme.Peek().Dark
		},
		SetDraft:  a.app.Settings.SetMarkdownStyleDraft,
		PushToast: a.app.PushToast,
	}
}

func (a *view) buildReadingSettingsPage(m locales.Messages) {
	readingview.BuildPage(m, a.readingState(), a.readingHost())
}
