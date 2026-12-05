// followup.go 实现助手轮末最后一行 :followup[…] 建议指令的提取与正文隐藏剥离（安全跳过未闭合代码块）。
package nativeui

import "strings"

const (
	followupPrefix = ":followup["
	maxFollowupLen = 280
)

// ExtractFollowup 解析助手回复正文末尾最后一条非空行中的 :followup[建议内容]。
// 仅当该行位于顶层正文（不在未闭合围栏代码块内）、以 :followup[ 开头且以 ] 结尾、内容非空且不含换行控制符时生效；
// 返回剥离该行后的可见正文 stripped、建议文本 suggestion 以及是否命中 ok。
func ExtractFollowup(text string) (stripped string, suggestion string, ok bool) {
	if !strings.Contains(text, followupPrefix) {
		return text, "", false
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lastIdx := len(rawLines) - 1
	for lastIdx >= 0 && strings.TrimSpace(rawLines[lastIdx]) == "" {
		lastIdx--
	}
	if lastIdx < 0 {
		return text, "", false
	}
	// 检查末行前是否处于未闭合围栏代码块内，避免误吞代码示例中的 :followup[...]。
	if lineInsideFence(rawLines[:lastIdx]) {
		return text, "", false
	}
	lastLine := strings.TrimSpace(rawLines[lastIdx])
	if !strings.HasPrefix(lastLine, followupPrefix) || !strings.HasSuffix(lastLine, "]") {
		return text, "", false
	}
	inner := strings.TrimSpace(lastLine[len(followupPrefix) : len(lastLine)-1])
	if inner == "" || len([]rune(inner)) > maxFollowupLen {
		return text, "", false
	}
	// 防止同一行夹带多个嵌套指令或控制字符
	if strings.ContainsAny(inner, "\r\n\x00") {
		return text, "", false
	}
	kept := rawLines[:lastIdx]
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	return strings.Join(kept, "\n"), inner, true
}

// StripFollowup 仅返回剥离末尾 :followup[…] 后的正文（供渲染与复制共用）。
func StripFollowup(text string) string {
	clean, _, ok := ExtractFollowup(text)
	if !ok {
		return text
	}
	return clean
}

// StripStreamingFollowup 在流式输出期间提前隐藏末尾正在写入中的 :followup[ 行，防止最后一行闪现原始语法。
func StripStreamingFollowup(text string) string {
	if clean, _, ok := ExtractFollowup(text); ok {
		return clean
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lastIdx := len(rawLines) - 1
	for lastIdx >= 0 && strings.TrimSpace(rawLines[lastIdx]) == "" {
		lastIdx--
	}
	if lastIdx < 0 || lineInsideFence(rawLines[:lastIdx]) {
		return text
	}
	last := strings.TrimSpace(rawLines[lastIdx])
	if strings.HasPrefix(last, ":followup[") || strings.HasPrefix(":followup[", last) && len(last) >= 3 {
		kept := rawLines[:lastIdx]
		for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
			kept = kept[:len(kept)-1]
		}
		return strings.Join(kept, "\n")
	}
	return text
}

func lineInsideFence(lines []string) bool {
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	for _, line := range lines {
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
		} else if isClosingFence(t, fenceChar, fenceLen) {
			inFence = false
		}
	}
	return inFence
}
