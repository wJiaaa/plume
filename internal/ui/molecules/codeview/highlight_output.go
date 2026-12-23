// highlight_output.go 为目录列表、grep 检索、JSON、错误堆栈与通用终端输出提供结构化格式化与词法高亮。
package codeview

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/syntax"

	"plume/internal/ui/tokens/theme"
)

func truncateByRunes(text string, maxRunes int) (string, bool) {
	// 任意 UTF-8 字符串的 rune 数都不会超过字节数，字节未超限时直接跳过解码避免 4× []rune 分配。
	if maxRunes <= 0 || len(text) <= maxRunes {
		return text, false
	}
	count := 0
	for i := range text {
		if count == maxRunes {
			return text[:i], true
		}
		count++
	}
	return text, false
}

// FormatOutput 识别工具输出语义并产出格式化文本、行数统计与语法高亮 Span 切片。
func FormatOutput(raw, toolHint string, isErr bool, maxRunes int, truncNotice, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) FormattedOutput {
	text := strings.TrimRight(raw, "\r\n")
	if text == "" {
		text = raw
	}
	text, truncated := truncateByRunes(text, maxRunes)
	if truncated && truncNotice != "" {
		text += "\n" + truncNotice
	}
	sp := resolveSyntaxPalette(ct, p)
	// 超出高亮预算时先直接按纯文本回退，避免无谓的 strings.Split 行切片分配。
	if len(text) > maxHighlightBytes {
		col := sp.text
		if isErr {
			col = sp.danger
		}
		return FormattedOutput{
			Kind:      outputKindForFallback(isErr),
			KindTag:   outputTagForFallback(isErr),
			Text:      text,
			LineCount: strings.Count(text, "\n") + 1,
			Spans:     []ui.Span{{Text: text, Style: style.Of(style.Font(fontFamily), style.FontSize(size), style.TextColor(col))}},
			Truncated: truncated,
		}
	}
	// 若整体是合法 JSON，优先自动缩进美化并做完整 JSON 词法高亮。
	if !truncated {
		if pretty, ok := PrettyJSON([]byte(text)); ok {
			return FormattedOutput{
				Kind:      KindJSON,
				KindTag:   "json",
				Text:      pretty,
				LineCount: countNonEmptyLines(pretty),
				Spans:     TokenizeJSON(pretty, fontFamily, size, ct, p),
			}
		}
	}
	lines := strings.Split(text, "\n")
	lineCount := len(lines)

	if isErr {
		return FormattedOutput{
			Kind:      KindError,
			KindTag:   "error",
			Text:      text,
			LineCount: lineCount,
			Spans:     tokenizeErrorLines(lines, fontFamily, size, sp),
			Truncated: truncated,
		}
	}

	hint := strings.ToLower(strings.TrimSpace(toolHint))
	if hint == "ls" || hint == "glob" || looksLikeDirectoryList(lines) {
		return FormattedOutput{
			Kind:      KindDirectory,
			KindTag:   "dir",
			Text:      text,
			LineCount: countNonEmptyLines(text),
			Spans:     tokenizeDirectoryLines(lines, fontFamily, size, sp),
			Truncated: truncated,
		}
	}
	if hint == "grep" || looksLikeGrepLines(lines) {
		return FormattedOutput{
			Kind:      KindGrep,
			KindTag:   "grep",
			Text:      text,
			LineCount: countNonEmptyLines(text),
			Spans:     tokenizeGrepLines(lines, fontFamily, size, sp),
			Truncated: truncated,
		}
	}
	if hint != "" && !isToolNameNotCodeLang(hint) {
		if lang := syntax.LanguageNamed(hint); lang != nil && lang.Tokenizer != nil {
			return FormattedOutput{
				Kind:      KindCode,
				KindTag:   hint,
				Text:      text,
				LineCount: lineCount,
				Spans:     tokenizeSyntaxLines(lines, lang.Tokenizer, fontFamily, size, ct, sp),
				Truncated: truncated,
			}
		}
	}
	return FormattedOutput{
		Kind:      KindPlain,
		KindTag:   "",
		Text:      text,
		LineCount: lineCount,
		Spans:     tokenizeTerminalLines(lines, fontFamily, size, ct, p, sp),
		Truncated: truncated,
	}
}

func tokenizeDirectoryLines(lines []string, font string, size float32, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*3)
	plainStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.text))
	dirBaseStyle := style.Of(style.Font(font), style.FontSize(size), style.FontWeight(500), style.TextColor(sp.cmd))
	faintStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.faint))
	mutedStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.muted))
	propStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.prop))
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Style: plainStyle})
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			out = append(out, ui.Span{Text: line, Style: plainStyle})
			continue
		}
		entry := strings.TrimLeft(line, " \t")
		lead := line[:len(line)-len(entry)]
		if lead != "" {
			out = append(out, ui.Span{Text: lead, Style: plainStyle})
		}
		switch {
		case strings.HasSuffix(entry, "/"):
			base := strings.TrimSuffix(entry, "/")
			out = append(out,
				ui.Span{Text: base, Style: dirBaseStyle},
				ui.Span{Text: "/", Style: faintStyle},
			)
		case strings.HasPrefix(entry, "."):
			out = append(out, ui.Span{Text: entry, Style: mutedStyle})
		default:
			ext := filepath.Ext(entry)
			if ext != "" && ext != entry {
				out = append(out,
					ui.Span{Text: entry[:len(entry)-len(ext)], Style: plainStyle},
					ui.Span{Text: ext, Style: propStyle},
				)
			} else {
				out = append(out, ui.Span{Text: entry, Style: plainStyle})
			}
		}
	}
	return out
}

func tokenizeGrepLines(lines []string, font string, size float32, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*5)
	plainStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.text))
	cmdStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.cmd))
	puncStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.punc))
	numStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.num))
	mutedStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.muted))
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Style: plainStyle})
		}
		if pathPart, lineNo, body, ok := splitGrepLine(line); ok {
			out = append(out,
				ui.Span{Text: pathPart, Style: cmdStyle},
				ui.Span{Text: ":", Style: puncStyle},
				ui.Span{Text: lineNo, Style: numStyle},
				ui.Span{Text: ":", Style: puncStyle},
				ui.Span{Text: body, Style: plainStyle},
			)
			continue
		}
		out = append(out, ui.Span{Text: line, Style: mutedStyle})
	}
	return out
}

func tokenizeErrorLines(lines []string, font string, size float32, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*3)
	dangerStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.danger))
	mutedStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.muted))
	puncStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.punc))
	numStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.num))
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Style: dangerStyle})
		}
		if pathPart, lineNo, body, ok := splitGrepLine(line); ok {
			out = append(out,
				ui.Span{Text: pathPart, Style: mutedStyle},
				ui.Span{Text: ":", Style: puncStyle},
				ui.Span{Text: lineNo, Style: numStyle},
				ui.Span{Text: ":", Style: puncStyle},
				ui.Span{Text: body, Style: dangerStyle},
			)
			continue
		}
		out = append(out, ui.Span{Text: line, Style: dangerStyle})
	}
	return out
}

func tokenizeTerminalLines(lines []string, font string, size float32, ct *editor.Theme, _ theme.Palette, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*3)
	plainStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.text))
	headingStyle := style.Of(style.Font(font), style.FontSize(size), style.FontWeight(600), style.TextColor(sp.keyword))
	numStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.num))
	strStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.str))
	okStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.ok))
	dangerStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.danger))
	dirBaseStyle := style.Of(style.Font(font), style.FontSize(size), style.FontWeight(500), style.TextColor(sp.cmd))
	faintStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.faint))
	propStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.prop))
	puncStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.punc))
	var jsonTok syntax.Tokenizer
	if lang := syntax.LanguageNamed("json"); lang != nil {
		jsonTok = lang.Tokenizer
	}
	jsonStyles := tokenStyleTable{font: font, size: size, ct: ct, sp: sp}
	var jsonToks []syntax.Token

	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Style: plainStyle})
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			out = append(out, ui.Span{Text: line, Style: plainStyle})
		case isSectionHeadingLine(trimmed):
			out = append(out, ui.Span{Text: line, Style: headingStyle})
		case (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
			(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")):
			if jsonTok != nil {
				jsonToks, _ = jsonTok.Tokenize(line, 0, jsonToks[:0])
				pos := 0
				for _, tk := range jsonToks {
					end := min(tk.End, len(line))
					if end > pos {
						out = append(out, ui.Span{Text: line[pos:end], Style: jsonStyles.get(tk.Kind)})
					}
					pos = max(pos, end)
				}
				if pos < len(line) {
					out = append(out, ui.Span{Text: line[pos:], Style: plainStyle})
				}
			} else {
				out = append(out, ui.Span{Text: line, Style: plainStyle})
			}
		case isNumericValue(trimmed):
			out = append(out, ui.Span{Text: line, Style: numStyle})
		case isPurePathLine(trimmed):
			out = append(out, ui.Span{Text: line, Style: strStyle})
		case strings.HasPrefix(trimmed, "PASS") || strings.HasPrefix(trimmed, "ok\t") || strings.HasPrefix(trimmed, "OK "):
			out = append(out, ui.Span{Text: line, Style: okStyle})
		case strings.HasPrefix(trimmed, "FAIL") || strings.HasPrefix(trimmed, "ERROR") || strings.HasPrefix(trimmed, "Error:") || strings.HasPrefix(trimmed, "panic:"):
			out = append(out, ui.Span{Text: line, Style: dangerStyle})
		case strings.HasSuffix(trimmed, "/") && !strings.ContainsAny(trimmed, " \t"):
			base := strings.TrimSuffix(line, "/")
			out = append(out,
				ui.Span{Text: base, Style: dirBaseStyle},
				ui.Span{Text: "/", Style: faintStyle},
			)
		case isSourceFilenameLine(trimmed):
			ext := filepath.Ext(line)
			out = append(out,
				ui.Span{Text: line[:len(line)-len(ext)], Style: plainStyle},
				ui.Span{Text: ext, Style: propStyle},
			)
		default:
			if k, sep, v, ok := splitKeyValueLine(line); ok {
				out = append(out,
					ui.Span{Text: k, Style: propStyle},
					ui.Span{Text: sep, Style: puncStyle},
					ui.Span{Text: v, Style: plainStyle},
				)
			} else {
				out = append(out, ui.Span{Text: line, Style: plainStyle})
			}
		}
	}
	return out
}
