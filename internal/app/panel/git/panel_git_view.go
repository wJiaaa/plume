// panel_git_view.go 渲染 Git 面板主框架、可选仓库切换条、34px 同步操作行与三视图导航栏。
package git

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type gitRootKey struct {
	hasCwd, broken, isRepo, allProjects bool
}

type gitSyncRowSnap struct {
	view           PanelView
	roomForWords   bool
	busy           bool
	silent         bool
	syncKind       string
	commitAction   string
	changeCount    int
	plan           GitSyncPlan
	pullWord       string
	pushWord       string
	cancelPullTip  string
	cancelPushTip  string
	openCommitTip  string
	fetchTip       string
	cancelFetchTip string
	cancelSilent   string
}

type gitSyncBtnMode struct {
	wordMode   bool
	cancelIcon bool
	emphasis   bool
}

func (a *view) buildGitPane(ref statewf.PanelTabRef) {
	if !ref.Valid() {
		return
	}
	st := a.host.ensureTabState(ref)
	if st == nil {
		return
	}
	tabID := ref.ID
	pal := theme.Reader()
	st.EnsureMaps()
	panelRev := a.app.PanelSignals().GitRev

	rootKeyMemo := ui.NewMemo(func() gitRootKey {
		_ = panelRev.Get()
		_ = a.app.PanelSignals().WatchFrame()
		st.EnsureMaps()
		hasCwd := strings.TrimSpace(st.Cwd) != ""
		return gitRootKey{
			hasCwd: hasCwd, broken: st.BrokenRepo && st.ErrText != "", isRepo: st.Loading || st.Status.IsRepo,
			allProjects: a.app.PanelScopeAllProjects(cmp.Or(st.Owner.SessionID, a.app.PanelSessionID())),
		}
	})

	ui.DynamicOn(rootKeyMemo.Get, func(rk gitRootKey) {
		// 拍档群这类页面借用面板时选了「全部项目」：没有仓库可看，提示去顶部选一个。切回全部项目时面板不会重绑目录，
		// 所以提示要盖过上一个项目留下的改动列表。
		if rk.allProjects {
			feedback.EmptyState(feedback.EmptySpec{Key: fmt.Sprintf("git-pick-project-%d", tabID), Subtitle: locales.PanelScopePickProjectGit})
			return
		}
		if !rk.hasCwd {
			return
		}
		if rk.broken {
			a.buildGitBrokenRepoEmpty(tabID, st)
			return
		}
		if !rk.isRepo {
			a.buildGitNoRepoEmpty(tabID, st)
			return
		}
		ui.Column().Key(fmt.Sprintf("git-pane-%d", tabID)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(s.Palette.Background),
		).Children(func() {
			a.buildGitHeader(tabID, st)
			ui.Show(watchRev(panelRev, func() bool { return st.RiskyRepoKind != gitutil.RiskyRepoNone }), func() {
				ui.Row().Key(fmt.Sprintf("git-risky-banner-%d", tabID)).Style(
					s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Background(cur.Warning.Alpha(0.10)), s.BorderColor(cur.Warning.Alpha(0.28)))
					}),
				).Children(func() {
					ui.Icon(icons.TriangleAlert).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Warning), s.NoShrink(true))
					ui.Text(func() string {
						_ = panelRev.Get()
						if st.RiskyRepoKind == gitutil.RiskyRepoDotfiles {
							return locales.GitP8RiskyDotfilesRepo()
						}
						return locales.GitP8RiskyHomeRepo()
					}).Style(s.FontSize(11.5), s.LineHeight(1.4), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0))
				})
			})
			ui.Show(watchRev(panelRev, func() bool { return st.ErrText != "" }), func() {
				ui.Row().Style(
					s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 12), s.BorderWidth(0, 0, 1, 0),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Background(cur.Danger.Alpha(0.10)), s.BorderColor(cur.Danger.Alpha(0.24)))
					}),
				).Children(func() {
					ui.Text(watchRev(panelRev, func() string { return st.ErrText })).Style(
						s.FontSize(12),
						s.TextColor(s.Palette.Danger),
						s.Grow(1), s.MinWidth(0),
					)
				})
			})
			ui.DynamicOn(watchRev(panelRev, func() PanelView { return st.View }), func(v PanelView) {
				switch v {
				case ViewHistory:
					a.buildGitHistoryView(tabID, st)
				case ViewBranches:
					a.buildGitBranchesView(tabID, st)
				default:
					a.buildGitChangesView(tabID, st)
				}
			})
		})
	})

	a.buildGitRepoPickerPopover(tabID, st)
	a.buildGitDiscardConfirmDialog(tabID, st)
	a.buildGitDeleteBranchConfirmDialog(tabID, st)
	ui.Show(func() bool {
		_ = a.app.PanelSignals().WatchPanelModal()
		_ = panelRev.Get()
		return st.CommitDialogOpen
	}, func() {
		a.buildGitCommitDialog(tabID, st)
	})
}

// buildGitHeader 渲染对齐 Electron .git-header 的三段式头部：可选仓库切换条 + 34px 同步行 + 视图切换排。
func (a *view) buildGitHeader(tabID int, st *TabState) {
	c, pal, panelRev := ui.Current(), theme.Reader(), a.app.PanelSignals().GitRev
	ui.Column().Key(fmt.Sprintf("git-header-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.BorderWidth(0, 0, 1, 0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Background(cur.Shell), s.BorderColor(cur.LineSoft)) }),
	).Children(func() {
		ui.Show(watchRev(panelRev, func() bool {
			return len(st.Worktrees) > 1 || len(st.SubRepos) > 1
		}), func() {
			a.buildGitRepoPickerBar(tabID, st)
		})

		// 34px 同步行：分支名 + 上游状态 + 拉取 / 提交与推送 / 刷新（获取）
		syncRow := ui.Row().Key(fmt.Sprintf("git-sync-row-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Height(34), s.Padding(0, 10, 0, 12), s.Gap(6), s.Align(s.Center),
		)
		syncSize := syncRow.Size()
		faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
		syncRow.Children(func() {
			ui.Icon(icons.GitBranch).Style(s.Width(12.5), s.Height(12.5), s.TextColor(faintCol), s.NoShrink(true))
			ui.Text(func() string {
				_ = panelRev.Get()
				m := locales.In(c.Locale())
				branchText := ComputeGitSyncPlan(st.Status, m).Branch
				if st.Loading && branchText == "—" {
					return locales.CommonLoading()
				}
				return branchText
			}).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(s.Palette.Text), s.SingleLine(true), s.NoShrink(true))

			ui.Show(func() bool {
				_ = panelRev.Get()
				return ComputeGitSyncPlan(st.Status, locales.In(c.Locale())).Detail != ""
			}, func() {
				ui.Text(watchRev(panelRev, func() string {
					return ComputeGitSyncPlan(st.Status, locales.In(c.Locale())).Detail
				})).Style(
					s.FontSize(12.5), s.TextColor(faintCol), s.Padding(0, 0, 0, 4), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
			ui.Spacer().Style(s.MinWidth(4))

			syncSnapMemo := ui.NewMemo(func() gitSyncRowSnap {
				_ = panelRev.Get()
				w := syncSize.Get().Width
				m := locales.In(c.Locale())
				cache, _, _ := a.ensureGitChangesCache(st)
				plan := ComputeGitSyncPlan(st.Status, m)
				pullWord := m.GitPull()
				pushWord := m.GitPush()
				if plan.NeverPublished {
					pushWord = m.GitPublish()
				}
				return gitSyncRowSnap{
					view:           st.View,
					roomForWords:   w == 0 || w >= 260,
					busy:           st.Busy,
					silent:         st.SilentFetching,
					syncKind:       st.SyncKind,
					commitAction:   st.CommitAction,
					changeCount:    cache.count,
					plan:           plan,
					pullWord:       pullWord,
					pushWord:       pushWord,
					cancelPullTip:  m.GitCancelAction(pullWord),
					cancelPushTip:  m.GitCancelAction(pushWord),
					openCommitTip:  m.GitOpenCommitDialog(),
					fetchTip:       m.GitRefreshRemote(),
					cancelFetchTip: m.GitCancelRefresh(),
					cancelSilent:   m.GitP8CancelSilentFetch(),
				}
			})

			ui.Show(func() bool { return syncSnapMemo.Get().view == ViewChanges }, func() {
				a.buildGitSyncControl(gitSyncControlSpec{
					key:  fmt.Sprintf("git-sync-pull-%d", tabID),
					icon: icons.ArrowDownToLine,
					read: func() gitSyncControlSnap {
						sn := syncSnapMemo.Get()
						running := sn.syncKind == "pull"
						disabled := sn.plan.Pull.Disabled || sn.busy || (sn.syncKind != "" && !running)
						tip := sn.plan.Pull.Tip
						if running {
							tip = sn.cancelPullTip
						}
						return gitSyncControlSnap{
							word:         sn.pullWord,
							tip:          tip,
							state:        sn.plan.Pull,
							running:      running,
							cancellable:  true,
							disabled:     disabled,
							roomForWords: sn.roomForWords,
						}
					},
					onClick: func() {
						a.runGitRemoteSync(st, "pull", locales.GitPull(), gitutil.Pull)
					},
				})

				a.buildGitSyncControl(gitSyncControlSpec{
					key:  fmt.Sprintf("git-sync-push-%d", tabID),
					icon: icons.ArrowUpFromLine,
					read: func() gitSyncControlSnap {
						sn := syncSnapMemo.Get()
						pushState := sn.plan.Push
						if sn.changeCount > 0 && !sn.plan.CanPush {
							pushState.Tip = sn.openCommitTip
						}
						running := sn.syncKind == "push" || sn.commitAction != ""
						cancellable := sn.syncKind == "push"
						disabled := (sn.busy && sn.commitAction == "") || (sn.syncKind != "" && sn.syncKind != "push")
						tip := pushState.Tip
						if running && cancellable {
							tip = sn.cancelPushTip
						}
						return gitSyncControlSnap{
							word:         sn.pushWord,
							tip:          tip,
							state:        pushState,
							running:      running,
							cancellable:  cancellable,
							disabled:     disabled,
							roomForWords: sn.roomForWords,
						}
					},
					onClick: func() {
						if st.SyncKind == "push" {
							a.cancelGitRemoteSync(st)
							return
						}
						_, sc, uc := a.ensureGitChangesCache(st)
						a.openGitCommitDialog(st, len(sc), len(uc))
					},
				})
			})

			fetchTipFn := func() string {
				sn := syncSnapMemo.Get()
				if sn.syncKind == "fetch" {
					return sn.cancelFetchTip
				}
				if sn.silent {
					return sn.cancelSilent
				}
				return sn.fetchTip
			}
			fetchActiveFn := func() bool {
				sn := syncSnapMemo.Get()
				return sn.syncKind == "fetch" || sn.silent
			}
			fetchDisabledFn := func() bool {
				sn := syncSnapMemo.Get()
				return sn.busy || (sn.syncKind != "" && sn.syncKind != "fetch")
			}
			ui.DynamicOn(fetchActiveFn, func(cancelIcon bool) {
				ic := icons.RefreshCw
				if cancelIcon {
					ic = icons.Close
				}
				action.IconButton(action.IconSpec{
					Key:        fmt.Sprintf("git-refresh-%d", tabID),
					Icon:       ic,
					Label:      fetchTipFn,
					Tooltip:    fetchTipFn,
					Size:       22,
					IconSize:   12,
					Radius:     pal.Peek().RBtn,
					Active:     fetchActiveFn,
					Disabled:   fetchDisabledFn,
					ShrinkZero: true,
					OnClick: func() {
						if st.SyncKind != "fetch" && st.SilentFetching {
							a.cancelSilentGitFetch(st)
							return
						}
						a.runGitRemoteSync(st, "fetch", locales.GitRefreshLabel(), gitutil.Fetch)
					},
				})
			})
		})

		a.buildGitViewNav(tabID, st)
	})
}

func (a *view) buildGitViewNav(tabID int, st *TabState) {
	c, pal, panelRev := ui.Current(), theme.Reader(), a.app.PanelSignals().GitRev
	navRow := ui.Row().Key(fmt.Sprintf("git-views-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(0, 12, 8, 10), s.Gap(2), s.Align(s.Center),
	)
	navSize := navRow.Size()
	changeCountMemo := ui.NewMemo(func() int {
		_ = panelRev.Get()
		cache, _, _ := a.ensureGitChangesCache(st)
		return cache.count
	})
	type navEntry struct {
		id      PanelView
		key     string
		labelFn func(locales.Messages) string
		icon    *ui.SVG
		hasCnt  bool
	}
	entries := []navEntry{
		{id: ViewChanges, key: "changes", labelFn: func(m locales.Messages) string { return m.GitViewChanges() }, icon: icons.GitCompare, hasCnt: true},
		{id: ViewHistory, key: "history", labelFn: func(m locales.Messages) string { return m.GitViewHistory() }, icon: icons.GitCommit},
		{id: ViewBranches, key: "branches", labelFn: func(m locales.Messages) string { return m.GitViewBranches() }, icon: icons.GitBranch},
	}
	navRow.Children(func() {
		ui.DynamicOn(func() bool {
			w := navSize.Get().Width
			return w > 0 && w < 330
		}, func(narrowNav bool) {
			for _, ent := range entries {
				item := ent
				activeFn := watchRev(panelRev, func() bool { return st.View == item.id })
				onSelect := func() {
					st.View = item.id
					if item.id == ViewHistory {
						a.loadGitHistory(st, false)
					} else if item.id == ViewBranches {
						a.loadGitBranches(st, false)
					}
					a.app.PanelSignals().BumpGit()
				}
				labelFn := func() string { return item.labelFn(locales.In(c.Locale())) }
				if narrowNav {
					tipFn := func() string {
						lbl := labelFn()
						if item.hasCnt {
							if cnt := changeCountMemo.Get(); cnt > 0 {
								return fmt.Sprintf("%s (%d)", lbl, cnt)
							}
						}
						return lbl
					}
					var badgeFn func() int
					if item.hasCnt {
						badgeFn = changeCountMemo.Get
					}
					action.IconButton(action.IconSpec{
						Key:        fmt.Sprintf("git-nav-%s-%d", item.key, tabID),
						Icon:       item.icon,
						Label:      labelFn,
						Tooltip:    tipFn,
						Size:       26,
						IconSize:   13,
						Radius:     pal.Peek().RBtn,
						Active:     activeFn,
						Badge:      badgeFn,
						ShrinkZero: true,
						OnClick:    onSelect,
					})
					continue
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        fmt.Sprintf("git-nav-%s-%d", item.key, tabID),
					Label:      labelFn,
					Tone:       primitive.ToneGhost,
					Radius:     primitive.RadiusBtn,
					Height:     26,
					Padding:    s.Padding(0, 10),
					Align:      s.Center,
					Justify:    s.Center,
					ShrinkZero: true,
					Active:     activeFn,
					OnClick:    onSelect,
					Children: func(primitive.InteractiveState) {
						fgAttr := theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							if activeFn() {
								return s.TextColor(cur.Ink)
							}
							return s.Of(s.TextColor(cur.InkMuted), s.GroupHover(s.TextColor(cur.Ink)), s.GroupPressed(s.TextColor(cur.Ink)))
						})
						ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Icon(item.icon).Style(s.Width(12.5), s.Height(12.5), s.NoShrink(true), fgAttr)
							ui.Text(labelFn).Style(s.FontSize(13), s.SingleLine(true), fgAttr)
							if item.hasCnt {
								ui.Show(func() bool { return changeCountMemo.Get() > 0 }, func() {
									ui.Text(func() string { return fmt.Sprintf("%d", changeCountMemo.Get()) }).Style(
										s.FontSize(12), s.FontFeatures("tnum"), s.SingleLine(true),
										s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
									)
								})
							}
						})
					},
				})
			}
		})
	})
}

type gitSyncControlSnap struct {
	word         string
	tip          string
	state        GitSyncButton
	running      bool
	cancellable  bool
	disabled     bool
	roomForWords bool
}

type gitSyncControlSpec struct {
	key     string
	icon    *ui.SVG
	read    func() gitSyncControlSnap
	onClick func()
}

func (a *view) buildGitSyncControl(spec gitSyncControlSpec) {
	pal := theme.Reader()
	snapMemo := ui.NewMemo(spec.read)
	tipFn := func() string { return snapMemo.Get().tip }
	disabledFn := func() bool { return snapMemo.Get().disabled }
	activeFn := func() bool { return snapMemo.Get().running }
	badgeFn := func() int {
		sn := snapMemo.Get()
		if !sn.running && sn.state.HasCount {
			return sn.state.Count
		}
		return 0
	}
	textFn := func() string {
		sn := snapMemo.Get()
		if sn.state.HasCount {
			return fmt.Sprintf("%s %d", sn.word, sn.state.Count)
		}
		return sn.word
	}
	modeMemo := ui.NewMemo(func() gitSyncBtnMode {
		sn := snapMemo.Get()
		wordMode := sn.roomForWords && sn.state.Emphasis && !sn.running
		return gitSyncBtnMode{
			wordMode:   wordMode,
			cancelIcon: sn.running && sn.cancellable,
			emphasis:   sn.state.Emphasis,
		}
	})

	ui.DynamicOn(modeMemo.Get, func(mode gitSyncBtnMode) {
		if !mode.wordMode {
			ic := spec.icon
			if mode.cancelIcon {
				ic = icons.Close
			}
			action.IconButton(action.IconSpec{
				Key:        spec.key,
				Icon:       ic,
				Label:      tipFn,
				Tooltip:    tipFn,
				Size:       22,
				IconSize:   12,
				Radius:     pal.Peek().RBtn,
				Active:     activeFn,
				Emphasis:   mode.emphasis,
				Badge:      badgeFn,
				Disabled:   disabledFn,
				ShrinkZero: true,
				OnClick:    spec.onClick,
			})
			return
		}
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        spec.key,
			Label:      tipFn,
			Tooltip:    tipFn,
			Tone:       primitive.ToneGhost,
			Radius:     primitive.RadiusBtn,
			Height:     22,
			Padding:    s.Padding(0, 6),
			Align:      s.Center,
			Justify:    s.Center,
			ShrinkZero: true,
			Disabled:   disabledFn,
			ExtraStyle: []s.Attr{
				s.Dynamic(func() s.Attr {
					if disabledFn() {
						return s.Opacity(0.40)
					}
					return s.Attr{}
				}),
			},
			OnClick: func() {
				if !snapMemo.Peek().disabled && spec.onClick != nil {
					spec.onClick()
				}
			},
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Icon(spec.icon).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Text), s.NoShrink(true))
					ui.Text(textFn).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(s.Palette.Text), s.SingleLine(true))
				})
			},
		})
	})
}

func (a *view) buildGitRepoPickerBar(tabID int, st *TabState) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	type pickerSnap struct {
		label      string
		count      int
		isWorktree bool
	}
	snapMemo := ui.NewMemo(func() pickerSnap {
		_ = panelRev.Get()
		entries := gitRepoPickerEntries(st, a.app.PanelSessionCWD())
		if len(entries) <= 1 {
			return pickerSnap{}
		}
		cur := entries[0]
		for _, ent := range entries {
			if sameGitScope(st.Cwd, st.Status.Root, ent.Path, ent.Path) {
				cur = ent
				break
			}
		}
		return pickerSnap{label: cur.Label, count: len(entries), isWorktree: cur.IsWorktree}
	})
	openReader := a.watchOverlayBool(func() bool { return st.RepoMenuOpen })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        fmt.Sprintf("git-repo-picker-%d", tabID),
		Label:      locales.GitRepoSwitch,
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusNone,
		FillWidth:  true,
		Height:     32,
		ShrinkZero: true,
		Padding:    s.Padding(0, 12),
		Active:     openReader,
		Expanded:   openReader,
		Ref:        &st.RepoMenuAnchor,
		ExtraStyle: []s.Attr{
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		},
		OnClick: a.onOverlayAction(func() { st.RepoMenuOpen = !st.RepoMenuOpen }),
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Icon(func() *ui.SVG {
					if snapMemo.Get().isWorktree {
						return icons.GitBranchPlus
					}
					return icons.Folder
				}).Style(s.Width(12.5), s.Height(12.5), s.TextColor(faintCol), s.NoShrink(true))
				ui.Text(func() string { return snapMemo.Get().label }).Style(
					s.FontSize(13),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				ui.Text(func() string {
					return fmt.Sprintf("%d", snapMemo.Get().count)
				}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(faintCol), s.NoShrink(true))
				anim.RotatingChevron(openReader, 12, faintCol, 0, false)
			})
		},
	})
}
