// projects_bar.go 渲染输入框下方的工作区项目、Git 分支与未提交改动状态栏及菜单控制（支持多窗格按 CWD 隔离状态）。
package projects

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) selectWorkspaceProjectFromPicker(c *ui.Context, projectID string) {
	fromPopout := state.AnchorPane(a.App).IsPopout()
	a.closeProjectPicker(c)
	a.selectWorkspaceProject(projectID)
	if fromPopout {
		if a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
		if a.Host.FocusMainWindow != nil {
			a.Host.FocusMainWindow()
		}
	}
}

func (a *view) openProjectPickerFor(c *ui.Context, cp *state.ChatPane) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectPickerOpen = true
	a.Workspace.ProjectPickerQuery = ""
	a.Workspace.ProjectPickerScroll = ui.ScrollState{}
	a.SetAnchorPane(cp)
	a.Workspace.ProjectSearchHandle.Focus(c)
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) closeProjectPicker(c *ui.Context) {
	if !a.Workspace.ProjectPickerOpen {
		return
	}
	a.Workspace.ProjectPickerOpen = false
	a.Workspace.ProjectPickerQuery = ""
	a.ClearAnchorPane()
	if c != nil {
		a.Workspace.ProjectSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *view) openBranchMenuFor(c *ui.Context, cp *state.ChatPane, cwd string) {
	a.CloseTransientPopovers()
	a.Workspace.BranchMenuOpen = true
	a.Workspace.BranchMenuQuery = ""
	a.Workspace.BranchMenuScroll = ui.ScrollState{}
	a.SetAnchorPane(cp)
	a.Workspace.BranchSearchHandle.Focus(c)
	a.loadBranchesFor(cwd)
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) closeBranchMenu(c *ui.Context) {
	if !a.Workspace.BranchMenuOpen {
		return
	}
	a.Workspace.BranchMenuOpen = false
	a.Workspace.BranchMenuQuery = ""
	a.ClearAnchorPane()
	if c != nil {
		a.Workspace.BranchSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *view) loadBranchesFor(cwd string) {
	if cwd == "" {
		return
	}
	a.Workspace.BranchLoadingCWD = cwd
	a.Workspace.BranchLoadGen++
	gen := a.Workspace.BranchLoadGen
	update := a.RT.Dispatch
	go func() {
		list, err := gitutil.ListBranches(context.Background(), cwd)
		update(func() {
			if a.Workspace.BranchLoadGen != gen {
				return
			}
			a.Workspace.BranchLoadingCWD = ""
			if err != nil {
				return
			}
			if a.Workspace.BranchCache == nil {
				a.Workspace.BranchCache = map[string]gitutil.BranchList{}
			}
			a.Workspace.BranchCache[cwd] = list
			if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
				e.Branches = list
				e.HasBranch = true
			}
			if len(a.Panels.SessionWindows) > 0 && a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

func (a *view) switchGitBranch(cwd, target string) {
	a.runBranchSwitch(cwd, target, false)
}

func (a *view) createAndSwitchGitBranch(cwd, target string) {
	a.runBranchSwitch(cwd, target, true)
}

func (a *view) runBranchSwitch(cwd, target string, create bool) {
	if cwd == "" || target == "" || a.Workspace.BranchSwitching {
		return
	}
	a.Workspace.BranchSwitching = true
	update := a.RT.Dispatch
	go func() {
		var err error
		if create {
			err = gitutil.CreateAndSwitchBranch(context.Background(), cwd, target)
		} else {
			err = gitutil.SwitchBranch(context.Background(), cwd, target)
		}
		update(func() {
			a.Workspace.BranchSwitching = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitSwitchBranchFailedToast(err.Error()), Type: "error"})
				return
			}
			a.refreshGitStatusFor(cwd, true)
			a.loadBranchesFor(cwd)
			if a.host.SyncOpenPanelsWorkspace != nil {
				a.host.SyncOpenPanelsWorkspace(true)
			}
			if len(a.Panels.SessionWindows) > 0 && a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

// buildComposerWorkspaceBarFor 画在指定窗格输入框外层托盘顶部的工作区状态条：
// 按目标会话 CWD 读取 WorkspaceCache[cwd]，避免双分屏不同项目互相覆写 Git 分支与项目配置状态。
func (a *view) buildComposerWorkspaceBarFor(c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	if cp == nil {
		cp = a.ActivePane()
	}
	m := locales.In(c.Locale())
	isLegacy := a.IsLegacyPrimaryPane(cp)
	sid := a.CurrentID
	if cp != nil {
		sid = cp.SessionID
	}
	curProj := a.ProjectForSession(sid)
	cwd := a.SessionCWD(sid)
	a.ensureWorkspaceGitStatusFor(cwd)
	a.ensureWorkspaceConfigFor(cwd)
	gitSt := a.gitStatusForCWD(cwd)

	uiSize := max(float32(12), a.Prefs.FontSizeValue()-1)
	pickerOpenHere := a.Workspace.ProjectPickerOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
	branchOpenHere := a.Workspace.BranchMenuOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)

	ui.Row(paneKey(cp, c, "composer-workspace-bar")).FillWidth().AlignItems(ui.Center).Padding(4, 8, 3, 8).Gap(2).Children(func() {
		// 1. 项目切换签
		projLabel := m.SidebarSectionChats()
		projIcon := icons.MessageSquare
		projTip := projLabel
		if curProj != nil {
			projLabel = curProj.Name
			projIcon = icons.Folder
			projTip = curProj.Name
		}

		projWrap := ui.Box(paneKey(cp, c, "workspace-project-wrap")).MinWidth(0).Shrink(1)
		wrapHovered := projWrap.Hovered()
		showClear := curProj != nil && wrapHovered

		projWrap.Children(func() {
			pBtn := ui.ButtonBase(paneKey(cp, c, "workspace-project-chip")).Height(24).Padding(0, 8, 0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceProjectLabel(projLabel)).
				Tooltip(projTip)
			if cp != nil {
				pBtn.Bind(&cp.ProjectPickerHandle)
			}
			if isLegacy || cp == nil {
				pBtn.Bind(&a.Workspace.ProjectPickerHandle)
			}
			p.Hover(pBtn)
			bg := ui.Transparent
			fg, icFg := p.InkMuted, p.Icon
			if pickerOpenHere || wrapHovered {
				bg = p.CardHover
				fg, icFg = p.Ink, p.Ink
			}
			pBtn.Background(bg)
			reduced := a.ReduceMotion(c)
			projHover := pickerOpenHere || wrapHovered
			pBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).MinWidth(0).Children(func() {
					kit.AnimatedIcon(c, paneScopedKey(cp, "ws-proj-ico"), projIcon, 14, icFg, projHover, reduced)
					ui.Text(c, projLabel).FontSize(uiSize).FontWeight(theme.WeightRegular).TextColor(fg).MaxWidth(200).SingleLine().MinWidth(0)
					if !showClear {
						kit.AnimatedIcon(c, paneScopedKey(cp, "ws-proj-chev"), icons.ChevronDown, 12, p.IconMuted, projHover, reduced)
					} else {
						ui.Box(c).Size(12, 12).Shrink(0)
					}
				})
			})
			pBtn.OnClick(func() {
				if pickerOpenHere {
					a.closeProjectPicker(c)
				} else {
					a.openProjectPickerFor(c, cp)
				}
			})

			if showClear {
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:      paneScopedKey(cp, "workspace-project-clear"),
					Icon:     icons.Close,
					Label:    m.WorkspaceNoProject(),
					Size:     20,
					IconSize: 12,
					Radius:   p.RBtn,
					OnClick: func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
						if cp != nil && cp.IsPopout() {
							if a.RT.HasDispatch() {
								a.RT.Dispatch(func() {})
							}
							if a.Host.FocusMainWindow != nil {
								a.Host.FocusMainWindow()
							}
						}
					},
				}).Absolute().Right(3).Top(2)
			}
		})

		// 2. Git 分支切换签（读取目标目录的 WorkspaceCache[cwd]；工作树会话由右侧工作树签接管，不画分支签）
		if cwd != "" && gitSt != nil && gitSt.IsRepo && !a.shouldHideBranchChipForWorktree(sid, gitSt) {
			branch := gitSt.Branch
			if branch == "" {
				branch = "HEAD"
			}
			gitTip := branch
			if a.Workspace.BranchSwitching {
				gitTip = m.WorkspaceSwitchingBranch()
			} else if gitSt.Upstream != "" {
				if gitSt.Ahead > 0 || gitSt.Behind > 0 {
					gitTip = m.WorkspaceBranchAheadBehind(branch, gitSt.Upstream, gitSt.Ahead, gitSt.Behind)
				} else {
					gitTip = m.WorkspaceBranchUpToDate(branch, gitSt.Upstream)
				}
			}

			gBtn := ui.ButtonBase(paneKey(cp, c, "workspace-git-chip")).Height(24).Padding(0, 8, 0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceGitBranchLabel(branch)).
				Tooltip(gitTip)
			if cp != nil {
				gBtn.Bind(&cp.BranchChipHandle)
			}
			if isLegacy || cp == nil {
				gBtn.Bind(&a.Workspace.BranchChipHandle)
			}
			p.Hover(gBtn)
			gFg, gIcFg := p.InkMuted, p.Icon
			gHover := branchOpenHere || gBtn.Hovered()
			if gHover {
				gBtn.Background(p.CardHover)
				gFg, gIcFg = p.Ink, p.Ink
			}
			if a.Workspace.BranchSwitching {
				gBtn.Opacity(0.6)
			}
			reduced := a.ReduceMotion(c)
			gBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).MinWidth(0).Children(func() {
					kit.AnimatedIcon(c, paneScopedKey(cp, "ws-git-ico"), icons.GitBranch, 14, gIcFg, gHover, reduced)
					ui.Text(c, branch).FontSize(uiSize).FontWeight(theme.WeightRegular).TextColor(gFg).MaxWidth(180).SingleLine().MinWidth(0)
					if gitSt.Ahead > 0 || gitSt.Behind > 0 {
						markSize := max(float32(11), uiSize-1.5)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
							if gitSt.Ahead > 0 {
								ui.Text(c, fmt.Sprintf("↑%d", gitSt.Ahead)).FontSize(markSize).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
							}
							if gitSt.Behind > 0 {
								ui.Text(c, fmt.Sprintf("↓%d", gitSt.Behind)).FontSize(markSize).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
							}
						})
					}
					kit.AnimatedIcon(c, paneScopedKey(cp, "ws-git-chev"), icons.ChevronDown, 12, p.IconMuted, gHover, reduced)
				})
			})
			targetCWD := cwd
			gBtn.OnClick(func() {
				if branchOpenHere {
					a.closeBranchMenu(c)
				} else {
					a.openBranchMenuFor(c, cp, targetCWD)
				}
			})
		} else if cwd != "" && gitSt != nil && gitSt.ErrReason != "" {
			warnTip := m.WorkspaceGitUnreadable(gitSt.ErrReason)
			ui.Row(paneKey(cp, c, "workspace-git-unreadable")).Height(24).Padding(0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Gap(4).Tooltip(warnTip).Label(warnTip).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(14, 14).TextColor(p.Warning).Shrink(0)
				ui.Text(c, "Git").FontSize(max(float32(11.5), uiSize-1)).TextColor(p.Warning).SingleLine()
			})
		}

		// 2.5. Worktree 新对话开关 / 工作树签菜单与建树失败提醒
		a.buildWorkspaceWorktreeControl(c, cp, sid, curProj, gitSt, p, m)

		ui.Box(c).Grow(1).MinWidth(8)

		// 3. 右侧未提交改动行数与打开 Git 面板图标按钮
		if cwd != "" && gitSt != nil && gitSt.IsRepo && len(gitSt.Changes) > 0 {
			fileCount := len(gitSt.Changes)
			addedText := "+" + FormatGroupedInt(gitSt.Added)
			removedText := "−" + FormatGroupedInt(gitSt.Removed)
			statSize := max(float32(12), uiSize-1)
			targetCWD := cwd
			openGit := func() {
				if targetCWD != "" && a.host.OpenGitPanelFor != nil {
					a.host.OpenGitPanelFor(c, targetCWD)
				} else if a.host.OpenGitPanel != nil {
					a.host.OpenGitPanel(c)
				}
				if cp != nil && cp.IsPopout() {
					if a.RT.HasDispatch() {
						a.RT.Dispatch(func() {})
					}
					if a.Host.FocusMainWindow != nil {
						a.Host.FocusMainWindow()
					}
				}
			}

			cBtn := ui.ButtonBase(paneKey(cp, c, "workspace-git-changes")).Height(24).Padding(0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).
				Label(m.WorkspaceUncommittedLabel(addedText, removedText)).
				Tooltip(m.WorkspaceUncommittedTooltip(fileCount))
			p.Hover(cBtn)
			if cBtn.Hovered() {
				cBtn.Background(p.CardHover)
			}
			cBtn.Children(func() {
				kit.DiffStat(c, p, gitSt.Added, gitSt.Removed, statSize, 6, true, true)
			})
			cBtn.OnClick(openGit)

			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        paneScopedKey(cp, "workspace-git-open"),
				Icon:       icons.GitCommitVertical,
				Label:      m.WorkspaceOpenGitPanel(),
				Tooltip:    m.WorkspaceOpenGitPanelTooltip(kit.ShiftShortcutLabel("R")),
				Size:       24,
				IconSize:   14,
				Radius:     p.RBtn,
				ShrinkZero: true,
				OnClick:    openGit,
			})
		}
	})
}

func (a *view) openProjectMenuAtAnchor(projectID string) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectMenu = &state.ProjectMenuState{
		ProjectID: projectID,
	}
}

func (a *view) openProjectMenuAtPoint(projectID string, pt ui.Point) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectMenu = &state.ProjectMenuState{
		ProjectID: projectID,
		FromPoint: true,
		Point:     pt,
	}
}
