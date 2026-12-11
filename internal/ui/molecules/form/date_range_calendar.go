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
	"plume/internal/ui/atoms/primitive"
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

func calendarLocaleFormat(c *ui.Context, lang string) (i18n.Region, string) {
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
	r                             ui.Reader[theme.Palette]
	c                             *ui.Context
	spec                          DateRangeSpec
	st                            *dateRangeState
	reg                           i18n.Region
	fmtLocale, startLabel, endLbl string
	now                           time.Time
	setOpen                       func(bool)
}

func (rc *calendarRenderCtx) copy() calendarCopy {
	return calendarStrings(rc.c.Locale())
}

func renderDateRangeCalendarPopover(spec DateRangeSpec, st *dateRangeState, startLabel, endLabel string, now time.Time, setOpen func(bool)) {
	rc := &calendarRenderCtx{
		r: theme.Reader(), c: ui.Current(), spec: spec, st: st,
		startLabel: startLabel, endLbl: endLabel, now: now, setOpen: setOpen,
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:       spec.Key + "-calendar-popover",
		Anchor:    st.anchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     276,
		Surface:   overlay.SurfacePanel,
		NoScroll:  true,
		Role:      ui.RoleDialog,
		Label:     func() string { return startLabel + " – " + endLabel },
		OnClose:   func() { setOpen(false) },
		Body: func(_ ui.Element) {
			// 星期与月份名按语言格式化后直接成文：以语言为键只重建日历内容，避免构建体读语言触发整窗视图重建。
			ui.DynamicOn(rc.c.Locale, func(lang string) {
				rc.reg, rc.fmtLocale = calendarLocaleFormat(rc.c, lang)
				ui.Column().Key(spec.Key+"-cal-body").Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8)).Children(func() {
					rc.buildSlotTabs()
					rc.buildNavHeader()
					ui.Show(st.monthGrid, rc.buildMonthGrid, rc.buildDayGrid)
					rc.buildFooter()
				})
			})
		},
	})
}

func (rc *calendarRenderCtx) buildSlotTabs() {
	r, st := rc.r, rc.st
	renderTab := func(slot uint8, tabKey, title string, valSig *ui.Signal[string]) {
		isActive := func() bool { return st.activeSlot.Get() == slot }
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:     tabKey,
			Label:   func() string { return title },
			Tone:    primitive.ToneBare,
			Radius:  primitive.RadiusSM,
			Padding: s.Padding(5, theme.Space8),
			Active:  isActive,
			ExtraStyle: []s.Attr{
				s.Grow(1), s.MinWidth(0), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					ab := cur.Accent.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix))
					return s.Of(
						s.Background(cur.Input), s.BorderColor(cur.LineSoft),
						s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.Line)),
						s.When(isActive, s.Background(cur.AccentDim), s.BorderColor(ab), s.Hover(s.Background(cur.AccentDim), s.BorderColor(ab))),
						theme.HoverAttr(cur.Animating),
					)
				}),
			},
			OnClick: func() {
				st.activeSlot.Set(slot)
				st.monthGrid.Set(false)
				st.syncViewMonth(slot, rc.now)
			},
			Children: func(primitive.InteractiveState) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
					ui.Text(title).Style(s.FontSize(theme.FontMicro), s.SingleLine(true), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
						if isActive() {
							return cur.Accent
						}
						return cur.InkFaint
					})))
					ui.Text(func() string {
						if v := strings.TrimSpace(valSig.Get()); v != "" {
							return v
						}
						return rc.copy().placeholder
					}).Style(
						s.FontSize(theme.FontCaption),
						s.FontWeight(theme.WeightMedium),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
							if strings.TrimSpace(valSig.Get()) == "" {
								return cur.InkFaint
							}
							return cur.Ink
						})),
					)
				})
			},
		})
	}
	ui.Row().Key(rc.spec.Key+"-cal-tabs").Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
		renderTab(dateSlotStart, rc.spec.Key+"-cal-tab-start", rc.startLabel, st.start)
		ui.Text("→").Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
		renderTab(dateSlotEnd, rc.spec.Key+"-cal-tab-end", rc.endLbl, st.end)
	})
}

func (rc *calendarRenderCtx) buildNavHeader() {
	r, st, key := rc.r, rc.st, rc.spec.Key
	titleFn := func() string {
		y := st.viewYear.Get()
		if st.monthGrid.Get() {
			return fmt.Sprintf("%d%s", y, rc.copy().yearSuffix)
		}
		return i18n.FormatDate(rc.fmtLocale, time.Date(y, st.viewMonth.Get(), 1, 0, 0, 0, 0, time.Local), i18n.DateOptions{Skeleton: "yMMMM"})
	}
	step := func(delta int) {
		if st.monthGrid.Peek() {
			st.viewYear.Set(st.viewYear.Peek() + delta)
			return
		}
		y, m := shiftCalendarMonth(st.viewYear.Peek(), st.viewMonth.Peek(), delta)
		st.viewYear.Set(y)
		st.viewMonth.Set(m)
	}
	navLabel := func(monthStr, yearStr func(calendarCopy) string) func() string {
		return func() string {
			if st.monthGrid.Get() {
				return yearStr(rc.copy())
			}
			return monthStr(rc.copy())
		}
	}
	renderNavBtn := func(btnKey string, icon *ui.SVG, delta int, monthStr, yearStr func(calendarCopy) string) {
		action.IconButton(action.IconSpec{
			Key:      btnKey,
			Icon:     icon,
			Size:     26,
			IconSize: 14,
			Radius:   r.Peek().RSM,
			Label:    navLabel(monthStr, yearStr),
			OnClick:  func() { step(delta) },
		})
	}
	ui.Row().Key(key+"-cal-nav").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
		renderNavBtn(
			key+"-cal-prev",
			icons.ChevronLeft,
			-1,
			func(c calendarCopy) string { return c.prevMonth },
			func(c calendarCopy) string { return c.prevYear },
		)
		ui.Spacer()
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:      key + "-cal-title",
			Label:    titleFn,
			Tone:     primitive.ToneGhost,
			Radius:   primitive.RadiusSM,
			Height:   26,
			Padding:  s.Padding(0, theme.Space8),
			Align:    s.Center,
			Justify:  s.Center,
			Expanded: st.monthGrid.Get,
			OnClick:  func() { st.monthGrid.Set(!st.monthGrid.Peek()) },
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Text(titleFn).Style(
						s.FontSize(theme.FontControl),
						s.FontWeight(theme.WeightSemibold),
						s.FontFeatures("tnum"),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
						s.SingleLine(true),
					)
					iconCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted })
					ui.Show(st.monthGrid, func() {
						ui.Icon(icons.ChevronUp).Style(s.Width(12), s.Height(12), s.TextColor(iconCol), s.NoShrink(true))
					}, func() {
						ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(iconCol), s.NoShrink(true))
					})
				})
			},
		})
		ui.Spacer()
		renderNavBtn(
			key+"-cal-next",
			icons.Chevron,
			1,
			func(c calendarCopy) string { return c.nextMonth },
			func(c calendarCopy) string { return c.nextYear },
		)
	})
}

func (rc *calendarRenderCtx) buildMonthGrid() {
	st, key := rc.st, rc.spec.Key
	ui.DynamicOn(st.viewYear.Get, func(year int) {
		ui.Column().Key(key+"-cal-months").Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Padding(theme.Space4, 0)).Children(func() {
			for row := range 4 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					for col := range 3 {
						choice := time.Month(row*3 + col + 1)
						label := i18n.FormatDate(rc.fmtLocale, time.Date(year, choice, 1, 0, 0, 0, 0, time.Local), i18n.DateOptions{Skeleton: "MMM"})
						isCur := func() bool { return st.viewMonth.Get() == choice }
						primitive.ClickableBox(primitive.ClickableBoxSpec{
							Key:        fmt.Sprintf("%s-cal-m-%d", key, choice),
							Label:      func() string { return label },
							Tone:       primitive.ToneActiveAccent,
							Radius:     primitive.RadiusSM,
							Height:     32,
							Align:      s.Center,
							Justify:    s.Center,
							Active:     isCur,
							ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
							OnClick: func() {
								st.viewMonth.Set(choice)
								st.monthGrid.Set(false)
							},
							Children: func(st primitive.InteractiveState) {
								ui.Text(label).Style(
									s.FontSize(theme.FontSmall),
									s.FontWeight(func() s.Weight {
										if st.Active() {
											return theme.WeightMedium
										}
										return theme.WeightRegular
									}),
									s.SingleLine(true),
								)
							},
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

func (rc *calendarRenderCtx) dayCellAttr(p theme.Palette, day time.Time, inMonth, isToday bool, rs calendarRangeState) s.Attr {
	isEndpoint := (rs.hasStart && sameISODay(day, rs.startDate)) || (rs.hasEnd && sameISODay(day, rs.endDate))
	inBand := rs.hasBand && !day.Before(rs.bandLo) && !day.After(rs.bandHi)
	bg, fg, weight := s.Transparent, p.Ink, theme.WeightRegular
	if !inMonth {
		fg = p.InkFaint.Alpha(0.50)
	}
	attrs := make([]s.Attr, 0, 8)
	attrs = append(attrs, s.Radius(p.RSM), theme.HoverAttr(p.Animating))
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
	r, st := rc.r, rc.st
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
						ui.Text(wd).Style(s.FontSize(theme.FontLabel), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.SingleLine(true))
					})
				}
			})

			for week := range 6 {
				ui.Row().Style(s.Width(s.Fill)).Role(ui.RoleRow).Children(func() {
					for col := range 7 {
						day := gridStart.AddDate(0, 0, week*7+col)
						iso := formatISODate(day)
						inMonth, isToday := day.Month() == viewMonth, sameISODay(day, rc.now)
						primitive.ClickableBox(primitive.ClickableBoxSpec{
							Key:     rc.spec.Key + "-day-" + iso,
							Label:   func() string { return iso },
							Tone:    primitive.ToneBare,
							Radius:  primitive.RadiusSM,
							Height:  28,
							Align:   s.Center,
							Justify: s.Center,
							ExtraStyle: []s.Attr{
								s.Grow(1), s.MinWidth(0),
								s.Dynamic(func() s.Attr {
									return rc.dayCellAttr(r.Get(), day, inMonth, isToday, rangeMemo.Get())
								}),
							},
							OnHover: func(in bool) {
								if in {
									st.hoverISO.Set(iso)
								} else if st.hoverISO.Peek() == iso {
									st.hoverISO.Set("")
								}
							},
							OnClick: func() {
								if applyCalendarDayPick(st, day) {
									rc.setOpen(false)
								}
								if rc.spec.OnChange != nil {
									rc.spec.OnChange()
								}
							},
							Children: func(primitive.InteractiveState) {
								ui.Textf("%d", day.Day()).Style(
									s.FontSize(theme.FontSmall), s.FontFeatures("tnum"), s.SingleLine(true),
								)
							},
						})
					}
				})
			}
		})
	})
}

func (rc *calendarRenderCtx) buildFooter() {
	r, st := rc.r, rc.st
	ui.Row().Key(rc.spec.Key+"-cal-footer").Style(
		s.Width(s.Fill), s.Align(s.Center),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		action.Button(action.ButtonSpec{
			Key:   rc.spec.Key + "-cal-today",
			Label: func() string { return rc.copy().today },
			Tone:  action.ToneGhost,
			Size:  action.SizeSM,
			OnClick: func() {
				st.monthGrid.Set(false)
				if applyCalendarDayPick(st, time.Date(rc.now.Year(), rc.now.Month(), rc.now.Day(), 0, 0, 0, 0, time.Local)) {
					rc.setOpen(false)
				}
				if rc.spec.OnChange != nil {
					rc.spec.OnChange()
				}
			},
		})
		ui.Spacer()
		action.Button(action.ButtonSpec{
			Key:      rc.spec.Key + "-cal-clear",
			Label:    func() string { return rc.copy().clear },
			Tone:     action.ToneGhost,
			Size:     action.SizeSM,
			Disabled: func() bool { return strings.TrimSpace(st.start.Get()) == "" && strings.TrimSpace(st.end.Get()) == "" },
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
}
