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

func TestSettingRowWrapsOnNarrowWidthAndStaysSingleLineWide(t *testing.T) {
	p := theme.Compute(true, ui.Hex("#339cff"), 0.5)
	build := func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(12).Children(func() {
			SectionBlock(c, p, "清理旧会话", func() {
				SettingRow(c, p, "按最后更新时间清理", "永久删除早于所选时间段的会话及其消息，操作不可撤销", func() {
					ui.Row(c).Wrap().Gap(6).Children(func() {
						for _, label := range []string{"清理 90 天前", "清理 30 天前", "清理 7 天前"} {
							ui.ButtonBase(c).Height(28).Padding(0, 10).Label(label).Children(func() {
								ui.Text(c, label).FontSize(12).TextColor(p.Ink).SingleLine()
							})
						}
					})
				})
			})
		})
	}

	// 宽容器：标题与右侧按钮组保持同一行。
	wide := ui.NewTester(build, 680, 320)
	wide.Frame()
	wideTitle, ok1 := wide.Find("按最后更新时间清理")
	wideBtn, ok2 := wide.Find("清理 90 天前")
	if !ok1 || !ok2 {
		t.Fatalf("宽容器缺少预期元素：ok1=%v ok2=%v", ok1, ok2)
	}
	if wideBtn.X < wideTitle.X+wideTitle.W-1 {
		t.Fatalf("宽容器下按钮组应位于标题右侧同行：title=%+v btn=%+v", wideTitle, wideBtn)
	}

	// 窄容器：左侧文案保留完整宽度（不被压成竖条），按钮组自动换到下一行且不出右边界。
	narrow := ui.NewTester(build, 360, 360)
	narrow.Frame()
	narrowTitle, ok1 := narrow.Find("按最后更新时间清理")
	narrowDetail, okD := narrow.Find("永久删除早于所选时间段的会话及其消息，操作不可撤销")
	narrowBtn1, ok2 := narrow.Find("清理 90 天前")
	narrowBtn3, ok3 := narrow.Find("清理 7 天前")
	if !ok1 || !okD || !ok2 || !ok3 {
		t.Fatalf("窄容器缺少预期元素：ok1=%v okD=%v ok2=%v ok3=%v", ok1, okD, ok2, ok3)
	}
	if narrowTitle.W < 100 || narrowDetail.W < 200 {
		t.Fatalf("窄容器下左侧标题/说明不得被挤成竖排：title=%+v detail=%+v", narrowTitle, narrowDetail)
	}
	if narrowBtn1.Y < narrowDetail.Y+narrowDetail.H-1 {
		t.Fatalf("窄容器下按钮组应换至说明下方避免挤压：detail=%+v btn=%+v", narrowDetail, narrowBtn1)
	}
	if narrowBtn3.X+narrowBtn3.W > 360-12+1 {
		t.Fatalf("窄容器下右侧按钮不得溢出卡片右边界：btn3=%+v", narrowBtn3)
	}
}
