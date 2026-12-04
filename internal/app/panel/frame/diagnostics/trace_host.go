// trace_host.go 定义右侧「调用轨迹」面板（⌘L）的宿主契约 TraceHost、主入口 BuildTracePanel 与顶部筛选工具栏（含 FocusBind 搜索框）。
package diagnostics

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// TraceHost 向调用轨迹面板注入会话轨迹数据、按需请求体读取与 JSON/Markdown 导出落盘回调。
type TraceHost struct {
	SessionID    string
	SessionTitle string
	PanelWidth   float32 // 面板可用宽度（用于 >=700px 并排 / <700px 替换自适应）；0 时读取容器 Bounds
	Shown        bool
	Reduced      bool
	Labels       Labels
	Icons        Icons

	Entries   []corediag.Entry
	Version   string
	Loading   bool
	LoadError string

	// OnRefresh 点击刷新按钮时触发，由宿主从 diagnostics.Store 重拉当前会话轨迹。
	OnRefresh func(sessionID string)
	// OnReadRequest 仅在用户点开某条 request 详情时按需读取原始请求体（绝不进入列表搜索与导出）。
	OnReadRequest func(sessionID, requestID string) (*corediag.RequestPayload, error)
	// OnExport 接收经 corediag.ExportJSON / ExportMarkdown 生成的脱敏内容（不含原始请求体与工具表）。
	OnExport func(format string, filename string, data []byte) error
	// OnCopyText 复制详情文本片段至剪贴板。
	OnCopyText func(text string)
}

// BuildTracePanel 渲染右侧「调用轨迹」面板主体（顶部筛选栏、40px 框选时间线、按轮折叠列表与 360–720px 详情抽屉）。
func BuildTracePanel(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, host TraceHost) {
	if st == nil {
		return
	}
	st.SwitchSession(host.SessionID)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	// 同步当前会话轨迹条目至按会话缓存。
	cache := st.SessionCache(host.SessionID)
	if host.Entries != nil || host.Version != "" || host.LoadError != "" {
		if host.Version == "" || host.Version != cache.Version || len(host.Entries) != len(cache.Entries) || host.LoadError != cache.Error {
			st.SetSessionEntries(host.SessionID, host.Version, host.Entries, host.LoadError)
			cache = st.SessionCache(host.SessionID)
		}
	}
	cache.Loading = host.Loading
	all := cache.Entries
	filtered := st.FilterEntries(all)
	totals := statediag.SummarizeTotals(all)

	var picked *corediag.Entry
	pickedIdx := -1
	if st.SelectedEntryID != "" {
		for i := range all {
			if all[i].ID == st.SelectedEntryID {
				ent := all[i]
				picked = &ent
				break
			}
		}
		for i := range filtered {
			if filtered[i].ID == st.SelectedEntryID {
				pickedIdx = i
				break
			}
		}
	}

	root := ui.Column(c.Key("diag-trace-panel")).Fill().MinHeight(0).MinWidth(0)
	panelW := host.PanelWidth
	if panelW <= 0 {
		panelW = root.Bounds().W
	}
	if panelW <= 0 && c != nil {
		panelW, _ = c.Size()
	}
	narrow := panelW > 0 && panelW < statediag.TraceSplitThreshold

	// 未聚焦搜索框时按 Escape 关闭详情抽屉。
	if picked != nil && !st.SearchHandle.Focused(c) {
		root.OnShortcut(0, ui.KeyEscape, func() {
			st.ClearSelection()
		})
	}

	root.Children(func() {
		buildTraceToolbar(c, p, st, host, all, lbl, ic)
		buildTraceTimeline(c, p, st, all, lbl)
		buildTraceTotalsBar(c, p, st, len(filtered), len(all), totals, lbl, ic)

		if cache.Error != "" {
			ui.Box(c.Key("diag-trace-err")).FillWidth().Padding(0, theme.Space10, theme.Space6, theme.Space10).Children(func() {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "diag-trace-err-banner",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: cache.Error,
				})
			})
		}
		if st.Export.LastError != "" {
			ui.Box(c.Key("diag-trace-export-err")).FillWidth().Padding(0, theme.Space10, theme.Space6, theme.Space10).Children(func() {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "diag-trace-export-err-banner",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.Export.LastError,
				})
			})
		}

		if cache.Loading && len(all) == 0 {
			ui.Box(c.Key("diag-trace-loading")).FillWidth().Padding(theme.Space16).Center().Children(func() {
				ui.Text(c, lbl.Loading).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			})
			return
		}
		if len(filtered) == 0 {
			sub := lbl.TraceEmpty
			if len(all) > 0 {
				sub = lbl.TraceNoMatch
			}
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key:      "diag-trace-empty",
				Icon:     ic.Trace,
				Title:    lbl.TraceTitle,
				Subtitle: sub,
			})
			return
		}

		body := ui.Row(c.Key("diag-trace-body")).FillWidth().Grow(1).MinHeight(0).MinWidth(0).AlignItems(ui.Stretch)
		body.Children(func() {
			if !(narrow && picked != nil) {
				buildTraceList(c, p, st, filtered, lbl, ic)
			}
			if picked != nil {
				var prevEnt, nextEnt *corediag.Entry
				if pickedIdx > 0 {
					v := filtered[pickedIdx-1]
					prevEnt = &v
				}
				if pickedIdx >= 0 && pickedIdx+1 < len(filtered) {
					v := filtered[pickedIdx+1]
					nextEnt = &v
				}
				buildTraceDetailDrawer(c, p, st, host, *picked, all, prevEnt, nextEnt, narrow, panelW, lbl, ic)
			}
		})
	})
}

func buildTraceToolbar(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, host TraceHost, all []corediag.Entry, lbl Labels, ic Icons) {
	ui.Row(c.Key("diag-trace-toolbar")).FillWidth().Shrink(0).
		Padding(theme.Space6, theme.Space8, theme.Space6, theme.Space8).
		Gap(theme.Space4).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		// 搜索输入框：严格使用 FocusBind，按 Esc 真正置空 rt.focused 退出编辑。
		buildTraceSearchInput(c, p, st, lbl)

		action.IconButton(c, p, action.IconSpec{
			Key:         "diag-trace-filter-btn",
			Icon:        ic.Filter,
			Label:       lbl.Filter,
			Tooltip:     lbl.Filter,
			Size:        theme.HeightMD,
			IconSize:    14,
			Radius:      p.RBtn,
			Active:      st.FilterMenuOpen || len(st.SelectedSources) > 0 || st.SelectedStatus != "",
			HasExpanded: true,
			Expanded:    st.FilterMenuOpen,
			Handle:      &st.FilterMenuAnchor,
			OnClick: func() {
				st.Export.MenuOpen = false
				st.FilterMenuOpen = !st.FilterMenuOpen
			},
		})
		if host.OnRefresh != nil {
			action.IconButton(c, p, action.IconSpec{
				Key:      "diag-trace-refresh-btn",
				Icon:     ic.Refresh,
				Label:    lbl.Refresh,
				Tooltip:  lbl.Refresh,
				Size:     theme.HeightMD,
				IconSize: 14,
				Radius:   p.RBtn,
				OnClick:  func() { host.OnRefresh(host.SessionID) },
			})
		}
		collapseIcon := ic.CollapseAll
		collapseLabel := lbl.CollapseAll
		if len(st.CollapsedTurns) > 0 {
			collapseIcon = ic.ExpandAll
			collapseLabel = lbl.ExpandAll
		}
		action.IconButton(c, p, action.IconSpec{
			Key:      "diag-trace-collapse-btn",
			Icon:     collapseIcon,
			Label:    collapseLabel,
			Tooltip:  collapseLabel,
			Size:     theme.HeightMD,
			IconSize: 14,
			Radius:   p.RBtn,
			OnClick:  func() { st.ToggleCollapseAll(all) },
		})
		action.IconButton(c, p, action.IconSpec{
			Key:      "diag-trace-follow-btn",
			Icon:     ic.Follow,
			Label:    lbl.FollowLatest,
			Tooltip:  lbl.FollowLatest,
			Size:     theme.HeightMD,
			IconSize: 14,
			Radius:   p.RBtn,
			Active:   st.FollowLatest,
			OnClick:  func() { st.FollowLatest = !st.FollowLatest },
		})
		action.IconButton(c, p, action.IconSpec{
			Key:         "diag-trace-export-btn",
			Icon:        ic.Export,
			Label:       lbl.Export,
			Tooltip:     lbl.Export,
			Size:        theme.HeightMD,
			IconSize:    14,
			Radius:      p.RBtn,
			Active:      st.Export.MenuOpen,
			HasExpanded: true,
			Expanded:    st.Export.MenuOpen,
			Handle:      &st.Export.MenuAnchor,
			OnClick: func() {
				st.FilterMenuOpen = false
				st.Export.MenuOpen = !st.Export.MenuOpen
			},
		})
	})
}

func buildTraceSearchInput(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, lbl Labels) {
	box := ui.Row(c.Key("diag-trace-search-box")).Grow(1).MinWidth(0).Height(theme.HeightMD).
		Padding(0, theme.Space8).Gap(theme.Space6).Radius(p.RBtn).Background(p.Card).AlignItems(ui.Center)
	border := p.LineSoft
	if st.SearchHandle.Focused(c) {
		border = p.Accent.Alpha(0.55)
	} else if box.Hovered() {
		border = p.InkFaint.Alpha(0.55)
	}
	p.HoverWith(box.Border(1, border), motion.FieldFocus())
	box.Children(func() {
		ui.Icon(c, icons.Search).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key("diag-trace-search-in"), &st.Query).
			Bind(&st.SearchHandle).
			FocusBind(&st.FocusField, "trace-search").
			Label(lbl.TraceSearch).Placeholder(lbl.TraceSearch).PlaceholderColor(p.InkFaint).
			FontSize(theme.FontSmall).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				// 经 FocusBind 置零真正清空 rt.focused 退出搜索输入态。
				st.FocusField = ""
				return true
			}
			return false
		})
		if st.Query != "" {
			action.IconButton(c, p, action.IconSpec{
				Key:      "diag-trace-search-clear",
				Icon:     icons.Close,
				Label:    lbl.ClearSearch,
				Size:     18,
				IconSize: 11,
				Radius:   p.RSM,
				OnClick: func() {
					st.Query = ""
					st.FocusField = "trace-search"
				},
			})
		}
	})
}

func buildTraceTotalsBar(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, shownCount, totalCount int, totals statediag.TraceTotals, lbl Labels, ic Icons) {
	ui.Row(c.Key("diag-trace-totals")).FillWidth().Shrink(0).
		Padding(theme.Space4, theme.Space12, theme.Space6, theme.Space12).
		Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("%d/%d", shownCount, totalCount)).FontSize(theme.FontCaption).
			FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()

		if st.Export.LastFormat != "" && st.Export.LastError == "" {
			ui.Text(c, lbl.ExportedOK(strings.ToUpper(st.Export.LastFormat), st.Export.LastCount)).
				FontSize(theme.FontCaption).TextColor(p.Ok).SingleLine()
		}

		ui.Spacer(c)

		ui.Row(c).AlignItems(ui.Center).Gap(3).Tooltip(lbl.ToolsLabel).Children(func() {
			ui.Icon(c, ic.Terminal).Size(11, 11).TextColor(p.InkFaint)
			ui.Text(c, fmt.Sprintf("%d", totals.Tools)).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
		})
		ui.Row(c).AlignItems(ui.Center).Gap(3).Tooltip(lbl.TokensLabel).Children(func() {
			ui.Icon(c, ic.Tokens).Size(11, 11).TextColor(p.InkFaint)
			ui.Text(c, fmt.Sprintf("%d", totals.Tokens)).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
		})
		if totals.Cost > 0 {
			ui.Text(c, fmt.Sprintf("$%.2f", totals.Cost)).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
		}
	})
}
