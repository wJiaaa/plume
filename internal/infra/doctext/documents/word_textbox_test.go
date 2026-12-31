package documents

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

const wordNS = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"`

func renderWordBody(t *testing.T, body string) string {
	t.Helper()
	raw := buildTestZip(t, map[string][]byte{
		"word/document.xml": []byte(`<?xml version="1.0"?><w:document ` + wordNS + `><w:body>` + body + `</w:body></w:document>`),
	})
	prev, err := ParseBytes(context.Background(), "a.docx", raw)
	if err != nil {
		t.Fatal(err)
	}
	_, page, ok := strings.Cut(prev.HTML, `<section class="doc-page"`)
	if !ok {
		t.Fatalf("没有正文页：%s", prev.HTML)
	}
	return page
}

func TestWordKeepsTextAroundTextBox(t *testing.T) {
	box := func(inner string) string {
		return `<w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><w:txbxContent>` + inner +
			`</w:txbxContent></w:drawing></mc:Choice><mc:Fallback><w:pict><w:txbxContent>` + inner + `</w:txbxContent></w:pict></mc:Fallback></mc:AlternateContent></w:r>`
	}
	para := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }

	page := renderWordBody(t, `<w:p><w:r><w:t>框前文字</w:t></w:r>`+box(para("框内一")+para("框内二"))+`<w:r><w:t>框后文字</w:t></w:r></w:p>`+para("下一段"))
	for _, want := range []string{"框前文字", "框内一", "框内二", "框后文字", "下一段"} {
		if strings.Count(page, want) != 1 {
			t.Errorf("%q 应恰好出现一次，实际 %d 次", want, strings.Count(page, want))
		}
	}
	if !strings.Contains(page, "框前文字框后文字") {
		t.Errorf("文本框前后的正文应留在同一段：%s", page)
	}
	if !strings.Contains(page, `<div class="doc-textbox"><p>框内一</p><p>框内二</p></div>`) {
		t.Errorf("文本框应作为独立的框输出：%s", page)
	}

	// 表格里的文本框、文本框里的表格都不能让后面的内容错位。
	table := `<w:tbl><w:tr><w:tc>` + `<w:p>` + box(para("格内框")) + `<w:r><w:t>格内正文</w:t></w:r></w:p>` + `</w:tc><w:tc>` + para("第二格") + `</w:tc></w:tr></w:tbl>`
	page = renderWordBody(t, table+`<w:p>`+box(`<w:tbl><w:tr><w:tc>`+para("框内表格")+`</w:tc></w:tr></w:tbl>`)+`<w:r><w:t>表后正文</w:t></w:r></w:p>`)
	for _, want := range []string{"格内框", "格内正文", "第二格", "框内表格", "表后正文"} {
		if strings.Count(page, want) != 1 {
			t.Errorf("%q 应恰好出现一次，实际 %d 次", want, strings.Count(page, want))
		}
	}

	// 恶意文件可以把文本框套上很多层，不能无限递归，也不能丢掉外面的正文。
	nested := para("最里层")
	for range 400 {
		nested = `<w:p>` + `<w:r><w:drawing><w:txbxContent>` + nested + `</w:txbxContent></w:drawing></w:r></w:p>`
	}
	if page = renderWordBody(t, nested+para("外层正文")); !strings.Contains(page, "外层正文") {
		t.Error("层层嵌套的文本框不该影响外层正文")
	}
}

// 样本由 python-docx 生成、内容虚构，带一个文本框和多级编号。
func TestWordSampleKeepsTextAfterTextBox(t *testing.T) {
	prev, err := ParseFile(context.Background(), filepath.Join("..", "testdata", "word-textbox.docx"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"框前文字", "框内第一段", "框内第二段", "框后文字", "总则", "带编号标题"} {
		if strings.Count(prev.HTML, want) != 1 {
			t.Errorf("%q 应恰好出现一次，实际 %d 次", want, strings.Count(prev.HTML, want))
		}
	}
}
