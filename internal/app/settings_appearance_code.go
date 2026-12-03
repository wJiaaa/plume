// settings_appearance_code.go 渲染外观页的「代码外观」分组：浅/深代码高亮选择、行内代码三模式配色、双主题实时预览、代码字号/行高与独立重置。
package app

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/codetheme"
	"plume/internal/ui/data"
	"plume/internal/ui/form"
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

func (a *app) effectiveDarkMode(c *ui.Context) bool {
	if skin := a.activeSkinOverride(); skin != nil {
		return skin.Dark
	}
	return a.resolvedDarkTarget(c)
}

func (a *app) resetCodeAppearanceDefaults() {
	a.prefs.CodeTheme = ""
	a.prefs.CodeLightTheme = ""
	a.prefs.CodeDarkTheme = ""
	a.prefs.CodeFont = ""
	a.prefs.CodeFontSize = 0
	a.prefs.CodeLineHeight = 0
	a.prefs.InlineCodeMode = ""
	a.prefs.InlineCodeLightBg = ""
	a.prefs.InlineCodeLightFg = ""
	a.prefs.InlineCodeDarkBg = ""
	a.prefs.InlineCodeDarkFg = ""
	a.appearanceFonts.codeCustomOpen = false
	a.appearanceFonts.codeFontEditing = false
	a.appearanceFonts.codeFontDraft = ""
}

func (a *app) buildCodeAppearanceSection(c *ui.Context, p palette, m locales.Messages) {
	reduced := a.reduceMotion(c)
	darkMode := a.effectiveDarkMode(c)
	lightSpec := codetheme.FindLight(a.prefs.codeLightThemeID())
	darkSpec := codetheme.FindDark(a.prefs.codeDarkThemeID())

	data.SectionBlockWithAction(c, p.core, m.SettingsCodeAppearanceGroup(), func() {
		action.Button(c, p.core, action.ButtonSpec{
			Key:      "reset-code-appearance",
			Label:    m.SettingsCodeResetButton(),
			Icon:     iconRotateCcw,
			Tone:     action.ToneGhost,
			Size:     action.SizeSM,
			IconSize: 12,
			OnClick: func() {
				a.resetCodeAppearanceDefaults()
				a.savePreferences()
				a.notifyPopoutWindows()
				a.pushToast(ui.Toast{Title: m.SettingsCodeResetToast(), Type: "success"})
			},
		})
	}, func() {
		a.settingsRow(c, m.SettingsCodeLightThemeTitle(), m.SettingsCodeLightThemeDetail(), p, func() {
			sel := form.Select(c, p.core, form.SelectSpec{
				Key:   "set-code-light-theme",
				Label: m.SettingsCodeLightThemeTitle(),
				Value: codetheme.Label(m, lightSpec),
				Width: 186,
			})
			sel.Menu(func(menu *ui.Menu) {
				for _, spec := range codetheme.LightThemes {
					item := spec
					if menu.Item(codetheme.Label(m, item)).Checked(item.ID == lightSpec.ID).Chosen() {
						a.prefs.CodeLightTheme = item.ID
						a.prefs.CodeTheme = ""
						a.savePreferences()
						a.notifyPopoutWindows()
					}
				}
			})
		})

		a.settingsRow(c, m.SettingsCodeDarkThemeTitle(), m.SettingsCodeDarkThemeDetail(), p, func() {
			sel := form.Select(c, p.core, form.SelectSpec{
				Key:   "set-code-dark-theme",
				Label: m.SettingsCodeDarkThemeTitle(),
				Value: codetheme.Label(m, darkSpec),
				Width: 186,
			})
			sel.Menu(func(menu *ui.Menu) {
				for _, spec := range codetheme.DarkThemes {
					item := spec
					if menu.Item(codetheme.Label(m, item)).Checked(item.ID == darkSpec.ID).Chosen() {
						a.prefs.CodeDarkTheme = item.ID
						a.prefs.CodeTheme = ""
						a.savePreferences()
						a.notifyPopoutWindows()
					}
				}
			})
		})

		a.settingsRow(c, m.SettingsInlineCodeTitle(), m.SettingsInlineCodeDetail(), p, func() {
			selected := 0
			cur := a.prefs.inlineCodeMode()
			for i, v := range inlineCodeModeValues {
				if v == cur {
					selected = i
				}
			}
			labels := []string{m.SettingsInlineCodeApp(), m.SettingsInlineCodeSyntax(), m.SettingsInlineCodeCustom()}
			if plumeSegmented(c, "set-inline-code-mode", &selected, labels, false, reduced, p) {
				a.prefs.InlineCodeMode = inlineCodeModeValues[selected]
				a.savePreferences()
				a.notifyPopoutWindows()
			}
		})

		if a.prefs.inlineCodeMode() == codetheme.InlineModeCustom {
			a.buildInlineCodeCustomRows(c, p, m, darkMode)
		}

		a.buildCodeAppearancePreviewRow(c, p, m, lightSpec, darkSpec)

		a.buildCodeFontRows(c, p, m)

		a.settingsRow(c, m.SettingsCodeFontSizeTitle(), m.SettingsCodeFontSizeDetail(), p, func() {
			form.NumberField(c, p.core, form.NumberFieldSpec{
				Key:   "set-codefontsize",
				Label: m.SettingsCodeFontSizeTitle(),
				Value: float64(a.prefs.codeFontSizeValue()),
				Min:   10,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					a.prefs.CodeFontSize = int(math.Round(v))
					a.savePreferences()
					a.notifyPopoutWindows()
				},
			})
		})

		a.settingsRow(c, m.SettingsCodeLineHeightTitle(), m.SettingsCodeLineHeightDetail(), p, func() {
			curLH := a.prefs.codeLineHeightValue()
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
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				if plumeSegmented(c, "set-code-lh-preset", &selected, labels, false, reduced, p) && selected >= 0 {
					a.prefs.CodeLineHeight = codeLineHeightPresetVals[selected]
					a.savePreferences()
					a.notifyPopoutWindows()
				}
				form.NumberField(c, p.core, form.NumberFieldSpec{
					Key:   "set-code-lh-num",
					Label: m.SettingsCodeLineHeightTitle(),
					Value: float64(curLH),
					Min:   1.0,
					Max:   3.0,
					Step:  0.05,
					Width: 74,
					OnChange: func(v float64) {
						a.prefs.CodeLineHeight = float32(v)
						a.savePreferences()
						a.notifyPopoutWindows()
					},
				})
			})
		})
	})
}

func (a *app) buildInlineCodeCustomRows(c *ui.Context, p palette, m locales.Messages, darkMode bool) {
	bgTitle, fgTitle := m.SettingsInlineCodeLightBg(), m.SettingsInlineCodeLightFg()
	bgVal, fgVal, savedFg := a.prefs.inlineCodeLightBg(), a.prefs.inlineCodeLightFg(), a.prefs.InlineCodeLightFg
	if darkMode {
		bgTitle, fgTitle = m.SettingsInlineCodeDarkBg(), m.SettingsInlineCodeDarkFg()
		bgVal, fgVal, savedFg = a.prefs.inlineCodeDarkBg(), a.prefs.inlineCodeDarkFg(), a.prefs.InlineCodeDarkFg
	}
	autoFg := savedFg == "" || strings.EqualFold(fgVal, codetheme.ReadableInk(bgVal))
	fgDetail := ""
	if autoFg {
		fgDetail = m.SettingsInlineCodeFollowsBg()
	}

	a.settingsRow(c, bgTitle, "", p, func() {
		a.buildColorFieldWithPicker(c, p, "set-inline-bg", bgTitle, bgVal, false, func(hex string) {
			nextFg := fgVal
			if autoFg {
				nextFg = codetheme.ReadableInk(hex)
			}
			if darkMode {
				a.prefs.InlineCodeDarkBg = hex
				a.prefs.InlineCodeDarkFg = nextFg
			} else {
				a.prefs.InlineCodeLightBg = hex
				a.prefs.InlineCodeLightFg = nextFg
			}
			a.savePreferences()
			a.notifyPopoutWindows()
		})
	})

	a.settingsRow(c, fgTitle, fgDetail, p, func() {
		a.buildColorFieldWithPicker(c, p, "set-inline-fg", fgTitle, fgVal, false, func(hex string) {
			if darkMode {
				a.prefs.InlineCodeDarkFg = hex
			} else {
				a.prefs.InlineCodeLightFg = hex
			}
			a.savePreferences()
			a.notifyPopoutWindows()
		})
	})
}

func (a *app) buildCodeAppearancePreviewRow(c *ui.Context, p palette, m locales.Messages, lightSpec, darkSpec codetheme.Spec) {
	codeSize := a.prefs.codeFontSizeValue()
	lineHeight := a.prefs.codeLineHeightValue()
	codeFont := a.resolvedCodeFont()
	fallbackCodeBg := p.codeBg
	if fallbackCodeBg.A == 0 {
		fallbackCodeBg = p.shell.Mix(ui.RGB(0, 0, 0), lerpFloat32(0.04, 0.18, p.darkMix))
	}
	inlineBg, inlineFg := codetheme.ResolveInlineColors(p.core, fallbackCodeBg, lightSpec, darkSpec, a.prefs.inlineCodeSpec())

	ui.Column(c.Key("code-appearance-preview")).FillWidth().Padding(14, 16).Gap(10).Children(func() {
		// 行内代码实时例句预览。
		ui.Box(c).FillWidth().Padding(10, 12).Radius(p.rBtn).Background(p.shell).Border(1, p.lineSoft).Children(func() {
			parts := strings.Split(m.SettingsCodePreviewInline(), "`")
			spans := make([]ui.Span, 0, len(parts))
			bodySize := a.prefs.fontSizeValue()
			inlineSize := max(float32(10), codeSize*0.92)
			for i, part := range parts {
				if part == "" {
					continue
				}
				if i%2 == 1 {
					spans = append(spans, ui.Span{
						Text:            part,
						Font:            codeFont,
						Size:            inlineSize,
						Color:           inlineFg,
						Background:      inlineBg,
						Radius:          max(3, inlineSize/4),
						NoLetterSpacing: true,
					})
				} else {
					spans = append(spans, ui.Span{
						Text:  part,
						Size:  bodySize,
						Color: p.ink,
					})
				}
			}
			ui.RichText(c, spans...).LineHeight(1.6)
		})

		// 浅色与深色双卡代码语法 + 增删底色预览。
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Stretch).Children(func() {
			buildCodePreviewCard(c, "preview-light", m.SettingsCodePreviewLight(), codetheme.Label(m, lightSpec), m.SettingsCodePreviewComment(), lightSpec, codeFont, codeSize, lineHeight, p)
			buildCodePreviewCard(c, "preview-dark", m.SettingsCodePreviewDark(), codetheme.Label(m, darkSpec), m.SettingsCodePreviewComment(), darkSpec, codeFont, codeSize, lineHeight, p)
		})
	})
}

func buildCodePreviewCard(c *ui.Context, key, modeLabel, themeName, commentLine string, spec codetheme.Spec, codeFont string, codeSize, lineHeight float32, p palette) {
	edTheme := codetheme.SingleModeTheme(spec)
	bg := edTheme.Background
	fg := edTheme.Text
	border := fg.Alpha(0.12)
	lang := editor.LanguageFor("sample.ts")

	ui.Column(c.Key(key)).Grow(1).MinWidth(0).Radius(p.rBtn).Background(bg).Border(1, border).Clip().Children(func() {
		ui.Row(c).FillWidth().Padding(6, 10).BorderWidth(0, 0, 1, 0).BorderColor(border).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, modeLabel).FontSize(11).FontWeight(500).TextColor(fg.Alpha(0.65)).Shrink(0)
			ui.Spacer(c)
			ui.Text(c, themeName).FontSize(11).TextColor(fg.Alpha(0.65)).SingleLine()
		})
		ui.Column(c).FillWidth().Padding(8, 0).Gap(0).Children(func() {
			var state uint64
			for idx, line := range codePreviewSampleLines {
				if idx == 0 && commentLine != "" {
					line = commentLine
				}
				lineRow := ui.Box(c).FillWidth().Padding(0, 10)
				switch idx {
				case 1:
					lineRow.Background(spec.RemovedBg)
				case 2:
					lineRow.Background(spec.AddedBg)
				}
				spans := tokenizePreviewLine(lang, line, &state, edTheme, codeFont, codeSize)
				lineRow.Children(func() {
					ui.RichText(c, spans...).LineHeight(lineHeight).NoWrap()
				})
			}
		})
	})
}

func tokenizePreviewLine(lang *editor.Language, line string, state *uint64, edTheme *editor.Theme, codeFont string, fontSize float32) []ui.Span {
	if line == "" {
		return []ui.Span{{Text: " ", Font: codeFont, Size: fontSize, Color: edTheme.Text}}
	}
	if lang == nil || lang.Tokenizer == nil {
		return []ui.Span{{Text: line, Font: codeFont, Size: fontSize, Color: edTheme.Text}}
	}
	toks, next := lang.Tokenizer.Tokenize(line, *state, nil)
	*state = next
	if len(toks) == 0 {
		return []ui.Span{{Text: line, Font: codeFont, Size: fontSize, Color: edTheme.Text}}
	}
	spans := make([]ui.Span, 0, len(toks)+1)
	pos := 0
	for _, tok := range toks {
		end := tok.End
		if end > len(line) {
			end = len(line)
		}
		if end <= pos {
			continue
		}
		col := edTheme.Tokens[tok.Kind].Color
		if col.A == 0 {
			col = edTheme.Text
		}
		spans = append(spans, ui.Span{Text: line[pos:end], Font: codeFont, Size: fontSize, Color: col})
		pos = end
	}
	if pos < len(line) {
		spans = append(spans, ui.Span{Text: line[pos:], Font: codeFont, Size: fontSize, Color: edTheme.Text})
	}
	return spans
}
