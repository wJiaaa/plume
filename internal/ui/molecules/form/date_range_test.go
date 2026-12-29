// date_range_test.go 验证通用 DateRangePicker 的解析边界与快捷预设交互。
package form

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func chineseTestCalendarLabels() DateRangeCalendarLabels {
	return DateRangeCalendarLabels{
		OpenCalendar:    "打开日历：{label}",
		Placeholder:     "请选择",
		PrevMonth:       "上个月",
		NextMonth:       "下个月",
		PrevYear:        "上一年",
		NextYear:        "下一年",
		Today:           "今天",
		Clear:           "清空",
		YearSuffix:      "年",
		YearMonthFormat: "{year}年{month}",
		Months:          [12]string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
		Weekdays:        [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"},
	}
}

func TestParseDateRangeAndPickerPresets(t *testing.T) {
	s, e, ok := ParseDateRange("2026-01-01", "2026-01-03")
	if !ok || e <= s {
		t.Fatalf("合法日期区间解析失败：s=%d e=%d ok=%v", s, e, ok)
	}
	if _, _, ok := ParseDateRange("2026-02-10", "2026-02-01"); ok {
		t.Fatal("结束日期早于开始日期应判为非法")
	}
	if _, _, ok := ParseDateRange("bad", "2026-02-01"); ok {
		t.Fatal("非法格式应返回 false")
	}

	fixedNow := time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local)
	for _, dark := range []bool{false, true} {
		startVal := ui.NewSignal("")
		endVal := ui.NewSignal("")
		onChangeCount := 0
		tester := ui.NewTesterWith(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12)).Children(func() {
				DateRangePicker(DateRangeSpec{
					Key:        "dr-test",
					Start:      startVal,
					End:        endVal,
					StartLabel: func() string { return "开始日期" },
					EndLabel:   func() string { return "结束日期" },
					ErrorText:  func() string { return "区间非法示例" },
					OnChange:   func() { onChangeCount++ },
					Presets:    []DateRangePreset{{Key: "7d", Label: func() string { return "近 7 天" }, Days: 7}},
				})
			})
		}, 420, 200, ui.TesterOptions{Now: fixedNow})
		tester.SetDark(dark)
		tester.Frame()
		if !tester.HasText("区间非法示例") {
			t.Fatalf("dark=%v 应展示内联错误提示", dark)
		}
		if err := tester.Click("近 7 天"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		wantStart := fixedNow.AddDate(0, 0, -6).Format("2006-01-02")
		wantEnd := fixedNow.Format("2006-01-02")
		if startVal.Peek() != wantStart || endVal.Peek() != wantEnd || onChangeCount != 1 {
			t.Fatalf("dark=%v 点击近 7 天预设应填充 7 天闭区间并触发 OnChange：start=%q(want %q) end=%q(want %q) changes=%d",
				dark, startVal.Peek(), wantStart, endVal.Peek(), wantEnd, onChangeCount)
		}
		assertNoReactiveIssues(t, tester)
	}
}

func TestDateRangePickerCalendarSelectionAndEscape(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local)
	dStart := time.Date(fixedNow.Year(), fixedNow.Month(), 5, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	dEnd := time.Date(fixedNow.Year(), fixedNow.Month(), 12, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	dEarly := time.Date(fixedNow.Year(), fixedNow.Month(), 2, 0, 0, 0, 0, time.Local).Format("2006-01-02")

	startVal := ui.NewSignal("")
	endVal := ui.NewSignal("")
	open := ui.NewSignal(false)
	changes := 0
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
			DateRangePicker(DateRangeSpec{
				Key:            "dr-cal",
				Start:          startVal,
				End:            endVal,
				StartLabel:     func() string { return "开始日期" },
				EndLabel:       func() string { return "结束日期" },
				CalendarLabels: chineseTestCalendarLabels,
				Open:           open,
				OnChange:       func() { changes++ },
			})
		})
	}, 520, 480, ui.TesterOptions{Now: fixedNow})
	tester.SetDark(true)
	tester.Frame()
	tester.Frame()

	// 1. 点击开始日期日历触发钮打开弹层，依次点选起止日期自动完成区间并收起弹层。
	if err := tester.Click("打开日历：开始日期"); err != nil {
		t.Fatalf("点击日历触发钮失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if !open.Peek() {
		t.Fatal("点击日历触发钮后应打开日历弹层")
	}

	if err := tester.Click(dStart); err != nil {
		t.Fatalf("点选开始日期 %s 失败：%v", dStart, err)
	}
	tester.Frame()
	if startVal.Peek() != dStart || !open.Peek() {
		t.Fatalf("点选开始日期后应写入 start 并保持弹层打开等待选结束：start=%q open=%v", startVal.Peek(), open.Peek())
	}

	if err := tester.Click(dEnd); err != nil {
		t.Fatalf("点选结束日期 %s 失败：%v", dEnd, err)
	}
	tester.Frame()
	if endVal.Peek() != dEnd || open.Peek() {
		t.Fatalf("点选结束日期后应写入 end 并自动收起弹层：end=%q open=%v", endVal.Peek(), open.Peek())
	}
	if changes != 2 {
		t.Fatalf("两次点选应触发 2 次 OnChange，got=%d", changes)
	}

	// 2. 点击结束日期日历触发钮并选择早于开始日期的天，应自动互换为合法闭区间。
	if err := tester.Click("打开日历：结束日期"); err != nil {
		t.Fatalf("打开结束日历失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if !open.Peek() {
		t.Fatal("点击结束日历触发钮后应打开弹层")
	}
	if err := tester.Click(dEarly); err != nil {
		t.Fatalf("反序点选日期 %s 失败：%v", dEarly, err)
	}
	tester.Frame()
	if startVal.Peek() != dEarly || endVal.Peek() != dStart || open.Peek() {
		t.Fatalf("反序选结束日期应自动互换并收起：start=%q(want %q) end=%q(want %q) open=%v",
			startVal.Peek(), dEarly, endVal.Peek(), dStart, open.Peek())
	}

	// 3. 再次打开日历，测试槽位 Tab、月份网格切换、清空与 Escape 关闭。
	if err := tester.Click("打开日历：开始日期"); err != nil {
		t.Fatalf("再次打开日历失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if err := tester.Click("2026年6月"); err != nil {
		t.Fatalf("点击年月标题展开月份网格失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("5月"); err != nil {
		t.Fatalf("点击 5月 切回日视图失败：%v", err)
	}
	tester.Frame()
	if !tester.HasText("2026年5月") {
		t.Fatalf("点选 5月 后标题应切至 2026年5月，texts=%q", tester.Texts())
	}
	if err := tester.Click("结束日期"); err != nil {
		t.Fatalf("点击结束日期槽位 Tab 失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("清空"); err != nil {
		t.Fatalf("点击清空失败：%v", err)
	}
	tester.Frame()
	if startVal.Peek() != "" || endVal.Peek() != "" {
		t.Fatalf("点击清空后起止日期应为空：start=%q end=%q", startVal.Peek(), endVal.Peek())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if open.Peek() {
		t.Fatal("按 Escape 应关闭日历弹层")
	}
	assertNoReactiveIssues(t, tester)
}

func TestDateRangePickerDefaultEnglishAndReactiveCalendarLabels(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local)

	// 1. 未注入 CalendarLabels 且窗口语种为 zh-Hans 时，必须输出纯中性英文，严禁内部 zh 嗅探。
	t.Run("default_english_no_zh_sniffing", func(t *testing.T) {
		open := ui.NewSignal(false)
		tester := ui.NewTesterWith(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
				DateRangePicker(DateRangeSpec{
					Key:   "dr-default-en",
					Start: ui.NewSignal(""),
					End:   ui.NewSignal(""),
					Open:  open,
				})
			})
		}, 520, 480, ui.TesterOptions{Now: fixedNow})
		defer tester.Close()
		tester.SetLocale("zh-Hans")
		tester.Frame()
		tester.Frame()

		if err := tester.Click("Open calendar: Start (YYYY-MM-DD)"); err != nil {
			t.Fatalf("未注入 CalendarLabels 时触发按钮应使用默认英文文案：%v", err)
		}
		tester.Frame()
		tester.Frame()
		if !open.Peek() {
			t.Fatal("点击默认英文触发按钮后应打开日历弹层")
		}
		for _, want := range []string{"Select", "Jun 2026", "Sun", "Mon", "Today", "Clear"} {
			if !tester.HasText(want) {
				t.Fatalf("日历默认英文兜底缺失 %q，实际=%q", want, tester.Texts())
			}
		}
		hasPrevMonth, hasNextMonth := false, false
		for _, n := range tester.AccessAll() {
			if n.Name == "Previous month" {
				hasPrevMonth = true
			}
			if n.Name == "Next month" {
				hasNextMonth = true
			}
			for _, forbid := range []string{"打开日历", "请选择", "上个月", "下个月", "今天", "清空", "周日"} {
				if strings.Contains(n.Name, forbid) {
					t.Fatalf("未注入 CalendarLabels 时无障碍树不应残留中文 %q：%q", forbid, n.Name)
				}
			}
		}
		if !hasPrevMonth || !hasNextMonth {
			t.Fatalf("缺少默认英文上下月按钮无障碍名称：prev=%v next=%v", hasPrevMonth, hasNextMonth)
		}

		// 展开月份网格并核验默认英文年份与月份简称。
		if err := tester.Click("Jun 2026"); err != nil {
			t.Fatalf("点击 Jun 2026 展开月份网格失败：%v", err)
		}
		tester.Frame()
		for _, want := range []string{"2026", "Jan", "May", "Dec"} {
			if !tester.HasText(want) {
				t.Fatalf("月份网格默认英文兜底缺失 %q，实际=%q", want, tester.Texts())
			}
		}
		if tester.HasText("2026年") || tester.HasText("5月") {
			t.Fatalf("未注入 CalendarLabels 时月份网格不应出现中文：%q", tester.Texts())
		}
		assertNoReactiveIssues(t, tester)
	})

	// 2. 注入响应式 CalendarLabels 后，支持中性英文与中文之间零重建切换。
	t.Run("reactive_calendar_labels_switch", func(t *testing.T) {
		useZH := ui.NewSignal(false)
		open := ui.NewSignal(false)
		tester := ui.NewTesterWith(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
				DateRangePicker(DateRangeSpec{
					Key:   "dr-reactive-lbl",
					Start: ui.NewSignal(""),
					End:   ui.NewSignal(""),
					StartLabel: func() string {
						if useZH.Get() {
							return "开始日期"
						}
						return "Start date"
					},
					EndLabel: func() string {
						if useZH.Get() {
							return "结束日期"
						}
						return "End date"
					},
					CalendarLabels: func() DateRangeCalendarLabels {
						if useZH.Get() {
							return chineseTestCalendarLabels()
						}
						return DateRangeCalendarLabels{}
					},
					Open: open,
				})
			})
		}, 520, 480, ui.TesterOptions{Now: fixedNow})
		defer tester.Close()
		tester.Frame()
		tester.Frame()

		if err := tester.Click("Open calendar: Start date"); err != nil {
			t.Fatalf("打开英文态日历失败：%v", err)
		}
		tester.Frame()
		tester.Frame()
		for _, want := range []string{"Jun 2026", "Today", "Clear", "Sun"} {
			if !tester.HasText(want) {
				t.Fatalf("初始英文态缺失 %q，实际=%q", want, tester.Texts())
			}
		}

		useZH.Set(true)
		tester.Frame()
		for _, want := range []string{"2026年6月", "今天", "清空", "周日", "请选择"} {
			if !tester.HasText(want) {
				t.Fatalf("切换至中文注入文案后缺失 %q，实际=%q", want, tester.Texts())
			}
		}
		hasZHTrigger := false
		for _, n := range tester.AccessAll() {
			if n.Name == "打开日历：开始日期" {
				hasZHTrigger = true
				break
			}
		}
		if !hasZHTrigger {
			t.Fatal("切换至中文注入文案后触发按钮无障碍名称未更新为 '打开日历：开始日期'")
		}

		if err := tester.Click("2026年6月"); err != nil {
			t.Fatalf("切换中文后展开月份网格失败：%v", err)
		}
		tester.Frame()
		for _, want := range []string{"2026年", "5月", "12月"} {
			if !tester.HasText(want) {
				t.Fatalf("中文注入月份网格缺失 %q，实际=%q", want, tester.Texts())
			}
		}
		assertNoReactiveIssues(t, tester)
	})
}
