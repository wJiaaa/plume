package doctext

import (
	"strings"
	"testing"
)

func TestPPTXTextFollowsPresentationOrder(t *testing.T) {
	slide := func(text string) []byte {
		return []byte(`<p:sld><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:sld>`)
	}
	files := map[string][]byte{
		"ppt/slides/slide1.xml": slide("甲"), "ppt/slides/slide2.xml": slide("乙"), "ppt/slides/slide10.xml": slide("丙"),
		"ppt/notesSlides/notesSlide7.xml":   []byte(`<p:notes><a:p><a:r><a:t>丙的备注</a:t></a:r></a:p></p:notes>`),
		"ppt/slides/_rels/slide10.xml.rels": []byte(`<Relationships><Relationship Id="r1" Type="http://x/notesSlide" Target="../notesSlides/notesSlide7.xml"/></Relationships>`),
		"ppt/presentation.xml":              []byte(`<p:presentation xmlns:p="p" xmlns:r="r"><p:sldIdLst><p:sldId id="256" r:id="rIdC"/><p:sldId id="257" r:id="rIdA"/><p:sldId id="258" r:id="rIdB"/></p:sldIdLst></p:presentation>`),
		"ppt/_rels/presentation.xml.rels":   []byte(`<Relationships><Relationship Id="rIdA" Type="http://x/slide" Target="slides/slide1.xml"/><Relationship Id="rIdB" Type="http://x/slide" Target="/ppt/slides/slide2.xml"/><Relationship Id="rIdC" Type="http://x/slide" Target="slides/slide10.xml"/></Relationships>`),
	}
	text := func() string {
		res, err := ExtractBytes("a.pptx", buildZipFixture(t, files))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(res.Text), " ")
	}
	if got, want := text(), "## 第 1 页 丙 （备注）丙的备注 ## 第 2 页 甲 ## 第 3 页 乙"; got != want {
		t.Fatalf("应按放映顺序排页：\n实际 %s\n期望 %s", got, want)
	}

	// 列表里漏掉的页放在最后，不能悄悄丢内容。
	files["ppt/slides/slide4.xml"] = slide("孤页")
	if got := text(); !strings.HasSuffix(got, "## 第 4 页 孤页") {
		t.Fatalf("没列进顺序表的页应排在最后，实际 %s", got)
	}
	delete(files, "ppt/presentation.xml")
	if got, want := text(), "## 第 1 页 甲 ## 第 2 页 乙 ## 第 3 页 孤页 ## 第 4 页 丙 （备注）丙的备注"; got != want {
		t.Fatalf("读不到顺序表时按文件序号：\n实际 %s\n期望 %s", got, want)
	}
}

func TestDOCXTextBoxAppearsOnce(t *testing.T) {
	inner := `<w:txbxContent><w:p><w:r><w:t>框内</w:t></w:r></w:p></w:txbxContent>`
	res, err := ExtractBytes("a.docx", buildZipFixture(t, map[string][]byte{"word/document.xml": []byte(
		`<w:document><w:body><w:p><w:r><w:t>框前</w:t></w:r><w:r><mc:AlternateContent><mc:Choice>` + inner + `</mc:Choice><mc:Fallback>` + inner +
			`</mc:Fallback></mc:AlternateContent></w:r><w:r><w:t>框后</w:t></w:r></w:p></w:body></w:document>`)}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"框前", "框内", "框后"} {
		if strings.Count(res.Text, want) != 1 {
			t.Errorf("%q 应恰好出现一次，实际：%q", want, res.Text)
		}
	}
}
