// date_range.go 提供通用日期区间选择器（DateRangePicker），支持日历弹层点选、YYYY-MM-DD 直接输入、合法性校验与快捷跨度预设。
package form

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DateRangeSpec 描述通用日期区间选择器的起止文本、标签、错误提示、日历弹层受控态与快捷预设。
type DateRangeSpec struct {
	Key        string
	Start      *string
	End        *string
	StartLabel string
	EndLabel   string
	ErrorText  string
	Open       *bool // 可选：由调用方接管日历弹层开关状态，便于宿主弹窗协调 Escape/外侧关闭
	Presets    []DateRangePreset
	OnChange   func()
}

// DateRangePreset 描述一键填入的快捷日期区间（如近 7 天、近 30 天）。
type DateRangePreset struct {
	Key   string
	Label string
	Days  int
}

const (
	dateSlotStart uint8 = 0
	dateSlotEnd   uint8 = 1
)

type dateRangeState struct {
	open            bool
	activeSlot      uint8
	viewYear        int
	viewMonth       time.Month
	monthGrid       bool
	anchor          ui.Handle
	startHandle     ui.Handle
	endHandle       ui.Handle
	wasStartFocused bool
	wasEndFocused   bool
	hoverISO        string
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

func (st *dateRangeState) syncViewMonth(slot uint8, startStr, endStr string, now time.Time) {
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
	st.viewYear = target.Year()
	st.viewMonth = target.Month()
}

// DateRangePicker 渲染带日历区间弹层的标准日期区间选择器，支持直接点选、快捷跨度预设与键盘编辑。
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
	now := c.Now().In(time.Local)

	root := ui.Column(c.Key(spec.Key)).FillWidth().Gap(theme.Space8)
	st := ui.Local(root, "date-range-state", func() dateRangeState {
		return dateRangeState{
			viewYear:  now.Year(),
			viewMonth: now.Month(),
		}
	})
	if st.viewYear == 0 {
		st.viewYear = now.Year()
		st.viewMonth = now.Month()
	}

	if spec.Open != nil {
		st.open = *spec.Open
	}
	setOpen := func(v bool) {
		st.open = v
		if !v {
			st.monthGrid = false
			st.hoverISO = ""
		}
		if spec.Open != nil {
			*spec.Open = v
		}
	}
	openSlot := func(slot uint8) {
		st.activeSlot = slot
		st.monthGrid = false
		st.hoverISO = ""
		startVal, endVal := derefStr(spec.Start), derefStr(spec.End)
		st.syncViewMonth(slot, startVal, endVal, now)
		setOpen(true)
	}

	var anchorPressed bool
	root.Children(func() {
		ui.Row(c).FillWidth().Wrap().GapX(theme.Space10).GapY(theme.Space8).AlignItems(ui.Center).Children(func() {
			prevStart, prevEnd := derefStr(spec.Start), derefStr(spec.End)

			pair := ui.Row(c.Key(spec.Key + "-pair")).Bind(&st.anchor).
				Grow(1).Basis(260).MinWidth(0).MaxWidth(340).
				Gap(theme.Space6).AlignItems(ui.Center)
			pair.Children(func() {
				p1 := buildDateSlotBox(c, p, dateSlotSpec{
					boxKey:     spec.Key + "-start-box",
					inputKey:   spec.Key + "-start",
					calKey:     spec.Key + "-start-cal",
					value:      spec.Start,
					label:      startLabel,
					calLabel:   calendarTriggerLabel(c.Locale(), startLabel),
					invalid:    invalid,
					active:     st.open && st.activeSlot == dateSlotStart,
					open:       st.open,
					handle:     &st.startHandle,
					wasFocused: &st.wasStartFocused,
					onTrigger: func() {
						if st.open && st.activeSlot == dateSlotStart {
							setOpen(false)
							return
						}
						openSlot(dateSlotStart)
					},
					onFocusOpen: func() { openSlot(dateSlotStart) },
					onDismiss:   func() { setOpen(false) },
				})
				ui.Text(c, "–").FontSize(theme.FontBody).TextColor(p.InkFaint).Shrink(0)
				p2 := buildDateSlotBox(c, p, dateSlotSpec{
					boxKey:     spec.Key + "-end-box",
					inputKey:   spec.Key + "-end",
					calKey:     spec.Key + "-end-cal",
					value:      spec.End,
					label:      endLabel,
					calLabel:   calendarTriggerLabel(c.Locale(), endLabel),
					invalid:    invalid,
					active:     st.open && st.activeSlot == dateSlotEnd,
					open:       st.open,
					handle:     &st.endHandle,
					wasFocused: &st.wasEndFocused,
					onTrigger: func() {
						if st.open && st.activeSlot == dateSlotEnd {
							setOpen(false)
							return
						}
						openSlot(dateSlotEnd)
					},
					onFocusOpen: func() { openSlot(dateSlotEnd) },
					onDismiss:   func() { setOpen(false) },
				})
				anchorPressed = p1 || p2
			})

			curStart, curEnd := derefStr(spec.Start), derefStr(spec.End)
			if curStart != prevStart || curEnd != prevEnd {
				if curStart != prevStart {
					if d, ok := parseISODate(curStart); ok {
						st.viewYear, st.viewMonth = d.Year(), d.Month()
					}
				} else if d, ok := parseISODate(curEnd); ok {
					st.viewYear, st.viewMonth = d.Year(), d.Month()
				}
				if spec.OnChange != nil {
					spec.OnChange()
				}
			}

			if len(spec.Presets) > 0 {
				ui.Row(c).Wrap().Gap(theme.Space6).AlignItems(ui.Center).Shrink(0).MaxWidthPercent(100).Children(func() {
					trimStart := strings.TrimSpace(curStart)
					trimEnd := strings.TrimSpace(curEnd)
					todayStr := formatISODate(now)
					for _, pr := range spec.Presets {
						preset := pr
						days := max(1, preset.Days)
						wantStart := formatISODate(now.AddDate(0, 0, -(days - 1)))
						selected := trimStart == wantStart && trimEnd == todayStr
						action.Chip(c, p, action.ChipSpec{
							Key:      spec.Key + "-pre-" + preset.Key,
							Label:    preset.Label,
							Selected: selected,
							Accent:   true,
							Height:   theme.HeightMD,
							OnClick: func() {
								if spec.Start != nil {
									*spec.Start = wantStart
								}
								if spec.End != nil {
									*spec.End = todayStr
								}
								st.viewYear, st.viewMonth = now.Year(), now.Month()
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

		if invalid {
			ui.Text(c, spec.ErrorText).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
	})

	if st.open {
		renderDateRangeCalendarPopover(c, p, spec, st, startLabel, endLabel, now, anchorPressed, setOpen)
	}
}

type dateSlotSpec struct {
	boxKey      string
	inputKey    string
	calKey      string
	value       *string
	label       string
	calLabel    string
	invalid     bool
	active      bool
	open        bool
	handle      *ui.Handle
	wasFocused  *bool
	onTrigger   func()
	onFocusOpen func()
	onDismiss   func()
}

func buildDateSlotBox(c *ui.Context, p theme.Palette, s dateSlotSpec) bool {
	focused := s.handle.Focused(c)
	if focused && !*s.wasFocused {
		s.onFocusOpen()
	}
	*s.wasFocused = focused

	border := p.Line
	bg := p.Input
	if s.invalid {
		border = p.Danger
	} else if s.active {
		border = p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
	}

	box := ui.Row(c.Key(s.boxKey)).Grow(1).MinWidth(108).Height(theme.HeightMD).
		Padding(0, theme.Space8, 0, theme.Space4).Gap(theme.Space4).
		Radius(p.RBtn).Background(bg).AlignItems(ui.Center)
	if !s.invalid && !s.active && (focused || box.Hovered()) {
		border = p.InkFaint.Alpha(0.55)
	}
	p.HoverWith(box.Border(1, border), motion.FieldFocus())

	var btnPressed bool
	box.Children(func() {
		calBtn := ui.ButtonBase(c.Key(s.calKey)).Size(20, 20).Radius(p.RXS).Center().
			Cursor(ui.CursorPointer).Label(s.calLabel)
		iconCol := p.IconMuted
		btnBg := ui.Transparent
		if s.active {
			iconCol = p.Accent
			btnBg = p.AccentDim
		} else if calBtn.Hovered() {
			iconCol = p.Icon
			btnBg = p.CardHover
		}
		p.Hover(calBtn.Background(btnBg)).Children(func() {
			ui.Icon(c, icons.Calendar).Size(12.5, 12.5).TextColor(iconCol)
		})
		calBtn.OnClick(s.onTrigger)
		btnPressed = calBtn.Pressed()

		in := ui.TextInputBase(c.Key(s.inputKey), s.value).
			Label(s.label).Placeholder("YYYY-MM-DD").PlaceholderColor(p.InkFaint).
			FontSize(theme.FontSmall).FontFeatures("tnum").TextColor(p.Ink).
			Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
			Bind(s.handle)
		in.OnTextKey(func(k ui.TextKey) bool {
			if (k.Key == ui.KeyEscape || k.Key == ui.KeyEnter) && s.open {
				s.onDismiss()
				return true
			}
			return false
		})
	})
	return box.Pressed() || btnPressed
}

func derefStr(ptr *string) string {
	if ptr == nil {
		return ""
	}
	return *ptr
}

func calendarTriggerLabel(locale, fieldLabel string) string {
	if strings.HasPrefix(strings.ToLower(locale), "zh") {
		return "打开日历：" + fieldLabel
	}
	return "Open calendar: " + fieldLabel
}
