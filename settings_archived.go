// settings_archived.go 提供已归档会话签名缓存与虚拟化归档管理页面。
package main

import (
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/session"
)

func archivedSessionsSignature(sessions []session.Summary, query string) uint64 {
	h := uint64(14695981039346656037)
	h = fnvMixString(h, query)
	h = fnvMixUint64(h, uint64(len(sessions)))
	for i := range sessions {
		s := &sessions[i]
		if !s.Archived {
			continue
		}
		h = fnvMixString(h, s.ID)
		h = fnvMixString(h, s.Title)
		h = fnvMixBool(h, s.Pinned)
		h = fnvMixUint64(h, uint64(s.MessageCount))
		h = fnvMixUint64(h, uint64(s.UpdatedAt))
	}
	return h
}

func (a *app) archivedSessionsCached(query string) (allCount int, filtered []session.Summary) {
	sig := archivedSessionsSignature(a.sessions, query)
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
	var matched []session.Summary
	if query == "" {
		matched = allArchived
	} else {
		matched = make([]session.Summary, 0, len(allArchived))
		for _, s := range allArchived {
			if strings.Contains(strings.ToLower(s.Title), query) {
				matched = append(matched, s)
			}
		}
	}
	a.archivedCacheValid = true
	a.archivedCacheSig = sig
	a.archivedCacheCount = len(a.sessions)
	a.archivedAllCount = len(allArchived)
	a.archivedFiltered = matched
	return a.archivedAllCount, a.archivedFiltered
}

func (a *app) buildArchivedPage(c *ui.Context, p palette, m locales.Messages) {
	query := strings.ToLower(strings.TrimSpace(a.archivedQuery))
	allArchivedCount, archived := a.archivedSessionsCached(query)

	// 顶部搜索与批量工具栏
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
			if allArchivedCount > 1 {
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

	// 批量操作条
	if a.archivedSelectMode && len(archived) > 0 {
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
					for _, id := range selectedIDs {
						a.deleteSession(id)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
			}
		})
	}

	ui.Column(c.Key("arch-section")).Grow(1).MinHeight(0).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.SettingsArchivedSectionTitle(len(archived))).FontSize(12.5).FontWeight(500).
			TextColor(p.inkMuted).Padding(0, 2).Shrink(0)
		if len(archived) == 0 {
			emptyMsg := m.SettingsArchivedEmpty()
			if query != "" {
				emptyMsg = m.SettingsArchivedEmptySearch()
			}
			ui.Column(c).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Box(c).FillWidth().Padding(28, 16).Center().Children(func() {
					ui.Text(c, emptyMsg).FontSize(13).TextColor(p.inkFaint)
				})
			})
			return
		}
		now := c.Now()
		a.archivedListState.Key = func(i int) any {
			if i >= 0 && i < len(archived) {
				return archived[i].ID
			}
			return i
		}
		ui.List(c.Key("arch-list"), &a.archivedListState, len(archived), func(i int) {
			s := archived[i]
			title := s.Title
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			detail := m.SettingsArchivedItemDetail(s.MessageCount, sessionAgeFor(m, time.UnixMilli(s.UpdatedAt), now))
			row := ui.Row(c.Key("arch-"+s.ID)).FillWidth().Padding(12, 16).Gap(12).AlignItems(ui.Center)
			if i > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
			}
			row.Children(func() {
				if a.archivedSelectMode {
					checked := a.archivedSelected[s.ID]
					cb := ui.ButtonBase(c.Key("arch-cb-"+s.ID)).Size(22, 22).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(m.SettingsArchivedSelectItemLabel(title))
					icon, col := iconSquare, p.inkFaint
					if checked {
						icon, col = iconCheckSquare, p.accent
					}
					cb.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(col) })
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
				applyHoverColors(openBtn, p).Children(func() {
					ui.Column(c).FillWidth().Gap(3).Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							if s.Pinned {
								ui.Icon(c, iconPin).Size(12, 12).TextColor(p.inkFaint).Shrink(0)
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
		}).Shrink(1).MinHeight(0).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Clip().
			TrackScroll(&a.settingsScroll)
	})
}
