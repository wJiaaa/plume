// settings_appearance_code.go 渲染外观页的「代码外观」分组：浅/深代码高亮选择、行内代码三模式配色、双主题实时预览、代码字号/行高与独立重置。
package appearance

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	inlineCodeModeValues     = []string{codetheme.InlineModeApp, codetheme.InlineModeSyntax, codetheme.InlineModeCustom}
	codeLineHeightPresetVals = []float32{1.4, 1.6, 1.8, 2.0}
	codePreviewSampleLines   = []string{
		"// 把名字招呼一下",
		"function greet(name: string): string {",
		"  const times = 2;",
		"  return `Hello, ${name}!`.repeat(times);",
		"}",
	}
)

func (a *view) effectiveDarkMode(c *ui.Context) bool {
	if skin := a.host.ActiveSkinOverride(); skin != nil {
		return skin.Dark
	}
	return a.host.ResolvedDarkTarget(c)
}

func (a *view) resetCodeAppearanceDefaults() {
	a.Prefs.CodeTheme = ""
	a.Prefs.CodeLightTheme = ""
	a.Prefs.CodeDarkTheme = ""
	a.Prefs.CodeFont = ""
	a.Prefs.CodeFontSize = 0
	a.Prefs.CodeLineHeight = 0
	a.Prefs.CodeLetterSpacing = 0
	a.Prefs.InlineCodeBorder = nil
	a.Prefs.InlineCodeMode = ""
	a.Prefs.InlineCodeLightBg = ""
	a.Prefs.InlineCodeLightFg = ""
	a.Prefs.InlineCodeDarkBg = ""
	a.Prefs.InlineCodeDarkFg = ""
	a.Settings.AppearanceFonts.CodeCustomOpen = false
	a.Settings.AppearanceFonts.CodeFontEditing = false
	a.Settings.AppearanceFonts.CodeFontDraft = ""
}

func (a *view) buildCodeAppearanceSection(c *ui.Context, p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion(c)
	darkMode := a.effectiveDarkMode(c)
	lightSpec := codetheme.FindLight(a.Prefs.CodeLightThemeID())
	darkSpec := codetheme.FindDark(a.Prefs.CodeDarkThemeID())

	table.SectionBlockWithAction(c, p, m.SettingsCodeAppearanceGroup(), func() {
		action.Button(c, p, action.ButtonSpec{
			Key:      "reset-code-appearance",
			Label:    m.SettingsCodeResetButton(),
			Icon:     icons.RotateCcw,
			Tone:     action.ToneGhost,
			Size:     action.SizeSM,
			IconSize: 12,
			OnClick: func() {
				a.resetCodeAppearanceDefaults()
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
				a.PushToast(ui.Toast{Title: m.SettingsCodeResetToast(), Type: "success"})
			},
		})
	}, func() {
		kit.SettingsRow(c, m.SettingsCodeLightThemeTitle(), m.SettingsCodeLightThemeDetail(), p, func() {
			sel := form.Select(c, p, form.SelectSpec{
				Key:   "set-code-light-theme",
				Label: m.SettingsCodeLightThemeTitle(),
				Value: codetheme.Label(m, lightSpec),
				Width: 186,
			})
			sel.Menu(func(menu *ui.Menu) {
				for _, spec := range codetheme.LightThemes {
					item := spec
					if menu.Item(codetheme.Label(m, item)).Checked(item.ID == lightSpec.ID).Chosen() {
						a.Prefs.CodeLightTheme = item.ID
						a.Prefs.CodeTheme = ""
						a.SavePreferences()
						a.host.NotifyPopoutWindows()
					}
				}
			})
		})

		kit.SettingsRow(c, m.SettingsCodeDarkThemeTitle(), m.SettingsCodeDarkThemeDetail(), p, func() {
			sel := form.Select(c, p, form.SelectSpec{
				Key:   "set-code-dark-theme",
				Label: m.SettingsCodeDarkThemeTitle(),
				Value: codetheme.Label(m, darkSpec),
				Width: 186,
			})
			sel.Menu(func(menu *ui.Menu) {
				for _, spec := range codetheme.DarkThemes {
					item := spec
					if menu.Item(codetheme.Label(m, item)).Checked(item.ID == darkSpec.ID).Chosen() {
						a.Prefs.CodeDarkTheme = item.ID
						a.Prefs.CodeTheme = ""
						a.SavePreferences()
						a.host.NotifyPopoutWindows()
					}
				}
			})
		})

		kit.SettingsRow(c, m.SettingsInlineCodeTitle(), m.SettingsInlineCodeDetail(), p, func() {
			selected := 0
			cur := a.Prefs.ResolvedInlineCodeMode()
			for i, v := range inlineCodeModeValues {
				if v == cur {
					selected = i
				}
			}
			labels := []string{m.SettingsInlineCodeApp(), m.SettingsInlineCodeSyntax(), m.SettingsInlineCodeCustom()}
			if anim.PlumeSegmented(c, "set-inline-code-mode", &selected, labels, false, reduced, p) {
				a.Prefs.InlineCodeMode = inlineCodeModeValues[selected]
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			}
		})

		if a.Prefs.ResolvedInlineCodeMode() == codetheme.InlineModeCustom {
			a.buildInlineCodeCustomRows(c, p, m, darkMode)
		}

		kit.SettingsRow(c, "行内代码描边", "为行内代码标签显示细描边，增强与正文的边界区分。", p, func() {
			kit.SettingsSwitch(c, "set-inline-code-border", "行内代码描边", a.Prefs.InlineCodeBorderEnabled(), reduced, p, func(on bool) {
				a.Prefs.InlineCodeBorder = state.BoolPtr(on)
				a.SavePreferences()
				a.host.NotifyPopoutWindows()
			})
		})

		a.buildCodeAppearancePreviewRow(c, p, m, lightSpec, darkSpec)

		a.buildCodeFontRows(c, p, m)

		kit.SettingsRow(c, m.SettingsCodeFontSizeTitle(), m.SettingsCodeFontSizeDetail(), p, func() {
			form.NumberField(c, p, form.NumberFieldSpec{
				Key:   "set-codefontsize",
				Label: m.SettingsCodeFontSizeTitle(),
				Value: float64(a.Prefs.CodeFontSizeValue()),
				Min:   10,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.Prefs.CodeFontSize = int(math.Round(v))
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				},
			})
		})

		kit.SettingsRow(c, m.SettingsCodeLineHeightTitle(), m.SettingsCodeLineHeightDetail(), p, func() {
			curLH := a.Prefs.CodeLineHeightValue()
			selected := -1
			for i, v := range codeLineHeightPresetVals {
				if math.Abs(float64(curLH-v)) < 0.005 {
					selected = i
					break
				}
			}
			labels := []string{
				m.SettingsCodeLineHeightCompact(),
				m.SettingsCodeLineHeightStandard(),
				m.SettingsCodeLineHeightRelaxed(),
				m.SettingsCodeLineHeightWidest(),
			}
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
				if anim.PlumeSegmented(c, "set-code-lh-preset", &selected, labels, false, reduced, p) && selected >= 0 {
					a.Prefs.CodeLineHeight = codeLineHeightPresetVals[selected]
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				}
				form.NumberField(c, p, form.NumberFieldSpec{
					Key:   "set-code-lh-num",
					Label: m.SettingsCodeLineHeightTitle(),
					Value: float64(curLH),
					Min:   1.0,
					Max:   3.0,
					Step:  0.05,
					Width: 74,
					OnChange: func(v float64) {
						a.Prefs.CodeLineHeight = float32(v)
						a.SavePreferences()
						a.host.NotifyPopoutWindows()
					},
				})
			})
		})

		kit.SettingsRow(c, "代码字距", "调整代码块与编辑器的字符间距（单位 em，范围 -0.05 至 0.20）。", p, func() {
			form.NumberField(c, p, form.NumberFieldSpec{
				Key:   "set-code-letter-spacing",
				Label: "代码字距",
				Value: float64(a.Prefs.CodeLetterSpacingValue()),
				Min:   -0.05,
				Max:   0.20,
				Step:  0.01,
				Unit:  "em",
				Width: 96,
				OnChange: func(v float64) {
					a.Prefs.CodeLetterSpacing = float32(math.Round(v*100) / 100)
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				},
			})
		})
	})
}

func (a *view) buildInlineCodeCustomRows(c *ui.Context, p theme.Palette, m locales.Messages, darkMode bool) {
	bgTitle, fgTitle := m.SettingsInlineCodeLightBg(), m.SettingsInlineCodeLightFg()
	bgVal, fgVal, savedFg := a.Prefs.ResolvedInlineCodeLightBg(), a.Prefs.ResolvedInlineCodeLightFg(), a.Prefs.InlineCodeLightFg
	if darkMode {
		bgTitle, fgTitle = m.SettingsInlineCodeDarkBg(), m.SettingsInlineCodeDarkFg()
		bgVal, fgVal, savedFg = a.Prefs.ResolvedInlineCodeDarkBg(), a.Prefs.ResolvedInlineCodeDarkFg(), a.Prefs.InlineCodeDarkFg
	}
	autoFg := savedFg == "" || strings.EqualFold(fgVal, codetheme.ReadableInk(bgVal))
	fgDetail := ""
	if autoFg {
		fgDetail = m.SettingsInlineCodeFollowsBg()
	}

	kit.SettingsRow(c, bgTitle, "", p, func() {
		a.buildColorFieldWithPicker(c, p, "set-inline-bg", bgTitle, bgVal, false, func(hex string) {
			nextFg := fgVal
			if autoFg {
				nextFg = codetheme.ReadableInk(hex)
			}
			if darkMode {
				a.Prefs.InlineCodeDarkBg = hex
				a.Prefs.InlineCodeDarkFg = nextFg
			} else {
				a.Prefs.InlineCodeLightBg = hex
				a.Prefs.InlineCodeLightFg = nextFg
			}
			a.SavePreferences()
			a.host.NotifyPopoutWindows()
		})
	})

	kit.SettingsRow(c, fgTitle, fgDetail, p, func() {
		a.buildColorFieldWithPicker(c, p, "set-inline-fg", fgTitle, fgVal, false, func(hex string) {
			if darkMode {
				a.Prefs.InlineCodeDarkFg = hex
			} else {
				a.Prefs.InlineCodeLightFg = hex
			}
			a.SavePreferences()
			a.host.NotifyPopoutWindows()
		})
	})
}
