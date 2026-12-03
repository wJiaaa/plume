// panel_git_empty.go 渲染 Git 面板空态/仓库异常态、仓库切换弹层及放弃改动/删除分支确认弹窗。
package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/overlay"
	envview "plume/internal/view/environment"
)

func (a *app) buildGitBrokenRepoEmpty(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	panelPlaceholder(c, p, placeholderSpec{
		key:       fmt.Sprintf("git-broken-%d", tabID),
		icon:      iconCircleAlert,
		iconSize:  30,
		iconColor: p.inkFaint,
		title:     m.GitBrokenRepoTitle(),
		gap:       10,
		actions: func() {
			ui.Column(c).Width(280).MaxWidthPercent(100).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Scroll(c.Key(fmt.Sprintf("git-problem-scroll-%d", tabID))).FillWidth().MaxHeight(144).
					Radius(p.rSM).Background(p.card).Border(1, p.line).Padding(10).Children(func() {
					ui.Text(c, st.errText).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(p.inkMuted).Selectable()
				})
				actionButton(c, p, actionButtonSpec{
					key:      fmt.Sprintf("git-diagnose-%d", tabID),
					label:    m.GitDiagnose(),
					icon:     iconSparkles,
					iconSize: 13,
					tone:     actionTonePrimary,
					size:     actionSizeSM,
					disabled: st.busy,
					onClick: func() {
						a.draftGitPrompt(c, m.GitBrokenRepoPrompt(st.errText))
					},
				})
			})
		},
	})
}

func (a *app) buildGitNoRepoEmpty(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	subTitle := ""
	if len(st.subRepos) > 0 {
		subTitle = m.GitSubReposHint()
	}
	panelPlaceholder(c, p, placeholderSpec{
		key:       fmt.Sprintf("git-notrepo-%d", tabID),
		icon:      iconGitBranch,
		iconSize:  30,
		iconColor: p.inkFaint,
		title:     m.GitNoRepoTitle(),
		subtitle:  subTitle,
		subColor:  p.inkFaint,
		subSize:   12,
		gap:       10,
		actions: func() {
			ui.Column(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				if len(st.subRepos) > 0 {
					ui.Text(c, m.GitSubReposTitle()).FontSize(11.5).FontWeight(500).TextColor(p.inkMuted)
					ui.Column(c).MaxWidth(280).FillWidth().Gap(4).Children(func() {
						for _, repoDir := range st.subRepos {
							targetDir := repoDir
							rel := targetDir
							if r, rerr := filepath.Rel(st.cwd, targetDir); rerr == nil && r != "" {
								rel = r
							}
							btn := ui.ButtonBase(c.Key("git-subrepo-"+targetDir)).FillWidth().Height(28).Padding(0, 8).
								Radius(p.rSM).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).
								Cursor(ui.CursorPointer).Label(rel).Tooltip(shortenHomePath(targetDir))
							if btn.Hovered() {
								btn.Background(p.cardHover)
							}
							p.hover(btn).Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Icon(c, iconGitBranch).Size(12.5, 12.5).TextColor(p.inkMuted).Shrink(0)
									ui.Text(c, rel).FontSize(12).TextColor(p.ink).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
								})
							})
							btn.OnClick(func() { a.switchGitPanelCWD(st, targetDir) })
						}
					})
				}
				ui.Row(c).Wrap().Center().Gap(8).Children(func() {
					actionButton(c, p, actionButtonSpec{
						key:      fmt.Sprintf("git-init-%d", tabID),
						label:    m.GitInitRepo(),
						icon:     iconGitBranch,
						iconSize: 13,
						tone:     actionTonePrimary,
						size:     actionSizeSM,
						disabled: st.busy,
						onClick:  func() { a.initGitRepoInPanel(st) },
					})
					actionButton(c, p, actionButtonSpec{
						key:      fmt.Sprintf("git-let-agent-%d", tabID),
						label:    m.GitLetAgent(),
						icon:     iconSparkles,
						iconSize: 13,
						tone:     actionToneOutline,
						size:     actionSizeSM,
						disabled: st.busy,
						onClick: func() {
							a.draftGitPrompt(c, m.GitNoRepoPrompt(st.cwd))
						},
					})
				})
			})
		},
	})
}

func (a *app) buildGitRepoPickerPopover(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	if !st.repoMenuOpen || len(st.worktrees) <= 1 {
		return
	}
	overlay.Popover(c, p.core, overlay.PopoverSpec{
		Key:          fmt.Sprintf("git-repo-menu-%d", tabID),
		AnchorHandle: st.repoMenuAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        overlay.PopoverWidthWide,
		MaxHeight:    overlay.PopoverMaxHeight,
		Label:        m.GitRepoSwitch(),
		OnClose:      func() { st.repoMenuOpen = false },
		Body: func(ui.Element) {
			for i, wt := range st.worktrees {
				entry := wt
				ic := iconFolder
				if entry.IsWorktree {
					ic = iconGitBranchPlus
				}
				selected := entry.Path == st.status.Root || entry.Path == st.cwd
				sub := entry.Branch
				if sub == "" {
					sub = m.GitSyncDetached()
				}
				overlay.MenuItem(c, p.core, overlay.MenuItemSpec{
					Key:      fmt.Sprintf("git-wt-%d-%d", tabID, i),
					Title:    entry.Label,
					Subtitle: sub,
					Tooltip:  entry.Path,
					Icon:     ic,
					IconSize: 13,
					Selected: selected,
					OnClick: func() {
						st.repoMenuOpen = false
						if !selected {
							a.switchGitPanelCWD(st, entry.Path)
						}
					},
				})
			}
		},
	})
}

func (a *app) buildGitDiscardConfirmDialog(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	if st.discardConfirm == nil {
		return
	}
	dc := *st.discardConfirm
	overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
		DialogKey:    fmt.Sprintf("git-discard-dlg-%d", tabID),
		Title:        m.GitDiscardConfirm(filepath.Base(dc.Path)),
		Detail:       m.GitDiscardDetail(),
		Icon:         iconTriangleAlert,
		IconColor:    p.danger,
		CancelKey:    fmt.Sprintf("git-dc-cancel-%d", tabID),
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   fmt.Sprintf("git-dc-ok-%d", tabID),
		ConfirmLabel: m.GitDiscardChange(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.discardConfirm = nil },
		OnConfirm: func() {
			st.discardConfirm = nil
			a.runGitMutation(st, m.GitDiscardChange(), func(ctx context.Context, root string) error {
				return gitutil.Discard(ctx, root, dc)
			}, nil)
		},
	})
}

func (a *app) buildGitDeleteBranchConfirmDialog(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	if st.deleteBranchConfirm == "" {
		return
	}
	branch := st.deleteBranchConfirm
	overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
		DialogKey:    fmt.Sprintf("git-del-branch-dlg-%d", tabID),
		Title:        m.GitBranchesDeleteConfirm(branch),
		Detail:       m.GitBranchesDeleteDetail(),
		Icon:         iconTriangleAlert,
		IconColor:    p.danger,
		CancelKey:    fmt.Sprintf("git-db-cancel-%d", tabID),
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   fmt.Sprintf("git-db-ok-%d", tabID),
		ConfirmLabel: m.CommonDelete(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.deleteBranchConfirm = "" },
		OnConfirm: func() {
			st.deleteBranchConfirm = ""
			a.runGitMutation(st, m.GitBranchesDelete(), func(ctx context.Context, root string) error {
				return gitutil.DeleteBranch(ctx, root, branch)
			}, func() {
				a.loadGitBranches(st, true)
			})
		},
	})
}

func sameGitScope(panelCWD, panelRoot, cwd, root string) bool {
	if cwd != "" && panelCWD != "" && filepath.Clean(panelCWD) == filepath.Clean(cwd) {
		return true
	}
	return root != "" && panelRoot != "" && filepath.Clean(panelRoot) == filepath.Clean(root)
}

func (a *app) cachedGitStatusFor(cwd string) (*gitutil.Status, bool) {
	if cwd == "" {
		return nil, false
	}
	if a.gitStatusPath == cwd && a.gitStatus != nil {
		cp := *a.gitStatus
		return &cp, true
	}
	if e := a.workspaceCache[cwd]; e != nil && e.hasGit {
		cp := e.gitStatus
		return &cp, true
	}
	if st, ok := a.gitStatusCache[cwd]; ok {
		cp := st
		return &cp, true
	}
	return nil, false
}

func (a *app) findVisibleGitPanelForCWD(cwd string) *gitPanelState {
	if !a.panelOpen || cwd == "" {
		return nil
	}
	root := ""
	if st, ok := a.cachedGitStatusFor(cwd); ok && st != nil {
		root = st.Root
	}
	for _, tab := range a.panelTabs {
		if tab != nil && tab.id == a.activePanelTabID && tab.kind == panelGit && tab.git != nil &&
			sameGitScope(tab.git.cwd, tab.git.status.Root, cwd, root) {
			return tab.git
		}
	}
	return nil
}

// populateEnvironmentGitHost 向环境卡片视图填充当前会话的共享 Git 快照、分支缓存与单飞安全回调。
func (a *app) populateEnvironmentGitHost(host *envview.Host, cwd string) {
	cwd = strings.TrimSpace(cwd)
	hasProject := a.currentProject() != nil
	if !hasProject && host.SessionID != "" {
		if s, ok := a.findSession(host.SessionID); ok && strings.TrimSpace(s.ProjectID) != "" {
			hasProject = true
		}
	}
	host.HasProject = hasProject
	host.GitSwitching = a.branchSwitching
	if cwd == "" {
		return
	}
	st, checked := a.cachedGitStatusFor(cwd)
	if !checked && !a.gitStatusBusy {
		a.refreshGitStatusFor(cwd, false)
	}
	if checked && st != nil {
		host.GitRepoChecked, host.GitRepoProblem = true, st.ErrReason
		host.GitIsRepo, host.GitStatus = st.IsRepo && st.ErrReason == "", st
		if st.IsDefaultBranch {
			host.GitDefaultBranch = st.Branch
		}
	}
	if list, ok := a.branchCache[cwd]; ok {
		cp := list
		host.GitBranches = &cp
	} else if e := a.workspaceCache[cwd]; e != nil && e.hasBranch {
		cp := e.branches
		host.GitBranches = &cp
	}
	host.OnRefreshGit = func(dir string) {
		if a.gitStatusBusy && a.gitStatusPath == dir {
			return
		}
		a.refreshGitStatusFor(dir, true)
	}
	host.OnLoadBranches = func(dir string) {
		if a.branchLoadingCWD != dir {
			a.loadBranchesFor(dir)
		}
	}
	host.OnInitGit = a.initEnvGitRepo
	host.OnSwitchBranch = a.switchGitBranch
	host.OnCreateBranch = a.createAndSwitchGitBranch
	host.OnOpenCommitDialog = a.openEnvCommitDialog
	host.OnGitAction = func(dir string, action envview.GitActionKind, _ string) {
		a.runEnvGitQuickAction(dir, action)
	}
}

func (a *app) initEnvGitRepo(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || a.envCard.GitWork.Initializing {
		return
	}
	a.envCard.GitWork.Initializing = true
	update := a.update
	go func() {
		err := gitutil.InitRepo(context.Background(), cwd)
		update(func() {
			a.envCard.GitWork.Initializing = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				return
			}
			a.syncAfterEnvOrPanelGitMutation(cwd)
		})
	}()
}
