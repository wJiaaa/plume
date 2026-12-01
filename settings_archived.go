// 设置弹窗「已归档的聊天」管理页面。
package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/session"
)

func (a *app) buildArchivedPage(c *ui.Context, p palette) {
	allArchived := make([]session.Summary, 0)
	for _, s := range a.sessions {
		if s.Archived {
			allArchived = append(allArchived, s)
		}
	}
	sort.SliceStable(allArchived, func(i, j int) bool { return allArchived[i].UpdatedAt > allArchived[j].UpdatedAt })

	query := strings.ToLower(strings.TrimSpace(a.archivedQuery))
	archived := make([]session.Summary, 0, len(allArchived))
	for _, s := range allArchived {
		if query == "" || strings.Contains(strings.ToLower(s.Title), query) {
			archived = append(archived, s)
		}
	}

	// 顶部搜索与批量工具栏
	if len(allArchived) > 0 {
		ui.Row(c.Key("arch-toolbar")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			searchInputBox(c, p, searchInputSpec{
				boxKey:      "arch-search-box",
				inputKey:    "arch-search-input",
				clearKey:    "arch-search-clear",
				query:       &a.archivedQuery,
				label:       "搜索已归档聊天",
				placeholder: "按标题筛选已归档聊天…",
				clearLabel:  "清空搜索",
				height:      32,
				fontSize:    13,
				iconSize:    13.5,
				padX:        10,
			})
			if len(allArchived) > 1 {
				selLabel := "批量选择"
				if a.archivedSelectMode {
					selLabel = "完成选择"
				}
				a.settingsButton(c, "arch-toggle-select", selLabel, p, func() {
					a.archivedSelectMode = !a.archivedSelectMode
					if !a.archivedSelectMode {
						clear(a.archivedSelected)
					}
				})
			}
			a.settingsDangerButton(c, "arch-clear-all", "清空全部", p, func() {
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
		ui.Row(c.Key("arch-batch-bar")).FillWidth().Padding(8, 12).Radius(p.rCard).
			Background(p.card).Border(1, p.lineSoft).Gap(8).AlignItems(ui.Center).Children(func() {
			toggleAllLabel := "全选"
			if allChecked {
				toggleAllLabel = "取消全选"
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
			ui.Text(c, fmt.Sprintf("已选 %d 项", len(selectedIDs))).FontSize(12.5).TextColor(p.inkMuted)
			ui.Spacer(c)
			if len(selectedIDs) > 0 {
				a.settingsButton(c, "arch-batch-restore", "批量取消归档", p, func() {
					for _, id := range selectedIDs {
						a.setSessionArchived(id, false)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
				a.settingsDangerButton(c, "arch-batch-delete", "批量删除", p, func() {
					for _, id := range selectedIDs {
						a.deleteSession(id)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
			}
		})
	}

	a.settingsSectionBlock(c, fmt.Sprintf("已归档的聊天（%d）", len(archived)), p, func() {
		if len(archived) == 0 {
			emptyMsg := "没有已归档的聊天"
			if query != "" {
				emptyMsg = "没有匹配的已归档聊天"
			}
			ui.Box(c).FillWidth().Padding(28, 16).Center().Children(func() {
				ui.Text(c, emptyMsg).FontSize(13).TextColor(p.inkFaint)
			})
			return
		}
		now := c.Now()
		for _, item := range archived {
			s := item
			title := s.Title
			if title == "" {
				title = "新会话"
			}
			detail := fmt.Sprintf("%d 条消息 · %s", s.MessageCount, sessionAge(time.UnixMilli(s.UpdatedAt), now))
			ui.Row(c.Key("arch-"+s.ID)).FillWidth().Padding(12, 16).Gap(12).AlignItems(ui.Center).Children(func() {
				if a.archivedSelectMode {
					checked := a.archivedSelected[s.ID]
					cb := ui.ButtonBase(c.Key("arch-cb-"+s.ID)).Size(22, 22).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label("选择 " + title)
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
					Cursor(ui.CursorPointer).Label("打开归档会话「" + title + "」")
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
						a.settingsButton(c, "arch-restore-"+s.ID, "取消归档", p, func() {
							a.setSessionArchived(s.ID, false)
						})
						a.settingsDangerButton(c, "arch-del-"+s.ID, "删除", p, func() {
							a.openSessionDeleteConfirm(s)
						})
					})
				}
			})
		}
	})
}
