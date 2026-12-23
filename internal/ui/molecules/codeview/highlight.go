// highlight.go 提供基于 mygo/ui/syntax 的 Shell、JSON 与代码词法高亮及 JSON 美化入口。
package codeview

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/syntax"

	"plume/internal/ui/tokens/theme"
)

// OutputKind 标识工具输出被智能识别后的语义类型。
type OutputKind uint8

const (
	KindPlain OutputKind = iota
	KindJSON
	KindDirectory
	KindGrep
	KindCode
	KindError
)

// FormattedOutput 保存经过截断、美化与词法着色后的工具输出视图数据。
type FormattedOutput struct {
	Kind      OutputKind
	KindTag   string // 简短技术标签（如 "JSON" / "LS" / "GREP" / 语言名），供调用方拼接本地化标题
	Text      string
	LineCount int
	Spans     []ui.Span
	Truncated bool
}

const (
	maxHighlightBytes        = 16_000
	maxCodeBoxHighlightBytes = 64_000
	maxPrettyJSONBytes       = 256_000
)

type syntaxPalette struct {
	text    style.Color
	muted   style.Color
	faint   style.Color
	cmd     style.Color
	keyword style.Color
	str     style.Color
	num     style.Color
	prop    style.Color
	varCol  style.Color
	op      style.Color
	punc    style.Color
	cmt     style.Color
	ok      style.Color
	danger  style.Color
	accent  style.Color
}

func resolveSyntaxPalette(ct *editor.Theme, p theme.Palette) syntaxPalette {
	colOf := func(kind editor.TokenKind, fallback style.Color) style.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	textCol := p.Ink
	if ct != nil && ct.Text.A > 0 {
		textCol = ct.Text
	}
	return syntaxPalette{
		text:    textCol,
		muted:   p.InkMuted,
		faint:   p.InkFaint,
		cmd:     colOf(editor.TokenFunction, p.Accent),
		keyword: colOf(editor.TokenKeyword, p.Violet),
		str:     colOf(editor.TokenString, p.Ok),
		num:     colOf(editor.TokenNumber, p.Accent),
		prop:    colOf(editor.TokenProperty, p.Accent),
		varCol:  colOf(editor.TokenVariable, p.Accent),
		op:      colOf(editor.TokenOperator, p.Violet),
		punc:    colOf(editor.TokenPunctuation, p.InkFaint),
		cmt:     colOf(editor.TokenComment, p.InkFaint),
		ok:      p.Ok,
		danger:  p.Danger,
		accent:  p.Accent,
	}
}

func fallbackTokenColor(kind syntax.TokenKind, sp syntaxPalette) style.Color {
	switch kind {
	case syntax.TokenKeyword, syntax.TokenConstant, syntax.TokenMeta, syntax.TokenHeading:
		return sp.keyword
	case syntax.TokenFunction, syntax.TokenType, syntax.TokenTag, syntax.TokenLink:
		return sp.cmd
	case syntax.TokenVariable:
		return sp.varCol
	case syntax.TokenProperty, syntax.TokenAttribute:
		return sp.prop
	case syntax.TokenNumber:
		return sp.num
	case syntax.TokenString, syntax.TokenRegexp, syntax.TokenCode:
		return sp.str
	case syntax.TokenEscape, syntax.TokenOperator:
		return sp.op
	case syntax.TokenPunctuation:
		return sp.punc
	case syntax.TokenComment:
		return sp.cmt
	case syntax.TokenInserted:
		return sp.ok
	case syntax.TokenDeleted, syntax.TokenInvalid:
		return sp.danger
	default:
		return sp.text
	}
}

func tokenSpanStyle(kind syntax.TokenKind, font string, size float32, ct *editor.Theme, sp syntaxPalette) style.Attr {
	col := fallbackTokenColor(kind, sp)
	var weight style.Weight
	italic := false
	if ct != nil {
		if c := ct.TokenColor(kind); c.A > 0 {
			col = c
		}
		if st := ct.Tokens[kind]; st.Bold {
			weight = 600
		} else if st.Italic {
			italic = true
		}
	}
	switch {
	case weight > 0 && italic:
		return style.Of(style.Font(font), style.FontSize(size), style.TextColor(col), style.FontWeight(weight), style.Italic(true))
	case weight > 0:
		return style.Of(style.Font(font), style.FontSize(size), style.TextColor(col), style.FontWeight(weight))
	case italic:
		return style.Of(style.Font(font), style.FontSize(size), style.TextColor(col), style.Italic(true))
	default:
		return style.Of(style.Font(font), style.FontSize(size), style.TextColor(col))
	}
}

type tokenStyleTable struct {
	font  string
	size  float32
	ct    *editor.Theme
	sp    syntaxPalette
	ready [32]bool
	attrs [32]style.Attr
}

func (t *tokenStyleTable) get(kind syntax.TokenKind) style.Attr {
	if int(kind) < len(t.attrs) {
		if !t.ready[kind] {
			t.attrs[kind] = tokenSpanStyle(kind, t.font, t.size, t.ct, t.sp)
			t.ready[kind] = true
		}
		return t.attrs[kind]
	}
	return tokenSpanStyle(kind, t.font, t.size, t.ct, t.sp)
}

func tokenizeSyntaxLines(lines []string, tok syntax.Tokenizer, font string, size float32, ct *editor.Theme, sp syntaxPalette) []ui.Span {
	out := make([]ui.Span, 0, len(lines)*4)
	var state uint64
	var toks []syntax.Token
	styles := tokenStyleTable{font: font, size: size, ct: ct, sp: sp}
	plainStyle := style.Of(style.Font(font), style.FontSize(size), style.TextColor(sp.text))
	for i, line := range lines {
		if i > 0 {
			out = append(out, ui.Span{Text: "\n", Style: plainStyle})
		}
		toks, state = tok.Tokenize(line, state, toks[:0])
		pos := 0
		for _, tk := range toks {
			end := min(tk.End, len(line))
			if end > pos {
				out = append(out, ui.Span{
					Text:  line[pos:end],
					Style: styles.get(tk.Kind),
				})
			}
			pos = max(pos, end)
		}
		if pos < len(line) {
			out = append(out, ui.Span{Text: line[pos:], Style: plainStyle})
		}
	}
	return out
}

// splitHighlightPrefix 将超长代码在 limit 内按最近换行（或 UTF-8 字符边界）切分为前缀与尾部，
// 保证前 64 KB 始终保留完整语法着色、仅超限尾部回退纯文本，且拼接结果与原文逐字节一致。
func splitHighlightPrefix(src string, limit int) (head, tail string) {
	if limit <= 0 || len(src) <= limit {
		return src, ""
	}
	if nl := strings.LastIndexByte(src[:limit], '\n'); nl > 0 {
		return src[:nl], src[nl:]
	}
	split := limit
	for split > 0 && !utf8.RuneStart(src[split]) {
		split--
	}
	if split == 0 {
		return "", src
	}
	return src[:split], src[split:]
}

func tokenizeByLanguage(src, langName, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	if src == "" {
		return nil
	}
	sp := resolveSyntaxPalette(ct, p)
	plainStyle := style.Of(style.Font(fontFamily), style.FontSize(size), style.TextColor(sp.text))
	if lang := syntax.LanguageNamed(langName); lang != nil && lang.Tokenizer != nil {
		head, tail := splitHighlightPrefix(src, maxCodeBoxHighlightBytes)
		if head != "" {
			out := tokenizeSyntaxLines(strings.Split(head, "\n"), lang.Tokenizer, fontFamily, size, ct, sp)
			if tail != "" {
				out = append(out, ui.Span{Text: tail, Style: plainStyle})
			}
			return out
		}
	}
	return []ui.Span{{
		Text:  src,
		Style: plainStyle,
	}}
}

// TokenizeShell 复用 mygo/ui/syntax 的 shell 词法器对命令行做语法着色。
func TokenizeShell(cmd, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	return tokenizeByLanguage(cmd, "shell", fontFamily, size, ct, p)
}

// PrettyJSON 将合法 JSON 自动缩进美化；对短单行基础数组保持紧凑可读。
func PrettyJSON(raw []byte) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	if !json.Valid(trimmed) {
		return "", false
	}
	if trimmed[0] == '[' && len(trimmed) <= 96 && !bytes.ContainsAny(trimmed, "{}\n") {
		return string(trimmed), true
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, trimmed, "", "  "); err != nil {
		return string(trimmed), true
	}
	return buf.String(), true
}

// indentJSONPreview 为超大单行 JSON 快速缩进前段用于折叠预览，仅扫描到覆盖 maxLines/maxChars 即停止，避免全量解析多 MB 载荷。
func indentJSONPreview(src string, maxLines, maxChars int) (string, bool) {
	if len(src) == 0 || (src[0] != '{' && src[0] != '[') {
		return "", false
	}
	if maxLines <= 0 {
		maxLines = 10
	}
	if maxChars <= 0 {
		maxChars = 640
	}
	var out strings.Builder
	out.Grow(min(maxChars*2, 1536))
	indent, lines, runes := 0, 1, 0
	inStr, escaped := false, false
	writeIndent := func(level int) {
		for range level {
			out.WriteString("  ")
			runes += 2
		}
	}
	for i := 0; i < len(src) && lines <= maxLines+1 && runes < maxChars+128; {
		b := src[i]
		if inStr {
			if b < utf8.RuneSelf {
				out.WriteByte(b)
				i++
				runes++
				if escaped {
					escaped = false
				} else if b == '\\' {
					escaped = true
				} else if b == '"' {
					inStr = false
				}
				continue
			}
			_, size := utf8.DecodeRuneInString(src[i:])
			out.WriteString(src[i : i+size])
			i += size
			runes++
			continue
		}
		i++
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case '"':
			inStr = true
			out.WriteByte(b)
			runes++
		case '{', '[':
			out.WriteByte(b)
			runes++
			next := skipJSONSpace(src, i)
			if next < len(src) && ((b == '{' && src[next] == '}') || (b == '[' && src[next] == ']')) {
				out.WriteByte(src[next])
				i = next + 1
				runes++
				continue
			}
			indent++
			out.WriteByte('\n')
			lines++
			runes++
			writeIndent(indent)
		case '}', ']':
			if indent > 0 {
				indent--
			}
			out.WriteByte('\n')
			lines++
			runes++
			writeIndent(indent)
			out.WriteByte(b)
			runes++
		case ',':
			out.WriteString(",\n")
			lines++
			runes += 2
			writeIndent(indent)
		case ':':
			out.WriteString(": ")
			runes += 2
		default:
			out.WriteByte(b)
			runes++
		}
	}
	if out.Len() == 0 {
		return "", false
	}
	return out.String(), true
}

func skipJSONSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i
}

// TokenizeJSON 复用 mygo/ui/syntax 的 json 词法器对 JSON 文本做语法着色。
func TokenizeJSON(src, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	return tokenizeByLanguage(src, "json", fontFamily, size, ct, p)
}
