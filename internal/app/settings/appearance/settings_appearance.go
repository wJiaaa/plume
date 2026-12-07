// settings_appearance.go 渲染外观设置页（明暗主题、强调色、对比度、字号、代码高亮主题与动效偏好）。
package appearance

import (
	"math"
	"plume/internal/app/state/kit"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/skinstudio/background"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildAppearancePage(c *ui.Context, p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion(c)
	widthLabels := []string{m.SettingsChatWidthStandard(), m.SettingsChatWidthWide()}
	todoPosLabels := []string{m.SettingsTodoPositionCorner(), m.SettingsTodoPositionTranscript()}
	runStyleLabels := []string{m.SettingsRunningIndicatorBreathe(), m.SettingsRunningIndicatorSpinner()}
	reduceMotionLabels := []string{m.SettingsReduceMotionSystem(), m.SettingsReduceMotionOn(), m.SettingsReduceMotionOff()}

	if skinName, _, ok := a.activeStudioSkinInfo(m); ok {
		ui.Row(c.Key("settings-skin-banner")).FillWidth().Wrap().Padding(10, 12).GapX(10).GapY(8).AlignItems(ui.Center).
			Radius(p.RCard).Border(1, p.Accent.Alpha(0.35)).Background(p.AccentDim).Children(func() {
			ui.Icon(c, icons.Palette).Size(16, 16).TextColor(p.Accent).Shrink(0)
			ui.Text(c, m.SkinStudioAppearanceBanner(skinName)).FontSize(12.5).TextColor(p.Ink).Grow(1).Basis(200).MinWidth(0).MaxWidthPercent(100)
			kit.SettingsButton(c, "settings-skin-open", m.SkinStudioOpenPanel(), p, func() {
				a.Settings.SettingsOpen = false
				if a.host.OpenSkinStudio != nil {
					a.host.OpenSkinStudio(c)
				}
			})
			kit.SettingsButton(c, "settings-skin-restore", m.SkinStudioRestore(), p, func() {
				a.host.ApplySkinStudioID(nil)
			})
		})
	} else {
		ui.Row(c.Key("settings-skin-entry")).FillWidth().Wrap().Padding(10, 12).GapX(10).GapY(8).AlignItems(ui.Center).
			Radius(p.RCard).Border(1, p.LineFloat).Background(p.Card).Children(func() {
			ui.Icon(c, icons.Palette).Size(16, 16).TextColor(p.Icon).Shrink(0)
			ui.Column(c).Grow(1).Basis(200).MinWidth(0).MaxWidthPercent(100).Gap(2).Children(func() {
				ui.Text(c, m.SkinStudioTitle()).FontSize(13).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
				ui.Text(c, m.SkinStudioDesc()).FontSize(12).TextColor(p.InkMuted)
			})
			kit.SettingsButton(c, "settings-skin-open", m.SkinStudioOpenPanel(), p, func() {
				a.Settings.SettingsOpen = false
				if a.host.OpenSkinStudio != nil {
					a.host.OpenSkinStudio(c)
				}
			})
		})
	}

	a.buildThemeAndColorsSections(c, p, m)

	a.buildCodeAppearanceSection(c, p, m)

	kit.SettingsSectionBlock(c, m.SettingsAppearanceTypographyGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsFontSizeTitle(), m.SettingsFontSizeDetail(), p, func() {
			form.NumberField(c, p, form.NumberFieldSpec{
				Key:   "set-fontsize",
				Label: m.SettingsFontSizeTitle(),
				Value: float64(a.Prefs.FontSizeValue()),
				Min:   11,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.Prefs.FontSize = int(math.Round(v))
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				},
			})
		})
		if runtime.GOOS == "darwin" {
			kit.SettingsRow(c, m.SettingsFontSmoothingTitle(), m.SettingsFontSmoothingDetail(), p, func() {
				kit.SettingsSwitch(c, "set-fontsmoothing", m.SettingsFontSmoothingTitle(), a.Prefs.FontSmoothingEnabled(), a.ReduceMotion(c), p, func(on bool) {
					a.host.SetFontSmoothingPreference(on, m.SettingsFontSmoothingRestartToast())
				})
			})
		}
		kit.SettingsRow(c, m.SettingsDiffMarkersTitle(), m.SettingsDiffMarkersDetail(), p, func() {
			selected := 0
			if a.Prefs.DiffMarkersMode() == "symbols" {
				selected = 1
			}
			diffLabels := []string{m.SettingsDiffMarkersColor(), m.SettingsDiffMarkersSymbols()}
			if anim.PlumeSegmented(c, "set-diffmarkers", &selected, diffLabels, false, reduced, p) {
				if selected == 1 {
					a.Prefs.DiffMarkers = "symbols"
				} else {
					a.Prefs.DiffMarkers = "color"
				}
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			}
		})
		kit.SettingsRow(c, m.SettingsChatWidthTitle(), m.SettingsChatWidthDetail(), p, func() {
			selected := 0
			if a.Prefs.WideChat {
				selected = 1
			}
			if anim.PlumeSegmented(c, "set-chatwidth", &selected, widthLabels, false, reduced, p) {
				a.Prefs.WideChat = selected == 1
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			}
		})
		kit.SettingsRow(c, m.SettingsTodoPositionTitle(), m.SettingsTodoPositionDetail(), p, func() {
			selected := 0
			if a.Prefs.TodoInTranscript() {
				selected = 1
			}
			if anim.PlumeSegmented(c, "set-todo-position", &selected, todoPosLabels, false, reduced, p) {
				if selected == 1 {
					a.Prefs.TodoPosition = "transcript"
				} else {
					a.Prefs.TodoPosition = "corner"
				}
				a.SavePreferences()
				a.notifyPopoutWindows()
			}
		})
	})

	kit.SettingsSectionBlock(c, m.SettingsAppearanceMotionGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsRunningIndicatorTitle(), m.SettingsRunningIndicatorDetail(), p, func() {
			selected := 0
			if a.Prefs.RunningIndicatorStyle() == "spinner" {
				selected = 1
			}
			if anim.PlumeSegmented(c, "set-runstyle", &selected, runStyleLabels, false, reduced, p) {
				a.Prefs.RunningIndicator = kit.RunStyleValues[selected]
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			}
		})
		kit.SettingsRow(c, m.SettingsReduceMotionTitle(), m.SettingsReduceMotionDetail(), p, func() {
			selected := 0
			cur := a.Prefs.ReduceMotionMode()
			for i, v := range kit.ReduceMotionValues {
				if v == cur {
					selected = i
				}
			}
			if anim.PlumeSegmented(c, "set-reducemotion", &selected, reduceMotionLabels, false, reduced, p) {
				a.Prefs.ReduceMotion = kit.ReduceMotionValues[selected]
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			}
		})
		kit.SettingsRow(c, "使用指针光标", "悬停按钮与可交互控件时显示手型指针光标。", p, func() {
			kit.SettingsSwitch(c, "set-pointer-cursor", "使用指针光标", a.Prefs.UsePointerCursorEnabled(), reduced, p, func(on bool) {
				a.Prefs.UsePointerCursor = state.BoolPtr(on)
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			})
		})
		kit.SettingsRow(c, m.SettingsResetAppearanceTitle(), m.SettingsResetAppearanceDetail(), p, func() {
			kit.SettingsButton(c, "reset-appearance", m.SettingsResetAppearanceButton(), p, func() {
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
				if a.host.ApplySkinStudioID != nil {
					a.host.ApplySkinStudioID(nil)
				}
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
				a.host.SetThemeSource(mygo.ThemeSystem)
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
				a.PushToast(ui.Toast{Title: m.SettingsResetAppearanceToast(), Type: "success"})
			})
		})
	})
}
