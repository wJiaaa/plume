package table

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestTableAndSectionComponents(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	clickedRow := -1
	rows := [][2]string{{"plume-ui", "42"}, {"plugin-sdk", "18"}}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(16).Gap(12).Children(func() {
			SectionBlock(c, p, "外观分组", func() {
				SettingRow(c, p, "紧凑密度", "压缩列表行高", func() {
					ui.Text(c, "开启").FontSize(12).TextColor(p.InkMuted)
				})
			})
			Table(c, p, TableSpec{
				Key:      "demo-table",
				Label:    "模块统计表",
				RowCount: len(rows),
				Columns: []TableColumn{
					{Title: "模块", Grow: 1},
					{Title: "文件数", Width: 80, Align: AlignRight, Numeric: true},
				},
				RenderCell: func(row, col int) {
					ui.Text(c, rows[row][col]).FontSize(13).TextColor(p.Ink).SingleLine()
				},
				OnRowClick: func(row int) { clickedRow = row },
			})
		})
	}, 600, 420)
	tester.Frame()

	for _, want := range []string{"外观分组", "紧凑密度", "模块", "plume-ui", "plugin-sdk"} {
		if !tester.HasText(want) {
			t.Fatalf("表格/分组分子组件缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
	if err := tester.Click("plugin-sdk"); err != nil {
		t.Fatalf("点击表格第二行失败：%v", err)
	}
	if clickedRow != 1 {
		t.Fatalf("点击表格第二行应回调 row=1，实际 %d", clickedRow)
	}
}
