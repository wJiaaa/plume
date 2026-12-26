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
	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	"plume/internal/core/appearance/background"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type skinBannerKey struct {
	hasSkin  bool
	skinName string
}

func (a *view) buildAppearancePage(m locales.Messages) {
	widthLabels := []string{m.SettingsChatWidthStandard(), m.SettingsChatWidthWide()}
	todoPosLabels := []string{m.SettingsTodoPositionCorner(), m.SettingsTodoPositionTranscript()}
	runStyleLabels := []string{m.SettingsRunningIndicatorBreathe(), m.SettingsRunningIndicatorSpinner()}
	diffLabels := []string{m.SettingsDiffMarkersColor(), m.SettingsDiffMarkersSymbols()}

	kit.SettingsPageHeader(table.PageHeaderSpec{
		Key:      "appearance-header",
		Icon:     icons.Palette,
		Title:    func() string { return m.SettingsNavAppearance() },
		Subtitle: func() string { return m.SettingsAppearanceSubtitle() },
	})
	darkMemo := a.newDarkModeMemo()
	skinMemo := ui.NewMemo(func() skinBannerKey {
		_ = a.app.Prefs.Theme()
		_ = a.app.Appearance.SkinRev()
		name, _, ok := a.activeStudioSkinInfo()
		return skinBannerKey{hasSkin: ok, skinName: name}
	})

	ui.DynamicOn(skinMemo.Get, func(k skinBannerKey) {
		a.buildSkinBanner(m, k)
	})
	a.buildStaticSkinsSection(m)

	a.buildThemeAndColorsSections(m, darkMemo, skinMemo)

	a.buildCodeAppearanceSection(m, darkMemo)

	a.buildTypographySection(m, diffLabels, widthLabels, todoPosLabels)

	a.buildMotionSection(m, runStyleLabels)
}

func (a *view) buildSkinBanner(m locales.Messages, k skinBannerKey) {
	if !k.hasSkin {
		return
	}
	r := theme.Reader()
	ui.Row().Key("settings-skin-banner").Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(10, 12), s.GapX(10), s.GapY(8),
		s.Align(s.Center), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.BorderColor(cur.Accent.Alpha(0.35)), s.Background(cur.AccentDim))
		}),
	).Children(func() {
		ui.Icon(icons.Palette).Style(s.Width(16), s.Height(16), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })), s.NoShrink(true))
		ui.Text(m.SkinStudioAppearanceBanner(k.skinName)).Style(
			s.FontSize(12.5), s.TextColor(s.Palette.Text), s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
		)
		kit.SettingsButton("settings-skin-restore", m.SkinStudioRestore(), func() {
			a.applySkinStudioID(nil)
		})
	})
}

func (a *view) buildStaticSkinsSection(m locales.Messages) {
	hasStatic := ui.NewMemo(func() bool {
		_ = a.app.Appearance.SkinRev()
		return len(a.app.Appearance.View.StaticSkins) > 0
	})
	ui.Show(hasStatic.Get, func() {
		kit.SettingsRowIcon(icons.Palette, m.SettingsAppearanceCurrentSkin(), m.SettingsAppearanceSubtitle(), func() {
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key:   "set-static-skin-select",
					Label: m.SettingsAppearanceCurrentSkin(),
					Value: func() string {
						_ = a.app.Appearance.SkinRev()
						view := a.app.Appearance.View
						if sk, ok := view.ActiveSkin(); ok && view.Active.Source == appearance.SourceStatic {
							return sk.Name
						}
						return m.SkinStudioRestore()
					},
					Width: 186,
				},
				Options: func() []form.SelectOption {
					view := a.app.Appearance.View
					activeStaticID := ""
					if sk, ok := view.ActiveSkin(); ok && view.Active.Source == appearance.SourceStatic {
						activeStaticID = sk.ID
					}
					opts := make([]form.SelectOption, 0, len(view.StaticSkins)+1)
					opts = append(opts, form.SelectOption{
						Key: "default", Title: m.SkinStudioRestore(), Selected: activeStaticID == "",
						OnClick: func() {
							a.applySkinStudioID(nil)
						},
					})
					for _, item := range view.StaticSkins {
						sk := item
						opts = append(opts, form.SelectOption{
							Key: "skin-" + sk.ID, Title: sk.Name, Selected: sk.ID == activeStaticID,
							OnClick: func() {
								id := sk.ID
								a.applySkinStudioID(&id)
							},
						})
					}
					return opts
				},
			})
		})
	}, nil)
}

func (a *view) buildTypographySection(m locales.Messages, diffLabels, widthLabels, todoPosLabels []string) {
	kit.SettingsSectionBlock(m.SettingsAppearanceTypographyGroup(), func() {
		kit.SettingsRowIcon(icons.Type, m.SettingsFontSizeTitle(), m.SettingsFontSizeDetail(), func() {
			fontSizeSig := watchDerivedSignal(func() float64 { return float64(a.app.Prefs.FontSizeValue()) })
			form.NumberField(form.NumberFieldSpec{
				Key:   "set-fontsize",
				Label: m.SettingsFontSizeTitle(),
				Value: fontSizeSig,
				Min:   11,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.app.Prefs.SetFontSize(int(math.Round(v)))
					a.savePreferences()
				},
			})
		})
		if runtime.GOOS == "darwin" {
			kit.SettingsRowIcon(icons.Eye, m.SettingsFontSmoothingTitle(), m.SettingsFontSmoothingDetail(), func() {
				fontSmoothingSig := watchDerivedSignal(a.app.Prefs.FontSmoothingEnabled)
				kit.SettingsSwitch("set-fontsmoothing", m.SettingsFontSmoothingTitle(), fontSmoothingSig, func(on bool) {
					if a.host.SetFontSmoothingPreference != nil {
						a.host.SetFontSmoothingPreference(on, m.SettingsFontSmoothingRestartToast())
					}
				})
			})
		}
		kit.SettingsRowIcon(icons.GitCompare, m.SettingsDiffMarkersTitle(), m.SettingsDiffMarkersDetail(), func() {
			diffSig := watchDerivedSignal(func() int {
				if a.app.Prefs.DiffMarkersMode() == "symbols" {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented("set-diffmarkers", diffSig, diffLabels, false, func(idx int) {
				if idx == 1 {
					a.app.Prefs.SetDiffMarkers("symbols")
				} else {
					a.app.Prefs.SetDiffMarkers("color")
				}
				a.savePreferences()
			})
		})
		kit.SettingsRowIcon(icons.Columns, m.SettingsChatWidthTitle(), m.SettingsChatWidthDetail(), func() {
			widthSig := watchDerivedSignal(func() int {
				if a.app.Prefs.WideChat() {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented("set-chatwidth", widthSig, widthLabels, false, func(idx int) {
				a.app.Prefs.SetWideChat(idx == 1)
				a.savePreferences()
			})
		})
		kit.SettingsRowIcon(icons.ListTodo, m.SettingsTodoPositionTitle(), m.SettingsTodoPositionDetail(), func() {
			todoSig := watchDerivedSignal(func() int {
				if a.app.Prefs.TodoInTranscript() {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented("set-todo-position", todoSig, todoPosLabels, false, func(idx int) {
				if idx == 1 {
					a.app.Prefs.SetTodoPosition("transcript")
				} else {
					a.app.Prefs.SetTodoPosition("corner")
				}
				a.savePreferences()
			})
		})
	})
}

func (a *view) buildMotionSection(m locales.Messages, runStyleLabels []string) {
	kit.SettingsSectionBlock(m.SettingsAppearanceMotionGroup(), func() {
		kit.SettingsRowIcon(icons.Activity, m.SettingsRunningIndicatorTitle(), m.SettingsRunningIndicatorDetail(), func() {
			runSig := watchDerivedSignal(func() int {
				if a.app.Prefs.RunningIndicatorStyle() == "spinner" {
					return 1
				}
				return 0
			})
			anim.PlumeSegmented("set-runstyle", runSig, runStyleLabels, false, func(idx int) {
				a.app.Prefs.SetRunningIndicator(kit.RunStyleValues[idx])
				a.savePreferences()
			})
		})
		kit.SettingsRowIcon(icons.Zap, m.SettingsAppearanceMotionEntryTitle(), m.SettingsAppearanceMotionEntryDetail(), func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					_ = a.app.Appearance.SkinRev()
					snap := a.app.Prefs.MotionSnapshot()
					_, meta := prefs.ResolveMotionSnapshot(snap, a.app.Appearance.View, false)
					if meta.EffectiveSource == prefs.MotionCustom {
						return m.SettingsMotionPresetCustom()
					}
					if meta.SkinName != "" && (meta.EffectiveSource == prefs.MotionPlugin || meta.EffectiveSource == prefs.MotionSkin) {
						return meta.SkinName
					}
					switch meta.Preset {
					case motion.PresetBreathe:
						return m.SettingsMotionPresetBreathe()
					case motion.PresetFocus:
						return m.SettingsMotionPresetFocus()
					case motion.PresetInstant:
						return m.SettingsMotionPresetInstant()
					default:
						return m.SettingsMotionPresetClear()
					}
				}).Style(
					s.FontSize(12), s.SingleLine(true),
					s.TextColor(s.Palette.TextMuted),
				)
				kit.SettingsButton("appearance-open-motion", m.SettingsAppearanceMotionEntryAction(), func() {
					a.app.OpenSettings(state.SecMotion)
				})
			})
		})
		kit.SettingsRowIcon(icons.Hand, m.SettingsPointerCursorTitle(), m.SettingsPointerCursorDetail(), func() {
			ptrSig := watchDerivedSignal(a.app.Prefs.UsePointerCursorEnabled)
			kit.SettingsSwitch("set-pointer-cursor", m.SettingsPointerCursorTitle(), ptrSig, func(on bool) {
				a.app.Prefs.SetUsePointerCursor(state.BoolPtr(on))
				a.savePreferences()
			})
		})
		kit.SettingsRowIcon(icons.RotateCcw, m.SettingsResetAppearanceTitle(), m.SettingsResetAppearanceDetail(), func() {
			kit.SettingsButton("reset-appearance", m.SettingsResetAppearanceButton(), func() {
				a.resetAllAppearanceDefaults(m)
			})
		})
	})
}

func (a *view) resetAllAppearanceDefaults(m locales.Messages) {
	a.app.Settings.SetColorPickerKey("")
	a.app.Prefs.SetTheme(string(mygo.ThemeSystem))
	a.app.Prefs.SetLightAccentColor("")
	a.app.Prefs.SetDarkAccentColor("")
	a.app.Prefs.SetLightBackground("")
	a.app.Prefs.SetLightForeground("")
	a.app.Prefs.SetDarkBackground("")
	a.app.Prefs.SetDarkForeground("")
	a.app.Prefs.SetLightUIFont("")
	a.app.Prefs.SetDarkUIFont("")
	a.app.Settings.AppearanceFonts.UiFontEditing = false
	a.app.Settings.AppearanceFonts.UiFontDraft = ""
	a.app.Prefs.SetLightContrast(nil)
	a.app.Prefs.SetDarkContrast(nil)
	a.app.Prefs.SetUsePointerCursor(nil)
	a.app.Prefs.SetFontSize(0)
	a.app.Prefs.SetWideChat(false)
	a.app.Prefs.SetTodoPosition("")
	a.app.Prefs.SetDiffMarkers("")
	a.resetCodeAppearanceDefaults()
	a.app.Prefs.SetRunningIndicator("")
	a.app.Prefs.SetChatBackground(nil)
	a.app.Prefs.SetGrain("")
	// 清空背景图偏好后再经 Host 撤下皮肤并触发 ClearBackdropCache 释放离屏烘焙纹理，防止弹出窗重绘旧图。
	a.applySkinStudioID(nil)
	a.app.Appearance.BumpBackdrop()
	if dir := a.app.DataDir; dir != "" {
		go func() { _, _ = background.PruneOrphans(dir) }()
	}
	a.app.Prefs.SetVibrancy(nil)
	if a.app.WindowVibrancySupported() && a.app.Host.SetVibrancy != nil {
		a.app.Host.SetVibrancy(true)
	}
	a.app.Prefs.SetFontSmoothing(state.BoolPtr(false))
	if a.app.Host.SetFontSmoothing != nil {
		a.app.Host.SetFontSmoothing(false)
	}
	a.setThemeSource(mygo.ThemeSystem)
	a.savePreferences()
	a.app.PushToast(ui.Toast{Title: m.SettingsResetAppearanceToast(), Type: "success"})
}
