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
	data := cb.Data(richtext.Format, transfer.HTML, richtext.RTF, transfer.Markdown)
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
		if md, err := data.Read(transfer.Markdown); err == nil && len(md) > 0 {
			text = richtext.ParseMarkdown(string(md))
		}
	}
	if text.Len() == 0 {
		return richtext.Text{}, false
	}
	return withoutLayout(text)
}

// withoutLayout 去掉 text 里只属于网页或不可序列化排版的样式，并报告有没有改动。
// 对齐、表格行、下划线与段内软换行（U+2028）一律剥离或拆段：输入框存的是对话 Markdown，
// 不支持对齐/表格行/下划线，且 U+2028 透传进发送正文会污染提示词与剪贴板文本。
// 只粘贴一段时，标题和整段加粗也去掉：那是网页给标题配的样子，用户复制的只是这句话。
func withoutLayout(text richtext.Text) (richtext.Text, bool) {
	var paras []richtext.Paragraph
	changed := false
	for _, para := range text.Paragraphs() {
		if para.Style.Align != richtext.AlignStart {
			para.Style.Align, changed = richtext.AlignStart, true
		}
		if para.Style.Row != richtext.NoRow {
			para.Style.Row, changed = richtext.NoRow, true
		}
		for i := range para.Runs {
			if para.Runs[i].Attributes.Underline {
				para.Runs[i].Attributes.Underline = false
				changed = true
			}
		}
		split, didSplit := splitParagraphOnLineSeparator(para)
		if didSplit {
			changed = true
			paras = append(paras, split...)
		} else {
			paras = append(paras, para)
		}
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

// splitParagraphOnLineSeparator 将 HTML <br> / RTF \line 产出的段内 U+2028 拆为独立段落，
// 保留各段行内样式与段落语义，避免 U+2028 残留在文档模型和序列化 Markdown 中。
func splitParagraphOnLineSeparator(para richtext.Paragraph) ([]richtext.Paragraph, bool) {
	const lineSep = string(richtext.LineSeparator)
	hasSep := false
	for _, run := range para.Runs {
		if strings.Contains(run.Text, lineSep) {
			hasSep = true
			break
		}
	}
	if !hasSep {
		return nil, false
	}
	var out []richtext.Paragraph
	curStyle := para.Style
	var curRuns []richtext.Run
	flush := func() {
		out = append(out, richtext.Paragraph{Style: curStyle, Runs: curRuns})
		curStyle = para.Style
		curStyle.ID = ""
		curRuns = nil
	}
	for _, run := range para.Runs {
		if !strings.Contains(run.Text, lineSep) {
			curRuns = append(curRuns, run)
			continue
		}
		parts := strings.Split(run.Text, lineSep)
		for idx, part := range parts {
			if idx > 0 {
				flush()
			}
			if part != "" {
				seg := run
				seg.Text = part
				curRuns = append(curRuns, seg)
			}
		}
	}
	flush()
	return out, true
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
