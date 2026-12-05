// panel_git_empty.go 渲染 Git 面板空态/仓库异常态、仓库切换弹层及放弃改动/删除分支确认弹窗。
package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGitBrokenRepoEmpty(c *ui.Context, tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
		Key:       fmt.Sprintf("git-broken-%d", tabID),
		Icon:      icons.CircleAlert,
		IconSize:  30,
		IconColor: p.InkFaint,
		Title:     m.GitBrokenRepoTitle(),
		Gap:       10,
		Actions: func() {
			ui.Column(c).Width(280).MaxWidthPercent(100).AlignItems(ui.Center).Gap(12).Children(func() {
				layout.NativeScroll(c, p, fmt.Sprintf("git-problem-scroll-%d", tabID), nil, layout.NativeScrollOptions{
					MaxHeight:     144,
					DisableBounce: true,
					Reduced:       a.ReduceMotion(c),
					TopInset:      4,
					BottomInset:   4,
				}, func() {
					ui.Box(c).FillWidth().Padding(10).Children(func() {
						ui.Text(c, st.ErrText).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(p.InkMuted).Selectable()
					})
				}).Radius(p.RSM).Background(p.Card).Border(1, p.Line)
				kit.ActionButton(c, p, kit.ActionButtonSpec{
					Key:      fmt.Sprintf("git-diagnose-%d", tabID),
					Label:    m.GitDiagnose(),
					Icon:     icons.Sparkles,
					IconSize: 13,
					Tone:     kit.ActionTonePrimary,
					Size:     kit.ActionSizeSM,
					Disabled: st.Busy,
					OnClick: func() {
						a.draftGitPrompt(c, m.GitBrokenRepoPrompt(st.ErrText))
					},
				})
			})
		},
	})
}

func (a *view) buildGitNoRepoEmpty(c *ui.Context, tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	subTitle := ""
	if len(st.SubRepos) > 0 {
		subTitle = m.GitSubReposHint()
	}
	kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
		Key:       fmt.Sprintf("git-notrepo-%d", tabID),
		Icon:      icons.GitBranch,
		IconSize:  30,
		IconColor: p.InkFaint,
		Title:     m.GitNoRepoTitle(),
		Subtitle:  subTitle,
		SubColor:  p.InkFaint,
		SubSize:   12,
		Gap:       10,
		Actions: func() {
			ui.Column(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				if len(st.SubRepos) > 0 {
					ui.Text(c, m.GitSubReposTitle()).FontSize(11.5).FontWeight(500).TextColor(p.InkMuted)
					ui.Column(c).MaxWidth(280).FillWidth().Gap(4).Children(func() {
						for _, repoDir := range st.SubRepos {
							targetDir := repoDir
							rel := targetDir
							if r, rerr := filepath.Rel(st.Cwd, targetDir); rerr == nil && r != "" {
								rel = r
							}
							btn := ui.ButtonBase(c.Key("git-subrepo-"+targetDir)).FillWidth().Height(28).Padding(0, 8).
								Radius(p.RSM).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).
								Cursor(ui.CursorPointer).Label(rel).Tooltip(kit.ShortenHomePath(targetDir))
							if btn.Hovered() {
								btn.Background(p.CardHover)
							}
							p.Hover(btn).Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Icon(c, icons.GitBranch).Size(12.5, 12.5).TextColor(p.InkMuted).Shrink(0)
									ui.Text(c, rel).FontSize(12).TextColor(p.Ink).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
								})
							})
							btn.OnClick(func() { a.switchGitPanelCWD(st, targetDir) })
						}
					})
				}
				ui.Row(c).Wrap().Center().Gap(8).Children(func() {
					kit.ActionButton(c, p, kit.ActionButtonSpec{
						Key:      fmt.Sprintf("git-init-%d", tabID),
						Label:    m.GitInitRepo(),
						Icon:     icons.GitBranch,
						IconSize: 13,
						Tone:     kit.ActionTonePrimary,
						Size:     kit.ActionSizeSM,
						Disabled: st.Busy,
						OnClick:  func() { a.initGitRepoInPanel(st) },
					})
					kit.ActionButton(c, p, kit.ActionButtonSpec{
						Key:      fmt.Sprintf("git-let-agent-%d", tabID),
						Label:    m.GitLetAgent(),
						Icon:     icons.Sparkles,
						IconSize: 13,
						Tone:     kit.ActionToneOutline,
						Size:     kit.ActionSizeSM,
						Disabled: st.Busy,
						OnClick: func() {
							a.draftGitPrompt(c, m.GitNoRepoPrompt(st.Cwd))
						},
					})
				})
			})
		},
	})
}

type gitRepoPickerEntry struct {
	Path       string
	Label      string
	Branch     string
	IsWorktree bool
}

func gitRepoPickerEntries(st *state.GitPanelState, baseCWD string) []gitRepoPickerEntry {
	if st == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []gitRepoPickerEntry
	for _, wt := range st.Worktrees {
		clean := filepath.Clean(wt.Path)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		label := strings.TrimSpace(wt.Label)
		if label == "" {
			label = filepath.Base(clean)
		}
		out = append(out, gitRepoPickerEntry{Path: clean, Label: label, Branch: wt.Branch, IsWorktree: wt.IsWorktree})
	}
	if len(st.SubRepos) > 1 {
		for _, repoDir := range st.SubRepos {
			clean := filepath.Clean(repoDir)
			if clean == "" || seen[clean] {
				continue
			}
			seen[clean] = true
			label := filepath.Base(clean)
			if baseCWD != "" {
				if rel, err := filepath.Rel(baseCWD, clean); err == nil && rel != "" && !strings.HasPrefix(rel, "..") {
					label = filepath.ToSlash(rel)
				}
			}
			out = append(out, gitRepoPickerEntry{Path: clean, Label: label})
		}
	}
	return out
}

func (a *view) buildGitRepoPickerPopover(c *ui.Context, tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	if !st.RepoMenuOpen || (len(st.Worktrees) <= 1 && len(st.SubRepos) <= 1) {
		return
	}
	entries := gitRepoPickerEntries(st, a.CurrentSessionCWD())
	if len(entries) <= 1 {
		return
	}
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          fmt.Sprintf("git-repo-menu-%d", tabID),
		AnchorHandle: st.RepoMenuAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        overlay.PopoverWidthWide,
		MaxHeight:    overlay.PopoverMaxHeight,
		Label:        m.GitRepoSwitch(),
		OnClose:      func() { st.RepoMenuOpen = false },
		Body: func(ui.Element) {
			for i, ent := range entries {
				entry := ent
				ic := icons.Folder
				if entry.IsWorktree {
					ic = icons.GitBranchPlus
				}
				selected := sameGitScope(st.Cwd, st.Status.Root, entry.Path, entry.Path)
				sub := entry.Branch
				if sub == "" && entry.IsWorktree {
					sub = m.GitSyncDetached()
				}
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      fmt.Sprintf("git-wt-%d-%d", tabID, i),
					Title:    entry.Label,
					Subtitle: sub,
					Tooltip:  entry.Path,
					Icon:     ic,
					IconSize: 13,
					Selected: selected,
					OnClick: func() {
						st.RepoMenuOpen = false
						if !selected {
							a.switchGitPanelCWD(st, entry.Path)
						}
					},
				})
			}
		},
	})
}

func (a *view) buildGitDiscardConfirmDialog(c *ui.Context, tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	if st.DiscardConfirm == nil {
		return
	}
	dc := *st.DiscardConfirm
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		DialogKey:    fmt.Sprintf("git-discard-dlg-%d", tabID),
		Title:        m.GitDiscardConfirm(filepath.Base(dc.Path)),
		Detail:       m.GitDiscardDetail(),
		Icon:         icons.TriangleAlert,
		IconColor:    p.Danger,
		CancelKey:    fmt.Sprintf("git-dc-cancel-%d", tabID),
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   fmt.Sprintf("git-dc-ok-%d", tabID),
		ConfirmLabel: m.GitDiscardChange(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.DiscardConfirm = nil },
		OnConfirm: func() {
			st.DiscardConfirm = nil
			a.runGitMutation(st, m.GitDiscardChange(), func(ctx context.Context, root string) error {
				return gitutil.Discard(ctx, root, dc)
			}, nil)
		},
	})
}

func (a *view) buildGitDeleteBranchConfirmDialog(c *ui.Context, tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	if st.DeleteBranchConfirm == "" {
		return
	}
	branch := st.DeleteBranchConfirm
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		DialogKey:    fmt.Sprintf("git-del-branch-dlg-%d", tabID),
		Title:        m.GitBranchesDeleteConfirm(branch),
		Detail:       m.GitBranchesDeleteDetail(),
		Icon:         icons.TriangleAlert,
		IconColor:    p.Danger,
		CancelKey:    fmt.Sprintf("git-db-cancel-%d", tabID),
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   fmt.Sprintf("git-db-ok-%d", tabID),
		ConfirmLabel: m.CommonDelete(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.DeleteBranchConfirm = "" },
		OnConfirm: func() {
			st.DeleteBranchConfirm = ""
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

func (a *view) cachedGitStatusFor(cwd string) (*gitutil.Status, bool) {
	if cwd == "" {
		return nil, false
	}
	if a.Workspace.GitStatusPath == cwd && a.Workspace.GitStatus != nil {
		cp := *a.Workspace.GitStatus
		return &cp, true
	}
	if e := a.Workspace.WorkspaceCache[cwd]; e != nil && e.HasGit {
		cp := e.GitStatus
		return &cp, true
	}
	if st, ok := a.Workspace.GitStatusCache[cwd]; ok {
		cp := st
		return &cp, true
	}
	return nil, false
}

func (a *view) findVisibleGitPanelForCWD(cwd string) *state.GitPanelState {
	if !a.Panels.PanelOpen || cwd == "" {
		return nil
	}
	root := ""
	if st, ok := a.cachedGitStatusFor(cwd); ok && st != nil {
		root = st.Root
	}
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Id == a.Panels.ActivePanelTabID && tab.Kind == state.PanelGit && tab.Git != nil &&
			sameGitScope(tab.Git.Cwd, tab.Git.Status.Root, cwd, root) {
			return tab.Git
		}
	}
	return nil
}

// populateEnvironmentGitHost 向环境卡片视图填充当前会话的共享 Git 快照、分支缓存与单飞安全回调。
func (a *view) populateEnvironmentGitHost(host *envview.Host, cwd string) {
	cwd = strings.TrimSpace(cwd)
	hasProject := a.CurrentProject() != nil
	if !hasProject && host.SessionID != "" {
		if s, ok := a.FindSession(host.SessionID); ok && strings.TrimSpace(s.ProjectID) != "" {
			hasProject = true
		}
	}
	host.HasProject = hasProject
	host.GitSwitching = a.Workspace.BranchSwitching
	if cwd == "" {
		return
	}
	st, checked := a.cachedGitStatusFor(cwd)
	if !checked && !a.Workspace.GitStatusBusy {
		a.host.RefreshGitStatusFor(cwd, false)
	}
	if checked && st != nil {
		host.GitRepoChecked, host.GitRepoProblem = true, st.ErrReason
		host.GitIsRepo, host.GitStatus = st.IsRepo && st.ErrReason == "", st
		if st.IsDefaultBranch {
			host.GitDefaultBranch = st.Branch
		}
	}
	if list, ok := a.Workspace.BranchCache[cwd]; ok {
		cp := list
		host.GitBranches = &cp
	} else if e := a.Workspace.WorkspaceCache[cwd]; e != nil && e.HasBranch {
		cp := e.Branches
		host.GitBranches = &cp
	}
	host.OnRefreshGit = func(dir string) {
		if a.Workspace.GitStatusBusy && a.Workspace.GitStatusPath == dir {
			return
		}
		a.host.RefreshGitStatusFor(dir, true)
	}
	host.OnLoadBranches = func(dir string) {
		if a.Workspace.BranchLoadingCWD != dir {
			a.host.LoadBranchesFor(dir)
		}
	}
	host.OnInitGit = a.initEnvGitRepo
	host.OnSwitchBranch = a.host.SwitchGitBranch
	host.OnCreateBranch = a.host.CreateAndSwitchGitBranch
	host.OnOpenCommitDialog = a.openEnvCommitDialog
	host.OnGitAction = func(dir string, action envview.GitActionKind, _ string) {
		a.runEnvGitQuickAction(dir, action)
	}
}

func (a *view) initEnvGitRepo(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || a.Overlays.EnvCard.GitWork.Initializing {
		return
	}
	a.Overlays.EnvCard.GitWork.Initializing = true
	update := a.RT.Dispatch
	go func() {
		err := gitutil.InitRepo(context.Background(), cwd)
		update(func() {
			a.Overlays.EnvCard.GitWork.Initializing = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				return
			}
			a.syncAfterEnvOrPanelGitMutation(cwd)
		})
	}()
}
