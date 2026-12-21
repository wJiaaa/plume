// trace_host.go 定义右侧「调用轨迹」面板（⌘L）的宿主契约 TraceHost、1.0 响应式主入口 BuildTracePanel 与顶部筛选工具栏（含 FocusBind 搜索框）。
package diagnostics

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// TraceHost 向调用轨迹面板注入会话轨迹数据、按需请求体读取与 JSON/Markdown 导出落盘回调。
type TraceHost struct {
	Shown   bool
	Reduced bool
	Icons   Icons
	Version string

	// 1.0 响应式读源与外部修订信号。
	SessionID    func() string
	SessionTitle func() string
	Entries      func() []corediag.Entry
	Loading      func() bool
	LoadError    func() string
	PanelWidth   func() float32 // 面板可用宽度（用于 >=700px 并排 / <700px 替换自适应）；返回 <=0 时读取容器 Size
	Revision     *ui.Signal[uint64]

	// OnRefresh 点击刷新按钮时触发，由宿主从 diagnostics.Store 重拉当前会话轨迹。
	OnRefresh func(sessionID string)
	// OnReadRequest 仅在用户点开某条 request 详情时按需读取原始请求体（绝不进入列表搜索与导出）。
	OnReadRequest func(sessionID, requestID string) (*corediag.RequestPayload, error)
	// OnExport 接收经 corediag.ExportJSON / ExportMarkdown 生成的脱敏内容（不含原始请求体与工具表）。
	OnExport func(format string, filename string, data []byte) error
	// OnCopyText 复制详情文本片段至剪贴板。
	OnCopyText func(text string)
}

func (h TraceHost) currentSessionID() string {
	if h.SessionID != nil {
		return h.SessionID()
	}
	return ""
}

func (h TraceHost) currentSessionTitle() string {
	if h.SessionTitle != nil {
		return h.SessionTitle()
	}
	return ""
}

func (h TraceHost) currentEntries(st *statediag.TracePanelState) []corediag.Entry {
	if h.Entries != nil {
		return h.Entries()
	}
	if st != nil {
		if entries := st.SessionCache(h.currentSessionID()).Entries; len(entries) > 0 {
			return entries
		}
	}
	return nil
}

func (h TraceHost) currentLoading(st *statediag.TracePanelState) bool {
	if h.Loading != nil {
		return h.Loading()
	}
	if st != nil {
		return st.SessionCache(h.currentSessionID()).Loading
	}
	return false
}

func (h TraceHost) currentLoadError(st *statediag.TracePanelState) string {
	if h.LoadError != nil {
		return strings.TrimSpace(h.LoadError())
	}
	if st != nil {
		return strings.TrimSpace(st.SessionCache(h.currentSessionID()).Error)
	}
	return ""
}

// BuildTracePanel 渲染右侧「调用轨迹」面板主体（顶部筛选栏、40px 框选时间线、按轮折叠列表与 360–720px 详情抽屉）。
func BuildTracePanel(st *statediag.TracePanelState, host TraceHost) {
	if st == nil {
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	sid := host.currentSessionID()
	st.SwitchSession(sid)
	ic := host.Icons.Resolve()

	var initEntries []corediag.Entry
	if host.Entries != nil {
		initEntries = host.Entries()
	}
	var initLoadErr string
	if host.LoadError != nil {
		initLoadErr = host.LoadError()
	}
	cache := st.SessionCache(sid)
	if initEntries != nil || host.Version != "" || initLoadErr != "" {
		if host.Version == "" || host.Version != cache.Version || len(initEntries) != len(cache.Entries) || initLoadErr != cache.Error {
			st.SetSessionEntries(sid, host.Version, initEntries, initLoadErr)
			cache = st.SessionCache(sid)
		}
	}
	if host.Loading != nil {
		cache.Loading = host.Loading()
	}

	bridge, _ := acquireTraceBridge(st)
	bridge.sessionID = host.currentSessionID
	bridge.onReadRequest = host.OnReadRequest
	bridge.entriesFn = func() []corediag.Entry { return host.currentEntries(st) }
	bridge.loadRequestForSelected()
	watchExternalRevision(host.Revision, bridge.syncFromState)

	// FocusBind 写入焦点信号时同步写回 st.FocusField，保持普通状态字段一致。
	ui.Watch(bridge.focusField.Get, func(cur, _ string) { st.FocusField = cur })
	// MenuBase 开关信号变更时同步写回普通状态字段并保持筛选/导出两菜单互斥；跳过首帧避免构建期写信号。
	firstFilterWatch := true
	ui.Watch(bridge.filterMenuOpen.Get, func(open, _ bool) {
		st.FilterMenuOpen = open
		if firstFilterWatch {
			firstFilterWatch = false
			return
		}
		if open && bridge.exportMenuOpen.Peek() {
			st.Export.MenuOpen = false
			bridge.exportMenuOpen.Set(false)
		}
	})
	firstExportWatch := true
	ui.Watch(bridge.exportMenuOpen.Get, func(open, _ bool) {
		st.Export.MenuOpen = open
		if firstExportWatch {
			firstExportWatch = false
			return
		}
		if open && bridge.filterMenuOpen.Peek() {
			st.FilterMenuOpen = false
			bridge.filterMenuOpen.Set(false)
		}
	})
	allMemo, timelineMemo, filteredMemo := newTraceMemos(st, host, bridge)

	root := ui.Column().Key("diag-trace-panel").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.MinWidth(0))
	rootSize, winSize := root.Size(), c.Size()
	panelWFn := func() float32 {
		if host.PanelWidth != nil {
			if w := host.PanelWidth(); w > 0 {
				return w
			}
		}
		if w := rootSize.Get().Width; w > 0 {
			return w
		}
		return winSize.Get().Width
	}
	narrowMemo := ui.NewMemo(func() bool {
		w := panelWFn()
		return w > 0 && w < statediag.TraceSplitThreshold
	})

	// 未聚焦搜索框时按 Escape 关闭详情抽屉；未消费时返回 false 放行冒泡避免截断外层浮层。
	root.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 || ev.Key != ui.KeyEscape {
			return false
		}
		if bridge.selectedID.Peek() == "" || (st.SearchHandle.Valid() && ui.Untrack(st.SearchHandle.Focused)) {
			return false
		}
		bridge.clearSelection()
		return true
	})

	root.Children(func() {
		buildTraceToolbar(st, host, bridge, ic)
		buildTraceTimeline(st, bridge, timelineMemo)
		buildTraceTotalsBar(st, bridge, allMemo, filteredMemo, ic)

		errPad := s.Padding(0, theme.Space10, theme.Space6, theme.Space10)
		buildReactiveBanner("diag-trace-err", feedback.BannerDanger, ic.Alert, errPad,
			watchRev(bridge.rev, func() string { return host.currentLoadError(st) }))
		buildReactiveBanner("diag-trace-export-err", feedback.BannerDanger, ic.Alert, errPad,
			watchRev(bridge.rev, func() string { return st.Export.LastError }))

		// 主体四态：0=列表与抽屉，1=空加载态，2=无记录，3=无筛选匹配。
		bodyMode := ui.NewMemo(func() int {
			all := allMemo.Get().entries
			if host.currentLoading(st) && len(all) == 0 {
				return 1
			}
			if len(filteredMemo.Get().entries) == 0 {
				if len(all) > 0 {
					return 3
				}
				return 2
			}
			return 0
		})

		ui.DynamicOn(bodyMode.Get, func(mode int) {
			switch mode {
			case 1:
				ui.Box().Key("diag-trace-loading").Style(
					s.Width(s.Fill), s.Padding(theme.Space16), s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Text(locales.DiagLoading).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
			case 2, 3:
				sub := locales.DiagTraceEmpty
				if mode == 3 {
					sub = locales.DiagTraceNoMatch
				}
				feedback.EmptyState(feedback.EmptySpec{
					Key:      "diag-trace-empty",
					Icon:     ic.Trace,
					Title:    locales.DiagTraceTitle,
					Subtitle: sub,
				})
			default:
				ui.Row().Key("diag-trace-body").Style(
					s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Align(s.Stretch),
				).Children(func() {
					ui.Show(func() bool { return !(narrowMemo.Get() && bridge.selectedID.Get() != "") }, func() {
						buildTraceList(st, bridge, filteredMemo, ic)
					})
					ui.Show(func() bool { return bridge.selectedID.Get() != "" }, func() {
						buildTraceDetailDrawer(st, host, bridge, allMemo, filteredMemo, narrowMemo, panelWFn, ic)
					})
				})
			}
		})
	})
}

func buildTraceToolbar(st *statediag.TracePanelState, host TraceHost, bridge *traceBridge, ic Icons) {
	pal := theme.Reader()
	ui.Row().Key("diag-trace-toolbar").Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(theme.Space6, theme.Space8, theme.Space6, theme.Space8),
		s.Gap(theme.Space4), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		buildTraceSearchInput(st, bridge)

		activeAttr := func(on func() bool) s.Attr {
			return theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				if on() {
					return s.Of(s.Background(cur.CardHover), s.TextColor(cur.Ink))
				}
				return s.Attr{}
			})
		}
		filterBtn := action.IconButton(action.IconSpec{
			Key:         "diag-trace-filter-btn",
			Icon:        ic.Filter,
			Label:       locales.DiagFilter,
			Tooltip:     locales.DiagFilter,
			Size:        theme.HeightMD,
			IconSize:    14,
			HasExpanded: true,
			Ref:         &st.FilterMenuAnchor,
		})
		filterBtn.Style(activeAttr(func() bool {
			_ = bridge.rev.Get()
			return bridge.filterMenuOpen.Get() || len(st.SelectedSources) > 0 || st.SelectedStatus != ""
		}))
		bindTraceFilterMenu(st, host, bridge, filterBtn)

		if host.OnRefresh != nil {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-refresh-btn",
				Icon:     ic.Refresh,
				Label:    locales.DiagRefresh,
				Tooltip:  locales.DiagRefresh,
				Size:     theme.HeightMD,
				IconSize: 14,
				OnClick:  func() { host.OnRefresh(host.currentSessionID()) },
			})
		}

		toggleCollapse := func() {
			st.ToggleCollapseAll(host.currentEntries(st))
			bridge.bump()
		}
		ui.Show(watchRev(bridge.rev, func() bool { return len(st.CollapsedTurns) > 0 }), func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-collapse-btn",
				Icon:     ic.ExpandAll,
				Label:    locales.DiagExpandAll,
				Tooltip:  locales.DiagExpandAll,
				Size:     theme.HeightMD,
				IconSize: 14,
				OnClick:  toggleCollapse,
			})
		}, func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-collapse-btn",
				Icon:     ic.CollapseAll,
				Label:    locales.DiagCollapseAll,
				Tooltip:  locales.DiagCollapseAll,
				Size:     theme.HeightMD,
				IconSize: 14,
				OnClick:  toggleCollapse,
			})
		})

		followBtn := action.IconButton(action.IconSpec{
			Key:      "diag-trace-follow-btn",
			Icon:     ic.Follow,
			Label:    locales.DiagFollowLatest,
			Tooltip:  locales.DiagFollowLatest,
			Size:     theme.HeightMD,
			IconSize: 14,
			OnClick: func() {
				st.FollowLatest = !st.FollowLatest
				bridge.followLatest.Set(st.FollowLatest)
			},
		})
		followBtn.Style(activeAttr(bridge.followLatest.Get))

		exportBtn := action.IconButton(action.IconSpec{
			Key:         "diag-trace-export-btn",
			Icon:        ic.Export,
			Label:       locales.DiagExport,
			Tooltip:     locales.DiagExport,
			Size:        theme.HeightMD,
			IconSize:    14,
			HasExpanded: true,
			Ref:         &st.Export.MenuAnchor,
		})
		exportBtn.Style(activeAttr(bridge.exportMenuOpen.Get))
		bindTraceExportMenu(st, host, bridge, exportBtn)
	})
}

func buildTraceSearchInput(st *statediag.TracePanelState, bridge *traceBridge) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key("diag-trace-search-box").Style(
		s.Grow(1), s.MinWidth(0), s.Height(theme.HeightMD),
		s.Padding(0, theme.Space8), s.Gap(theme.Space6), s.Align(s.Center), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft),
				s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			)
		}),
	).Children(func() {
		ui.Icon(icons.Search).Style(s.Width(13), s.Height(13), s.TextColor(inkFaint), s.NoShrink(true))
		ti := ui.TextInputBase(bridge.query).Placeholder(locales.DiagTraceSearch)
		ti.OnChange(func() { st.Query = bridge.query.Peek() })
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				st.FocusField = ""
				bridge.focusField.Set("")
				return true
			}
			return false
		})
		ti.Key("diag-trace-search-in").Ref(&st.SearchHandle).FocusBind(bridge.focusField, "trace-search").
			Label(locales.DiagTraceSearch).
			Style(s.PlaceholderColor(inkFaint), s.FontSize(theme.FontSmall), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })), s.Grow(1), s.MinWidth(0)).
			ContextMenu(theme.EditContextMenu)

		ui.Show(func() bool { return bridge.query.Get() != "" }, func() {
			action.IconButton(action.IconSpec{
				Key:      "diag-trace-search-clear",
				Icon:     icons.Close,
				Label:    locales.DiagClearSearch,
				Size:     18,
				IconSize: 11,
				OnClick: func() {
					st.Query = ""
					bridge.query.Set("")
					st.FocusField = "trace-search"
					bridge.focusField.Set("trace-search")
				},
			})
		})
	})
}

func buildTraceTotalsBar(
	st *statediag.TracePanelState, bridge *traceBridge,
	allMemo, filteredMemo *ui.Memo[*traceEntriesSnapshot], ic Icons,
) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	totalsMemo := ui.NewMemo(func() statediag.TraceTotals { return statediag.SummarizeTotals(allMemo.Get().entries) })
	metaText := s.Of(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.SingleLine(true))
	ui.Row().Key("diag-trace-totals").Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(theme.Space4, theme.Space12, theme.Space6, theme.Space12),
		s.Gap(theme.Space8), s.Align(s.Center),
	).Children(func() {
		ui.Text(func() string {
			return fmt.Sprintf("%d/%d", len(filteredMemo.Get().entries), len(allMemo.Get().entries))
		}).Style(metaText)

		ui.Show(watchRev(bridge.rev, func() bool {
			return st.Export.LastFormat != "" && st.Export.LastError == ""
		}), func() {
			ui.Text(func() string {
				_ = bridge.rev.Get()
				return locales.DiagExportedOK(strings.ToUpper(st.Export.LastFormat), st.Export.LastCount)
			}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ok })), s.SingleLine(true))
		})

		ui.Spacer()

		ui.Row().Style(s.Align(s.Center), s.Gap(3)).Tooltip(locales.DiagToolsLabel).Children(func() {
			ui.Icon(ic.Terminal).Style(s.Width(11), s.Height(11), s.TextColor(inkFaint))
			ui.Text(func() string { return fmt.Sprintf("%d", totalsMemo.Get().Tools) }).Style(metaText)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(3)).Tooltip(locales.DiagTokensLabel).Children(func() {
			ui.Icon(ic.Tokens).Style(s.Width(11), s.Height(11), s.TextColor(inkFaint))
			ui.Text(func() string { return fmt.Sprintf("%d", totalsMemo.Get().Tokens) }).Style(metaText)
		})
		ui.Show(func() bool { return totalsMemo.Get().Cost > 0 }, func() {
			ui.Text(func() string { return fmt.Sprintf("$%.2f", totalsMemo.Get().Cost) }).Style(metaText)
		})
	})
}
