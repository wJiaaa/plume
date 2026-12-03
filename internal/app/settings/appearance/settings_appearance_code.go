// settings_appearance_code.go 渲染外观页的「代码外观」分组：浅/深代码高亮选择、行内代码三模式配色、双主题实时预览、代码字号/行高与独立重置。
package appearance

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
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
	if skin := a.Bus.ActiveSkinOverride(); skin != nil {
		return skin.Dark
	}
	return a.Bus.ResolvedDarkTarget(c)
}

func (a *view) resetCodeAppearanceDefaults() {
	a.Prefs.CodeTheme = ""
	a.Prefs.CodeLightTheme = ""
	a.Prefs.CodeDarkTheme = ""
	a.Prefs.CodeFont = ""
	a.Prefs.CodeFontSize = 0
	a.Prefs.CodeLineHeight = 0
	a.Prefs.InlineCodeMode = ""
	a.Prefs.InlineCodeLightBg = ""
	a.Prefs.InlineCodeLightFg = ""
	a.Prefs.InlineCodeDarkBg = ""
	a.Prefs.InlineCodeDarkFg = ""
	a.AppearanceFonts.CodeCustomOpen = false
	a.AppearanceFonts.CodeFontEditing = false
	a.AppearanceFonts.CodeFontDraft = ""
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
				a.Bus.NotifyPopoutWindows()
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
						a.Bus.NotifyPopoutWindows()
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
						a.Bus.NotifyPopoutWindows()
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
				a.Bus.NotifyPopoutWindows()
			}
		})

		if a.Prefs.ResolvedInlineCodeMode() == codetheme.InlineModeCustom {
			a.buildInlineCodeCustomRows(c, p, m, darkMode)
		}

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
					a.Bus.NotifyPopoutWindows()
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
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				if anim.PlumeSegmented(c, "set-code-lh-preset", &selected, labels, false, reduced, p) && selected >= 0 {
					a.Prefs.CodeLineHeight = codeLineHeightPresetVals[selected]
					a.SavePreferences()
					a.Bus.NotifyPopoutWindows()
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
						a.Bus.NotifyPopoutWindows()
					},
				})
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
			a.Bus.NotifyPopoutWindows()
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
			a.Bus.NotifyPopoutWindows()
		})
	})
}

func (a *view) buildCodeAppearancePreviewRow(c *ui.Context, p theme.Palette, m locales.Messages, lightSpec, darkSpec codetheme.Spec) {
	codeSize := a.Prefs.CodeFontSizeValue()
	lineHeight := a.Prefs.CodeLineHeightValue()
	codeFont := a.ResolvedCodeFont()
	fallbackCodeBg := p.CodeBg
	if fallbackCodeBg.A == 0 {
		fallbackCodeBg = p.Shell.Mix(ui.RGB(0, 0, 0), kit.LerpFloat32(0.04, 0.18, p.DarkMix))
	}
	inlineBg, inlineFg := codetheme.ResolveInlineColors(p, fallbackCodeBg, lightSpec, darkSpec, a.Prefs.InlineCodeSpec())

	ui.Column(c.Key("code-appearance-preview")).FillWidth().Padding(14, 16).Gap(10).Children(func() {
		// 行内代码实时例句预览。
		ui.Box(c).FillWidth().Padding(10, 12).Radius(p.RBtn).Background(p.Shell).Border(1, p.LineSoft).Children(func() {
			parts := strings.Split(m.SettingsCodePreviewInline(), "`")
			spans := make([]ui.Span, 0, len(parts))
			bodySize := a.Prefs.FontSizeValue()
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
						Color: p.Ink,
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

func buildCodePreviewCard(c *ui.Context, key, modeLabel, themeName, commentLine string, spec codetheme.Spec, codeFont string, codeSize, lineHeight float32, p theme.Palette) {
	edTheme := codetheme.SingleModeTheme(spec)
	bg := edTheme.Background
	fg := edTheme.Text
	border := fg.Alpha(0.12)
	lang := editor.LanguageFor("sample.ts")

	ui.Column(c.Key(key)).Grow(1).MinWidth(0).Radius(p.RBtn).Background(bg).Border(1, border).Clip().Children(func() {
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
