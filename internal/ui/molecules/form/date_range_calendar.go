// date_range_calendar.go 实现 DateRangePicker 的锚点日历弹层：支持区间高亮预览、两步点选起止日期、月份/年份速切与本地化星期表头。
package form

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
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

func calendarLocaleFormat(c *ui.Context) (i18n.Region, string) {
	lang := c.Locale()
	if lang == "" {
		lang = "en"
	}
	reg := c.Region()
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

// applyCalendarDayPick 按当前激活槽位写入起止日期：先选开始自动切到结束，结束早于开始时自动互换，选完结束自动收起弹层。
func applyCalendarDayPick(st *dateRangeState, spec DateRangeSpec, day time.Time) (closeAfter bool) {
	picked := formatISODate(day)
	startVal, startOK := parseISODate(derefStr(spec.Start))
	endVal, endOK := parseISODate(derefStr(spec.End))

	switch {
	case st.activeSlot == dateSlotStart:
		if spec.Start != nil {
			*spec.Start = picked
		}
		if endOK && endVal.Before(day) && spec.End != nil {
			*spec.End = ""
		}
		st.activeSlot = dateSlotEnd
	case !startOK:
		if spec.Start != nil {
			*spec.Start = picked
		}
		st.activeSlot = dateSlotEnd
	default:
		if day.Before(startVal) {
			if spec.Start != nil {
				*spec.Start = picked
			}
			if spec.End != nil {
				*spec.End = formatISODate(startVal)
			}
		} else if spec.End != nil {
			*spec.End = picked
		}
		closeAfter = true
	}

	st.viewYear, st.viewMonth = day.Year(), day.Month()
	st.hoverISO = ""
	if spec.OnChange != nil {
		spec.OnChange()
	}
	return closeAfter
}

type calendarRenderCtx struct {
	p                                  theme.Palette
	spec                               DateRangeSpec
	st                                 *dateRangeState
	reg                                i18n.Region
	fmtLocale, startLabel, endLabel    string
	startStr, endStr                   string
	startDate, endDate, hoverDate, now time.Time
	hasStart, hasEnd, hasHover         bool
	copy                               calendarCopy
	setOpen                            func(bool)
}

func renderDateRangeCalendarPopover(c *ui.Context, p theme.Palette, spec DateRangeSpec, st *dateRangeState, startLabel, endLabel string, now time.Time, anchorPressed bool, setOpen func(bool)) {
	reg, fmtLocale := calendarLocaleFormat(c)
	startStr, endStr := strings.TrimSpace(derefStr(spec.Start)), strings.TrimSpace(derefStr(spec.End))
	startDate, hasStart := parseISODate(startStr)
	endDate, hasEnd := parseISODate(endStr)
	hoverDate, hasHover := parseISODate(st.hoverISO)

	rc := &calendarRenderCtx{
		p: p, spec: spec, st: st, reg: reg, fmtLocale: fmtLocale,
		startLabel: startLabel, endLabel: endLabel, startStr: startStr, endStr: endStr,
		startDate: startDate, endDate: endDate, hoverDate: hoverDate, now: now,
		hasStart: hasStart, hasEnd: hasEnd, hasHover: hasHover,
		copy: calendarStrings(c.Locale()), setOpen: setOpen,
	}

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key: spec.Key + "-calendar-popover", AnchorHandle: st.anchor,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: 276, Surface: overlay.SurfacePanel, NoScroll: true,
		Role: ui.RoleDialog, Label: startLabel + " – " + endLabel, HandleEscape: true,
		OnCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				setOpen(false)
			}
		},
		OnClose: func() {
			if !anchorPressed {
				setOpen(false)
			}
		},
		Body: func(_ ui.Element) {
			ui.Column(c.Key(spec.Key + "-cal-body")).FillWidth().Padding(theme.Space12).Gap(theme.Space8).Children(func() {
				rc.buildSlotTabs(c)
				rc.buildNavHeader(c)
				if st.monthGrid {
					rc.buildMonthGrid(c)
				} else {
					rc.buildDayGrid(c)
				}
				rc.buildFooter(c)
			})
		},
	})
}

func (rc *calendarRenderCtx) buildSlotTabs(c *ui.Context) {
	p, st := rc.p, rc.st
	renderTab := func(slot uint8, tabKey, title, value string) {
		active := st.activeSlot == slot
		display, valCol := value, p.Ink
		if display == "" {
			display, valCol = rc.copy.placeholder, p.InkFaint
		}
		tab := ui.ButtonBase(c.Key(tabKey)).Grow(1).MinWidth(0).
			Padding(5, theme.Space8).Radius(p.RSM).Cursor(ui.CursorPointer).Label(title)
		bg, border, titleCol := p.Input, p.LineSoft, p.InkFaint
		if active {
			bg = p.AccentDim
			border = p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
			titleCol = p.Accent
		} else if tab.Hovered() {
			bg, border = p.CardHover, p.Line
		}
		p.Hover(tab.Background(bg).Border(1, border)).Children(func() {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				ui.Text(c, title).FontSize(theme.FontMicro).TextColor(titleCol).SingleLine()
				ui.Text(c, display).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
					FontFeatures("tnum").TextColor(valCol).SingleLine()
			})
		})
		tab.OnClick(func() {
			st.activeSlot = slot
			st.monthGrid = false
			st.syncViewMonth(slot, rc.startStr, rc.endStr, rc.now)
		})
	}

	ui.Row(c.Key(rc.spec.Key + "-cal-tabs")).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		renderTab(dateSlotStart, rc.spec.Key+"-cal-tab-start", rc.startLabel, rc.startStr)
		ui.Text(c, "→").FontSize(theme.FontCaption).TextColor(p.InkFaint).Shrink(0)
		renderTab(dateSlotEnd, rc.spec.Key+"-cal-tab-end", rc.endLabel, rc.endStr)
	})
}

func (rc *calendarRenderCtx) buildNavHeader(c *ui.Context) {
	p, st, key := rc.p, rc.st, rc.spec.Key
	prevLabel, nextLabel := rc.copy.prevMonth, rc.copy.nextMonth
	monthStart := time.Date(st.viewYear, st.viewMonth, 1, 0, 0, 0, 0, time.Local)
	title := i18n.FormatDate(rc.fmtLocale, monthStart, i18n.DateOptions{Skeleton: "yMMMM"})
	toggleIcon := icons.ChevronDown
	if st.monthGrid {
		prevLabel, nextLabel = rc.copy.prevYear, rc.copy.nextYear
		title = fmt.Sprintf("%d%s", st.viewYear, rc.copy.yearSuffix)
		toggleIcon = icons.ChevronUp
	}

	ui.Row(c.Key(key + "-cal-nav")).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
		action.IconButton(c, p, action.IconSpec{
			Key: key + "-cal-prev", Icon: icons.ChevronLeft, Label: prevLabel,
			Size: 26, IconSize: 14, Radius: p.RSM,
			OnClick: func() {
				if st.monthGrid {
					st.viewYear--
				} else {
					st.viewYear, st.viewMonth = shiftCalendarMonth(st.viewYear, st.viewMonth, -1)
				}
			},
		})
		ui.Spacer(c)
		titleBtn := ui.ButtonBase(c.Key(key+"-cal-title")).Height(26).Padding(0, theme.Space8).
			Radius(p.RSM).Center().Cursor(ui.CursorPointer).Label(title)
		bg := ui.Transparent
		if titleBtn.Hovered() {
			bg = p.CardHover
		}
		p.Hover(titleBtn.Background(bg)).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).
					FontFeatures("tnum").TextColor(p.Ink).SingleLine()
				ui.Icon(c, toggleIcon).Size(12, 12).TextColor(p.IconMuted).Shrink(0)
			})
		})
		titleBtn.OnClick(func() { st.monthGrid = !st.monthGrid })
		ui.Spacer(c)
		action.IconButton(c, p, action.IconSpec{
			Key: key + "-cal-next", Icon: icons.Chevron, Label: nextLabel,
			Size: 26, IconSize: 14, Radius: p.RSM,
			OnClick: func() {
				if st.monthGrid {
					st.viewYear++
				} else {
					st.viewYear, st.viewMonth = shiftCalendarMonth(st.viewYear, st.viewMonth, 1)
				}
			},
		})
	})
}

func (rc *calendarRenderCtx) buildMonthGrid(c *ui.Context) {
	p, st, key := rc.p, rc.st, rc.spec.Key
	ui.Column(c.Key(key+"-cal-months")).FillWidth().Gap(theme.Space6).Padding(theme.Space4, 0).Children(func() {
		for row := range 4 {
			ui.Row(c).FillWidth().Gap(theme.Space6).Children(func() {
				for col := range 3 {
					m := time.Month(row*3 + col + 1)
					label := i18n.FormatDate(rc.fmtLocale, time.Date(st.viewYear, m, 1, 0, 0, 0, 0, time.Local), i18n.DateOptions{Skeleton: "MMM"})
					btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-cal-m-%d", key, m))).
						Grow(1).MinWidth(0).Height(32).Radius(p.RSM).Center().
						Cursor(ui.CursorPointer).Label(label)
					bg, fg, weight := ui.Transparent, p.Ink, theme.WeightRegular
					if m == st.viewMonth {
						bg, fg, weight = p.AccentDim, p.Accent, theme.WeightMedium
					} else if btn.Hovered() {
						bg = p.CardHover
					}
					p.Hover(btn.Background(bg)).Children(func() {
						ui.Text(c, label).FontSize(theme.FontSmall).FontWeight(weight).TextColor(fg).SingleLine()
					})
					choice := m
					btn.OnClick(func() {
						st.viewMonth = choice
						st.monthGrid = false
					})
				}
			})
		}
	})
}

func (rc *calendarRenderCtx) activeRangeBand() (lo, hi time.Time, ok bool) {
	if rc.hasStart && rc.hasEnd && !rc.endDate.Before(rc.startDate) {
		return rc.startDate, rc.endDate, true
	}
	if rc.st.activeSlot == dateSlotEnd && rc.hasStart && rc.hasHover {
		if rc.hoverDate.Before(rc.startDate) {
			return rc.hoverDate, rc.startDate, true
		}
		return rc.startDate, rc.hoverDate, true
	}
	return time.Time{}, time.Time{}, false
}

func (rc *calendarRenderCtx) buildDayGrid(c *ui.Context) {
	p, st := rc.p, rc.st
	weekdays := i18n.Weekdays(rc.fmtLocale, i18n.Short, true)
	first := int(rc.reg.FirstWeekday)
	monthStart := time.Date(st.viewYear, st.viewMonth, 1, 0, 0, 0, 0, time.Local)
	gridStart := monthStart.AddDate(0, 0, -((int(monthStart.Weekday()) - first + 7) % 7))
	bandLo, bandHi, hasBand := rc.activeRangeBand()

	nextHover := ""
	ui.Column(c.Key(rc.spec.Key + "-cal-grid")).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			for i := range 7 {
				wd := weekdays[(first+i)%7]
				ui.Box(c).Grow(1).MinWidth(0).Height(22).Center().Role(ui.RoleColumnHeader).Children(func() {
					ui.Text(c, wd).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
				})
			}
		})

		for week := range 6 {
			ui.Row(c).FillWidth().Role(ui.RoleRow).Children(func() {
				for col := range 7 {
					day := gridStart.AddDate(0, 0, week*7+col)
					iso := formatISODate(day)
					inMonth := day.Month() == st.viewMonth
					isToday := sameISODay(day, rc.now)
					isEndpoint := (rc.hasStart && sameISODay(day, rc.startDate)) || (rc.hasEnd && sameISODay(day, rc.endDate))
					inBand := hasBand && !day.Before(bandLo) && !day.After(bandHi)

					cell := ui.ButtonBase(c.Key(rc.spec.Key + "-day-" + iso)).
						Grow(1).MinWidth(0).Height(28).Radius(p.RSM).Center().
						Cursor(ui.CursorPointer).Label(iso)
					hovered := cell.Hovered()
					if hovered {
						nextHover = iso
					}

					bg, fg, weight := ui.Transparent, p.Ink, theme.WeightRegular
					if !inMonth {
						fg = p.InkFaint.Alpha(0.50)
					}
					switch {
					case isEndpoint:
						bg, fg, weight = p.Accent, p.OnAccent, theme.WeightMedium
					case inBand:
						bg = p.AccentDim
						if inMonth {
							fg = p.Ink
						} else {
							fg = p.InkMuted
						}
					case hovered:
						bg, fg = p.CardHover, p.Ink
					}
					if isToday && !isEndpoint {
						cell.Border(1, p.Accent.Alpha(0.55))
						if inMonth {
							fg, weight = p.Accent, theme.WeightMedium
						}
					}
					p.Hover(cell.Background(bg)).Children(func() {
						ui.Text(c, fmt.Sprintf("%d", day.Day())).FontSize(theme.FontSmall).
							FontWeight(weight).FontFeatures("tnum").TextColor(fg).SingleLine()
					})

					pickedDay := day
					cell.OnClick(func() {
						if applyCalendarDayPick(st, rc.spec, pickedDay) {
							rc.setOpen(false)
						}
					})
				}
			})
		}
	})
	st.hoverISO = nextHover
}

func (rc *calendarRenderCtx) buildFooter(c *ui.Context) {
	p, st := rc.p, rc.st
	ui.Row(c.Key(rc.spec.Key+"-cal-footer")).FillWidth().AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Padding(theme.Space8, 0, 0, 0).Children(func() {
		action.Button(c, p, action.ButtonSpec{
			Key: rc.spec.Key + "-cal-today", Label: rc.copy.today, Tone: action.ToneGhost, Size: action.SizeSM,
			OnClick: func() {
				st.monthGrid = false
				today := time.Date(rc.now.Year(), rc.now.Month(), rc.now.Day(), 0, 0, 0, 0, time.Local)
				if applyCalendarDayPick(st, rc.spec, today) {
					rc.setOpen(false)
				}
			},
		})
		ui.Spacer(c)
		action.Button(c, p, action.ButtonSpec{
			Key: rc.spec.Key + "-cal-clear", Label: rc.copy.clear, Tone: action.ToneGhost, Size: action.SizeSM,
			Disabled: rc.startStr == "" && rc.endStr == "",
			OnClick: func() {
				if rc.spec.Start != nil {
					*rc.spec.Start = ""
				}
				if rc.spec.End != nil {
					*rc.spec.End = ""
				}
				st.activeSlot = dateSlotStart
				st.hoverISO = ""
				if rc.spec.OnChange != nil {
					rc.spec.OnChange()
				}
			},
		})
	})
}
