package documents

import (
	"strings"
	"testing"

	"plume/internal/infra/doctext"
)

func xlsxWithSheet(t *testing.T, sheetXML string) []byte {
	t.Helper()
	return buildTestZip(t, map[string][]byte{
		"xl/workbook.xml":            []byte(`<workbook xmlns:r="r"><sheets><sheet name="S" r:id="rId1"/></sheets></workbook>`),
		"xl/_rels/workbook.xml.rels": []byte(`<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`),
		"xl/worksheets/sheet1.xml":   []byte(`<worksheet>` + sheetXML + `</worksheet>`),
	})
}

func assertSheetText(t *testing.T, name string, raw []byte, wantGrid, wantText string) {
	t.Helper()
	if got := gridText(parseGrid(t, name, raw)[0]); got != wantGrid {
		t.Errorf("预览得到\n%s应为\n%s", got, wantGrid)
	}
	res, err := doctext.ExtractBytes(name, raw)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != wantText {
		t.Errorf("给模型的文字得到\n%s\n应为\n%s", res.Text, wantText)
	}
}

func TestXLSXShowsFormulaWithoutStoredResult(t *testing.T) {
	assertSheetText(t, "a.xlsx", xlsxWithSheet(t, `<sheetData><row r="2">`+
		`<c r="A2"><f>SUM(B2:C2)</f><v></v></c><c r="B2"><f>1+1</f><v>2</v></c>`+
		`<c r="C2" t="str"><f>IF(B2="","","")</f><v></v></c><c r="D2" t="e"><f>1/0</f><v>#DIV/0!</v></c></row></sheetData>`),
		"2|=SUM(B2:C2)|2||#DIV/0!\n", "## S\n行,A,B,C,D\n2,=SUM(B2:C2),2,,#DIV/0!")

	// 批量填充的公式只在第一格写原文，其余各格按位置还原；带 $ 的、字符串和函数名里的不动。
	assertSheetText(t, "a.xlsx", xlsxWithSheet(t, `<sheetData>`+
		`<row r="1"><c r="B1"><f t="shared" ref="B1:C2" si="0">LOG10(A1)*$A$1+A$1+1E2&amp;"A1"</f></c><c r="C1"><f t="shared" si="0"/></c></row>`+
		`<row r="2"><c r="B2"><f t="shared" si="0"/></c></row></sheetData>`),
		"1||=LOG10(A1)*$A$1+A$1+1E2&\"A1\"|=LOG10(B1)*$A$1+B$1+1E2&\"A1\"\n2||=LOG10(A2)*$A$1+A$1+1E2&\"A1\"\n",
		"## S\n行,A,B,C\n1,,\"=LOG10(A1)*$A$1+A$1+1E2&\"\"A1\"\"\",\"=LOG10(B1)*$A$1+B$1+1E2&\"\"A1\"\"\"\n2,,\"=LOG10(A2)*$A$1+A$1+1E2&\"\"A1\"\"\"")
}

// 两列隔得太远时中间的空列会折叠，这时不写列号，免得对不上原表。
func TestSheetTextOmitsColumnLettersWhenFolded(t *testing.T) {
	raw := xlsxWithSheet(t, `<sheetData><row r="7"><c r="A7"><v>1</v></c><c r="XFD7"><v>2</v></c></row></sheetData>`)
	res, err := doctext.ExtractBytes("a.xlsx", raw)
	if err != nil {
		t.Fatal(err)
	}
	if want := "## S\n行\n7,1,,2"; res.Text != want {
		t.Errorf("得到 %q，应为 %q", res.Text, want)
	}
}

func TestODSShowsFormulaRepeatedRowsAndMerges(t *testing.T) {
	text := func(v string) string {
		return `<table:table-cell office:value-type="string"><text:p>` + v + `</text:p></table:table-cell>`
	}
	raw := buildTestZip(t, map[string][]byte{"content.xml": []byte(`<office:document-content xmlns:office="o" xmlns:table="t" xmlns:text="x"><office:body><office:spreadsheet><table:table table:name="S">` +
		`<table:table-row><table:table-cell table:number-columns-spanned="2" table:number-rows-spanned="2" office:value-type="string"><text:p>标题</text:p></table:table-cell><table:covered-table-cell/>` + text("右一") + `</table:table-row>` +
		`<table:table-row><table:covered-table-cell table:number-columns-repeated="2"/>` + text("右二") + `</table:table-row>` +
		`<table:table-row table:number-rows-repeated="2">` + text("同") + `</table:table-row>` +
		`<table:table-row><table:table-cell table:formula="of:=SUM([.C1:.C2])*[$其他.A1]"/><table:table-cell table:formula="of:=&quot;&quot;" office:value-type="string"/></table:table-row>` +
		`</table:table></office:spreadsheet></office:body></office:document-content>`)})
	assertSheetText(t, "a.ods", raw,
		"1|标题<2x2>|^|右一\n2|^|^|右二\n3|同\n4|同\n5|=SUM(C1:C2)*$其他.A1\n",
		"## S\n行,A,B,C\n1,标题,,右一\n2,,,右二\n3,同\n4,同\n5,=SUM(C1:C2)*$其他.A1")
}

func TestSheetMergeKeepsHiddenTextVisible(t *testing.T) {
	merges := func(refs ...string) string {
		return `<mergeCells><mergeCell ref="` + strings.Join(refs, `"/><mergeCell ref="`) + `"/></mergeCells>`
	}
	cell := func(ref, text string) string {
		return `<c r="` + ref + `" t="inlineStr"><is><t>` + text + `</t></is></c>`
	}
	grid := func(rows, merge string) string {
		return gridText(parseGrid(t, "a.xlsx", xlsxWithSheet(t, `<sheetData>`+rows+`</sheetData>`+merge))[0])
	}
	// 被盖住的格子里还有字时不合并，免得把内容藏起来。
	if got := grid(`<row r="1">`+cell("A1", "甲")+`</row><row r="2">`+cell("A2", "乙")+`</row>`, merges("A1:A2")); got != "1|甲\n2|乙\n" {
		t.Errorf("盖住的格子有字时应照常显示：%q", got)
	}
	// 中间没列出来的行不占位置：第 1 到 5 行合并，文件里只有第 1、3、9 行。
	if got := grid(`<row r="1">`+cell("A1", "甲")+cell("B1", "一")+`</row><row r="3">`+cell("B3", "三")+`</row><row r="9">`+cell("B9", "九")+`</row>`, merges("A1:A5")); got != "1|甲<1x2>|一\n3|^|三\n9||九\n" {
		t.Errorf("跨行数应按显示出来的行计：%q", got)
	}
	// 重叠的区域只认先写的那个。
	if got := grid(`<row r="1">`+cell("A1", "甲")+cell("C1", "丙")+`</row><row r="2">`+cell("C2", "丁")+`</row>`, merges("A1:B1", "A1:A2", "B1:B2")); got != "1|甲<2x1>|^|丙\n2|||丁\n" {
		t.Errorf("重叠的区域得到 %q", got)
	}
}
