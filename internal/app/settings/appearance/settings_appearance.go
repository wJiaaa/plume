// settings_appearance.go 渲染外观设置页（明暗主题、强调色、对比度、字号、代码高亮主题与动效偏好）。
package appearance

import (
	"math"
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	"plume/internal/core/appearance/background"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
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

func appearanceOutlineButton(key string, label func() string, onClick func()) {
	action.Button(action.ButtonSpec{
		Key:     key,
		Label:   label,
		Tone:    action.ToneOutline,
		Size:    action.SizeMD,
		OnClick: onClick,
	})
}

func (a *view) buildAppearancePage() {
	table.PageHeader(table.PageHeaderSpec{
		Key:      "appearance-header",
		Icon:     icons.Palette,
		Title:    locales.SettingsNavAppearance,
		Subtitle: locales.SettingsAppearanceSubtitle,
	})
	darkMemo := a.newDarkModeMemo()
	skinMemo := ui.NewMemo(func() skinBannerKey {
		_ = a.app.Prefs.Theme()
		_ = a.app.Appearance.SkinRev()
		name, _, ok := a.activeStudioSkinInfo()
		return skinBannerKey{hasSkin: ok, skinName: name}
	})

	ui.DynamicOn(skinMemo.Get, func(k skinBannerKey) {
		a.buildSkinBanner(k)
	})
	a.buildStaticSkinsSection()

	a.buildThemeAndColorsSections(darkMemo, skinMemo)

	a.buildCodeAppearanceSection(darkMemo)

	a.buildTypographySection()

	a.buildMotionSection()
}

func (a *view) buildSkinBanner(k skinBannerKey) {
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
		ui.Text(func() string { return locales.SkinStudioAppearanceBanner(k.skinName) }).Style(
			s.FontSize(12.5), s.TextColor(s.Palette.Text), s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
		)
		appearanceOutlineButton("settings-skin-restore", locales.SkinStudioRestore, func() {
			a.applySkinStudioID(nil)
		})
	})
}

func (a *view) buildStaticSkinsSection() {
	hasStatic := ui.NewMemo(func() bool {
		_ = a.app.Appearance.SkinRev()
		return len(a.app.Appearance.View().StaticSkins) > 0
	})
	ui.Show(hasStatic.Get, func() {
		table.SettingRow(icons.Palette, locales.SettingsAppearanceCurrentSkin, locales.SettingsAppearanceSubtitle, func() {
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key: "set-static-skin-select",
					Value: func() string {
						_ = a.app.Appearance.SkinRev()
						view := a.app.Appearance.View()
						if sk, ok := view.ActiveSkin(); ok && view.Active.Source == appearance.SourceStatic {
							return sk.Name
						}
						return locales.SkinStudioRestore()
					},
					Width: 186,
				},
				Options: func() []form.SelectOption {
					view := a.app.Appearance.View()
					activeStaticID := ""
					if sk, ok := view.ActiveSkin(); ok && view.Active.Source == appearance.SourceStatic {
						activeStaticID = sk.ID
					}
					opts := make([]form.SelectOption, 0, len(view.StaticSkins)+1)
					opts = append(opts, form.SelectOption{
						Key: "default", Title: locales.SkinStudioRestore(), Selected: activeStaticID == "",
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
			}).Label(locales.SettingsAppearanceCurrentSkin)
		})
	}, nil)
}

func (a *view) buildTypographySection() {
	table.SectionBlock(locales.SettingsAppearanceTypographyGroup, nil, func() {
		table.SettingRow(icons.Type, locales.SettingsFontSizeTitle, locales.SettingsFontSizeDetail, func() {
			fontSizeSig := kit.WatchDerivedSignal(func() float64 { return float64(a.app.Prefs.FontSizeValue()) })
			form.NumberField(form.NumberFieldSpec{
				Key:   "set-fontsize",
				Label: locales.SettingsFontSizeTitle,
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
			table.SettingRow(icons.Eye, locales.SettingsFontSmoothingTitle, locales.SettingsFontSmoothingDetail, func() {
				fontSmoothingSig := kit.WatchDerivedSignal(a.app.Prefs.FontSmoothingEnabled)
				form.Switch("set-fontsmoothing", locales.SettingsFontSmoothingTitle, fontSmoothingSig, func(on bool) {
					if a.host.SetFontSmoothingPreference != nil {
						a.host.SetFontSmoothingPreference(on, locales.SettingsFontSmoothingRestartToast())
					}
				})
			})
		}
		table.SettingRow(icons.GitCompare, locales.SettingsDiffMarkersTitle, locales.SettingsDiffMarkersDetail, func() {
			diffSig := kit.WatchDerivedSignal(func() int {
				if a.app.Prefs.DiffMarkersMode() == "symbols" {
					return 1
				}
				return 0
			})
			form.SegmentedOptions("set-diffmarkers", diffSig, []form.SegmentedOption{
				{Label: locales.SettingsDiffMarkersColor},
				{Label: locales.SettingsDiffMarkersSymbols},
			}, false, func(idx int) {
				if idx == 1 {
					a.app.Prefs.SetDiffMarkers("symbols")
				} else {
					a.app.Prefs.SetDiffMarkers("color")
				}
				a.savePreferences()
			})
		})
		table.SettingRow(icons.Columns, locales.SettingsChatWidthTitle, locales.SettingsChatWidthDetail, func() {
			widthSig := kit.WatchDerivedSignal(func() int {
				if a.app.Prefs.WideChat() {
					return 1
				}
				return 0
			})
			form.SegmentedOptions("set-chatwidth", widthSig, []form.SegmentedOption{
				{Label: locales.SettingsChatWidthStandard},
				{Label: locales.SettingsChatWidthWide},
			}, false, func(idx int) {
				a.app.Prefs.SetWideChat(idx == 1)
				a.savePreferences()
			})
		})
		table.SettingRow(icons.ListTodo, locales.SettingsTodoPositionTitle, locales.SettingsTodoPositionDetail, func() {
			todoSig := kit.WatchDerivedSignal(func() int {
				if a.app.Prefs.TodoInTranscript() {
					return 1
				}
				return 0
			})
			form.SegmentedOptions("set-todo-position", todoSig, []form.SegmentedOption{
				{Label: locales.SettingsTodoPositionCorner},
				{Label: locales.SettingsTodoPositionTranscript},
			}, false, func(idx int) {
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

func (a *view) buildMotionSection() {
	table.SectionBlock(locales.SettingsAppearanceMotionGroup, nil, func() {
		table.SettingRow(icons.Activity, locales.SettingsRunningIndicatorTitle, locales.SettingsRunningIndicatorDetail, func() {
			runSig := kit.WatchDerivedSignal(func() int {
				if a.app.Prefs.RunningIndicatorStyle() == "spinner" {
					return 1
				}
				return 0
			})
			form.SegmentedOptions("set-runstyle", runSig, []form.SegmentedOption{
				{Label: locales.SettingsRunningIndicatorBreathe},
				{Label: locales.SettingsRunningIndicatorSpinner},
			}, false, func(idx int) {
				a.app.Prefs.SetRunningIndicator(kit.RunStyleValues[idx])
				a.savePreferences()
			})
		})
		table.SettingRow(icons.Zap, locales.SettingsAppearanceMotionEntryTitle, locales.SettingsAppearanceMotionEntryDetail, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					_ = a.app.Appearance.SkinRev()
					snap := a.app.Prefs.MotionSnapshot()
					_, meta := prefs.ResolveMotionSnapshot(snap, a.app.Appearance.View(), false)
					if meta.EffectiveSource == prefs.MotionCustom {
						return locales.SettingsMotionPresetCustom()
					}
					if meta.SkinName != "" && (meta.EffectiveSource == prefs.MotionPlugin || meta.EffectiveSource == prefs.MotionSkin) {
						return meta.SkinName
					}
					switch meta.Preset {
					case motion.PresetBreathe:
						return locales.SettingsMotionPresetBreathe()
					case motion.PresetFocus:
						return locales.SettingsMotionPresetFocus()
					case motion.PresetInstant:
						return locales.SettingsMotionPresetInstant()
					default:
						return locales.SettingsMotionPresetClear()
					}
				}).Style(
					s.FontSize(12), s.SingleLine(true),
					s.TextColor(s.Palette.TextMuted),
				)
				appearanceOutlineButton("appearance-open-motion", locales.SettingsAppearanceMotionEntryAction, func() {
					a.app.OpenSettings(statenav.SecMotion)
				})
			})
		})
		table.SettingRow(icons.Sparkles, locales.SettingsHomePixelFoxTitle, locales.SettingsHomePixelFoxDetail, func() {
			foxSig := kit.WatchDerivedSignal(a.app.Prefs.HomePixelFoxEnabled)
			form.Switch("set-home-pixel-fox", locales.SettingsHomePixelFoxTitle, foxSig, func(on bool) {
				a.app.Prefs.SetHomePixelFox(prefs.BoolPtr(on))
				a.savePreferences()
			})
		})
		table.SettingRow(icons.Hand, locales.SettingsPointerCursorTitle, locales.SettingsPointerCursorDetail, func() {
			ptrSig := kit.WatchDerivedSignal(a.app.Prefs.UsePointerCursorEnabled)
			form.Switch("set-pointer-cursor", locales.SettingsPointerCursorTitle, ptrSig, func(on bool) {
				a.app.Prefs.SetUsePointerCursor(prefs.BoolPtr(on))
				a.savePreferences()
			})
		})
		table.SettingRow(icons.RotateCcw, locales.SettingsResetAppearanceTitle, locales.SettingsResetAppearanceDetail, func() {
			appearanceOutlineButton("reset-appearance", locales.SettingsResetAppearanceButton, func() {
				a.resetAllAppearanceDefaults()
			})
		})
	})
}

func (a *view) resetAllAppearanceDefaults() {
	a.uiState().SetColorPickerKey("")
	a.app.Prefs.SetTheme(string(mygo.ThemeSystem))
	a.app.Prefs.SetLightAccentColor("")
	a.app.Prefs.SetDarkAccentColor("")
	a.app.Prefs.SetLightBackground("")
	a.app.Prefs.SetLightForeground("")
	a.app.Prefs.SetDarkBackground("")
	a.app.Prefs.SetDarkForeground("")
	a.app.Prefs.SetLightUIFont("")
	a.app.Prefs.SetDarkUIFont("")
	fonts := a.fontsState()
	fonts.UiFontEditing = false
	fonts.UiFontDraft = ""
	fonts.BumpDraftRev()
	a.app.Prefs.SetLightContrast(nil)
	a.app.Prefs.SetDarkContrast(nil)
	a.app.Prefs.SetUsePointerCursor(nil)
	a.app.Prefs.SetHomePixelFox(nil)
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
	a.app.Prefs.SetFontSmoothing(prefs.BoolPtr(false))
	if a.app.Host.SetFontSmoothing != nil {
		a.app.Host.SetFontSmoothing(false)
	}
	a.setThemeSource(mygo.ThemeSystem)
	a.savePreferences()
	a.app.PushToast(ui.Toast{Title: locales.SettingsResetAppearanceToast(), Type: "success"})
}
