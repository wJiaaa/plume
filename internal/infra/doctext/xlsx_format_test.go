package doctext

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestExcelStyleBookDateNumberPercentAndCurrency(t *testing.T) {
	stylesXML := []byte(`<?xml version="1.0"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <numFmts count="5">
    <numFmt numFmtId="164" formatCode="yyyy/mm/dd hh:mm"/>
    <numFmt numFmtId="165" formatCode="[$¥-804]#,##0.00"/>
    <numFmt numFmtId="166" formatCode="0.0%"/>
    <numFmt numFmtId="167" formatCode="[$-zh-CN]yyyy&quot;年&quot;m&quot;月&quot;d&quot;日&quot;"/>
    <numFmt numFmtId="168" formatCode="#,##0.00;(#,##0.00);&quot;-&quot;"/>
  </numFmts>
  <cellStyleXfs count="1"><xf numFmtId="999"/></cellStyleXfs>
  <cellXfs count="8">
    <xf numFmtId="0"/>
    <xf numFmtId="14"/>
    <xf numFmtId="164"/>
    <xf numFmtId="165"/>
    <xf numFmtId="166"/>
    <xf numFmtId="167"/>
    <xf numFmtId="168"/>
    <xf numFmtId="46"/>
  </cellXfs>
</styleSheet>`)

	book := ParseExcelStyleBook(stylesXML, false)
	cases := []struct {
		name     string
		styleIdx int
		raw      string
		wantText string
		wantNum  bool
	}{
		{"general_int", 0, "42", "42", true},
		{"builtin_date_14", 1, "45678", "2025-01-21", false},
		{"custom_datetime", 2, "45678.6041666667", "2025/01/21 14:30", false},
		{"currency_rmb", 3, "12345.6", "¥12,345.60", true},
		{"percent", 4, "0.125", "12.5%", true},
		{"chinese_date", 5, "45678", "2025年1月21日", false},
		{"neg_parens", 6, "-9876.5", "(9,876.50)", true},
		{"zero_dash", 6, "0", "-", true},
		{"elapsed_hours", 7, "1.5", "36:00:00", false},
	}
	for _, tc := range cases {
		got, isNum := book.FormatNumber(tc.styleIdx, tc.raw)
		if got != tc.wantText || isNum != tc.wantNum {
			t.Errorf("%s: got=(%q, num=%v), want=(%q, num=%v)", tc.name, got, isNum, tc.wantText, tc.wantNum)
		}
	}

	sciStyles := []byte(`<?xml version="1.0"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <numFmts count="1">
    <numFmt numFmtId="169" formatCode="0.000E-00"/>
  </numFmts>
  <cellXfs count="3">
    <xf numFmtId="11"/>
    <xf numFmtId="48"/>
    <xf numFmtId="169"/>
  </cellXfs>
</styleSheet>`)
	sciBook := ParseExcelStyleBook(sciStyles, false)
	for _, tc := range []struct {
		name     string
		styleIdx int
		raw      string
		want     string
	}{
		{"builtin_11_sci", 0, "1234.5", "1.23E+03"},
		{"builtin_48_sci", 1, "1234.5", "1.2E+03"},
		{"custom_neg_exp_sci", 2, "0.012345", "1.235E-02"},
	} {
		got, isNum := sciBook.FormatNumber(tc.styleIdx, tc.raw)
		if got != tc.want || !isNum {
			t.Errorf("%s: got=(%q, num=%v), want=(%q, num=true)", tc.name, got, isNum, tc.want)
		}
	}

	// 验证 Mac 1904 日期系统基准：序列号 1 对应 1904-01-02。
	book1904 := ParseExcelStyleBook(stylesXML, true)
	if got, isNum := book1904.FormatNumber(1, "1"); got != "1904-01-02" || isNum {
		t.Fatalf("1904 日期系统解析异常：got=(%q, num=%v)", got, isNum)
	}
}

func TestExtractXLSXUsesStyleFormatting(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	add("xl/workbook.xml", `<?xml version="1.0"?><workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="财务" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	add("xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`)
	add("xl/sharedStrings.xml", `<?xml version="1.0"?><sst><si><t>日期</t></si><si><t>毛利率</t></si></sst>`)
	add("xl/styles.xml", `<?xml version="1.0"?><styleSheet><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="10"/></cellXfs></styleSheet>`)
	add("xl/worksheets/sheet1.xml", `<?xml version="1.0"?><worksheet><sheetData>
		<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
		<row r="2"><c r="A2" s="1"><v>45678</v></c><c r="B2" s="2"><v>0.256</v></c></row>
	</sheetData></worksheet>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	res, err := ExtractBytes("finance.xlsx", buf.Bytes())
	if err != nil || res == nil {
		t.Fatalf("ExtractBytes xlsx failed: res=%v err=%v", res, err)
	}
	if !strings.Contains(res.Text, "2025-01-21") || !strings.Contains(res.Text, "25.60%") {
		t.Fatalf("AI 抽字应保留格式化日期与百分比，实际=\n%s", res.Text)
	}
}
