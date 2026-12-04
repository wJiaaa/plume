// trace_timeline.go 渲染调用轨迹的 40px 两行可框选时间线（request 与 tool-call）及按轮折叠的轨迹条目列表。
package diagnostics

import (
	"fmt"
	"math"
	"strconv"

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

func timelineBounds(all []corediag.Entry) (calls []corediag.Entry, fromMs, toMs int64) {
	for _, e := range all {
		if e.Source != corediag.SourceRequest && e.Source != corediag.SourceToolCall {
			continue
		}
		calls = append(calls, e)
		start := entryStartMs(e)
		end := entryEndMs(e)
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
	s := entryStartMs(e)
	if e.DurationMs > 0 {
		return s + e.DurationMs
	}
	return s + 1
}

// buildTraceTimeline 渲染 40px 两行可框选时间线：上行 request、下行 tool-call，支持水平框选时间范围与单条点击定位。
func buildTraceTimeline(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, all []corediag.Entry, lbl Labels) {
	calls, fromMs, toMs := timelineBounds(all)
	if len(calls) == 0 {
		return
	}
	span := float64(max(int64(1), toMs-fromMs))

	ui.Column(c.Key("diag-trace-tl-wrap")).FillWidth().Shrink(0).
		Padding(theme.Space6, theme.Space12, theme.Space2, theme.Space12).Gap(theme.Space4).Children(func() {
		track := ui.Box(c.Key("diag-trace-timeline")).FillWidth().Height(statediag.TimelineHeight).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Label(lbl.TimelineLabel).Clip()
		trackW := track.Bounds().W
		posToMs := func(x float32) int64 {
			if trackW <= 0 {
				return fromMs
			}
			frac := float64(min(float32(1), max(float32(0), x/trackW)))
			return fromMs + int64(math.Round(frac*span))
		}

		// 水平框选时间范围（同时完整处理取消与松手清态）。
		track.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button != 0 {
					return false
				}
				st.TimelineDragging = true
				st.TimelineStartX = ev.X
				st.TimelineStartMs = posToMs(ev.X)
				return true
			case ui.InputPointerMove:
				if !st.TimelineDragging {
					return false
				}
				if abs32(ev.X-st.TimelineStartX) >= timelineDragThresh {
					st.SetTimeRange(st.TimelineStartMs, posToMs(ev.X))
				}
				return true
			case ui.InputPointerUp:
				if !st.TimelineDragging {
					return false
				}
				if !ev.Canceled && abs32(ev.X-st.TimelineStartX) >= timelineDragThresh {
					st.SetTimeRange(st.TimelineStartMs, posToMs(ev.X))
				}
				st.TimelineDragging = false
				return true
			}
			return false
		})
		if track.PressCanceled() {
			st.TimelineDragging = false
		}

		track.Children(func() {
			if trackW > 0 {
				for _, raw := range calls {
					ent := raw
					startFrac := float32(float64(entryStartMs(ent)-fromMs) / span)
					durFrac := float32(float64(max(int64(1), entryEndMs(ent)-entryStartMs(ent))) / span)
					left := max(float32(0), startFrac*trackW)
					w := max(timelineMinBarPx, durFrac*trackW)
					if left+w > trackW {
						w = max(timelineMinBarPx, trackW-left)
					}
					top := timelineReqTop
					barCol := p.Accent
					if ent.Source == corediag.SourceToolCall {
						top = timelineToolTop
						barCol = p.Ok
					}
					if ent.Status == corediag.StatusError {
						barCol = p.Danger
					}
					selected := st.SelectedEntryID == ent.ID
					bar := ui.ButtonBase(c.Key("diag-tl-bar-" + ent.ID)).Absolute().Left(left).Top(top).
						Width(w).Height(timelineBarHeight).Radius(p.RXS).
						Cursor(ui.CursorPointer).Label(ent.Summary).Tooltip(timelineTip(ent))
					opacity := float32(0.68)
					if selected || bar.Hovered() {
						opacity = 1
						bar.Border(1, p.InkMuted)
					}
					p.Hover(bar.Background(barCol).Opacity(opacity))
					bar.OnClick(func() {
						st.SelectEntry(ent)
					})
				}
				if st.TimeRange != nil {
					lFrac := float32(float64(st.TimeRange.From-fromMs) / span)
					rFrac := float32(float64(st.TimeRange.To-fromMs) / span)
					lPx := max(float32(0), min(trackW, lFrac*trackW))
					rPx := max(lPx+2, min(trackW, rFrac*trackW))
					ui.Box(c.Key("diag-tl-range")).Absolute().Left(lPx).Top(0).Bottom(0).Width(rPx-lPx).
						Background(p.AccentDim).Border(1, p.Accent).IgnoreInput(true)
				}
			}
		})

		ui.Row(c.Key("diag-trace-tl-foot")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, FormatMillisClock(fromMs)).FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
			ui.Spacer(c)
			if st.TimeRange != nil {
				action.Button(c, p, action.ButtonSpec{
					Key:     "diag-tl-clear-range",
					Label:   lbl.ClearRange,
					Tone:    action.ToneGhost,
					Size:    action.SizeXS,
					OnClick: st.ClearTimeRange,
				})
				ui.Spacer(c)
			}
			ui.Text(c, FormatDurationMs(toMs-fromMs)).FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
		})
	})
}

func buildTraceList(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, filtered []corediag.Entry, lbl Labels, ic Icons) {
	rows := st.BuildTraceRows(filtered)
	scroller := ui.Scroll(c.Key("diag-trace-list-scroll")).Grow(1).MinWidth(0).FillHeight().MinHeight(0).
		TrackScroll(&st.ListScroll).
		ScrollbarStyle(layout.SubtleScrollbarStyle(p, 8))

	// 向上滚轮自动取消跟随最新；跟随且未选详情时滚到底部。
	scroller.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && ev.DY < 0 {
			st.FollowLatest = false
		}
		return false
	})
	if st.FollowLatest && st.SelectedEntryID == "" && st.ListScroll.MaxY > 0 {
		st.ListScroll.Y = st.ListScroll.MaxY
	}

	scroller.Children(func() {
		ui.Column(c.Key("diag-trace-rows")).FillWidth().Padding(theme.Space2, theme.Space6, theme.Space12, theme.Space6).
			Gap(2).Children(func() {
			for idx, row := range rows {
				if row.Entry == nil {
					buildTurnHeaderRow(c, p, st, row.Turn, idx, lbl, ic)
					continue
				}
				buildTraceEntryRow(c, p, st, *row.Entry, lbl)
			}
		})
	})
}

func buildTurnHeaderRow(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, turn, idx int, lbl Labels, ic Icons) {
	open := !st.CollapsedTurns[turn]
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("diag-turn-%d-%d", turn, idx))).FillWidth().Height(traceRowHeight).
		Padding(0, theme.Space10).Radius(p.RSM).Cursor(ui.CursorPointer).
		Label(lbl.TurnLabel(turn)).Expanded(open)
	bg := p.Card
	if btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg))
	btn.OnClick(func() {
		st.ToggleTurnCollapse(turn)
	})
	btn.Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			rot := float32(0)
			if open {
				rot = 90
			}
			ui.Icon(c, ic.Chevron).Size(12, 12).TextColor(p.InkFaint).Rotate(rot).Shrink(0)
			ui.Text(c, lbl.TurnLabel(turn)).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
				TextColor(p.InkFaint).SingleLine()
		})
	})
}

func buildTraceEntryRow(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, ent corediag.Entry, lbl Labels) {
	selected := st.SelectedEntryID == ent.ID
	summary := ent.Summary
	if summary == "" {
		if ent.Source == corediag.SourceLifecycle {
			if ent.Status == corediag.StatusDone {
				summary = lbl.EndedTurn
			} else {
				summary = lbl.StartedTurn
			}
		} else {
			summary = lbl.SourceText(ent.Source)
		}
	}

	row := ui.ButtonBase(c.Key("diag-entry-"+ent.ID)).FillWidth().Height(traceRowHeight).
		Padding(0, theme.Space10).Radius(p.RSM).Cursor(ui.CursorPointer).
		Label(fmt.Sprintf("#%d %s %s", ent.Seq, lbl.SourceText(ent.Source), summary))
	if st.TargetEntryID == ent.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
		st.TargetEntryID = ""
	}
	bg := ui.Transparent
	if selected || row.Pressed() {
		bg = p.CardHover
	} else if row.Hovered() {
		bg = p.CardHover.Alpha(0.65)
	}
	p.Hover(row.Background(bg))
	row.OnClick(func() {
		st.SelectEntry(ent)
	})
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, strconv.FormatInt(ent.Seq, 10)).Width(28).TextAlign(ui.End).
				FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(0)
			feedback.StatusDot(c, 6, traceStatusColor(p, ent.Status), false)
			ui.Text(c, lbl.SourceText(ent.Source)).Width(74).FontSize(theme.FontCaption).
				TextColor(p.InkFaint).SingleLine().Ellipsis("…").Shrink(0)
			ui.Text(c, summary).FontSize(theme.FontSmall).TextColor(p.InkMuted).
				SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if ent.DurationMs > 0 {
				ui.Text(c, FormatDurationMs(ent.DurationMs)).FontSize(theme.FontCaption).
					FontFeatures("tnum").TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
		})
	})
}

func traceStatusColor(p theme.Palette, st corediag.Status) ui.Color {
	switch st {
	case corediag.StatusRunning:
		return p.Accent
	case corediag.StatusDone:
		return p.Ok
	case corediag.StatusError:
		return p.Danger
	case corediag.StatusCancelled, corediag.StatusInterrupted:
		return p.Warning
	default:
		return p.InkFaint
	}
}

func timelineTip(e corediag.Entry) string {
	if e.DurationMs > 0 {
		return e.Summary + "\n" + FormatDurationMs(e.DurationMs)
	}
	return e.Summary
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
