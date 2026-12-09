// settings_appearance_code.go 渲染外观页的「代码外观」分组：浅/深代码高亮选择、行内代码三模式配色、双主题实时预览、代码字号/行高与独立重置。
package appearance

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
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

func (a *view) buildCodeAppearanceSection(m locales.Messages) {
	reduced := a.ReduceMotion()

	table.SectionBlockWithAction(m.SettingsCodeAppearanceGroup(), func() {
		action.Button(action.ButtonSpec{
			Key:      "reset-code-appearance",
			Label:    m.SettingsCodeResetButton(),
			Icon:     icons.RotateCcw,
			Tone:     action.ToneGhost,
			Size:     action.SizeSM,
			IconSize: 12,
			OnClick: func() {
				a.resetCodeAppearanceDefaults()
				a.saveAndNotify()
				a.PushToast(ui.Toast{Title: m.SettingsCodeResetToast(), Type: "success"})
			},
		})
	}, func() {
		kit.SettingsRow(m.SettingsCodeLightThemeTitle(), m.SettingsCodeLightThemeDetail(), func() {
			sel := form.Select(form.SelectSpec{
				Key:   "set-code-light-theme",
				Label: m.SettingsCodeLightThemeTitle(),
				ValueFunc: func() string {
					_ = a.appearanceRevision()
					return codetheme.Label(m, codetheme.FindLight(a.Prefs.CodeLightThemeID()))
				},
				Width: 186,
			})
			sel.Menu(func(menu *ui.Menu) {
				cur := codetheme.FindLight(a.Prefs.CodeLightThemeID())
				for _, spec := range codetheme.LightThemes {
					item := spec
					menu.Item(codetheme.Label(m, item)).Checked(item.ID == cur.ID).OnClick(func() {
						a.Prefs.CodeLightTheme = item.ID
						a.Prefs.CodeTheme = ""
						a.saveAndNotify()
					})
				}
			})
		})

		kit.SettingsRow(m.SettingsCodeDarkThemeTitle(), m.SettingsCodeDarkThemeDetail(), func() {
			sel := form.Select(form.SelectSpec{
				Key:   "set-code-dark-theme",
				Label: m.SettingsCodeDarkThemeTitle(),
				ValueFunc: func() string {
					_ = a.appearanceRevision()
					return codetheme.Label(m, codetheme.FindDark(a.Prefs.CodeDarkThemeID()))
				},
				Width: 186,
			})
			sel.Menu(func(menu *ui.Menu) {
				cur := codetheme.FindDark(a.Prefs.CodeDarkThemeID())
				for _, spec := range codetheme.DarkThemes {
					item := spec
					menu.Item(codetheme.Label(m, item)).Checked(item.ID == cur.ID).OnClick(func() {
						a.Prefs.CodeDarkTheme = item.ID
						a.Prefs.CodeTheme = ""
						a.saveAndNotify()
					})
				}
			})
		})

		kit.SettingsRow(m.SettingsInlineCodeTitle(), m.SettingsInlineCodeDetail(), func() {
			modeSig := watchAppearanceSignal(a, func() int {
				cur := a.Prefs.ResolvedInlineCodeMode()
				for i, v := range inlineCodeModeValues {
					if v == cur {
						return i
					}
				}
				return 0
			})
			labels := []string{m.SettingsInlineCodeApp(), m.SettingsInlineCodeSyntax(), m.SettingsInlineCodeCustom()}
			anim.PlumeSegmented("set-inline-code-mode", modeSig, labels, false, reduced, func(idx int) {
				a.Prefs.InlineCodeMode = inlineCodeModeValues[idx]
				a.saveAndNotify()
			})
		})

		customInlineSig := watchAppearanceSignal(a, func() bool {
			return a.Prefs.ResolvedInlineCodeMode() == codetheme.InlineModeCustom
		})
		ui.Show(customInlineSig, func() {
			ui.DynamicOn(func() bool {
				_ = a.appearanceRevision()
				return a.effectiveDarkMode()
			}, func(darkMode bool) {
				a.buildInlineCodeCustomRows(m, darkMode)
			})
		})

		kit.SettingsRow("行内代码描边", "为行内代码标签显示细描边，增强与正文的边界区分。", func() {
			borderSig := watchAppearanceSignal(a, func() bool { return a.Prefs.InlineCodeBorderEnabled() })
			kit.SettingsSwitch("set-inline-code-border", "行内代码描边", borderSig, reduced, func(on bool) {
				a.Prefs.InlineCodeBorder = state.BoolPtr(on)
				a.saveAndNotify()
			})
		})

		type codePreviewKey struct {
			lightTheme, darkTheme, codeFont, inlineMode string
			inlineLightBg, inlineLightFg                string
			inlineDarkBg, inlineDarkFg                  string
			bodySize, codeSize                          float32
			lineHeight, letterSpacing                   float32
			inlineBorder, darkMode                      bool
		}
		ui.DynamicOn(func() codePreviewKey {
			_ = a.appearanceRevision()
			cs := a.Prefs.CodeStyle()
			return codePreviewKey{
				lightTheme:    a.Prefs.CodeLightThemeID(),
				darkTheme:     a.Prefs.CodeDarkThemeID(),
				codeFont:      a.ResolvedCodeFont(),
				inlineMode:    cs.InlineCode.Mode,
				inlineLightBg: cs.InlineCode.LightBg,
				inlineLightFg: cs.InlineCode.LightFg,
				inlineDarkBg:  cs.InlineCode.DarkBg,
				inlineDarkFg:  cs.InlineCode.DarkFg,
				bodySize:      a.Prefs.FontSizeValue(),
				codeSize:      cs.FontSize,
				lineHeight:    cs.LineHeight,
				letterSpacing: cs.LetterSpacingEm,
				inlineBorder:  cs.InlineCodeBorder,
				darkMode:      a.effectiveDarkMode(),
			}
		}, func(k codePreviewKey) {
			lightSpec := codetheme.FindLight(k.lightTheme)
			darkSpec := codetheme.FindDark(k.darkTheme)
			a.buildCodeAppearancePreviewRow(m, lightSpec, darkSpec)
		})

		a.buildCodeFontRows(m)

		kit.SettingsRow(m.SettingsCodeFontSizeTitle(), m.SettingsCodeFontSizeDetail(), func() {
			codeSizeSig := watchAppearanceSignal(a, func() float64 { return float64(a.Prefs.CodeFontSizeValue()) })
			form.NumberField(form.NumberFieldSpec{
				Key:   "set-codefontsize",
				Label: m.SettingsCodeFontSizeTitle(),
				Value: codeSizeSig,
				Min:   10,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.Prefs.CodeFontSize = int(math.Round(v))
					a.saveAndNotify()
				},
			})
		})

		kit.SettingsRow(m.SettingsCodeLineHeightTitle(), m.SettingsCodeLineHeightDetail(), func() {
			lhPresetSig := watchAppearanceSignal(a, func() int {
				curLH := a.Prefs.CodeLineHeightValue()
				for i, v := range codeLineHeightPresetVals {
					if math.Abs(float64(curLH-v)) < 0.005 {
						return i
					}
				}
				return -1
			})
			lhNumSig := watchAppearanceSignal(a, func() float64 { return float64(a.Prefs.CodeLineHeightValue()) })
			labels := []string{
				m.SettingsCodeLineHeightCompact(),
				m.SettingsCodeLineHeightStandard(),
				m.SettingsCodeLineHeightRelaxed(),
				m.SettingsCodeLineHeightWidest(),
			}
			ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
				anim.PlumeSegmented("set-code-lh-preset", lhPresetSig, labels, false, reduced, func(idx int) {
					if idx >= 0 && idx < len(codeLineHeightPresetVals) {
						a.Prefs.CodeLineHeight = codeLineHeightPresetVals[idx]
						a.saveAndNotify()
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
						a.Prefs.CodeLineHeight = float32(v)
						a.saveAndNotify()
					},
				})
			})
		})

		kit.SettingsRow("代码字距", "调整代码块与编辑器的字符间距（单位 em，范围 -0.05 至 0.20）。", func() {
			lsSig := watchAppearanceSignal(a, func() float64 { return float64(a.Prefs.CodeLetterSpacingValue()) })
			form.NumberField(form.NumberFieldSpec{
				Key:   "set-code-letter-spacing",
				Label: "代码字距",
				Value: lsSig,
				Min:   -0.05,
				Max:   0.20,
				Step:  0.01,
				Unit:  "em",
				Width: 96,
				OnChange: func(v float64) {
					a.Prefs.CodeLetterSpacing = float32(math.Round(v*100) / 100)
					a.saveAndNotify()
				},
			})
		})
	})
}

func (a *view) buildInlineCodeCustomRows(m locales.Messages, darkMode bool) {
	bgTitle, fgTitle := m.SettingsInlineCodeLightBg(), m.SettingsInlineCodeLightFg()
	if darkMode {
		bgTitle, fgTitle = m.SettingsInlineCodeDarkBg(), m.SettingsInlineCodeDarkFg()
	}
	readBg := func() string {
		if darkMode {
			return a.Prefs.ResolvedInlineCodeDarkBg()
		}
		return a.Prefs.ResolvedInlineCodeLightBg()
	}
	readFg := func() string {
		if darkMode {
			return a.Prefs.ResolvedInlineCodeDarkFg()
		}
		return a.Prefs.ResolvedInlineCodeLightFg()
	}
	isAutoFg := func() bool {
		savedFg := a.Prefs.InlineCodeLightFg
		if darkMode {
			savedFg = a.Prefs.InlineCodeDarkFg
		}
		return savedFg == "" || strings.EqualFold(readFg(), codetheme.ReadableInk(readBg()))
	}

	kit.SettingsRow(bgTitle, "", func() {
		a.buildColorFieldWithPicker("set-inline-bg", bgTitle, readBg, false, func(hex string) {
			nextFg := readFg()
			if isAutoFg() {
				nextFg = codetheme.ReadableInk(hex)
			}
			if darkMode {
				a.Prefs.InlineCodeDarkBg = hex
				a.Prefs.InlineCodeDarkFg = nextFg
			} else {
				a.Prefs.InlineCodeLightBg = hex
				a.Prefs.InlineCodeLightFg = nextFg
			}
			a.saveAndNotify()
		})
	})

	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	autoFgMemo := ui.NewMemo(func() bool {
		_ = a.appearanceRevision()
		return isAutoFg()
	})

	ui.Row().Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(14, theme.Space16),
		s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
			ui.Text(fgTitle).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
			ui.Show(autoFgMemo, func() {
				ui.Text(m.SettingsInlineCodeFollowsBg()).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint)).Selectable()
			})
		})
		ui.Box().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(func() {
			a.buildColorFieldWithPicker("set-inline-fg", fgTitle, readFg, false, func(hex string) {
				if darkMode {
					a.Prefs.InlineCodeDarkFg = hex
				} else {
					a.Prefs.InlineCodeLightFg = hex
				}
				a.saveAndNotify()
			})
		})
	})
}
