// Package followup 实现助手轮末最后一行 :followup[…] 建议指令的提取与正文隐藏剥离（安全跳过未闭合代码块），
// 并提供围栏闭合行判断。
package followup

import "strings"

const (
	directivePrefix = ":followup["
	maxSuggestion   = 280
)

// Extract 解析助手回复正文末尾最后一条非空行中的 :followup[建议内容]。
// 仅当该行位于顶层正文（不在未闭合围栏代码块内）、以 :followup[ 开头且以 ] 结尾、内容非空且不含换行控制符时生效；
// 返回剥离该行后的可见正文 stripped、建议文本 suggestion 以及是否命中 ok。
func Extract(text string) (stripped string, suggestion string, ok bool) {
	start, end, found := lastNonEmptyLine(text)
	if !found {
		return text, "", false
	}
	lastLine := strings.TrimSpace(text[start:end])
	if !strings.HasPrefix(lastLine, directivePrefix) || !strings.HasSuffix(lastLine, "]") {
		return text, "", false
	}
	inner := strings.TrimSpace(lastLine[len(directivePrefix) : len(lastLine)-1])
	if inner == "" || len([]rune(inner)) > maxSuggestion {
		return text, "", false
	}
	// 防止同一行夹带多个嵌套指令或控制字符
	if strings.ContainsAny(inner, "\r\n\x00") {
		return text, "", false
	}
	// 检查末行前是否处于未闭合围栏代码块内，避免误吞代码示例中的 :followup[...]。
	if prefixInsideFence(text[:start]) {
		return text, "", false
	}
	return stripPrecedingBlankLines(text, start), inner, true
}

// Strip 仅返回剥离末尾 :followup[…] 后的正文（供渲染与复制共用）。
func Strip(text string) string {
	clean, _, ok := Extract(text)
	if !ok {
		return text
	}
	return clean
}

// StripStreaming 在流式输出期间提前隐藏末尾正在写入中的 :followup[ 行，防止最后一行闪现原始语法。
func StripStreaming(text string) string {
	start, end, found := lastNonEmptyLine(text)
	if !found {
		return text
	}
	trimmed := strings.TrimSpace(text[start:end])
	// 常规流式末行不以 ':' 开头，直接 O(1) 零分配短路返回，避免 60fps 全文切行扫描。
	if trimmed == "" || trimmed[0] != ':' {
		return text
	}
	isFull := strings.HasPrefix(trimmed, directivePrefix)
	isPartial := !isFull && len(trimmed) >= 3 && strings.HasPrefix(directivePrefix, trimmed)
	if !isFull && !isPartial {
		return text
	}
	if prefixInsideFence(text[:start]) {
		return text
	}
	return stripPrecedingBlankLines(text, start)
}

func lastNonEmptyLine(text string) (start, end int, ok bool) {
	pos := len(text)
	for pos > 0 {
		nl := strings.LastIndexByte(text[:pos], '\n')
		lineStart := nl + 1
		if strings.TrimSpace(text[lineStart:pos]) != "" {
			return lineStart, pos, true
		}
		if nl < 0 {
			break
		}
		pos = nl
	}
	return 0, 0, false
}

func stripPrecedingBlankLines(text string, lineStart int) string {
	if lineStart <= 0 {
		return ""
	}
	_, cutEnd, found := lastNonEmptyLine(text[:lineStart-1])
	if !found {
		return ""
	}
	if cutEnd > 0 && text[cutEnd-1] == '\r' {
		cutEnd--
	}
	kept := text[:cutEnd]
	if strings.Contains(kept, "\r\n") {
		return strings.ReplaceAll(kept, "\r\n", "\n")
	}
	return kept
}

func prefixInsideFence(prefix string) bool {
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	for pos := 0; pos < len(prefix); {
		nl := strings.IndexByte(prefix[pos:], '\n')
		var line string
		if nl < 0 {
			line = prefix[pos:]
			pos = len(prefix)
		} else {
			line = prefix[pos : pos+nl]
			pos += nl + 1
		}
		t := strings.TrimSpace(line)
		if !inFence {
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				ch := t[0]
				n := 0
				for n < len(t) && t[n] == ch {
					n++
				}
				inFence, fenceChar, fenceLen = true, ch, n
			}
		} else if IsClosingFence(t, fenceChar, fenceLen) {
			inFence = false
		}
	}
	return inFence
}

// IsClosingFence 判断去空白后的行是否为闭合围栏：全部由同一围栏字符组成且长度不短于开始围栏。
func IsClosingFence(trimmed string, ch byte, minLen int) bool {
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}
