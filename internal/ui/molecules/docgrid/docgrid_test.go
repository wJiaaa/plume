package docgrid

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

func TestDocGridHeadlessTabsVirtualizationAndFooter(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	st := NewState()

	// 构造 2000 行工作表与第二张 SQLite 表，验证虚拟化不挂载尾行、滚动窗口增量切换、标签切换与统计条文案。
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
			EmptyNoTables: func() string { return "无表" },
			EmptyTable:    func() string { return "空表" },
			RowCountText:  func(n int) string { return fmt.Sprintf("%d 行", n) },
			RowPartialText: func(shown, total int) string {
				return fmt.Sprintf("显示 %d / %d 行", shown, total)
			},
			ReadOnlyBadge: func() string { return "只读预览" },
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			Build(st, spec)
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

	// 竖向滚动到第 1000 行附近，验证 ui.For 虚拟化窗口响应式迁移（挂载中段行、卸载首行）。
	st.VScroll.ScrollTo(0, 1000*RowHeight)
	tester.Frame()
	tester.Frame()
	if !tester.HasExactText("item-1002") {
		t.Fatalf("竖向滚动至 1000 行后应渲染中段行 item-1002，实际=%q", tester.Texts())
	}
	if tester.HasExactText("item-1") {
		t.Fatal("竖向滚动至 1000 行后首行 item-1 应从虚拟窗口卸载")
	}

	// 点击切换到第二张表 users，验证列名与 "{n} 行" 统计条切换
	if err := tester.Click("users"); err != nil {
		t.Fatalf("点击切换表标签失败：%v", err)
	}
	tester.Frame()
	if st.ActiveTab.Peek() != 1 {
		t.Fatalf("预期切换至 ActiveTab=1，实际=%d", st.ActiveTab.Peek())
	}
	for _, want := range []string{"id", "email", "ada@example.com", "1 行"} {
		if !tester.HasText(want) {
			t.Fatalf("切换至 users 表后缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

func TestDocGridEmptyStatesAndZeroStateSafe(t *testing.T) {
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	st := &State{} // 零值 State 应由 Build 安全初始化，不得 panic

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			Build(st, Spec{
				Key: "empty-dg",
				Labels: Labels{
					EmptyNoTables: func() string { return "未找到数据表" },
					ReadOnlyBadge: func() string { return "只读" },
				},
			})
		})
	}, 480, 300)
	tester.Frame()

	for _, want := range []string{"未找到数据表", "只读"} {
		if !tester.HasText(want) {
			t.Fatalf("空文档网格缺少预期文案 %q，实际=%q", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

func TestDocGridDefaultEnglishFallbacksAndCustomLabels(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)

	// 1. 未注入 Labels 且窗口语种为 zh-Hans 时，全部兜底文案均为中性英文，零中文硬编码回流。
	t.Run("default_english_without_labels", func(t *testing.T) {
		st := NewState()
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Build(st, Spec{
					Key: "dg-default-en",
					Tables: []TableData{
						{
							Name:          "Metrics",
							Kind:          "sheet",
							Headers:       []string{"col1"},
							Rows:          [][]Cell{{{Text: "a"}}, {{Text: "b"}}},
							TotalRows:     5,
							TotalCols:     4,
							TruncatedRows: true,
							TruncatedCols: true,
						},
						{
							Name:      "Single",
							Kind:      "table",
							Headers:   []string{"id"},
							Rows:      [][]Cell{{{Text: "1", Numeric: true}}},
							TotalRows: 1,
							TotalCols: 1,
						},
						{
							Name:    "Blank",
							Kind:    "table",
							Headers: []string{"k"},
						},
					},
					TotalTables:     5,
					TruncatedTables: true,
					Reduced:         true,
				})
			})
		}, 680, 320)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.Frame()

		for _, want := range []string{
			"Showing 2 of 5 rows",
			"Showing first 1 of 4 columns",
			"Showing first 3 of 5 tables",
		} {
			if !tt.HasText(want) {
				t.Fatalf("默认英文兜底缺失 %q，实际=%q", want, tt.Texts())
			}
		}
		for _, forbid := range []string{"显示", "仅展示前", "行", "列", "个表"} {
			if tt.HasText(forbid) {
				t.Fatalf("未注入 Labels 时不应渲染中文兜底 %q，实际=%q", forbid, tt.Texts())
			}
		}

		if err := tt.Click("Single"); err != nil {
			t.Fatalf("切换到 Single 表失败：%v", err)
		}
		tt.Frame()
		if !tt.HasText("1 rows") {
			t.Fatalf("非截断表应显示默认英文 '1 rows'，实际=%q", tt.Texts())
		}

		if err := tt.Click("Blank"); err != nil {
			t.Fatalf("切换到 Blank 表失败：%v", err)
		}
		tt.Frame()
		if !tt.HasText("Empty") {
			t.Fatalf("空表应显示默认英文 'Empty'，实际=%q", tt.Texts())
		}
		assertCleanReactive(t, tt)

		emptyTT := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Build(NewState(), Spec{Key: "dg-default-empty-all", Reduced: true})
			})
		}, 480, 240)
		defer emptyTT.Close()
		emptyTT.SetLocale("zh-Hans")
		emptyTT.Frame()
		if !emptyTT.HasText("No sheets or tables found") {
			t.Fatalf("空表集合应显示默认英文兜底，实际=%q", emptyTT.Texts())
		}
		assertCleanReactive(t, emptyTT)
	})

	// 2. 注入自定义中文响应式 Labels 时按注入文案渲染并支持热更新。
	t.Run("injected_chinese_labels", func(t *testing.T) {
		useZH := ui.NewSignal(true)
		st := NewState()
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Build(st, Spec{
					Key: "dg-custom-zh",
					Tables: []TableData{
						{
							Name:          "Sheet1",
							Kind:          "sheet",
							Headers:       []string{"A"},
							Rows:          [][]Cell{{{Text: "x"}}},
							TotalRows:     10,
							TotalCols:     6,
							TruncatedRows: true,
							TruncatedCols: true,
						},
					},
					TotalTables:     4,
					TruncatedTables: true,
					Reduced:         true,
					Labels: Labels{
						RowPartialText: func(shown, total int) string {
							if useZH.Get() {
								return fmt.Sprintf("共显示 %d/%d 行", shown, total)
							}
							return fmt.Sprintf("Custom %d/%d rows", shown, total)
						},
						ColTruncText: func(shown, total int) string {
							if useZH.Get() {
								return fmt.Sprintf("截断列 %d/%d", shown, total)
							}
							return fmt.Sprintf("Cols %d/%d", shown, total)
						},
						TableTruncText: func(shown, total int) string {
							if useZH.Get() {
								return fmt.Sprintf("截断表 %d/%d", shown, total)
							}
							return fmt.Sprintf("Tables %d/%d", shown, total)
						},
						ReadOnlyBadge: func() string {
							if useZH.Get() {
								return "只读视图"
							}
							return "Read-only"
						},
					},
				})
			})
		}, 680, 320)
		defer tt.Close()
		tt.Frame()

		for _, want := range []string{"共显示 1/10 行", "截断列 1/6", "截断表 1/4", "只读视图"} {
			if !tt.HasText(want) {
				t.Fatalf("注入中文 Labels 缺失 %q，实际=%q", want, tt.Texts())
			}
		}

		useZH.Set(false)
		tt.Frame()
		for _, want := range []string{"Custom 1/10 rows", "Cols 1/6", "Tables 1/4", "Read-only"} {
			if !tt.HasText(want) {
				t.Fatalf("切换响应式 Labels 后缺失 %q，实际=%q", want, tt.Texts())
			}
		}
		assertCleanReactive(t, tt)
	})
}

func TestDocGridSearchSelectionCopyAndMergedCols(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	st := NewState()
	var copiedText string

	rows := make([][]Cell, 40)
	rows[0] = []Cell{
		{Text: "2025 Q1 经营报表", MergeCols: 2, MergeRange: "A1:B1"},
		{MergeCovered: true, MergeRange: "A1:B1"},
	}
	for i := 1; i < len(rows); i++ {
		rows[i] = []Cell{
			{Text: fmt.Sprintf("产品-%d", i)},
			{Text: fmt.Sprintf("¥%d.00", i*100), Numeric: true},
		}
	}
	rows[25][0] = Cell{Text: "重点项目-ALPHA"}

	spec := Spec{
		Key: "test-dg-interact",
		Tables: []TableData{
			{
				Name:           "汇总",
				Kind:           "sheet",
				Headers:        []string{"A", "B"},
				ShowRowNumbers: true,
				Rows:           rows,
				TotalRows:      len(rows),
				TotalCols:      2,
			},
		},
		TotalTables: 1,
		Reduced:     true,
		OnCopy: func(text string) {
			copiedText = text
		},
	}

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			Build(st, spec)
		})
	}, 640, 320)
	defer tt.Close()
	tt.Frame()

	// 1. 点击合并单元格 A1:B1，应弹出详情栏展示合并范围与文本，并支持点击复制。
	if err := tt.Click("2025 Q1 经营报表"); err != nil {
		t.Fatalf("点击合并主单元格失败：%v", err)
	}
	tt.Frame()
	if !tt.HasText("A1:B1") || !tt.HasText("Copy") {
		t.Fatalf("选中合并格后详情栏应显示 A1:B1 与 Copy 按钮，texts=%v", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatalf("点击复制按钮失败：%v", err)
	}
	tt.Frame()
	if copiedText != "2025 Q1 经营报表" {
		t.Fatalf("预期复制内容为 '2025 Q1 经营报表'，实际=%q", copiedText)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("复制后应显示 Copied 反馈，texts=%v", tt.Texts())
	}

	// 2. 设置搜索关键词，验证匹配计数与跳转到 26 行（索引 25）的重点项目。
	st.SearchQuery.Set("alpha")
	tt.Frame()
	if !tt.HasText("1/1") {
		t.Fatalf("搜索 alpha 应显示 1/1 匹配计数，texts=%v", tt.Texts())
	}
	if err := tt.Click("Next match"); err != nil {
		t.Fatalf("点击下一个匹配失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := st.SelectedCell.Peek(); got != (CellPos{Row: 25, Col: 0}) {
		t.Fatalf("跳转到匹配后应选中 Row=25 Col=0，实际=%+v", got)
	}
	if !tt.HasText("重点项目-ALPHA") || !tt.HasText("A26") {
		t.Fatalf("跳转后应滚出并展示目标单元格与地址 A26，texts=%v", tt.Texts())
	}

	// 3. 无匹配关键词应显示 No matches。
	st.SearchQuery.Set("not-exists-xyz")
	tt.Frame()
	if !tt.HasText("No matches") {
		t.Fatalf("无匹配搜索应显示 No matches，texts=%v", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestDocGridFindShortcutScopedToGridFocus(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	st := NewState()
	otherQuery := ui.NewSignal("")
	winFindHits := 0

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Shortcut(ui.Cmd, ui.KeyF, func() { winFindHits++ })
			ui.TextInputBase(otherQuery).Key("external-input").Label("External").Style(s.Width(120), s.Height(28))
			Build(st, Spec{
				Key: "scoped-dg",
				Tables: []TableData{
					{
						Name:      "Sheet1",
						Kind:      "sheet",
						Headers:   []string{"A"},
						Rows:      [][]Cell{{{Text: "alpha"}}},
						TotalRows: 1,
						TotalCols: 1,
					},
				},
				TotalTables: 1,
				Reduced:     true,
			})
		})
	}, 720, 320)
	defer tt.Close()
	tt.Frame()

	// 1. 焦点在外部输入框时，Cmd+F 必须落到外层窗口查找仲裁，不被 docgrid 劫持。
	if err := tt.Focus("External"); err != nil {
		t.Fatalf("focus external input: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if winFindHits != 1 {
		t.Fatalf("焦点在网格外时 Cmd+F 应触发外层查找 1 次，实际=%d", winFindHits)
	}

	// 2. 焦点进入 docgrid 标签按钮后，Cmd+F 应聚焦网格搜索框且不触发外层查找。
	if err := tt.Focus("Sheet1"); err != nil {
		t.Fatalf("focus docgrid tab: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if winFindHits != 1 {
		t.Fatalf("焦点在网格内时 Cmd+F 不应穿透触发外层查找，实际=%d", winFindHits)
	}
	tt.Type("alpha")
	tt.Frame()
	if st.SearchQuery.Peek() != "alpha" {
		t.Fatalf("网格内按 Cmd+F 后键入应写入表内搜索框，实际=%q", st.SearchQuery.Peek())
	}

	// 3. 点击网格单元格后焦点切回网格，Cmd+F 仍由网格作用域接管。
	st.SearchQuery.Set("")
	if err := tt.Focus("External"); err != nil {
		t.Fatalf("refocus external input: %v", err)
	}
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("click docgrid cell: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if winFindHits != 1 {
		t.Fatalf("点击单元格后 Cmd+F 不应穿透触发外层查找，实际=%d", winFindHits)
	}
	tt.Type("a")
	tt.Frame()
	if st.SearchQuery.Peek() != "a" {
		t.Fatalf("点击单元格后按 Cmd+F 应聚焦表内搜索框，实际=%q", st.SearchQuery.Peek())
	}
	assertCleanReactive(t, tt)
}
