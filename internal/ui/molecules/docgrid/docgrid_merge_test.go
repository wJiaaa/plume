package docgrid

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// mergedTable 的第一行跨两列，A2:A3 和 C2:D4 跨行，后者还跨列。
func mergedTable() TableData {
	covered := Cell{MergeCovered: true}
	return TableData{
		Name: "台账", Kind: "sheet", Headers: []string{"A", "B", "C", "D"}, ShowRowNumbers: true, TotalRows: 5, TotalCols: 4,
		RowNumbers: []int{1, 2, 3, 4, 5},
		Rows: [][]Cell{
			{{Text: "上半年", MergeCols: 2}, covered, {Text: "备注"}, {Text: "合计", Numeric: true}},
			{{Text: "研发", MergeRows: 2, MergeRange: "A2:A3"}, {Text: "一月"}, {Text: "待核对", MergeCols: 2, MergeRows: 3, MergeRange: "C2:D4"}, covered},
			{covered, {Text: "二月"}, covered, covered},
			{{Text: "市场"}, {Text: "三月"}, covered, covered},
			{{Text: "行政"}, {Text: "四月"}, {Text: "无"}, {Text: "30", Numeric: true}},
		},
	}
}

func TestRowLineSkipsUnfinishedMergedBlocks(t *testing.T) {
	tbl := mergedTable()
	widths := []float32{100, 90, 80, 70}
	parts := collectRowSpans(tbl.Rows)
	const left = RowNumColWidth
	for row, want := range [][]lineSegment{
		nil,
		{{x: 0, width: left}, {x: left + 100, width: 90}},
		{{x: 0, width: left + 190}},
		nil,
		nil,
	} {
		got, broken := rowLineSegments(parts, tbl, row, widths)
		if broken != (want != nil) || !slices.Equal(got, want) {
			t.Errorf("第 %d 行的横线得到 %v（断开=%v），应为 %v", row+1, got, broken, want)
		}
	}
}

func TestDocGridDrawsRowSpansAsOneBlock(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	st := NewState()
	tbl := mergedTable()
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			Build(st, Spec{Key: "span", Tables: []TableData{tbl}, TotalTables: 1, Reduced: true})
		})
	}, 640, 320)
	defer tt.Close()
	tt.Frame()

	first, ok := tt.Find("一月")
	if !ok {
		t.Fatal("没找到第 2 行")
	}
	rowY := func(row int) float32 { return first.Y + first.H/2 + float32(row-2)*RowHeight }
	widths := ComputeColumnWidths(tbl.Headers, tbl.Rows)
	colX := func(col int) float32 {
		x := RowNumColWidth
		for _, w := range widths[:col] {
			x += w
		}
		return x + widths[col]/2
	}

	// 三行合并的文字落在正中一行，点块里任何一行选中的都是左上角那格。
	if note, ok := tt.Find("待核对"); !ok || note.Y+note.H/2 < rowY(3)-2 || note.Y+note.H/2 > rowY(3)+2 {
		t.Errorf("三行合并的文字应在第 3 行居中，实际 %+v，第 3 行中线 %v", note, rowY(3))
	}
	for _, tc := range []struct {
		row, col int
		want     CellPos
	}{{3, 0, CellPos{1, 0}}, {4, 3, CellPos{1, 2}}, {4, 0, CellPos{3, 0}}, {5, 2, CellPos{4, 2}}} {
		tt.ClickAt(ui.Point{X: colX(tc.col), Y: rowY(tc.row)})
		tt.Frame()
		if got := st.SelectedCell.Peek(); got != tc.want {
			t.Errorf("点第 %d 行第 %d 列应选中 %+v，实际 %+v", tc.row, tc.col+1, tc.want, got)
		}
	}
	if !tt.HasText("C5") {
		t.Errorf("详情栏应显示选中的地址，实际 %q", tt.Texts())
	}

	// 合并块中间不能有横线穿过，旁边没合并的格子照常有线。
	st.SelectedCell.Set(CellPos{Row: -1, Col: -1})
	tt.Frame()
	img := tt.Image()
	scale := float32(img.Bounds().Dx()) / 640
	at := func(x, y float32) [3]uint8 {
		c := img.RGBAAt(int(x*scale), int(y*scale))
		return [3]uint8{c.R, c.G, c.B}
	}
	blockX, plainX := colX(0)-widths[0]/2+4, colX(1)+20
	blank := at(blockX, rowY(2))
	lineRows := func(x float32, row int) (rows []float32) {
		for y := rowY(row); y < rowY(row+1); y++ {
			if at(x, y) != blank {
				rows = append(rows, y-rowY(row))
			}
		}
		return rows
	}
	if got := lineRows(blockX, 2); len(got) != 0 {
		t.Errorf("合并块里不该有横线，实际在 %v", got)
	}
	if broken, whole := lineRows(plainX, 2), lineRows(plainX, 1); len(whole) != 1 || !slices.Equal(broken, whole) {
		t.Errorf("断开的横线应和整行的横线一样高低：断开 %v，整行 %v", broken, whole)
	}
	assertCleanReactive(t, tt)
}
