package doctext

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf16"
)

func buildZipFixture(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFoldCJKRadicalsPreservesFullwidthPunctuation(t *testing.T) {
	// U+2F00 ⼀ (Kangxi radical) -> 一，但全角括号（）与全角逗号，绝不能被整段 NFKC 改写。
	in := "⼀个测试（保留全角，不改写）"
	got := FoldCJKRadicals(in)
	want := "一个测试（保留全角，不改写）"
	if got != want {
		t.Fatalf("FoldCJKRadicals(%q) = %q, want %q", in, got, want)
	}
}

func TestPDFExtractionFlateCMapAndScanDetection(t *testing.T) {
	// 1. FlateDecode + ToUnicode CMap（含康熙部首 U+2F00）逐页抽取。
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	_, _ = zw.Write([]byte("BT /F1 12 Tf <00010002> Tj T* (Hello Plume) Tj ET"))
	_ = zw.Close()

	cmap := "beginbfchar\n<0001> <2F00>\n<0002> <6D4B>\nendbfchar"
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	pdf.WriteString("1 0 obj << /Type /Pages /Kids [2 0 R] /Count 1 >> endobj\n")
	pdf.WriteString("2 0 obj << /Type /Page /Parent 1 0 R /Resources << /Font << /F1 3 0 R >> >> /Contents 5 0 R >> endobj\n")
	pdf.WriteString("3 0 obj << /Type /Font /ToUnicode 4 0 R >> endobj\n")
	pdf.WriteString("4 0 obj << >> stream\n" + cmap + "\nendstream endobj\n")
	pdf.WriteString("5 0 obj << /Filter /FlateDecode >> stream\n")
	pdf.Write(compressed.Bytes())
	pdf.WriteString("\nendstream endobj\n%%EOF\n")

	res, err := ExtractBytes("report.pdf", pdf.Bytes())
	if err != nil || res == nil {
		t.Fatalf("PDF 抽字失败：res=%+v err=%v", res, err)
	}
	if res.ImageOnly || res.PageCount != 1 {
		t.Fatalf("应识别为非扫描单页 PDF：%+v", res)
	}
	if !strings.Contains(res.Text, "## 第 1 页") || !strings.Contains(res.Text, "一测") || !strings.Contains(res.Text, "Hello Plume") {
		t.Fatalf("PDF 抽取内容不匹配：%q", res.Text)
	}

	// 2. 无文字层扫描件 PDF 应返回 ImageOnly=true（区别于不支持格式的 nil）。
	scanPDF := []byte("%PDF-1.4\n1 0 obj << /Type /Pages /Kids [2 0 R] /Count 1 >> endobj\n" +
		"2 0 obj << /Type /Page /Parent 1 0 R /Contents 3 0 R >> endobj\n" +
		"3 0 obj << >> stream\nq 100 0 0 100 0 0 cm /Im0 Do Q\nendstream endobj\n%%EOF\n")
	scanRes, err := ExtractBytes("scan.pdf", scanPDF)
	if err != nil || scanRes == nil || !scanRes.ImageOnly {
		t.Fatalf("纯图扫描 PDF 应返回 ImageOnly=true：res=%+v err=%v", scanRes, err)
	}

	// 3. 旧式 OLE .doc 返回 (nil, nil) 表示不支持。
	if unsup, err := ExtractBytes("legacy.doc", []byte("dummy")); err != nil || unsup != nil {
		t.Fatalf("旧式 .doc 应返回 (nil, nil)：res=%+v err=%v", unsup, err)
	}
}

func TestODFExtractionAndODSColumnAlignment(t *testing.T) {
	// ODT（含页眉 + 正文）
	odt := buildZipFixture(t, map[string][]byte{
		"styles.xml":  []byte(`<office:document-styles><style:header><text:p>文档页眉</text:p></style:header></office:document-styles>`),
		"content.xml": []byte(`<office:document-content><office:body><text:p>第一段正文</text:p></office:body></office:document-content>`),
	})
	odtRes, err := ExtractBytes("memo.odt", odt)
	if err != nil || odtRes == nil || !strings.Contains(odtRes.Text, "文档页眉") || !strings.Contains(odtRes.Text, "第一段正文") {
		t.Fatalf("ODT 抽取异常：res=%+v err=%v", odtRes, err)
	}

	// ODP（按页含备注）
	odp := buildZipFixture(t, map[string][]byte{
		"content.xml": []byte(`<office:document-content><draw:page><text:p>幻灯片标题</text:p><presentation:notes><text:p>讲稿提示</text:p></presentation:notes></draw:page></office:document-content>`),
	})
	odpRes, err := ExtractBytes("slides.odp", odp)
	if err != nil || odpRes == nil || !strings.Contains(odpRes.Text, "## 第 1 页") || !strings.Contains(odpRes.Text, "（备注）讲稿提示") {
		t.Fatalf("ODP 抽取异常：res=%+v err=%v", odpRes, err)
	}

	// ODS：行中 25 个重复空列必须保留列对齐，行尾 1024 个空列必须丢弃不膨胀。
	ods := buildZipFixture(t, map[string][]byte{
		"content.xml": []byte(`<office:document-content><office:body><office:spreadsheet>` +
			`<table:table table:name="对齐表">` +
			`<table:table-row>` +
			`<table:table-cell><text:p>首列</text:p></table:table-cell>` +
			`<table:table-cell table:number-columns-repeated="25"/>` +
			`<table:table-cell><text:p>第27列</text:p></table:table-cell>` +
			`<table:table-cell table:number-columns-repeated="1024"/>` +
			`</table:table-row>` +
			`</table:table></office:spreadsheet></office:body></office:document-content>`),
	})
	odsRes, err := ExtractBytes("align.ods", ods)
	if err != nil || odsRes == nil {
		t.Fatalf("ODS 抽取失败：res=%+v err=%v", odsRes, err)
	}
	wantRow := ",Z,AA\n1,首列" + strings.Repeat(",", 26) + "第27列"
	if !strings.HasPrefix(odsRes.Text, "## 对齐表\n行,A,B,") || !strings.Contains(odsRes.Text, wantRow) {
		t.Fatalf("ODS 列对齐不符：\ngot:  %q\nwant contains: %q", odsRes.Text, wantRow)
	}
	if strings.HasSuffix(strings.TrimSpace(odsRes.Text), ",") {
		t.Fatalf("ODS 行尾重复空列不应输出尾逗号：%q", odsRes.Text)
	}
}

func TestDOCXPPTXXLSXXLSBODTZIPExtraction(t *testing.T) {
	// DOCX（含页眉页脚）
	docx := buildZipFixture(t, map[string][]byte{
		"word/header1.xml":  []byte(`<w:hdr><w:p><w:r><w:t>页眉标题</w:t></w:r></w:p></w:hdr>`),
		"word/document.xml": []byte(`<w:document><w:body><w:p><w:r><w:t>正文内容 &amp; 验证</w:t></w:r></w:p></w:body></w:document>`),
		"word/footer1.xml":  []byte(`<w:ftr><w:p><w:r><w:t>页脚落款</w:t></w:r></w:p></w:ftr>`),
	})
	dRes, err := ExtractBytes("spec.docx", docx)
	if err != nil || dRes == nil || !strings.Contains(dRes.Text, "页眉标题") || !strings.Contains(dRes.Text, "正文内容 & 验证") || !strings.Contains(dRes.Text, "页脚落款") {
		t.Fatalf("DOCX 抽取异常：res=%+v err=%v", dRes, err)
	}

	// PPTX（按页含备注）
	pptx := buildZipFixture(t, map[string][]byte{
		"ppt/slides/slide1.xml":           []byte(`<p:sld><a:p><a:r><a:t>第一页要点</a:t></a:r></a:p></p:sld>`),
		"ppt/notesSlides/notesSlide1.xml": []byte(`<p:notes><a:p><a:r><a:t>演讲人备注</a:t></a:r></a:p></p:notes>`),
	})
	pRes, err := ExtractBytes("deck.pptx", pptx)
	if err != nil || pRes == nil || !strings.Contains(pRes.Text, "## 第 1 页") || !strings.Contains(pRes.Text, "（备注）演讲人备注") {
		t.Fatalf("PPTX 抽取异常：res=%+v err=%v", pRes, err)
	}

	// XLSX（共享字符串 + CSV）
	xlsx := buildZipFixture(t, map[string][]byte{
		"xl/sharedStrings.xml":       []byte(`<sst><si><t>名称</t></si><si><t>数值</t></si><si><t>Plume</t></si></sst>`),
		"xl/workbook.xml":            []byte(`<workbook><sheets><sheet name="指标表" r:id="rId1"/></sheets></workbook>`),
		"xl/_rels/workbook.xml.rels": []byte(`<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`),
		"xl/worksheets/sheet1.xml":   []byte(`<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row><row><c r="A2" t="s"><v>2</v></c><c r="B2"><v>42</v></c></row></sheetData></worksheet>`),
	})
	xRes, err := ExtractBytes("metrics.xlsx", xlsx)
	if err != nil || xRes == nil || !strings.Contains(xRes.Text, "## 指标表\n行,A,B\n1,名称,数值\n2,Plume,42") {
		t.Fatalf("XLSX 抽取异常：res=%+v err=%v", xRes, err)
	}

	// XLSB（BIFF12 二进制工作簿）
	encodeWide := func(s string) []byte {
		u16 := utf16.Encode([]rune(s))
		b := make([]byte, 4+len(u16)*2)
		binary.LittleEndian.PutUint32(b[:4], uint32(len(u16)))
		for i, v := range u16 {
			binary.LittleEndian.PutUint16(b[4+2*i:], v)
		}
		return b
	}
	makeRec := func(id uint32, payload []byte) []byte {
		var out []byte
		if id < 0x80 {
			out = append(out, byte(id))
		} else {
			out = append(out, byte((id&0x7F)|0x80), byte(id>>7))
		}
		l := uint32(len(payload))
		for {
			b := byte(l & 0x7F)
			l >>= 7
			if l > 0 {
				b |= 0x80
			}
			out = append(out, b)
			if l == 0 {
				break
			}
		}
		return append(out, payload...)
	}
	sst := makeRec(0x0013, append([]byte{0}, encodeWide("二进制表头")...))
	var cellIsst [12]byte
	binary.LittleEndian.PutUint32(cellIsst[0:4], 0)
	binary.LittleEndian.PutUint32(cellIsst[8:12], 0)
	var cellRK [12]byte
	binary.LittleEndian.PutUint32(cellRK[0:4], 1)
	binary.LittleEndian.PutUint32(cellRK[8:12], uint32(12345<<2)|0x03) // 整数 ÷ 100 = 123.45
	sheetBin := append(makeRec(0x0000, make([]byte, 4)), makeRec(0x0007, cellIsst[:])...)
	sheetBin = append(sheetBin, makeRec(0x0002, cellRK[:])...)
	xlsb := buildZipFixture(t, map[string][]byte{
		"xl/sharedStrings.bin":     sst,
		"xl/worksheets/sheet1.bin": sheetBin,
	})
	bRes, err := ExtractBytes("bin.xlsb", xlsb)
	if err != nil || bRes == nil || !strings.Contains(bRes.Text, "二进制表头") || !strings.Contains(bRes.Text, "123.45") {
		t.Fatalf("XLSB 抽取异常：res=%+v err=%v", bRes, err)
	}

	// ZIP 清单（不解压正文）
	zRes, err := ExtractBytes("bundle.zip", buildZipFixture(t, map[string][]byte{
		"a.txt": []byte("12345"),
		"b.bin": make([]byte, 2048),
	}))
	if err != nil || zRes == nil || !strings.Contains(zRes.Text, "共 2 个文件") || !strings.Contains(zRes.Text, "a.txt") {
		t.Fatalf("ZIP 清单异常：res=%+v err=%v", zRes, err)
	}
}

func TestDoctextSecurityAndBudgetRegressions(t *testing.T) {
	// 1. TidyText 清洗 Unicode Tags、Bidi 覆盖符与非法 C0 控制字符。
	dirty := "hello\U000E0041\U000E0042\u202Eevil\u2066\x07world"
	got := TidyText(dirty)
	if got != "helloevilworld" {
		t.Fatalf("TidyText 未清洗不可见控制/注入符：got=%q", got)
	}

	// 2. parseExcelColIndex 限制最大列数为 16384，阻断 ZZZZZZ1 OOM 炸弹。
	if c := parseExcelColIndex("ZZZZZZ1"); c != -1 {
		t.Fatalf("超限列引用应返回 -1，实际=%d", c)
	}
	if c := parseExcelColIndex("XFD1"); c != 16383 {
		t.Fatalf("合法最大列 XFD1 应返回 16383，实际=%d", c)
	}

	// 3. XLSB wide string 长度溢出保护（0x80000001*2 不得溢出为小正数）。
	badWide := []byte{0x01, 0x00, 0x00, 0x80, 'a', 0, 'b', 0}
	if s, n := ReadXLWideString(badWide); s != "" || n != 0 {
		t.Fatalf("畸形 XLSB 宽字符串长度应被安全拒绝：s=%q n=%d", s, n)
	}

	// 4. ExtractBytes 超过 MaxDocumentBytes 直接拒绝。
	if _, err := ExtractBytes("huge.pdf", make([]byte, MaxDocumentBytes+1)); err == nil {
		t.Fatal("超过 MaxDocumentBytes 的原始字节应返回错误")
	}

	// 5. PDF Flate 流末尾恰为 0x0a 时绝不被 TrimRight 误裁损坏解压。
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	_, _ = zw.Write([]byte("BT /F1 12 Tf (FlateTailOK) Tj ET"))
	_ = zw.Close()
	streamBytes := append(compressed.Bytes(), '\n')
	pdfRaw := fmt.Sprintf("%%PDF-1.4\n1 0 obj << /Type /Pages /Kids [2 0 R] /Count 1 >> endobj\n"+
		"2 0 obj << /Type /Page /Parent 1 0 R /Contents 3 0 R >> endobj\n"+
		"3 0 obj << /Filter /FlateDecode >> stream\n%sendstream\nendobj\n", string(streamBytes))
	res, err := ExtractBytes("tail.pdf", []byte(pdfRaw))
	if err != nil || res == nil || !strings.Contains(res.Text, "FlateTailOK") {
		t.Fatalf("PDF 含单 EOL 的 Flate 流应完整解压：res=%+v err=%v", res, err)
	}

	// 6. XLSX 稀疏矩阵（大量 XFD1 极端列号）不得触发百 GB 级切片内存放大，且正常提取内容。
	var sheetXML strings.Builder
	sheetXML.WriteString(`<?xml version="1.0"?><worksheet><sheetData>`)
	for r := 1; r <= 2000; r++ {
		fmt.Fprintf(&sheetXML, `<row r="%d"><c r="A%d" t="inlineStr"><is><t>r%d</t></is></c><c r="XFD%d"><v>1</v></c></row>`, r, r, r, r)
	}
	sheetXML.WriteString(`</sheetData></worksheet>`)
	csvOut := parseXLSXSheetCSV([]byte(sheetXML.String()), nil, nil)
	if !strings.Contains(csvOut, "r1") || len(csvOut) > maxSheetOutputChars*2 {
		t.Fatalf("XLSX 稀疏矩阵应紧凑有界抽字，len=%d", len(csvOut))
	}
}

func TestBIFF12PrimitivesContract(t *testing.T) {
	// 1. ReadBIFF12VarInt：覆盖 1..4 字节编码、边界值、截断与超 maxBytes 拒绝。
	varIntCases := []struct {
		name     string
		in       []byte
		maxBytes int
		wantVal  uint32
		wantN    int
	}{
		{"one_byte_zero", []byte{0x00}, 2, 0, 1},
		{"one_byte_max", []byte{0x7F, 0x01}, 2, 0x7F, 1},
		{"two_bytes", []byte{0x80, 0x01}, 2, 0x80, 2},
		{"two_bytes_max", []byte{0xFF, 0x7F}, 2, 0x3FFF, 2},
		{"three_bytes", []byte{0x80, 0x80, 0x01}, 4, 0x4000, 3},
		{"four_bytes_max", []byte{0xFF, 0xFF, 0xFF, 0x7F}, 4, 0x0FFFFFFF, 4},
		{"exceed_max_2_bytes", []byte{0x80, 0x80, 0x01}, 2, 0, 0},
		{"exceed_max_4_bytes", []byte{0x80, 0x80, 0x80, 0x80, 0x01}, 4, 0, 0},
		{"truncated_continuation", []byte{0x80}, 4, 0, 0},
		{"empty_slice", nil, 4, 0, 0},
		{"zero_max_bytes", []byte{0x01}, 0, 0, 0},
	}
	for _, tc := range varIntCases {
		t.Run("varint_"+tc.name, func(t *testing.T) {
			val, n := ReadBIFF12VarInt(tc.in, tc.maxBytes)
			if val != tc.wantVal || n != tc.wantN {
				t.Fatalf("ReadBIFF12VarInt(%x, %d) = (%d, %d), want (%d, %d)", tc.in, tc.maxBytes, val, n, tc.wantVal, tc.wantN)
			}
		})
	}

	// 2. ReadXLWideString：空串、ASCII+中文+代理对、不足 4 字节、载荷截断、溢出保护。
	encodeWide := func(s string) []byte {
		u16 := utf16.Encode([]rune(s))
		b := make([]byte, 4+len(u16)*2)
		binary.LittleEndian.PutUint32(b[:4], uint32(len(u16)))
		for i, v := range u16 {
			binary.LittleEndian.PutUint16(b[4+2*i:], v)
		}
		return b
	}
	if s, n := ReadXLWideString([]byte{0, 0, 0, 0, 0xFF}); s != "" || n != 4 {
		t.Fatalf("empty XLWideString = (%q, %d), want (\"\", 4)", s, n)
	}
	sample := "Hi中文😀"
	wideBytes := encodeWide(sample)
	if s, n := ReadXLWideString(append(wideBytes, 0xAA)); s != sample || n != len(wideBytes) {
		t.Fatalf("UTF-16LE XLWideString = (%q, %d), want (%q, %d)", s, n, sample, len(wideBytes))
	}
	if s, n := ReadXLWideString([]byte{1, 0, 0}); s != "" || n != 0 {
		t.Fatalf("short header = (%q, %d), want (\"\", 0)", s, n)
	}
	if s, n := ReadXLWideString(wideBytes[:len(wideBytes)-1]); s != "" || n != 0 {
		t.Fatalf("truncated payload = (%q, %d), want (\"\", 0)", s, n)
	}
	if s, n := ReadXLWideString([]byte{0x01, 0x00, 0x00, 0x80, 'a', 0}); s != "" || n != 0 {
		t.Fatalf("overflow cch = (%q, %d), want (\"\", 0)", s, n)
	}

	// 3. DecodeRKNumber：4 种编码标志位（整数/整数÷100/IEEE754 浮点/浮点÷100）。
	floatRK := func(f float64, div100 bool) uint32 {
		rk := uint32(math.Float64bits(f)>>32) & 0xFFFFFFFC
		if div100 {
			rk |= 0x01
		}
		return rk
	}
	intRK := func(v int32, div100 bool) uint32 {
		rk := (uint32(v) << 2) | 0x02
		if div100 {
			rk |= 0x01
		}
		return rk
	}
	rkCases := []struct {
		name string
		rk   uint32
		want float64
	}{
		{"int_pos", intRK(42, false), 42},
		{"int_neg", intRK(-123, false), -123},
		{"int_div100", intRK(12345, true), 123.45},
		{"int_neg_div100", intRK(-50, true), -0.5},
		{"float_direct", floatRK(3.5, false), 3.5},
		{"float_div100", floatRK(250.0, true), 2.5},
	}
	for _, tc := range rkCases {
		t.Run("rk_"+tc.name, func(t *testing.T) {
			got := DecodeRKNumber(tc.rk)
			if math.Abs(got-tc.want) > 1e-12 {
				t.Fatalf("DecodeRKNumber(0x%08x) = %v, want %v", tc.rk, got, tc.want)
			}
		})
	}
}

func TestOOXMLSkipsPhoneticRubyDeletedAndFallbackBlocks(t *testing.T) {
	// 1. XLSX sharedStrings 与 inlineStr 内的 <rPh> 假名/注音必须跳过。
	xlsx := buildZipFixture(t, map[string][]byte{
		"xl/workbook.xml":            []byte(`<workbook><sheets><sheet name="数据" r:id="rId1"/></sheets></workbook>`),
		"xl/_rels/workbook.xml.rels": []byte(`<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`),
		"xl/sharedStrings.xml":       []byte(`<sst><si><t>東京</t><rPh sb="0" eb="2"><t>トウキョウ</t></rPh></si></sst>`),
		"xl/worksheets/sheet1.xml": []byte(`<worksheet><sheetData><row r="1">` +
			`<c r="A1" t="s"><v>0</v></c>` +
			`<c r="B1" t="inlineStr"><is><t>大阪</t><rPh sb="0" eb="2"><t>オオサカ</t></rPh></is></c>` +
			`</row></sheetData></worksheet>`),
	})
	xRes, err := ExtractBytes("ruby.xlsx", xlsx)
	if err != nil || xRes == nil {
		t.Fatalf("XLSX 抽取失败：res=%+v err=%v", xRes, err)
	}
	if !strings.Contains(xRes.Text, "東京,大阪") || strings.Contains(xRes.Text, "トウキョウ") || strings.Contains(xRes.Text, "オオサカ") {
		t.Fatalf("XLSX 不应将 <rPh> 注音混入正文：%q", xRes.Text)
	}

	// 2. DOCX <w:del> 修订删除块与 <mc:Fallback> 兼容回退块必须跳过，仅保留有效正文与 <mc:Choice>。
	docx := buildZipFixture(t, map[string][]byte{
		"word/document.xml": []byte(`<w:document><w:body><w:p>` +
			`<w:r><w:t>保留正文</w:t></w:r>` +
			`<w:del><w:r><w:t>已删除草稿</w:t></w:r></w:del>` +
			`<mc:AlternateContent>` +
			`<mc:Choice><w:r><w:t>新版内容</w:t></w:r></mc:Choice>` +
			`<mc:Fallback><w:r><w:t>旧版回退副本</w:t></w:r></mc:Fallback>` +
			`</mc:AlternateContent>` +
			`</w:p></w:body></w:document>`),
	})
	dRes, err := ExtractBytes("tracked.docx", docx)
	if err != nil || dRes == nil {
		t.Fatalf("DOCX 抽取失败：res=%+v err=%v", dRes, err)
	}
	if !strings.Contains(dRes.Text, "保留正文") || !strings.Contains(dRes.Text, "新版内容") {
		t.Fatalf("DOCX 丢失正常正文或 Choice：%q", dRes.Text)
	}
	if strings.Contains(dRes.Text, "已删除草稿") || strings.Contains(dRes.Text, "旧版回退副本") {
		t.Fatalf("DOCX 泄漏了 <w:del> 或 <mc:Fallback> 文本：%q", dRes.Text)
	}
}
