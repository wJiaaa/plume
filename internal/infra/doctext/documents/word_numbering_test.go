package documents

import (
	"context"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"plume/internal/infra/doctext"
)

var wordMarkerRe = regexp.MustCompile(`<span class="doc-(?:bullet|num)"[^>]*>([^<]*)</span>(?:<(?:strong|em|span style)[^>]*>)*([^<]*)`)

// wordMarkers 按出现顺序返回「编号|正文」。
func wordMarkers(page string) []string {
	var out []string
	for _, m := range wordMarkerRe.FindAllStringSubmatch(page, -1) {
		out = append(out, m[1]+"|"+m[2])
	}
	return out
}

func renderWordParts(t *testing.T, numbering, styles, body string) string {
	t.Helper()
	parts := map[string][]byte{
		"word/document.xml":  []byte(`<w:document ` + wordNS + `><w:body>` + body + `</w:body></w:document>`),
		"word/numbering.xml": []byte(`<w:numbering ` + wordNS + `>` + numbering + `</w:numbering>`),
		"word/styles.xml":    []byte(`<w:styles ` + wordNS + `>` + styles + `</w:styles>`),
	}
	return previewCheckedAgainstModelText(t, buildTestZip(t, parts))
}

// previewCheckedAgainstModelText 渲染预览，并核对给模型的文字带着同样的序号：用户说「第三章」时，模型要找得到同一段。
func previewCheckedAgainstModelText(t *testing.T, raw []byte) string {
	t.Helper()
	prev, err := ParseBytes(context.Background(), "a.docx", raw)
	if err != nil {
		t.Fatal(err)
	}
	res, err := doctext.ExtractBytes("a.docx", raw)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, m := range wordMarkers(prev.HTML) {
		marker, text, _ := strings.Cut(m, "|")
		if !strings.Contains("•◦▪", marker) {
			want = append(want, strings.TrimSpace(marker+" "+html.UnescapeString(text)))
		}
	}
	var got []string
	for line := range strings.Lines(res.Text) {
		if line = strings.TrimSpace(line); len(got) < len(want) && line == want[len(got)] {
			got = append(got, line)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("给模型的文字和预览的编号不一致\n预览里 %q\n给模型的\n%s", want, res.Text)
	}
	return prev.HTML
}

func numLevel(ilvl, numFmt, text, extra string) string {
	return `<w:lvl w:ilvl="` + ilvl + `"><w:start w:val="1"/><w:numFmt w:val="` + numFmt + `"/>` + extra + `<w:lvlText w:val="` + text + `"/></w:lvl>`
}

func numPara(numID, ilvl, text string) string {
	return `<w:p><w:pPr><w:numPr><w:ilvl w:val="` + ilvl + `"/><w:numId w:val="` + numID + `"/></w:numPr></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

func stylePara(styleID, text string) string {
	return `<w:p><w:pPr><w:pStyle w:val="` + styleID + `"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

func assertMarkers(t *testing.T, page string, want ...string) {
	t.Helper()
	if got := wordMarkers(page); !slices.Equal(got, want) {
		t.Errorf("编号不对\n得到 %q\n应为 %q", got, want)
	}
}

// 样本里依次是：第一章、两个小节、第二章、一个小节、样式自带编号的列表项、带编号的标题。
func TestWordSampleNumbersFollowTemplates(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "word-textbox.docx"))
	if err != nil {
		t.Fatal(err)
	}
	assertMarkers(t, previewCheckedAgainstModelText(t, raw),
		"第一章|总则", "1.1|目的", "1.2|范围", "第二章|职责", "2.1|甲方", "1.|样式列表项", "2.2|带编号标题")
}

func TestWordNumberFormats(t *testing.T) {
	para := func(ids ...string) string {
		var b strings.Builder
		for _, id := range ids {
			b.WriteString(numPara(id, "0", "项"))
		}
		return b.String()
	}
	abstract := func(id, numFmt, text, start string) string {
		return `<w:abstractNum w:abstractNumId="` + id + `"><w:lvl w:ilvl="0"><w:start w:val="` + start + `"/><w:numFmt w:val="` + numFmt +
			`"/><w:lvlText w:val="` + text + `"/></w:lvl></w:abstractNum><w:num w:numId="` + id + `"><w:abstractNumId w:val="` + id + `"/></w:num>`
	}
	for _, tc := range []struct {
		numFmt, text, start string
		want                []string
	}{
		{"chineseCounting", "%1、", "9", []string{"九、|项", "十、|项", "十一、|项"}},
		{"chineseCountingThousand", "第%1条", "100", []string{"第一百条|项", "第一百零一条|项", "第一百零二条|项"}},
		{"chineseCountingThousand", "%1", "110", []string{"一百一十|项", "一百一十一|项", "一百一十二|项"}},
		{"japaneseCounting", "（%1）", "19", []string{"（十九）|项", "（二十）|项", "（二十一）|项"}},
		{"chineseLegalSimplified", "%1", "9", []string{"玖|项", "壹拾|项", "壹拾壹|项"}},
		{"ideographTraditional", "%1、", "1", []string{"甲、|项", "乙、|项", "丙、|项"}},
		{"decimalEnclosedCircle", "%1", "1", []string{"①|项", "②|项", "③|项"}},
		{"decimalZero", "%1.", "9", []string{"09.|项", "10.|项", "11.|项"}},
		{"lowerLetter", "%1)", "26", []string{"z)|项", "aa)|项", "bb)|项"}},
		{"upperRoman", "%1.", "3", []string{"III.|项", "IV.|项", "V.|项"}},
	} {
		html := renderWordParts(t, abstract("1", tc.numFmt, tc.text, tc.start), "", para("1", "1", "1"))
		if got := wordMarkers(html); !slices.Equal(got, tc.want) {
			t.Errorf("%s 得到 %q，应为 %q", tc.numFmt, got, tc.want)
		}
	}
}

func TestWordNumbersFromStylesAndHeadings(t *testing.T) {
	numbering := `<w:abstractNum w:abstractNumId="1">` +
		numLevel("0", "chineseCounting", "第%1章", `<w:pStyle w:val="H1"/>`) +
		numLevel("1", "decimal", "%1.%2", `<w:pStyle w:val="H2"/><w:isLgl/>`) +
		`</w:abstractNum><w:num w:numId="5"><w:abstractNumId w:val="1"/></w:num>`
	// 二级标题的样式只写了编号、没写级别，级别由编号定义里挂着的样式决定。
	styles := `<w:style w:type="paragraph" w:styleId="H1"><w:name w:val="heading 1"/><w:pPr><w:numPr><w:numId w:val="5"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="H2"><w:name w:val="heading 2"/><w:pPr><w:numPr><w:numId w:val="5"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="H2sub"><w:name w:val="小节"/><w:basedOn w:val="H2"/></w:style>`
	off := `<w:p><w:pPr><w:pStyle w:val="H1"/><w:numPr><w:numId w:val="0"/></w:numPr></w:pPr><w:r><w:t>附录</w:t></w:r></w:p>`
	html := renderWordParts(t, numbering, styles,
		stylePara("H1", "总则")+stylePara("H2", "目的")+stylePara("H2sub", "范围")+off+stylePara("H1", "职责")+stylePara("H2", "甲方"))
	assertMarkers(t, html, "第一章|总则", "1.1|目的", "1.2|范围", "第二章|职责", "2.1|甲方")
	if !strings.Contains(html, "<h1><span class=\"doc-num\">第一章</span>总则</h1>") {
		t.Errorf("标题编号应和标题同色、排在标题里：%s", html)
	}
	if !strings.Contains(html, "<h1>附录</h1>") {
		t.Error("取消编号的标题不该有编号或圆点")
	}
}

func TestWordNumberCountersRestart(t *testing.T) {
	numbering := `<w:abstractNum w:abstractNumId="1">` + numLevel("0", "decimal", "%1.", "") + numLevel("1", "lowerLetter", "%2)", "") +
		numLevel("2", "decimal", "(%3)", `<w:lvlRestart w:val="0"/>`) + `</w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="1"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="1"/></w:num>` +
		`<w:num w:numId="3"><w:abstractNumId w:val="1"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="1"/></w:lvlOverride></w:num>`

	// 空的编号段落在 Word 里也占一个号，后面的不能顺次往前挪。
	assertMarkers(t, renderWordParts(t, numbering, "", numPara("1", "0", "甲")+numPara("1", "0", "")+numPara("1", "0", "丙")),
		"1.|甲", "2.|", "3.|丙")
	// 同一套定义的两个列表接着数，写明重新开始的才从头数。
	assertMarkers(t, renderWordParts(t, numbering, "", numPara("1", "0", "甲")+numPara("2", "0", "乙")+numPara("3", "0", "丙")+numPara("3", "0", "丁")),
		"1.|甲", "2.|乙", "1.|丙", "2.|丁")
	// 第三级写明不随上级重置。
	assertMarkers(t, renderWordParts(t, numbering, "",
		numPara("1", "0", "甲")+numPara("1", "1", "乙")+numPara("1", "2", "丙")+numPara("1", "0", "丁")+numPara("1", "1", "戊")+numPara("1", "2", "己")),
		"1.|甲", "a)|乙", "(1)|丙", "2.|丁", "a)|戊", "(2)|己")
	// 修订前的旧格式也写在段落属性里，不能盖过现在的编号。
	revised := strings.Replace(numPara("1", "0", "甲"), `</w:pPr>`, `<w:pPrChange><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="0"/></w:numPr></w:pPr></w:pPrChange></w:pPr>`, 1)
	assertMarkers(t, renderWordParts(t, numbering, "", revised), "1.|甲")

	// 列表样式把各级格式写在另一套定义里，正文引用的那套只留了样式名。
	linked := `<w:abstractNum w:abstractNumId="8"><w:numStyleLink w:val="S"/></w:abstractNum><w:abstractNum w:abstractNumId="9"><w:styleLink w:val="S"/>` +
		numLevel("0", "chineseCounting", "（%1）", "") + `</w:abstractNum><w:num w:numId="8"><w:abstractNumId w:val="8"/></w:num>`
	assertMarkers(t, renderWordParts(t, linked, "", numPara("8", "0", "甲")+numPara("8", "0", "乙")), "（一）|甲", "（二）|乙")
}
