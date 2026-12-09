// trace_timeline.go 渲染调用轨迹的 40px 两行可框选时间线（request 与 tool-call）及按轮折叠的轨迹条目列表。
package diagnostics

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

const (
	timelineBarHeight  float32 = 10
	timelineMinBarPx   float32 = 3
	timelineReqTop     float32 = 5
	timelineToolTop    float32 = 23
	traceRowHeight     float32 = 34
	timelineDragThresh float32 = 4
)

type traceRowKey struct {
	isTurn  bool
	turn    int
	turnIdx int
	entryID string
}

func timelineBounds(all []corediag.Entry) (calls []corediag.Entry, fromMs, toMs int64) {
	for _, e := range all {
		if e.Source != corediag.SourceRequest && e.Source != corediag.SourceToolCall {
			continue
		}
		calls = append(calls, e)
		start, end := entryStartMs(e), entryEndMs(e)
		if fromMs == 0 || start < fromMs {
			fromMs = start
		}
		if end > toMs {
			toMs = end
		}
	}
	if toMs <= fromMs {
		toMs = fromMs + 1
	}
	return calls, fromMs, toMs
}

func entryStartMs(e corediag.Entry) int64 {
	if e.StartedAt > 0 {
		return e.StartedAt
	}
	return e.TS
}

func entryEndMs(e corediag.Entry) int64 {
	if e.FinishedAt > 0 {
		return e.FinishedAt
	}
	st := entryStartMs(e)
	if e.DurationMs > 0 {
		return st + e.DurationMs
	}
	return st + 1
}

// buildTraceTimeline 渲染 40px 两行可框选时间线：上行 request、下行 tool-call，支持水平框选时间范围与单条点击定位。
func buildTraceTimeline(
	st *statediag.TracePanelState, bridge *traceBridge, allEntries func() []corediag.Entry, lbl Labels,
) {
	pal := theme.Reader()
	hasCalls := ui.NewMemo(func() bool { calls, _, _ := timelineBounds(allEntries()); return len(calls) > 0 })
	ui.Show(hasCalls, func() {
		callIDs := ui.NewMemoFunc(func() []string {
			calls, _, _ := timelineBounds(allEntries())
			out := make([]string, len(calls))
			for i, e := range calls {
				out[i] = e.ID
			}
			return out
		}, slices.Equal)

		ui.Column().Key("diag-trace-tl-wrap").Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(theme.Space6, theme.Space12, theme.Space2, theme.Space12), s.Gap(theme.Space4),
		).Children(func() {
			track := ui.Box().Key("diag-trace-timeline").Style(
				s.Width(s.Fill), s.Height(statediag.TimelineHeight),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })), s.Overflow(s.Clip),
			).Label(lbl.TimelineLabel)
			trackSize := track.Size()
			bindTimelinePointer(track, st, bridge)

			track.Children(func() {
				ui.Show(func() bool { return trackSize.Get().Width > 0 }, func() {
					ui.For(callIDs, func(id string) string { return id }, func(entID string) {
						buildTimelineBar(bridge, entID, trackSize, allEntries)
					})
					buildTimelineRangeOverlay(st, bridge, trackSize, allEntries)
				})
			})

			footMeta := s.Of(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.SingleLine(true))
			ui.Row().Key("diag-trace-tl-foot").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(func() string { _, fromMs, _ := timelineBounds(allEntries()); return FormatMillisClock(fromMs) }).Style(footMeta)
				ui.Spacer()
				ui.Show(func() bool { _ = bridge.rev.Get(); return st.TimeRange != nil }, func() {
					action.Button(action.ButtonSpec{
						Key: "diag-tl-clear-range", Label: lbl.ClearRange, Tone: action.ToneGhost, Size: action.SizeXS,
						OnClick: func() { st.ClearTimeRange(); bridge.bump() },
					})
					ui.Spacer()
				})
				ui.Text(func() string { _, fromMs, toMs := timelineBounds(allEntries()); return FormatDurationMs(toMs - fromMs) }).Style(footMeta)
			})
		})
	})
}

func bindTimelinePointer(track ui.Element, st *statediag.TracePanelState, bridge *traceBridge) {
	posToMs := func(x float32) int64 {
		_, fromMs, toMs := timelineBounds(bridge.entriesFn())
		trackW := track.Bounds().W
		if trackW <= 0 {
			return fromMs
		}
		span := float64(max(int64(1), toMs-fromMs))
		frac := float64(min(float32(1), max(float32(0), x/trackW)))
		return fromMs + int64(math.Round(frac*span))
	}
	track.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				st.TimelineDragging = true
				st.TimelineStartX = ev.X
				st.TimelineStartMs = posToMs(ev.X)
			}
		case ui.PointerMove:
			if st.TimelineDragging && float32(math.Abs(float64(ev.X-st.TimelineStartX))) >= timelineDragThresh {
				st.SetTimeRange(st.TimelineStartMs, posToMs(ev.X))
				bridge.bump()
			}
		case ui.PointerRelease:
			if st.TimelineDragging {
				if float32(math.Abs(float64(ev.X-st.TimelineStartX))) >= timelineDragThresh {
					st.SetTimeRange(st.TimelineStartMs, posToMs(ev.X))
				}
				st.TimelineDragging = false
				bridge.bump()
			}
		case ui.PointerCancel:
			st.TimelineDragging = false
		}
	})
}

func buildTimelineBar(bridge *traceBridge, entID string, trackSize ui.Reader[ui.Size], allEntries func() []corediag.Entry) {
	lookupCall := func() (corediag.Entry, int64, int64, bool) {
		calls, fromMs, toMs := timelineBounds(allEntries())
		ent, ok := findEntryByID(calls, entID)
		return ent, fromMs, toMs, ok
	}
	calcGeom := func() (left, width, top float32) {
		ent, fromMs, toMs, ok := lookupCall()
		trackW := trackSize.Get().Width
		if !ok || trackW <= 0 {
			return 0, timelineMinBarPx, timelineReqTop
		}
		span := float64(max(int64(1), toMs-fromMs))
		left = max(float32(0), float32(float64(entryStartMs(ent)-fromMs)/span)*trackW)
		width = max(timelineMinBarPx, float32(float64(max(int64(1), entryEndMs(ent)-entryStartMs(ent)))/span)*trackW)
		if left+width > trackW {
			width = max(timelineMinBarPx, trackW-left)
		}
		top = timelineReqTop
		if ent.Source == corediag.SourceToolCall {
			top = timelineToolTop
		}
		return left, width, top
	}

	pal := theme.Reader()
	initEnt, _ := findEntryByID(bridge.entriesFn(), entID)
	ui.ButtonBase().Key("diag-tl-bar-"+entID).Style(
		s.Position(s.Absolute),
		s.Left(func() s.Length { l, _, _ := calcGeom(); return s.Px(l) }),
		s.Top(func() s.Length { _, _, t := calcGeom(); return s.Px(t) }),
		s.Width(func() s.Length { _, w, _ := calcGeom(); return s.Px(w) }),
		s.Height(timelineBarHeight), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			cur := pal.Get()
			ent, _, _, _ := lookupCall()
			if ent.Status == corediag.StatusError {
				return cur.Danger
			}
			if ent.Source == corediag.SourceToolCall {
				return cur.Ok
			}
			return cur.Accent
		}),
		s.Opacity(0.68),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			activeBar := s.Of(s.Opacity(1), s.BorderWidth(1), s.BorderColor(cur.InkMuted))
			attrs := []s.Attr{s.Radius(cur.RXS), s.Hover(activeBar), theme.HoverAttr(cur.Animating)}
			if bridge.selectedID.Get() == entID {
				attrs = append(attrs, activeBar)
			}
			return s.Of(attrs...)
		}),
	).Label(func() string { ent, _, _, _ := lookupCall(); return ent.Summary }).
		Tooltip(timelineTip(initEnt)).
		OnClick(func() {
			if ent, ok := findEntryByID(bridge.entriesFn(), entID); ok {
				bridge.selectEntry(ent)
			}
		})
}

func buildTimelineRangeOverlay(st *statediag.TracePanelState, bridge *traceBridge, trackSize ui.Reader[ui.Size], allEntries func() []corediag.Entry) {
	pal := theme.Reader()
	ui.Show(func() bool { _ = bridge.rev.Get(); return st.TimeRange != nil }, func() {
		rangeGeom := func() (lPx, width float32) {
			_ = bridge.rev.Get()
			tr, trackW := st.TimeRange, trackSize.Get().Width
			if tr == nil || trackW <= 0 {
				return 0, 0
			}
			_, fromMs, toMs := timelineBounds(allEntries())
			span := float64(max(int64(1), toMs-fromMs))
			lPx = max(float32(0), min(trackW, float32(float64(tr.From-fromMs)/span)*trackW))
			rPx := max(lPx+2, min(trackW, float32(float64(tr.To-fromMs)/span)*trackW))
			return lPx, rPx - lPx
		}
		ui.Box().Key("diag-tl-range").Style(
			s.Position(s.Absolute), s.Top(0), s.Bottom(0),
			s.Left(func() s.Length { l, _ := rangeGeom(); return s.Px(l) }),
			s.Width(func() s.Length { _, w := rangeGeom(); return s.Px(w) }),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.AccentDim })),
			s.BorderWidth(1), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
		).IgnoreInput(true)
	})
}

func buildTraceList(
	st *statediag.TracePanelState, bridge *traceBridge, filteredEntries func() []corediag.Entry, lbl Labels, ic Icons,
) {
	listScroll := st.ListScrollState()
	type followSnap struct {
		follow bool
		sel    string
		maxY   float32
	}
	ui.Watch(func() followSnap {
		return followSnap{follow: bridge.followLatest.Get(), sel: bridge.selectedID.Get(), maxY: listScroll.MaxY()}
	}, func(cur, _ followSnap) {
		if cur.follow && cur.sel == "" && cur.maxY > 0 {
			listScroll.ScrollTo(0, cur.maxY)
		}
	})

	rowKeys := ui.NewMemoFunc(func() []traceRowKey {
		rows := st.BuildTraceRows(filteredEntries())
		out := make([]traceRowKey, 0, len(rows))
		for idx, r := range rows {
			if r.Entry == nil {
				out = append(out, traceRowKey{isTurn: true, turn: r.Turn, turnIdx: idx})
			} else {
				out = append(out, traceRowKey{entryID: r.Entry.ID})
			}
		}
		return out
	}, slices.Equal)

	layout.NativeScroll("diag-trace-list-scroll", listScroll, layout.NativeScrollOptions{
		TopInset: 4, BottomInset: 4,
		OnScrollEvent: func(ev ui.ScrollEvent) {
			if ev.DY < 0 {
				st.FollowLatest = false
				bridge.followLatest.Set(false)
			}
		},
	}, func() {
		ui.Column().Key("diag-trace-rows").Style(
			s.Width(s.Fill), s.Padding(theme.Space2, theme.Space6, theme.Space12, theme.Space6), s.Gap(2),
		).Children(func() {
			ui.For(rowKeys, func(k traceRowKey) traceRowKey { return k }, func(k traceRowKey) {
				if k.isTurn {
					buildTurnHeaderRow(st, bridge, k.turn, k.turnIdx, lbl, ic)
					return
				}
				buildTraceEntryRow(st, bridge, k.entryID, filteredEntries, lbl)
			})
		})
	}).Style(s.MinWidth(0), s.Height(s.Fill))
}

func buildTurnHeaderRow(st *statediag.TracePanelState, bridge *traceBridge, turn, idx int, lbl Labels, ic Icons) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	isOpen := func() bool { _ = bridge.rev.Get(); return !st.CollapsedTurns[turn] }
	ui.ButtonBase().Key(fmt.Sprintf("diag-turn-%d-%d", turn, idx)).Style(
		s.Width(s.Fill), s.Height(traceRowHeight), s.Padding(0, theme.Space10), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
		}),
	).Label(lbl.TurnLabel(turn)).Expanded(isOpen).OnClick(func() {
		st.ToggleTurnCollapse(turn)
		bridge.bump()
	}).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Icon(ic.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true),
				s.Rotate(func() float32 {
					if isOpen() {
						return 90
					}
					return 0
				}))
			ui.Text(lbl.TurnLabel(turn)).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(inkFaint), s.SingleLine(true))
		})
	})
}

func buildTraceEntryRow(st *statediag.TracePanelState, bridge *traceBridge, entID string, filteredEntries func() []corediag.Entry, lbl Labels) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lookup := func() (corediag.Entry, bool) { return findEntryByID(filteredEntries(), entID) }
	entrySummary := func(ent corediag.Entry) string {
		if ent.Summary != "" {
			return ent.Summary
		}
		if ent.Source == corediag.SourceLifecycle {
			if ent.Status == corediag.StatusDone {
				return lbl.EndedTurn
			}
			return lbl.StartedTurn
		}
		return lbl.SourceText(ent.Source)
	}
	row := ui.ButtonBase().Key("diag-entry-"+entID).Style(
		s.Width(s.Fill), s.Height(traceRowHeight), s.Padding(0, theme.Space10), s.Cursor(s.CursorPointer),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := s.Transparent
			if bridge.selectedID.Get() == entID {
				bg = cur.CardHover
			}
			return s.Of(s.Radius(cur.RSM), s.Background(bg), s.Hover(s.Background(cur.CardHover.Alpha(0.65))), s.Pressed(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
		}),
	).Label(func() string {
		ent, _ := lookup()
		return fmt.Sprintf("#%d %s %s", ent.Seq, lbl.SourceText(ent.Source), entrySummary(ent))
	})
	ui.Watch(bridge.targetEntryID.Get, func(target, _ string) {
		if target == entID && row.Valid() {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			st.TargetEntryID = ""
		}
	})
	row.OnClick(func() {
		if ent, ok := findEntryByID(bridge.entriesFn(), entID); ok {
			bridge.selectEntry(ent)
		}
	})
	row.Children(func() {
		faintNum := s.Of(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { ent, _ := lookup(); return strconv.FormatInt(ent.Seq, 10) }).Style(s.Width(28), s.TextAlign(s.End), faintNum)
			ui.DynamicOn(func() corediag.Status { ent, _ := lookup(); return ent.Status }, func(status corediag.Status) {
				feedback.StatusDot(6, traceStatusColor(pal.Peek(), status), false)
			})
			ui.Text(func() string { ent, _ := lookup(); return lbl.SourceText(ent.Source) }).Style(
				s.Width(74), s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true))
			ui.Text(func() string { ent, _ := lookup(); return entrySummary(ent) }).Style(
				s.FontSize(theme.FontSmall), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			ui.Show(func() bool { ent, ok := lookup(); return ok && ent.DurationMs > 0 }, func() {
				ui.Text(func() string { ent, _ := lookup(); return FormatDurationMs(ent.DurationMs) }).Style(faintNum)
			})
		})
	})
}

func timelineTip(e corediag.Entry) string {
	if e.DurationMs > 0 {
		return e.Summary + "\n" + FormatDurationMs(e.DurationMs)
	}
	return e.Summary
}
