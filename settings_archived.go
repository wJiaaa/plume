// settings_archived.go 提供已归档会话按项目折叠分组（默认收起）、项目筛选、搜索、一键展开/收起与批量管理页面。
package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/project"
	"plume/internal/session"
	"plume/internal/ui/form"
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
	h = fnvMixString(h, query)
	h = fnvMixString(h, projectFilter)
	h = fnvMixUint64(h, uint64(len(sessions)))
	h = fnvMixUint64(h, uint64(len(projects)))
	for i := range projects {
		h = fnvMixString(h, projects[i].ID)
		h = fnvMixString(h, projects[i].Name)
	}
	for i := range sessions {
		s := &sessions[i]
		if !s.Archived {
			continue
		}
		h = fnvMixString(h, s.ID)
		h = fnvMixString(h, s.Title)
		h = fnvMixString(h, s.ProjectID)
		h = fnvMixBool(h, s.Pinned)
		h = fnvMixUint64(h, uint64(s.MessageCount))
		h = fnvMixUint64(h, uint64(s.UpdatedAt))
	}
	return h
}

func (a *app) archivedGroupKeyFor(s session.Summary) string {
	if s.ProjectID != "" {
		if pr, _ := a.findProject(s.ProjectID); pr != nil {
			return pr.ID
		}
	}
	return archivedLooseGroupKey
}

func (a *app) archivedSessionsCached(query, projectFilter string) (allCount int, filtered []session.Summary) {
	sig := archivedSessionsSignature(a.sessions, a.projects, query, projectFilter)
	if a.archivedCacheValid && a.archivedCacheSig == sig && a.archivedCacheCount == len(a.sessions) {
		return a.archivedAllCount, a.archivedFiltered
	}
	allArchived := make([]session.Summary, 0)
	for _, s := range a.sessions {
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
	a.archivedCacheValid = true
	a.archivedCacheSig = sig
	a.archivedCacheCount = len(a.sessions)
	a.archivedAllCount = len(allArchived)
	a.archivedFiltered = matched
	return a.archivedAllCount, a.archivedFiltered
}

func (a *app) buildArchivedGroups(items []session.Summary, m locales.Messages) []archivedProjectGroup {
	byKey := map[string][]session.Summary{}
	for _, s := range items {
		k := a.archivedGroupKeyFor(s)
		byKey[k] = append(byKey[k], s)
	}
	var groups []archivedProjectGroup
	for _, pr := range a.projects {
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

func (a *app) buildArchivedPage(c *ui.Context, p palette, m locales.Messages) {
	if a.archivedProjectFilter != "" && a.archivedProjectFilter != archivedLooseGroupKey {
		if pr, _ := a.findProject(a.archivedProjectFilter); pr == nil {
			a.archivedProjectFilter = ""
		}
	}
	query := strings.ToLower(strings.TrimSpace(a.archivedQuery))
	allArchivedCount, archived := a.archivedSessionsCached(query, a.archivedProjectFilter)
	groups := a.buildArchivedGroups(archived, m)
	if a.archivedExpandedGroups == nil {
		a.archivedExpandedGroups = map[string]bool{}
	}

	// 顶部搜索、项目筛选、全部展开/收起与批量工具栏
	if allArchivedCount > 0 {
		ui.Row(c.Key("arch-toolbar")).FillWidth().Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			searchInputBox(c, p, searchInputSpec{
				boxKey:      "arch-search-box",
				inputKey:    "arch-search-input",
				clearKey:    "arch-search-clear",
				query:       &a.archivedQuery,
				label:       m.SettingsArchivedSearchLabel(),
				placeholder: m.SettingsArchivedSearchPlaceholder(),
				clearLabel:  m.SettingsArchivedSearchClear(),
				height:      32,
				fontSize:    13,
				iconSize:    13.5,
				padX:        10,
			})
			filterLabel := m.SettingsArchivedFilterAll()
			if a.archivedProjectFilter == archivedLooseGroupKey {
				filterLabel = m.SettingsArchivedLooseGroup()
			} else if a.archivedProjectFilter != "" {
				if pr, _ := a.findProject(a.archivedProjectFilter); pr != nil {
					filterLabel = pr.Name
				}
			}
			filterSel := form.Select(c, p.core, form.SelectSpec{
				Key:    "arch-proj-filter",
				Label:  m.SettingsArchivedFilterAll(),
				Value:  filterLabel,
				Width:  144,
				Height: 32,
			})
			filterSel.Menu(func(menu *ui.Menu) {
				if menu.Item(m.SettingsArchivedFilterAll()).Chosen() {
					a.archivedProjectFilter = ""
				}
				for _, pr := range a.projects {
					pid := pr.ID
					if menu.Item(pr.Name).Chosen() {
						a.archivedProjectFilter = pid
					}
				}
				if menu.Item(m.SettingsArchivedLooseGroup()).Chosen() {
					a.archivedProjectFilter = archivedLooseGroupKey
				}
			})
			forceExpanded := query != "" || a.archivedProjectFilter != "" || a.archivedSelectMode
			if len(groups) > 0 && !forceExpanded {
				anyCollapsed := false
				for _, g := range groups {
					if !a.archivedExpandedGroups[g.key] {
						anyCollapsed = true
						break
					}
				}
				toggleLabel := m.SettingsArchivedCollapseAll()
				if anyCollapsed {
					toggleLabel = m.SettingsArchivedExpandAll()
				}
				a.settingsButton(c, "arch-toggle-groups", toggleLabel, p, func() {
					for _, g := range groups {
						a.archivedExpandedGroups[g.key] = anyCollapsed
					}
				})
			}
			if allArchivedCount > 1 || a.archivedSelectMode {
				selLabel := m.SettingsArchivedBatchSelect()
				if a.archivedSelectMode {
					selLabel = m.SettingsArchivedBatchDone()
				}
				a.settingsButton(c, "arch-toggle-select", selLabel, p, func() {
					a.archivedSelectMode = !a.archivedSelectMode
					if !a.archivedSelectMode {
						clear(a.archivedSelected)
					}
				})
			}
			a.settingsDangerButton(c, "arch-clear-all", m.SettingsArchivedClearAll(), p, func() {
				a.archivedClearConfirm = true
			})
		})
	}

	if a.archivedSelectMode && len(archived) > 0 {
		a.buildArchivedBatchBar(c, archived, p, m)
	}

	ui.Column(c.Key("arch-section")).Grow(1).MinHeight(0).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.SettingsArchivedSectionTitle(len(archived))).FontSize(12.5).FontWeight(500).
			TextColor(p.inkMuted).Padding(0, 2).Shrink(0)
		if len(archived) == 0 {
			emptyMsg := m.SettingsArchivedEmpty()
			if query != "" || a.archivedProjectFilter != "" {
				emptyMsg = m.SettingsArchivedEmptySearch()
			}
			ui.Box(c).FillWidth().Padding(28, 16).Center().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Text(c, emptyMsg).FontSize(13).TextColor(p.inkFaint)
			})
			return
		}
		now := c.Now()
		reduced := a.reduceMotion(c)
		forceExpanded := query != "" || a.archivedProjectFilter != "" || a.archivedSelectMode
		rows := make([]archivedFlatRow, 0, len(groups)+len(archived))
		for gi, g := range groups {
			expanded := forceExpanded || a.archivedExpandedGroups[g.key]
			rows = append(rows, archivedFlatRow{
				key: "hdr:" + g.key, isHeader: true, first: gi == 0,
				groupKey: g.key, label: g.label, count: len(g.sessions), expanded: expanded,
			})
			if expanded {
				for _, s := range g.sessions {
					rows = append(rows, archivedFlatRow{key: "sess:" + s.ID, summary: s})
				}
			}
		}
		a.archivedListState.Key = func(i int) any {
			if i >= 0 && i < len(rows) {
				return rows[i].key
			}
			return i
		}
		ui.List(c.Key("arch-groups-list"), &a.archivedListState, len(rows), func(i int) {
			r := rows[i]
			if r.isHeader {
				hdr := ui.ButtonBase(c.Key("arch-grp-hdr-"+r.groupKey)).FillWidth().Height(38).Padding(0, 14).AlignItems(ui.Center).Label(r.label)
				if !r.first {
					hdr.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
				}
				if !forceExpanded {
					hdr.Cursor(ui.CursorPointer)
					if hdr.Hovered() {
						hdr.Background(p.cardHover.Alpha(0.6))
					}
					p.hover(hdr)
				}
				gKey := r.groupKey
				hdr.Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if !forceExpanded {
							rotatingChevron(c, r.expanded, 12, p.inkFaint, 0, reduced)
						}
						ui.Icon(c, iconFolder).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, r.label).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
						ui.Text(c, fmt.Sprintf("%d", r.count)).FontSize(11.5).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
					})
				})
				if !forceExpanded {
					hdr.OnClick(func() { a.archivedExpandedGroups[gKey] = !a.archivedExpandedGroups[gKey] })
				}
				return
			}
			a.buildArchivedSessionRow(c, r.summary, now, p, m)
		}).Shrink(1).MinHeight(0).FillWidth().Radius(p.rCard).Background(p.card).
			Border(1, p.lineSoft).Clip().TrackScroll(&a.settingsScroll)
	})
}

func (a *app) buildArchivedBatchBar(c *ui.Context, archived []session.Summary, p palette, m locales.Messages) {
	selectedIDs := make([]string, 0)
	for _, s := range archived {
		if a.archivedSelected[s.ID] {
			selectedIDs = append(selectedIDs, s.ID)
		}
	}
	allChecked := len(selectedIDs) == len(archived)
	ui.Row(c.Key("arch-batch-bar")).FillWidth().Shrink(0).Padding(8, 12).Radius(p.rCard).
		Background(p.card).Border(1, p.lineSoft).Gap(8).AlignItems(ui.Center).Children(func() {
		toggleAllLabel := m.SettingsArchivedSelectAll()
		if allChecked {
			toggleAllLabel = m.SettingsArchivedDeselectAll()
		}
		a.settingsButton(c, "arch-sel-all", toggleAllLabel, p, func() {
			if allChecked {
				clear(a.archivedSelected)
				return
			}
			for _, s := range archived {
				a.archivedSelected[s.ID] = true
			}
		})
		ui.Text(c, m.SettingsArchivedSelectedCount(len(selectedIDs))).FontSize(12.5).TextColor(p.inkMuted)
		ui.Spacer(c)
		if len(selectedIDs) > 0 {
			a.settingsButton(c, "arch-batch-restore", m.SettingsArchivedBatchRestore(), p, func() {
				for _, id := range selectedIDs {
					a.setSessionArchived(id, false)
				}
				clear(a.archivedSelected)
				a.archivedSelectMode = false
			})
			a.settingsDangerButton(c, "arch-batch-delete", m.SettingsArchivedBatchDelete(), p, func() {
				a.archivedBatchDeleteIDs = append([]string(nil), selectedIDs...)
			})
		}
	})
}

func (a *app) buildArchivedSessionRow(c *ui.Context, s session.Summary, now time.Time, p palette, m locales.Messages) {
	title := s.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	detail := m.SettingsArchivedItemDetail(s.MessageCount, sessionAgeIfValid(m, s.UpdatedAt, now))
	row := ui.Row(c.Key("arch-"+s.ID)).FillWidth().Padding(10, 16, 10, 32).Gap(12).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	row.Children(func() {
		if a.archivedSelectMode {
			checked := a.archivedSelected[s.ID]
			cb := ui.ButtonBase(c.Key("arch-cb-"+s.ID)).Size(22, 22).Radius(p.rSM).Center().
				Cursor(ui.CursorPointer).Label(m.SettingsArchivedSelectItemLabel(title))
			ic, col := iconSquare, p.inkFaint
			if checked {
				ic, col = iconCheckSquare, p.accent
			}
			cb.Children(func() { ui.Icon(c, ic).Size(15, 15).TextColor(col) })
			cb.OnClick(func() {
				if a.archivedSelected[s.ID] {
					delete(a.archivedSelected, s.ID)
				} else {
					a.archivedSelected[s.ID] = true
				}
			})
		}
		openBtn := ui.ButtonBase(c.Key("arch-open-"+s.ID)).Grow(1).MinWidth(0).Radius(p.rSM).Padding(4, 6).
			Cursor(ui.CursorPointer).Label(m.SettingsArchivedOpenItemLabel(title))
		if openBtn.Hovered() {
			openBtn.Background(p.cardHover)
		}
		p.hover(openBtn).Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					if s.Pinned {
						ui.Icon(c, iconPin).Size(12, 12).TextColor(p.accent).Shrink(0)
					}
					ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
				})
				ui.Text(c, detail).FontSize(12).TextColor(p.inkFaint).SingleLine()
			})
		})
		openBtn.OnClick(func() {
			if a.archivedSelectMode {
				if a.archivedSelected[s.ID] {
					delete(a.archivedSelected, s.ID)
				} else {
					a.archivedSelected[s.ID] = true
				}
				return
			}
			a.settingsOpen = false
			a.openSession(s.ID)
		})
		if !a.archivedSelectMode {
			ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
				a.settingsButton(c, "arch-restore-"+s.ID, m.SettingsArchivedRestore(), p, func() {
					a.setSessionArchived(s.ID, false)
				})
				a.settingsDangerButton(c, "arch-del-"+s.ID, m.SettingsArchivedDelete(), p, func() {
					a.openSessionDeleteConfirm(s)
				})
			})
		}
	})
}
