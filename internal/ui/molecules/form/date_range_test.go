// date_range_test.go 验证通用 DateRangePicker 的解析边界与快捷预设交互。
package form

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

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

	for _, dark := range []bool{false, true} {
		startVal, endVal := "", ""
		onChangeCount := 0
		p := theme.Compute(dark, theme.AccentBlue, 0.6)
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Padding(12).Children(func() {
				DateRangePicker(c, p, DateRangeSpec{
					Key:        "dr-test",
					Start:      &startVal,
					End:        &endVal,
					StartLabel: "开始日期",
					EndLabel:   "结束日期",
					ErrorText:  "区间非法示例",
					OnChange:   func() { onChangeCount++ },
					Presets:    []DateRangePreset{{Key: "7d", Label: "近 7 天", Days: 7}},
				})
			})
		}, 420, 200)
		tester.SetDark(dark)
		tester.Frame()
		if !tester.HasText("区间非法示例") {
			t.Fatalf("dark=%v 应展示内联错误提示", dark)
		}
		if err := tester.Click("近 7 天"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		now := time.Now().In(time.Local)
		wantStart := now.AddDate(0, 0, -6).Format("2006-01-02")
		wantEnd := now.Format("2006-01-02")
		if startVal != wantStart || endVal != wantEnd || onChangeCount != 1 {
			t.Fatalf("dark=%v 点击近 7 天预设应填充 7 天闭区间并触发 OnChange：start=%q(want %q) end=%q(want %q) changes=%d",
				dark, startVal, wantStart, endVal, wantEnd, onChangeCount)
		}
	}
}

func TestDateRangePickerCalendarSelectionAndEscape(t *testing.T) {
	now := time.Now().In(time.Local)
	dStart := time.Date(now.Year(), now.Month(), 5, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	dEnd := time.Date(now.Year(), now.Month(), 12, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	dEarly := time.Date(now.Year(), now.Month(), 2, 0, 0, 0, 0, time.Local).Format("2006-01-02")

	startVal, endVal := "", ""
	open := false
	changes := 0
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Padding(16).Children(func() {
			DateRangePicker(c, p, DateRangeSpec{
				Key:        "dr-cal",
				Start:      &startVal,
				End:        &endVal,
				StartLabel: "开始日期",
				EndLabel:   "结束日期",
				Open:       &open,
				OnChange:   func() { changes++ },
			})
		})
	}, 520, 480)
	tester.SetDark(true)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	// 1. 点击开始日期日历触发钮打开弹层，依次点选起止日期自动完成区间并收起弹层。
	if err := tester.Click("打开日历：开始日期"); err != nil {
		t.Fatalf("点击日历触发钮失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if !open {
		t.Fatal("点击日历触发钮后应打开日历弹层")
	}

	if err := tester.Click(dStart); err != nil {
		t.Fatalf("点选开始日期 %s 失败：%v", dStart, err)
	}
	tester.Frame()
	if startVal != dStart || !open {
		t.Fatalf("点选开始日期后应写入 start 并保持弹层打开等待选结束：start=%q open=%v", startVal, open)
	}

	if err := tester.Click(dEnd); err != nil {
		t.Fatalf("点选结束日期 %s 失败：%v", dEnd, err)
	}
	tester.Frame()
	if endVal != dEnd || open {
		t.Fatalf("点选结束日期后应写入 end 并自动收起弹层：end=%q open=%v", endVal, open)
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
	if !open {
		t.Fatal("点击结束日历触发钮后应打开弹层")
	}
	if err := tester.Click(dEarly); err != nil {
		t.Fatalf("反序点选日期 %s 失败：%v", dEarly, err)
	}
	tester.Frame()
	if startVal != dEarly || endVal != dStart || open {
		t.Fatalf("反序选结束日期应自动互换并收起：start=%q(want %q) end=%q(want %q) open=%v",
			startVal, dEarly, endVal, dStart, open)
	}

	// 3. 再次打开日历，测试清空与 Escape 关闭。
	if err := tester.Click("打开日历：开始日期"); err != nil {
		t.Fatalf("再次打开日历失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if err := tester.Click("清空"); err != nil {
		t.Fatalf("点击清空失败：%v", err)
	}
	tester.Frame()
	if startVal != "" || endVal != "" {
		t.Fatalf("点击清空后起止日期应为空：start=%q end=%q", startVal, endVal)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if open {
		t.Fatal("按 Escape 应关闭日历弹层")
	}
}
