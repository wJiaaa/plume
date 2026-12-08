// highlight.go 提供 Shell、JSON 与工具执行输出的通用词法高亮与格式化入口。
package codeview

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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

const maxHighlightBytes = 16_000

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

func isShellEnvAssign(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		ch := word[i]
		if i == 0 && ch >= '0' && ch <= '9' {
			return false
		}
		if !(ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// TokenizeShell 对 Shell 命令做轻量词法着色（命令名、flag、字符串、环境变量、运算符、路径与注释）。
func TokenizeShell(cmd, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	sp := resolveSyntaxPalette(ct, p)
	var out []ui.Span
	emit := func(text string, col style.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Style: style.Of(style.Font(fontFamily), style.FontSize(size), style.TextColor(col))})
	}
	atCmdStart := true
	n := len(cmd)
	for i := 0; i < n; {
		ch := cmd[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			j := i + 1
			for j < n && (cmd[j] == ' ' || cmd[j] == '\t' || cmd[j] == '\r' || cmd[j] == '\n') {
				if cmd[j] == '\n' {
					atCmdStart = true
				}
				j++
			}
			if ch == '\n' {
				atCmdStart = true
			}
			emit(cmd[i:j], sp.text)
			i = j
			continue
		}
		if ch == '#' && (i == 0 || cmd[i-1] == ' ' || cmd[i-1] == '\t' || cmd[i-1] == '\n') {
			j := i + 1
			for j < n && cmd[j] != '\n' {
				j++
			}
			emit(cmd[i:j], sp.cmt)
			i = j
			continue
		}
		if ch == '\'' || ch == '"' {
			quote := ch
			j := i + 1
			for j < n {
				if quote == '"' && cmd[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if cmd[j] == quote {
					j++
					break
				}
				j++
			}
			emit(cmd[i:j], sp.str)
			atCmdStart = false
			i = j
			continue
		}
		if ch == '|' || ch == '&' || ch == ';' || ch == '>' || ch == '<' {
			j := i + 1
			if j < n && (cmd[j] == ch || (ch == '>' && cmd[j] == '&')) {
				j++
			}
			emit(cmd[i:j], sp.op)
			if ch == '|' || ch == '&' || ch == ';' {
				atCmdStart = true
			}
			i = j
			continue
		}
		if ch == '$' {
			j := i + 1
			if j < n && cmd[j] == '{' {
				for j < n && cmd[j] != '}' {
					j++
				}
				if j < n {
					j++
				}
			} else {
				for j < n && (cmd[j] == '_' || unicode.IsLetter(rune(cmd[j])) || unicode.IsDigit(rune(cmd[j]))) {
					j++
				}
			}
			emit(cmd[i:j], sp.varCol)
			atCmdStart = false
			i = j
			continue
		}
		j := i + 1
		for j < n && !strings.ContainsRune(" \t\r\n|&;><'\"#", rune(cmd[j])) {
			j++
		}
		word := cmd[i:j]
		switch {
		case atCmdStart && !isShellEnvAssign(word):
			emit(word, sp.cmd)
			atCmdStart = false
		case isShellEnvAssign(word):
			eq := strings.IndexByte(word, '=')
			emit(word[:eq], sp.varCol)
			emit("=", sp.op)
			emit(word[eq+1:], sp.str)
		case strings.HasPrefix(word, "-"):
			emit(word, sp.prop)
		case isAllDigits(word):
			emit(word, sp.num)
		default:
			emit(word, sp.text)
			atCmdStart = false
		}
		i = j
	}
	return out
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

// TokenizeJSON 对 JSON 文本做 key、string、number、keyword 与标点着色。
func TokenizeJSON(src, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	sp := resolveSyntaxPalette(ct, p)
	var out []ui.Span
	emit := func(text string, col style.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Style: style.Of(style.Font(fontFamily), style.FontSize(size), style.TextColor(col))})
	}
	n := len(src)
	for i := 0; i < n; {
		ch := src[i]
		if ch == '"' {
			j := i + 1
			for j < n {
				if src[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if src[j] == '"' {
					j++
					break
				}
				j++
			}
			k := j
			for k < n && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
			if k < n && src[k] == ':' {
				emit(src[i:j], sp.prop)
			} else {
				emit(src[i:j], sp.str)
			}
			i = j
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			j := i + 1
			for j < n && strings.ContainsRune("0123456789.eE+-", rune(src[j])) {
				j++
			}
			emit(src[i:j], sp.num)
			i = j
			continue
		}
		if strings.HasPrefix(src[i:], "true") {
			emit("true", sp.keyword)
			i += 4
			continue
		}
		if strings.HasPrefix(src[i:], "false") {
			emit("false", sp.keyword)
			i += 5
			continue
		}
		if strings.HasPrefix(src[i:], "null") {
			emit("null", sp.keyword)
			i += 4
			continue
		}
		if strings.ContainsRune("{}[]:,", rune(ch)) {
			emit(src[i:i+1], sp.punc)
			i++
			continue
		}
		j := i + 1
		for j < n && !strings.ContainsRune("\"{}[]:,-0123456789tfn", rune(src[j])) {
			j++
		}
		emit(src[i:j], sp.muted)
		i = j
	}
	return out
}
