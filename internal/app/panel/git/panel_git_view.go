// panel_git_view.go 渲染 Git 面板主框架、可选仓库切换条、34px 同步操作行与三视图导航栏。
package git

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGitPane(tab *state.PanelTab, p theme.Palette) {
	if tab == nil || tab.Git == nil {
		return
	}
	st := tab.Git
	st.EnsureMaps()
	m := locales.In(ui.Current().Locale())

	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainPanel)
		st.EnsureMaps()
		if strings.TrimSpace(st.Cwd) == "" {
			return
		}
		if st.BrokenRepo && st.ErrText != "" {
			a.buildGitBrokenRepoEmpty(tab.Id, st, p, m)
			return
		}
		if !st.Loading && !st.Status.IsRepo {
			a.buildGitNoRepoEmpty(tab.Id, st, p, m)
			return
		}

		staged, unstaged := splitGitChanges(st.Status.Changes)
		plan := ComputeGitSyncPlan(st.Status, m)

		ui.Column().Key(fmt.Sprintf("git-pane-%d", tab.Id)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(p.Shell),
		).Children(func() {
			a.buildGitHeader(tab.Id, st, plan, len(staged), len(unstaged), p, m)

			if st.RiskyRepoKind != gitutil.RiskyRepoNone {
				warnMsg := m.GitP8RiskyHomeRepo()
				if st.RiskyRepoKind == gitutil.RiskyRepoDotfiles {
					warnMsg = m.GitP8RiskyDotfilesRepo()
				}
				ui.Row().Key(fmt.Sprintf("git-risky-banner-%d", tab.Id)).Style(
					s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.Gap(6),
					s.Align(s.Center), s.Background(p.Warning.Alpha(0.10)),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Warning.Alpha(0.28)),
				).Children(func() {
					ui.Icon(icons.TriangleAlert).Style(s.Width(13), s.Height(13), s.TextColor(p.Warning), s.NoShrink(true))
					ui.Text(warnMsg).Style(s.FontSize(11.5), s.LineHeight(1.4), s.TextColor(p.Warning), s.Grow(1), s.MinWidth(0))
				})
			}

			if st.ErrText != "" {
				ui.Row().Style(
					s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.Background(p.Danger.Alpha(0.10)),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Danger.Alpha(0.24)),
				).Children(func() {
					ui.Text(st.ErrText).Style(s.FontSize(12), s.TextColor(p.Danger), s.Grow(1), s.MinWidth(0))
				})
			}

			switch st.View {
			case state.GitViewHistory:
				a.buildGitHistoryView(tab, st, p)
			case state.GitViewBranches:
				a.buildGitBranchesView(tab, st, p)
			default:
				a.buildGitChangesView(tab, st, staged, unstaged, plan, p)
			}
		})
	})

	a.buildGitRepoPickerPopover(tab.Id, st, p, m)
	a.buildGitDiscardConfirmDialog(tab.Id, st, p, m)
	a.buildGitDeleteBranchConfirmDialog(tab.Id, st, p, m)
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainPanel)
		return st.CommitDialogOpen
	}, func() {
		staged, unstaged := splitGitChanges(st.Status.Changes)
		plan := ComputeGitSyncPlan(st.Status, m)
		a.buildGitCommitDialog(tab.Id, st, staged, unstaged, plan, p)
	})
}

// buildGitHeader 渲染对齐 Electron .git-header 的三段式头部：可选仓库切换条 + 34px 同步行 + 视图切换排。
func (a *view) buildGitHeader(tabID int, st *state.GitPanelState, plan GitSyncPlan, stagedCount, unstagedCount int, p theme.Palette, m locales.Messages) {
	changeCount := stagedCount + unstagedCount
	reduced := a.ReduceMotion() || p.Reduced

	ui.Column().Key(fmt.Sprintf("git-header-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Background(p.Shell),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		if len(st.Worktrees) > 1 || len(st.SubRepos) > 1 {
			a.buildGitRepoPickerBar(tabID, st, reduced, p, m)
		}

		// 34px 同步行：分支名 + 上游状态 + 拉取 / 提交与推送 / 刷新（获取）
		syncRow := ui.Row().Key(fmt.Sprintf("git-sync-row-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Height(34),
			s.Padding(0, 10, 0, 12), s.Gap(6), s.Align(s.Center),
		)
		syncSize := syncRow.Size()
		syncRow.Children(func() {
			ui.Icon(icons.GitBranch).Style(s.Width(12.5), s.Height(12.5), s.TextColor(p.InkFaint), s.NoShrink(true))
			branchText := plan.Branch
			if st.Loading && branchText == "—" {
				branchText = m.CommonLoading()
			}
			ui.Text(branchText).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.NoShrink(true))
			if plan.Detail != "" {
				ui.Text(plan.Detail).Style(
					s.FontSize(12.5), s.TextColor(p.InkFaint), s.Padding(0, 0, 0, 4),
					s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			}
			ui.Spacer().Style(s.MinWidth(4))

			if st.View == state.GitViewChanges {
				ui.DynamicOn(func() bool {
					w := syncSize.Get().Width
					return w == 0 || w >= 260
				}, func(roomForWords bool) {
					pullRunning := st.SyncKind == "pull"
					pullDisabled := plan.Pull.Disabled || st.Busy || (st.SyncKind != "" && !pullRunning)
					a.buildGitSyncControl(fmt.Sprintf("git-sync-pull-%d", tabID), icons.ArrowDownToLine, m.GitPull(),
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
					a.buildGitSyncControl(fmt.Sprintf("git-sync-push-%d", tabID), icons.ArrowUpFromLine, pushWord,
						pushState, pushRunning, st.SyncKind == "push", pushDisabled, roomForWords, p, m, func() {
							if st.SyncKind == "push" {
								a.cancelGitRemoteSync(st)
								return
							}
							a.openGitCommitDialog(st, stagedCount, unstagedCount)
						})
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
			kit.IconButton(p, kit.IconButtonSpec{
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

		a.buildGitViewNav(tabID, st, changeCount, p, m)
	})
}

func (a *view) buildGitViewNav(tabID int, st *state.GitPanelState, changeCount int, p theme.Palette, m locales.Messages) {
	navRow := ui.Row().Key(fmt.Sprintf("git-views-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(0, 12, 8, 10), s.Gap(2), s.Align(s.Center),
	)
	navSize := navRow.Size()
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
		ui.DynamicOn(func() bool {
			w := navSize.Get().Width
			return w > 0 && w < 330
		}, func(narrowNav bool) {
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
					a.Signals.Notify(kit.DomainPanel)
				}
				if narrowNav {
					tip := item.label
					if item.count > 0 {
						tip = fmt.Sprintf("%s (%d)", item.label, item.count)
					}
					kit.IconButton(p, kit.IconButtonSpec{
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
				attrs := []s.Attr{
					s.Height(26), s.Padding(0, 10), s.Radius(p.RBtn),
					s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					theme.HoverAttr(p.Animating),
				}
				fg := p.InkMuted
				if active {
					fg = p.Ink
					attrs = append(attrs, s.Background(p.CardHover))
				} else {
					attrs = append(attrs,
						s.Background(s.Transparent),
						s.Hover(s.Background(p.CardHover)),
						s.Pressed(s.Background(p.Elevated)),
					)
				}
				btn := ui.ButtonBase().Key(fmt.Sprintf("git-nav-%s-%d", item.key, tabID)).Group().Style(attrs...).Label(item.label)
				btn.Children(func() {
					fgAttrs := []s.Attr{s.TextColor(fg)}
					if !active {
						fgAttrs = append(fgAttrs, s.GroupHover(s.TextColor(p.Ink)), s.GroupPressed(s.TextColor(p.Ink)))
					}
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Icon(item.icon).Style(append([]s.Attr{s.Width(12.5), s.Height(12.5), s.NoShrink(true)}, fgAttrs...)...)
						ui.Text(item.label).Style(append([]s.Attr{s.FontSize(13), s.SingleLine(true)}, fgAttrs...)...)
						if item.count > 0 {
							ui.Text(fmt.Sprintf("%d", item.count)).Style(
								s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.InkFaint), s.SingleLine(true),
							)
						}
					})
				})
				btn.OnClick(onSelect)
			}
		})
	})
}

func (a *view) buildGitSyncControl(key string, icon *ui.SVG, word string, state GitSyncButton, running, cancellable, disabled, roomForWords bool, p theme.Palette, m locales.Messages, onClick func()) {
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
		kit.IconButton(p, kit.IconButtonSpec{
			Key: key, Icon: ic, Label: tip, Tooltip: tip, Size: 22, IconSize: 12, Radius: p.RBtn,
			Active: running, Emphasis: state.Emphasis, Badge: badge, Disabled: disabled, ShrinkZero: true, OnClick: onClick,
		})
		return
	}

	text := word
	if state.HasCount {
		text = fmt.Sprintf("%s %d", word, state.Count)
	}
	attrs := []s.Attr{
		s.Height(22), s.Padding(0, 6), s.Radius(p.RBtn),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(s.Transparent), theme.HoverAttr(p.Animating),
	}
	if disabled {
		attrs = append(attrs, s.Opacity(0.40))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)))
	}
	btn := ui.ButtonBase().Key(key).Style(attrs...).Label(tip).Tooltip(tip).Disabled(disabled)
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Icon(icon).Style(s.Width(12), s.Height(12), s.TextColor(p.Ink), s.NoShrink(true))
			ui.Text(text).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.Ink), s.SingleLine(true))
		})
	})
	if !disabled {
		btn.OnClick(onClick)
	}
}

func (a *view) buildGitRepoPickerBar(tabID int, st *state.GitPanelState, reduced bool, p theme.Palette, m locales.Messages) {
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
	openReader := func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return st.RepoMenuOpen
	}
	bar := ui.ButtonBase().Key(fmt.Sprintf("git-repo-picker-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(32), s.Padding(0, 12),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if openReader() {
				return p.CardHover
			}
			return s.Transparent
		}),
		s.Hover(s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Label(m.GitRepoSwitch()).Expanded(openReader).Ref(&st.RepoMenuAnchor)
	bar.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(ic).Style(s.Width(12.5), s.Height(12.5), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(cur.Label).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Text(fmt.Sprintf("%d", len(entries))).Style(
				s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.InkFaint), s.NoShrink(true),
			)
			anim.RotatingChevron(openReader, 12, p.InkFaint, 0, reduced)
		})
	})
	bar.OnClick(func() {
		st.RepoMenuOpen = !st.RepoMenuOpen
		a.Signals.Notify(kit.DomainOverlays)
	})
}
