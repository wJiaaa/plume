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
