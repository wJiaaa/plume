// projects_popovers.go 渲染工作区项目选择器、Git 分支切换菜单与侧栏项目右键操作菜单。
package projects

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/state"
)

// buildProjectPickerPopover 画输入框上方点击项目签弹出的项目选择列表（对齐旧 Plume ProjectPicker）。
func (a *view) buildProjectPickerPopover(c *ui.Context, p theme.Palette) {
	if !a.Workspace.ProjectPickerOpen {
		return
	}
	m := locales.In(c.Locale())

	curProj := a.ProjectForSession(state.AnchorSessionID(a.App))
	curID := ""
	if curProj != nil {
		curID = curProj.ID
	}

	needle := strings.ToLower(strings.TrimSpace(a.Workspace.ProjectPickerQuery))
	var listed []project.Project
	for _, entry := range a.Projects {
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

	rowRadius := kit.PopoverRowRadius(p)
	anchorHandle := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Handle { return cp.ProjectPickerHandle }, a.Workspace.ProjectPickerHandle)
	placement := kit.PopoverTop
	if b := anchorHandle.Bounds(c); b.H > 0 && b.Y < 160 {
		placement = kit.PopoverBottom
	}
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "project-picker-popover",
		AnchorHandle: anchorHandle,
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    placement,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthWide,
		MaxHeight:    kit.PopoverMaxHeight,
		Role:         ui.RoleMenu,
		Label:        m.ProjectPickerLabel(),
		ScrollState:  &a.Workspace.ProjectPickerScroll,
		HandleEscape: true,
		OnClose:      func() { a.closeProjectPicker(c) },
		OnCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if a.Workspace.ProjectPickerQuery != "" {
					a.Workspace.ProjectPickerQuery = ""
					a.Workspace.ProjectPickerScroll.Y = 0
				} else {
					a.closeProjectPicker(c)
				}
			}
		},
		Header: func() {
			kit.BuildPopoverSearchBar(c, "ppick-search", &a.Workspace.ProjectPickerQuery, &a.Workspace.ProjectSearchHandle, m.ProjectPickerSearchPlaceholder(), p, func() {
				a.closeProjectPicker(c)
			})
		},
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if len(listed) == 0 {
					emptyText := m.ProjectPickerEmpty()
					if len(a.Projects) > 0 && needle != "" {
						emptyText = m.ProjectPickerNoMatch()
					}
					kit.PopoverMenuEmpty(c, emptyText, p)
					return
				}
				for _, item := range listed {
					proj := item
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:           "ppick-" + proj.ID,
						Icon:          icons.Folder,
						IconSize:      13,
						IconSlotWidth: -1,
						Title:         proj.Name,
						Subtitle:      kit.ShortenHomePath(proj.Path),
						TitleWeight:   400,
						Tooltip:       proj.Path,
						Selected:      proj.ID == curID,
						TrailingSize:  13,
						OnClick:       func() { a.selectWorkspaceProjectFromPicker(c, proj.ID) },
					})
				}
			})
		},
		Footer: func() {
			// 底部操作区：新建项目 +（已选项目时）不在项目中工作
			ui.Column(c).FillWidth().Padding(kit.PopoverMenuInset).Gap(2).Children(func() {
				sessions.SessionMenuItem(a.App, c, "ppick-add", icons.Plus, m.SidebarNewProject(), false, rowRadius, p, func() {
					a.closeProjectPicker(c)
					a.addProjectFromDialog()
				})
				if curProj != nil {
					sessions.SessionMenuItem(a.App, c, "ppick-none", icons.Close, m.WorkspaceNoProject(), false, rowRadius, p, func() {
						a.selectWorkspaceProjectFromPicker(c, "")
					})
				}
			})
		},
	})
}

// buildBranchMenuPopover 画点击 Git 分支签弹出的分支切换菜单（对齐旧 Plume BranchMenu）。
func (a *view) buildBranchMenuPopover(c *ui.Context, p theme.Palette) {
	if !a.Workspace.BranchMenuOpen {
		return
	}
	cwd := a.SessionCWD(state.AnchorSessionID(a.App))
	gitSt := a.gitStatusForCWD(cwd)
	if cwd == "" || gitSt == nil || !gitSt.IsRepo {
		a.Workspace.BranchMenuOpen = false
		a.ClearAnchorPane()
		return
	}
	m := locales.In(c.Locale())
	currentBranch := gitSt.Branch

	list, hasList := a.branchesForCWD(cwd)
	needle := strings.ToLower(strings.TrimSpace(a.Workspace.BranchMenuQuery))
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

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "branch-menu-popover",
		AnchorHandle: state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Handle { return cp.BranchChipHandle }, a.Workspace.BranchChipHandle),
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthWide,
		MaxHeight:    kit.PopoverMaxHeight,
		Role:         ui.RoleMenu,
		Label:        m.BranchMenuLabel(),
		ScrollState:  &a.Workspace.BranchMenuScroll,
		HandleEscape: true,
		OnClose:      func() { a.closeBranchMenu(c) },
		OnCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if a.Workspace.BranchMenuQuery != "" {
					a.Workspace.BranchMenuQuery = ""
					a.Workspace.BranchMenuScroll.Y = 0
				} else {
					a.closeBranchMenu(c)
				}
			}
		},
		Header: func() {
			kit.BuildPopoverSearchBar(c, "branch-search", &a.Workspace.BranchMenuQuery, &a.Workspace.BranchSearchHandle, m.BranchMenuSearchPlaceholder(), p, func() {
				a.closeBranchMenu(c)
			})
		},
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if !hasList {
					// 首次读取分支时的 5 行骨架占位，避免菜单先矮后猛地撑开。
					for i := range 5 {
						barW := float32(140 - i*16)
						ui.Row(c.Key(fmt.Sprintf("branch-skel-%d", i))).FillWidth().Height(30).Padding(0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(13, 13).Radius(p.RXS).Background(p.CardHover)
							ui.Box(c).Size(barW, 11).Radius(p.RXS).Background(p.CardHover)
						})
					}
					return
				}
				rawQuery := strings.TrimSpace(a.Workspace.BranchMenuQuery)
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
					kit.PopoverMenuEmpty(c, emptyText, p)
					return
				}

				if canCreate {
					targetNew := rawQuery
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:           "branch-create-" + targetNew,
						Icon:          icons.Plus,
						IconSize:      13,
						IconSlotWidth: -1,
						Title:         m.BranchMenuCreateAndSwitch(targetNew),
						TitleSize:     13,
						Tooltip:       targetNew,
						OnClick: func() {
							a.closeBranchMenu(c)
							a.createAndSwitchGitBranch(cwd, targetNew)
						},
					})
					if len(local) > 0 || len(remote) > 0 {
						kit.PopoverMenuSeparator(c, p)
					}
				}

				renderBranchRow := func(prefix, name string, isCurrent bool) {
					target := name
					title := name
					if isCurrent && gitSt != nil {
						var syncParts []string
						if gitSt.Ahead > 0 {
							syncParts = append(syncParts, fmt.Sprintf("↑%d", gitSt.Ahead))
						}
						if gitSt.Behind > 0 {
							syncParts = append(syncParts, fmt.Sprintf("↓%d", gitSt.Behind))
						}
						if len(syncParts) > 0 {
							title += "  " + strings.Join(syncParts, " ")
						}
					}
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:           prefix + name,
						Icon:          icons.GitBranch,
						IconSize:      13,
						IconSlotWidth: -1,
						Title:         title,
						TitleSize:     13,
						Monospace:     true,
						Tooltip:       name,
						Selected:      isCurrent,
						TrailingSize:  13,
						OnClick: func() {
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
					kit.PopoverMenuSectionLabel(c, "", m.BranchMenuRemoteSection(), 6, p)
					for _, name := range remote {
						renderBranchRow("branch-remote-", name, false)
					}
				}
			})
		},
	})
}

// buildProjectMenu 画侧栏项目行的操作菜单。
func (a *view) buildProjectMenu(c *ui.Context, p theme.Palette) {
	menu := a.Workspace.ProjectMenu
	if menu == nil {
		return
	}
	proj, _ := a.FindProject(menu.ProjectID)
	if proj == nil {
		a.Workspace.ProjectMenu = nil
		return
	}
	m := locales.In(c.Locale())
	projCopy := *proj

	spec := kit.PopoverSpec{
		Key:       "project-menu-" + projCopy.ID,
		Placement: kit.PopoverRight,
		Align:     kit.PopoverAlignStart,
		Width:     kit.PopoverWidthCompact,
		Role:      ui.RoleMenu,
		Label:     m.SidebarProjectActions(),
		OnClose:   func() { a.Workspace.ProjectMenu = nil },
	}
	if menu.FromPoint {
		spec.FromPoint = true
		spec.Point = menu.Point
		spec.Placement = kit.PopoverBottom
	} else {
		spec.AnchorHandle = a.Workspace.ProjectMenuAnchorHandle
	}

	rowRadius := kit.PopoverRowRadius(p)
	spec.Body = func(_ ui.Element) {
		sessions.SessionMenuItem(a.App, c, "pmenu-new", icons.SquarePen, m.ProjectMenuNewSession(), false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.newChatInProject(projCopy.ID)
		})
		sessions.SessionMenuItem(a.App, c, "pmenu-files", icons.FileCode, m.ProjectMenuOpenFiles(), false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.Prefs.SelectedProjectID = projCopy.ID
			a.host.OpenFilesPanelFor(c, projCopy.Path, projCopy.ExtraFolders())
		})
		sessions.SessionMenuItem(a.App, c, "pmenu-git", icons.GitBranch, m.ProjectMenuOpenGit(), false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.host.OpenGitPanelFor(c, projCopy.Path)
		})
		kit.PopoverMenuSeparator(c, p)
		sessions.SessionMenuItem(a.App, c, "pmenu-add-folder", icons.FolderPlus, m.ProjectMenuAddFolder(), false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.addFolderToProjectFromDialog(projCopy.ID)
		})
		sessions.SessionMenuItem(a.App, c, "pmenu-folders", icons.Pencil, m.ProjectMenuEdit(), false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.Workspace.ProjectFoldersModal = projCopy.ID
			a.Workspace.ProjectEditName = projCopy.Name
		})
		sessions.SessionMenuItem(a.App, c, "pmenu-reveal", icons.ExternalLink, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			mygo.Shell.ShowItemInFolder(projCopy.Path)
		})
		kit.PopoverMenuSeparator(c, p)
		unarchivedCount := 0
		for _, s := range a.Sessions {
			if !s.Archived && s.ProjectID == projCopy.ID {
				unarchivedCount++
			}
		}
		archiveAllLabel := m.ProjectMenuArchiveAll()
		if unarchivedCount > 0 {
			archiveAllLabel = m.ProjectMenuArchiveCount(unarchivedCount)
		}
		sessions.SessionMenuItem(a.App, c, "pmenu-archive-all", icons.Archive, archiveAllLabel, false, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.archiveProjectSessions(projCopy.ID)
		})
		sessions.SessionMenuItem(a.App, c, "pmenu-remove", icons.Trash2, m.ProjectMenuRemove(), true, rowRadius, p, func() {
			a.Workspace.ProjectMenu = nil
			a.Workspace.ProjectRemoveConfirm = &state.ProjectRemoveState{
				ProjectID: projCopy.ID,
				Name:      projCopy.Name,
				Path:      projCopy.Path,
			}
		})
	}
	kit.Popover(c, p, spec)
}
