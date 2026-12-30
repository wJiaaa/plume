// projects_bar.go 渲染输入框下方的工作区项目、Git 分支与未提交改动状态栏及菜单控制（支持多窗格按 CWD 隔离状态）。
package projects

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	statepane "plume/internal/app/state/kit/pane"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type workspaceBarSnap struct {
	paneID          string
	windowID        string
	sid             string
	projID          string
	projName        string
	cwd             string
	hasGit          bool
	isRepo          bool
	branch          string
	upstream        string
	ahead           int
	behind          int
	errReason       string
	changeCount     int
	added           int
	removed         int
	branchSwitching bool
	wtPluginOn      bool
	wtHideBranch    bool
	wtPickOn        bool
	fontSize        float32
	locale          string
}

type wtChipMountKey struct {
	paneID     string
	windowID   string
	sid        string
	wtPluginOn bool
}

func (a *view) resolveBarPane(cp *statepane.ChatPane) (*statepane.ChatPane, string, string, string) {
	pane := cp
	if pane == nil {
		pane = a.app.ActivePane()
	}
	sid, paneID, winID := a.app.CurrentID, "", ""
	if pane != nil {
		sid, paneID = pane.SessionID, pane.ID
	}
	if win := a.app.WindowForPane(pane); win != nil {
		winID = win.WindowID
	}
	return pane, sid, paneID, winID
}

func (a *view) readWorkspaceBarSnap(cp *statepane.ChatPane, locale string) workspaceBarSnap {
	sb := a.app.SidebarSignals()
	_ = sb.WatchProjects()
	_ = sb.WatchSessions()
	_ = a.app.Workspace.WatchWorkspaceRev()
	_ = a.app.WatchStageNav()
	_ = a.app.PluginsSignals().WatchCatalog()
	_, sid, paneID, winID := a.resolveBarPane(cp)
	curProj := a.app.ProjectForSession(sid)
	cwd := a.app.SessionCWD(sid)
	_ = a.app.GitStatusRevFor(cwd)
	gitSt := a.gitStatusForCWD(cwd)
	snap := workspaceBarSnap{
		paneID:          paneID,
		windowID:        winID,
		sid:             sid,
		cwd:             cwd,
		branchSwitching: a.app.WatchBranchSwitching(),
		wtPluginOn:      a.isWorktreePluginEnabled(),
		fontSize:        a.app.Prefs.FontSizeValue(),
		locale:          locale,
	}
	if curProj != nil {
		snap.projID, snap.projName = curProj.ID, curProj.Name
		if sid == "" {
			snap.wtPickOn = a.worktreePickForProject(curProj.ID)
		}
	}
	if gitSt != nil {
		snap.hasGit, snap.isRepo = true, gitSt.IsRepo
		snap.branch, snap.upstream = gitSt.Branch, gitSt.Upstream
		snap.ahead, snap.behind, snap.errReason = gitSt.Ahead, gitSt.Behind, gitSt.ErrReason
		snap.changeCount, snap.added, snap.removed = len(gitSt.Changes), gitSt.Added, gitSt.Removed
		snap.wtHideBranch = a.shouldHideBranchChipForWorktree(sid, gitSt)
	}
	return snap
}

func (a *view) readWorktreeChipMountKey(cp *statepane.ChatPane) wtChipMountKey {
	_ = a.app.SidebarSignals().WatchSessions()
	_ = a.app.WatchStageNav()
	_ = a.app.PluginsSignals().WatchCatalog()
	_, sid, paneID, winID := a.resolveBarPane(cp)
	return wtChipMountKey{
		paneID:     paneID,
		windowID:   winID,
		sid:        sid,
		wtPluginOn: a.isWorktreePluginEnabled(),
	}
}

func (a *view) renderWorkspaceBarLeft(cp *statepane.ChatPane, snap workspaceBarSnap, r ui.Reader[theme.Palette]) {
	pane := cp
	if pane == nil {
		pane = a.app.ActivePane()
	}
	m := locales.In(snap.locale)
	var curProj *project.Project
	if snap.projID != "" {
		curProj, _ = a.app.FindProject(snap.projID)
	}
	a.ensureWorkspaceGitStatusFor(snap.cwd)
	a.ensureWorkspaceConfigFor(snap.cwd)
	gitSt := a.gitStatusForCWD(snap.cwd)
	uiSize := max(float32(12), snap.fontSize-1)
	win := a.app.WindowForPane(pane)
	paneMatches := func() bool {
		return win != nil && ((win.AnchorPaneID == "" && !win.Popout) || pane == nil || win.AnchorPaneID == pane.ID)
	}
	pickerOpenHere := func() bool {
		_ = a.app.Workspace.WatchProjectPickerRev()
		return a.app.Workspace.ProjectPickerOpen && paneMatches()
	}
	branchOpenHere := func() bool {
		_ = a.app.Workspace.WatchBranchMenuRev()
		return a.app.Workspace.BranchMenuOpen && paneMatches()
	}

	a.buildWorkspaceProjectChip(pane, snap.projName, snap.projID != "", pickerOpenHere, uiSize, r, m)
	a.buildWorkspaceGitChip(pane, snap.sid, snap.cwd, gitSt, branchOpenHere, uiSize, r, m)
	if snap.sid == "" {
		a.buildWorkspaceWorktreeControl(pane, snap.paneID, snap.windowID, snap.sid, curProj, gitSt, snap.wtPluginOn, snap.wtPickOn, uiSize, m)
	}
}

// buildComposerWorkspaceBarFor 画在指定窗格输入框外层托盘顶部的工作区状态条：
// 仅订阅 Sidebar/Workspace/Git/Plugins/StageNav 与细粒度偏好信号并以精准快照 Memo 保活芯片与锚点，输入打字零重建。
func (a *view) buildComposerWorkspaceBarFor(cp *statepane.ChatPane) {
	c := ui.Current()
	r := theme.Reader()
	snapMemo := ui.NewMemo(func() workspaceBarSnap {
		return a.readWorkspaceBarSnap(cp, c.Locale())
	})
	wtChipMemo := ui.NewMemo(func() wtChipMountKey {
		return a.readWorktreeChipMountKey(cp)
	})

	ui.Row().Key(paneScopedKey(cp, "composer-workspace-bar")).Style(
		s.Width(s.Fill), s.Align(s.Center), s.Padding(4, 8, 3, 8), s.Gap(2),
	).Children(func() {
		// 左侧项目签、常规分支签与新对话工作树开关随工作区状态快照刷新。
		ui.DynamicOn(snapMemo.Get, func(snap workspaceBarSnap) {
			a.renderWorkspaceBarLeft(cp, snap, r)
		})

		// 已有会话的工作树芯片与外置 composer_chip 独立按 (paneID, windowID, sid, wtPluginOn) 保活，
		// 避免合并/同步刷新 Git 状态时销毁芯片锚点与展开中的下拉菜单。
		ui.DynamicOn(wtChipMemo.Get, func(k wtChipMountKey) {
			if k.sid == "" {
				return
			}
			pane := cp
			if pane == nil {
				pane = a.app.ActivePane()
			}
			if k.wtPluginOn && a.host.Worktree != nil {
				a.buildNativeWorktreeChip(pane, k.paneID, k.sid)
			}
			if a.host.BuildWorktreeComposerBar != nil {
				a.host.BuildWorktreeComposerBar(k.sid, k.paneID, k.windowID)
			}
		})

		ui.Box().Style(s.Grow(1), s.MinWidth(8))

		ui.DynamicOn(snapMemo.Get, func(snap workspaceBarSnap) {
			pane := cp
			if pane == nil {
				pane = a.app.ActivePane()
			}
			m := locales.In(snap.locale)
			gitSt := a.gitStatusForCWD(snap.cwd)
			uiSize := max(float32(12), snap.fontSize-1)
			a.buildWorkspaceChangesControls(pane, snap.cwd, gitSt, uiSize, r, m)
		})
	})
}

func (a *view) buildWorkspaceProjectChip(
	cp *statepane.ChatPane, projName string, hasProj bool,
	pickerOpenHere func() bool, uiSize float32, r ui.Reader[theme.Palette], m locales.Messages,
) {
	projLabel, projIcon, projTip := m.SidebarSectionChats(), icons.MessageSquare, m.SidebarSectionChats()
	if hasProj {
		projLabel, projIcon, projTip = projName, icons.Folder, projName
	}
	wrapHovered := ui.NewSignal(false)
	projHover := func() bool { return pickerOpenHere() || wrapHovered.Get() }
	showClear := func() bool { return hasProj && wrapHovered.Get() }

	projWrap := ui.Box().Key(paneScopedKey(cp, "workspace-project-wrap")).Style(s.MinWidth(0), s.Shrink(1))
	projWrap.OnHover(func(in bool) { wrapHovered.Set(in) })
	projWrap.Children(func() {
		pBtn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:     paneScopedKey(cp, "workspace-project-chip"),
			Label:   func() string { return m.WorkspaceProjectLabel(projLabel) },
			Tooltip: func() string { return projTip },
			Tone:    primitive.ToneBare,
			Radius:  primitive.RadiusBtn,
			Height:  24,
			Padding: s.Padding(0, 8),
			Align:   s.Center,
			ExtraStyle: []s.Attr{
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					bg, fg := s.Transparent, cur.InkMuted
					if projHover() {
						bg, fg = cur.CardHover, cur.Ink
					}
					return s.Of(s.Background(bg), s.TextColor(fg), theme.HoverAttr(cur.Animating))
				}),
			},
			OnClick: func() {
				if pickerOpenHere() {
					a.closeProjectPickerFor(a.app.WindowForPane(cp))
				} else {
					a.openProjectPickerFor(cp)
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
					ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
						cur := r.Get()
						if projHover() {
							return cur.Ink
						}
						return cur.Icon
					})).Children(func() {
						action.AnimatedIcon(paneScopedKey(cp, "ws-proj-ico"), projIcon, 14, s.Color{}, projHover)
					})
					ui.Text(projLabel).Style(
						s.FontSize(uiSize), s.FontWeight(theme.WeightRegular), s.MaxWidth(200), s.SingleLine(true), s.MinWidth(0),
					)
					ui.Show(func() bool { return !showClear() }, func() {
						action.DropdownChevron(paneScopedKey(cp, "ws-proj-chev"), pickerOpenHere, 12, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted }))
					})
					ui.Show(showClear, func() {
						ui.Box().Style(s.Width(12), s.Height(12), s.NoShrink(true))
					})
				})
			},
		})
		if cp != nil {
			cp.ProjectPickerHandle = pBtn
		}
		if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
			a.app.Workspace.ProjectPickerHandle = pBtn
		}

		ui.Show(showClear, func() {
			action.IconButton(action.IconSpec{
				Key:      paneScopedKey(cp, "workspace-project-clear"),
				Icon:     icons.Close,
				Label:    func() string { return m.WorkspaceNoProject() },
				Size:     20,
				IconSize: 12,
				Radius:   r.Peek().RBtn,
				OnClick: func() {
					a.closeProjectPickerFor(a.app.WindowForPane(cp))
					a.selectWorkspaceProject("")
					if cp != nil && cp.IsPopout() {
						if a.app.RT != nil && a.app.RT.HasDispatch() {
							a.app.RT.Dispatch(func() {})
						}
						if a.app.Host.FocusMainWindow != nil {
							a.app.Host.FocusMainWindow()
						}
					}
				},
			}).Style(s.Position(s.Absolute), s.Right(3), s.Top(2))
		})
	})
}

func (a *view) buildWorkspaceGitChip(
	cp *statepane.ChatPane, sid, cwd string, gitSt *gitutil.Status,
	branchOpenHere func() bool, uiSize float32, r ui.Reader[theme.Palette], m locales.Messages,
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
		if a.app.Workspace.BranchSwitching {
			gitTip = m.WorkspaceSwitchingBranch()
		} else if gitSt.Upstream != "" {
			if gitSt.Ahead > 0 || gitSt.Behind > 0 {
				gitTip = m.WorkspaceBranchAheadBehind(branch, gitSt.Upstream, gitSt.Ahead, gitSt.Behind)
			} else {
				gitTip = m.WorkspaceBranchUpToDate(branch, gitSt.Upstream)
			}
		}

		gHovered := ui.NewSignal(false)
		gHover := func() bool { return branchOpenHere() || gHovered.Get() }
		extraStyle := []s.Attr{
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				bg, fg := s.Transparent, cur.InkMuted
				if gHover() {
					bg, fg = cur.CardHover, cur.Ink
				}
				return s.Of(s.Background(bg), s.TextColor(fg), theme.HoverAttr(cur.Animating))
			}),
		}
		if a.app.Workspace.BranchSwitching {
			extraStyle = append(extraStyle, s.Opacity(0.6))
		}
		targetCWD := cwd
		gBtn := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        paneScopedKey(cp, "workspace-git-chip"),
			Label:      func() string { return m.WorkspaceGitBranchLabel(branch) },
			Tooltip:    func() string { return gitTip },
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusBtn,
			Height:     24,
			Padding:    s.Padding(0, 8),
			Align:      s.Center,
			ExtraStyle: extraStyle,
			OnHover:    func(in bool) { gHovered.Set(in) },
			OnClick: func() {
				if branchOpenHere() {
					a.closeBranchMenuFor(a.app.WindowForPane(cp))
				} else {
					a.openBranchMenuFor(cp, targetCWD)
				}
			},
			Children: func(_ primitive.InteractiveState) {
				inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
					ui.Box().Style(s.NoShrink(true), s.TextColor(func() s.Color {
						cur := r.Get()
						if gHover() {
							return cur.Ink
						}
						return cur.Icon
					})).Children(func() {
						action.AnimatedIcon(paneScopedKey(cp, "ws-git-ico"), icons.GitBranch, 14, s.Color{}, gHover)
					})
					ui.Text(branch).Style(
						s.FontSize(uiSize), s.FontWeight(theme.WeightRegular), s.MaxWidth(180), s.SingleLine(true), s.MinWidth(0),
					)
					if gitSt.Ahead > 0 || gitSt.Behind > 0 {
						markSize := max(float32(11), uiSize-1.5)
						ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
							if gitSt.Ahead > 0 {
								ui.Text(fmt.Sprintf("↑%d", gitSt.Ahead)).Style(s.FontSize(markSize), s.TextColor(inkFaint), s.FontFeatures("tnum"), s.SingleLine(true))
							}
							if gitSt.Behind > 0 {
								ui.Text(fmt.Sprintf("↓%d", gitSt.Behind)).Style(s.FontSize(markSize), s.TextColor(inkFaint), s.FontFeatures("tnum"), s.SingleLine(true))
							}
						})
					}
					action.DropdownChevron(paneScopedKey(cp, "ws-git-chev"), branchOpenHere, 12, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.IconMuted }))
				})
			},
		})
		if cp != nil {
			cp.BranchChipHandle = gBtn
		}
		if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
			a.host.ViewState().branchChipHandle = gBtn
		}
		return
	}
	if gitSt.ErrReason != "" {
		warnTip := m.WorkspaceGitUnreadable(gitSt.ErrReason)
		ui.Row().Key(paneScopedKey(cp, "workspace-git-unreadable")).Style(
			s.Height(24), s.Padding(0, 8), s.Radius(func() float32 { return r.Get().RBtn }), s.Align(s.Center), s.Gap(4),
		).Tooltip(warnTip).Label(warnTip).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Warning), s.NoShrink(true))
			ui.Text("Git").Style(s.FontSize(max(float32(11.5), uiSize-1)), s.TextColor(s.Palette.Warning), s.SingleLine(true))
		})
	}
}

func (a *view) buildWorkspaceChangesControls(cp *statepane.ChatPane, cwd string, gitSt *gitutil.Status, uiSize float32, r ui.Reader[theme.Palette], m locales.Messages) {
	if cwd == "" || gitSt == nil || !gitSt.IsRepo || len(gitSt.Changes) == 0 {
		return
	}
	fileCount := len(gitSt.Changes)
	addedText := "+" + FormatGroupedInt(gitSt.Added)
	removedText := "−" + FormatGroupedInt(gitSt.Removed)
	statSize := max(float32(12), uiSize-1)
	targetCWD := cwd
	openGit := func() {
		if a.host.OpenGitPanel != nil {
			a.host.OpenGitPanel(targetCWD)
		}
		if cp != nil && cp.IsPopout() {
			if a.app.RT != nil && a.app.RT.HasDispatch() {
				a.app.RT.Dispatch(func() {})
			}
			if a.app.Host.FocusMainWindow != nil {
				a.app.Host.FocusMainWindow()
			}
		}
	}

	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        paneScopedKey(cp, "workspace-git-changes"),
		Label:      func() string { return m.WorkspaceUncommittedLabel(addedText, removedText) },
		Tooltip:    func() string { return m.WorkspaceUncommittedTooltip(fileCount) },
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusBtn,
		Height:     24,
		Padding:    s.Padding(0, 8),
		Align:      s.Center,
		ShrinkZero: true,
		OnClick:    openGit,
		Children: func(_ primitive.InteractiveState) {
			display.DiffStat(gitSt.Added, gitSt.Removed, statSize, 6, true, true)
		},
	})

	action.IconButton(action.IconSpec{
		Key:        paneScopedKey(cp, "workspace-git-open"),
		Icon:       icons.GitCommitVertical,
		Label:      func() string { return m.WorkspaceOpenGitPanel() },
		Tooltip:    func() string { return m.WorkspaceOpenGitPanelTooltip(kit.ShiftShortcutLabel("R")) },
		Size:       24,
		IconSize:   14,
		Radius:     r.Peek().RBtn,
		ShrinkZero: true,
		OnClick:    openGit,
	})
}
