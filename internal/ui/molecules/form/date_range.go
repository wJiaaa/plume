// date_range.go 提供通用日期区间选择器（DateRangePicker），支持日历弹层点选、YYYY-MM-DD 直接输入、合法性校验与快捷跨度预设。
package form

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// DateRangeCalendarLabels 承载 DateRangePicker 日历弹层与触发按钮的可本地化文案；
// 任意字段为空时自动回落中性英文默认值，供业务层通过 CalendarLabels 响应式闭包零重建注入。
type DateRangeCalendarLabels struct {
	OpenCalendar    string     // 触发按钮无障碍文案模板（支持 {label} 占位符或前缀拼接；空值默认 "Open calendar: {label}"）
	Placeholder     string     // 起止槽位未选时的占位文案（空值默认 "Select"）
	PrevMonth       string     // 上一月按钮无障碍名称（空值默认 "Previous month"）
	NextMonth       string     // 下一月按钮无障碍名称（空值默认 "Next month"）
	PrevYear        string     // 上一年按钮无障碍名称（空值默认 "Previous year"）
	NextYear        string     // 下一年按钮无障碍名称（空值默认 "Next year"）
	Today           string     // 底部「今天」按钮文案（空值默认 "Today"）
	Clear           string     // 底部「清空」按钮文案（空值默认 "Clear"）
	YearSuffix      string     // 年份网格标题后缀（空值默认 ""）
	YearMonthFormat string     // 日视图年月标题模板（支持 {year} 与 {month} 占位符；空值默认 "{month} {year}"）
	Months          [12]string // 1..12 月简称（空项分别回落 "Jan".."Dec"）
	Weekdays        [7]string  // 周日..周六简称（索引对应 time.Sunday..time.Saturday；空项分别回落 "Sun".."Sat"）
}

// DateRangeSpec 描述通用日期区间选择器的起止文本信号、标签、错误提示、日历弹层受控态与快捷预设。
type DateRangeSpec struct {
	Key            string
	Start          *ui.Signal[string]
	End            *ui.Signal[string]
	StartLabel     func() string                  // 可选起始日期标签读取器（nil 或空串时回落默认英文占位标签）
	EndLabel       func() string                  // 可选结束日期标签读取器（nil 或空串时回落默认英文占位标签）
	ErrorText      func() string                  // 可选内联错误文案读取器（nil 或空白时不显示错误）
	CalendarLabels func() DateRangeCalendarLabels // 可选日历弹层与触发按钮响应式文案读取器（nil 或空白字段回落中性英文）
	Open           *ui.Signal[bool]               // 可选：由调用方接管日历弹层开关信号，便于宿主弹窗协调 Escape/外侧关闭
	Presets        []DateRangePreset
	OnChange       func()
}

// DateRangePreset 描述一键填入的快捷日期区间（如近 7 天、近 30 天）。
type DateRangePreset struct {
	Key   string
	Label func() string
	Days  int
}

const (
	dateSlotStart uint8 = 0
	dateSlotEnd   uint8 = 1
)

type dateRangeState struct {
	start      *ui.Signal[string]
	end        *ui.Signal[string]
	open       *ui.Signal[bool]
	activeSlot *ui.Signal[uint8]
	viewYear   *ui.Signal[int]
	viewMonth  *ui.Signal[time.Month]
	monthGrid  *ui.Signal[bool]
	hoverISO   *ui.Signal[string]
	anchor     ui.Element
}

// ParseDateRange 将 YYYY-MM-DD 起止日期字符串解析为闭区间本地 Unix 毫秒 [startMs, endMs]（结束含当日 23:59:59.999）。
func ParseDateRange(startStr, endStr string) (startMs, endMs int64, ok bool) {
	st, ok1 := parseISODate(startStr)
	et, ok2 := parseISODate(endStr)
	if !ok1 || !ok2 || et.Before(st) {
		return 0, 0, false
	}
	endOfDay := et.Add(24*time.Hour - time.Millisecond)
	return st.UnixMilli(), endOfDay.UnixMilli(), true
}

func parseISODate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func formatISODate(t time.Time) string {
	return t.Format("2006-01-02")
}

func sameISODay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.Month() == b.Month() && a.Day() == b.Day()
}

func (st *dateRangeState) syncViewMonth(slot uint8, now time.Time) {
	startStr, endStr := st.start.Peek(), st.end.Peek()
	var target time.Time
	var ok bool
	if slot == dateSlotEnd {
		target, ok = parseISODate(endStr)
		if !ok {
			target, ok = parseISODate(startStr)
		}
	} else {
		target, ok = parseISODate(startStr)
		if !ok {
			target, ok = parseISODate(endStr)
		}
	}
	if !ok {
		target = now
	}
	st.viewYear.Set(target.Year())
	st.viewMonth.Set(target.Month())
}

// DateRangePicker 渲染带日历区间弹层的标准日期区间选择器，支持直接点选、快捷跨度预设与键盘编辑。
func DateRangePicker(spec DateRangeSpec) {
	r := theme.Reader()
	c := ui.Current()
	startLabelFn := func() string {
		if spec.StartLabel != nil {
			if v := strings.TrimSpace(spec.StartLabel()); v != "" {
				return v
			}
		}
		return "Start (YYYY-MM-DD)"
	}
	endLabelFn := func() string {
		if spec.EndLabel != nil {
			if v := strings.TrimSpace(spec.EndLabel()); v != "" {
				return v
			}
		}
		return "End (YYYY-MM-DD)"
	}
	startSig := spec.Start
	if startSig == nil {
		startSig = ui.NewSignal("")
	}
	endSig := spec.End
	if endSig == nil {
		endSig = ui.NewSignal("")
	}
	openSig := spec.Open
	if openSig == nil {
		openSig = ui.NewSignal(false)
	}

	readErr := func() string {
		if spec.ErrorText != nil {
			return spec.ErrorText()
		}
		return ""
	}
	invalidFn := func() bool { return strings.TrimSpace(readErr()) != "" }

	now := c.Now().In(time.Local)
	st := &dateRangeState{
		start:      startSig,
		end:        endSig,
		open:       openSig,
		activeSlot: ui.NewSignal(dateSlotStart),
		viewYear:   ui.NewSignal(now.Year()),
		viewMonth:  ui.NewSignal(now.Month()),
		monthGrid:  ui.NewSignal(false),
		hoverISO:   ui.NewSignal(""),
	}

	setOpen := func(v bool) {
		st.open.Set(v)
		if !v {
			st.monthGrid.Set(false)
			st.hoverISO.Set("")
		}
	}
	openSlot := func(slot uint8) {
		st.activeSlot.Set(slot)
		st.monthGrid.Set(false)
		st.hoverISO.Set("")
		st.syncViewMonth(slot, c.Now().In(time.Local))
		setOpen(true)
	}

	root := ui.Column().Key(spec.Key).Style(style.Width(style.Fill), style.Gap(theme.Space8))
	root.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.GapX(theme.Space10), style.GapY(theme.Space8), style.Align(style.Center)).Children(func() {
			pair := ui.Row().Key(spec.Key+"-pair").Ref(&st.anchor).
				Style(style.Grow(1), style.Basis(260), style.MinWidth(0), style.MaxWidth(340), style.Gap(theme.Space6), style.Align(style.Center))
			pair.Children(func() {
				buildDateSlotBox(r, dateSlotSpec{
					boxKey:   spec.Key + "-start-box",
					inputKey: spec.Key + "-start",
					calKey:   spec.Key + "-start-cal",
					value:    startSig,
					label:    startLabelFn,
					calLabel: calendarTriggerLabelFn(spec.CalendarLabels, startLabelFn),
					invalid:  invalidFn,
					active:   func() bool { return st.open.Get() && st.activeSlot.Get() == dateSlotStart },
					open:     st.open,
					onTrigger: func() {
						if st.open.Peek() && st.activeSlot.Peek() == dateSlotStart {
							setOpen(false)
							return
						}
						openSlot(dateSlotStart)
					},
					onFocusOpen: func() { openSlot(dateSlotStart) },
					onDismiss:   func() { setOpen(false) },
					onEdited: func(v string) {
						if d, ok := parseISODate(v); ok {
							st.viewYear.Set(d.Year())
							st.viewMonth.Set(d.Month())
						}
						if spec.OnChange != nil {
							spec.OnChange()
						}
					},
				})
				ui.Text("–").Style(style.FontSize(theme.FontBody), style.TextColor(theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkFaint })), style.NoShrink(true))
				buildDateSlotBox(r, dateSlotSpec{
					boxKey:   spec.Key + "-end-box",
					inputKey: spec.Key + "-end",
					calKey:   spec.Key + "-end-cal",
					value:    endSig,
					label:    endLabelFn,
					calLabel: calendarTriggerLabelFn(spec.CalendarLabels, endLabelFn),
					invalid:  invalidFn,
					active:   func() bool { return st.open.Get() && st.activeSlot.Get() == dateSlotEnd },
					open:     st.open,
					onTrigger: func() {
						if st.open.Peek() && st.activeSlot.Peek() == dateSlotEnd {
							setOpen(false)
							return
						}
						openSlot(dateSlotEnd)
					},
					onFocusOpen: func() { openSlot(dateSlotEnd) },
					onDismiss:   func() { setOpen(false) },
					onEdited: func(v string) {
						if d, ok := parseISODate(v); ok {
							st.viewYear.Set(d.Year())
							st.viewMonth.Set(d.Month())
						}
						if spec.OnChange != nil {
							spec.OnChange()
						}
					},
				})
			})

			if len(spec.Presets) > 0 {
				ui.Row().Style(style.Wrap(true), style.Gap(theme.Space6), style.Align(style.Center), style.NoShrink(true), style.MaxWidth(style.Percent(100))).Children(func() {
					for _, pr := range spec.Presets {
						preset := pr
						days := max(1, preset.Days)
						action.Chip(action.ChipSpec{
							Key:   spec.Key + "-pre-" + preset.Key,
							Label: preset.Label,
							Selected: func() bool {
								today := c.Now().In(time.Local)
								wantStart := formatISODate(today.AddDate(0, 0, -(days - 1)))
								wantEnd := formatISODate(today)
								return strings.TrimSpace(startSig.Get()) == wantStart && strings.TrimSpace(endSig.Get()) == wantEnd
							},
							Accent: true,
							Height: theme.HeightMD,
							OnClick: func() {
								today := c.Now().In(time.Local)
								startSig.Set(formatISODate(today.AddDate(0, 0, -(days - 1))))
								endSig.Set(formatISODate(today))
								st.viewYear.Set(today.Year())
								st.viewMonth.Set(today.Month())
								setOpen(false)
								if spec.OnChange != nil {
									spec.OnChange()
								}
							},
						})
					}
				})
			}
		})

		ui.Show(invalidFn, func() {
			ui.Text(readErr).Style(style.FontSize(theme.FontCaption), style.TextColor(theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Danger })))
		})
	})

	overlay.PopoverHost(st.open.Get, func() {
		renderDateRangeCalendarPopover(spec, st, startLabelFn, endLabelFn, c.Now().In(time.Local), setOpen)
	})
}

type dateSlotSpec struct {
	boxKey      string
	inputKey    string
	calKey      string
	value       *ui.Signal[string]
	label       func() string
	calLabel    func() string
	invalid     func() bool
	active      func() bool
	open        *ui.Signal[bool]
	onTrigger   func()
	onFocusOpen func()
	onDismiss   func()
	onEdited    func(string)
}

func buildDateSlotBox(r ui.Reader[theme.Palette], s dateSlotSpec) {
	box := ui.Row().Key(s.boxKey).Style(
		style.Grow(1), style.MinWidth(108), style.Height(theme.HeightMD),
		style.Padding(0, theme.Space8, 0, theme.Space4), style.Gap(theme.Space4),
		style.BorderWidth(1), style.Align(style.Center),
		theme.StyleOf(r, func(cur theme.Palette) style.Attr {
			activeBorder := cur.Accent.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix))
			focusBorder := cur.InkFaint.Alpha(0.55)
			return style.Of(
				style.Radius(cur.RBtn), style.Background(cur.Input), style.BorderColor(cur.Line),
				style.Hover(style.BorderColor(focusBorder)),
				style.FocusWithin(style.BorderColor(focusBorder)),
				style.When(s.active,
					style.BorderColor(activeBorder),
					style.Hover(style.BorderColor(activeBorder)),
					style.FocusWithin(style.BorderColor(activeBorder)),
				),
				style.When(s.invalid,
					style.BorderColor(cur.Danger),
					style.Hover(style.BorderColor(cur.Danger)),
					style.FocusWithin(style.BorderColor(cur.Danger)),
				),
				motion.SanitizeSpec(motion.FieldFocusSpec(), cur.Animating || cur.Reduced),
			)
		}),
	)

	box.Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:      s.calKey,
			Label:    s.calLabel,
			Tone:     primitive.ToneActiveAccent,
			Radius:   primitive.RadiusXS,
			Width:    20,
			Height:   20,
			Align:    style.Center,
			Justify:  style.Center,
			Active:   s.active,
			Expanded: s.active,
			OnClick:  s.onTrigger,
			Children: func(st primitive.InteractiveState) {
				ui.Icon(icons.Calendar).Style(
					style.Width(12.5), style.Height(12.5),
					style.TextColor(func() style.Color {
						cur := st.Palette.Get()
						if st.Active() {
							return cur.Accent
						}
						if st.Hovered() {
							return cur.Icon
						}
						return cur.IconMuted
					}),
				)
			},
		})

		ti := ui.TextInputBase(s.value).Placeholder("YYYY-MM-DD")
		ti.OnChange(func() {
			if s.onEdited != nil {
				s.onEdited(s.value.Peek())
			}
		})
		ti.OnTextKey(func(k ui.TextKey) bool {
			if (k.Key == ui.KeyEscape || k.Key == ui.KeyEnter) && s.open.Peek() {
				s.onDismiss()
				return true
			}
			return false
		})
		in := ti.Key(s.inputKey).
			Label(s.label).
			Style(
				style.FontSize(theme.FontSmall), style.FontFeatures("tnum"), style.Grow(1), style.MinWidth(0),
				theme.StyleOf(r, func(cur theme.Palette) style.Attr {
					return style.Of(style.PlaceholderColor(cur.InkFaint), style.TextColor(cur.Ink))
				}),
			).
			ContextMenu(theme.EditContextMenu)
		in.OnFocus(func(focused bool) {
			if focused {
				s.onFocusOpen()
			}
		})
	})
}
