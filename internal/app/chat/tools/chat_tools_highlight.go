// chat_tools_highlight.go 提供轻量 Shell 与 JSON 语法高亮分词器。
package tools

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/ui/tokens/theme"
)

// tokenizeShellSpans 对齐旧 Plume detail/tokens.ts tokenizeShell：对命令名、flag、字符串、变量、运算符和注释做词法着色。
func tokenizeShellSpans(cmd, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	colOf := func(kind editor.TokenKind, fallback ui.Color) ui.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	colCmd := colOf(editor.TokenFunction, p.Ink)
	colFlag := colOf(editor.TokenProperty, p.InkMuted)
	colStr := colOf(editor.TokenString, p.Ok)
	colVar := colOf(editor.TokenVariable, p.Accent)
	colOp := colOf(editor.TokenOperator, p.Violet)
	colNum := colOf(editor.TokenNumber, p.Accent)
	colCmt := colOf(editor.TokenComment, p.InkFaint)
	colPlain := p.Ink

	var out []ui.Span
	emit := func(text string, col ui.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Font: fontFamily, Size: size, Color: col})
	}

	atCmdStart := true
	n := len(cmd)
	for i := 0; i < n; {
		ch := cmd[i]
		// 空白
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
			emit(cmd[i:j], colPlain)
			i = j
			continue
		}
		// 注释
		if ch == '#' && (i == 0 || cmd[i-1] == ' ' || cmd[i-1] == '\t' || cmd[i-1] == '\n') {
			j := i + 1
			for j < n && cmd[j] != '\n' {
				j++
			}
			emit(cmd[i:j], colCmt)
			i = j
			continue
		}
		// 字符串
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
			emit(cmd[i:j], colStr)
			atCmdStart = false
			i = j
			continue
		}
		// 运算符
		if ch == '|' || ch == '&' || ch == ';' || ch == '>' || ch == '<' {
			j := i + 1
			if j < n && (cmd[j] == ch || (ch == '>' && cmd[j] == '&')) {
				j++
			}
			emit(cmd[i:j], colOp)
			if ch == '|' || ch == '&' || ch == ';' {
				atCmdStart = true
			}
			i = j
			continue
		}
		// 环境变量 $VAR / ${VAR}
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
			emit(cmd[i:j], colVar)
			atCmdStart = false
			i = j
			continue
		}
		// 常规词
		j := i + 1
		for j < n && !strings.ContainsRune(" \t\r\n|&;><'\"#", rune(cmd[j])) {
			j++
		}
		word := cmd[i:j]
		switch {
		case atCmdStart && !agent.IsShellEnvAssign(word):
			emit(word, colCmd)
			atCmdStart = false
		case strings.HasPrefix(word, "-"):
			emit(word, colFlag)
		case isAllDigits(word):
			emit(word, colNum)
		default:
			emit(word, colPlain)
			if !agent.IsShellEnvAssign(word) {
				atCmdStart = false
			}
		}
		i = j
	}
	return out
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

// tokenizeJSONSpans 对齐旧 Plume detail/tokens.ts tokenizeJson：对 JSON key/string/number/keyword/标点着色。
func tokenizeJSONSpans(src, fontFamily string, size float32, ct *editor.Theme, p theme.Palette) []ui.Span {
	colOf := func(kind editor.TokenKind, fallback ui.Color) ui.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	colKey := colOf(editor.TokenProperty, p.Accent)
	colStr := colOf(editor.TokenString, p.Ok)
	colNum := colOf(editor.TokenNumber, p.Accent)
	colKw := colOf(editor.TokenKeyword, p.Violet)
	colPunc := colOf(editor.TokenPunctuation, p.InkFaint)

	var out []ui.Span
	emit := func(text string, col ui.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Font: fontFamily, Size: size, Color: col})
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
				emit(src[i:j], colKey)
			} else {
				emit(src[i:j], colStr)
			}
			i = j
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			j := i + 1
			for j < n && strings.ContainsRune("0123456789.eE+-", rune(src[j])) {
				j++
			}
			emit(src[i:j], colNum)
			i = j
			continue
		}
		if strings.HasPrefix(src[i:], "true") {
			emit("true", colKw)
			i += 4
			continue
		}
		if strings.HasPrefix(src[i:], "false") {
			emit("false", colKw)
			i += 5
			continue
		}
		if strings.HasPrefix(src[i:], "null") {
			emit("null", colKw)
			i += 4
			continue
		}
		if strings.ContainsRune("{}[]:,", rune(ch)) {
			emit(src[i:i+1], colPunc)
			i++
			continue
		}
		j := i + 1
		for j < n && !strings.ContainsRune("\"{}[]:,-0123456789tfn", rune(src[j])) {
			j++
		}
		emit(src[i:j], p.InkMuted)
		i = j
	}
	return out
}

// formatSubagentToolLabel 格式化子任务与协作会话工具（stop_subagent / yield / spawn_session / hand_off_to_session / dismiss_task / archive_session）标签。
func formatSubagentToolLabel(tc *state.ToolCallEntry, running, zh bool) (ToolCallLabel, bool) {
	if tc == nil {
		return ToolCallLabel{}, false
	}
	raw := tc.EffectiveInput()
	switch tc.Name {
	case "spawn_session":
		verb := "Suggesting a chat"
		if zh {
			verb = "建议新会话"
		}
		return ToolCallLabel{Verb: verb, Subject: strings.TrimSpace(ExtractToolJSONString(raw, "title"))}, true
	case "hand_off_to_session":
		verb := "Handed off to a new chat"
		if zh {
			verb = "移交给新会话"
		}
		return ToolCallLabel{Verb: verb, Subject: strings.TrimSpace(ExtractToolJSONString(raw, "title"))}, true
	case "dismiss_task":
		verb := "Withdrew a suggestion"
		if zh {
			verb = "撤回建议"
		}
		return ToolCallLabel{Verb: verb}, true
	case "archive_session":
		verb := "Archived the chat"
		if zh {
			verb = "归档会话"
		}
		return ToolCallLabel{Verb: verb}, true
	case "stop_subagent":
		verb := "Stopped a subtask"
		if running {
			verb = "Stopping a subtask"
		}
		if zh {
			verb = "停止子任务"
			if running {
				verb = "正在停止子任务"
			}
		}
		subj := strings.TrimSpace(ExtractToolJSONString(tc.Details, "description"))
		if subj == "" {
			if ag := strings.TrimSpace(ExtractToolJSONString(tc.Details, "agent")); ag != "" {
				subj = "@" + ag
			}
		}
		return ToolCallLabel{Verb: verb, Subject: subj}, true
	case "yield":
		verb := "Submitted result"
		if running {
			verb = "Submitting result"
		}
		if zh {
			verb = "提交结果"
			if running {
				verb = "正在提交结果"
			}
		}
		return ToolCallLabel{Verb: verb}, true
	default:
		return ToolCallLabel{}, false
	}
}
