// identifiers.go 从压缩段的原文、工具参数与错误结果提取精确句柄，供总结模型逐项核对。
package compaction

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/core/llm"
)

const (
	// MaxSummaryIdentifiers 限制单次压缩请求的清单长度，优先保留最近提及的句柄。
	MaxSummaryIdentifiers   = 150
	maxIdentifierLineRunes  = 160
	maxIdentifierSpanRunes  = 200
	maxErrorResultScanRunes = 500
)

// ExtractedIdentifier 保存精确句柄及它在被压缩历史中最后一次出现的上下文行。
type ExtractedIdentifier struct {
	Value string
	Line  string
}

var (
	commitHash        = regexp.MustCompile(`^[a-fA-F0-9]{7,40}$`)
	handleNumber      = regexp.MustCompile(`[0-9]{3}`)
	compoundName      = regexp.MustCompile(`^[A-Za-z0-9]+(?:[-_.][A-Za-z0-9]+)+$`)
	shortReference    = regexp.MustCompile(`^#[0-9]{2}$`)
	identifierPattern = regexp.MustCompile(`\x60[^\x60\r\n]+\x60|https?://[^\s\x60"'<>]+|\B#[0-9]{2,}\b`)
	// 工具参数里的分支、端口和路径通常没有 Markdown 反引号。
	argumentPattern = regexp.MustCompile(identifierPattern.String() + `|[^\s\x60"'{}\[\](),;|=]+`)
)

// LooksLikeHandle 判断无空白的短文本是否具备技术句柄特征，排除普通单词和过长片段。
func LooksLikeHandle(value string) bool {
	n := utf8.RuneCountInString(value)
	if n < 2 || n > maxIdentifierSpanRunes || strings.ContainsAny(value, " \t\n\v\f\r") {
		return false
	}
	if commitHash.MatchString(value) && strings.ContainsAny(value, "0123456789") {
		return true
	}
	return strings.ContainsAny(value, "/:") || handleNumber.MatchString(value) || compoundName.MatchString(value)
}

func identifierValues(line string, pattern *regexp.Regexp) []string {
	matches := pattern.FindAllString(line, -1)
	values := matches[:0]
	for _, value := range matches {
		if value[0] == '`' {
			value = value[1 : len(value)-1]
		} else {
			value = strings.TrimRight(value, ".,;:。，；：)")
		}
		if LooksLikeHandle(value) || shortReference.MatchString(value) {
			values = append(values, value)
		}
	}
	return values
}

// 只解码指定的头尾，避免为大段工具输出分配完整的 rune 切片。
func identifierExcerpt(text string, headRunes, tailRunes int) string {
	head := 0
	for range headRunes {
		_, size := utf8.DecodeRuneInString(text[head:])
		head += size
		if head == len(text) {
			return text
		}
	}
	if tailRunes == 0 {
		return text[:head]
	}
	tail := len(text)
	for range tailRunes {
		_, size := utf8.DecodeLastRuneInString(text[:tail])
		tail -= size
		if tail == head {
			return text
		}
	}
	return text[:head] + "\n" + text[tail:]
}

func identifierSource(part llm.Content) (string, *regexp.Regexp) {
	switch part.Type {
	case "text":
		return part.Text, identifierPattern
	case "tool_use":
		input := part.RawInput
		if len(part.Input) > 0 {
			input = string(part.Input)
		}
		return identifierExcerpt(input, 400, 0), argumentPattern
	case "tool_result":
		if part.IsError {
			return identifierExcerpt(part.Result, maxErrorResultScanRunes, maxErrorResultScanRunes), identifierPattern
		}
	}
	return "", identifierPattern
}

// ExtractIdentifiers 按最后一次提及的先后顺序返回最近 maxItems 个不同句柄。
func ExtractIdentifiers(messages []llm.Message, maxItems int) []ExtractedIdentifier {
	if maxItems <= 0 {
		return nil
	}
	seen := make(map[string]bool)
	var items []ExtractedIdentifier
scan:
	for _, message := range slices.Backward(messages) {
		for _, part := range slices.Backward(message.Content) {
			text, pattern := identifierSource(part)
			for _, line := range slices.Backward(strings.Split(text, "\n")) {
				values := identifierValues(line, pattern)
				if len(values) == 0 {
					continue
				}
				line = clipVerbatimRunes(line, maxIdentifierLineRunes)
				for _, value := range slices.Backward(values) {
					if seen[value] {
						continue
					}
					seen[value] = true
					items = append(items, ExtractedIdentifier{Value: value, Line: line})
					if len(items) == maxItems {
						break scan
					}
				}
			}
		}
	}
	slices.Reverse(items)
	return items
}

// 仅转义尖括号隔离原文中的闭合容器标签，保留原始 UTF-8 句柄与中文上下文可读性。
func escapeChecklistText(text string) string {
	return strings.ReplaceAll(text, "<", "&lt;")
}

// FormatIdentifierChecklist 生成压缩请求末尾的核对清单，无句柄时不追加任何内容。
func FormatIdentifierChecklist(messages []llm.Message) string {
	items := ExtractIdentifiers(messages, MaxSummaryIdentifiers)
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<identifiers>\n")
	for _, item := range items {
		fmt.Fprintf(&b, "- `%s` — %s\n", escapeChecklistText(item.Value), escapeChecklistText(item.Line))
	}
	b.WriteString("</identifiers>")
	return b.String()
}
