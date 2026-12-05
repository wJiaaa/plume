// settings_archived.go 提供已归档会话按项目折叠分组（默认收起）、项目筛选、搜索、一键展开/收起与批量管理页面。
package dialog

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const archivedLooseGroupKey = "__loose__"

type archivedProjectGroup struct {
	key      string
	label    string
	sessions []session.Summary
}

type archivedFlatRow struct {
	key      string
	isHeader bool
	first    bool
	groupKey string
	label    string
	count    int
	expanded bool
	summary  session.Summary
}

func archivedSessionsSignature(sessions []session.Summary, projects []project.Project, query, projectFilter string) uint64 {
	h := uint64(14695981039346656037)
	h = kit.FnvMixString(h, query)
	h = kit.FnvMixString(h, projectFilter)
	h = kit.FnvMixUint64(h, uint64(len(sessions)))
	h = kit.FnvMixUint64(h, uint64(len(projects)))
	for i := range projects {
		h = kit.FnvMixString(h, projects[i].ID)
		h = kit.FnvMixString(h, projects[i].Name)
	}
	for i := range sessions {
		s := &sessions[i]
		if !s.Archived {
			continue
		}
		h = kit.FnvMixString(h, s.ID)
		h = kit.FnvMixString(h, s.Title)
		h = kit.FnvMixString(h, s.ProjectID)
		h = kit.FnvMixBool(h, s.Pinned)
		h = kit.FnvMixUint64(h, uint64(s.MessageCount))
		h = kit.FnvMixUint64(h, uint64(s.UpdatedAt))
	}
	return h
}

func (a *view) archivedGroupKeyFor(s session.Summary) string {
	if s.ProjectID != "" {
		if pr, _ := a.FindProject(s.ProjectID); pr != nil {
			return pr.ID
		}
	}
	return archivedLooseGroupKey
}

func (a *view) archivedSessionsCached(query, projectFilter string) (allCount int, filtered []session.Summary) {
	sig := archivedSessionsSignature(a.Sessions, a.Projects, query, projectFilter)
	if a.Settings.ArchivedCacheValid && a.Settings.ArchivedCacheSig == sig && a.Settings.ArchivedCacheCount == len(a.Sessions) {
		return a.Settings.ArchivedAllCount, a.Settings.ArchivedFiltered
	}
	allArchived := make([]session.Summary, 0)
	for _, s := range a.Sessions {
		if s.Archived {
			allArchived = append(allArchived, s)
		}
	}
	sort.SliceStable(allArchived, func(i, j int) bool { return allArchived[i].UpdatedAt > allArchived[j].UpdatedAt })
	matched := make([]session.Summary, 0, len(allArchived))
	for _, s := range allArchived {
		if projectFilter != "" && a.archivedGroupKeyFor(s) != projectFilter {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(s.Title), query) {
			continue
		}
		matched = append(matched, s)
	}
	a.Settings.ArchivedCacheValid = true
	a.Settings.ArchivedCacheSig = sig
	a.Settings.ArchivedCacheCount = len(a.Sessions)
	a.Settings.ArchivedAllCount = len(allArchived)
	a.Settings.ArchivedFiltered = matched
	return a.Settings.ArchivedAllCount, a.Settings.ArchivedFiltered
}

func (a *view) buildArchivedGroups(items []session.Summary, m locales.Messages) []archivedProjectGroup {
	byKey := map[string][]session.Summary{}
	for _, s := range items {
		k := a.archivedGroupKeyFor(s)
		byKey[k] = append(byKey[k], s)
	}
	var groups []archivedProjectGroup
	for _, pr := range a.Projects {
		if list := byKey[pr.ID]; len(list) > 0 {
			groups = append(groups, archivedProjectGroup{key: pr.ID, label: pr.Name, sessions: list})
			delete(byKey, pr.ID)
		}
	}
	if list := byKey[archivedLooseGroupKey]; len(list) > 0 {
		groups = append(groups, archivedProjectGroup{
			key:      archivedLooseGroupKey,
			label:    m.SettingsArchivedLooseGroup(),
			sessions: list,
		})
	}
	return groups
}

func (a *view) buildArchivedPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	if a.Settings.ArchivedProjectFilter != "" && a.Settings.ArchivedProjectFilter != archivedLooseGroupKey {
		if pr, _ := a.FindProject(a.Settings.ArchivedProjectFilter); pr == nil {
			a.Settings.ArchivedProjectFilter = ""
		}
	}
	query := strings.ToLower(strings.TrimSpace(a.Settings.ArchivedQuery))
	allArchivedCount, archived := a.archivedSessionsCached(query, a.Settings.ArchivedProjectFilter)
	groups := a.buildArchivedGroups(archived, m)
	if a.Settings.ArchivedExpandedGroups == nil {
		a.Settings.ArchivedExpandedGroups = map[string]bool{}
	}

	// 顶部搜索、项目筛选、全部展开/收起与批量工具栏
	if allArchivedCount > 0 {
		ui.Row(c.Key("arch-toolbar")).FillWidth().Wrap().Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.SearchInputBox(c, p, kit.SearchInputSpec{
				BoxKey:      "arch-search-box",
				InputKey:    "arch-search-input",
				ClearKey:    "arch-search-clear",
				Query:       &a.Settings.ArchivedQuery,
				Label:       m.SettingsArchivedSearchLabel(),
				Placeholder: m.SettingsArchivedSearchPlaceholder(),
				ClearLabel:  m.SettingsArchivedSearchClear(),
				Height:      32,
				FontSize:    13,
				IconSize:    13.5,
				PadX:        10,
			}).Basis(180).MaxWidthPercent(100)
			filterLabel := m.SettingsArchivedFilterAll()
			if a.Settings.ArchivedProjectFilter == archivedLooseGroupKey {
				filterLabel = m.SettingsArchivedLooseGroup()
			} else if a.Settings.ArchivedProjectFilter != "" {
				if pr, _ := a.FindProject(a.Settings.ArchivedProjectFilter); pr != nil {
					filterLabel = pr.Name
				}
			}
			filterSel := form.Select(c, p, form.SelectSpec{
				Key:    "arch-proj-filter",
				Label:  m.SettingsArchivedFilterAll(),
				Value:  filterLabel,
				Width:  144,
				Height: 32,
			})
			filterSel.Menu(func(menu *ui.Menu) {
				if menu.Item(m.SettingsArchivedFilterAll()).Chosen() {
					a.Settings.ArchivedProjectFilter = ""
				}
				for _, pr := range a.Projects {
					pid := pr.ID
					if menu.Item(pr.Name).Chosen() {
						a.Settings.ArchivedProjectFilter = pid
					}
				}
				if menu.Item(m.SettingsArchivedLooseGroup()).Chosen() {
					a.Settings.ArchivedProjectFilter = archivedLooseGroupKey
				}
			})
			forceExpanded := query != "" || a.Settings.ArchivedProjectFilter != "" || a.Settings.ArchivedSelectMode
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
				kit.SettingsButton(c, "arch-toggle-groups", toggleLabel, p, func() {
					for _, g := range groups {
						a.Settings.ArchivedExpandedGroups[g.key] = anyCollapsed
					}
				})
			}
			if allArchivedCount > 1 || a.Settings.ArchivedSelectMode {
				selLabel := m.SettingsArchivedBatchSelect()
				if a.Settings.ArchivedSelectMode {
					selLabel = m.SettingsArchivedBatchDone()
				}
				kit.SettingsButton(c, "arch-toggle-select", selLabel, p, func() {
					a.Settings.ArchivedSelectMode = !a.Settings.ArchivedSelectMode
					if !a.Settings.ArchivedSelectMode {
						clear(a.Settings.ArchivedSelected)
					}
				})
			}
			kit.SettingsDangerButton(c, "arch-clear-all", m.SettingsArchivedClearAll(), p, func() {
				a.Settings.ArchivedClearConfirm = true
			})
		})
	}

	if a.Settings.ArchivedSelectMode && len(archived) > 0 {
		a.buildArchivedBatchBar(c, archived, p, m)
	}

	ui.Column(c.Key("arch-section")).Grow(1).MinHeight(0).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.SettingsArchivedSectionTitle(len(archived))).FontSize(12.5).FontWeight(500).
			TextColor(p.InkMuted).Padding(0, 2).Shrink(0)
		if len(archived) == 0 {
			emptyMsg := m.SettingsArchivedEmpty()
			if query != "" || a.Settings.ArchivedProjectFilter != "" {
				emptyMsg = m.SettingsArchivedEmptySearch()
			}
			ui.Box(c).FillWidth().Padding(28, 16).Center().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Text(c, emptyMsg).FontSize(13).TextColor(p.InkFaint)
			})
			return
		}
		now := c.Now()
		reduced := a.ReduceMotion(c)
		forceExpanded := query != "" || a.Settings.ArchivedProjectFilter != "" || a.Settings.ArchivedSelectMode
		rows := make([]archivedFlatRow, 0, len(groups)+len(archived))
		for gi, g := range groups {
			expanded := forceExpanded || a.Settings.ArchivedExpandedGroups[g.key]
			rows = append(rows, archivedFlatRow{key: "hdr:" + g.key, isHeader: true, first: gi == 0, groupKey: g.key, label: g.label, count: len(g.sessions), expanded: expanded})
			if expanded {
				for _, s := range g.sessions {
					rows = append(rows, archivedFlatRow{key: "sess:" + s.ID, summary: s})
				}
			}
		}
		a.Settings.ArchivedListState.Key = func(i int) any {
			if i >= 0 && i < len(rows) {
				return rows[i].key
			}
			return i
		}
		archWrap := ui.Box(c.Key("arch-groups-wrap")).Shrink(1).MinHeight(0).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip()
		archWrap.Children(func() {
			listEl := ui.List(c.Key("arch-groups-list"), &a.Settings.ArchivedListState, len(rows), func(i int) {
				r := rows[i]
				if !r.isHeader {
					a.buildArchivedSessionRow(c, r.summary, now, p, m)
					return
				}
				hdr := ui.ButtonBase(c.Key("arch-grp-hdr-"+r.groupKey)).FillWidth().Height(38).Padding(0, 14).AlignItems(ui.Center).Label(r.label)
				if !r.first {
					hdr.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
				}
				if !forceExpanded {
					hdr.Cursor(ui.CursorPointer).Expanded(r.expanded)
					if hdr.Hovered() {
						hdr.Background(p.CardHover.Alpha(0.6))
					}
					p.Hover(hdr)
				}
				gKey := r.groupKey
				hdr.Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if !forceExpanded {
							anim.RotatingChevron(c, r.expanded, 12, anim.ChevronHoverColor(p, hdr, "arch-chev-col", hdr.Hovered(), p.InkFaint, p.InkMuted), 0, reduced)
						}
						ui.Icon(c, icons.Folder).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
						ui.Text(c, r.label).FontSize(13).FontWeight(500).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
						ui.Text(c, fmt.Sprintf("%d", r.count)).FontSize(11.5).TextColor(p.InkFaint).FontFeatures("tnum").Shrink(0)
					})
				})
				if !forceExpanded {
					hdr.OnClick(func() { a.Settings.ArchivedExpandedGroups[gKey] = !a.Settings.ArchivedExpandedGroups[gKey] })
				}
			}).FillWidth().Shrink(1).MinHeight(0).Scrollbars(false).TrackScroll(&a.Settings.SettingsScroll)
			anim.AttachNativeListPhysics(c, p, "arch-groups-list", archWrap, listEl, &a.Settings.SettingsScroll, anim.NativeScrollOptions{Reduced: reduced, TopInset: 4, BottomInset: 4})
		})
	})
}

func (a *view) buildArchivedBatchBar(c *ui.Context, archived []session.Summary, p theme.Palette, m locales.Messages) {
	selectedIDs := make([]string, 0)
	for _, s := range archived {
		if a.Settings.ArchivedSelected[s.ID] {
			selectedIDs = append(selectedIDs, s.ID)
		}
	}
	allChecked := len(selectedIDs) == len(archived)
	ui.Row(c.Key("arch-batch-bar")).FillWidth().Wrap().Shrink(0).Padding(8, 12).Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Gap(8).AlignItems(ui.Center).Children(func() {
		toggleAllLabel := m.SettingsArchivedSelectAll()
		if allChecked {
			toggleAllLabel = m.SettingsArchivedDeselectAll()
		}
		kit.SettingsButton(c, "arch-sel-all", toggleAllLabel, p, func() {
			if allChecked {
				clear(a.Settings.ArchivedSelected)
				return
			}
			for _, s := range archived {
				a.Settings.ArchivedSelected[s.ID] = true
			}
		})
		ui.Text(c, m.SettingsArchivedSelectedCount(len(selectedIDs))).FontSize(12.5).TextColor(p.InkMuted)
		ui.Spacer(c)
		if len(selectedIDs) > 0 {
			kit.SettingsButton(c, "arch-batch-restore", m.SettingsArchivedBatchRestore(), p, func() {
				for _, id := range selectedIDs {
					a.host.SetSessionArchived(id, false)
				}
				clear(a.Settings.ArchivedSelected)
				a.Settings.ArchivedSelectMode = false
			})
			kit.SettingsDangerButton(c, "arch-batch-delete", m.SettingsArchivedBatchDelete(), p, func() {
				a.Overlays.ArchivedBatchDeleteIDs = append([]string(nil), selectedIDs...)
			})
		}
	})
}

func (a *view) buildArchivedSessionRow(c *ui.Context, s session.Summary, now time.Time, p theme.Palette, m locales.Messages) {
	title := s.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	detail := m.SettingsArchivedItemDetail(s.MessageCount, kit.SessionAgeIfValid(m, s.UpdatedAt, now))
	row := ui.Row(c.Key("arch-"+s.ID)).FillWidth().Padding(10, 16, 10, 32).Gap(12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	row.Children(func() {
		if a.Settings.ArchivedSelectMode {
			checked := a.Settings.ArchivedSelected[s.ID]
			cb := ui.ButtonBase(c.Key("arch-cb-"+s.ID)).Size(22, 22).Radius(p.RSM).Center().
				Cursor(ui.CursorPointer).Label(m.SettingsArchivedSelectItemLabel(title))
			ic, col := icons.Square, p.InkFaint
			if checked {
				ic, col = icons.CheckSquare, p.Accent
			}
			toggleSel := func() {
				if a.Settings.ArchivedSelected[s.ID] {
					delete(a.Settings.ArchivedSelected, s.ID)
				} else {
					a.Settings.ArchivedSelected[s.ID] = true
				}
			}
			cb.Children(func() { ui.Icon(c, ic).Size(15, 15).TextColor(col) })
			cb.OnClick(toggleSel)
		}
		openBtn := ui.ButtonBase(c.Key("arch-open-"+s.ID)).Grow(1).MinWidth(0).Clip().Radius(p.RSM).Padding(4, 6).
			Cursor(ui.CursorPointer).Label(m.SettingsArchivedOpenItemLabel(title))
		if openBtn.Hovered() {
			openBtn.Background(p.CardHover)
		}
		p.Hover(openBtn).Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					if s.Pinned {
						ui.Icon(c, icons.Pin).Size(12, 12).TextColor(p.Accent).Shrink(0)
					}
					ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				})
				ui.Text(c, detail).FontSize(12).TextColor(p.InkFaint).SingleLine()
			})
		})
		openBtn.OnClick(func() {
			if a.Settings.ArchivedSelectMode {
				if a.Settings.ArchivedSelected[s.ID] {
					delete(a.Settings.ArchivedSelected, s.ID)
				} else {
					a.Settings.ArchivedSelected[s.ID] = true
				}
				return
			}
			a.Settings.SettingsOpen = false
			a.host.OpenSession(s.ID)
		})
		if !a.Settings.ArchivedSelectMode {
			ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
				kit.SettingsButton(c, "arch-restore-"+s.ID, m.SettingsArchivedRestore(), p, func() { a.host.SetSessionArchived(s.ID, false) })
				kit.SettingsDangerButton(c, "arch-del-"+s.ID, m.SettingsArchivedDelete(), p, func() { a.host.OpenSessionDeleteConfirm(s) })
			})
		}
	})
}
