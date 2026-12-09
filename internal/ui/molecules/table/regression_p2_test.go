package table

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestP2TableRowReorderAndDeleteClickUsesLiveIndex(t *testing.T) {
	type item struct {
		id    string
		label string
	}
	rowsSig := ui.NewSignalFunc([]item{
		{id: "a", label: "RowA"},
		{id: "b", label: "RowB"},
		{id: "c", label: "RowC"},
	}, nil)
	clicked := -1
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		Table(TableSpec{
			Key:          "reorder-table",
			Label:        "Reorder Table",
			RowCountFunc: func() int { return len(rowsSig.Get()) },
			RowKey: func(row int) string {
				cur := rowsSig.Get()
				if row >= 0 && row < len(cur) {
					return cur[row].id
				}
				return ""
			},
			Columns: []TableColumn{{Title: "Name", Grow: 1}},
			RenderCell: func(row, _ int) {
				cur := rowsSig.Peek()
				if row < len(cur) {
					ui.Text(cur[row].label).Style(s.FontSize(13), s.TextColor(p.Ink))
				}
			},
			OnRowClick: func(row int) { clicked = row },
		})
	}, 400, 260)
	defer tt.Close()
	tt.Frame()

	// 删除首行 RowA 并反转剩余顺序（RowC -> idx 0, RowB -> idx 1）。
	rowsSig.Set([]item{
		{id: "c", label: "RowC"},
		{id: "b", label: "RowB"},
	})
	tt.Frame()

	if err := tt.Click("RowC"); err != nil {
		t.Fatalf("click RowC failed: %v", err)
	}
	if clicked != 0 {
		t.Fatalf("after reorder, clicking RowC should report live index 0, got %d", clicked)
	}
	if err := tt.Click("RowB"); err != nil {
		t.Fatalf("click RowB failed: %v", err)
	}
	if clicked != 1 {
		t.Fatalf("after reorder, clicking RowB should report live index 1, got %d", clicked)
	}
	assertCleanReactive(t, tt)
}
