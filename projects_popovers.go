// projects_popovers.go 渲染工作区项目选择器、Git 分支切换菜单与侧栏项目右键操作菜单。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/project"
)

// buildProjectPickerPopover 画输入框上方点击项目签弹出的项目选择列表（对齐旧 Plume ProjectPicker）。
func (a *app) buildProjectPickerPopover(c *ui.Context, p palette) {
	if !a.projectPickerOpen {
		return
	}
	m := locales.In(c.Locale())

	curProj := a.currentProject()
	curID := ""
	if curProj != nil {
		curID = curProj.ID
	}

	needle := strings.ToLower(strings.TrimSpace(a.projectPickerQuery))
	var listed []project.Project
	for _, entry := range a.projects {
		if needle == "" {
			listed = append(listed, entry)
			continue
		}
		matched := strings.Contains(strings.ToLower(entry.Name), needle) ||
			strings.Contains(strings.ToLower(entry.Path), needle)
		if !matched {
			for _, f := range entry.Folders {
				if strings.Contains(strings.ToLower(f), needle) {
					matched = true
					break
				}
			}
		}
		if matched {
			listed = append(listed, entry)
		}
	}

	rowRadius := popoverRowRadius(p)
	a.buildPopover(c, p, popoverSpec{
		key:          "project-picker-popover",
		anchorHandle: a.projectPickerHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.ProjectPickerLabel(),
		scrollState:  &a.projectPickerScroll,
		handleEscape: true,
		onClose:      func() { a.closeProjectPicker(c) },
		onCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if a.projectPickerQuery != "" {
					a.projectPickerQuery = ""
					a.projectPickerScroll.Y = 0
				} else {
					a.closeProjectPicker(c)
				}
			}
		},
		header: func() {
			buildPopoverSearchBar(c, "ppick-search", &a.projectPickerQuery, &a.projectSearchHandle, m.ProjectPickerSearchPlaceholder(), p, func() {
				a.closeProjectPicker(c)
			})
		},
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if len(listed) == 0 {
					emptyText := m.ProjectPickerEmpty()
					if len(a.projects) > 0 && needle != "" {
						emptyText = m.ProjectPickerNoMatch()
					}
					popoverMenuEmpty(c, emptyText, p)
					return
				}
				for _, item := range listed {
					proj := item
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:           "ppick-" + proj.ID,
						icon:          iconFolder,
						iconSize:      13,
						iconSlotWidth: -1,
						title:         proj.Name,
						subtitle:      shortenHomePath(proj.Path),
						titleWeight:   400,
						tooltip:       proj.Path,
						selected:      proj.ID == curID,
						trailingSize:  13,
						onClick: func() {
							a.closeProjectPicker(c)
							a.selectWorkspaceProject(proj.ID)
						},
					})
				}
			})
		},
		footer: func() {
			// 底部操作区：新建项目 +（已选项目时）不在项目中工作
			ui.Column(c).FillWidth().Padding(popoverMenuInset).Gap(2).Children(func() {
				a.sessionMenuItem(c, "ppick-add", iconPlus, m.SidebarNewProject(), false, rowRadius, p, func() {
					a.closeProjectPicker(c)
					a.addProjectFromDialog()
				})
				if curProj != nil {
					a.sessionMenuItem(c, "ppick-none", iconClose, m.WorkspaceNoProject(), false, rowRadius, p, func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
					})
				}
			})
		},
	})
}

// buildBranchMenuPopover 画点击 Git 分支签弹出的分支切换菜单（对齐旧 Plume BranchMenu）。
func (a *app) buildBranchMenuPopover(c *ui.Context, p palette) {
	if !a.branchMenuOpen {
		return
	}
	cwd := a.currentSessionCWD()
	if cwd == "" || a.gitStatus == nil || !a.gitStatus.IsRepo {
		a.branchMenuOpen = false
		return
	}
	m := locales.In(c.Locale())
	currentBranch := a.gitStatus.Branch

	list, hasList := a.branchCache[cwd]
	needle := strings.ToLower(strings.TrimSpace(a.branchMenuQuery))
	match := func(name string) bool {
		return needle == "" || strings.Contains(strings.ToLower(name), needle)
	}
	var local, remote []string
	if hasList {
		for _, name := range list.Local {
			if match(name) {
				local = append(local, name)
			}
		}
		for _, name := range list.Remote {
			if match(name) {
				remote = append(remote, name)
			}
		}
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "branch-menu-popover",
		anchorHandle: a.branchChipHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.BranchMenuLabel(),
		scrollState:  &a.branchMenuScroll,
		handleEscape: true,
		onClose:      func() { a.closeBranchMenu(c) },
		onCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if a.branchMenuQuery != "" {
					a.branchMenuQuery = ""
					a.branchMenuScroll.Y = 0
				} else {
					a.closeBranchMenu(c)
				}
			}
		},
		header: func() {
			buildPopoverSearchBar(c, "branch-search", &a.branchMenuQuery, &a.branchSearchHandle, m.BranchMenuSearchPlaceholder(), p, func() {
				a.closeBranchMenu(c)
			})
		},
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if !hasList {
					// 首次读取分支时的 5 行骨架占位，避免菜单先矮后猛地撑开。
					for i := range 5 {
						barW := float32(140 - i*16)
						ui.Row(c.Key(fmt.Sprintf("branch-skel-%d", i))).FillWidth().Height(30).Padding(0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(13, 13).Radius(p.rXS).Background(p.cardHover)
							ui.Box(c).Size(barW, 11).Radius(p.rXS).Background(p.cardHover)
						})
					}
					return
				}
				rawQuery := strings.TrimSpace(a.branchMenuQuery)
				exactMatch := false
				if rawQuery != "" {
					for _, name := range list.Local {
						if name == rawQuery {
							exactMatch = true
							break
						}
					}
					if !exactMatch {
						for _, name := range list.Remote {
							if name == rawQuery {
								exactMatch = true
								break
							}
						}
					}
				}
				canCreate := rawQuery != "" && !exactMatch && gitutil.IsValidBranchName(rawQuery)

				if len(local) == 0 && len(remote) == 0 && !canCreate {
					emptyText := m.BranchMenuNoMatch()
					if len(list.Local) == 0 && len(list.Remote) == 0 {
						emptyText = m.BranchMenuNotGitRepo()
					}
					popoverMenuEmpty(c, emptyText, p)
					return
				}

				if canCreate {
					targetNew := rawQuery
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:           "branch-create-" + targetNew,
						icon:          iconPlus,
						iconSize:      13,
						iconSlotWidth: -1,
						title:         m.BranchMenuCreateAndSwitch(targetNew),
						titleSize:     13,
						tooltip:       targetNew,
						onClick: func() {
							a.closeBranchMenu(c)
							a.createAndSwitchGitBranch(cwd, targetNew)
						},
					})
					if len(local) > 0 || len(remote) > 0 {
						popoverMenuSeparator(c, p)
					}
				}

				renderBranchRow := func(prefix, name string, isCurrent bool) {
					target := name
					title := name
					if isCurrent && a.gitStatus != nil {
						var syncParts []string
						if a.gitStatus.Ahead > 0 {
							syncParts = append(syncParts, fmt.Sprintf("↑%d", a.gitStatus.Ahead))
						}
						if a.gitStatus.Behind > 0 {
							syncParts = append(syncParts, fmt.Sprintf("↓%d", a.gitStatus.Behind))
						}
						if len(syncParts) > 0 {
							title += "  " + strings.Join(syncParts, " ")
						}
					}
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:           prefix + name,
						icon:          iconGitBranch,
						iconSize:      13,
						iconSlotWidth: -1,
						title:         title,
						titleSize:     13,
						monospace:     true,
						tooltip:       name,
						selected:      isCurrent,
						trailingSize:  13,
						onClick: func() {
							a.closeBranchMenu(c)
							if !isCurrent {
								a.switchGitBranch(cwd, target)
							}
						},
					})
				}

				for _, name := range local {
					renderBranchRow("branch-local-", name, name == currentBranch)
				}
				if len(remote) > 0 {
					popoverMenuSectionLabel(c, "", m.BranchMenuRemoteSection(), 6, p)
					for _, name := range remote {
						renderBranchRow("branch-remote-", name, false)
					}
				}
			})
		},
	})
}

// buildProjectMenu 画侧栏项目行的操作菜单。
func (a *app) buildProjectMenu(c *ui.Context, p palette) {
	menu := a.projectMenu
	if menu == nil {
		return
	}
	proj, _ := a.findProject(menu.projectID)
	if proj == nil {
		a.projectMenu = nil
		return
	}
	m := locales.In(c.Locale())
	projCopy := *proj

	spec := popoverSpec{
		key:       "project-menu-" + projCopy.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     popoverWidthCompact,
		role:      ui.RoleMenu,
		label:     m.SidebarProjectActions(),
		onClose:   func() { a.projectMenu = nil },
	}
	if menu.fromPoint {
		spec.fromPoint = true
		spec.point = menu.point
		spec.placement = popoverBottom
	} else {
		spec.anchorHandle = a.projectMenuAnchorHandle
	}

	rowRadius := popoverRowRadius(p)
	spec.body = func(_ ui.Element) {
		a.sessionMenuItem(c, "pmenu-new", iconSquarePen, m.ProjectMenuNewSession(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.newChatInProject(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-files", iconFileCode, m.ProjectMenuOpenFiles(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.prefs.SelectedProjectID = projCopy.ID
			a.openFilesPanelFor(c, projCopy.Path, projCopy.ExtraFolders())
		})
		a.sessionMenuItem(c, "pmenu-git", iconGitBranch, m.ProjectMenuOpenGit(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.openGitPanelFor(c, projCopy.Path)
		})
		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "pmenu-add-folder", iconFolderPlus, m.ProjectMenuAddFolder(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.addFolderToProjectFromDialog(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-folders", iconPencil, m.ProjectMenuEdit(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.projectFoldersModal = projCopy.ID
			a.projectEditName = projCopy.Name
		})
		a.sessionMenuItem(c, "pmenu-reveal", iconExternalLink, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
			a.projectMenu = nil
			mygo.Shell.ShowItemInFolder(projCopy.Path)
		})
		popoverMenuSeparator(c, p)
		unarchivedCount := 0
		for _, s := range a.sessions {
			if !s.Archived && s.ProjectID == projCopy.ID {
				unarchivedCount++
			}
		}
		archiveAllLabel := m.ProjectMenuArchiveAll()
		if unarchivedCount > 0 {
			archiveAllLabel = m.ProjectMenuArchiveCount(unarchivedCount)
		}
		a.sessionMenuItem(c, "pmenu-archive-all", iconArchive, archiveAllLabel, false, rowRadius, p, func() {
			a.projectMenu = nil
			a.archiveProjectSessions(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-remove", iconTrash2, m.ProjectMenuRemove(), true, rowRadius, p, func() {
			a.projectMenu = nil
			a.projectRemoveConfirm = &projectRemoveState{
				projectID: projCopy.ID,
				name:      projCopy.Name,
				path:      projCopy.Path,
			}
		})
	}
	a.buildPopover(c, p, spec)
}
