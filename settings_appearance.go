// settings_appearance.go 渲染外观设置页（明暗主题、强调色、对比度、字号、代码高亮主题与动效偏好）。
package main

import (
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

func (a *app) buildAppearancePage(c *ui.Context, p palette, m locales.Messages) {
	reduced := a.reduceMotion(c)
	widthLabels := []string{m.SettingsChatWidthStandard(), m.SettingsChatWidthWide()}
	runStyleLabels := []string{m.SettingsRunningIndicatorBreathe(), m.SettingsRunningIndicatorSpinner()}
	reduceMotionLabels := []string{m.SettingsReduceMotionSystem(), m.SettingsReduceMotionOn(), m.SettingsReduceMotionOff()}

	if activeSkin, ok := a.activeStudioSkin(); ok {
		skinName := skinStudioDisplayName(m, activeSkin)
		ui.Row(c.Key("settings-skin-banner")).FillWidth().Padding(10, 12).Gap(10).AlignItems(ui.Center).
			Radius(p.rCard).Border(1, p.accent.Alpha(0.35)).Background(p.accentDim).Children(func() {
			ui.Icon(c, iconPalette).Size(16, 16).TextColor(p.accent).Shrink(0)
			ui.Text(c, m.SkinStudioAppearanceBanner(skinName)).FontSize(12.5).TextColor(p.ink).Grow(1).MinWidth(0)
			a.settingsButton(c, "settings-skin-open", m.SkinStudioOpenPanel(), p, func() {
				a.settingsOpen = false
				a.openSkinStudioPanel(c)
			})
			a.settingsButton(c, "settings-skin-restore", m.SkinStudioRestore(), p, func() {
				a.applySkinStudioID(nil)
			})
		})
	}

	a.buildThemeAndColorsSections(c, p, m)

	a.buildCodeAppearanceSection(c, p, m)

	a.settingsSectionBlock(c, m.SettingsAppearanceTypographyGroup(), p, func() {
		a.settingsRow(c, m.SettingsFontSizeTitle(), m.SettingsFontSizeDetail(), p, func() {
			form.NumberField(c, p.core, form.NumberFieldSpec{
				Key:   "set-fontsize",
				Label: m.SettingsFontSizeTitle(),
				Value: float64(a.prefs.fontSizeValue()),
				Min:   11,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.prefs.FontSize = int(math.Round(v))
					a.savePreferences()
					a.notifyPopoutWindows()
				},
			})
		})
		if runtime.GOOS == "darwin" {
			a.settingsRow(c, m.SettingsFontSmoothingTitle(), m.SettingsFontSmoothingDetail(), p, func() {
				a.settingsSwitch(c, "set-fontsmoothing", m.SettingsFontSmoothingTitle(), a.prefs.fontSmoothingEnabled(), p, func(on bool) {
					a.setFontSmoothingPreference(on, m.SettingsFontSmoothingRestartToast())
				})
			})
		}
		a.settingsRow(c, m.SettingsDiffMarkersTitle(), m.SettingsDiffMarkersDetail(), p, func() {
			selected := 0
			if a.prefs.diffMarkersMode() == "symbols" {
				selected = 1
			}
			diffLabels := []string{m.SettingsDiffMarkersColor(), m.SettingsDiffMarkersSymbols()}
			if plumeSegmented(c, "set-diffmarkers", &selected, diffLabels, false, reduced, p) {
				if selected == 1 {
					a.prefs.DiffMarkers = "symbols"
				} else {
					a.prefs.DiffMarkers = "color"
				}
				a.savePreferences()
				a.notifyPopoutWindows()
			}
		})
		a.settingsRow(c, m.SettingsChatWidthTitle(), m.SettingsChatWidthDetail(), p, func() {
			selected := 0
			if a.prefs.WideChat {
				selected = 1
			}
			if plumeSegmented(c, "set-chatwidth", &selected, widthLabels, false, reduced, p) {
				a.prefs.WideChat = selected == 1
				a.savePreferences()
				a.notifyPopoutWindows()
			}
		})
	})

	a.settingsSectionBlock(c, m.SettingsAppearanceMotionGroup(), p, func() {
		a.settingsRow(c, m.SettingsRunningIndicatorTitle(), m.SettingsRunningIndicatorDetail(), p, func() {
			selected := 0
			if a.prefs.runningIndicatorStyle() == "spinner" {
				selected = 1
			}
			if plumeSegmented(c, "set-runstyle", &selected, runStyleLabels, false, reduced, p) {
				a.prefs.RunningIndicator = runStyleValues[selected]
				a.savePreferences()
				a.notifyPopoutWindows()
			}
		})
		a.settingsRow(c, m.SettingsReduceMotionTitle(), m.SettingsReduceMotionDetail(), p, func() {
			selected := 0
			cur := a.prefs.reduceMotionMode()
			for i, v := range reduceMotionValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-reducemotion", &selected, reduceMotionLabels, false, reduced, p) {
				a.prefs.ReduceMotion = reduceMotionValues[selected]
				a.savePreferences()
				a.notifyPopoutWindows()
			}
		})
		a.settingsRow(c, m.SettingsResetAppearanceTitle(), m.SettingsResetAppearanceDetail(), p, func() {
			a.settingsButton(c, "reset-appearance", m.SettingsResetAppearanceButton(), p, func() {
				a.applySkinStudioID(nil)
				a.colorPickerKey = ""
				a.prefs.Theme = string(mygo.ThemeSystem)
				a.prefs.Accent = 0
				a.prefs.AccentColor = ""
				a.prefs.LightBackground = ""
				a.prefs.LightForeground = ""
				a.prefs.DarkBackground = ""
				a.prefs.DarkForeground = ""
				a.prefs.UIFont = ""
				a.appearanceFonts.uiFontEditing = false
				a.appearanceFonts.uiFontDraft = ""
				a.prefs.Contrast = nil
				a.prefs.FontSize = 0
				a.prefs.WideChat = false
				a.prefs.DiffMarkers = ""
				a.resetCodeAppearanceDefaults()
				a.prefs.RunningIndicator = ""
				a.prefs.ReduceMotion = ""
				a.prefs.Vibrancy = nil
				if a.setVibrancy != nil {
					a.setVibrancy(true)
				}
				a.prefs.FontSmoothing = nil
				if a.setFontSmoothing != nil {
					a.setFontSmoothing(true)
				}
				a.setThemeSource(mygo.ThemeSystem)
				a.savePreferences()
				a.notifyPopoutWindows()
				a.pushToast(ui.Toast{Title: m.SettingsResetAppearanceToast(), Type: "success"})
			})
		})
	})
}
