// date_range.go 提供通用日期区间选择器（DateRangePicker），支持 YYYY-MM-DD 起止输入、合法性校验与快捷日期跨度预设。
package form

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

// DateRangeSpec 描述通用日期区间选择器的起止文本、标签、错误提示与快捷预设。
type DateRangeSpec struct {
	Key        string
	Start      *string
	End        *string
	StartLabel string
	EndLabel   string
	ErrorText  string
	Presets    []DateRangePreset
	OnChange   func()
}

// DateRangePreset 描述一键填入的快捷日期区间（如近 7 天、近 30 天）。
type DateRangePreset struct {
	Key   string
	Label string
	Days  int
}

// ParseDateRange 将 YYYY-MM-DD 起止日期字符串解析为闭区间本地 Unix 毫秒 [startMs, endMs]（结束含当日 23:59:59.999）。
func ParseDateRange(startStr, endStr string) (startMs, endMs int64, ok bool) {
	s := strings.TrimSpace(startStr)
	e := strings.TrimSpace(endStr)
	if s == "" || e == "" {
		return 0, 0, false
	}
	st, err1 := time.ParseInLocation("2006-01-02", s, time.Local)
	et, err2 := time.ParseInLocation("2006-01-02", e, time.Local)
	if err1 != nil || err2 != nil || et.Before(st) {
		return 0, 0, false
	}
	endOfDay := et.Add(24*time.Hour - time.Millisecond)
	return st.UnixMilli(), endOfDay.UnixMilli(), true
}

// DateRangePicker 渲染标准日期区间选择器，零业务依赖，复用 form.TextField 与 action.Button。
func DateRangePicker(c *ui.Context, p theme.Palette, spec DateRangeSpec) {
	startLabel := spec.StartLabel
	if startLabel == "" {
		startLabel = "Start (YYYY-MM-DD)"
	}
	endLabel := spec.EndLabel
	if endLabel == "" {
		endLabel = "End (YYYY-MM-DD)"
	}
	invalid := strings.TrimSpace(spec.ErrorText) != ""

	ui.Column(c.Key(spec.Key)).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Row(c).FillWidth().Wrap().GapX(theme.Space8).GapY(theme.Space6).AlignItems(ui.Center).Children(func() {
			prevStart, prevEnd := "", ""
			if spec.Start != nil {
				prevStart = *spec.Start
			}
			if spec.End != nil {
				prevEnd = *spec.End
			}
			b1, _ := TextField(c, p, TextFieldSpec{
				BoxKey:      spec.Key + "-start-box",
				InputKey:    spec.Key + "-start",
				Value:       spec.Start,
				Label:       startLabel,
				Placeholder: "YYYY-MM-DD",
				Height:      theme.HeightMD,
				FontSize:    theme.FontSmall,
				Invalid:     invalid,
			})
			b1.Grow(1).MinWidth(100)
			ui.Text(c, "–").FontSize(theme.FontBody).TextColor(p.InkFaint).Shrink(0)
			b2, _ := TextField(c, p, TextFieldSpec{
				BoxKey:      spec.Key + "-end-box",
				InputKey:    spec.Key + "-end",
				Value:       spec.End,
				Label:       endLabel,
				Placeholder: "YYYY-MM-DD",
				Height:      theme.HeightMD,
				FontSize:    theme.FontSmall,
				Invalid:     invalid,
			})
			b2.Grow(1).MinWidth(100)
			if spec.OnChange != nil {
				curStart, curEnd := "", ""
				if spec.Start != nil {
					curStart = *spec.Start
				}
				if spec.End != nil {
					curEnd = *spec.End
				}
				if curStart != prevStart || curEnd != prevEnd {
					spec.OnChange()
				}
			}
		})
		if len(spec.Presets) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
				now := c.Now().In(time.Local)
				curStart, curEnd := "", ""
				if spec.Start != nil {
					curStart = strings.TrimSpace(*spec.Start)
				}
				if spec.End != nil {
					curEnd = strings.TrimSpace(*spec.End)
				}
				todayStr := now.Format("2006-01-02")
				for _, pr := range spec.Presets {
					preset := pr
					days := max(1, preset.Days)
					wantStart := now.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
					selected := curStart == wantStart && curEnd == todayStr
					action.Chip(c, p, action.ChipSpec{
						Key:      spec.Key + "-pre-" + preset.Key,
						Label:    preset.Label,
						Selected: selected,
						Accent:   true,
						OnClick: func() {
							if spec.Start != nil {
								*spec.Start = wantStart
							}
							if spec.End != nil {
								*spec.End = todayStr
							}
							if spec.OnChange != nil {
								spec.OnChange()
							}
						},
					})
				}
			})
		}
		if invalid {
			ui.Text(c, spec.ErrorText).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
	})
}
