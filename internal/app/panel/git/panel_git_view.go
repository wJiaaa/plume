// panel_git_view.go 渲染 Git 面板主框架、可选仓库切换条、34px 同步操作行与三视图导航栏。
package git

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGitPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	st := tab.Git
	if st == nil {
		return
	}
	st.EnsureMaps()

	if strings.TrimSpace(st.Cwd) == "" {
		return
	}
	if st.BrokenRepo && st.ErrText != "" {
		a.buildGitBrokenRepoEmpty(c, tab.Id, st, p, m)
		return
	}

	if !st.Loading && !st.Status.IsRepo {
		a.buildGitNoRepoEmpty(c, tab.Id, st, p, m)
		return
	}

	var staged, unstaged []gitutil.FileChange
	for _, ch := range st.Status.Changes {
		if ch.Staged {
			staged = append(staged, ch)
		}
		if ch.Unstaged {
			unstaged = append(unstaged, ch)
		}
	}
	plan := ComputeGitSyncPlan(st.Status, m)

	ui.Column(c.Key(fmt.Sprintf("git-pane-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Background(p.Shell).Children(func() {
		a.buildGitHeader(c, tab.Id, st, plan, len(staged), len(unstaged), p, m)

		if st.RiskyRepoKind != gitutil.RiskyRepoNone {
			warnMsg := m.GitP8RiskyHomeRepo()
			if st.RiskyRepoKind == gitutil.RiskyRepoDotfiles {
				warnMsg = m.GitP8RiskyDotfilesRepo()
			}
			ui.Row(c.Key(fmt.Sprintf("git-risky-banner-%d", tab.Id))).Shrink(0).FillWidth().
				Padding(6, 12).Gap(6).AlignItems(ui.Center).Background(p.Warning.Alpha(0.10)).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Warning.Alpha(0.28)).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(13, 13).TextColor(p.Warning).Shrink(0)
				ui.Text(c, warnMsg).FontSize(11.5).LineHeight(1.4).TextColor(p.Warning).Grow(1).MinWidth(0)
			})
		}

		if st.ErrText != "" {
			ui.Row(c).Shrink(0).FillWidth().Padding(6, 12).Background(p.Danger.Alpha(0.10)).
				BorderWidth(0, 0, 1, 0).BorderColor(p.Danger.Alpha(0.24)).Children(func() {
				ui.Text(c, st.ErrText).FontSize(12).TextColor(p.Danger).Grow(1).MinWidth(0)
			})
		}

		switch st.View {
		case state.GitViewHistory:
			a.buildGitHistoryView(c, tab, st, p)
		case state.GitViewBranches:
			a.buildGitBranchesView(c, tab, st, p)
		default:
			a.buildGitChangesView(c, tab, st, staged, unstaged, plan, p)
		}
	})

	a.buildGitRepoPickerPopover(c, tab.Id, st, p, m)
	a.buildGitDiscardConfirmDialog(c, tab.Id, st, p, m)
	a.buildGitDeleteBranchConfirmDialog(c, tab.Id, st, p, m)
	a.buildGitCommitDialog(c, tab.Id, st, staged, unstaged, plan, p)
}

// buildGitHeader 渲染对齐 Electron .git-header 的三段式头部：可选仓库切换条 + 34px 同步行 + 视图切换排。
func (a *view) buildGitHeader(c *ui.Context, tabID int, st *state.GitPanelState, plan GitSyncPlan, stagedCount, unstagedCount int, p theme.Palette, m locales.Messages) {
	changeCount := stagedCount + unstagedCount
	reduced := a.ReduceMotion(c)

	ui.Column(c.Key(fmt.Sprintf("git-header-%d", tabID))).Shrink(0).FillWidth().Background(p.Shell).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		if len(st.Worktrees) > 1 || len(st.SubRepos) > 1 {
			a.buildGitRepoPickerBar(c, tabID, st, reduced, p, m)
		}

		// 34px 同步行：分支名 + 上游状态 + 拉取 / 提交与推送 / 刷新（获取）
		syncRow := ui.Row(c.Key(fmt.Sprintf("git-sync-row-%d", tabID))).Shrink(0).FillWidth().Height(34).
			Padding(0, 10, 0, 12).Gap(6).AlignItems(ui.Center)
		syncW := syncRow.Bounds().W
		roomForWords := syncW == 0 || syncW >= 260
		syncRow.Children(func() {
			ui.Icon(c, icons.GitBranch).Size(12.5, 12.5).TextColor(p.InkFaint).Shrink(0)
			branchText := plan.Branch
			if st.Loading && branchText == "—" {
				branchText = m.CommonLoading()
			}
			ui.Text(c, branchText).FontSize(13).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(0)
			if plan.Detail != "" {
				ui.Text(c, plan.Detail).FontSize(12.5).TextColor(p.InkFaint).Padding(0, 0, 0, 4).
					SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Spacer(c).MinWidth(4)

			if st.View == state.GitViewChanges {
				pullRunning := st.SyncKind == "pull"
				pullDisabled := plan.Pull.Disabled || st.Busy || (st.SyncKind != "" && !pullRunning)
				a.buildGitSyncControl(c, fmt.Sprintf("git-sync-pull-%d", tabID), icons.ArrowDownToLine, m.GitPull(),
					plan.Pull, pullRunning, true, pullDisabled, roomForWords, p, m, func() {
						a.runGitRemoteSync(st, "pull", m.GitPull(), gitutil.Pull)
					})

				pushWord := m.GitPush()
				if plan.NeverPublished {
					pushWord = m.GitPublish()
				}
				pushState := plan.Push
				if changeCount > 0 && !plan.CanPush {
					pushState.Tip = m.GitOpenCommitDialog()
				}
				pushRunning := st.SyncKind == "push" || st.CommitAction != ""
				pushDisabled := (st.Busy && st.CommitAction == "") || (st.SyncKind != "" && st.SyncKind != "push")
				a.buildGitSyncControl(c, fmt.Sprintf("git-sync-push-%d", tabID), icons.ArrowUpFromLine, pushWord,
					pushState, pushRunning, st.SyncKind == "push", pushDisabled, roomForWords, p, m, func() {
						if st.SyncKind == "push" {
							a.cancelGitRemoteSync(st)
							return
						}
						a.openGitCommitDialog(st, stagedCount, unstagedCount)
					})
			}

			fetchRunning := st.SyncKind == "fetch"
			silentRunning := !fetchRunning && st.SilentFetching
			fetchTip := m.GitRefreshRemote()
			fetchIcon := icons.RefreshCw
			if fetchRunning {
				fetchTip = m.GitCancelRefresh()
				fetchIcon = icons.Close
			} else if silentRunning {
				fetchTip = m.GitP8CancelSilentFetch()
				fetchIcon = icons.Close
			}
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("git-refresh-%d", tabID),
				Icon:       fetchIcon,
				Label:      fetchTip,
				Tooltip:    fetchTip,
				Size:       22,
				IconSize:   12,
				Radius:     p.RBtn,
				Active:     fetchRunning || silentRunning,
				Disabled:   st.Busy || (st.SyncKind != "" && !fetchRunning),
				ShrinkZero: true,
				OnClick: func() {
					if silentRunning {
						a.cancelSilentGitFetch(st)
						return
					}
					a.runGitRemoteSync(st, "fetch", m.GitRefreshLabel(), gitutil.Fetch)
				},
			})
		})

		a.buildGitViewNav(c, tabID, st, changeCount, p, m)
	})
}

func (a *view) buildGitViewNav(c *ui.Context, tabID int, st *state.GitPanelState, changeCount int, p theme.Palette, m locales.Messages) {
	navRow := ui.Row(c.Key(fmt.Sprintf("git-views-%d", tabID))).Shrink(0).FillWidth().
		Padding(0, 12, 8, 10).Gap(2).AlignItems(ui.Center)
	navW := navRow.Bounds().W
	narrowNav := navW > 0 && navW < 330
	type navEntry struct {
		id    state.GitPanelView
		key   string
		label string
		icon  *ui.SVG
		count int
	}
	entries := []navEntry{
		{id: state.GitViewChanges, key: "changes", label: m.GitViewChanges(), icon: icons.GitCompare, count: changeCount},
		{id: state.GitViewHistory, key: "history", label: m.GitViewHistory(), icon: icons.GitCommit},
		{id: state.GitViewBranches, key: "branches", label: m.GitViewBranches(), icon: icons.GitBranch},
	}
	navRow.Children(func() {
		for _, ent := range entries {
			item := ent
			active := st.View == item.id
			onSelect := func() {
				st.View = item.id
				if item.id == state.GitViewHistory {
					a.loadGitHistory(st, false)
				} else if item.id == state.GitViewBranches {
					a.loadGitBranches(st, false)
				}
			}
			if narrowNav {
				tip := item.label
				if item.count > 0 {
					tip = fmt.Sprintf("%s (%d)", item.label, item.count)
				}
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:        fmt.Sprintf("git-nav-%s-%d", item.key, tabID),
					Icon:       item.icon,
					Label:      item.label,
					Tooltip:    tip,
					Size:       26,
					IconSize:   13,
					Radius:     p.RBtn,
					Active:     active,
					Badge:      item.count,
					ShrinkZero: true,
					OnClick:    onSelect,
				})
				continue
			}
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("git-nav-%s-%d", item.key, tabID))).
				Height(26).Padding(0, 10).Radius(p.RBtn).Center().
				Cursor(ui.CursorPointer).Label(item.label).Shrink(0)
			bg := ui.Transparent
			fg := p.InkMuted
			if active {
				bg = p.CardHover
				fg = p.Ink
			} else if btn.Pressed() {
				bg = p.Elevated
				fg = p.Ink
			} else if btn.Hovered() {
				bg = p.CardHover
				fg = p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, item.icon).Size(12.5, 12.5).TextColor(fg).Shrink(0)
					ui.Text(c, item.label).FontSize(13).TextColor(fg).SingleLine()
					if item.count > 0 {
						ui.Text(c, fmt.Sprintf("%d", item.count)).FontSize(12).FontFeatures("tnum").
							TextColor(p.InkFaint).SingleLine()
					}
				})
			})
			btn.OnClick(onSelect)
		}
	})
}

func (a *view) buildGitSyncControl(c *ui.Context, key string, icon *ui.SVG, word string, state GitSyncButton, running, cancellable, disabled, roomForWords bool, p theme.Palette, m locales.Messages, onClick func()) {
	tip := state.Tip
	if running && cancellable {
		tip = m.GitCancelAction(word)
	}
	if !roomForWords || !state.Emphasis || running {
		ic := icon
		if running && cancellable {
			ic = icons.Close
		}
		badge := 0
		if !running && state.HasCount {
			badge = state.Count
		}
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        key,
			Icon:       ic,
			Label:      tip,
			Tooltip:    tip,
			Size:       22,
			IconSize:   12,
			Radius:     p.RBtn,
			Active:     running,
			Emphasis:   state.Emphasis,
			Badge:      badge,
			Disabled:   disabled,
			ShrinkZero: true,
			OnClick:    onClick,
		})
		return
	}

	text := word
	if state.HasCount {
		text = fmt.Sprintf("%s %d", word, state.Count)
	}
	btn := ui.ButtonBase(c.Key(key)).Height(22).Padding(0, 6).Radius(p.RBtn).
		Center().Label(tip).Tooltip(tip).Disabled(disabled).Shrink(0)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	} else {
		btn.Opacity(0.40)
	}
	bg := ui.Transparent
	if !disabled {
		if btn.Pressed() {
			bg = p.Elevated
		} else if btn.Hovered() {
			bg = p.CardHover
		}
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, icon).Size(12, 12).TextColor(p.Ink).Shrink(0)
			ui.Text(c, text).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.Ink).SingleLine()
		})
	})
	if !disabled {
		btn.OnClick(onClick)
	}
}

func (a *view) buildGitRepoPickerBar(c *ui.Context, tabID int, st *state.GitPanelState, reduced bool, p theme.Palette, m locales.Messages) {
	entries := gitRepoPickerEntries(st, a.CurrentSessionCWD())
	if len(entries) <= 1 {
		return
	}
	cur := entries[0]
	for _, ent := range entries {
		if sameGitScope(st.Cwd, st.Status.Root, ent.Path, ent.Path) {
			cur = ent
			break
		}
	}
	ic := icons.Folder
	if cur.IsWorktree {
		ic = icons.GitBranchPlus
	}
	bar := ui.ButtonBase(c.Key(fmt.Sprintf("git-repo-picker-%d", tabID))).Shrink(0).FillWidth().Height(32).
		Padding(0, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Cursor(ui.CursorPointer).
		Label(m.GitRepoSwitch()).Expanded(st.RepoMenuOpen).Bind(&st.RepoMenuAnchor)
	bg := ui.Transparent
	if st.RepoMenuOpen || bar.Hovered() {
		bg = p.CardHover
	}
	p.Hover(bar.Background(bg))
	bar.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, ic).Size(12.5, 12.5).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, cur.Label).FontSize(13).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, fmt.Sprintf("%d", len(entries))).FontSize(12).FontFeatures("tnum").
				TextColor(p.InkFaint).Shrink(0)
			anim.RotatingChevron(c, st.RepoMenuOpen, 12, p.InkFaint, 0, reduced)
		})
	})
	bar.OnClick(func() { st.RepoMenuOpen = !st.RepoMenuOpen })
}
