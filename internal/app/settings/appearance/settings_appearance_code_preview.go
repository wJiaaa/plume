// settings_appearance_code_preview.go 渲染外观页代码外观分组的实时行内代码与浅/深代码块预览卡片。
package appearance

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildCodeAppearancePreviewRow(c *ui.Context, p theme.Palette, m locales.Messages, lightSpec, darkSpec codetheme.Spec) {
	style := a.Prefs.CodeStyle()
	codeSize := style.FontSize
	lineHeight := style.LineHeight
	letterSpacingPx := codeSize * style.LetterSpacingEm
	codeFont := a.ResolvedCodeFont()
	fallbackCodeBg := p.CodeBg
	if fallbackCodeBg.A == 0 {
		fallbackCodeBg = p.Shell.Mix(ui.RGB(0, 0, 0), kit.LerpFloat32(0.04, 0.18, p.DarkMix))
	}
	inlineBg, inlineFg := codetheme.ResolveInlineColors(p, fallbackCodeBg, lightSpec, darkSpec, style.InlineCode)
	inlineBorderCol := ui.Color{}
	if style.InlineCodeBorder {
		inlineBorderCol = inlineFg.Alpha(0.22)
	}

	ui.Column(c.Key("code-appearance-preview")).FillWidth().Padding(14, 16).Gap(10).Children(func() {
		// 行内代码实时例句预览（支持实时预览描边与代码字距）。
		previewBox := ui.Box(c).FillWidth().Padding(10, 12).Radius(p.RBtn).Background(p.Shell).Border(1, p.LineSoft)
		previewBox.Children(func() {
			parts := strings.Split(m.SettingsCodePreviewInline(), "`")
			bodySize := a.Prefs.FontSizeValue()
			inlineSize := max(float32(10), codeSize*0.92)
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
				for i, part := range parts {
					if part == "" {
						continue
					}
					if i%2 == 1 {
						pill := ui.Box(c).Padding(1, 5).Radius(max(3, inlineSize/4)).Background(inlineBg)
						if inlineBorderCol.A > 0 {
							pill.Border(1, inlineBorderCol)
						}
						pill.Children(func() {
							t := ui.Text(c, part).Font(codeFont).FontSize(inlineSize).TextColor(inlineFg)
							if style.LetterSpacingEm != 0 {
								t.LetterSpacing(inlineSize * style.LetterSpacingEm)
							}
						})
					} else {
						ui.Text(c, part).FontSize(bodySize).TextColor(p.Ink)
					}
				}
			})
		})

		// 浅色与深色双卡代码语法 + 增删底色预览；窄宽容器下自动上下堆叠。
		ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Stretch).Children(func() {
			buildCodePreviewCard(c, "preview-light", m.SettingsCodePreviewLight(), codetheme.Label(m, lightSpec), m.SettingsCodePreviewComment(), lightSpec, codeFont, codeSize, lineHeight, letterSpacingPx, p)
			buildCodePreviewCard(c, "preview-dark", m.SettingsCodePreviewDark(), codetheme.Label(m, darkSpec), m.SettingsCodePreviewComment(), darkSpec, codeFont, codeSize, lineHeight, letterSpacingPx, p)
		})
	})
}

func buildCodePreviewCard(c *ui.Context, key, modeLabel, themeName, commentLine string, spec codetheme.Spec, codeFont string, codeSize, lineHeight, letterSpacingPx float32, p theme.Palette) {
	edTheme := codetheme.SingleModeTheme(spec)
	bg := edTheme.Background
	fg := edTheme.Text
	border := fg.Alpha(0.12)
	lang := editor.LanguageFor("sample.ts")

	ui.Column(c.Key(key)).Grow(1).Basis(240).MinWidth(0).MaxWidthPercent(100).Radius(p.RBtn).Background(bg).Border(1, border).Clip().Children(func() {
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
				spans := tokenizePreviewLine(lang, line, &state, edTheme, codeFont, codeSize, letterSpacingPx)
				lineRow.Children(func() {
					ui.RichText(c, spans...).LineHeight(lineHeight).NoWrap()
				})
			}
		})
	})
}

func tokenizePreviewLine(lang *editor.Language, line string, state *uint64, edTheme *editor.Theme, codeFont string, fontSize, letterSpacingPx float32) []ui.Span {
	makeSpan := func(text string, col ui.Color) ui.Span {
		return ui.Span{
			Text:            text,
			Font:            codeFont,
			Size:            fontSize,
			Color:           col,
			LetterSpacing:   letterSpacingPx,
			NoLetterSpacing: letterSpacingPx == 0,
		}
	}
	if line == "" {
		return []ui.Span{makeSpan(" ", edTheme.Text)}
	}
	if lang == nil || lang.Tokenizer == nil {
		return []ui.Span{makeSpan(line, edTheme.Text)}
	}
	toks, next := lang.Tokenizer.Tokenize(line, *state, nil)
	*state = next
	if len(toks) == 0 {
		return []ui.Span{makeSpan(line, edTheme.Text)}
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
		spans = append(spans, makeSpan(line[pos:end], col))
		pos = end
	}
	if pos < len(line) {
		spans = append(spans, makeSpan(line[pos:], edTheme.Text))
	}
	return spans
}
