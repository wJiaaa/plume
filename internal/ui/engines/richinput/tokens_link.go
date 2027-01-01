// tokens_link.go 实现输入框内 Markdown 行内链接 `[label](url)` 的实时结构化转换。
// 核心入口为 tryConvertInlineLink，在折叠光标刚闭合安全协议链接时以单步撤销转换为带 Link 属性的文本。
package richinput

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/richtext"
)

// tryConvertInlineLink 检查折叠光标处是否刚闭合 `[label](url)`，若满足安全条件则将其作为
// 单独一步撤销操作转换为带 Link 属性的 label，并将后续输入属性重置为普通文本。
func tryConvertInlineLink(doc *richtext.Document) bool {
	if doc == nil {
		return false
	}
	anchor, caret := doc.Selection()
	if anchor != caret || caret == 0 {
		return false
	}
	t := doc.Text()
	if caret > t.Len() {
		return false
	}
	// 先检查光标紧前单字符是否为 ')'，避免常规击键时每次复制整段 [ps, caret) 文本。
	endsWithCloseParen := false
	for _, run := range t.Runs(caret-1, caret) {
		endsWithCloseParen = run.Text == ")"
	}
	if !endsWithCloseParen {
		return false
	}
	if t.ParagraphStyleAt(caret).CodeBlock {
		return false
	}
	ps, _ := t.ParagraphRange(caret)
	if caret <= ps {
		return false
	}
	prefix := t.Slice(ps, caret).String()
	openBracket, label, url, ok := parseTrailingInlineLink(prefix)
	if !ok {
		return false
	}
	startRune := ps + utf8.RuneCountInString(prefix[:openBracket])
	if !rangeAllowsInlineLink(t, startRune, caret) {
		return false
	}

	linkAttr := richtext.Attributes{Link: url}
	newCaret := startRune + utf8.RuneCountInString(label)
	doc.Edit(func(e *richtext.Edit) {
		e.ReplaceString(startRune, caret, label, linkAttr)
		// 若位于文档末尾，同步清理末段哨兵 run 上可能由上游 inlineShortcut 残留的粗斜体/删除线。
		if newCaret == e.Text().Len() && newCaret > 0 {
			e.Format(newCaret-1, newCaret, func(a *richtext.Attributes) { *a = linkAttr })
		}
		e.Select(newCaret, newCaret)
	})
	doc.SetTypingAttributes(richtext.Attributes{})
	return true
}

func parseTrailingInlineLink(prefix string) (openBracket int, label, url string, ok bool) {
	if !strings.HasSuffix(prefix, ")") {
		return 0, "", "", false
	}
	depth := 1
	openParen := -1
scanParen:
	for k := len(prefix) - 2; k >= 0; k-- {
		switch prefix[k] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				openParen = k
				break scanParen
			}
		}
	}
	if openParen < 2 || prefix[openParen-1] != ']' {
		return 0, "", "", false
	}
	url = prefix[openParen+1 : len(prefix)-1]
	if !isAllowedLinkURL(url) {
		return 0, "", "", false
	}
	openBracket = -1
	for j := openParen - 2; j >= 0; j-- {
		if prefix[j] == ']' {
			return 0, "", "", false
		}
		if prefix[j] == '[' {
			openBracket = j
			break
		}
	}
	if openBracket < 0 {
		return 0, "", "", false
	}
	label = prefix[openBracket+1 : openParen-1]
	if label == "" {
		return 0, "", "", false
	}
	return openBracket, label, url, true
}

func rangeAllowsInlineLink(t richtext.Text, startRune, endRune int) bool {
	for _, r := range t.Runs(startRune, endRune) {
		if r.Attributes.Code || r.Attributes.Link != "" || r.Attributes.Attachment != nil {
			return false
		}
	}
	return true
}
