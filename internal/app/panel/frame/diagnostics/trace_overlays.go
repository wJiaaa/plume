// trace_overlays.go 挂载调用轨迹面板的筛选 Popover（14 种 Source 多选 + 5 种 Status）与导出 JSON/Markdown Popover。
package diagnostics

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildTraceOverlays 挂载调用轨迹面板当前打开的筛选浮层与导出菜单浮层。
func BuildTraceOverlays(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, host TraceHost) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	all := st.SessionCache(host.SessionID).Entries
	if len(all) == 0 && len(host.Entries) > 0 {
		all = host.Entries
	}

	if st.FilterMenuOpen {
		buildTraceFilterPopover(c, p, st, all, lbl)
	}
	if st.Export.MenuOpen {
		buildTraceExportPopover(c, p, st, host, all, lbl)
	}
}

func buildTraceFilterPopover(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, all []corediag.Entry, lbl Labels) {
	counts := statediag.SourceCounts(all)
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "diag-trace-filter-popover",
		AnchorHandle: st.FilterMenuAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        overlay.PopoverWidthDefault,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.Filter,
		OnClose: func() {
			st.FilterMenuOpen = false
		},
		Body: func(ui.Element) {
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:      "diag-filter-src-all",
				Title:    lbl.FilterAll,
				Selected: len(st.SelectedSources) == 0,
				OnClick: func() {
					st.ClearSources()
				},
			})
			for _, rawSrc := range corediag.AllSources {
				src := rawSrc
				cnt := counts[src]
				trailing := ""
				if cnt > 0 {
					trailing = strconv.Itoa(cnt)
				}
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:          "diag-filter-src-" + string(src),
					Title:        lbl.SourceText(src),
					Label:        lbl.Filter + " · " + lbl.SourceText(src),
					Selected:     st.SelectedSources[src],
					TrailingText: trailing,
					OnClick: func() {
						st.ToggleSource(src)
					},
				})
			}

			overlay.MenuSeparator(c, p)
			overlay.MenuSection(c, p, "diag-filter-status-head", lbl.StatusLabel, theme.Space4)
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:      "diag-filter-st-all",
				Title:    lbl.FilterAll,
				Label:    lbl.StatusLabel + " · " + lbl.FilterAll,
				Selected: st.SelectedStatus == "",
				OnClick: func() {
					st.SelectedStatus = ""
				},
			})
			for _, rawSt := range statediag.AllStatuses {
				status := rawSt
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "diag-filter-st-" + string(status),
					Title:    lbl.StatusText(status),
					Label:    lbl.StatusLabel + " · " + lbl.StatusText(status),
					Selected: st.SelectedStatus == status,
					OnClick: func() {
						st.SelectedStatus = status
					},
				})
			}
		},
	})
}

func buildTraceExportPopover(c *ui.Context, p theme.Palette, st *statediag.TracePanelState, host TraceHost, all []corediag.Entry, lbl Labels) {
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "diag-trace-export-popover",
		AnchorHandle: st.Export.MenuAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        overlay.PopoverWidthCompact,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.Export,
		OnClose: func() {
			st.Export.MenuOpen = false
		},
		Body: func(ui.Element) {
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:   "diag-export-json",
				Title: lbl.ExportJSON,
				OnClick: func() {
					st.Export.MenuOpen = false
					runTraceExport(c, st, host, all, "json")
				},
			})
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:   "diag-export-md",
				Title: lbl.ExportMD,
				OnClick: func() {
					st.Export.MenuOpen = false
					runTraceExport(c, st, host, all, "md")
				},
			})
		},
	})
}

// runTraceExport 调用 diagnostics.ExportJSON / ExportMarkdown 导出脱敏轨迹（严格不含按需读取的原始请求体与工具表）。
func runTraceExport(c *ui.Context, st *statediag.TracePanelState, host TraceHost, entries []corediag.Entry, format string) {
	var (
		data     []byte
		filename string
		err      error
	)
	if format == "md" {
		md := corediag.ExportMarkdown(host.SessionTitle, entries)
		data = []byte(md)
		filename = "trajectory.md"
	} else {
		format = "json"
		data, err = corediag.ExportJSON(entries)
		filename = "trajectory.json"
	}
	if err != nil {
		st.Export.LastError = err.Error()
		return
	}
	if host.OnExport != nil {
		if err := host.OnExport(format, filename, data); err != nil {
			st.Export.LastError = err.Error()
			return
		}
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	st.Export.LastError = ""
	st.Export.LastFormat = format
	st.Export.LastCount = len(entries)
	st.Export.LastBytes = len(data)
	st.Export.LastExportedAt = now
}
