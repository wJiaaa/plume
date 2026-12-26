// settings_appearance_code.go 渲染外观页的「代码外观」分组：浅/深代码高亮选择、阅读排版跳转入口、双主题实时预览、代码字号/行高与独立重置。
package appearance

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/markdownstyle"
)

var (
	codeLineHeightPresetVals = []float32{1.4, 1.6, 1.8, 2.0}
	codePreviewSampleLines   = []string{
		"// 把名字招呼一下",
		"function greet(name: string): string {",
		"  const times = 2;",
		"  return `Hello, ${name}!`.repeat(times);",
		"}",
	}
)

func (a *view) effectiveDarkMode() bool {
	if a.host.ActiveSkinOverride != nil {
		if skin := a.host.ActiveSkinOverride(); skin != nil {
			return skin.Dark
		}
	}
	if a.host.ResolvedDarkTarget != nil {
		return a.host.ResolvedDarkTarget()
	}
	return false
}

func (a *view) resetCodeAppearanceDefaults() {
	a.app.Prefs.SetCodeLightTheme("")
	a.app.Prefs.SetCodeDarkTheme("")
	a.app.Prefs.SetCodeFont("")
	a.app.Prefs.SetCodeFontSize(0)
	a.app.Prefs.SetCodeLineHeight(0)
	a.app.Prefs.SetCodeLetterSpacing(0)
	a.app.Prefs.SetInlineCodeLightBg("")
	a.app.Prefs.SetInlineCodeLightFg("")
	a.app.Prefs.SetInlineCodeDarkBg("")
	a.app.Prefs.SetInlineCodeDarkFg("")
	a.app.Settings.AppearanceFonts.SetCodeCustomOpen(false)
	a.app.Settings.AppearanceFonts.CodeFontEditing = false
	a.app.Settings.AppearanceFonts.CodeFontDraft = ""
}

func (a *view) buildCodeAppearanceSection(m locales.Messages, darkMemo *ui.Memo[bool]) {
	table.SectionBlock(m.SettingsCodeAppearanceGroup, func() {
		action.Button(action.ButtonSpec{
			Key:      "reset-code-appearance",
			Label:    func() string { return m.SettingsCodeResetButton() },
			Icon:     icons.RotateCcw,
			Tone:     action.ToneGhost,
			Size:     action.SizeSM,
			IconSize: 12,
			OnClick: func() {
				a.resetCodeAppearanceDefaults()
				a.savePreferences()
				a.app.PushToast(ui.Toast{Title: m.SettingsCodeResetToast(), Type: "success"})
			},
		})
	}, func() {
		kit.SettingsRow(m.SettingsCodeLightThemeTitle(), m.SettingsCodeLightThemeDetail(), func() {
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key:   "set-code-light-theme",
					Label: m.SettingsCodeLightThemeTitle(),
					Value: func() string {
						return codetheme.Label(m, codetheme.FindLight(a.app.Prefs.CodeLightThemeID()))
					},
					Width: 186,
				},
				Options: func() []form.SelectOption {
					cur := codetheme.FindLight(ui.Untrack(a.app.Prefs.CodeLightThemeID))
					opts := make([]form.SelectOption, 0, len(codetheme.LightThemes))
					for _, spec := range codetheme.LightThemes {
						item := spec
						opts = append(opts, form.SelectOption{
							Key: "cl-" + item.ID, Title: codetheme.Label(m, item), Selected: item.ID == cur.ID,
							OnClick: func() {
								a.app.Prefs.SetCodeLightTheme(item.ID)
								a.savePreferences()
							},
						})
					}
					return opts
				},
			})
		})

		kit.SettingsRow(m.SettingsCodeDarkThemeTitle(), m.SettingsCodeDarkThemeDetail(), func() {
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key:   "set-code-dark-theme",
					Label: m.SettingsCodeDarkThemeTitle(),
					Value: func() string {
						return codetheme.Label(m, codetheme.FindDark(a.app.Prefs.CodeDarkThemeID()))
					},
					Width: 186,
				},
				Options: func() []form.SelectOption {
					cur := codetheme.FindDark(ui.Untrack(a.app.Prefs.CodeDarkThemeID))
					opts := make([]form.SelectOption, 0, len(codetheme.DarkThemes))
					for _, spec := range codetheme.DarkThemes {
						item := spec
						opts = append(opts, form.SelectOption{
							Key: "cd-" + item.ID, Title: codetheme.Label(m, item), Selected: item.ID == cur.ID,
							OnClick: func() {
								a.app.Prefs.SetCodeDarkTheme(item.ID)
								a.savePreferences()
							},
						})
					}
					return opts
				},
			})
		})

		a.buildReadingEntryRow(m)

		type codePreviewKey struct {
			style    state.CodeAppearanceSnap
			bodySize float32
			darkMode bool
		}
		ui.DynamicOn(func() codePreviewKey {
			return codePreviewKey{
				style:    a.app.Prefs.CodeAppearanceSnap(a.app.Settings.AppearanceFonts.WatchCodeCustomOpen()),
				bodySize: a.app.Prefs.FontSizeValue(),
				darkMode: darkMemo.Get(),
			}
		}, func(k codePreviewKey) {
			lightSpec := codetheme.FindLight(k.style.LightTheme)
			darkSpec := codetheme.FindDark(k.style.DarkTheme)
			a.buildCodeAppearancePreviewRow(m, lightSpec, darkSpec, k.bodySize)
		})

		a.buildCodeFontRows(m)

		kit.SettingsRow(m.SettingsCodeFontSizeTitle(), m.SettingsCodeFontSizeDetail(), func() {
			codeSizeSig := watchDerivedSignal(func() float64 { return float64(a.app.Prefs.CodeFontSizeValue()) })
			form.NumberField(form.NumberFieldSpec{
				Key:   "set-codefontsize",
				Label: m.SettingsCodeFontSizeTitle(),
				Value: codeSizeSig,
				Min:   10,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.app.Prefs.SetCodeFontSize(int(math.Round(v)))
					a.savePreferences()
				},
			})
		})

		kit.SettingsRow(m.SettingsCodeLineHeightTitle(), m.SettingsCodeLineHeightDetail(), func() {
			lhPresetSig := watchDerivedSignal(func() int {
				curLH := a.app.Prefs.CodeLineHeightValue()
				for i, v := range codeLineHeightPresetVals {
					if math.Abs(float64(curLH-v)) < 0.005 {
						return i
					}
				}
				return -1
			})
			lhNumSig := watchDerivedSignal(func() float64 { return float64(a.app.Prefs.CodeLineHeightValue()) })
			labels := []string{
				m.SettingsCodeLineHeightCompact(),
				m.SettingsCodeLineHeightStandard(),
				m.SettingsCodeLineHeightRelaxed(),
				m.SettingsCodeLineHeightWidest(),
			}
			ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
				anim.PlumeSegmented("set-code-lh-preset", lhPresetSig, labels, false, func(idx int) {
					if idx >= 0 && idx < len(codeLineHeightPresetVals) {
						a.app.Prefs.SetCodeLineHeight(codeLineHeightPresetVals[idx])
						a.savePreferences()
					}
				})
				form.NumberField(form.NumberFieldSpec{
					Key:   "set-code-lh-num",
					Label: m.SettingsCodeLineHeightTitle(),
					Value: lhNumSig,
					Min:   1.0,
					Max:   3.0,
					Step:  0.05,
					Width: 74,
					OnChange: func(v float64) {
						a.app.Prefs.SetCodeLineHeight(float32(v))
						a.savePreferences()
					},
				})
			})
		})

		kit.SettingsRow(m.SettingsCodeLetterSpacingTitle(), m.SettingsCodeLetterSpacingDetail(), func() {
			lsSig := watchDerivedSignal(func() float64 { return float64(a.app.Prefs.CodeLetterSpacingValue()) })
			form.NumberField(form.NumberFieldSpec{
				Key:   "set-code-letter-spacing",
				Label: m.SettingsCodeLetterSpacingTitle(),
				Value: lsSig,
				Min:   -0.05,
				Max:   0.20,
				Step:  0.01,
				Unit:  "em",
				Width: 96,
				OnChange: func(v float64) {
					a.app.Prefs.SetCodeLetterSpacing(float32(math.Round(v*100) / 100))
					a.savePreferences()
				},
			})
		})
	})
}

func (a *view) buildReadingEntryRow(m locales.Messages) {
	kit.SettingsRowIcon(icons.BookOpen, m.SettingsAppearanceReadingEntryTitle(), m.SettingsAppearanceReadingEntryDetail(), func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				_ = a.app.Appearance.SkinRev()
				snap := a.app.Prefs.MarkdownStyleSnapshot()
				_, meta := prefs.ResolveMarkdownStyleSnapshot(snap, a.app.Appearance.View)
				if meta.EffectiveSource == prefs.MarkdownCustom {
					return m.SettingsReadingPresetCustom()
				}
				if meta.SkinName != "" && (meta.EffectiveSource == prefs.MarkdownPlugin || meta.EffectiveSource == prefs.MarkdownSkin) {
					return meta.SkinName
				}
				switch meta.Preset {
				case markdownstyle.PresetCodex:
					return m.SettingsReadingPresetCodex()
				case markdownstyle.PresetMinimal:
					return m.SettingsReadingPresetMinimal()
				case markdownstyle.PresetCompact:
					return m.SettingsReadingPresetCompact()
				default:
					return m.SettingsReadingPresetAiry()
				}
			}).Style(
				s.FontSize(12), s.SingleLine(true),
				s.TextColor(s.Palette.TextMuted),
			)
			kit.SettingsButton("appearance-open-reading", m.SettingsAppearanceReadingEntryAction(), func() {
				a.app.OpenSettings(state.SecReading)
			})
		})
	})
}
