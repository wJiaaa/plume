package documents

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/infra/doctext"
)

const mathNS = ` xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"`

func mr(text string) string { return `<m:r><m:t>` + text + `</m:t></m:r>` }

// 预览和给模型的文字共用 ooxml.ReadMathText，两边必须给出同样的结果。
func TestWordMathKeepsMeaning(t *testing.T) {
	frac := func(num, den string) string {
		return `<m:f><m:fPr><m:ctrlPr/></m:fPr><m:num>` + num + `</m:num><m:den>` + den + `</m:den></m:f>`
	}
	for _, tc := range []struct{ name, omml, want string }{
		{"分数加平方", frac(mr("a"), mr("b")) + mr("+") + `<m:sSup><m:e>` + mr("x") + `</m:e><m:sup>` + mr("2") + `</m:sup></m:sSup>`, "a/b+x^2"},
		{"多项分数", frac(mr("a+b"), mr("2c")), "(a+b)/(2c)"},
		{"分数套分数", frac(mr("1"), mr("1+")+frac(mr("1"), mr("x"))), "1/(1+1/x)"},
		{"分数的幂", `<m:sSup><m:e>` + frac(mr("a"), mr("b")) + `</m:e><m:sup>` + mr("n") + mr("+1") + `</m:sup></m:sSup>`, "(a/b)^(n+1)"},
		{"下标", `<m:sSub><m:e>` + mr("a") + `</m:e><m:sub>` + mr("i") + `</m:sub></m:sSub>`, "a_i"},
		{"上下标", `<m:sSubSup><m:e>` + mr("x") + `</m:e><m:sub>` + mr("i") + `</m:sub><m:sup>` + mr("2") + `</m:sup></m:sSubSup>`, "x_i^2"},
		{"平方根", `<m:rad><m:radPr><m:degHide m:val="1"/></m:radPr><m:deg/><m:e>` + mr("x+1") + `</m:e></m:rad>`, "√(x+1)"},
		{"立方根", `<m:rad><m:deg>` + mr("3") + `</m:deg><m:e>` + mr("x") + `</m:e></m:rad>`, "√[3](x)"},
		{"求和", `<m:nary><m:naryPr><m:chr m:val="∑"/></m:naryPr><m:sub>` + mr("i=1") + `</m:sub><m:sup>` + mr("n") + `</m:sup><m:e>` + mr("i") + `</m:e></m:nary>`, "∑_(i=1)^n(i)"},
		{"积分默认符号", `<m:nary><m:sub>` + mr("0") + `</m:sub><m:sup>` + mr("1") + `</m:sup><m:e>` + mr("f") + `</m:e></m:nary>`, "∫_0^1(f)"},
		{"函数", `<m:func><m:fName>` + mr("sin") + `</m:fName><m:e>` + mr("x") + `</m:e></m:func>`, "sin(x)"},
		{"括号", `<m:d><m:dPr><m:begChr m:val="["/><m:endChr m:val=")"/></m:dPr><m:e>` + mr("0") + `</m:e><m:e>` + mr("1") + `</m:e></m:d>`, "[0|1)"},
		{"矩阵", `<m:m><m:mr><m:e>` + mr("a") + `</m:e><m:e>` + mr("b") + `</m:e></m:mr><m:mr><m:e>` + mr("c") + `</m:e><m:e>` + mr("d") + `</m:e></m:mr></m:m>`, "[a, b; c, d]"},
		{"极限", `<m:func><m:fName><m:limLow><m:e>` + mr("lim") + `</m:e><m:lim>` + mr("x→0") + `</m:lim></m:limLow></m:fName><m:e>` + mr("f") + `</m:e></m:func>`, "lim_(x→0)(f)"},
		{"上划线", `<m:acc><m:accPr><m:chr m:val="̂"/></m:accPr><m:e>` + mr("x") + `</m:e></m:acc>`, "x̂"},
	} {
		body := `<w:p` + mathNS + `><w:r><w:t>前</w:t></w:r><m:oMath>` + tc.omml + `</m:oMath><w:r><w:t>后</w:t></w:r></w:p>`
		if page := renderWordBody(t, body); !strings.Contains(page, `前<span class="doc-math">`+tc.want+`</span>后`) {
			t.Errorf("%s：预览应含 %q：%s", tc.name, tc.want, page)
		}
		raw := buildTestZip(t, map[string][]byte{"word/document.xml": []byte(`<w:document ` + wordNS + `><w:body>` + body + `</w:body></w:document>`)})
		res, err := doctext.ExtractBytes("a.docx", raw)
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != "前"+tc.want+"后" {
			t.Errorf("%s：给模型的文字得到 %q，应为 %q", tc.name, res.Text, "前"+tc.want+"后")
		}
	}

	// 恶意文件可以把公式套上很多层，不能把栈撑爆，也不能丢掉后面的正文。
	deep := mr("最里层")
	for range 3000 {
		deep = frac(deep, mr("2"))
	}
	if page := renderWordBody(t, `<w:p`+mathNS+`><m:oMath>`+deep+`</m:oMath><w:r><w:t>公式后正文</w:t></w:r></w:p>`); !strings.Contains(page, "公式后正文") {
		t.Error("层层嵌套的公式不该影响后面的正文")
	}
}

func TestWordChartAndSmartArtLeavePlaceholder(t *testing.T) {
	const ns = ` xmlns:a="a" xmlns:c="c" xmlns:dgm="d" xmlns:r="r"`
	graphic := func(inner string) string {
		return `<w:p` + ns + `><w:r><w:t>见下</w:t></w:r><w:r><w:drawing><a:graphic><a:graphicData>` + inner + `</a:graphicData></a:graphic></w:drawing></w:r><w:r><w:t>见上</w:t></w:r></w:p>`
	}
	page := renderWordBody(t, graphic(`<c:chart r:id="r1"/>`)+graphic(`<dgm:relIds r:dm="r2"/>`))
	if strings.Count(page, "这里有一张图表") != 1 || strings.Count(page, "这里有一张 SmartArt 图形") != 1 {
		t.Errorf("图表和 SmartArt 应各有一处提示：%s", page)
	}

	prev, err := ParseFile(context.Background(), filepath.Join("..", "testdata", "word-textbox.docx"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prev.HTML, "这里有一张图表") || !strings.Contains(prev.HTML, "a/b") || !strings.Contains(prev.HTML, "x^2") {
		t.Error("样本里的图表应有提示，公式应保留分数和平方")
	}
}
