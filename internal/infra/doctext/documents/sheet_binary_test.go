package documents

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"plume/internal/infra/doctext"
)

// gridText 把一张表写成「行号|格|格」的文本；合并的起始格后面带 <跨列x跨行>，被盖住的格写成 ^。
func gridText(tbl GridTable) string {
	var out strings.Builder
	for i, row := range tbl.Rows {
		line := fmt.Sprint(tbl.RowNumbers[i])
		for _, c := range row {
			line += "|" + c.Text
			if c.MergeCols > 1 || c.MergeRows > 1 {
				line += fmt.Sprintf("<%dx%d>", max(1, c.MergeCols), max(1, c.MergeRows))
			}
			if c.MergeCovered {
				line += "^"
			}
		}
		out.WriteString(strings.TrimRight(line, "|") + "\n")
	}
	return out.String()
}

func parseGrid(t *testing.T, name string, raw []byte) []GridTable {
	t.Helper()
	prev, err := ParseBytes(context.Background(), name, raw)
	if err != nil {
		t.Fatal(err)
	}
	return prev.Tables
}

// 三份样本是同一张虚构的表，由 openpyxl 写出、LibreOffice 转存；openpyxl 不算公式，所以只有它显示公式原文。
func TestSheetSamplesShowDatesMergesAndFormulas(t *testing.T) {
	for name, amounts := range map[string][4]string{
		"openpyxl-table.xlsx":   {"=C2*D2", "=C3*D3", "=C4*D4", "=SUM(E2:E4)"},
		"libreoffice-table.xls": {"200", "600", "200", "1000"},
		"libreoffice-table.ods": {"200", "600", "200", "1000"},
	} {
		prev, err := ParseFile(context.Background(), filepath.Join("..", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		want := "1|部门|日期|数量|单价|金额\n2|研发<1x2>|2026-03-02|2|100|" + amounts[0] + "\n3|^|2026-03-03|3|200|" + amounts[1] +
			"\n4|市场|2026-03-04|4|50|" + amounts[2] + "\n5|||||" + amounts[3] + "\n"
		if got := gridText(prev.Tables[0]); !strings.HasPrefix(got, want) || !strings.Contains(got, "\n130|第130行\n") {
			t.Errorf("%s 得到\n%s应以此开头\n%s", name, got, want)
		}
		if name == "libreoffice-table.xls" {
			continue // 旧 .xls 不给模型抽字
		}
		res, err := doctext.Extract(filepath.Join("..", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		wantText := "## 台账\n行,A,B,C,D,E\n1,部门,日期,数量,单价,金额\n2,研发,2026-03-02,2,100," + amounts[0] + "\n3,,2026-03-03,3,200," + amounts[1] +
			"\n4,市场,2026-03-04,4,50," + amounts[2] + "\n5,,,,," + amounts[3] + "\n30,第30行\n130,第130行"
		if res.Text != wantText {
			t.Errorf("%s 给模型的文字得到\n%s\n应为\n%s", name, res.Text, wantText)
		}
	}
}

func biff12Record(id uint32, fields ...any) []byte {
	var body []byte
	for _, f := range fields {
		switch v := f.(type) {
		case string:
			units := utf16.Encode([]rune(v))
			body = binary.LittleEndian.AppendUint32(body, uint32(len(units)))
			for _, u := range units {
				body = binary.LittleEndian.AppendUint16(body, u)
			}
		case int:
			body = binary.LittleEndian.AppendUint32(body, uint32(v))
		case uint16:
			body = binary.LittleEndian.AppendUint16(body, v)
		case byte:
			body = append(body, v)
		case float64:
			body = binary.LittleEndian.AppendUint64(body, math.Float64bits(v))
		}
	}
	var out []byte
	for _, n := range []uint32{id, uint32(len(body))} {
		for n >= 0x80 {
			out = append(out, byte(n)|0x80)
			n >>= 7
		}
		out = append(out, byte(n))
	}
	return append(out, body...)
}

// buildXLSBSample 拼一份最小的 XLSB：两张表的标签顺序和文件序号相反，第一张有日期、错误值和合并。
// 拼出的文件用 LibreOffice 打开核对过，内容与断言一致。
func buildXLSBSample(t *testing.T, date1904 bool) []byte {
	t.Helper()
	join := func(records ...[]byte) []byte {
		var out []byte
		for _, r := range records {
			out = append(out, r...)
		}
		return out
	}
	flags := 0
	if date1904 {
		flags = 1
	}
	xf := func(format uint16) []byte {
		return biff12Record(47, uint16(0), format, uint16(0), uint16(0), uint16(0), byte(0), byte(0), uint16(0), uint16(0))
	}
	row := func(n int) []byte { return biff12Record(0, n, 0, uint16(300), byte(0), byte(0), byte(0), 0) }
	const rels = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	const relType = `http://schemas.openxmlformats.org/officeDocument/2006/relationships/`
	const binType = `application/vnd.ms-excel.`
	return buildTestZip(t, map[string][]byte{
		"[Content_Types].xml": []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="bin" ContentType="` + binType + `sheet.binary.macroEnabled.main"/>` +
			`<Override PartName="/xl/worksheets/sheet1.bin" ContentType="` + binType + `worksheet"/>` +
			`<Override PartName="/xl/worksheets/sheet2.bin" ContentType="` + binType + `worksheet"/>` +
			`<Override PartName="/xl/styles.bin" ContentType="` + binType + `styles"/></Types>`),
		"_rels/.rels": []byte(rels + `<Relationship Id="rId1" Type="` + relType + `officeDocument" Target="xl/workbook.bin"/></Relationships>`),
		"xl/_rels/workbook.bin.rels": []byte(rels + `<Relationship Id="rId1" Type="` + relType + `worksheet" Target="worksheets/sheet1.bin"/>` +
			`<Relationship Id="rId2" Type="` + relType + `worksheet" Target="worksheets/sheet2.bin"/>` +
			`<Relationship Id="rId3" Type="` + relType + `styles" Target="styles.bin"/></Relationships>`),
		"xl/workbook.bin": join(biff12Record(131), biff12Record(153, flags, 0, ""), biff12Record(143),
			biff12Record(156, 0, 2, "rId2", "销售"), biff12Record(156, 0, 1, "rId1", "库存"), biff12Record(144), biff12Record(132)),
		"xl/styles.bin": join(biff12Record(278), biff12Record(615, 1), biff12Record(44, uint16(164), `yyyy"年"m"月"d"日"`), biff12Record(616),
			biff12Record(626, 1), xf(9), biff12Record(627), // 这一段是命名样式，不能算进单元格样式
			biff12Record(617, 3), xf(0), xf(14), xf(164), biff12Record(618), biff12Record(279)),
		"xl/worksheets/sheet1.bin": join(biff12Record(129), biff12Record(145), row(0), biff12Record(6, 0, 0, "库存表"), biff12Record(146), biff12Record(130)),
		"xl/worksheets/sheet2.bin": join(biff12Record(129), biff12Record(145),
			row(0), biff12Record(6, 0, 0, "销售表"),
			row(4), biff12Record(6, 0, 0, "日期"), biff12Record(5, 1, 1, 46083.0), biff12Record(2, 2, 2, 46084<<2|2), biff12Record(5, 3, 0, 20261231000123.0),
			row(5), biff12Record(3, 1, 0, byte(0x07)), biff12Record(4, 2, 0, byte(1)),
			biff12Record(146), biff12Record(177, 2), biff12Record(176, 0, 0, 0, 3), biff12Record(176, 4, 5, 0, 0), biff12Record(178), biff12Record(130)),
	})
}

func TestXLSBFollowsWorkbookOrderDatesAndMerges(t *testing.T) {
	raw := buildXLSBSample(t, false)
	tables := parseGrid(t, "a.xlsb", raw)
	if len(tables) != 2 || tables[0].Name != "销售" || tables[1].Name != "库存" {
		t.Fatalf("表名应按标签顺序：%+v", tables)
	}
	if got, want := gridText(tables[0]), "1|销售表<4x1>|^|^|^\n5|日期<1x2>|2026-03-02|2026年3月3日|20261231000123\n6|^|#DIV/0!|TRUE\n"; got != want {
		t.Errorf("销售表得到\n%s应为\n%s", got, want)
	}
	if got := gridText(tables[1]); got != "1|库存表\n" {
		t.Errorf("库存表得到 %q", got)
	}
	res, err := doctext.ExtractBytes("a.xlsb", raw)
	if err != nil {
		t.Fatal(err)
	}
	want := "## 销售\n行,A,B,C,D\n1,销售表\n5,日期,2026-03-02,2026年3月3日,20261231000123\n6,,#DIV/0!,TRUE\n\n## 库存\n行,A\n1,库存表"
	if res.Text != want {
		t.Errorf("给模型的文字得到\n%s\n应为\n%s", res.Text, want)
	}

	if got := gridText(parseGrid(t, "a.xlsb", buildXLSBSample(t, true))[0]); !strings.Contains(got, "|2030-03-03|") {
		t.Errorf("1904 日期基准的工作簿应晚 1462 天：\n%s", got)
	}
}
