// trace_detail.go 渲染调用轨迹右侧 360–720px 可拖拽+键盘左右方向键调宽的详情抽屉（内容/信息/原始、脱敏入参出参、钩子层级与关联跳转）。
package diagnostics

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func buildTraceDetailDrawer(
	c *ui.Context,
	p theme.Palette,
	st *statediag.TracePanelState,
	host TraceHost,
	entry corediag.Entry,
	all []corediag.Entry,
	prevEnt, nextEnt *corediag.Entry,
	narrow bool,
	panelW float32,
	lbl Labels,
	ic Icons,
) {
	// 若选中了模型请求条目且尚无缓存，按需拉取完整脱敏请求体（绝不进入列表搜索和导出）。
	if entry.RequestID != "" && entry.Input == "" && st.LoadedRequestID != entry.RequestID && host.OnReadRequest != nil {
		st.LoadedRequestID = entry.RequestID
		payload, err := host.OnReadRequest(host.SessionID, entry.RequestID)
		if err != nil {
			st.LoadedRequestErr = err.Error()
			st.LoadedRequestJSON = ""
		} else if payload != nil {
			raw, merr := json.MarshalIndent(payload, "", "  ")
			if merr != nil {
				st.LoadedRequestErr = merr.Error()
				st.LoadedRequestJSON = ""
			} else {
				st.LoadedRequestErr = ""
				st.LoadedRequestJSON = string(raw)
			}
		} else {
			st.LoadedRequestErr = ""
			st.LoadedRequestJSON = ""
		}
	}

	drawerW := statediag.ClampDetailWidth(st.DetailWidth)
	if !narrow && panelW > 0 {
		maxAvail := panelW - 320
		if maxAvail >= statediag.DetailMinWidth && drawerW > maxAvail {
			drawerW = maxAvail
		}
	}

	// 宽面板下左侧渲染 8px 可拖拽分栏缝（同步支持键盘左右方向键微调宽度 360–720px）。
	if !narrow {
		buildTraceDetailResizer(c, p, st, lbl)
	}

	drawer := ui.Column(c.Key("diag-trace-detail")).FillHeight().MinHeight(0).MinWidth(0).Label(lbl.Details)
	if narrow {
		drawer.Grow(1)
	} else {
		drawer.Width(drawerW).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.LineSoft)
	}

	drawer.Children(func() {
		buildTraceDetailHead(c, p, st, entry, prevEnt, nextEnt, lbl, ic)
		buildTraceDetailTabs(c, p, st, host.Reduced || p.Reduced, lbl)

		scroller := ui.Scroll(c.Key("diag-trace-detail-scroll")).FillWidth().Grow(1).MinHeight(0).
			TrackScroll(&st.DetailScroll).
			ScrollbarStyle(layout.SubtleScrollbarStyle(p, 8))
		scroller.Children(func() {
			ui.Column(c.Key("diag-trace-detail-body")).FillWidth().Padding(theme.Space12).Gap(theme.Space10).Children(func() {
				switch st.DetailTab {
				case statediag.TraceTabInfo:
					buildDetailInfoTab(c, p, entry, host, lbl, ic)
				case statediag.TraceTabRaw:
					buildDetailRawTab(c, p, entry, host, lbl, ic)
				default:
					buildDetailContentTab(c, p, st, entry, all, host, lbl, ic)
				}
			})
		})
	})
}

func buildTraceDetailResizer(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, lbl Labels) {
	sep := ui.ButtonBase(c.Key("diag-trace-resizer")).Width(8).FillHeight().Shrink(0).
		Cursor(ui.CursorResizeColumn).Role(ui.RoleSeparator).Label(lbl.ResizeDetail).
		Bind(&st.DetailResizeFocus).FocusBind(&st.FocusField, "trace-resizer")

	dx, _, held := sep.Dragged()
	if held {
		if !st.DetailResizing {
			st.DetailResizing = true
			st.DetailDragStartW = statediag.ClampDetailWidth(st.DetailWidth)
			st.DetailDragAccumX = 0
		}
		if dx != 0 {
			st.DetailDragAccumX += dx
			// 抽屉在右侧，向左拖动（accum < 0）加宽，向右拖动（accum > 0）收窄。
			st.SetDetailWidth(st.DetailDragStartW - st.DetailDragAccumX)
		}
	} else if st.DetailResizing {
		st.DetailResizing = false
		st.DetailDragAccumX = 0
	}
	if sep.PressCanceled() {
		st.DetailResizing = false
		st.DetailDragAccumX = 0
	}
	if sep.Clicked() {
		st.FocusField = "trace-resizer"
	}

	// 键盘左右方向键微调宽度：左键加宽 +20px，右键收窄 -20px，限位 360–720px。
	sep.OnShortcut(0, ui.KeyLeft, func() {
		st.StepDetailWidth(statediag.DetailStepWidth)
	})
	sep.OnShortcut(0, ui.KeyRight, func() {
		st.StepDetailWidth(-statediag.DetailStepWidth)
	})

	lineCol := ui.Transparent
	if st.DetailResizing || sep.Hovered() || st.DetailResizeFocus.Focused(c) {
		lineCol = p.Accent.Alpha(0.45)
	}
	p.Hover(sep.Background(ui.Transparent))
	sep.Children(func() {
		ui.Box(c).Width(2).FillHeight().Background(lineCol).IgnoreInput(true)
	})
}

func buildTraceDetailHead(
	c *ui.Context,
	p theme.Palette,
	st *statediag.TracePanelState,
	entry corediag.Entry,
	prevEnt, nextEnt *corediag.Entry,
	lbl Labels,
	ic Icons,
) {
	ui.Row(c.Key("diag-trace-detail-head")).FillWidth().Height(36).Shrink(0).
		Padding(0, theme.Space8).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		action.IconButton(c, p, action.IconSpec{
			Key:      "diag-trace-detail-close",
			Icon:     ic.Back,
			Label:    lbl.CloseDetail,
			Tooltip:  lbl.CloseDetail,
			Size:     theme.HeightSM,
			IconSize: 14,
			Radius:   p.RSM,
			OnClick:  st.ClearSelection,
		})
		ui.Text(c, fmt.Sprintf("#%d · %s", entry.Seq, lbl.SourceText(entry.Source))).
			FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).
			SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		action.IconButton(c, p, action.IconSpec{
			Key:      "diag-trace-detail-prev",
			Icon:     ic.Prev,
			Label:    lbl.Previous,
			Tooltip:  lbl.Previous,
			Size:     theme.HeightSM,
			IconSize: 14,
			Radius:   p.RSM,
			Disabled: prevEnt == nil,
			OnClick: func() {
				if prevEnt != nil {
					st.SelectEntry(*prevEnt)
				}
			},
		})
		action.IconButton(c, p, action.IconSpec{
			Key:      "diag-trace-detail-next",
			Icon:     ic.Next,
			Label:    lbl.Next,
			Tooltip:  lbl.Next,
			Size:     theme.HeightSM,
			IconSize: 14,
			Radius:   p.RSM,
			Disabled: nextEnt == nil,
			OnClick: func() {
				if nextEnt != nil {
					st.SelectEntry(*nextEnt)
				}
			},
		})
	})
}

func buildTraceDetailTabs(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, reduced bool, lbl Labels) {
	ui.Row(c.Key("diag-trace-detail-tabs")).FillWidth().Shrink(0).
		Padding(0, theme.Space8, theme.Space6, theme.Space8).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		tab := int(st.DetailTab)
		if form.Segmented(c, p, "diag-trace-detail-seg", &tab, []string{lbl.TabContent, lbl.TabInfo, lbl.TabRaw}, true, reduced) {
			st.DetailTab = statediag.TraceDetailTab(tab)
			st.DetailScroll.Y = 0
		}
	})
}

func buildDetailContentTab(
	c *ui.Context,
	p theme.Palette,
	st *statediag.TracePanelState,
	entry corediag.Entry,
	all []corediag.Entry,
	host TraceHost,
	lbl Labels,
	ic Icons,
) {
	if entry.Summary != "" {
		ui.Text(c, entry.Summary).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
	}

	inputText := entry.Input
	if inputText == "" && entry.RequestID != "" && st.LoadedRequestID == entry.RequestID {
		inputText = st.LoadedRequestJSON
	}
	if st.LoadedRequestErr != "" && entry.RequestID != "" {
		ui.Text(c, st.LoadedRequestErr).FontSize(theme.FontCaption).TextColor(p.Danger)
	}
	buildDetailCodeBlock(c, p, "input", lbl.Input, inputText, host, lbl, ic)
	buildDetailCodeBlock(c, p, "output", lbl.Output, entry.Output, host, lbl, ic)
	buildDetailCodeBlock(c, p, "detail", lbl.Details, entry.Detail, host, lbl, ic)
	buildHookLayersSection(c, p, entry.Hooks, lbl)

	related := statediag.RelatedEntries(all, entry)
	if len(related) > 0 {
		ui.Column(c.Key("diag-detail-related")).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Text(c, lbl.Related).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			for _, raw := range related {
				other := raw
				btn := ui.ButtonBase(c.Key("diag-rel-"+other.ID)).FillWidth().Height(theme.HeightMD).
					Padding(0, theme.Space8).Radius(p.RSM).Cursor(ui.CursorPointer).
					Label(fmt.Sprintf("#%d · %s", other.Seq, lbl.SourceText(other.Source)))
				bg := ui.Transparent
				if btn.Hovered() {
					bg = p.CardHover
				}
				p.Hover(btn.Background(bg))
				btn.OnClick(func() { st.SelectEntry(other) })
				btn.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
						ui.Text(c, fmt.Sprintf("#%d · %s", other.Seq, lbl.SourceText(other.Source))).
							FontSize(theme.FontSmall).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
						ui.Icon(c, ic.LinkJump).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
					})
				})
			}
		})
	}
}
