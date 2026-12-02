// projects_bar.go 渲染输入框下方的工作区项目、Git 分支与未提交改动状态栏及菜单控制。
package main

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
)

func (a *app) openProjectPicker(c *ui.Context) {
	a.closeTransientPopovers()
	a.projectPickerOpen = true
	a.projectPickerQuery = ""
	a.projectPickerScroll = ui.ScrollState{}
	a.projectSearchHandle.Focus(c)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) closeProjectPicker(c *ui.Context) {
	if !a.projectPickerOpen {
		return
	}
	a.projectPickerOpen = false
	a.projectPickerQuery = ""
	if c != nil {
		a.projectSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *app) openBranchMenu(c *ui.Context, cwd string) {
	a.closeTransientPopovers()
	a.branchMenuOpen = true
	a.branchMenuQuery = ""
	a.branchMenuScroll = ui.ScrollState{}
	a.branchSearchHandle.Focus(c)
	a.loadBranchesFor(cwd)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) closeBranchMenu(c *ui.Context) {
	if !a.branchMenuOpen {
		return
	}
	a.branchMenuOpen = false
	a.branchMenuQuery = ""
	if c != nil {
		a.branchSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *app) loadBranchesFor(cwd string) {
	if cwd == "" {
		return
	}
	a.branchLoadingCWD = cwd
	a.branchLoadGen++
	gen := a.branchLoadGen
	update := a.update
	go func() {
		list, err := gitutil.ListBranches(context.Background(), cwd)
		update(func() {
			if a.branchLoadGen != gen {
				return
			}
			a.branchLoadingCWD = ""
			if err != nil {
				return
			}
			if a.branchCache == nil {
				a.branchCache = map[string]gitutil.BranchList{}
			}
			a.branchCache[cwd] = list
			if e := a.workspaceCacheEntryFor(cwd); e != nil {
				e.branches = list
				e.hasBranch = true
			}
		})
	}()
}

func (a *app) switchGitBranch(cwd, target string) {
	a.runBranchSwitch(cwd, target, false)
}

func (a *app) createAndSwitchGitBranch(cwd, target string) {
	a.runBranchSwitch(cwd, target, true)
}

func (a *app) runBranchSwitch(cwd, target string, create bool) {
	if cwd == "" || target == "" || a.branchSwitching {
		return
	}
	a.branchSwitching = true
	update := a.update
	go func() {
		var err error
		if create {
			err = gitutil.CreateAndSwitchBranch(context.Background(), cwd, target)
		} else {
			err = gitutil.SwitchBranch(context.Background(), cwd, target)
		}
		update(func() {
			a.branchSwitching = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitSwitchBranchFailedToast(err.Error()), Type: "error"})
				return
			}
			a.refreshGitStatusFor(cwd, true)
			a.loadBranchesFor(cwd)
			a.syncOpenPanelsWorkspace(true)
		})
	}()
}

// buildComposerWorkspaceBar 画在输入框灰色外层托盘顶部的工作区状态条（对齐旧 Plume ProjectPicker + BranchChip + ChangeBar）：
// 左侧为项目切换签（悬停可一键清除项目）与 Git 分支切换签，右侧有未提交改动时显示 +N −M 行数统计与打开 Git 面板按钮。
func (a *app) buildComposerWorkspaceBar(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	curProj := a.currentProject()
	cwd := a.currentSessionCWD()
	// 自动保持 Git 分支与项目配置同步。
	if cwd != "" && a.gitStatusPath != cwd && !a.gitStatusBusy {
		a.refreshGitStatusFor(cwd, false)
	}
	if cwd != "" && a.projectCfgCWD != cwd {
		a.refreshProjectConfigFor(cwd)
	}

	uiSize := a.prefs.fontSizeValue()

	ui.Row(c.Key("composer-workspace-bar")).FillWidth().AlignItems(ui.Center).Padding(6).Gap(2).Children(func() {
		// 1. 项目切换签（未选项目显示「聊天」与对话气泡图标；已选项目显示闭合文件夹与项目名，悬停时右侧下拉箭头切换为 × 清除按钮）
		projLabel := m.SidebarSectionChats()
		projIcon := iconMessageSquare
		projTip := projLabel
		if curProj != nil {
			projLabel = curProj.Name
			projIcon = iconFolder
			projTip = curProj.Name
		}

		projWrap := ui.Box(c.Key("workspace-project-wrap")).MinWidth(0).Shrink(1)
		wrapHovered := projWrap.Hovered()
		showClear := curProj != nil && wrapHovered

		projWrap.Children(func() {
			pBtn := ui.ButtonBase(c.Key("workspace-project-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceProjectLabel(projLabel)).
				Tooltip(projTip).Bind(&a.projectPickerHandle)
			p.hover(pBtn)
			bg := ui.Transparent
			if a.projectPickerOpen || wrapHovered {
				bg = p.cardHover
			}
			pBtn.Background(bg)
			pBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, projIcon).Size(16, 16).TextColor(p.inkMuted).Shrink(0)
					ui.Text(c, projLabel).FontSize(uiSize).FontWeight(400).TextColor(p.ink).MaxWidth(200).SingleLine().MinWidth(0)
					chev := ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
					if showClear {
						chev.Opacity(0)
					}
				})
			})
			pBtn.OnClick(func() {
				if a.projectPickerOpen {
					a.closeProjectPicker(c)
				} else {
					a.openProjectPicker(c)
				}
			})

			if showClear {
				iconButton(c, p, iconButtonSpec{
					key:      "workspace-project-clear",
					icon:     iconClose,
					label:    m.WorkspaceNoProject(),
					size:     22,
					iconSize: 14,
					radius:   p.rBtn,
					onClick: func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
					},
				}).Absolute().Right(4).Top(3)
			}
		})

		// 2. Git 分支切换签（当前目录在 Git 仓库内时显示，点击弹出分支切换菜单）
		if cwd != "" && a.gitStatus != nil && a.gitStatus.IsRepo {
			branch := a.gitStatus.Branch
			if branch == "" {
				branch = "HEAD"
			}
			gitTip := branch
			if a.branchSwitching {
				gitTip = m.WorkspaceSwitchingBranch()
			} else if a.gitStatus.Upstream != "" {
				if a.gitStatus.Ahead > 0 || a.gitStatus.Behind > 0 {
					gitTip = m.WorkspaceBranchAheadBehind(
						branch, a.gitStatus.Upstream, a.gitStatus.Ahead, a.gitStatus.Behind)
				} else {
					gitTip = m.WorkspaceBranchUpToDate(branch, a.gitStatus.Upstream)
				}
			}

			gBtn := ui.ButtonBase(c.Key("workspace-git-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceGitBranchLabel(branch)).
				Tooltip(gitTip).Bind(&a.branchChipHandle)
			p.hover(gBtn)
			if a.branchMenuOpen || gBtn.Hovered() {
				gBtn.Background(p.cardHover)
			}
			if a.branchSwitching {
				gBtn.Opacity(0.6)
			}
			gBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, iconGitBranch).Size(16, 16).TextColor(p.inkMuted).Shrink(0)
					ui.Text(c, branch).FontSize(uiSize).FontWeight(400).TextColor(p.ink).MaxWidth(180).SingleLine().MinWidth(0)
					if a.gitStatus.Ahead > 0 || a.gitStatus.Behind > 0 {
						markSize := max(float32(11), uiSize-2)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
							if a.gitStatus.Ahead > 0 {
								ui.Text(c, fmt.Sprintf("↑%d", a.gitStatus.Ahead)).FontSize(markSize).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine()
							}
							if a.gitStatus.Behind > 0 {
								ui.Text(c, fmt.Sprintf("↓%d", a.gitStatus.Behind)).FontSize(markSize).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine()
							}
						})
					}
					ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
				})
			})
			targetCWD := cwd
			gBtn.OnClick(func() {
				if a.branchMenuOpen {
					a.closeBranchMenu(c)
				} else {
					a.openBranchMenu(c, targetCWD)
				}
			})
		} else if cwd != "" && a.gitStatus != nil && a.gitStatus.ErrReason != "" {
			// 存在 .git 但 Git 不可读或受损时明确提示原因，不静默隐藏。
			warnTip := m.WorkspaceGitUnreadable(a.gitStatus.ErrReason)
			ui.Row(c.Key("workspace-git-unreadable")).Height(28).Padding(0, 8).Radius(p.rBtn).
				AlignItems(ui.Center).Gap(4).Tooltip(warnTip).Label(warnTip).Children(func() {
				ui.Icon(c, iconTriangleAlert).Size(14, 14).TextColor(p.warning).Shrink(0)
				ui.Text(c, "Git").FontSize(max(float32(11.5), uiSize-1)).TextColor(p.warning).SingleLine()
			})
		}

		// 中间弹性空白（min-w-2 flex-1）
		ui.Box(c).Grow(1).MinWidth(8)

		// 3. 右侧未提交改动行数与打开 Git 面板图标按钮（仅在存在未提交改动时显示，对齐旧 Plume ChangeBar）
		if cwd != "" && a.gitStatus != nil && a.gitStatus.IsRepo && len(a.gitStatus.Changes) > 0 {
			fileCount := len(a.gitStatus.Changes)
			addedText := "+" + formatGroupedInt(a.gitStatus.Added)
			removedText := "−" + formatGroupedInt(a.gitStatus.Removed)
			statSize := max(float32(12), uiSize-1)

			cBtn := ui.ButtonBase(c.Key("workspace-git-changes")).Height(28).Padding(0, 8).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).
				Label(m.WorkspaceUncommittedLabel(addedText, removedText)).
				Tooltip(m.WorkspaceUncommittedTooltip(fileCount))
			p.hover(cBtn)
			if cBtn.Hovered() {
				cBtn.Background(p.cardHover)
			}
			cBtn.Children(func() {
				diffStat(c, p, a.gitStatus.Added, a.gitStatus.Removed, statSize, 6, true, true)
			})
			cBtn.OnClick(func() { a.openGitPanel(c) })

			iconButton(c, p, iconButtonSpec{
				key:        "workspace-git-open",
				icon:       iconGitCommitVertical,
				label:      m.WorkspaceOpenGitPanel(),
				tooltip:    m.WorkspaceOpenGitPanelTooltip(shiftShortcutLabel("G")),
				size:       26,
				iconSize:   14,
				radius:     p.rBtn,
				shrinkZero: true,
				onClick:    func() { a.openGitPanel(c) },
			})
		}
	})
}

func (a *app) openProjectMenuAtAnchor(projectID string) {
	a.closeTransientPopovers()
	a.projectMenu = &projectMenuState{
		projectID: projectID,
	}
}

func (a *app) openProjectMenuAtPoint(projectID string, pt ui.Point) {
	a.closeTransientPopovers()
	a.projectMenu = &projectMenuState{
		projectID: projectID,
		fromPoint: true,
		point:     pt,
	}
}
