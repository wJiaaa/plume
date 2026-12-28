// draft.go 实现流式未闭合 JSON 字符串提取、无脚本草稿纯文本清洗，以及流式草稿/离屏预检诊断/错误回退卡片。
package webcards

import (
	"cmp"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	reScriptBlock    = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	reStyleBlock     = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	reScriptUnclosed = regexp.MustCompile(`(?is)<script\b[\s\S]*$`)
	reStyleUnclosed  = regexp.MustCompile(`(?is)<style\b[\s\S]*$`)
	reHTMLTags       = regexp.MustCompile(`(?s)<[^>]+>`)
	reTagUnclosed    = regexp.MustCompile(`(?s)<[^>]*$`)
	reMultiSpace     = regexp.MustCompile(`\s+`)
)

func cardChromeAttr(r ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
	})
}

func buildStreamingDraftCard(cardKey string, spec CardSpec) {
	r := theme.Reader()
	raw := strings.TrimSpace(spec.Partial)
	if raw == "" {
		raw = strings.TrimSpace(string(spec.Input))
	}
	title := extractPartialJSONString(raw, "title")
	htmlFrag := extractPartialJSONString(raw, "html")
	if htmlFrag == "" {
		htmlFrag = raw
	}
	safeText := stripScriptsForDraft(htmlFrag, 320)
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })

	ui.Column().Key(cardKey+"-draft").Style(
		s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8),
		s.BorderWidth(1), cardChromeAttr(r),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(accent))
			ui.Text(func() string {
				if title != "" {
					return title
				}
				return locales.PreviewWebPanelTitle()
			}).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
			)
			display.Badge(display.BadgeSpec{
				Key:  cardKey + "-draft-badge",
				Text: locales.PreviewWebDraftBadge,
				Tone: display.BadgeInfo,
				Dot:  true,
			})
		})
		if safeText != "" {
			ui.Text(safeText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted))
		}
	})
}

func buildCheckDiagnosticCard(cardKey string, details CardDetails, isErr bool) {
	r := theme.Reader()
	tone := display.BadgeSuccess
	badgeTextFn := locales.PreviewWebCheckPassed
	if !details.CheckedOK || isErr {
		tone = display.BadgeDanger
		badgeTextFn = locales.PreviewWebCheckFailed
	}

	ui.Column().Key(cardKey+"-check").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space6),
		s.BorderWidth(1), cardChromeAttr(r),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
			title := cmp.Or(strings.TrimSpace(details.Title), strings.TrimSpace(details.SnapshotID))
			ui.Text(func() string {
				if title != "" {
					return title
				}
				return locales.PreviewWebPanelTitle()
			}).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
			)
			display.Badge(display.BadgeSpec{
				Key:  cardKey + "-chk-badge",
				Text: badgeTextFn,
				Tone: tone,
				Dot:  true,
			})
		})
		allErrs := make([]string, 0, len(details.Exceptions)+len(details.ConsoleErrors))
		allErrs = append(allErrs, details.Exceptions...)
		allErrs = append(allErrs, details.ConsoleErrors...)
		for i, errMsg := range allErrs {
			if i >= 4 {
				break
			}
			ui.Text("• "+errMsg).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
		}
	})
}

func buildFallbackSummaryCard(cardKey, title, summary string, isErr bool) {
	r := theme.Reader()
	trimmedTitle := strings.TrimSpace(title)
	trimmedSummary := strings.TrimSpace(summary)

	ui.Column().Key(cardKey+"-fb").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space4),
		s.BorderWidth(1), cardChromeAttr(r),
	).Children(func() {
		ui.Text(func() string {
			if trimmedTitle != "" {
				return trimmedTitle
			}
			return locales.PreviewWebPanelTitle()
		}).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
			s.TextColor(s.Palette.Text),
		)
		if trimmedSummary != "" {
			ui.Text(trimmedSummary).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
					if isErr {
						return cur.Danger
					}
					return cur.InkMuted
				})),
			)
		}
	})
}

// stripScriptsForDraft 移除已闭合与未闭合脚本/样式块及 HTML 标签，产出安全的流式草稿纯文本摘要。
func stripScriptsForDraft(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 400
	}
	text := reScriptBlock.ReplaceAllString(raw, " ")
	text = reStyleBlock.ReplaceAllString(text, " ")
	text = reScriptUnclosed.ReplaceAllString(text, " ")
	text = reStyleUnclosed.ReplaceAllString(text, " ")
	text = reHTMLTags.ReplaceAllString(text, " ")
	text = reTagUnclosed.ReplaceAllString(text, " ")
	text = strings.TrimSpace(reMultiSpace.ReplaceAllString(text, " "))
	runes := []rune(text)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return text
}

// extractPartialJSONString 在不完整流式 JSON 中提取指定 key 的已写出字符串前缀，
// 正确解码 \uXXXX（含完整 UTF-16 代理对）并安全裁掉尾部残缺转义与半个代理对。
func extractPartialJSONString(raw, key string) string {
	if raw == "" || key == "" {
		return ""
	}
	needle := `"` + key + `"`
	for off := 0; off < len(raw); {
		idx := strings.Index(raw[off:], needle)
		if idx < 0 {
			return ""
		}
		pos := off + idx
		off = pos + len(needle)
		if precededByOddBackslashes(raw, pos) {
			continue
		}
		rest := strings.TrimLeft(raw[off:], " \t\r\n")
		if len(rest) == 0 || rest[0] != ':' {
			continue
		}
		rest = strings.TrimLeft(rest[1:], " \t\r\n")
		if len(rest) == 0 || rest[0] != '"' {
			continue
		}
		body := rest[1:]
		end := len(body)
		for i := 0; i < len(body); i++ {
			if body[i] == '\\' {
				i++
				continue
			}
			if body[i] == '"' {
				end = i
				break
			}
		}
		return decodePartialJSONString(body[:end])
	}
	return ""
}

func precededByOddBackslashes(src string, pos int) bool {
	n := 0
	for i := pos - 1; i >= 0 && src[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func trimTrailingIncompleteJSONEscape(src string) string {
	if idx := strings.LastIndex(src, `\u`); idx >= 0 && len(src)-idx < 6 && !precededByOddBackslashes(src, idx) {
		if _, err := strconv.ParseUint(src[idx+2:], 16, 16); err == nil || idx+2 == len(src) {
			src = src[:idx]
		}
	}
	if len(src) > 0 && src[len(src)-1] == '\\' && !precededByOddBackslashes(src, len(src)-1) {
		src = src[:len(src)-1]
	}
	if len(src) >= 6 && src[len(src)-6] == '\\' && src[len(src)-5] == 'u' && !precededByOddBackslashes(src, len(src)-6) {
		if v, err := strconv.ParseUint(src[len(src)-4:], 16, 16); err == nil && v >= 0xD800 && v <= 0xDBFF {
			src = src[:len(src)-6]
		}
	}
	return src
}

func decodePartialJSONString(body string) string {
	chunk := trimTrailingIncompleteJSONEscape(body)
	if chunk == "" {
		return ""
	}
	var decoded string
	if err := json.Unmarshal([]byte(`"`+chunk+`"`), &decoded); err == nil {
		return decoded
	}
	return decodePartialEscapeFallback(chunk)
}

func decodePartialEscapeFallback(chunk string) string {
	var out strings.Builder
	out.Grow(len(chunk))
	for i := 0; i < len(chunk); i++ {
		if chunk[i] != '\\' || i+1 >= len(chunk) {
			out.WriteByte(chunk[i])
			continue
		}
		i++
		switch ch := chunk[i]; ch {
		case 'n':
			out.WriteByte('\n')
		case 't':
			out.WriteByte('\t')
		case 'r':
			out.WriteByte('\r')
		case 'b':
			out.WriteByte('\b')
		case 'f':
			out.WriteByte('\f')
		case '"', '\\', '/':
			out.WriteByte(ch)
		case 'u':
			if decodedRune, consumed, ok := decodeUnicodeEscape(chunk, i); ok {
				out.WriteRune(decodedRune)
				i += consumed
				continue
			}
			out.WriteString(`\u`)
		default:
			out.WriteByte(ch)
		}
	}
	return out.String()
}

func decodeUnicodeEscape(chunk string, idx int) (rune, int, bool) {
	if idx+4 >= len(chunk) {
		return 0, 0, false
	}
	v1, err := strconv.ParseUint(chunk[idx+1:idx+5], 16, 16)
	if err != nil {
		return 0, 0, false
	}
	r1 := rune(v1)
	if r1 >= 0xD800 && r1 <= 0xDBFF && idx+10 < len(chunk) && chunk[idx+5] == '\\' && chunk[idx+6] == 'u' {
		if v2, err2 := strconv.ParseUint(chunk[idx+7:idx+11], 16, 16); err2 == nil && v2 >= 0xDC00 && v2 <= 0xDFFF {
			return utf16.DecodeRune(r1, rune(v2)), 10, true
		}
	}
	return r1, 4, true
}
