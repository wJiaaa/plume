// projects_popovers.go 渲染工作区项目选择器、Git 分支切换菜单与侧栏项目右键操作菜单。
package projects

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func filterProjects(projects []project.Project, needle string) []project.Project {
	if needle == "" {
		return projects
	}
	var listed []project.Project
	for _, entry := range projects {
		matched := strings.Contains(strings.ToLower(entry.Name), needle) || strings.Contains(strings.ToLower(entry.Path), needle)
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
	return listed
}

func filterBranchNames(names []string, needle string) []string {
	if needle == "" {
		return names
	}
	var out []string
	for _, name := range names {
		if strings.Contains(strings.ToLower(name), needle) {
			out = append(out, name)
		}
	}
	return out
}

// buildProjectPickerPopover 画输入框上方点击项目签弹出的项目选择列表（对齐旧 Plume ProjectPicker）。
func (a *view) buildProjectPickerPopover(p theme.Palette) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Workspace.ProjectPickerOpen
	}, func() {
		m := locales.In(ui.Current().Locale())
		querySig := ui.NewSignal(a.Workspace.ProjectPickerQuery)
		ui.Watch(querySig.Get, func(v, _ string) { a.Workspace.ProjectPickerQuery = v })
		scrollSt := kit.EnsureScroll(&a.Workspace.ProjectPickerScroll)

		rowRadius := kit.PopoverRowRadius(p)
		anchorHandle := state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Element { return cp.ProjectPickerHandle }, a.Workspace.ProjectPickerHandle)
		placement := kit.PopoverTop
		if anchorHandle != (ui.Element{}) {
			if b := anchorHandle.Bounds(); b.H > 0 && b.Y < 160 {
				placement = kit.PopoverBottom
			}
		}

		kit.Popover(p, kit.PopoverSpec{
			Key: "project-picker-popover", Anchor: anchorHandle, Column: state.AnchorPaneHandle(a.App),
			Placement: placement, Align: kit.PopoverAlignStart, Width: kit.PopoverWidthWide, MaxHeight: kit.PopoverMaxHeight,
			Role: ui.RoleMenu, Label: m.ProjectPickerLabel(), ScrollState: scrollSt, HandleEscape: true,
			OnClose: func() { a.closeProjectPicker() },
			OnCard: func(card ui.Element) {
				card.OverlayShortcut(0, ui.KeyEscape, func() {
					if querySig.Peek() != "" {
						querySig.Set("")
						scrollSt.ScrollTo(0, 0)
					} else {
						a.closeProjectPicker()
					}
				})
			},
			Header: func() {
				kit.BuildPopoverSearchBar("ppick-search", querySig, &a.Workspace.ProjectSearchHandle, m.ProjectPickerSearchPlaceholder(), p, a.closeProjectPicker)
			},
			Body: func(_ ui.Element) {
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainSidebar)
					curProj := a.ProjectForSession(state.AnchorSessionID(a.App))
					curID := ""
					if curProj != nil {
						curID = curProj.ID
					}
					needle := strings.ToLower(strings.TrimSpace(querySig.Get()))
					listed := filterProjects(a.Projects, needle)
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						if len(listed) == 0 {
							emptyText := m.ProjectPickerEmpty()
							if len(a.Projects) > 0 && needle != "" {
								emptyText = m.ProjectPickerNoMatch()
							}
							kit.PopoverMenuEmpty(emptyText, p)
							return
						}
						for _, item := range listed {
							proj := item
							kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
								Key: "ppick-" + proj.ID, Icon: icons.Folder, IconSize: 13, IconSlotWidth: -1,
								Title: proj.Name, Subtitle: kit.ShortenHomePath(proj.Path), TitleWeight: theme.WeightRegular,
								Tooltip: proj.Path, Selected: proj.ID == curID, TrailingSize: 13,
								OnClick: func() { a.selectWorkspaceProjectFromPicker(proj.ID) },
							})
						}
					})
				})
			},
			Footer: func() {
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainSidebar)
					curProj := a.ProjectForSession(state.AnchorSessionID(a.App))
					ui.Column().Style(s.Width(s.Fill), s.Padding(kit.PopoverMenuInset), s.Gap(2)).Children(func() {
						sessions.SessionMenuItem(a.App, "ppick-add", icons.Plus, m.SidebarNewProject(), false, rowRadius, p, func() {
							a.closeProjectPicker()
							a.addProjectFromDialog()
						})
						if curProj != nil {
							sessions.SessionMenuItem(a.App, "ppick-none", icons.Close, m.WorkspaceNoProject(), false, rowRadius, p, func() {
								a.selectWorkspaceProjectFromPicker("")
							})
						}
					})
				})
			},
		})
	})
}

// buildBranchMenuPopover 画点击 Git 分支签弹出的分支切换菜单（对齐旧 Plume BranchMenu）。
func (a *view) buildBranchMenuPopover(p theme.Palette) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainComposer)
		if !a.Workspace.BranchMenuOpen {
			return false
		}
		cwd := a.SessionCWD(state.AnchorSessionID(a.App))
		gitSt := a.gitStatusForCWD(cwd)
		return cwd != "" && gitSt != nil && gitSt.IsRepo
	}, func() {
		cwd := a.SessionCWD(state.AnchorSessionID(a.App))
		m := locales.In(ui.Current().Locale())
		querySig := ui.NewSignal(a.Workspace.BranchMenuQuery)
		ui.Watch(querySig.Get, func(v, _ string) { a.Workspace.BranchMenuQuery = v })
		scrollSt := kit.EnsureScroll(&a.Workspace.BranchMenuScroll)

		kit.Popover(p, kit.PopoverSpec{
			Key: "branch-menu-popover", Column: state.AnchorPaneHandle(a.App),
			Anchor:    state.AnchorButtonHandle(a.App, func(cp *state.ChatPane) ui.Element { return cp.BranchChipHandle }, a.Workspace.BranchChipHandle),
			Placement: kit.PopoverTop, Align: kit.PopoverAlignStart, Width: kit.PopoverWidthWide, MaxHeight: kit.PopoverMaxHeight,
			Role: ui.RoleMenu, Label: m.BranchMenuLabel(), ScrollState: scrollSt, HandleEscape: true,
			OnClose: a.closeBranchMenu,
			OnCard: func(card ui.Element) {
				card.OverlayShortcut(0, ui.KeyEscape, func() {
					if querySig.Peek() != "" {
						querySig.Set("")
						scrollSt.ScrollTo(0, 0)
					} else {
						a.closeBranchMenu()
					}
				})
			},
			Header: func() {
				kit.BuildPopoverSearchBar("branch-search", querySig, &a.Workspace.BranchSearchHandle, m.BranchMenuSearchPlaceholder(), p, a.closeBranchMenu)
			},
			Body: func(_ ui.Element) {
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainOverlays)
					_ = a.Signals.Watch(kit.DomainComposer)
					gitSt := a.gitStatusForCWD(cwd)
					currentBranch := ""
					if gitSt != nil {
						currentBranch = gitSt.Branch
					}
					list, hasList := a.branchesForCWD(cwd)
					rawQuery := strings.TrimSpace(querySig.Get())
					needle := strings.ToLower(rawQuery)
					local := filterBranchNames(list.Local, needle)
					remote := filterBranchNames(list.Remote, needle)

					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						if !hasList {
							for i := range 5 {
								barW := float32(140 - i*16)
								ui.Row().Key(fmt.Sprintf("branch-skel-%d", i)).Style(
									s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(8), s.Align(s.Center),
								).Children(func() {
									ui.Box().Style(s.Width(13), s.Height(13), s.Radius(p.RXS), s.Background(p.CardHover))
									ui.Box().Style(s.Width(barW), s.Height(11), s.Radius(p.RXS), s.Background(p.CardHover))
								})
							}
							return
						}
						exactMatch := rawQuery != "" && (slices.Contains(list.Local, rawQuery) || slices.Contains(list.Remote, rawQuery))
						canCreate := rawQuery != "" && !exactMatch && gitutil.IsValidBranchName(rawQuery)

						if len(local) == 0 && len(remote) == 0 && !canCreate {
							emptyText := m.BranchMenuNoMatch()
							if len(list.Local) == 0 && len(list.Remote) == 0 {
								emptyText = m.BranchMenuNotGitRepo()
							}
							kit.PopoverMenuEmpty(emptyText, p)
							return
						}
						if canCreate {
							targetNew := rawQuery
							kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
								Key: "branch-create-" + targetNew, Icon: icons.Plus, IconSize: 13, IconSlotWidth: -1,
								Title: m.BranchMenuCreateAndSwitch(targetNew), TitleSize: 13, Tooltip: targetNew,
								OnClick: func() {
									a.closeBranchMenu()
									a.createAndSwitchGitBranch(cwd, targetNew)
								},
							})
							if len(local) > 0 || len(remote) > 0 {
								kit.PopoverMenuSeparator(p)
							}
						}
						renderBranchRow := func(prefix, name string, isCurrent bool) {
							target, title := name, name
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
							kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
								Key: prefix + name, Icon: icons.GitBranch, IconSize: 13, IconSlotWidth: -1,
								Title: title, TitleSize: 13, Monospace: true, Tooltip: name, Selected: isCurrent, TrailingSize: 13,
								OnClick: func() {
									a.closeBranchMenu()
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
							kit.PopoverMenuSectionLabel("", m.BranchMenuRemoteSection(), 6, p)
							for _, name := range remote {
								renderBranchRow("branch-remote-", name, false)
							}
						}
					})
				})
			},
		})
	})
}

// buildProjectMenu 画侧栏项目行的操作菜单。
func (a *view) buildProjectMenu(p theme.Palette) {
	ui.DynamicOn(func() *state.ProjectMenuState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		return a.Workspace.ProjectMenu
	}, func(menu *state.ProjectMenuState) {
		if menu == nil {
			return
		}
		proj, _ := a.FindProject(menu.ProjectID)
		if proj == nil {
			a.Workspace.ProjectMenu = nil
			return
		}
		m := locales.In(ui.Current().Locale())
		projCopy := *proj
		closeMenu := func() {
			a.Workspace.ProjectMenu = nil
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		}
		spec := kit.PopoverSpec{
			Key: "project-menu-" + projCopy.ID, Placement: kit.PopoverRight, Align: kit.PopoverAlignStart,
			Width: kit.PopoverWidthCompact, Role: ui.RoleMenu, Label: m.SidebarProjectActions(), OnClose: closeMenu,
		}
		if menu.FromPoint {
			spec.FromPoint, spec.Point, spec.Placement = true, menu.Point, kit.PopoverBottom
		} else {
			spec.Anchor = a.Workspace.ProjectMenuAnchorHandle
		}
		rowRadius := kit.PopoverRowRadius(p)
		spec.Body = func(_ ui.Element) {
			sessions.SessionMenuItem(a.App, "pmenu-new", icons.SquarePen, m.ProjectMenuNewSession(), false, rowRadius, p, func() {
				closeMenu()
				a.newChatInProject(projCopy.ID)
			})
			sessions.SessionMenuItem(a.App, "pmenu-files", icons.FileCode, m.ProjectMenuOpenFiles(), false, rowRadius, p, func() {
				closeMenu()
				a.Prefs.SelectedProjectID = projCopy.ID
				if a.host.OpenFilesPanelFor != nil {
					a.host.OpenFilesPanelFor(projCopy.Path, projCopy.ExtraFolders())
				}
			})
			sessions.SessionMenuItem(a.App, "pmenu-git", icons.GitBranch, m.ProjectMenuOpenGit(), false, rowRadius, p, func() {
				closeMenu()
				if a.host.OpenGitPanelFor != nil {
					a.host.OpenGitPanelFor(projCopy.Path)
				}
			})
			kit.PopoverMenuSeparator(p)
			sessions.SessionMenuItem(a.App, "pmenu-add-folder", icons.FolderPlus, m.ProjectMenuAddFolder(), false, rowRadius, p, func() {
				closeMenu()
				a.addFolderToProjectFromDialog(projCopy.ID)
			})
			sessions.SessionMenuItem(a.App, "pmenu-folders", icons.Pencil, m.ProjectMenuEdit(), false, rowRadius, p, func() {
				a.Workspace.ProjectMenu = nil
				a.Workspace.ProjectFoldersModal = projCopy.ID
				a.Workspace.ProjectEditName = projCopy.Name
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
			})
			sessions.SessionMenuItem(a.App, "pmenu-reveal", icons.ExternalLink, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
				closeMenu()
				mygo.Shell.ShowItemInFolder(projCopy.Path)
			})
			kit.PopoverMenuSeparator(p)
			unarchivedCount := 0
			for _, sum := range a.Sessions {
				if !sum.Archived && sum.ProjectID == projCopy.ID {
					unarchivedCount++
				}
			}
			archiveAllLabel := m.ProjectMenuArchiveAll()
			if unarchivedCount > 0 {
				archiveAllLabel = m.ProjectMenuArchiveCount(unarchivedCount)
			}
			sessions.SessionMenuItem(a.App, "pmenu-archive-all", icons.Archive, archiveAllLabel, false, rowRadius, p, func() {
				closeMenu()
				a.archiveProjectSessions(projCopy.ID)
			})
			sessions.SessionMenuItem(a.App, "pmenu-remove", icons.Trash2, m.ProjectMenuRemove(), true, rowRadius, p, func() {
				a.Workspace.ProjectMenu = nil
				a.Workspace.ProjectRemoveConfirm = &state.ProjectRemoveState{ProjectID: projCopy.ID, Name: projCopy.Name, Path: projCopy.Path}
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
			})
		}
		kit.Popover(p, spec)
	})
}
