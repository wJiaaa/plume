// date_range_calendar.go 实现 DateRangePicker 的锚点日历弹层：支持区间高亮预览、两步点选起止日期、月份/年份速切与本地化星期表头。
package form

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type calendarCopy struct {
	placeholder, prevMonth, nextMonth, prevYear, nextYear, today, clear, yearSuffix string
}

func calendarStrings(locale string) calendarCopy {
	if strings.HasPrefix(strings.ToLower(locale), "zh") {
		return calendarCopy{"请选择", "上个月", "下个月", "上一年", "下一年", "今天", "清空", "年"}
	}
	return calendarCopy{"Select", "Previous month", "Next month", "Previous year", "Next year", "Today", "Clear", ""}
}

func calendarLocaleFormat() (i18n.Region, string) {
	c := ui.Current()
	lang := c.Locale()
	if lang == "" {
		lang = "en"
	}
	reg := c.Region().Peek()
	if reg.HourCycle != 12 && reg.HourCycle != 24 {
		reg = i18n.RegionFor(lang)
		reg.Locale = ""
	}
	return reg, reg.FormatLocale(lang)
}

func shiftCalendarMonth(year int, month time.Month, delta int) (int, time.Month) {
	d := time.Date(year, month+time.Month(delta), 1, 0, 0, 0, 0, time.Local)
	return d.Year(), d.Month()
}

// applyCalendarDayPick 按当前激活槽位写入起止日期：先选开始自动切到结束，结束早于开始时自动互换，选完结束返回 closeAfter=true。
func applyCalendarDayPick(st *dateRangeState, day time.Time) (closeAfter bool) {
	picked := formatISODate(day)
	startVal, startOK := parseISODate(st.start.Peek())
	endVal, endOK := parseISODate(st.end.Peek())

	switch {
	case st.activeSlot.Peek() == dateSlotStart:
		st.start.Set(picked)
		if endOK && endVal.Before(day) {
			st.end.Set("")
		}
		st.activeSlot.Set(dateSlotEnd)
	case !startOK:
		st.start.Set(picked)
		st.activeSlot.Set(dateSlotEnd)
	default:
		if day.Before(startVal) {
			st.start.Set(picked)
			st.end.Set(formatISODate(startVal))
		} else {
			st.end.Set(picked)
		}
		closeAfter = true
	}

	st.viewYear.Set(day.Year())
	st.viewMonth.Set(day.Month())
	st.hoverISO.Set("")
	return closeAfter
}

type calendarRenderCtx struct {
	p                             theme.Palette
	spec                          DateRangeSpec
	st                            *dateRangeState
	reg                           i18n.Region
	fmtLocale, startLabel, endLbl string
	now                           time.Time
	copy                          calendarCopy
	setOpen                       func(bool)
}

func renderDateRangeCalendarPopover(p theme.Palette, spec DateRangeSpec, st *dateRangeState, startLabel, endLabel string, now time.Time, setOpen func(bool)) {
	c := ui.Current()
	reg, fmtLocale := calendarLocaleFormat()
	rc := &calendarRenderCtx{
		p: p, spec: spec, st: st, reg: reg, fmtLocale: fmtLocale,
		startLabel: startLabel, endLbl: endLabel, now: now,
		copy: calendarStrings(c.Locale()), setOpen: setOpen,
	}

	overlay.Popover(p, overlay.PopoverSpec{
		Key: spec.Key + "-calendar-popover", Anchor: st.anchor,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: 276, Surface: overlay.SurfacePanel, NoScroll: true,
		Role: ui.RoleDialog, Label: startLabel + " – " + endLabel,
		OnClose: func() { setOpen(false) },
		Body: func(_ ui.Element) {
			ui.Column().Key(spec.Key+"-cal-body").Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8)).Children(func() {
				rc.buildSlotTabs()
				rc.buildNavHeader()
				ui.Show(st.monthGrid, rc.buildMonthGrid, rc.buildDayGrid)
				rc.buildFooter()
			})
		},
	})
}

func (rc *calendarRenderCtx) buildSlotTabs() {
	p, st := rc.p, rc.st
	activeBorder := p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
	renderTab := func(slot uint8, tabKey, title string, valSig *ui.Signal[string]) {
		isActive := func() bool { return st.activeSlot.Get() == slot }
		ui.ButtonBase().Key(tabKey).Style(
			s.Grow(1), s.MinWidth(0), s.Padding(5, theme.Space8), s.Radius(p.RSM), s.Cursor(s.CursorPointer),
			s.Background(p.Input), s.BorderWidth(1), s.BorderColor(p.LineSoft),
			s.Hover(s.Background(p.CardHover), s.BorderColor(p.Line)),
			s.When(isActive, s.Background(p.AccentDim), s.BorderColor(activeBorder), s.Hover(s.Background(p.AccentDim), s.BorderColor(activeBorder))),
			theme.HoverAttr(p.Animating),
		).Label(title).OnClick(func() {
			st.activeSlot.Set(slot)
			st.monthGrid.Set(false)
			st.syncViewMonth(slot, rc.now)
		}).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Text(title).Style(s.FontSize(theme.FontMicro), s.SingleLine(true), s.TextColor(p.InkFaint), s.When(isActive, s.TextColor(p.Accent)))
				ui.Text(func() string {
					if v := strings.TrimSpace(valSig.Get()); v != "" {
						return v
					}
					return rc.copy.placeholder
				}).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.SingleLine(true), s.TextColor(func() s.Color {
					if strings.TrimSpace(valSig.Get()) == "" {
						return p.InkFaint
					}
					return p.Ink
				}))
			})
		})
	}
	ui.Row().Key(rc.spec.Key+"-cal-tabs").Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
		renderTab(dateSlotStart, rc.spec.Key+"-cal-tab-start", rc.startLabel, st.start)
		ui.Text("→").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.NoShrink(true))
		renderTab(dateSlotEnd, rc.spec.Key+"-cal-tab-end", rc.endLbl, st.end)
	})
}

func (rc *calendarRenderCtx) buildNavHeader() {
	p, st, key := rc.p, rc.st, rc.spec.Key
	ui.DynamicOn(st.monthGrid.Get, func(inMonthGrid bool) {
		prevLabel, nextLabel := rc.copy.prevMonth, rc.copy.nextMonth
		toggleIcon := icons.ChevronDown
		if inMonthGrid {
			prevLabel, nextLabel = rc.copy.prevYear, rc.copy.nextYear
			toggleIcon = icons.ChevronUp
		}
		titleFn := func() string {
			y := st.viewYear.Get()
			if inMonthGrid {
				return fmt.Sprintf("%d%s", y, rc.copy.yearSuffix)
			}
			m := st.viewMonth.Get()
			return i18n.FormatDate(rc.fmtLocale, time.Date(y, m, 1, 0, 0, 0, 0, time.Local), i18n.DateOptions{Skeleton: "yMMMM"})
		}

		ui.Row().Key(key+"-cal-nav").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
			action.IconButton(p, action.IconSpec{
				Key: key + "-cal-prev", Icon: icons.ChevronLeft, Label: prevLabel, Size: 26, IconSize: 14, Radius: p.RSM,
				OnClick: func() {
					if inMonthGrid {
						st.viewYear.Set(st.viewYear.Peek() - 1)
						return
					}
					y, m := shiftCalendarMonth(st.viewYear.Peek(), st.viewMonth.Peek(), -1)
					st.viewYear.Set(y)
					st.viewMonth.Set(m)
				},
			})
			ui.Spacer()
			ui.ButtonBase().Key(key+"-cal-title").Style(
				s.Height(26), s.Padding(0, theme.Space8), s.Radius(p.RSM),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
			).Label(titleFn).OnClick(func() { st.monthGrid.Set(!st.monthGrid.Peek()) }).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Text(titleFn).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"), s.TextColor(p.Ink), s.SingleLine(true))
					ui.Icon(toggleIcon).Style(s.Width(12), s.Height(12), s.TextColor(p.IconMuted), s.NoShrink(true))
				})
			})
			ui.Spacer()
			action.IconButton(p, action.IconSpec{
				Key: key + "-cal-next", Icon: icons.Chevron, Label: nextLabel, Size: 26, IconSize: 14, Radius: p.RSM,
				OnClick: func() {
					if inMonthGrid {
						st.viewYear.Set(st.viewYear.Peek() + 1)
						return
					}
					y, m := shiftCalendarMonth(st.viewYear.Peek(), st.viewMonth.Peek(), 1)
					st.viewYear.Set(y)
					st.viewMonth.Set(m)
				},
			})
		})
	})
}

func (rc *calendarRenderCtx) buildMonthGrid() {
	p, st, key := rc.p, rc.st, rc.spec.Key
	ui.DynamicOn(st.viewYear.Get, func(year int) {
		ui.Column().Key(key+"-cal-months").Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Padding(theme.Space4, 0)).Children(func() {
			for row := range 4 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					for col := range 3 {
						choice := time.Month(row*3 + col + 1)
						label := i18n.FormatDate(rc.fmtLocale, time.Date(year, choice, 1, 0, 0, 0, 0, time.Local), i18n.DateOptions{Skeleton: "MMM"})
						isCur := func() bool { return st.viewMonth.Get() == choice }
						ui.ButtonBase().Key(fmt.Sprintf("%s-cal-m-%d", key, choice)).Style(
							s.Grow(1), s.MinWidth(0), s.Height(32), s.Radius(p.RSM),
							s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
							s.Background(s.Transparent), s.TextColor(p.Ink), s.FontWeight(theme.WeightRegular),
							s.Hover(s.Background(p.CardHover)),
							s.When(isCur,
								s.Background(p.AccentDim), s.TextColor(p.Accent), s.FontWeight(theme.WeightMedium),
								s.Hover(s.Background(p.AccentDim)),
							),
							theme.HoverAttr(p.Animating),
						).Label(label).OnClick(func() {
							st.viewMonth.Set(choice)
							st.monthGrid.Set(false)
						}).Children(func() {
							ui.Text(label).Style(s.FontSize(theme.FontSmall), s.SingleLine(true))
						})
					}
				})
			}
		})
	})
}

type calendarRangeState struct {
	startDate, endDate time.Time
	hasStart, hasEnd   bool
	bandLo, bandHi     time.Time
	hasBand            bool
}

func (rc *calendarRenderCtx) readRangeState() calendarRangeState {
	st := rc.st
	startDate, hasStart := parseISODate(st.start.Get())
	endDate, hasEnd := parseISODate(st.end.Get())
	hoverDate, hasHover := parseISODate(st.hoverISO.Get())
	slot := st.activeSlot.Get()

	out := calendarRangeState{startDate: startDate, endDate: endDate, hasStart: hasStart, hasEnd: hasEnd}
	if hasStart && hasEnd && !endDate.Before(startDate) {
		out.bandLo, out.bandHi, out.hasBand = startDate, endDate, true
	} else if slot == dateSlotEnd && hasStart && hasHover {
		if hoverDate.Before(startDate) {
			out.bandLo, out.bandHi, out.hasBand = hoverDate, startDate, true
		} else {
			out.bandLo, out.bandHi, out.hasBand = startDate, hoverDate, true
		}
	}
	return out
}

func (rc *calendarRenderCtx) dayCellAttr(day time.Time, inMonth, isToday bool, rs calendarRangeState) s.Attr {
	p := rc.p
	isEndpoint := (rs.hasStart && sameISODay(day, rs.startDate)) || (rs.hasEnd && sameISODay(day, rs.endDate))
	inBand := rs.hasBand && !day.Before(rs.bandLo) && !day.After(rs.bandHi)
	bg, fg, weight := s.Transparent, p.Ink, theme.WeightRegular
	if !inMonth {
		fg = p.InkFaint.Alpha(0.50)
	}
	attrs := make([]s.Attr, 0, 6)
	switch {
	case isEndpoint:
		bg, fg, weight = p.Accent, p.OnAccent, theme.WeightMedium
	case inBand:
		bg, fg = p.AccentDim, p.InkMuted
		if inMonth {
			fg = p.Ink
		}
	default:
		attrs = append(attrs, s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)))
	}
	if isToday && !isEndpoint {
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.55)))
		if inMonth {
			fg, weight = p.Accent, theme.WeightMedium
		}
	}
	return s.Of(append(attrs, s.Background(bg), s.TextColor(fg), s.FontWeight(weight))...)
}

func (rc *calendarRenderCtx) buildDayGrid() {
	p, st := rc.p, rc.st
	weekdays := i18n.Weekdays(rc.fmtLocale, i18n.Short, true)
	first := int(rc.reg.FirstWeekday)
	rangeMemo := ui.NewMemo(rc.readRangeState)

	ui.DynamicOn(func() [2]int {
		return [2]int{st.viewYear.Get(), int(st.viewMonth.Get())}
	}, func(ym [2]int) {
		viewYear, viewMonth := ym[0], time.Month(ym[1])
		monthStart := time.Date(viewYear, viewMonth, 1, 0, 0, 0, 0, time.Local)
		gridStart := monthStart.AddDate(0, 0, -((int(monthStart.Weekday()) - first + 7) % 7))

		ui.Column().Key(rc.spec.Key+"-cal-grid").Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				for i := range 7 {
					wd := weekdays[(first+i)%7]
					ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(22), s.Align(s.Center), s.Justify(s.Center)).Role(ui.RoleColumnHeader).Children(func() {
						ui.Text(wd).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true))
					})
				}
			})

			for week := range 6 {
				ui.Row().Style(s.Width(s.Fill)).Role(ui.RoleRow).Children(func() {
					for col := range 7 {
						day := gridStart.AddDate(0, 0, week*7+col)
						iso := formatISODate(day)
						inMonth, isToday := day.Month() == viewMonth, sameISODay(day, rc.now)
						cell := ui.ButtonBase().Key(rc.spec.Key+"-day-"+iso).Style(
							s.Grow(1), s.MinWidth(0), s.Height(28), s.Radius(p.RSM),
							s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
							s.Dynamic(func() s.Attr { return rc.dayCellAttr(day, inMonth, isToday, rangeMemo.Get()) }),
						).Label(iso).OnHover(func(in bool) {
							if in {
								st.hoverISO.Set(iso)
							} else if st.hoverISO.Peek() == iso {
								st.hoverISO.Set("")
							}
						}).OnClick(func() {
							if applyCalendarDayPick(st, day) {
								rc.setOpen(false)
							}
							if rc.spec.OnChange != nil {
								rc.spec.OnChange()
							}
						})
						cell.Children(func() {
							ui.Textf("%d", day.Day()).Style(s.FontSize(theme.FontSmall), s.FontFeatures("tnum"), s.SingleLine(true))
						})
					}
				})
			}
		})
	})
}

func (rc *calendarRenderCtx) buildFooter() {
	p, st := rc.p, rc.st
	ui.Row().Key(rc.spec.Key+"-cal-footer").Style(s.Width(s.Fill), s.Align(s.Center), s.BorderColor(p.LineSoft), s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		action.Button(p, action.ButtonSpec{
			Key: rc.spec.Key + "-cal-today", Label: rc.copy.today, Tone: action.ToneGhost, Size: action.SizeSM,
			OnClick: func() {
				st.monthGrid.Set(false)
				today := time.Date(rc.now.Year(), rc.now.Month(), rc.now.Day(), 0, 0, 0, 0, time.Local)
				if applyCalendarDayPick(st, today) {
					rc.setOpen(false)
				}
				if rc.spec.OnChange != nil {
					rc.spec.OnChange()
				}
			},
		})
		ui.Spacer()
		ui.DynamicOn(func() bool {
			return strings.TrimSpace(st.start.Get()) == "" && strings.TrimSpace(st.end.Get()) == ""
		}, func(empty bool) {
			action.Button(p, action.ButtonSpec{
				Key: rc.spec.Key + "-cal-clear", Label: rc.copy.clear, Tone: action.ToneGhost, Size: action.SizeSM, Disabled: empty,
				OnClick: func() {
					st.start.Set("")
					st.end.Set("")
					st.activeSlot.Set(dateSlotStart)
					st.hoverISO.Set("")
					if rc.spec.OnChange != nil {
						rc.spec.OnChange()
					}
				},
			})
		})
	})
}
