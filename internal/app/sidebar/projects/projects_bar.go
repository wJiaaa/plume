// projects_bar.go 渲染输入框下方的工作区项目、Git 分支与未提交改动状态栏及菜单控制。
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

func (a *view) openProjectPicker(c *ui.Context) {
	a.CloseTransientPopovers()
	a.ProjectPickerOpen = true
	a.ProjectPickerQuery = ""
	a.ProjectPickerScroll = ui.ScrollState{}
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
	if c != nil {
		a.ProjectSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *view) openBranchMenu(c *ui.Context, cwd string) {
	a.CloseTransientPopovers()
	a.BranchMenuOpen = true
	a.BranchMenuQuery = ""
	a.BranchMenuScroll = ui.ScrollState{}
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
			a.Bus.SyncOpenPanelsWorkspace(true)
		})
	}()
}

// buildComposerWorkspaceBar 画在输入框灰色外层托盘顶部的工作区状态条（对齐旧 Plume ProjectPicker + BranchChip + ChangeBar）：
// 左侧为项目切换签（悬停可一键清除项目）与 Git 分支切换签，右侧有未提交改动时显示 +N −M 行数统计与打开 Git 面板按钮。
func (a *view) buildComposerWorkspaceBar(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	curProj := a.CurrentProject()
	cwd := a.CurrentSessionCWD()
	// 自动保持 Git 分支与项目配置同步。
	if cwd != "" && a.GitStatusPath != cwd && !a.GitStatusBusy {
		a.refreshGitStatusFor(cwd, false)
	}
	if cwd != "" && a.ProjectCfgCWD != cwd {
		a.refreshProjectConfigFor(cwd)
	}

	uiSize := a.Prefs.FontSizeValue()

	ui.Row(c.Key("composer-workspace-bar")).FillWidth().AlignItems(ui.Center).Padding(6).Gap(2).Children(func() {
		// 1. 项目切换签（未选项目显示「聊天」与对话气泡图标；已选项目显示闭合文件夹与项目名，悬停时右侧下拉箭头切换为 × 清除按钮）
		projLabel := m.SidebarSectionChats()
		projIcon := icons.MessageSquare
		projTip := projLabel
		if curProj != nil {
			projLabel = curProj.Name
			projIcon = icons.Folder
			projTip = curProj.Name
		}

		projWrap := ui.Box(c.Key("workspace-project-wrap")).MinWidth(0).Shrink(1)
		wrapHovered := projWrap.Hovered()
		showClear := curProj != nil && wrapHovered

		projWrap.Children(func() {
			pBtn := ui.ButtonBase(c.Key("workspace-project-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceProjectLabel(projLabel)).
				Tooltip(projTip).Bind(&a.ProjectPickerHandle)
			p.Hover(pBtn)
			bg := ui.Transparent
			if a.ProjectPickerOpen || wrapHovered {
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
				if a.ProjectPickerOpen {
					a.closeProjectPicker(c)
				} else {
					a.openProjectPicker(c)
				}
			})

			if showClear {
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:      "workspace-project-clear",
					Icon:     icons.Close,
					Label:    m.WorkspaceNoProject(),
					Size:     22,
					IconSize: 14,
					Radius:   p.RBtn,
					OnClick: func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
					},
				}).Absolute().Right(4).Top(3)
			}
		})

		// 2. Git 分支切换签（当前目录在 Git 仓库内时显示，点击弹出分支切换菜单）
		if cwd != "" && a.GitStatus != nil && a.GitStatus.IsRepo {
			branch := a.GitStatus.Branch
			if branch == "" {
				branch = "HEAD"
			}
			gitTip := branch
			if a.BranchSwitching {
				gitTip = m.WorkspaceSwitchingBranch()
			} else if a.GitStatus.Upstream != "" {
				if a.GitStatus.Ahead > 0 || a.GitStatus.Behind > 0 {
					gitTip = m.WorkspaceBranchAheadBehind(
						branch, a.GitStatus.Upstream, a.GitStatus.Ahead, a.GitStatus.Behind)
				} else {
					gitTip = m.WorkspaceBranchUpToDate(branch, a.GitStatus.Upstream)
				}
			}

			gBtn := ui.ButtonBase(c.Key("workspace-git-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceGitBranchLabel(branch)).
				Tooltip(gitTip).Bind(&a.BranchChipHandle)
			p.Hover(gBtn)
			if a.BranchMenuOpen || gBtn.Hovered() {
				gBtn.Background(p.CardHover)
			}
			if a.BranchSwitching {
				gBtn.Opacity(0.6)
			}
			gBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, icons.GitBranch).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, branch).FontSize(uiSize).FontWeight(400).TextColor(p.Ink).MaxWidth(180).SingleLine().MinWidth(0)
					if a.GitStatus.Ahead > 0 || a.GitStatus.Behind > 0 {
						markSize := max(float32(11), uiSize-2)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
							if a.GitStatus.Ahead > 0 {
								ui.Text(c, fmt.Sprintf("↑%d", a.GitStatus.Ahead)).FontSize(markSize).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
							}
							if a.GitStatus.Behind > 0 {
								ui.Text(c, fmt.Sprintf("↓%d", a.GitStatus.Behind)).FontSize(markSize).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
							}
						})
					}
					ui.Icon(c, icons.ChevronDown).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				})
			})
			targetCWD := cwd
			gBtn.OnClick(func() {
				if a.BranchMenuOpen {
					a.closeBranchMenu(c)
				} else {
					a.openBranchMenu(c, targetCWD)
				}
			})
		} else if cwd != "" && a.GitStatus != nil && a.GitStatus.ErrReason != "" {
			// 存在 .git 但 Git 不可读或受损时明确提示原因，不静默隐藏。
			warnTip := m.WorkspaceGitUnreadable(a.GitStatus.ErrReason)
			ui.Row(c.Key("workspace-git-unreadable")).Height(28).Padding(0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Gap(4).Tooltip(warnTip).Label(warnTip).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(14, 14).TextColor(p.Warning).Shrink(0)
				ui.Text(c, "Git").FontSize(max(float32(11.5), uiSize-1)).TextColor(p.Warning).SingleLine()
			})
		}

		// 中间弹性空白（min-w-2 flex-1）
		ui.Box(c).Grow(1).MinWidth(8)

		// 3. 右侧未提交改动行数与打开 Git 面板图标按钮（仅在存在未提交改动时显示，对齐旧 Plume ChangeBar）
		if cwd != "" && a.GitStatus != nil && a.GitStatus.IsRepo && len(a.GitStatus.Changes) > 0 {
			fileCount := len(a.GitStatus.Changes)
			addedText := "+" + FormatGroupedInt(a.GitStatus.Added)
			removedText := "−" + FormatGroupedInt(a.GitStatus.Removed)
			statSize := max(float32(12), uiSize-1)

			cBtn := ui.ButtonBase(c.Key("workspace-git-changes")).Height(28).Padding(0, 8).Radius(p.RBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).
				Label(m.WorkspaceUncommittedLabel(addedText, removedText)).
				Tooltip(m.WorkspaceUncommittedTooltip(fileCount))
			p.Hover(cBtn)
			if cBtn.Hovered() {
				cBtn.Background(p.CardHover)
			}
			cBtn.Children(func() {
				kit.DiffStat(c, p, a.GitStatus.Added, a.GitStatus.Removed, statSize, 6, true, true)
			})
			cBtn.OnClick(func() { a.Bus.OpenGitPanel(c) })

			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        "workspace-git-open",
				Icon:       icons.GitCommitVertical,
				Label:      m.WorkspaceOpenGitPanel(),
				Tooltip:    m.WorkspaceOpenGitPanelTooltip(kit.ShiftShortcutLabel("G")),
				Size:       26,
				IconSize:   14,
				Radius:     p.RBtn,
				ShrinkZero: true,
				OnClick:    func() { a.Bus.OpenGitPanel(c) },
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
