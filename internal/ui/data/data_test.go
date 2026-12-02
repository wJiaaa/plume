package data

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/theme"
)

func TestDataComponentsCardBadgeDiffTableAndCollapse(t *testing.T) {
	if got := FormatGroupedInt(18085); got != "18,085" {
		t.Fatalf("FormatGroupedInt(18085) = %q, want 18,085", got)
	}
	if got := FormatGroupedInt(-1234567); got != "-1,234,567" {
		t.Fatalf("FormatGroupedInt(-1234567) = %q, want -1,234,567", got)
	}

	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	clickedRow := -1
	rows := [][2]string{{"plume-ui", "42"}, {"plugin-sdk", "18"}}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(16).Gap(12).Children(func() {
			Card(c, p, CardSpec{Key: "demo-card"}, func() {
				Badge(c, p, BadgeSpec{Key: "b-ok", Text: "已完成", Tone: BadgeSuccess, Dot: true})
				DiffStat(c, p, 1280, 42, 12, 4, true, false)
			})
			SectionBlock(c, p, "外观分组", func() {
				SettingRow(c, p, "紧凑密度", "压缩列表行高", func() {
					ui.Text(c, "开启").FontSize(12).TextColor(p.InkMuted)
				})
			})
			Collapse(c, "demo-collapse", true, true, func() {
				ui.Text(c, "折叠区内部文本").FontSize(12).TextColor(p.Ink)
			})
			RevealRows(c, "demo-reveal", 2, true, true, func() {
				ui.Text(c, "渐显行内容").FontSize(12).TextColor(p.Ink)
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
	}, 600, 560)
	tester.Frame()

	for _, want := range []string{"已完成", "+1,280", "−42", "外观分组", "紧凑密度", "折叠区内部文本", "渐显行内容", "模块", "plume-ui", "plugin-sdk"} {
		if !tester.HasText(want) {
			t.Fatalf("数据组件缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
	if err := tester.Click("plugin-sdk"); err != nil {
		t.Fatalf("点击表格第二行失败：%v", err)
	}
	if clickedRow != 1 {
		t.Fatalf("点击表格第二行应回调 row=1，实际 %d", clickedRow)
	}
}
