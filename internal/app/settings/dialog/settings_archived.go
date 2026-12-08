// settings_archived.go 提供已归档会话按项目折叠分组（默认收起）、项目筛选、搜索、一键展开/收起与批量管理页面。
package dialog

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const archivedLooseGroupKey = "__loose__"

type archivedProjectGroup struct {
	key, label string
	sessions   []session.Summary
}

type archivedFlatRow struct {
	key, groupKey, label string
	isHeader, first      bool
	count                int
	summary              session.Summary
}

func (a *view) buildArchivedPage(p theme.Palette, m locales.Messages) {
	if a.Settings.ArchivedExpandedGroups == nil {
		a.Settings.ArchivedExpandedGroups = map[string]bool{}
	}
	if a.Settings.ArchivedSelected == nil {
		a.Settings.ArchivedSelected = map[string]bool{}
	}
	querySig := ui.NewSignal(a.Settings.ArchivedQuery)
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if querySig.Peek() != a.Settings.ArchivedQuery {
			querySig.Set(a.Settings.ArchivedQuery)
		}
	})
	reduced := a.ReduceMotion()

	resolveData := func() (query string, allCount int, archived []session.Summary, groups []archivedProjectGroup, forceExpanded bool) {
		if a.Settings.ArchivedProjectFilter != "" && a.Settings.ArchivedProjectFilter != archivedLooseGroupKey {
			if pr, _ := a.FindProject(a.Settings.ArchivedProjectFilter); pr == nil {
				a.Settings.ArchivedProjectFilter = ""
			}
		}
		query = strings.ToLower(strings.TrimSpace(querySig.Get()))
		allCount, archived = a.archivedSessionsCached(query, a.Settings.ArchivedProjectFilter)
		groups = a.buildArchivedGroups(archived, m)
		forceExpanded = query != "" || a.Settings.ArchivedProjectFilter != "" || a.Settings.ArchivedSelectMode
		return
	}

	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		allCount, _ := a.archivedSessionsCached("", "")
		return allCount > 0
	}, func() {
		a.buildArchivedToolbar(querySig, resolveData, p, m)
	})

	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		_, _, archived, _, _ := resolveData()
		if a.Settings.ArchivedSelectMode && len(archived) > 0 {
			a.buildArchivedBatchBar(archived, p, m)
		}
	})

	rowsMemo := ui.NewMemoFunc(func() []archivedFlatRow {
		_ = a.Signals.Watch(kit.DomainSettings)
		_, _, archived, groups, forceExpanded := resolveData()
		rows := make([]archivedFlatRow, 0, len(groups)+len(archived))
		for gi, g := range groups {
			expanded := forceExpanded || a.Settings.ArchivedExpandedGroups[g.key]
			rows = append(rows, archivedFlatRow{key: "hdr:" + g.key, isHeader: true, first: gi == 0, groupKey: g.key, label: g.label, count: len(g.sessions)})
			if expanded {
				for _, sess := range g.sessions {
					rows = append(rows, archivedFlatRow{key: "sess:" + sess.ID, summary: sess})
				}
			}
		}
		return rows
	}, nil)

	ui.Column().Key("arch-section").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(func() string {
			_ = a.Signals.Watch(kit.DomainSettings)
			_, _, archived, _, _ := resolveData()
			return m.SettingsArchivedSectionTitle(len(archived))
		}).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.InkMuted), s.Padding(0, 2), s.NoShrink(true))

		ui.Show(func() bool { return len(rowsMemo.Get()) == 0 }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(28, 16), s.Align(s.Center), s.Justify(s.Center), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
				ui.Text(func() string {
					_ = a.Signals.Watch(kit.DomainSettings)
					if strings.TrimSpace(querySig.Get()) != "" || a.Settings.ArchivedProjectFilter != "" {
						return m.SettingsArchivedEmptySearch()
					}
					return m.SettingsArchivedEmpty()
				}).Style(s.FontSize(13), s.TextColor(p.InkFaint))
			})
		}, func() {
			scrollSt := kit.EnsureScroll(&a.Settings.ArchivedScroll)
			now := kit.WallNow(ui.Current())
			archWrap := ui.Box().Key("arch-groups-wrap").Style(
				s.Shrink(1), s.MinHeight(0), s.Width(s.Fill),
				s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
			)
			archWrap.Children(func() {
				listEl := ui.List(rowsMemo, func(r archivedFlatRow) string { return r.key }, func(r archivedFlatRow, _ ui.ListRow) {
					if !r.isHeader {
						a.buildArchivedSessionRow(r.summary, now, p, m)
						return
					}
					a.buildArchivedGroupHeaderRow(r, querySig, reduced, p)
				})
				listEl.Key("arch-groups-list").Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0))
				listEl.TrackScroll(scrollSt).Scrollbars(false)
				anim.AttachNativeListPhysics(p, "arch-groups-list", archWrap, listEl.Element, scrollSt, anim.NativeScrollOptions{Reduced: reduced, TopInset: 4, BottomInset: 4})
			})
		})
	})
}

func (a *view) buildArchivedToolbar(
	querySig *ui.Signal[string],
	resolveData func() (string, int, []session.Summary, []archivedProjectGroup, bool),
	p theme.Palette,
	m locales.Messages,
) {
	ui.Row().Key("arch-toolbar").Style(s.Width(s.Fill), s.Wrap(true), s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
		kit.SearchInputBox(p, kit.SearchInputSpec{
			BoxKey: "arch-search-box", InputKey: "arch-search-input", ClearKey: "arch-search-clear",
			Query: querySig, Label: m.SettingsArchivedSearchLabel(), Placeholder: m.SettingsArchivedSearchPlaceholder(),
			ClearLabel: m.SettingsArchivedSearchClear(), Height: 32, FontSize: 13, IconSize: 13.5, PadX: 10,
			OnChange: func(v string) { a.Settings.ArchivedQuery = v; a.Signals.Notify(kit.DomainSettings) },
		}).Style(s.Basis(180), s.MaxWidth(s.Percent(100)))

		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			_, allCount, _, groups, forceExpanded := resolveData()
			filterLabel := m.SettingsArchivedFilterAll()
			if a.Settings.ArchivedProjectFilter == archivedLooseGroupKey {
				filterLabel = m.SettingsArchivedLooseGroup()
			} else if a.Settings.ArchivedProjectFilter != "" {
				if pr, _ := a.FindProject(a.Settings.ArchivedProjectFilter); pr != nil {
					filterLabel = pr.Name
				}
			}
			filterSel := form.Select(p, form.SelectSpec{Key: "arch-proj-filter", Label: m.SettingsArchivedFilterAll(), Value: filterLabel, Width: 144, Height: 32})
			filterSel.Menu(func(menu *ui.Menu) {
				menu.Item(m.SettingsArchivedFilterAll()).OnClick(func() { a.Settings.ArchivedProjectFilter = ""; a.Signals.Notify(kit.DomainSettings) })
				for _, pr := range a.Projects {
					pid := pr.ID
					menu.Item(pr.Name).OnClick(func() { a.Settings.ArchivedProjectFilter = pid; a.Signals.Notify(kit.DomainSettings) })
				}
				menu.Item(m.SettingsArchivedLooseGroup()).OnClick(func() { a.Settings.ArchivedProjectFilter = archivedLooseGroupKey; a.Signals.Notify(kit.DomainSettings) })
			})
			if len(groups) > 0 && !forceExpanded {
				anyCollapsed := false
				for _, g := range groups {
					if !a.Settings.ArchivedExpandedGroups[g.key] {
						anyCollapsed = true
						break
					}
				}
				toggleLabel := m.SettingsArchivedCollapseAll()
				if anyCollapsed {
					toggleLabel = m.SettingsArchivedExpandAll()
				}
				kit.SettingsButton("arch-toggle-groups", toggleLabel, p, func() {
					for _, g := range groups {
						a.Settings.ArchivedExpandedGroups[g.key] = anyCollapsed
					}
					a.Signals.Notify(kit.DomainSettings)
				})
			}
			if allCount > 1 || a.Settings.ArchivedSelectMode {
				selLabel := m.SettingsArchivedBatchSelect()
				if a.Settings.ArchivedSelectMode {
					selLabel = m.SettingsArchivedBatchDone()
				}
				kit.SettingsButton("arch-toggle-select", selLabel, p, func() {
					a.Settings.ArchivedSelectMode = !a.Settings.ArchivedSelectMode
					if !a.Settings.ArchivedSelectMode {
						clear(a.Settings.ArchivedSelected)
					}
					a.Signals.Notify(kit.DomainSettings)
				})
			}
			kit.SettingsDangerButton("arch-clear-all", m.SettingsArchivedClearAll(), p, func() {
				a.Settings.ArchivedClearConfirm = true
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			})
		})
	})
}

func (a *view) buildArchivedGroupHeaderRow(r archivedFlatRow, querySig *ui.Signal[string], reduced bool, p theme.Palette) {
	gKey := r.groupKey
	isForced := func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		return strings.TrimSpace(querySig.Get()) != "" || a.Settings.ArchivedProjectFilter != "" || a.Settings.ArchivedSelectMode
	}
	isExpanded := func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		return isForced() || a.Settings.ArchivedExpandedGroups[gKey]
	}
	hovered := ui.NewSignal(false)
	attrs := []s.Attr{
		s.Width(s.Fill), s.Height(38), s.Padding(0, 14), s.Align(s.Center), s.Background(s.Transparent),
		s.When(func() bool { return !isForced() }, s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover.Alpha(0.6)))),
		theme.HoverAttr(p.Animating),
	}
	if !r.first {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	hdr := ui.ButtonBase().Key("arch-grp-hdr-" + gKey).Style(attrs...).Label(r.label).Expanded(isExpanded).OnHover(func(in bool) { hovered.Set(in) })
	arrowCol := ui.AnimateColorTo(func() s.Color {
		if hovered.Get() {
			return p.InkMuted
		}
		return p.InkFaint
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: theme.EasePlumeOut, NonMotion: true})
	rot := theme.AnimateToOrJump(func() float32 {
		if isExpanded() {
			return 90
		}
		return 0
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: theme.EasePlumeOut}, func() bool { return reduced })
	hdr.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return !isForced() }, func() {
				ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(arrowCol.Get), ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }))
			})
			ui.Icon(icons.Folder).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
			ui.Text(r.label).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Text(fmt.Sprintf("%d", r.count)).Style(s.FontSize(11.5), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.NoShrink(true))
		})
	})
	hdr.OnClick(func() {
		if !ui.Untrack(isForced) {
			a.Settings.ArchivedExpandedGroups[gKey] = !a.Settings.ArchivedExpandedGroups[gKey]
			a.Signals.Notify(kit.DomainSettings)
		}
	})
}

func (a *view) buildArchivedBatchBar(archived []session.Summary, p theme.Palette, m locales.Messages) {
	selectedIDs := make([]string, 0)
	for _, sess := range archived {
		if a.Settings.ArchivedSelected[sess.ID] {
			selectedIDs = append(selectedIDs, sess.ID)
		}
	}
	allChecked := len(selectedIDs) == len(archived)
	ui.Row().Key("arch-batch-bar").Style(s.Width(s.Fill), s.Wrap(true), s.NoShrink(true), s.Padding(8, 12), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Gap(8), s.Align(s.Center)).Children(func() {
		toggleAllLabel := m.SettingsArchivedSelectAll()
		if allChecked {
			toggleAllLabel = m.SettingsArchivedDeselectAll()
		}
		kit.SettingsButton("arch-sel-all", toggleAllLabel, p, func() {
			if allChecked {
				clear(a.Settings.ArchivedSelected)
			} else {
				for _, sess := range archived {
					a.Settings.ArchivedSelected[sess.ID] = true
				}
			}
			a.Signals.Notify(kit.DomainSettings)
		})
		ui.Text(m.SettingsArchivedSelectedCount(len(selectedIDs))).Style(s.FontSize(12.5), s.TextColor(p.InkMuted))
		ui.Spacer()
		if len(selectedIDs) > 0 {
			kit.SettingsButton("arch-batch-restore", m.SettingsArchivedBatchRestore(), p, func() {
				for _, id := range selectedIDs {
					if a.host.SetSessionArchived != nil {
						a.host.SetSessionArchived(id, false)
					}
				}
				clear(a.Settings.ArchivedSelected)
				a.Settings.ArchivedSelectMode = false
				a.Signals.Notify(kit.DomainSettings)
			})
			kit.SettingsDangerButton("arch-batch-delete", m.SettingsArchivedBatchDelete(), p, func() {
				a.Overlays.ArchivedBatchDeleteIDs = append([]string(nil), selectedIDs...)
				a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			})
		}
	})
}

func (a *view) buildArchivedSessionRow(sess session.Summary, now time.Time, p theme.Palette, m locales.Messages) {
	title := sess.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	detail := m.SettingsArchivedItemDetail(sess.MessageCount, kit.SessionAgeIfValid(m, sess.UpdatedAt, now))
	toggleSel := func() {
		if a.Settings.ArchivedSelected[sess.ID] {
			delete(a.Settings.ArchivedSelected, sess.ID)
		} else {
			a.Settings.ArchivedSelected[sess.ID] = true
		}
		a.Signals.Notify(kit.DomainSettings)
	}
	ui.Row().Key("arch-"+sess.ID).Style(s.Width(s.Fill), s.Padding(10, 16, 10, 32), s.Gap(12), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft)).Children(func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			if !a.Settings.ArchivedSelectMode {
				return
			}
			ic, col := icons.Square, p.InkFaint
			if a.Settings.ArchivedSelected[sess.ID] {
				ic, col = icons.CheckSquare, p.Accent
			}
			cb := ui.ButtonBase().Key("arch-cb-"+sess.ID).Style(s.Width(22), s.Height(22), s.Radius(p.RSM), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label(m.SettingsArchivedSelectItemLabel(title))
			cb.Children(func() { ui.Icon(ic).Style(s.Width(15), s.Height(15), s.TextColor(col)) })
			cb.OnClick(toggleSel)
		})
		openBtn := ui.ButtonBase().Key("arch-open-"+sess.ID).Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Radius(p.RSM), s.Padding(4, 6), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating)).Label(m.SettingsArchivedOpenItemLabel(title))
		openBtn.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					if sess.Pinned {
						ui.Icon(icons.Pin).Style(s.Width(12), s.Height(12), s.TextColor(p.Accent), s.NoShrink(true))
					}
					ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
				ui.Text(detail).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true))
			})
		})
		openBtn.OnClick(func() {
			if a.Settings.ArchivedSelectMode {
				toggleSel()
				return
			}
			a.Settings.SettingsOpen = false
			a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			if a.host.OpenSession != nil {
				a.host.OpenSession(sess.ID)
			}
		})
		ui.Show(func() bool {
			_ = a.Signals.Watch(kit.DomainSettings)
			return !a.Settings.ArchivedSelectMode
		}, func() {
			ui.Row().Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				kit.SettingsButton("arch-restore-"+sess.ID, m.SettingsArchivedRestore(), p, func() {
					if a.host.SetSessionArchived != nil {
						a.host.SetSessionArchived(sess.ID, false)
					}
					a.Signals.Notify(kit.DomainSettings)
				})
				kit.SettingsDangerButton("arch-del-"+sess.ID, m.SettingsArchivedDelete(), p, func() {
					if a.host.OpenSessionDeleteConfirm != nil {
						a.host.OpenSessionDeleteConfirm(sess)
					}
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				})
			})
		})
	})
}
