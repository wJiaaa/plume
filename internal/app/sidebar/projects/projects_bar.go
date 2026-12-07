// projects_bar.go 渲染输入框下方的工作区项目、Git 分支与未提交改动状态栏及菜单控制（支持多窗格按 CWD 隔离状态）。
package projects

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) selectWorkspaceProjectFromPicker(projectID string) {
	fromPopout := state.AnchorPane(a.App).IsPopout()
	a.closeProjectPicker()
	a.selectWorkspaceProject(projectID)
	if fromPopout {
		if a.RT != nil && a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
		if a.Host.FocusMainWindow != nil {
			a.Host.FocusMainWindow()
		}
	}
}

func (a *view) openProjectPickerFor(cp *state.ChatPane) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectPickerOpen = true
	a.Workspace.ProjectPickerQuery = ""
	kit.EnsureScroll(&a.Workspace.ProjectPickerScroll).ScrollTo(0, 0)
	a.SetAnchorPane(cp)
	a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
}

func (a *view) closeProjectPicker() {
	if !a.Workspace.ProjectPickerOpen {
		return
	}
	a.Workspace.ProjectPickerOpen = false
	a.Workspace.ProjectPickerQuery = ""
	a.Workspace.ProjectSearchHandle = ui.Element{}
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
}

func (a *view) openBranchMenuFor(cp *state.ChatPane, cwd string) {
	a.CloseTransientPopovers()
	a.Workspace.BranchMenuOpen = true
	a.Workspace.BranchMenuQuery = ""
	kit.EnsureScroll(&a.Workspace.BranchMenuScroll).ScrollTo(0, 0)
	a.SetAnchorPane(cp)
	a.loadBranchesFor(cwd)
	a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
}

func (a *view) closeBranchMenu() {
	if !a.Workspace.BranchMenuOpen {
		return
	}
	a.Workspace.BranchMenuOpen = false
	a.Workspace.BranchMenuQuery = ""
	a.Workspace.BranchSearchHandle = ui.Element{}
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
}

// buildComposerWorkspaceBarFor 画在指定窗格输入框外层托盘顶部的工作区状态条：
// 按目标会话 CWD 读取 WorkspaceCache[cwd]，避免双分屏不同项目互相覆写 Git 分支与项目配置状态。
func (a *view) buildComposerWorkspaceBarFor(p theme.Palette, cp *state.ChatPane) {
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainComposer)
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainOverlays)

		pane := cp
		if pane == nil {
			pane = a.ActivePane()
		}
		m := locales.In(ui.Current().Locale())
		isLegacy := a.IsLegacyPrimaryPane(pane)
		sid := a.CurrentID
		if pane != nil {
			sid = pane.SessionID
		}
		curProj := a.ProjectForSession(sid)
		cwd := a.SessionCWD(sid)
		a.ensureWorkspaceGitStatusFor(cwd)
		a.ensureWorkspaceConfigFor(cwd)
		gitSt := a.gitStatusForCWD(cwd)

		uiSize := max(float32(12), a.Prefs.FontSizeValue()-1)
		pickerOpenHere := a.Workspace.ProjectPickerOpen && (a.Overlays.AnchorPaneID == "" || pane == nil || a.Overlays.AnchorPaneID == pane.ID)
		branchOpenHere := a.Workspace.BranchMenuOpen && (a.Overlays.AnchorPaneID == "" || pane == nil || a.Overlays.AnchorPaneID == pane.ID)
		reduced := a.ReduceMotion() || p.Reduced

		ui.Row().Key(paneScopedKey(pane, "composer-workspace-bar")).Style(
			s.Width(s.Fill), s.Align(s.Center), s.Padding(4, 8, 3, 8), s.Gap(2),
		).Children(func() {
			a.buildWorkspaceProjectChip(pane, isLegacy, curProj, pickerOpenHere, uiSize, reduced, p, m)
			a.buildWorkspaceGitChip(pane, isLegacy, sid, cwd, gitSt, branchOpenHere, uiSize, reduced, p, m)
			a.buildWorkspaceWorktreeControl(pane, sid, curProj, gitSt, p, m)
			ui.Box().Style(s.Grow(1), s.MinWidth(8))
			a.buildWorkspaceChangesControls(pane, cwd, gitSt, uiSize, p, m)
		})
	})
}

func (a *view) buildWorkspaceProjectChip(
	cp *state.ChatPane,
	isLegacy bool,
	curProj interface{ ExtraFolders() []string },
	pickerOpenHere bool,
	uiSize float32,
	reduced bool,
	p theme.Palette,
	m locales.Messages,
) {
	projLabel, projIcon, projTip := m.SidebarSectionChats(), icons.MessageSquare, m.SidebarSectionChats()
	hasProj := false
	if pr := a.ProjectForSession(a.paneSessionID(cp)); pr != nil {
		projLabel, projIcon, projTip, hasProj = pr.Name, icons.Folder, pr.Name, true
	}
	_ = curProj

	wrapHovered := ui.NewSignal(false)
	projHover := func() bool { return pickerOpenHere || wrapHovered.Get() }
	showClear := func() bool { return hasProj && wrapHovered.Get() }

	projWrap := ui.Box().Key(paneScopedKey(cp, "workspace-project-wrap")).Style(s.MinWidth(0), s.Shrink(1))
	projWrap.OnHover(func(in bool) { wrapHovered.Set(in) })
	projWrap.Children(func() {
		pBtn := ui.ButtonBase().Key(paneScopedKey(cp, "workspace-project-chip")).Style(
			s.Height(24), s.Padding(0, 8), s.Radius(p.RBtn), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if projHover() {
					return p.CardHover
				}
				return s.Transparent
			}),
			s.TextColor(func() s.Color {
				if projHover() {
					return p.Ink
				}
				return p.InkMuted
			}),
			theme.HoverAttr(p.Animating),
		).Label(m.WorkspaceProjectLabel(projLabel)).Tooltip(projTip)
		if cp != nil {
			cp.ProjectPickerHandle = pBtn
		}
		if isLegacy || cp == nil {
			a.Workspace.ProjectPickerHandle = pBtn
		}
		pBtn.Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
					if projHover() {
						return p.Ink
					}
					return p.Icon
				})).Children(func() {
					kit.AnimatedIcon(paneScopedKey(cp, "ws-proj-ico"), projIcon, 14, s.Color{}, projHover, reduced)
				})
				ui.Text(projLabel).Style(
					s.FontSize(uiSize), s.FontWeight(theme.WeightRegular), s.MaxWidth(200), s.SingleLine(true), s.MinWidth(0),
				)
				ui.Show(func() bool { return !showClear() }, func() {
					kit.AnimatedIcon(paneScopedKey(cp, "ws-proj-chev"), icons.ChevronDown, 12, p.IconMuted, projHover, reduced)
				})
				ui.Show(showClear, func() {
					ui.Box().Style(s.Width(12), s.Height(12), s.NoShrink(true))
				})
			})
		})
		pBtn.OnClick(func() {
			if pickerOpenHere {
				a.closeProjectPicker()
			} else {
				a.openProjectPickerFor(cp)
			}
		})

		ui.Show(showClear, func() {
			kit.IconButton(p, kit.IconButtonSpec{
				Key:      paneScopedKey(cp, "workspace-project-clear"),
				Icon:     icons.Close,
				Label:    m.WorkspaceNoProject(),
				Size:     20,
				IconSize: 12,
				Radius:   p.RBtn,
				OnClick: func() {
					a.closeProjectPicker()
					a.selectWorkspaceProject("")
					if cp != nil && cp.IsPopout() {
						if a.RT != nil && a.RT.HasDispatch() {
							a.RT.Dispatch(func() {})
						}
						if a.Host.FocusMainWindow != nil {
							a.Host.FocusMainWindow()
						}
					}
				},
			}).Style(s.Position(s.Absolute), s.Right(3), s.Top(2))
		})
	})
}

func (a *view) paneSessionID(cp *state.ChatPane) string {
	if cp != nil {
		return cp.SessionID
	}
	return a.CurrentID
}

func (a *view) buildWorkspaceGitChip(
	cp *state.ChatPane,
	isLegacy bool,
	sid, cwd string,
	gitSt *gitutil.Status,
	branchOpenHere bool,
	uiSize float32,
	reduced bool,
	p theme.Palette,
	m locales.Messages,
) {
	if cwd == "" || gitSt == nil {
		return
	}
	if gitSt.IsRepo && !a.shouldHideBranchChipForWorktree(sid, gitSt) {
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

		gHovered := ui.NewSignal(false)
		gHover := func() bool { return branchOpenHere || gHovered.Get() }
		attrs := []s.Attr{
			s.Height(24), s.Padding(0, 8), s.Radius(p.RBtn), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if gHover() {
					return p.CardHover
				}
				return s.Transparent
			}),
			s.TextColor(func() s.Color {
				if gHover() {
					return p.Ink
				}
				return p.InkMuted
			}),
			theme.HoverAttr(p.Animating),
		}
		if a.Workspace.BranchSwitching {
			attrs = append(attrs, s.Opacity(0.6))
		}
		gBtn := ui.ButtonBase().Key(paneScopedKey(cp, "workspace-git-chip")).Style(attrs...).
			Label(m.WorkspaceGitBranchLabel(branch)).Tooltip(gitTip)
		gBtn.OnHover(func(in bool) { gHovered.Set(in) })
		if cp != nil {
			cp.BranchChipHandle = gBtn
		}
		if isLegacy || cp == nil {
			a.Workspace.BranchChipHandle = gBtn
		}
		gBtn.Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
					if gHover() {
						return p.Ink
					}
					return p.Icon
				})).Children(func() {
					kit.AnimatedIcon(paneScopedKey(cp, "ws-git-ico"), icons.GitBranch, 14, s.Color{}, gHover, reduced)
				})
				ui.Text(branch).Style(
					s.FontSize(uiSize), s.FontWeight(theme.WeightRegular), s.MaxWidth(180), s.SingleLine(true), s.MinWidth(0),
				)
				if gitSt.Ahead > 0 || gitSt.Behind > 0 {
					markSize := max(float32(11), uiSize-1.5)
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						if gitSt.Ahead > 0 {
							ui.Text(fmt.Sprintf("↑%d", gitSt.Ahead)).Style(s.FontSize(markSize), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true))
						}
						if gitSt.Behind > 0 {
							ui.Text(fmt.Sprintf("↓%d", gitSt.Behind)).Style(s.FontSize(markSize), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true))
						}
					})
				}
				kit.AnimatedIcon(paneScopedKey(cp, "ws-git-chev"), icons.ChevronDown, 12, p.IconMuted, gHover, reduced)
			})
		})
		targetCWD := cwd
		gBtn.OnClick(func() {
			if branchOpenHere {
				a.closeBranchMenu()
			} else {
				a.openBranchMenuFor(cp, targetCWD)
			}
		})
		return
	}
	if gitSt.ErrReason != "" {
		warnTip := m.WorkspaceGitUnreadable(gitSt.ErrReason)
		ui.Row().Key(paneScopedKey(cp, "workspace-git-unreadable")).Style(
			s.Height(24), s.Padding(0, 8), s.Radius(p.RBtn), s.Align(s.Center), s.Gap(4),
		).Tooltip(warnTip).Label(warnTip).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(14), s.Height(14), s.TextColor(p.Warning), s.NoShrink(true))
			ui.Text("Git").Style(s.FontSize(max(float32(11.5), uiSize-1)), s.TextColor(p.Warning), s.SingleLine(true))
		})
	}
}

func (a *view) buildWorkspaceChangesControls(cp *state.ChatPane, cwd string, gitSt *gitutil.Status, uiSize float32, p theme.Palette, m locales.Messages) {
	if cwd == "" || gitSt == nil || !gitSt.IsRepo || len(gitSt.Changes) == 0 {
		return
	}
	fileCount := len(gitSt.Changes)
	addedText := "+" + FormatGroupedInt(gitSt.Added)
	removedText := "−" + FormatGroupedInt(gitSt.Removed)
	statSize := max(float32(12), uiSize-1)
	targetCWD := cwd
	openGit := func() {
		if targetCWD != "" && a.host.OpenGitPanelFor != nil {
			a.host.OpenGitPanelFor(targetCWD)
		} else if a.host.OpenGitPanel != nil {
			a.host.OpenGitPanel()
		}
		if cp != nil && cp.IsPopout() {
			if a.RT != nil && a.RT.HasDispatch() {
				a.RT.Dispatch(func() {})
			}
			if a.Host.FocusMainWindow != nil {
				a.Host.FocusMainWindow()
			}
		}
	}

	cBtn := ui.ButtonBase().Key(paneScopedKey(cp, "workspace-git-changes")).Style(
		s.Height(24), s.Padding(0, 8), s.Radius(p.RBtn), s.Align(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(m.WorkspaceUncommittedLabel(addedText, removedText)).Tooltip(m.WorkspaceUncommittedTooltip(fileCount))
	cBtn.Children(func() {
		kit.DiffStat(p, gitSt.Added, gitSt.Removed, statSize, 6, true, true)
	})
	cBtn.OnClick(openGit)

	kit.IconButton(p, kit.IconButtonSpec{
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

func (a *view) openProjectMenuAtAnchor(projectID string) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectMenu = &state.ProjectMenuState{ProjectID: projectID}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
}

func (a *view) openProjectMenuAtPoint(projectID string, pt ui.Point) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectMenu = &state.ProjectMenuState{ProjectID: projectID, FromPoint: true, Point: pt}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
}
