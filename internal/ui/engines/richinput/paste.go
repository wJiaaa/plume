// paste.go 去掉粘贴带进来的网页排版（居中、整段标题样式），核心入口为 interceptPaste。
package richinput

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// interceptPaste 处理粘贴：先看是不是图片，再看剪贴板里的格式是否带网页排版。
// 返回 false 时由 richtext 按原来的方式粘贴。
func interceptPaste(c *ui.Context, doc *richtext.Document, onPasteImage func() bool, syncDocToValue func()) bool {
	if onPasteImage != nil && onPasteImage() {
		return true
	}
	text, ok := pastedWithoutLayout(c.Clipboard())
	if !ok {
		return false
	}
	anchor, caret := doc.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Paste")
		e.Replace(start, end, text)
		e.Select(start+text.Len(), start+text.Len())
	})
	syncDocToValue()
	return true
}

// pastedWithoutLayout 返回剪贴板内容去掉排版后的样子；内容本来就不带排版时返回 false。
func pastedWithoutLayout(cb ui.Clipboard) (richtext.Text, bool) {
	data := cb.Data(richtext.Format, transfer.HTML, richtext.RTF)
	// 从 Plume 自己的输入框里复制的内容带着这种格式，里面可能有附件芯片，交给 richtext 原样粘贴。
	if own, err := data.Read(richtext.Format); err == nil && len(own) > 0 {
		return richtext.Text{}, false
	}
	var text richtext.Text
	if html, err := data.Read(transfer.HTML); err == nil && len(html) > 0 {
		text = richtext.ParseHTML(string(html))
	}
	if text.Len() == 0 {
		if rtf, err := data.Read(richtext.RTF); err == nil && len(rtf) > 0 {
			text = richtext.ParseRTF(rtf)
		}
	}
	if text.Len() == 0 {
		return richtext.Text{}, false
	}
	return withoutLayout(text)
}

// withoutLayout 去掉 text 里只属于网页排版的样式，并报告有没有改动。
// 对齐一律去掉：输入框存的是 Markdown，记不住对齐，而段落的对齐在文字删光后还留着，光标就会停在中间。
// 只粘贴一段时，标题和整段加粗也去掉：那是网页给标题配的样子，用户复制的只是这句话。
func withoutLayout(text richtext.Text) (richtext.Text, bool) {
	var paras []richtext.Paragraph
	changed := false
	for _, para := range text.Paragraphs() {
		if para.Style.Align != richtext.AlignStart {
			para.Style.Align, changed = richtext.AlignStart, true
		}
		paras = append(paras, para)
	}
	if len(paras) == 1 {
		only := &paras[0]
		if only.Style.Heading != 0 {
			only.Style.Heading, changed = 0, true
		}
		if allBold(only.Runs) {
			for i := range only.Runs {
				only.Runs[i].Attributes.Weight = 0
			}
			changed = true
		}
	}
	if !changed {
		return text, false
	}
	return richtext.TextOf(paras...), true
}

// allBold 报告一段文字是否从头到尾都是粗体，空白不算。
func allBold(runs []richtext.Run) bool {
	bold := false
	for _, run := range runs {
		if strings.TrimSpace(run.Text) == "" {
			continue
		}
		if !run.Attributes.Bold() {
			return false
		}
		bold = true
	}
	return bold
}

// clearAllSelected 在全选删除时连段落样式一起清掉，否则粘贴来的列表、标题删光后还会剩一个圆点或一行大字。
// 没有全选，或本来就是普通段落时返回 false，由 richtext 照常删除。
func clearAllSelected(doc *richtext.Document) bool {
	text := doc.Text()
	n := text.Len()
	anchor, caret := doc.Selection()
	if n == 0 || min(anchor, caret) != 0 || max(anchor, caret) != n {
		return false
	}
	styled := false
	for _, para := range text.Paragraphs() {
		styled = styled || !isPlainParaStyle(para.Style)
	}
	if !styled {
		return false
	}
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Clear")
		e.ReplaceString(0, n, "", richtext.Attributes{})
		e.FormatParagraphs(0, 0, func(p *richtext.ParagraphStyle) { *p = richtext.ParagraphStyle{ID: p.ID} })
		e.Select(0, 0)
	})
	doc.SetTypingAttributes(richtext.Attributes{})
	return true
}

// isAlignCommand 报告是不是改变段落对齐的菜单命令，输入框不支持对齐。
func isAlignCommand(name string) bool {
	return name == "alignLeft" || name == "alignCenter" || name == "alignRight"
}

// isAlignShortcut 报告是不是 richtext 自带的对齐快捷键：Windows 与 Linux 上是 Ctrl+L/E/R，Mac 上是 ⇧⌘[、⇧⌘]、⇧⌘\。
// 快捷键不经过 OnCommand，所以要单独拦。
func isAlignShortcut(k ui.Key, mods ui.Modifiers) bool {
	if runtime.GOOS == "darwin" {
		return mods == ui.Cmd|ui.Shift && (k == ui.KeyBracketLeft || k == ui.KeyBracketRight || k == ui.KeyBackslash)
	}
	return mods == ui.Cmd && (k == ui.KeyL || k == ui.KeyE || k == ui.KeyR)
}
