package docgrid

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestVisibleRangeVirtualization(t *testing.T) {
	s, e := VisibleRange(0, 280, RowHeight, 2000, VirtualOverscan)
	if s != 0 || e > 40 || e < 10 {
		t.Fatalf("expected small initial window, got [%d, %d)", s, e)
	}
	s2, e2 := VisibleRange(1000*RowHeight, 280, RowHeight, 2000, VirtualOverscan)
	if s2 < 990 || s2 > 1000 || e2 <= 1010 || e2 > 1030 {
		t.Fatalf("expected mid-table window around row 1000, got [%d, %d)", s2, e2)
	}
}

func TestDocGridHeadlessTabsVirtualizationAndFooter(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	st := &State{}

	// 构造 2000 行工作表与第二张 SQLite 表，验证虚拟化不挂载尾行、标签切换与统计条文案。
	rows := make([][]Cell, 2000)
	for i := range rows {
		rows[i] = []Cell{
			{Text: fmt.Sprintf("item-%d", i+1)},
			{Text: fmt.Sprintf("%d", (i+1)*100), Numeric: true},
		}
	}
	spec := Spec{
		Key: "test-dg",
		Tables: []TableData{
			{
				Name:           "营收表",
				Kind:           "sheet",
				Headers:        []string{"A", "B"},
				ShowRowNumbers: true,
				Rows:           rows,
				TotalRows:      2500,
				TotalCols:      2,
				TruncatedRows:  true,
			},
			{
				Name:           "users",
				Kind:           "table",
				Headers:        []string{"id", "email"},
				ShowRowNumbers: true,
				Rows: [][]Cell{
					{{Text: "1", Numeric: true}, {Text: "ada@example.com"}},
				},
				TotalRows: 1,
				TotalCols: 2,
			},
		},
		TotalTables: 2,
		Reduced:     true,
		Labels: Labels{
			EmptyNoTables: "无表",
			EmptyTable:    "空表",
			RowCountText:  func(n int) string { return fmt.Sprintf("%d 行", n) },
			RowPartialText: func(shown, total int) string {
				return fmt.Sprintf("显示 %d / %d 行", shown, total)
			},
			ReadOnlyBadge: "只读预览",
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			Build(c, p, st, spec)
		})
	}, 640, 360)
	tester.Frame()

	for _, want := range []string{"营收表", "users", "A", "B", "item-1", "100", "显示 2000 / 2500 行", "只读预览"} {
		if !tester.HasText(want) {
			t.Fatalf("docgrid 缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
	// 虚拟化窗口不应把第 1999 行渲染到首屏 DOM 中
	if tester.HasText("item-1999") {
		t.Fatal("docgrid 虚拟化失败：首屏不应渲染第 1999 行")
	}

	// 验证数字单元格右对齐（第 2 列右对齐坐标应大于第 1 列左对齐起点）
	textRect, ok1 := tester.Find("item-1")
	numRect, ok2 := tester.Find("100")
	if !ok1 || !ok2 {
		t.Fatalf("找不到首行单元格：ok1=%v ok2=%v", ok1, ok2)
	}
	if numRect.X <= textRect.X+40 {
		t.Fatalf("数字列未正确排在右侧对齐：text=%+v num=%+v", textRect, numRect)
	}

	// 点击切换到第二张表 users，验证列名与 "{n} 行" 统计条切换
	if err := tester.Click("users"); err != nil {
		t.Fatalf("点击切换表标签失败：%v", err)
	}
	if st.ActiveTab != 1 {
		t.Fatalf("预期切换至 ActiveTab=1，实际=%d", st.ActiveTab)
	}
	for _, want := range []string{"id", "email", "ada@example.com", "1 行"} {
		if !tester.HasText(want) {
			t.Fatalf("切换至 users 表后缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
}
