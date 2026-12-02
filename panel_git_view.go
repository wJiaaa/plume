// panel_git_view.go 渲染 Git 面板主框架、可选仓库切换条、34px 同步操作行与三视图导航栏。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
)

func (a *app) buildGitPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	st := tab.git
	if st == nil {
		return
	}
	st.ensureMaps()

	if strings.TrimSpace(st.cwd) == "" {
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("git-nocwd-%d", tab.id),
			icon:      iconGitBranch,
			iconSize:  30,
			iconColor: p.inkFaint,
			title:     "Git",
			subtitle:  m.GitNeedProject(),
			actions: func() {
				a.panelActionButton(c, fmt.Sprintf("git-add-proj-%d", tab.id), m.CmdKAddProject(), p, a.addProjectFromDialog)
			},
		})
		return
	}

	if st.brokenRepo && st.errText != "" {
		a.buildGitBrokenRepoEmpty(c, tab.id, st, p, m)
		return
	}

	if !st.loading && !st.status.IsRepo {
		a.buildGitNoRepoEmpty(c, tab.id, st, p, m)
		return
	}

	var staged, unstaged []gitutil.FileChange
	for _, ch := range st.status.Changes {
		if ch.Staged {
			staged = append(staged, ch)
		}
		if ch.Unstaged {
			unstaged = append(unstaged, ch)
		}
	}
	plan := computeGitSyncPlan(st.status, m)

	ui.Column(c.Key(fmt.Sprintf("git-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Background(p.shell).Children(func() {
		a.buildGitHeader(c, tab.id, st, plan, len(staged), len(unstaged), p, m)

		if st.errText != "" {
			ui.Row(c).Shrink(0).FillWidth().Padding(6, 12).Background(p.danger.Alpha(0.10)).
				BorderWidth(0, 0, 1, 0).BorderColor(p.danger.Alpha(0.24)).Children(func() {
				ui.Text(c, st.errText).FontSize(12).TextColor(p.danger).Grow(1).MinWidth(0)
			})
		}

		switch st.view {
		case gitViewHistory:
			a.buildGitHistoryView(c, tab, st, p)
		case gitViewBranches:
			a.buildGitBranchesView(c, tab, st, p)
		default:
			a.buildGitChangesView(c, tab, st, staged, unstaged, plan, p)
		}
	})

	a.buildGitRepoPickerPopover(c, tab.id, st, p, m)
	a.buildGitDiscardConfirmDialog(c, tab.id, st, p, m)
	a.buildGitDeleteBranchConfirmDialog(c, tab.id, st, p, m)
	a.buildGitCommitDialog(c, tab.id, st, staged, unstaged, plan, p)
}

// buildGitHeader 渲染对齐 Electron .git-header 的三段式头部：可选仓库切换条 + 34px 同步行 + 视图切换排。
func (a *app) buildGitHeader(c *ui.Context, tabID int, st *gitPanelState, plan gitSyncPlan, stagedCount, unstagedCount int, p palette, m locales.Messages) {
	changeCount := stagedCount + unstagedCount
	reduced := a.reduceMotion(c)

	ui.Column(c.Key(fmt.Sprintf("git-header-%d", tabID))).Shrink(0).FillWidth().Background(p.shell).
		BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
		if len(st.worktrees) > 1 {
			a.buildGitRepoPickerBar(c, tabID, st, reduced, p, m)
		}

		// 34px 同步行：分支名 + 上游状态 + 拉取 / 提交与推送 / 刷新（获取）
		syncRow := ui.Row(c.Key(fmt.Sprintf("git-sync-row-%d", tabID))).Shrink(0).FillWidth().Height(34).
			Padding(0, 10, 0, 12).Gap(6).AlignItems(ui.Center)
		syncW := syncRow.Bounds().W
		roomForWords := syncW == 0 || syncW >= 260
		syncRow.Children(func() {
			ui.Icon(c, iconGitBranch).Size(12.5, 12.5).TextColor(p.inkFaint).Shrink(0)
			branchText := plan.branch
			if st.loading && branchText == "—" {
				branchText = m.CommonLoading()
			}
			ui.Text(c, branchText).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine().Shrink(0)
			if plan.detail != "" {
				ui.Text(c, plan.detail).FontSize(12.5).TextColor(p.inkFaint).Padding(0, 0, 0, 4).
					SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Spacer(c).MinWidth(4)

			if st.view == gitViewChanges {
				pullRunning := st.syncKind == "pull"
				pullDisabled := plan.pull.disabled || st.busy || (st.syncKind != "" && !pullRunning)
				a.buildGitSyncControl(c, fmt.Sprintf("git-sync-pull-%d", tabID), iconArrowDownToLine, m.GitPull(),
					plan.pull, pullRunning, true, pullDisabled, roomForWords, p, m, func() {
						a.runGitRemoteSync(st, "pull", m.GitPull(), gitutil.Pull)
					})

				pushWord := m.GitPush()
				if plan.neverPublished {
					pushWord = m.GitPublish()
				}
				pushState := plan.push
				if changeCount > 0 && !plan.canPush {
					pushState.tip = m.GitOpenCommitDialog()
				}
				pushRunning := st.syncKind == "push" || st.commitAction != ""
				pushDisabled := (st.busy && st.commitAction == "") || (st.syncKind != "" && st.syncKind != "push")
				a.buildGitSyncControl(c, fmt.Sprintf("git-sync-push-%d", tabID), iconArrowUpFromLine, pushWord,
					pushState, pushRunning, st.syncKind == "push", pushDisabled, roomForWords, p, m, func() {
						if st.syncKind == "push" {
							a.cancelGitRemoteSync(st)
							return
						}
						a.openGitCommitDialog(st, stagedCount, unstagedCount)
					})
			}

			fetchRunning := st.syncKind == "fetch"
			fetchTip := m.GitRefreshRemote()
			fetchIcon := iconRefreshCw
			if fetchRunning {
				fetchTip = m.GitCancelRefresh()
				fetchIcon = iconClose
			}
			iconButton(c, p, iconButtonSpec{
				key:        fmt.Sprintf("git-refresh-%d", tabID),
				icon:       fetchIcon,
				label:      fetchTip,
				tooltip:    fetchTip,
				size:       22,
				iconSize:   12,
				radius:     p.rBtn,
				active:     fetchRunning,
				disabled:   st.busy || (st.syncKind != "" && !fetchRunning),
				shrinkZero: true,
				onClick: func() {
					a.runGitRemoteSync(st, "fetch", m.GitRefreshLabel(), gitutil.Fetch)
				},
			})
		})

		a.buildGitViewNav(c, tabID, st, changeCount, p, m)
	})
}

func (a *app) buildGitViewNav(c *ui.Context, tabID int, st *gitPanelState, changeCount int, p palette, m locales.Messages) {
	navRow := ui.Row(c.Key(fmt.Sprintf("git-views-%d", tabID))).Shrink(0).FillWidth().
		Padding(0, 12, 8, 10).Gap(2).AlignItems(ui.Center)
	navW := navRow.Bounds().W
	narrowNav := navW > 0 && navW < 330
	type navEntry struct {
		id    gitPanelView
		key   string
		label string
		icon  *ui.SVG
		count int
	}
	entries := []navEntry{
		{id: gitViewChanges, key: "changes", label: m.GitViewChanges(), icon: iconGitCompare, count: changeCount},
		{id: gitViewHistory, key: "history", label: m.GitViewHistory(), icon: iconGitCommit},
		{id: gitViewBranches, key: "branches", label: m.GitViewBranches(), icon: iconGitBranch},
	}
	navRow.Children(func() {
		for _, ent := range entries {
			item := ent
			active := st.view == item.id
			onSelect := func() {
				st.view = item.id
				if item.id == gitViewHistory {
					a.loadGitHistory(st, false)
				} else if item.id == gitViewBranches {
					a.loadGitBranches(st, false)
				}
			}
			if narrowNav {
				tip := item.label
				if item.count > 0 {
					tip = fmt.Sprintf("%s (%d)", item.label, item.count)
				}
				iconButton(c, p, iconButtonSpec{
					key:        fmt.Sprintf("git-nav-%s-%d", item.key, tabID),
					icon:       item.icon,
					label:      item.label,
					tooltip:    tip,
					size:       26,
					iconSize:   13,
					radius:     p.rBtn,
					active:     active,
					badge:      item.count,
					shrinkZero: true,
					onClick:    onSelect,
				})
				continue
			}
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("git-nav-%s-%d", item.key, tabID))).
				Height(26).Padding(0, 10).Radius(p.rBtn).Center().
				Cursor(ui.CursorPointer).Label(item.label).Shrink(0)
			bg := ui.Transparent
			fg := p.inkMuted
			if active {
				bg = p.cardHover
				fg = p.ink
			} else if btn.Pressed() {
				bg = p.elevated
				fg = p.ink
			} else if btn.Hovered() {
				bg = p.cardHover
				fg = p.ink
			}
			p.hover(btn.Background(bg))
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, item.icon).Size(12.5, 12.5).TextColor(fg).Shrink(0)
					ui.Text(c, item.label).FontSize(13).TextColor(fg).SingleLine()
					if item.count > 0 {
						ui.Text(c, fmt.Sprintf("%d", item.count)).FontSize(12).FontFeatures("tnum").
							TextColor(p.inkFaint).SingleLine()
					}
				})
			})
			btn.OnClick(onSelect)
		}
	})
}

func (a *app) buildGitSyncControl(c *ui.Context, key string, icon *ui.SVG, word string, state gitSyncButton, running, cancellable, disabled, roomForWords bool, p palette, m locales.Messages, onClick func()) {
	tip := state.tip
	if running && cancellable {
		tip = m.GitCancelAction(word)
	}
	if !roomForWords || !state.emphasis || running {
		ic := icon
		if running && cancellable {
			ic = iconClose
		}
		badge := 0
		if !running && state.hasCount {
			badge = state.count
		}
		iconButton(c, p, iconButtonSpec{
			key:        key,
			icon:       ic,
			label:      tip,
			tooltip:    tip,
			size:       22,
			iconSize:   12,
			radius:     p.rBtn,
			active:     running,
			emphasis:   state.emphasis,
			badge:      badge,
			disabled:   disabled,
			shrinkZero: true,
			onClick:    onClick,
		})
		return
	}

	text := word
	if state.hasCount {
		text = fmt.Sprintf("%s %d", word, state.count)
	}
	btn := ui.ButtonBase(c.Key(key)).Height(22).Padding(0, 6).Radius(p.rBtn).
		Center().Label(tip).Tooltip(tip).Disabled(disabled).Shrink(0)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	} else {
		btn.Opacity(0.40)
	}
	bg := ui.Transparent
	if !disabled {
		if btn.Pressed() {
			bg = p.elevated
		} else if btn.Hovered() {
			bg = p.cardHover
		}
	}
	p.hover(btn.Background(bg))
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, icon).Size(12, 12).TextColor(p.ink).Shrink(0)
			ui.Text(c, text).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(p.ink).SingleLine()
		})
	})
	if !disabled {
		btn.OnClick(onClick)
	}
}

func (a *app) buildGitRepoPickerBar(c *ui.Context, tabID int, st *gitPanelState, reduced bool, p palette, m locales.Messages) {
	cur := st.worktrees[0]
	for _, wt := range st.worktrees {
		if wt.Path == st.status.Root || wt.Path == st.cwd {
			cur = wt
			break
		}
	}
	ic := iconFolder
	if cur.IsWorktree {
		ic = iconGitBranchPlus
	}
	bar := ui.ButtonBase(c.Key(fmt.Sprintf("git-repo-picker-%d", tabID))).Shrink(0).FillWidth().Height(32).
		Padding(0, 12).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Cursor(ui.CursorPointer).
		Label(m.GitRepoSwitch()).Expanded(st.repoMenuOpen).Bind(&st.repoMenuAnchor)
	bg := ui.Transparent
	if st.repoMenuOpen || bar.Hovered() {
		bg = p.cardHover
	}
	p.hover(bar.Background(bg))
	bar.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, ic).Size(12.5, 12.5).TextColor(p.inkFaint).Shrink(0)
			ui.Text(c, cur.Label).FontSize(13).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, fmt.Sprintf("%d", len(st.worktrees))).FontSize(12).FontFeatures("tnum").
				TextColor(p.inkFaint).Shrink(0)
			rotatingChevron(c, st.repoMenuOpen, 12, p.inkFaint, 0, reduced)
		})
	})
	bar.OnClick(func() { st.repoMenuOpen = !st.repoMenuOpen })
}
