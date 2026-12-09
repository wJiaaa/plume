// trace_detail.go 渲染调用轨迹右侧 360–720px 可拖拽+键盘左右方向键调宽的详情抽屉（内容/信息/原始、脱敏入参出参、钩子层级与关联跳转）。
package diagnostics

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func buildTraceDetailDrawer(
	st *statediag.TracePanelState,
	host TraceHost,
	bridge *traceBridge,
	allEntries func() []corediag.Entry,
	filteredEntries func() []corediag.Entry,
	narrowMemo *ui.Memo[bool],
	panelWFn func() float32,
	lbl Labels,
	ic Icons,
) {
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	lookupSelected := func() (corediag.Entry, bool) {
		selID := bridge.selectedID.Get()
		if selID == "" {
			return corediag.Entry{}, false
		}
		return findEntryByID(allEntries(), selID)
	}

	// 宽面板下左侧渲染 8px 可拖拽分栏缝（同步支持键盘左右方向键微调宽度 360–720px）。
	ui.Show(func() bool { return !narrowMemo.Get() }, func() {
		buildTraceDetailResizer(st, bridge, lbl)
	})

	drawer := ui.Column().Key("diag-trace-detail").Style(
		s.Height(s.Fill), s.MinHeight(0), s.MinWidth(0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if narrowMemo.Get() {
				return s.Grow(1)
			}
			drawerW := statediag.ClampDetailWidth(bridge.detailWidth.Get())
			if panelW := panelWFn(); panelW > 0 {
				maxAvail := panelW - 320
				if maxAvail >= statediag.DetailMinWidth && drawerW > maxAvail {
					drawerW = maxAvail
				}
			}
			return s.Of(
				s.Width(drawerW), s.NoShrink(true),
				s.BorderWidth(0, 0, 0, 1), s.BorderColor(cur.LineSoft),
			)
		}),
	).Label(lbl.Details)

	drawer.Children(func() {
		buildTraceDetailHead(st, bridge, lookupSelected, filteredEntries, lbl, ic)
		buildTraceDetailTabs(st, bridge, host.Reduced, lbl)

		layout.NativeScroll("diag-trace-detail-scroll", st.DetailScrollState(), layout.NativeScrollOptions{
			ReducedFn:   func() bool { return host.Reduced || reducedFn() },
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column().Key("diag-trace-detail-body").Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space10)).Children(func() {
				ui.Dynamic(func() {
					_ = bridge.rev.Get()
					tab := statediag.TraceDetailTab(bridge.detailTab.Get())
					entry, ok := lookupSelected()
					if !ok {
						return
					}
					switch tab {
					case statediag.TraceTabInfo:
						buildDetailInfoTab(entry, host, lbl, ic)
					case statediag.TraceTabRaw:
						buildDetailRawTab(entry, host, lbl, ic)
					default:
						buildDetailContentTab(st, bridge, entry, allEntries(), host, lbl, ic)
					}
				})
			})
		})
	})
}

func buildTraceDetailResizer(st *statediag.TracePanelState, bridge *traceBridge, lbl Labels) {
	pal := theme.Reader()
	var dragStartWinX float32

	sep := ui.ButtonBase().Key("diag-trace-resizer").Group().Style(
		s.Width(8), s.Height(s.Fill), s.NoShrink(true),
		s.Cursor(s.CursorResizeColumn), s.Background(s.Transparent),
		theme.HoverOf(pal),
	).Role(ui.RoleSeparator).Label(lbl.ResizeDetail).
		Ref(&st.DetailResizeFocus).
		FocusBind(bridge.focusField, "trace-resizer")

	sep.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			st.DetailResizing = true
			st.DetailDragStartW = statediag.ClampDetailWidth(st.DetailWidth)
			st.DetailDragAccumX = 0
			dragStartWinX = ev.Window.X
			bridge.detailResizing.Set(true)
		case ui.PointerMove:
			if !st.DetailResizing {
				return
			}
			delta := ev.Window.X - dragStartWinX
			st.DetailDragAccumX = delta
			// 抽屉在右侧，向左拖动（delta < 0）加宽，向右拖动（delta > 0）收窄。
			next := st.SetDetailWidth(st.DetailDragStartW - delta)
			bridge.detailWidth.Set(next)
		case ui.PointerRelease, ui.PointerCancel:
			if st.DetailResizing {
				st.DetailResizing = false
				st.DetailDragAccumX = 0
				bridge.detailResizing.Set(false)
			}
		}
	})

	sep.OnClick(func() {
		st.FocusField = "trace-resizer"
		bridge.focusField.Set("trace-resizer")
	})

	// 键盘左右方向键微调宽度：左键加宽 +20px，右键收窄 -20px，限位 360–720px。
	sep.OnShortcut(0, ui.KeyLeft, func() {
		next := st.StepDetailWidth(statediag.DetailStepWidth)
		bridge.detailWidth.Set(next)
	})
	sep.OnShortcut(0, ui.KeyRight, func() {
		next := st.StepDetailWidth(-statediag.DetailStepWidth)
		bridge.detailWidth.Set(next)
	})

	sep.Children(func() {
		ui.Box().Style(
			s.Width(2), s.Height(s.Fill),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				bg := s.Transparent
				if bridge.detailResizing.Get() || sep.Focused() {
					bg = cur.Accent.Alpha(0.45)
				}
				return s.Of(s.Background(bg), s.GroupHover(s.Background(cur.Accent.Alpha(0.45))), theme.HoverAttr(cur.Animating))
			}),
		).IgnoreInput(true)
	})
}

func buildTraceDetailHead(
	st *statediag.TracePanelState,
	bridge *traceBridge,
	lookupSelected func() (corediag.Entry, bool),
	filteredEntries func() []corediag.Entry,
	lbl Labels,
	ic Icons,
) {
	neighbors := func() (prevEnt, nextEnt *corediag.Entry) {
		selID := bridge.selectedID.Get()
		if selID == "" {
			return nil, nil
		}
		filtered := filteredEntries()
		for i := range filtered {
			if filtered[i].ID == selID {
				if i > 0 {
					v := filtered[i-1]
					prevEnt = &v
				}
				if i+1 < len(filtered) {
					v := filtered[i+1]
					nextEnt = &v
				}
				return prevEnt, nextEnt
			}
		}
		return nil, nil
	}
	hasPrev := ui.NewMemo(func() bool { prev, _ := neighbors(); return prev != nil })
	hasNext := ui.NewMemo(func() bool { _, next := neighbors(); return next != nil })

	ui.Row().Key("diag-trace-detail-head").Style(
		s.Width(s.Fill), s.Height(36), s.NoShrink(true),
		s.Padding(0, theme.Space8), s.Gap(theme.Space6), s.Align(s.Center),
	).Children(func() {
		action.IconButton(action.IconSpec{
			Key:      "diag-trace-detail-close",
			Icon:     ic.Back,
			Label:    lbl.CloseDetail,
			Tooltip:  lbl.CloseDetail,
			Size:     theme.HeightSM,
			IconSize: 14,
			OnClick:  bridge.clearSelection,
		})
		ui.Text(func() string {
			entry, ok := lookupSelected()
			if !ok {
				return ""
			}
			return fmt.Sprintf("#%d · %s", entry.Seq, lbl.SourceText(entry.Source))
		}).Style(
			s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.InkMuted })),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)

		ui.Show(hasPrev, func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-detail-prev",
				Icon:     ic.Prev,
				Label:    lbl.Previous,
				Tooltip:  lbl.Previous,
				Size:     theme.HeightSM,
				IconSize: 14,
				OnClick: func() {
					filtered := st.FilterEntries(bridge.entriesFn())
					if target := neighborEntry(filtered, bridge.selectedID.Peek(), -1); target != nil {
						bridge.selectEntry(*target)
					}
				},
			})
		}, func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-detail-prev",
				Icon:     ic.Prev,
				Label:    lbl.Previous,
				Tooltip:  lbl.Previous,
				Size:     theme.HeightSM,
				IconSize: 14,
				Disabled: true,
			})
		})

		ui.Show(hasNext, func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-detail-next",
				Icon:     ic.Next,
				Label:    lbl.Next,
				Tooltip:  lbl.Next,
				Size:     theme.HeightSM,
				IconSize: 14,
				OnClick: func() {
					filtered := st.FilterEntries(bridge.entriesFn())
					if target := neighborEntry(filtered, bridge.selectedID.Peek(), 1); target != nil {
						bridge.selectEntry(*target)
					}
				},
			})
		}, func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-detail-next",
				Icon:     ic.Next,
				Label:    lbl.Next,
				Tooltip:  lbl.Next,
				Size:     theme.HeightSM,
				IconSize: 14,
				Disabled: true,
			})
		})
	})
}

func neighborEntry(filtered []corediag.Entry, selID string, step int) *corediag.Entry {
	for i := range filtered {
		if filtered[i].ID == selID {
			idx := i + step
			if idx >= 0 && idx < len(filtered) {
				v := filtered[idx]
				return &v
			}
			return nil
		}
	}
	return nil
}

func buildTraceDetailTabs(st *statediag.TracePanelState, bridge *traceBridge, reduced bool, lbl Labels) {
	pal := theme.Reader()
	ui.Row().Key("diag-trace-detail-tabs").Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(0, theme.Space8, theme.Space6, theme.Space8),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		form.Segmented("diag-trace-detail-seg", bridge.detailTab, []string{lbl.TabContent, lbl.TabInfo, lbl.TabRaw}, true, reduced, func(tab int) {
			st.DetailTab = statediag.TraceDetailTab(tab)
			st.DetailScrollState().ScrollTo(0, 0)
		})
	})
}

func buildDetailContentTab(
	st *statediag.TracePanelState,
	bridge *traceBridge,
	entry corediag.Entry,
	all []corediag.Entry,
	host TraceHost,
	lbl Labels,
	ic Icons,
) {
	pal := theme.Reader()
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	if entry.Summary != "" {
		ui.Text(entry.Summary).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
	}

	inputText := entry.Input
	if inputText == "" && entry.RequestID != "" && st.LoadedRequestID == entry.RequestID {
		inputText = st.LoadedRequestJSON
	}
	if st.LoadedRequestErr != "" && entry.RequestID != "" {
		ui.Text(st.LoadedRequestErr).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })))
	}
	buildDetailCodeBlock("input", lbl.Input, inputText, host, lbl, ic)
	buildDetailCodeBlock("output", lbl.Output, entry.Output, host, lbl, ic)
	buildDetailCodeBlock("detail", lbl.Details, entry.Detail, host, lbl, ic)
	buildHookLayersSection(entry.Hooks, lbl)

	related := statediag.RelatedEntries(all, entry)
	if len(related) > 0 {
		ui.Column().Key("diag-detail-related").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(lbl.Related).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
			for _, raw := range related {
				other := raw
				btn := ui.ButtonBase().Key("diag-rel-"+other.ID).Style(
					s.Width(s.Fill), s.Height(theme.HeightMD), s.Padding(0, theme.Space8), s.Cursor(s.CursorPointer),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(s.Transparent), s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
					}),
				).Label(fmt.Sprintf("#%d · %s", other.Seq, lbl.SourceText(other.Source))).
					OnClick(func() { bridge.selectEntry(other) })
				btn.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Text(fmt.Sprintf("#%d · %s", other.Seq, lbl.SourceText(other.Source))).Style(
							s.FontSize(theme.FontSmall), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
						ui.Icon(ic.LinkJump).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
					})
				})
			}
		})
	}
}
