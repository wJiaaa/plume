// panel_git_empty.go 渲染 Git 面板空态/仓库异常态、仓库切换弹层及放弃改动/删除分支确认弹窗。
package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	uiaction "plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGitBrokenRepoEmpty(tabID int, st *TabState) {
	pal := theme.Reader()
	panelRev := a.app.PanelSignals().GitRev
	feedback.EmptyState(feedback.EmptySpec{
		Key:      fmt.Sprintf("git-broken-%d", tabID),
		Icon:     icons.CircleAlert,
		IconSize: 30,
		Title:    locales.GitBrokenRepoTitle,
		Gap:      10,
		Actions: func() {
			ui.Column().Style(s.Width(280), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(12)).Children(func() {
				layout.NativeScroll(fmt.Sprintf("git-problem-scroll-%d", tabID), nil, layout.NativeScrollOptions{
					MaxHeight: 144, DisableBounce: true, TopInset: 4, BottomInset: func() float32 { return 4 },
				}, func() {
					ui.Box().Style(s.Width(s.Fill), s.Padding(10)).Children(func() {
						ui.Text(watchRev(panelRev, func() string { return st.ErrText })).Style(
							s.Font("monospace"), s.FontSize(12), s.LineHeight(1.5),
							s.TextColor(s.Palette.TextMuted),
						).Selectable()
					})
				}).Style(s.BorderWidth(1), theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.Line))
				}))
				uiaction.Button(uiaction.ButtonSpec{
					Key:      fmt.Sprintf("git-diagnose-%d", tabID),
					Label:    locales.GitDiagnose,
					Icon:     icons.Sparkles,
					IconSize: 13,
					Tone:     uiaction.TonePrimary,
					Size:     uiaction.SizeSM,
					Disabled: a.gitBusyReader(st),
					OnClick:  func() { a.draftGitPrompt(locales.GitBrokenRepoPrompt(st.ErrText)) },
				})
			})
		},
	})
}

func (a *view) buildGitNoRepoEmpty(tabID int, st *TabState) {
	pal := theme.Reader()
	busyFn := a.gitBusyReader(st)
	var subTitle func() string
	if len(st.SubRepos) > 0 {
		subTitle = locales.GitSubReposHint
	}
	feedback.EmptyState(feedback.EmptySpec{
		Key:      fmt.Sprintf("git-notrepo-%d", tabID),
		Icon:     icons.GitBranch,
		IconSize: 30,
		Title:    locales.GitNoRepoTitle,
		Subtitle: subTitle,
		SubSize:  12,
		Gap:      10,
		Actions: func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				if len(st.SubRepos) > 0 {
					ui.Text(locales.GitSubReposTitle).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(s.Palette.TextMuted))
					ui.Column().Style(s.MaxWidth(280), s.Width(s.Fill), s.Gap(4)).Children(func() {
						for _, repoDir := range st.SubRepos {
							targetDir, rel := repoDir, repoDir
							if r, rerr := filepath.Rel(st.Cwd, targetDir); rerr == nil && r != "" {
								rel = r
							}
							shortPath := display.ShortPath(targetDir, 0)
							uiaction.RowSurface(primitive.ClickableBoxSpec{
								Key:     "git-subrepo-" + targetDir,
								Label:   func() string { return rel },
								Tooltip: func() string { return shortPath },
								Tone:    primitive.ToneBare,
								Radius:  primitive.RadiusSM,
								Height:  28,
								Padding: s.Padding(0, 8),
								ExtraStyle: []s.Attr{
									s.BorderWidth(1),
									theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
										return s.Of(
											s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft),
											s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating),
										)
									}),
								},
								OnClick: func() {
									a.switchGitPanelCWD(st, targetDir)
									a.notifyPersistNeeded(tabID)
								},
								Children: func(primitive.InteractiveState) {
									ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
										ui.Icon(icons.GitBranch).Style(
											s.Width(12.5), s.Height(12.5), s.NoShrink(true),
											s.TextColor(s.Palette.TextMuted),
										)
										ui.Text(rel).Style(
											s.FontSize(12),
											s.TextColor(s.Palette.Text),
											s.SingleLine(true), s.Grow(1), s.MinWidth(0),
										).TruncateMiddle()
									})
								},
							})
						}
					})
				}
				ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					uiaction.Button(uiaction.ButtonSpec{
						Key:      fmt.Sprintf("git-init-%d", tabID),
						Label:    locales.GitInitRepo,
						Icon:     icons.GitBranch,
						IconSize: 13,
						Tone:     uiaction.TonePrimary,
						Size:     uiaction.SizeSM,
						Disabled: busyFn,
						OnClick:  func() { a.initGitRepoInPanel(st) },
					})
					uiaction.Button(uiaction.ButtonSpec{
						Key:      fmt.Sprintf("git-let-agent-%d", tabID),
						Label:    locales.GitLetAgent,
						Icon:     icons.Sparkles,
						IconSize: 13,
						Tone:     uiaction.ToneOutline,
						Size:     uiaction.SizeSM,
						Disabled: busyFn,
						OnClick:  func() { a.draftGitPrompt(locales.GitNoRepoPrompt(st.Cwd)) },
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

func gitRepoPickerEntries(st *TabState, baseCWD string) []gitRepoPickerEntry {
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

func (a *view) buildGitRepoPickerPopover(tabID int, st *TabState) {
	overlay.PopoverHost(func() bool {
		_ = a.app.PanelSignals().WatchPanelModal()
		_ = a.app.PanelSignals().WatchGit()
		return st.RepoMenuOpen && (len(st.Worktrees) > 1 || len(st.SubRepos) > 1)
	}, func() {
		entries := gitRepoPickerEntries(st, ui.Untrack(a.app.PanelSessionCWD))
		if len(entries) <= 1 {
			return
		}
		overlay.Popover(overlay.PopoverSpec{
			Key:       fmt.Sprintf("git-repo-menu-%d", tabID),
			Anchor:    st.RepoMenuAnchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			Width:     overlay.PopoverWidthWide,
			MaxHeight: overlay.PopoverMaxHeight,
			Label:     locales.GitRepoSwitch,
			OnClose:   a.onOverlayAction(func() { st.RepoMenuOpen = false }),
			Body: func(ui.Element) {
				for i, ent := range entries {
					entry := ent
					ic := icons.Folder
					if entry.IsWorktree {
						ic = icons.GitBranchPlus
					}
					selected := sameGitScope(st.Cwd, st.Status.Root, entry.Path, entry.Path)
					var subFn func() string
					if entry.Branch != "" {
						branch := entry.Branch
						subFn = func() string { return branch }
					} else if entry.IsWorktree {
						subFn = locales.GitSyncDetached
					}
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:      fmt.Sprintf("git-wt-%d-%d", tabID, i),
						Title:    func() string { return entry.Label },
						Subtitle: subFn,
						Tooltip:  func() string { return entry.Path },
						Icon:     ic,
						IconSize: 13,
						Selected: func() bool { return selected },
						OnClick: func() {
							st.RepoMenuOpen = false
							a.app.PanelSignals().BumpPanelModal()
							if !selected {
								a.switchGitPanelCWD(st, entry.Path)
								a.notifyPersistNeeded(tabID)
							}
						},
					})
				}
			},
		})
	})
}

func (a *view) buildGitDiscardConfirmDialog(tabID int, st *TabState) {
	ui.Show(a.watchOverlayBool(func() bool { return st.DiscardConfirm != nil }), func() {
		if st.DiscardConfirm == nil {
			return
		}
		dc := *st.DiscardConfirm
		baseName := filepath.Base(dc.Path)
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:    fmt.Sprintf("git-discard-dlg-%d", tabID),
			Title:        func() string { return locales.GitDiscardConfirm(baseName) },
			Detail:       locales.GitDiscardDetail,
			Icon:         icons.TriangleAlert,
			CancelKey:    fmt.Sprintf("git-dc-cancel-%d", tabID),
			CancelLabel:  locales.CommonCancel,
			ConfirmKey:   fmt.Sprintf("git-dc-ok-%d", tabID),
			ConfirmLabel: locales.GitDiscardChange,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     a.onOverlayAction(func() { st.DiscardConfirm = nil }),
			OnConfirm: func() {
				st.DiscardConfirm = nil
				a.app.PanelSignals().BumpPanelModal()
				repoRoot := st.Status.Root
				a.runGitMutation(st, locales.GitDiscardChange(), func(ctx context.Context, root string) error {
					return gitutil.Discard(ctx, root, dc)
				}, func() {
					a.syncCommentsAfterDiscard(repoRoot, dc.Path)
				})
			},
		})
	})
}

func (a *view) buildGitDeleteBranchConfirmDialog(tabID int, st *TabState) {
	ui.Show(a.watchOverlayBool(func() bool { return st.DeleteBranchConfirm != "" }), func() {
		branch := st.DeleteBranchConfirm
		if branch == "" {
			return
		}
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			DialogKey:    fmt.Sprintf("git-del-branch-dlg-%d", tabID),
			Title:        func() string { return locales.GitBranchesDeleteConfirm(branch) },
			Detail:       locales.GitBranchesDeleteDetail,
			Icon:         icons.TriangleAlert,
			CancelKey:    fmt.Sprintf("git-db-cancel-%d", tabID),
			CancelLabel:  locales.CommonCancel,
			ConfirmKey:   fmt.Sprintf("git-db-ok-%d", tabID),
			ConfirmLabel: locales.CommonDelete,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     a.onOverlayAction(func() { st.DeleteBranchConfirm = "" }),
			OnConfirm: func() {
				st.DeleteBranchConfirm = ""
				a.app.PanelSignals().BumpPanelModal()
				a.runGitMutation(st, locales.GitBranchesDelete(), func(ctx context.Context, root string) error {
					return gitutil.DeleteBranch(ctx, root, branch)
				}, func() { a.loadGitBranches(st, true) })
			},
		})
	})
}

func (a *view) cachedGitStatusFor(cwd string) (*gitutil.Status, bool) {
	if st, ok := a.app.GitStatusFor(cwd); ok {
		return &st, true
	}
	return nil, false
}

func (a *view) findVisibleGitPanelForCWD(cwd string) *TabState {
	if cwd == "" || a.host == nil || len(a.host.tabs) == 0 {
		return nil
	}
	root := ""
	if st, ok := a.cachedGitStatusFor(cwd); ok && st != nil {
		root = st.Root
	}
	if a.host.VisibleTabIDs != nil {
		for _, id := range a.host.VisibleTabIDs() {
			if st := a.host.tabState(id); st != nil && sameGitScope(st.Cwd, st.Status.Root, cwd, root) {
				return st
			}
		}
		return nil
	}
	for _, id := range a.host.sortedTabIDs() {
		if st := a.host.tabs[id]; st != nil && st.Visible && sameGitScope(st.Cwd, st.Status.Root, cwd, root) {
			return st
		}
	}
	return nil
}

// populateEnvironmentGitHost 向环境卡片视图填充当前会话的共享 Git 快照、分支缓存与单飞安全回调。
func (a *view) populateEnvironmentGitHost(host *envview.Host, cwd string) {
	cwd = strings.TrimSpace(cwd)
	hasProject := a.app.PanelProject() != nil
	if !hasProject && host.SessionID != "" {
		if ses, ok := a.app.FindSession(host.SessionID); ok && strings.TrimSpace(ses.ProjectID) != "" {
			hasProject = true
		}
	}
	host.HasProject = hasProject
	host.GitSwitching = a.app.Workspace.BranchSwitching
	if cwd == "" {
		return
	}
	st, checked := a.cachedGitStatusFor(cwd)
	if !checked && !a.app.GitStatusBusyFor(cwd) && a.host.RefreshGitStatusFor != nil {
		a.host.RefreshGitStatusFor(cwd, false)
	}
	if checked && st != nil {
		host.GitRepoChecked, host.GitRepoProblem = true, st.ErrReason
		host.GitIsRepo, host.GitStatus = st.IsRepo && st.ErrReason == "", st
		if st.IsDefaultBranch {
			host.GitDefaultBranch = st.Branch
		}
	}
	readBranches := func() *gitutil.BranchList {
		if list, ok := a.app.BranchesFor(cwd); ok {
			return &list
		}
		return nil
	}
	host.GitBranches = func() *gitutil.BranchList {
		_ = a.app.Workspace.WatchBranchMenuRev()
		_ = a.app.Workspace.WatchWorkspaceRev()
		_ = a.app.PanelSignals().WatchPanelModal()
		_ = a.app.PanelSignals().WatchGit()
		return readBranches()
	}
	host.OnRefreshGit = func(dir string) {
		if a.app.GitStatusBusyFor(dir) {
			return
		}
		if a.host.RefreshGitStatusFor != nil {
			a.host.RefreshGitStatusFor(dir, true)
		}
	}
	host.OnLoadBranches = func(dir string) {
		if !a.app.BranchLoadingFor(dir) && a.host.LoadBranchesFor != nil {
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
	win := a.app.CurrentWindow()
	if cwd == "" || win.EnvCard.GitWork.Initializing {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	win.EnvCard.GitWork.Initializing = true
	win.EnvCard.Touch()
	a.app.PanelSignals().BumpPanelModal()
	lifeCtx := a.appLifeCtx()
	go func() {
		err := gitutil.InitRepo(lifeCtx, cwd)
		update(func() {
			win.EnvCard.GitWork.Initializing = false
			if err != nil {
				a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				win.EnvCard.Touch()
				a.app.PanelSignals().BumpPanelModal()
				return
			}
			win.EnvCard.Touch()
			a.syncAfterEnvOrPanelGitMutation(cwd)
		})
	}()
}

type commitGenTier string

const (
	commitGenTierDirect      commitGenTier = "direct"
	commitGenTierOneshot     commitGenTier = "oneshot"
	commitGenTierUnavailable commitGenTier = "unavailable"
)

type commitGenPlan struct {
	tier            commitGenTier
	modelCfg        pane.ComposerModel
	directModel     agent.Model
	pricing         *llm.ModelPricing
	unavailableKind string
	engineName      string
}

func (p commitGenPlan) canGenerate() bool { return p.tier != commitGenTierUnavailable && p.tier != "" }

func (p commitGenPlan) reasonText() string {
	switch p.unavailableKind {
	case "no_oneshot":
		return locales.GitCommitGenNoOneshot(p.engineName)
	case "no_bridge":
		return locales.GitCommitGenNoBridge()
	default:
		return locales.GitCommitGenNoModel()
	}
}
