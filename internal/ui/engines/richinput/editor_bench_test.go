package richinput

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/richtext"
)

// BenchmarkRichInputIMEComposeMultiPara 测量 30 段草稿全段扫描 IME 预编辑检测的 CPU 与前缀切片分配。
func BenchmarkRichInputIMEComposeMultiPara(b *testing.B) {
	var sb strings.Builder
	for i := range 30 {
		fmt.Fprintf(&sb, "Paragraph %02d contains realistic multi-clause draft text for rich input styling performance checks.\n", i)
	}
	full := sb.String()
	doc := richtext.NewDocument(ParseMarkdown(full))
	doc.SetSelection(len([]rune(full))-5, len([]rune(full))-5)
	paras := strings.Split(full, "\n")

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for idx, p := range paras {
			_, _, _, _ = detectParagraphIMECompose(doc, idx, p)
		}
	}
}

// BenchmarkRichInputInlineUnmatchedDelims 测量含大量未闭合分隔符（* / ` / [）的长段落行内 Markdown 解析耗时。
func BenchmarkRichInputInlineUnmatchedDelims(b *testing.B) {
	raw := strings.Repeat("token * unmatched ` tick ~~ tilde [bracket text without close ", 60)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var runs []richtext.Run
		parseInlineInto(&runs, raw, richtext.Attributes{}, nil)
	}
}
