// settings_appearance.go 渲染外观设置页（明暗主题、强调色、对比度、字号、代码高亮主题与动效偏好）。
package main

import (
	"fmt"
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/action"
)

func (a *app) buildAppearancePage(c *ui.Context, p palette, m locales.Messages) {
	reduced := a.reduceMotion(c)
	themeLabels := themeOptionLabels(m)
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

	a.settingsSectionBlock(c, m.SettingsAppearanceThemeGroup(), p, func() {
		a.settingsRow(c, m.SettingsThemeTitle(), m.SettingsThemeDetail(), p, func() {
			selected := 0
			for i, source := range themeSources {
				if string(source) == a.prefs.Theme {
					selected = i
				}
			}
			if plumeSegmented(c, "set-theme", &selected, themeLabels, false, reduced, p) {
				a.chooseSkinStudioSystemTheme(themeSources[selected])
			}
		})
		a.settingsRow(c, m.SettingsAccentTitle(), m.SettingsAccentDetail(), p, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				for i, preset := range accentPresets {
					presetName := preset.name(m)
					dot := ui.ButtonBase(c.Key(fmt.Sprintf("accent-%d", i))).Size(24, 24).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(presetName).Tooltip(presetName)
					if a.prefs.Accent == i {
						dot.Border(2, p.ink)
					}
					dot.Children(func() {
						ui.Box(c).Size(15, 15).Radius(p.rXS).Background(preset.color)
					})
					index := i
					dot.OnClick(func() {
						a.prefs.Accent = index
						a.savePreferences()
						a.notifyPopoutWindows()
					})
				}
			})
		})
		a.settingsRow(c, m.SettingsContrastTitle(), m.SettingsContrastDetail(), p, func() {
			val := a.prefs.contrastValue()
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				s := ui.SliderBase(c.Key("set-contrast"), &val, 0, 1).Width(132).Height(22).Padding(0, 8).
					Cursor(ui.CursorPointer).Label(m.SettingsContrastTitle())
				s.Draw(func(painter *ui.Painter, r ui.Rect) {
					trackX := r.X + 8
					trackW := max(float32(1), r.W-16)
					cy := r.Y + r.H/2
					ratio := float32(min(max(val, 0), 1))
					painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW, H: 4}, p.line, 2)
					painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW * ratio, H: 4}, p.accent, 2)
					cx := trackX + trackW*ratio
					drawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.darkMix)
				})
				if s.Changed() {
					rounded := math.Round(val*20) / 20
					a.prefs.Contrast = &rounded
					a.savePreferences()
					a.notifyPopoutWindows()
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(val*100)))).FontSize(12).TextColor(p.inkMuted).FontFeatures("tnum").Width(34)
			})
		})
		if runtime.GOOS == "darwin" {
			a.settingsRow(c, m.SettingsVibrancyTitle(), m.SettingsVibrancyDetail(), p, func() {
				a.settingsSwitch(c, "set-vibrancy", m.SettingsVibrancyTitle(), a.prefs.vibrancyEnabled(), p, a.setWindowVibrancy)
			})
		}
	})

	a.settingsSectionBlock(c, m.SettingsAppearanceTypographyGroup(), p, func() {
		a.settingsRow(c, m.SettingsFontSizeTitle(), m.SettingsFontSizeDetail(), p, func() {
			selected := 1
			cur := int(a.prefs.fontSizeValue())
			for i, v := range fontSizeOptions {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-fontsize", &selected, fontSizeLabels, false, reduced, p) {
				a.prefs.FontSize = fontSizeOptions[selected]
				a.savePreferences()
			}
		})
		if runtime.GOOS == "darwin" {
			a.settingsRow(c, m.SettingsFontSmoothingTitle(), m.SettingsFontSmoothingDetail(), p, func() {
				a.settingsSwitch(c, "set-fontsmoothing", m.SettingsFontSmoothingTitle(), a.prefs.fontSmoothingEnabled(), p, func(on bool) {
					a.setFontSmoothingPreference(on, m.SettingsFontSmoothingRestartToast())
				})
			})
		}
		a.settingsRow(c, m.SettingsChatWidthTitle(), m.SettingsChatWidthDetail(), p, func() {
			selected := 0
			if a.prefs.WideChat {
				selected = 1
			}
			if plumeSegmented(c, "set-chatwidth", &selected, widthLabels, false, reduced, p) {
				a.prefs.WideChat = selected == 1
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsCodeThemeTitle(), m.SettingsCodeThemeDetail(), p, func() {
			cur := a.prefs.codeThemeID()
			ui.Row(c).Wrap().Gap(6).Justify(ui.End).MaxWidth(340).Children(func() {
				for _, preset := range codeThemePresets {
					pr := preset
					displayName := codeThemeDisplayName(m, pr)
					action.Chip(c, p.core, action.ChipSpec{
						Key:      "codetheme-" + pr.id,
						Label:    displayName,
						Selected: pr.id == cur,
						Accent:   true,
						OnClick: func() {
							a.prefs.CodeTheme = pr.id
							a.savePreferences()
						},
					})
				}
			})
		})
		a.settingsRow(c, m.SettingsCodeFontSizeTitle(), m.SettingsCodeFontSizeDetail(), p, func() {
			selected := 1
			cur := int(a.prefs.codeFontSizeValue())
			for i, v := range codeFontSizeOptions {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-codefontsize", &selected, codeFontSizeLabels, false, reduced, p) {
				a.prefs.CodeFontSize = codeFontSizeOptions[selected]
				a.savePreferences()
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
			}
		})
		a.settingsRow(c, m.SettingsResetAppearanceTitle(), m.SettingsResetAppearanceDetail(), p, func() {
			a.settingsButton(c, "reset-appearance", m.SettingsResetAppearanceButton(), p, func() {
				a.applySkinStudioID(nil)
				a.prefs.Theme = string(mygo.ThemeSystem)
				a.prefs.Accent = 0
				a.prefs.Contrast = nil
				a.prefs.FontSize = 0
				a.prefs.WideChat = false
				a.prefs.CodeTheme = ""
				a.prefs.CodeFontSize = 0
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
				a.pushToast(ui.Toast{Title: m.SettingsResetAppearanceToast(), Type: "success"})
			})
		})
	})
}
