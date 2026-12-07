// highlight_output.go 为目录列表、grep 检索、JSON、错误堆栈与通用终端输出提供结构化格式化与词法高亮。
package codeview

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/tokens/theme"
)

// FormatOutput 识别工具输出语义并产出格式化文本、行数统计与语法高亮 Span 切片。
func FormatOutput(raw, toolHint string, isErr bool, maxRunes int, truncNotice, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) FormattedOutput {
	text := strings.TrimRight(raw, "\r\n")
	if text == "" {
		text = raw
	}
	truncated := false
	if maxRunes > 0 {
		if runes := []rune(text); len(runes) > maxRunes {
			text = string(runes[:maxRunes])
			if truncNotice != "" {
				text += "\n" + truncNotice
			}
			truncated = true
		}
	}
	sp := resolveSyntaxPalette(ct, p)
	// 若整体是合法 JSON，优先自动缩进美化并做完整 JSON 词法高亮。
	if !truncated && len(text) <= maxHighlightBytes {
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
	if len(text) > maxHighlightBytes {
		col := sp.text
		if isErr {
			col = sp.danger
		}
		return FormattedOutput{
			Kind:      outputKindForFallback(isErr),
			KindTag:   outputTagForFallback(isErr),
			Text:      text,
			LineCount: lineCount,
			Spans:     []ui.Span{{Text: text, Font: fontFamily, Size: size, Color: col}},
			Truncated: truncated,
		}
	}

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
		if lang := editor.LanguageNamed(hint); lang != nil && lang.Tokenizer != nil {
			return FormattedOutput{
				Kind:      KindCode,
				KindTag:   hint,
				Text:      text,
				LineCount: lineCount,
				Spans:     tokenizeEditorLines(lines, lang.Tokenizer, fontFamily, size, ct, sp),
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
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Font: font, Size: size, Color: sp.text})
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.text})
			continue
		}
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if lead != "" {
			out = append(out, ui.Span{Text: lead, Font: font, Size: size, Color: sp.text})
		}
		entry := strings.TrimLeft(line, " \t")
		switch {
		case strings.HasSuffix(entry, "/"):
			base := strings.TrimSuffix(entry, "/")
			out = append(out,
				ui.Span{Text: base, Font: font, Size: size, Weight: 500, Color: sp.cmd},
				ui.Span{Text: "/", Font: font, Size: size, Color: sp.faint},
			)
		case strings.HasPrefix(entry, "."):
			out = append(out, ui.Span{Text: entry, Font: font, Size: size, Color: sp.muted})
		default:
			ext := filepath.Ext(entry)
			if ext != "" && ext != entry {
				out = append(out,
					ui.Span{Text: entry[:len(entry)-len(ext)], Font: font, Size: size, Color: sp.text},
					ui.Span{Text: ext, Font: font, Size: size, Color: sp.prop},
				)
			} else {
				out = append(out, ui.Span{Text: entry, Font: font, Size: size, Color: sp.text})
			}
		}
	}
	return out
}

func tokenizeGrepLines(lines []string, font string, size float32, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*5)
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Font: font, Size: size, Color: sp.text})
		}
		if pathPart, lineNo, body, ok := splitGrepLine(line); ok {
			out = append(out,
				ui.Span{Text: pathPart, Font: font, Size: size, Color: sp.cmd},
				ui.Span{Text: ":", Font: font, Size: size, Color: sp.punc},
				ui.Span{Text: lineNo, Font: font, Size: size, Color: sp.num},
				ui.Span{Text: ":", Font: font, Size: size, Color: sp.punc},
				ui.Span{Text: body, Font: font, Size: size, Color: sp.text},
			)
			continue
		}
		out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.muted})
	}
	return out
}

func tokenizeErrorLines(lines []string, font string, size float32, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*3)
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Font: font, Size: size, Color: sp.danger})
		}
		if pathPart, lineNo, body, ok := splitGrepLine(line); ok {
			out = append(out,
				ui.Span{Text: pathPart, Font: font, Size: size, Color: sp.muted},
				ui.Span{Text: ":", Font: font, Size: size, Color: sp.punc},
				ui.Span{Text: lineNo, Font: font, Size: size, Color: sp.num},
				ui.Span{Text: ":", Font: font, Size: size, Color: sp.punc},
				ui.Span{Text: body, Font: font, Size: size, Color: sp.danger},
			)
			continue
		}
		out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.danger})
	}
	return out
}

func tokenizeTerminalLines(lines []string, font string, size float32, ct *editor.Theme, p theme.Palette, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*3)
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Font: font, Size: size, Color: sp.text})
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.text})
		case isSectionHeadingLine(trimmed):
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Weight: 600, Color: sp.keyword})
		case (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
			(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")):
			out = append(out, TokenizeJSON(line, font, size, ct, p)...)
		case isNumericValue(trimmed):
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.num})
		case isPurePathLine(trimmed):
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.str})
		case strings.HasPrefix(trimmed, "PASS") || strings.HasPrefix(trimmed, "ok\t") || strings.HasPrefix(trimmed, "OK "):
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.ok})
		case strings.HasPrefix(trimmed, "FAIL") || strings.HasPrefix(trimmed, "ERROR") || strings.HasPrefix(trimmed, "Error:") || strings.HasPrefix(trimmed, "panic:"):
			out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.danger})
		case strings.HasSuffix(trimmed, "/") && !strings.ContainsAny(trimmed, " \t"):
			base := strings.TrimSuffix(line, "/")
			out = append(out,
				ui.Span{Text: base, Font: font, Size: size, Weight: 500, Color: sp.cmd},
				ui.Span{Text: "/", Font: font, Size: size, Color: sp.faint},
			)
		case isSourceFilenameLine(trimmed):
			ext := filepath.Ext(line)
			out = append(out,
				ui.Span{Text: line[:len(line)-len(ext)], Font: font, Size: size, Color: sp.text},
				ui.Span{Text: ext, Font: font, Size: size, Color: sp.prop},
			)
		default:
			if k, sep, v, ok := splitKeyValueLine(line); ok {
				out = append(out,
					ui.Span{Text: k, Font: font, Size: size, Color: sp.prop},
					ui.Span{Text: sep, Font: font, Size: size, Color: sp.punc},
					ui.Span{Text: v, Font: font, Size: size, Color: sp.text},
				)
			} else {
				out = append(out, ui.Span{Text: line, Font: font, Size: size, Color: sp.text})
			}
		}
	}
	return out
}

func tokenizeEditorLines(lines []string, tok editor.Tokenizer, font string, size float32, ct *editor.Theme, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*4)
	var state uint64
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Font: font, Size: size, Color: sp.text})
		}
		toks, next := tok.Tokenize(line, state, nil)
		state = next
		pos := 0
		for _, tk := range toks {
			end := min(tk.End, len(line))
			if end > pos {
				col := sp.text
				weight := 0
				italic := false
				if ct != nil {
					if c := ct.TokenColor(tk.Kind); c.A > 0 {
						col = c
					}
					if s := ct.Tokens[tk.Kind]; s.Bold {
						weight = 600
					} else if s.Italic {
						italic = true
					}
				}
				out = append(out, ui.Span{Text: line[pos:end], Font: font, Size: size, Color: col, Weight: weight, Italic: italic})
			}
			pos = max(pos, end)
		}
		if pos < len(line) {
			out = append(out, ui.Span{Text: line[pos:], Font: font, Size: size, Color: sp.text})
		}
	}
	return out
}
