package documents

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestODSRowNumbersSurviveBlankRows(t *testing.T) {
	for _, blank := range []int{1, 16, 17, 64, 65, 500, 1_000_000} {
		t.Run(fmt.Sprint(blank), func(t *testing.T) {
			raw := buildTestZip(t, map[string][]byte{"content.xml": []byte(`<office:document-content xmlns:office="o" xmlns:table="t" xmlns:text="x"><office:body><office:spreadsheet><table:table table:name="S">` +
				`<table:table-row><table:table-cell office:value-type="string"><text:p>首行</text:p></table:table-cell></table:table-row>` +
				fmt.Sprintf(`<table:table-row table:number-rows-repeated="%d"><table:table-cell/></table:table-row>`, blank) +
				`<table:table-row><table:table-cell office:value-type="string"><text:p>末行</text:p></table:table-cell></table:table-row>` +
				`<table:table-row table:number-rows-repeated="1048000"><table:table-cell/></table:table-row>` +
				`</table:table></office:spreadsheet></office:body></office:document-content>`)})
			prev, err := ParseBytes(context.Background(), "a.ods", raw)
			if err != nil {
				t.Fatal(err)
			}
			tbl := prev.Tables[0]
			row := slices.IndexFunc(tbl.Rows, func(cells []Cell) bool { return len(cells) > 0 && cells[0].Text == "末行" })
			if row < 0 || tbl.RowNumbers[row] != blank+2 {
				t.Fatalf("空 %d 行后，末行应是第 %d 行，实际行号=%v", blank, blank+2, tbl.RowNumbers)
			}
			if len(tbl.Rows) > 40 || tbl.TruncatedRows {
				t.Fatalf("空行只需少量示意，也不算截断，实际 %d 行，截断=%v", len(tbl.Rows), tbl.TruncatedRows)
			}
		})
	}
}

// 两份样本是同一张虚构的表，分别由 openpyxl 和 LibreOffice 写出，第 30 行和第 130 行各有一格文字。
func TestSheetSamplesKeepRowNumbers(t *testing.T) {
	for _, name := range []string{"openpyxl-table.xlsx", "libreoffice-table.ods"} {
		prev, err := ParseFile(context.Background(), filepath.Join("..", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		tbl := prev.Tables[0]
		for text, want := range map[string]int{"第30行": 30, "第130行": 130} {
			row := slices.IndexFunc(tbl.Rows, func(cells []Cell) bool {
				return slices.ContainsFunc(cells, func(c Cell) bool { return c.Text == text })
			})
			if row < 0 || tbl.RowNumbers[row] != want {
				t.Errorf("%s：%q 应在第 %d 行，实际行号=%v", name, text, want, tbl.RowNumbers)
			}
		}
	}
}
