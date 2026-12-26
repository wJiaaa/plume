// settings_archived.go 提供已归档会话按项目折叠分组（默认收起）、项目筛选、搜索、一键展开/收起与批量管理页面。
package dialog

import (
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

const (
	archivedLooseGroupKey     = "__loose__"
	archivedGroupHeaderHeight = float32(38)
)

func (a *view) buildArchivedPage() {
	c := ui.Current()
	if a.app.Settings.ArchivedExpandedGroups == nil {
		a.app.Settings.ArchivedExpandedGroups = map[string]bool{}
	}
	if a.app.Settings.ArchivedSelected == nil {
		a.app.Settings.ArchivedSelected = map[string]bool{}
	}
	querySig := ui.NewSignal(a.app.Settings.ArchivedQuery)
	firstSync := true
	ui.Watch(a.app.Settings.WatchArchivedRev, func(_, _ uint64) {
		if firstSync {
			firstSync = false
			return
		}
		if querySig.Peek() != a.app.Settings.ArchivedQuery {
			querySig.Set(a.app.Settings.ArchivedQuery)
		}
	})
	ap := newArchivedPalette()
	kit.SettingsPageHeader(table.PageHeaderSpec{
		Key:      "archived-header",
		Icon:     icons.Archive,
		Title:    locales.SettingsNavArchived,
		Subtitle: locales.SettingsArchivedSubtitle,
	})
	resolveData := func(peek bool) archivedViewData {
		raw := querySig.Get()
		if peek {
			raw = querySig.Peek()
		}
		return a.resolveArchivedData(raw)
	}

	ui.Show(func() bool {
		_ = a.app.Settings.WatchArchivedRev()
		_ = a.app.SidebarSignals().WatchSessions()
		allCount, _ := a.archivedSessionsCached("", "")
		return allCount > 0
	}, func() { a.buildArchivedToolbar(querySig, resolveData) })

	ui.Show(func() bool {
		_ = a.app.Settings.WatchArchivedRev()
		sb := a.app.SidebarSignals()
		_, _ = sb.WatchSessions(), sb.WatchProjects()
		return a.app.Settings.ArchivedSelectMode && len(resolveData(false).archived) > 0
	}, func() { a.buildArchivedBatchBar(resolveData, ap) })

	reducedFn := func() bool {
		_ = a.app.Prefs.ReduceMotionMode()
		return a.app.WatchReduceMotion()
	}

	groupKeysMemo := ui.NewMemoFunc(func() []string {
		_ = a.app.Settings.WatchArchivedRev()
		sb := a.app.SidebarSignals()
		_, _ = sb.WatchSessions(), sb.WatchProjects()
		groups := resolveData(false).groups
		keys := make([]string, len(groups))
		for i, g := range groups {
			keys[i] = g.key
		}
		return keys
	}, slices.Equal)

	ui.Column().Key("arch-section").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(func() string {
			_ = a.app.Settings.WatchArchivedRev()
			sb := a.app.SidebarSignals()
			_, _ = sb.WatchSessions(), sb.WatchProjects()
			return locales.In(c.Locale()).SettingsArchivedSectionTitle(len(resolveData(false).archived))
		}).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(s.Palette.TextMuted), s.Padding(0, 2), s.NoShrink(true))

		ui.Show(func() bool { return len(groupKeysMemo.Get()) == 0 }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(28, 16), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), ap.card).Children(func() {
				ui.Text(func() string {
					_ = a.app.Settings.WatchArchivedRev()
					loc := locales.In(c.Locale())
					if strings.TrimSpace(querySig.Get()) != "" || a.app.Settings.ArchivedProjectFilter != "" {
						return loc.SettingsArchivedEmptySearch()
					}
					return loc.SettingsArchivedEmpty()
				}).Style(s.FontSize(13), s.TextColor(ap.inkFaint))
			})
		}, func() {
			scrollSt := kit.EnsureScroll(&a.app.Settings.ArchivedScroll)
			sticky := anim.NewTwoLevelStickyController(scrollSt, func() uint64 {
				sb := a.app.SidebarSignals()
				return kit.FnvMixUint64(kit.FnvMixUint64(a.app.Settings.WatchArchivedRev(), sb.WatchSessions()), sb.WatchProjects())
			})
			// 因为每个分组需要用 PlumeCollapseDynamic 做连续高度裁切推进下方兄弟分组，
			// 且外层卡片需要叠加与滚动容器同裁剪盒的贴顶槽，所以用 Column 卡片包住自适应高度的 NativeScroll。
			archWrap := ui.Column().Key("arch-groups-wrap").Style(
				s.Shrink(1), s.MinHeight(0), s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip), ap.card,
			)
			archWrap.Children(func() {
				layout.NativeScroll("arch-groups-list", scrollSt, layout.NativeScrollOptions{
					FitContent:  true,
					TopInset:    4,
					BottomInset: func() float32 { return 4 },
					Sticky:      sticky,
					OnScrollElement: func(sc ui.Element) {
						sticky.AttachScroll(sc)
						edgefade.Attach(sc, func() edgefade.Spec {
							return edgefade.Spec{
								TopClear:   float32(math.Ceil(float64(sticky.TopClear.Get()))),
								TopFade:    sticky.TopFade.Get(),
								BottomFade: sticky.BotFade.Get(),
							}
						})
					},
				}, func() {
					listCol := ui.Column().Key("arch-groups-col").Style(s.Width(s.Fill))
					listColSize := listCol.Size()
					listCol.Children(func() {
						ui.For(groupKeysMemo, func(gKey string) string { return gKey }, func(gKey string) {
							a.buildArchivedGroupSection(gKey, groupKeysMemo, querySig, resolveData, reducedFn, sticky, ap)
						})
					})
					ui.Watch(listColSize.Get, func(_, _ ui.Size) { sticky.Sync() })
					c.Post(sticky.Sync)
				})
				a.buildArchivedStickyOverlay(sticky, scrollSt, querySig, resolveData, reducedFn, ap)
			})
		})
	})
}

func (a *view) buildArchivedToolbar(
	querySig *ui.Signal[string],
	resolveData func(bool) archivedViewData,
) {
	c := ui.Current()
	ui.Row().Key("arch-toolbar").Style(s.Width(s.Fill), s.Wrap(true), s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
		kit.SearchInputBox(kit.SearchInputSpec{
			BoxKey:      "arch-search-box",
			InputKey:    "arch-search-input",
			ClearKey:    "arch-search-clear",
			Query:       querySig,
			Label:       locales.SettingsArchivedSearchLabel,
			Placeholder: locales.SettingsArchivedSearchPlaceholder,
			ClearLabel:  locales.SettingsArchivedSearchClear,
			Height:      32,
			FontSize:    13,
			IconSize:    13.5,
			PadX:        10,
			OnChange: func(v string) {
				a.app.Settings.SetArchivedQuery(v)
			},
		}).Style(s.Basis(180), s.MaxWidth(s.Percent(100)))

		setProjectFilter := func(val string) func() {
			return func() {
				a.app.Settings.ArchivedProjectFilter = val
				a.app.Settings.BumpArchivedRev()
			}
		}
		form.SelectMenu(form.SelectMenuSpec{
			Select: form.SelectSpec{
				Key:    "arch-proj-filter",
				Width:  144,
				Height: 32,
				Value: func() string {
					_ = a.app.Settings.WatchArchivedRev()
					_ = a.app.SidebarSignals().WatchProjects()
					loc := locales.In(c.Locale())
					if a.app.Settings.ArchivedProjectFilter == archivedLooseGroupKey {
						return loc.SettingsArchivedLooseGroup()
					}
					if a.app.Settings.ArchivedProjectFilter != "" {
						if pr, _ := a.app.FindProject(a.app.Settings.ArchivedProjectFilter); pr != nil {
							return pr.Name
						}
					}
					return loc.SettingsArchivedFilterAll()
				},
			},
			MenuWidth: 200,
			Options: func() []form.SelectOption {
				loc := locales.In(locales.ActiveLocale())
				cur := a.app.Settings.ArchivedProjectFilter
				opts := make([]form.SelectOption, 0, len(a.app.Projects)+2)
				opts = append(opts, form.SelectOption{Key: "all", Title: loc.SettingsArchivedFilterAll(), Selected: cur == "", OnClick: setProjectFilter("")})
				for _, pr := range a.app.Projects {
					opts = append(opts, form.SelectOption{Key: "proj-" + pr.ID, Title: pr.Name, Selected: cur == pr.ID, OnClick: setProjectFilter(pr.ID)})
				}
				opts = append(opts, form.SelectOption{
					Key:      "loose",
					Title:    loc.SettingsArchivedLooseGroup(),
					Selected: cur == archivedLooseGroupKey,
					OnClick:  setProjectFilter(archivedLooseGroupKey),
				})
				return opts
			},
		}).Label(locales.SettingsArchivedFilterAll)

		ui.Show(func() bool {
			_ = a.app.Settings.WatchArchivedRev()
			sb := a.app.SidebarSignals()
			_, _ = sb.WatchSessions(), sb.WatchProjects()
			d := resolveData(false)
			return len(d.groups) > 0 && !d.forceExpanded
		}, func() {
			archivedReactiveBtn("arch-toggle-groups", func() string {
				_ = a.app.Settings.WatchArchivedRev()
				sb := a.app.SidebarSignals()
				_, _ = sb.WatchSessions(), sb.WatchProjects()
				loc := locales.In(c.Locale())
				if a.anyArchivedGroupCollapsed(resolveData(false).groups) {
					return loc.SettingsArchivedExpandAll()
				}
				return loc.SettingsArchivedCollapseAll()
			}, func() {
				groups := resolveData(true).groups
				expand := a.anyArchivedGroupCollapsed(groups)
				for _, g := range groups {
					a.app.Settings.ArchivedExpandedGroups[g.key] = expand
				}
				a.app.Settings.BumpArchivedRev()
			})
		})
		ui.Show(func() bool {
			_ = a.app.Settings.WatchArchivedRev()
			_ = a.app.SidebarSignals().WatchSessions()
			n, _ := a.archivedSessionsCached("", "")
			return n > 1 || a.app.Settings.ArchivedSelectMode
		}, func() {
			archivedReactiveBtn("arch-toggle-select", func() string {
				_ = a.app.Settings.WatchArchivedRev()
				loc := locales.In(c.Locale())
				if a.app.Settings.ArchivedSelectMode {
					return loc.SettingsArchivedBatchDone()
				}
				return loc.SettingsArchivedBatchSelect()
			}, func() {
				a.app.Settings.ArchivedSelectMode = !a.app.Settings.ArchivedSelectMode
				if !a.app.Settings.ArchivedSelectMode {
					clear(a.app.Settings.ArchivedSelected)
				}
				a.app.Settings.BumpArchivedRev()
			})
		})
		action.Button(action.ButtonSpec{
			Key:   "arch-clear-all",
			Label: locales.SettingsArchivedClearAll,
			Tone:  action.ToneDangerOutline,
			Size:  action.SizeMD,
			OnClick: func() {
				a.app.Settings.SetArchivedClearConfirm(true)
			},
		})
	})
}

func (a *view) buildArchivedBatchBar(resolveData func(bool) archivedViewData, ap archivedPalette) {
	c := ui.Current()
	ui.Row().Key("arch-batch-bar").Style(s.Width(s.Fill), s.Wrap(true), s.NoShrink(true), s.Padding(8, 12), s.BorderWidth(1), s.Gap(8), s.Align(s.Center), ap.card).Children(func() {
		archivedReactiveBtn("arch-sel-all", func() string {
			_ = a.app.Settings.WatchArchivedRev()
			sb := a.app.SidebarSignals()
			_, _ = sb.WatchSessions(), sb.WatchProjects()
			loc := locales.In(c.Locale())
			archived := resolveData(false).archived
			if len(a.archivedSelectedIDs(archived)) == len(archived) {
				return loc.SettingsArchivedDeselectAll()
			}
			return loc.SettingsArchivedSelectAll()
		}, func() {
			archived := resolveData(true).archived
			if len(a.archivedSelectedIDs(archived)) == len(archived) {
				clear(a.app.Settings.ArchivedSelected)
			} else {
				for _, sess := range archived {
					a.app.Settings.ArchivedSelected[sess.ID] = true
				}
			}
			a.app.Settings.BumpArchivedRev()
		})
		ui.Text(func() string {
			_ = a.app.Settings.WatchArchivedRev()
			sb := a.app.SidebarSignals()
			_, _ = sb.WatchSessions(), sb.WatchProjects()
			return locales.In(c.Locale()).SettingsArchivedSelectedCount(len(a.archivedSelectedIDs(resolveData(false).archived)))
		}).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		ui.Show(func() bool {
			_ = a.app.Settings.WatchArchivedRev()
			sb := a.app.SidebarSignals()
			_, _ = sb.WatchSessions(), sb.WatchProjects()
			return len(a.archivedSelectedIDs(resolveData(false).archived)) > 0
		}, func() {
			action.Button(action.ButtonSpec{
				Key:   "arch-batch-restore",
				Label: locales.SettingsArchivedBatchRestore,
				Tone:  action.ToneOutline,
				Size:  action.SizeMD,
				OnClick: func() {
					for _, id := range a.archivedSelectedIDs(resolveData(true).archived) {
						if a.host.SetSessionArchived != nil {
							a.host.SetSessionArchived(id, false)
						}
					}
					clear(a.app.Settings.ArchivedSelected)
					a.app.Settings.ArchivedSelectMode = false
					a.app.Settings.BumpArchivedRev()
				},
			})
			action.Button(action.ButtonSpec{
				Key:   "arch-batch-delete",
				Label: locales.SettingsArchivedBatchDelete,
				Tone:  action.ToneDangerOutline,
				Size:  action.SizeMD,
				OnClick: func() {
					win := a.app.MainWindow()
					win.Confirms.SetArchivedBatchDeleteIDs(append([]string(nil), a.archivedSelectedIDs(resolveData(true).archived)...))
				},
			})
		})
	})
}
