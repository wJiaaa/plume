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
		if a.Update != nil {
			a.Update(func() {})
		}
		if a.FocusMainWindow != nil {
			a.FocusMainWindow()
		}
	}
}

func (a *view) openProjectPickerFor(c *ui.Context, cp *state.ChatPane) {
	a.CloseTransientPopovers()
	a.ProjectPickerOpen = true
	a.ProjectPickerQuery = ""
	a.ProjectPickerScroll = ui.ScrollState{}
	a.SetAnchorPane(cp)
	a.ProjectSearchHandle.Focus(c)
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) closeProjectPicker(c *ui.Context) {
	if !a.ProjectPickerOpen {
		return
	}
	a.ProjectPickerOpen = false
	a.ProjectPickerQuery = ""
	a.ClearAnchorPane()
	if c != nil {
		a.ProjectSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *view) openBranchMenuFor(c *ui.Context, cp *state.ChatPane, cwd string) {
	a.CloseTransientPopovers()
	a.BranchMenuOpen = true
	a.BranchMenuQuery = ""
	a.BranchMenuScroll = ui.ScrollState{}
	a.SetAnchorPane(cp)
	a.BranchSearchHandle.Focus(c)
	a.loadBranchesFor(cwd)
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) closeBranchMenu(c *ui.Context) {
	if !a.BranchMenuOpen {
		return
	}
	a.BranchMenuOpen = false
	a.BranchMenuQuery = ""
	a.ClearAnchorPane()
	if c != nil {
		a.BranchSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *view) loadBranchesFor(cwd string) {
	if cwd == "" {
		return
	}
	a.BranchLoadingCWD = cwd
	a.BranchLoadGen++
	gen := a.BranchLoadGen
	update := a.Update
	go func() {
		list, err := gitutil.ListBranches(context.Background(), cwd)
		update(func() {
			if a.BranchLoadGen != gen {
				return
			}
			a.BranchLoadingCWD = ""
			if err != nil {
				return
			}
			if a.BranchCache == nil {
				a.BranchCache = map[string]gitutil.BranchList{}
			}
			a.BranchCache[cwd] = list
			if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
				e.Branches = list
				e.HasBranch = true
			}
			if len(a.SessionWindows) > 0 && a.Bus.NotifyPopoutWindows != nil {
				a.Bus.NotifyPopoutWindows()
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
	if cwd == "" || target == "" || a.BranchSwitching {
		return
	}
	a.BranchSwitching = true
	update := a.Update
	go func() {
		var err error
		if create {
			err = gitutil.CreateAndSwitchBranch(context.Background(), cwd, target)
		} else {
			err = gitutil.SwitchBranch(context.Background(), cwd, target)
		}
		update(func() {
			a.BranchSwitching = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitSwitchBranchFailedToast(err.Error()), Type: "error"})
				return
			}
			a.refreshGitStatusFor(cwd, true)
			a.loadBranchesFor(cwd)
			if a.Bus.SyncOpenPanelsWorkspace != nil {
				a.Bus.SyncOpenPanelsWorkspace(true)
			}
			if len(a.SessionWindows) > 0 && a.Bus.NotifyPopoutWindows != nil {
				a.Bus.NotifyPopoutWindows()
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

	uiSize := a.Prefs.FontSizeValue()
	pickerOpenHere := a.ProjectPickerOpen && (a.AnchorPaneID == "" || cp == nil || a.AnchorPaneID == cp.ID)
	branchOpenHere := a.BranchMenuOpen && (a.AnchorPaneID == "" || cp == nil || a.AnchorPaneID == cp.ID)

	ui.Row(paneKey(cp, c, "composer-workspace-bar")).FillWidth().AlignItems(ui.Center).Padding(6).Gap(2).Children(func() {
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
			pBtn := ui.ButtonBase(paneKey(cp, c, "workspace-project-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceProjectLabel(projLabel)).
				Tooltip(projTip)
			if cp != nil {
				pBtn.Bind(&cp.ProjectPickerHandle)
			}
			if isLegacy || cp == nil {
				pBtn.Bind(&a.ProjectPickerHandle)
			}
			p.Hover(pBtn)
			bg := ui.Transparent
			if pickerOpenHere || wrapHovered {
				bg = p.CardHover
			}
			pBtn.Background(bg)
			pBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, projIcon).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, projLabel).FontSize(uiSize).FontWeight(400).TextColor(p.Ink).MaxWidth(200).SingleLine().MinWidth(0)
					chev := ui.Icon(c, icons.ChevronDown).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
					if showClear {
						chev.Opacity(0)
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
					Size:     22,
					IconSize: 14,
					Radius:   p.RBtn,
					OnClick: func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
						if cp != nil && cp.IsPopout() {
							if a.Update != nil {
								a.Update(func() {})
							}
							if a.FocusMainWindow != nil {
								a.FocusMainWindow()
							}
						}
					},
				}).Absolute().Right(4).Top(3)
			}
		})

		// 2. Git 分支切换签（读取目标目录的 WorkspaceCache[cwd]）
		if cwd != "" && gitSt != nil && gitSt.IsRepo {
			branch := gitSt.Branch
			if branch == "" {
				branch = "HEAD"
			}
			gitTip := branch
			if a.BranchSwitching {
				gitTip = m.WorkspaceSwitchingBranch()
			} else if gitSt.Upstream != "" {
				if gitSt.Ahead > 0 || gitSt.Behind > 0 {
					gitTip = m.WorkspaceBranchAheadBehind(branch, gitSt.Upstream, gitSt.Ahead, gitSt.Behind)
				} else {
					gitTip = m.WorkspaceBranchUpToDate(branch, gitSt.Upstream)
				}
			}

			gBtn := ui.ButtonBase(paneKey(cp, c, "workspace-git-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceGitBranchLabel(branch)).
				Tooltip(gitTip)
			if cp != nil {
				gBtn.Bind(&cp.BranchChipHandle)
			}
			if isLegacy || cp == nil {
				gBtn.Bind(&a.BranchChipHandle)
			}
			p.Hover(gBtn)
			if branchOpenHere || gBtn.Hovered() {
				gBtn.Background(p.CardHover)
			}
			if a.BranchSwitching {
				gBtn.Opacity(0.6)
			}
			gBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, icons.GitBranch).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, branch).FontSize(uiSize).FontWeight(400).TextColor(p.Ink).MaxWidth(180).SingleLine().MinWidth(0)
					if gitSt.Ahead > 0 || gitSt.Behind > 0 {
						markSize := max(float32(11), uiSize-2)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
							if gitSt.Ahead > 0 {
								ui.Text(c, fmt.Sprintf("↑%d", gitSt.Ahead)).FontSize(markSize).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
							}
							if gitSt.Behind > 0 {
								ui.Text(c, fmt.Sprintf("↓%d", gitSt.Behind)).FontSize(markSize).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
							}
						})
					}
					ui.Icon(c, icons.ChevronDown).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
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
			ui.Row(paneKey(cp, c, "workspace-git-unreadable")).Height(28).Padding(0, 8).Radius(p.RBtn).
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
				if targetCWD != "" && a.Bus.OpenGitPanelFor != nil {
					a.Bus.OpenGitPanelFor(c, targetCWD)
				} else if a.Bus.OpenGitPanel != nil {
					a.Bus.OpenGitPanel(c)
				}
				if cp != nil && cp.IsPopout() {
					if a.Update != nil {
						a.Update(func() {})
					}
					if a.FocusMainWindow != nil {
						a.FocusMainWindow()
					}
				}
			}

			cBtn := ui.ButtonBase(paneKey(cp, c, "workspace-git-changes")).Height(28).Padding(0, 8).Radius(p.RBtn).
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
				Size:       26,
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
	a.ProjectMenu = &state.ProjectMenuState{
		ProjectID: projectID,
	}
}

func (a *view) openProjectMenuAtPoint(projectID string, pt ui.Point) {
	a.CloseTransientPopovers()
	a.ProjectMenu = &state.ProjectMenuState{
		ProjectID: projectID,
		FromPoint: true,
		Point:     pt,
	}
}
