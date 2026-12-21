// trace_overlays.go 基于 MyGo 无头 MenuBase 挂载调用轨迹面板的多选筛选菜单（14 种 Source + 5 种 Status）与 JSON/Markdown 导出菜单，并承载脱敏导出执行逻辑。
package diagnostics

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func resolveTraceEntries(st *statediag.TracePanelState, host TraceHost) []corediag.Entry {
	all := st.SessionCache(host.currentSessionID()).Entries
	if len(all) == 0 {
		all = host.currentEntries(st)
	}
	return all
}

func bindTraceFilterMenu(
	st *statediag.TracePanelState,
	host TraceHost,
	bridge *traceBridge,
	anchor ui.Element,
) {
	scopedPal, hasScoped := theme.Scoped()
	m := anchor.MenuBase(bridge.filterMenuOpen)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	anchor.Role(ui.RoleButton).HasPopup(ui.PopupMenu)
	place := overlay.MenuPopupPlacement(overlay.AlignEnd, false)

	renderPopup := func(panel ui.Element) {
		panel.Label(locales.DiagFilter)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "diag-trace-filter-popover",
			Anchor:    anchor,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthDefault,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			c := ui.Current()
			type filterMenuKey struct {
				countsSig uint64
				locale    string
			}
			ui.DynamicOn(func() filterMenuKey {
				_ = bridge.rev.Get()
				counts := statediag.SourceCounts(resolveTraceEntries(st, host))
				h := uint64(14695981039346656037)
				for _, src := range corediag.AllSources {
					h = diagFnvMixU64(h, uint64(counts[src]))
				}
				return filterMenuKey{countsSig: h, locale: c.Locale()}
			}, func(_ filterMenuKey) {
				counts := statediag.SourceCounts(resolveTraceEntries(st, host))
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					// 筛选菜单支持连续勾选多个来源/状态，所有条目显式挂 KeepOpen 保持菜单展开直至按 Esc 或点击外部。
					overlay.BindMenuItem(m.Item().KeepOpen(), overlay.MenuItemSpec{
						Key:              "diag-filter-src-all",
						Title:            locales.DiagFilterAll(),
						ReserveCheckSlot: true,
						Selected: func() bool {
							_ = bridge.rev.Get()
							return len(st.SelectedSources) == 0
						},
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
						overlay.BindMenuItem(m.Item().KeepOpen(), overlay.MenuItemSpec{
							Key:              "diag-filter-src-" + string(src),
							Title:            diagSourceText(src),
							Label:            locales.DiagFilter() + " · " + diagSourceText(src),
							ReserveCheckSlot: true,
							Selected: func() bool {
								_ = bridge.rev.Get()
								return st.SelectedSources[src]
							},
							TrailingText: trailing,
							OnClick: func() {
								st.ToggleSource(src)
								bridge.bump()
							},
						})
					}

					overlay.StyleMenuSeparator(m.Separator())
					overlay.MenuSection("diag-filter-status-head", locales.DiagStatusLabel(), theme.Space4)
					overlay.BindMenuItem(m.Item().KeepOpen(), overlay.MenuItemSpec{
						Key:              "diag-filter-st-all",
						Title:            locales.DiagFilterAll(),
						Label:            locales.DiagStatusLabel() + " · " + locales.DiagFilterAll(),
						ReserveCheckSlot: true,
						Selected: func() bool {
							_ = bridge.rev.Get()
							return st.SelectedStatus == ""
						},
						OnClick: func() {
							st.SelectedStatus = ""
							bridge.bump()
						},
					})
					for _, rawSt := range statediag.AllStatuses {
						status := rawSt
						overlay.BindMenuItem(m.Item().KeepOpen(), overlay.MenuItemSpec{
							Key:              "diag-filter-st-" + string(status),
							Title:            diagStatusText(status),
							Label:            locales.DiagStatusLabel() + " · " + diagStatusText(status),
							ReserveCheckSlot: true,
							Selected: func() bool {
								_ = bridge.rev.Get()
								return st.SelectedStatus == status
							},
							OnClick: func() {
								st.SelectedStatus = status
								bridge.bump()
							},
						})
					}
				})
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, place)
}

func bindTraceExportMenu(
	st *statediag.TracePanelState,
	host TraceHost,
	bridge *traceBridge,
	anchor ui.Element,
) {
	scopedPal, hasScoped := theme.Scoped()
	m := anchor.MenuBase(bridge.exportMenuOpen)
	// 因为 MenuBase 会将 RoleButton 改写为 RoleMenuButton，所以显式保持 RoleButton + HasPopup(PopupMenu) 以兼容既有无障碍契约。
	anchor.Role(ui.RoleButton).HasPopup(ui.PopupMenu)
	place := overlay.MenuPopupPlacement(overlay.AlignEnd, false)

	renderPopup := func(panel ui.Element) {
		panel.Label(locales.DiagExport)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key:       "diag-trace-export-popover",
			Anchor:    anchor,
			Align:     overlay.AlignEnd,
			Width:     overlay.PopoverWidthCompact,
			MaxHeight: overlay.PopoverMaxHeight,
		}, func() {
			c := ui.Current()
			ui.DynamicOn(c.Locale, func(loc string) {
				lm := locales.In(loc)
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:   "diag-export-json",
						Title: lm.DiagExportJSON(),
						OnClick: func() {
							runTraceExport(st, host, resolveTraceEntries(st, host), "json")
							bridge.bump()
						},
					})
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key:   "diag-export-md",
						Title: lm.DiagExportMD(),
						OnClick: func() {
							runTraceExport(st, host, resolveTraceEntries(st, host), "md")
							bridge.bump()
						},
					})
				})
			})
		})
	}

	m.Popup(func(panel ui.Element) {
		// 因为 MenuBase 弹层回调在独立 layer 根执行、脱离外层 theme.With 作用域，所以这里透传局部主题快照。
		if hasScoped {
			theme.With(scopedPal, func() { renderPopup(panel) })
			return
		}
		renderPopup(panel)
	}, place)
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
