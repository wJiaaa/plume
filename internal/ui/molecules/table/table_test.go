package table

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 (Untracked): %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch (StaticEffects): %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在视图/绑定内非法信号写 (OwnedWrites): %v", ow)
	}
}

func TestTableAndSectionComponents(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	clickedRow := -1
	rows := [][2]string{{"plume-ui", "42"}, {"plugin-sdk", "18"}}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			SectionBlock(func() string { return "外观分组" }, nil, func() {
				SettingRow(nil, func() string { return "紧凑密度" }, func() string { return "压缩列表行高" }, func() {
					ui.Text("开启").Style(s.FontSize(12), s.TextColor(p.InkMuted))
				})
			})
			Table(TableSpec{
				Key:      "demo-table",
				Label:    "模块统计表",
				RowCount: func() int { return len(rows) },
				Columns: []TableColumn{
					{Title: "模块", Grow: 1},
					{Title: "文件数", Width: 80, Align: AlignRight, Numeric: true},
				},
				RenderCell: func(row, col int) {
					ui.Text(rows[row][col]).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true))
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
	assertCleanReactive(t, tester)
}

func TestTableReactiveRowsAndHorizontalScrollThumb(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	rowsSig := ui.NewSignalFunc([][2]string{
		{"alpha", "100"},
		{"beta", "200"},
	}, nil)
	scrollSt := ui.NewScrollState()

	var wrapEl ui.Element
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			wrapEl = Table(TableSpec{
				Key:       "reactive-table",
				Label:     "响应式宽表",
				RowCount:  func() int { return len(rowsSig.Get()) },
				EmptyText: "暂无记录",
				Compact:   true,
				Reduced:   true,
				Scroll:    scrollSt,
				Columns: []TableColumn{
					{Title: "名称", Width: 260},
					{Title: "数值", Width: 260, Align: AlignRight, Numeric: true},
				},
				RenderCell: func(row, col int) {
					cur := rowsSig.Peek()
					if row < len(cur) {
						ui.Text(cur[row][col]).Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true))
					}
				},
			})
		})
	}, 320, 260)
	tester.Frame()

	if !tester.HasText("alpha") || !tester.HasText("beta") {
		t.Fatalf("初始表格缺少数据行，实际=%q", tester.Texts())
	}
	if maxX := ui.Untrack(scrollSt.MaxX); maxX <= 10 {
		t.Fatalf("宽表在 320px 视口下应存在横向溢出，实际 MaxX=%.1f", maxX)
	}

	// 悬停表格宿主后拖动底部横滚滑块，应推动 ScrollState.X 增长。
	tblRect, ok := tester.Find("alpha")
	if !ok {
		t.Fatal("未找到首行单元格")
	}
	tester.MoveTo(ui.Point{X: tblRect.X + 10, Y: tblRect.Y + 4})
	tester.Frame()

	wrapRect := wrapEl.Bounds()
	startPt := ui.Point{X: wrapRect.X + 20, Y: wrapRect.Y + wrapRect.H - 4}
	endPt := ui.Point{X: startPt.X + 80, Y: startPt.Y}
	tester.Press(startPt, 0)
	tester.MoveTo(endPt)
	tester.Release(endPt)
	tester.Frame()
	if gotX := ui.Untrack(scrollSt.X); gotX <= 10 {
		t.Fatalf("拖拽 HorizontalScrollThumb 后 ScrollState.X 应正向滚动，实际 %.1f", gotX)
	}

	// 动态清空与重新填充行：验证 ui.Show 空态与 ui.For 增量更新。
	rowsSig.Set(nil)
	tester.Frame()
	if !tester.HasText("暂无记录") || tester.HasText("alpha") {
		t.Fatalf("清空数据后应切换至空态，实际=%q", tester.Texts())
	}
	rowsSig.Set([][2]string{{fmt.Sprintf("gamma-%d", 3), "300"}})
	tester.Frame()
	if !tester.HasText("gamma-3") || tester.HasText("暂无记录") {
		t.Fatalf("重新填充数据后应展示新行，实际=%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestSettingRowWrapsOnNarrowWidthAndStaysSingleLineWide(t *testing.T) {
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	build := func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			SectionBlock(func() string { return "清理旧会话" }, nil, func() {
				SettingRow(nil, func() string { return "按最后更新时间清理" }, func() string { return "永久删除早于所选时间段的会话及其消息，操作不可撤销" }, func() {
					ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
						for _, label := range []string{"清理 90 天前", "清理 30 天前", "清理 7 天前"} {
							ui.ButtonBase().Style(s.Height(28), s.Padding(0, 10)).Label(label).Children(func() {
								ui.Text(label).Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true))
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
	assertCleanReactive(t, wide)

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
	assertCleanReactive(t, narrow)
}

// TestSettingRowCentersTitleWithoutDetail 锁住说明为空时不留空行：标题要和右侧控件同一条中线，说明出现后再让位。
func TestSettingRowCentersTitleWithoutDetail(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	detail := ui.NewSignal("")
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			SettingRow(icons.Folder, func() string { return "模型" }, detail.Get, func() {
				ui.Box().Style(s.Width(120), s.Height(32)).Label("选模型").Role(ui.RoleButton)
			})
		})
	}, 520, 160)
	tester.Frame()
	centers := func() (title, control float32) {
		titleBox, okTitle := tester.Find("模型")
		controlBox, okControl := tester.Find("选模型")
		if !okTitle || !okControl {
			t.Fatalf("设置行缺少标题或控件：title=%v control=%v", okTitle, okControl)
		}
		return float32(titleBox.Y + titleBox.H/2), float32(controlBox.Y + controlBox.H/2)
	}
	title, control := centers()
	if diff := title - control; diff > 1.5 || diff < -1.5 {
		t.Fatalf("说明为空时标题应与控件同一条中线：标题 %.1f，控件 %.1f", title, control)
	}

	detail.Set("这个模型已经不可用")
	tester.Frame()
	if !tester.HasText("这个模型已经不可用") {
		t.Fatal("说明有内容后应显示出来")
	}
	if title, control = centers(); title >= control {
		t.Fatalf("有说明时标题应在控件中线上方：标题 %.1f，控件 %.1f", title, control)
	}
	assertCleanReactive(t, tester)
}

func TestSectionHeaderReactiveTitleAndOptionalAction(t *testing.T) {
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	titleSig := ui.NewSignal("用户记忆")
	clicked := false

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			SectionHeader(titleSig.Get, func() {
				ui.ButtonBase().Label("清空全部").OnClick(func() { clicked = true }).Children(func() {
					ui.Text("清空全部").Style(s.FontSize(12), s.TextColor(p.Ink))
				})
			})
		})
	}, 480, 120)
	tester.Frame()

	if !tester.HasText("用户记忆") || !tester.HasText("清空全部") {
		t.Fatalf("SectionHeader 应渲染标题与右侧操作：texts=%v", tester.Texts())
	}
	titleSig.Set("项目记忆")
	tester.Frame()
	if !tester.HasText("项目记忆") || tester.HasText("用户记忆") {
		t.Fatalf("SectionHeader 标题应响应式更新：texts=%v", tester.Texts())
	}
	if err := tester.Click("清空全部"); err != nil {
		t.Fatalf("点击 SectionHeader 右侧操作失败：%v", err)
	}
	if !clicked {
		t.Fatal("点击 SectionHeader 右侧操作应触发回调")
	}
	assertCleanReactive(t, tester)
}

func TestTableRowReorderAndDeleteClickUsesLiveIndex(t *testing.T) {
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
			Key:      "reorder-table",
			Label:    "Reorder Table",
			RowCount: func() int { return len(rowsSig.Get()) },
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

func TestTableSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	openSig := ui.NewSignal(false)
	rowCountSig := ui.NewSignal(2)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(420), s.Gap(8)).Children(func() {
			// 1. EnvironmentSplitRowSpec: Open 动态 + nil
			EnvironmentSplitRow(EnvironmentSplitRowSpec{
				Key:         "env-spec-dyn",
				Icon:        icons.Folder,
				Title:       "编辑器",
				Open:        openSig.Get,
				OnClick:     func() {},
				OnMenuClick: func() {},
			})
			EnvironmentSplitRow(EnvironmentSplitRowSpec{
				Key:         "env-spec-nil",
				Icon:        icons.Folder,
				Title:       "默认行",
				OnMenuClick: func() {},
			})
			// 2. TableSpec: RowCount 动态（含 0 行边界）+ nil
			Table(TableSpec{
				Key:      "tbl-spec-dyn",
				RowCount: rowCountSig.Get,
				Columns:  []TableColumn{{Title: "名称", Grow: 1}},
				RenderCell: func(rowIdx, _ int) {
					ui.Text(fmt.Sprintf("行-%d", rowIdx))
				},
			})
			Table(TableSpec{
				Key:        "tbl-spec-nil",
				Columns:    []TableColumn{{Title: "空表", Grow: 1}},
				RenderCell: func(int, int) {},
			})
		})
	}, 460, 320)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("行-0") || !tt.HasText("行-1") {
		t.Fatalf("TableSpec 初始 2 行未渲染: %v", tt.Texts())
	}

	openSig.Set(true)
	rowCountSig.Set(0)
	tt.Frame()
	if tt.HasText("行-0") || tt.HasText("行-1") {
		t.Fatalf("RowCount 热更新为 0 后不应残留行内容: %v", tt.Texts())
	}

	openSig.Set(false)
	rowCountSig.Set(1)
	tt.Frame()
	if !tt.HasText("行-0") {
		t.Fatalf("RowCount 恢复为 1 后应渲染首行 0: %v", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestSectionBlockAndSettingRowReactiveUpdates(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	secTitle := ui.NewSignal("外观")
	rowTitle := ui.NewSignal("对比度")
	rowDetail := ui.NewSignal("调整界面层次对比度")
	actionClicked := false

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(420), s.Gap(8)).Children(func() {
			SectionBlock(secTitle.Get, func() {
				ui.ButtonBase().Label("重置").OnClick(func() { actionClicked = true }).Children(func() {
					ui.Text("重置").Style(s.FontSize(12), s.TextColor(pal.Ink))
				})
			}, func() {
				SettingRow(icons.Folder, rowTitle.Get, rowDetail.Get, func() {
					ui.Text("50%").Style(s.FontSize(12), s.TextColor(pal.InkMuted))
				})
				SettingRow(nil, func() string { return "无图标项" }, nil, nil)
			})
			SectionBlock(nil, nil, func() {
				SettingRow(nil, func() string { return "无标题分组项" }, nil, nil)
			})
		})
	}, 460, 320)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{"外观", "重置", "对比度", "调整界面层次对比度", "无图标项", "无标题分组项"} {
		if !tt.HasText(want) {
			t.Fatalf("初始渲染缺失 %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("重置"); err != nil || !actionClicked {
		t.Fatalf("点击分组头右侧操作失败: err=%v clicked=%v", err, actionClicked)
	}

	secTitle.Set("Appearance")
	rowTitle.Set("Contrast")
	rowDetail.Set("Adjust interface contrast")
	tt.Frame()

	for _, want := range []string{"Appearance", "Contrast", "Adjust interface contrast"} {
		if !tt.HasText(want) {
			t.Fatalf("热更新后缺失 %q: %v", want, tt.Texts())
		}
	}
	assertCleanReactive(t, tt)
}
