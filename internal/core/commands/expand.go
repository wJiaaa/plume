// expand.go 负责斜杠命令参数切分与单遍占位符模板展开。
package commands

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var placeholderRe = regexp.MustCompile(`\$(ARGUMENTS\b|@|\d+)`)

// SplitArguments 按 Unicode 空白切分参数词，支持单引号与双引号包裹含空白片段（如 k="v 1"）及空引号参数（双引号 "" 与单引号空串）。
//
// 输入为空串或仅含空白时返回 nil；引号在词段内部开启/闭合时会剥离引号字符并合并为同一词段；
// 若引号未闭合则将剩余内容并入最后一个参数。刻意不解释反斜杠转义，避免破坏 Windows 路径（如 C:\foo\bar）。
func SplitArguments(rest string) []string {
	var out []string
	var current strings.Builder
	var quote rune
	started := false

	for _, ch := range rest {
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				current.WriteRune(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			started = true
			continue
		}
		if unicode.IsSpace(ch) {
			if started || current.Len() > 0 {
				out = append(out, current.String())
			}
			current.Reset()
			started = false
			continue
		}
		current.WriteRune(ch)
	}
	if started || current.Len() > 0 {
		out = append(out, current.String())
	}
	return out
}

// ExpandTemplate 单遍替换模板中的 `$ARGUMENTS`、`$@` 与 `$1`..`$N` 占位符，防止参数内容被二次替换。
// 若模板未包含任何占位符且 rest 非空，则将 rest 以空行拼接到正文末尾。
func ExpandTemplate(content, rest string) string {
	args := SplitArguments(rest)
	used := false

	body := placeholderRe.ReplaceAllStringFunc(content, func(match string) string {
		used = true
		token := match[1:]
		if token == "@" || token == "ARGUMENTS" {
			return rest
		}
		n, err := strconv.Atoi(token)
		if err != nil || n <= 0 || n > len(args) {
			return ""
		}
		return args[n-1]
	})

	trimmed := strings.TrimSpace(body)
	if !used && rest != "" {
		return trimmed + "\n\n" + rest
	}
	return trimmed
}
