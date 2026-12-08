// settings_appearance.go 渲染外观设置页（明暗主题、强调色、对比度、字号、代码高亮主题与动效偏好）。
package appearance

import (
	"math"
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio/background"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type skinBannerKey struct {
	hasSkin  bool
	skinName string
}

func (a *view) buildAppearancePage(p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion()
	widthLabels := []string{m.SettingsChatWidthStandard(), m.SettingsChatWidthWide()}
	todoPosLabels := []string{m.SettingsTodoPositionCorner(), m.SettingsTodoPositionTranscript()}
	runStyleLabels := []string{m.SettingsRunningIndicatorBreathe(), m.SettingsRunningIndicatorSpinner()}
	reduceMotionLabels := []string{m.SettingsReduceMotionSystem(), m.SettingsReduceMotionOn(), m.SettingsReduceMotionOff()}
	diffLabels := []string{m.SettingsDiffMarkersColor(), m.SettingsDiffMarkersSymbols()}

	ui.DynamicOn(func() skinBannerKey {
		_ = a.appearanceRevision()
		name, _, ok := a.activeStudioSkinInfo(m)
		return skinBannerKey{hasSkin: ok, skinName: name}
	}, func(k skinBannerKey) {
		a.buildSkinBanner(p, m, k)
	})

	a.buildThemeAndColorsSections(p, m)

	a.buildCodeAppearanceSection(p, m)

	a.buildTypographySection(p, m, reduced, diffLabels, widthLabels, todoPosLabels)

	a.buildMotionSection(p, m, reduced, runStyleLabels, reduceMotionLabels)
}

func (a *view) buildSkinBanner(p theme.Palette, m locales.Messages, k skinBannerKey) {
	openStudio := func() {
		a.Settings.SettingsOpen = false
		if a.host.OpenSkinStudio != nil {
			a.host.OpenSkinStudio()
		}
		a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	}
	if k.hasSkin {
		ui.Row().Key("settings-skin-banner").Style(
			s.Width(s.Fill), s.Wrap(true), s.Padding(10, 12), s.GapX(10), s.GapY(8),
			s.Align(s.Center), s.Radius(p.RCard), s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.35)),
			s.Background(p.AccentDim),
		).Children(func() {
			ui.Icon(icons.Palette).Style(s.Width(16), s.Height(16), s.TextColor(p.Accent), s.NoShrink(true))
			ui.Text(m.SkinStudioAppearanceBanner(k.skinName)).Style(
				s.FontSize(12.5), s.TextColor(p.Ink), s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
			)
			kit.SettingsButton("settings-skin-open", m.SkinStudioOpenPanel(), p, openStudio)
			kit.SettingsButton("settings-skin-restore", m.SkinStudioRestore(), p, func() {
				a.applySkinStudioID(nil)
				a.Signals.Notify(kit.DomainSettings, kit.DomainTheme)
			})
		})
		return
	}
	ui.Row().Key("settings-skin-entry").Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(10, 12), s.GapX(10), s.GapY(8),
		s.Align(s.Center), s.Radius(p.RCard), s.BorderWidth(1), s.BorderColor(p.LineFloat),
		s.Background(p.Card),
	).Children(func() {
		ui.Icon(icons.Palette).Style(s.Width(16), s.Height(16), s.TextColor(p.Icon), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(2)).Children(func() {
			ui.Text(m.SkinStudioTitle()).Style(s.FontSize(13), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true))
			ui.Text(m.SkinStudioDesc()).Style(s.FontSize(12), s.TextColor(p.InkMuted))
		})
		kit.SettingsButton("settings-skin-open", m.SkinStudioOpenPanel(), p, openStudio)
	})
}

func (a *view) buildTypographySection(p theme.Palette, m locales.Messages, reduced bool, diffLabels, widthLabels, todoPosLabels []string) {
	kit.SettingsSectionBlock(m.SettingsAppearanceTypographyGroup(), p, func() {
		kit.SettingsRow(m.SettingsFontSizeTitle(), m.SettingsFontSizeDetail(), p, func() {
			fontSizeSig := watchAppearanceSignal(a, func() float64 { return float64(a.Prefs.FontSizeValue()) })
			form.NumberField(p, form.NumberFieldSpec{
				Key:   "set-fontsize",
				Label: m.SettingsFontSizeTitle(),
				Value: fontSizeSig,
				Min:   11,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.Prefs.FontSize = int(math.Round(v))
					a.saveAndNotify()
				},
			})
		})
		if runtime.GOOS == "darwin" {
			kit.SettingsRow(m.SettingsFontSmoothingTitle(), m.SettingsFontSmoothingDetail(), p, func() {
				smoothSig := watchAppearanceSignal(a, func() bool { return a.Prefs.FontSmoothingEnabled() })
				kit.SettingsSwitch("set-fontsmoothing", m.SettingsFontSmoothingTitle(), smoothSig, reduced, p, func(on bool) {
					if a.host.SetFontSmoothingPreference != nil {
						a.host.SetFontSmoothingPreference(on, m.SettingsFontSmoothingRestartToast())
					}
					a.Signals.Notify(kit.DomainSettings)
				})
			})
		}
		kit.SettingsRow(m.SettingsDiffMarkersTitle(), m.SettingsDiffMarkersDetail(), p, func() {
			diffSig := watchAppearanceSignal(a, func() int {
				if a.Prefs.DiffMarkersMode() == "symbols" {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented(p, "set-diffmarkers", diffSig, diffLabels, false, reduced, func(idx int) {
				if idx == 1 {
					a.Prefs.DiffMarkers = "symbols"
				} else {
					a.Prefs.DiffMarkers = "color"
				}
				a.saveAndNotify()
			})
		})
		kit.SettingsRow(m.SettingsChatWidthTitle(), m.SettingsChatWidthDetail(), p, func() {
			widthSig := watchAppearanceSignal(a, func() int {
				if a.Prefs.WideChat {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented(p, "set-chatwidth", widthSig, widthLabels, false, reduced, func(idx int) {
				a.Prefs.WideChat = idx == 1
				a.saveAndNotify()
			})
		})
		kit.SettingsRow(m.SettingsTodoPositionTitle(), m.SettingsTodoPositionDetail(), p, func() {
			todoSig := watchAppearanceSignal(a, func() int {
				if a.Prefs.TodoInTranscript() {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented(p, "set-todo-position", todoSig, todoPosLabels, false, reduced, func(idx int) {
				if idx == 1 {
					a.Prefs.TodoPosition = "transcript"
				} else {
					a.Prefs.TodoPosition = "corner"
				}
				a.saveAndNotify()
			})
		})
	})
}

func (a *view) buildMotionSection(p theme.Palette, m locales.Messages, reduced bool, runStyleLabels, reduceMotionLabels []string) {
	kit.SettingsSectionBlock(m.SettingsAppearanceMotionGroup(), p, func() {
		kit.SettingsRow(m.SettingsRunningIndicatorTitle(), m.SettingsRunningIndicatorDetail(), p, func() {
			runSig := watchAppearanceSignal(a, func() int {
				if a.Prefs.RunningIndicatorStyle() == "spinner" {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented(p, "set-runstyle", runSig, runStyleLabels, false, reduced, func(idx int) {
				a.Prefs.RunningIndicator = kit.RunStyleValues[idx]
				a.saveAndNotify()
			})
		})
		kit.SettingsRow(m.SettingsReduceMotionTitle(), m.SettingsReduceMotionDetail(), p, func() {
			rmSig := watchAppearanceSignal(a, func() int {
				cur := a.Prefs.ReduceMotionMode()
				for i, v := range kit.ReduceMotionValues {
					if v == cur {
						return i
					}
				}
				return 0
			})
			anim.PlumeSegmented(p, "set-reducemotion", rmSig, reduceMotionLabels, false, reduced, func(idx int) {
				a.Prefs.ReduceMotion = kit.ReduceMotionValues[idx]
				a.saveAndNotify()
			})
		})
		kit.SettingsRow("使用指针光标", "悬停按钮与可交互控件时显示手型指针光标。", p, func() {
			ptrSig := watchAppearanceSignal(a, func() bool { return a.Prefs.UsePointerCursorEnabled() })
			kit.SettingsSwitch("set-pointer-cursor", "使用指针光标", ptrSig, reduced, p, func(on bool) {
				a.Prefs.UsePointerCursor = state.BoolPtr(on)
				a.saveAndNotify()
			})
		})
		kit.SettingsRow(m.SettingsResetAppearanceTitle(), m.SettingsResetAppearanceDetail(), p, func() {
			kit.SettingsButton("reset-appearance", m.SettingsResetAppearanceButton(), p, func() {
				a.resetAllAppearanceDefaults(m)
			})
		})
	})
}

func (a *view) resetAllAppearanceDefaults(m locales.Messages) {
	a.Settings.ColorPickerKey = ""
	a.Prefs.Theme = string(mygo.ThemeSystem)
	a.Prefs.Accent = 0
	a.Prefs.AccentColor = ""
	a.Prefs.LightAccentColor = ""
	a.Prefs.DarkAccentColor = ""
	a.Prefs.LightBackground = ""
	a.Prefs.LightForeground = ""
	a.Prefs.DarkBackground = ""
	a.Prefs.DarkForeground = ""
	a.Prefs.UIFont = ""
	a.Prefs.LightUIFont = ""
	a.Prefs.DarkUIFont = ""
	a.Settings.AppearanceFonts.UiFontEditing = false
	a.Settings.AppearanceFonts.UiFontDraft = ""
	a.Prefs.Contrast = nil
	a.Prefs.LightContrast = nil
	a.Prefs.DarkContrast = nil
	a.Prefs.UsePointerCursor = nil
	a.Prefs.FontSize = 0
	a.Prefs.WideChat = false
	a.Prefs.TodoPosition = ""
	a.Prefs.DiffMarkers = ""
	a.resetCodeAppearanceDefaults()
	a.Prefs.RunningIndicator = ""
	a.Prefs.ReduceMotion = ""
	a.Prefs.ChatBackground = nil
	a.Prefs.Grain = ""
	// 清空背景图偏好后再经 Host 撤下皮肤并触发 ClearBackdropCache 释放离屏烘焙纹理，防止弹出窗重绘旧图。
	a.applySkinStudioID(nil)
	if dir := a.DataDir; dir != "" {
		go func() { _, _ = background.PruneOrphans(dir) }()
	}
	a.Prefs.Vibrancy = nil
	if a.Host.SetVibrancy != nil {
		a.Host.SetVibrancy(true)
	}
	a.Prefs.FontSmoothing = state.BoolPtr(false)
	if a.Host.SetFontSmoothing != nil {
		a.Host.SetFontSmoothing(false)
	}
	a.setThemeSource(mygo.ThemeSystem)
	a.saveAndNotify()
	a.PushToast(ui.Toast{Title: m.SettingsResetAppearanceToast(), Type: "success"})
}
