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
func BuildTraceOverlays(st *statediag.TracePanelState, host TraceHost) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	bridge, _ := acquireTraceBridge(st)
	watchExternalRevision(host.Revision, bridge.syncFromState)

	resolveEntries := func() []corediag.Entry {
		all := st.SessionCache(host.currentSessionID()).Entries
		if len(all) == 0 {
			all = host.currentEntries(st)
		}
		return all
	}

	overlay.PopoverHost(bridge.filterMenuOpen.Get, overlay.PopoverHostOptions{}, func() {
		buildTraceFilterPopover(st, bridge, resolveEntries, lbl)
	})
	overlay.PopoverHost(bridge.exportMenuOpen.Get, overlay.PopoverHostOptions{}, func() {
		buildTraceExportPopover(st, host, bridge, resolveEntries, lbl)
	})
}

func buildTraceFilterPopover(
	st *statediag.TracePanelState,
	bridge *traceBridge,
	resolveEntries func() []corediag.Entry,
	lbl Labels,
) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       "diag-trace-filter-popover",
		Anchor:    st.FilterMenuAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignEnd,
		Width:     overlay.PopoverWidthDefault,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     func() string { return lbl.Filter },
		OnClose: func() {
			st.FilterMenuOpen = false
			bridge.filterMenuOpen.Set(false)
		},
		Body: func(ui.Element) {
			ui.DynamicOn(bridge.rev.Get, func(_ uint64) {
				counts := statediag.SourceCounts(resolveEntries())
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:      "diag-filter-src-all",
					Title:    lbl.FilterAll,
					Selected: func() bool { return len(st.SelectedSources) == 0 },
					OnClick: func() {
						st.ClearSources()
						bridge.bump()
					},
				})
				for _, rawSrc := range corediag.AllSources {
					src := rawSrc
					cnt := counts[src]
					trailing := ""
					if cnt > 0 {
						trailing = strconv.Itoa(cnt)
					}
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:          "diag-filter-src-" + string(src),
						Title:        lbl.SourceText(src),
						Label:        lbl.Filter + " · " + lbl.SourceText(src),
						Selected:     func() bool { return st.SelectedSources[src] },
						TrailingText: trailing,
						OnClick: func() {
							st.ToggleSource(src)
							bridge.bump()
						},
					})
				}

				overlay.MenuSeparator()
				overlay.MenuSection("diag-filter-status-head", lbl.StatusLabel, theme.Space4)
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:      "diag-filter-st-all",
					Title:    lbl.FilterAll,
					Label:    lbl.StatusLabel + " · " + lbl.FilterAll,
					Selected: func() bool { return st.SelectedStatus == "" },
					OnClick: func() {
						st.SelectedStatus = ""
						bridge.bump()
					},
				})
				for _, rawSt := range statediag.AllStatuses {
					status := rawSt
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:      "diag-filter-st-" + string(status),
						Title:    lbl.StatusText(status),
						Label:    lbl.StatusLabel + " · " + lbl.StatusText(status),
						Selected: func() bool { return st.SelectedStatus == status },
						OnClick: func() {
							st.SelectedStatus = status
							bridge.bump()
						},
					})
				}
			})
		},
	})
}

func buildTraceExportPopover(
	st *statediag.TracePanelState,
	host TraceHost,
	bridge *traceBridge,
	resolveEntries func() []corediag.Entry,
	lbl Labels,
) {
	overlay.Popover(overlay.PopoverSpec{
		Key:       "diag-trace-export-popover",
		Anchor:    st.Export.MenuAnchor,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignEnd,
		Width:     overlay.PopoverWidthCompact,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     func() string { return lbl.Export },
		OnClose: func() {
			st.Export.MenuOpen = false
			bridge.exportMenuOpen.Set(false)
		},
		Body: func(ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   "diag-export-json",
				Title: lbl.ExportJSON,
				OnClick: func() {
					st.Export.MenuOpen = false
					bridge.exportMenuOpen.Set(false)
					runTraceExport(st, host, resolveEntries(), "json")
					bridge.bump()
				},
			})
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   "diag-export-md",
				Title: lbl.ExportMD,
				OnClick: func() {
					st.Export.MenuOpen = false
					bridge.exportMenuOpen.Set(false)
					runTraceExport(st, host, resolveEntries(), "md")
					bridge.bump()
				},
			})
		},
	})
}

// runTraceExport 调用 diagnostics.ExportJSON / ExportMarkdown 导出脱敏轨迹（严格不含按需读取的原始请求体与工具表）。
func runTraceExport(st *statediag.TracePanelState, host TraceHost, entries []corediag.Entry, format string) {
	var (
		data     []byte
		filename string
		err      error
	)
	if format == "md" {
		md := corediag.ExportMarkdown(host.currentSessionTitle(), entries)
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
	if c := ui.Current(); c != nil {
		now = c.Now()
	}
	st.Export.LastError = ""
	st.Export.LastFormat = format
	st.Export.LastCount = len(entries)
	st.Export.LastBytes = len(data)
	st.Export.LastExportedAt = now
}
