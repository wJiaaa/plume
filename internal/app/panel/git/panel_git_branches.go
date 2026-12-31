// panel_git_branches.go 渲染对齐 Electron BranchesView 的本地/远程分支列表、过滤框与新建分支交互。
package git

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) loadGitBranches(st *TabState, force bool) {
	if st == nil || st.disposed || !st.Status.IsRepo || st.Status.Root == "" || (!force && (st.BranchesLoaded || st.BranchesLoading)) {
		return
	}
	st.BranchesGen++
	gen, root := st.BranchesGen, st.Status.Root
	update := a.app.RT.DispatchFn()
	if update == nil {
		st.BranchesLoading = false
		return
	}
	st.BranchesLoading = true
	tabCtx := a.tabLifeCtx(st)
	go func() {
		list, err := gitutil.ListBranches(tabCtx, root)
		update(func() {
			if st.disposed || st.BranchesGen != gen {
				return
			}
			st.BranchesLoading, st.BranchesLoaded, st.Branches = false, true, list
			if err != nil {
				st.Branches = gitutil.BranchList{}
			}
			a.app.PanelSignals().BumpGit()
			if err == nil {
				a.notifyPopoutWindows()
			}
		})
	}()
}

func gitCompareBranchChoices(st *TabState) (locals []string, remotes []string) {
	if st == nil {
		return nil, nil
	}
	seen := map[string]bool{}
	for _, br := range st.Branches.Local {
		if br != "" && !seen[br] {
			seen[br] = true
			locals = append(locals, br)
		}
	}
	if up := strings.TrimSpace(st.Status.Upstream); up != "" && !seen[up] {
		seen[up] = true
		remotes = append(remotes, up)
	}
	for _, br := range st.Branches.Remote {
		if br != "" && !seen[br] {
			seen[br] = true
			remotes = append(remotes, br)
		}
	}
	return locals, remotes
}

func defaultGitComparePair(st *TabState) (base, head string, ok bool) {
	locals, remotes := gitCompareBranchChoices(st)
	all := make([]string, 0, len(locals)+len(remotes))
	all = append(all, locals...)
	all = append(all, remotes...)
	if len(all) < 2 {
		return "", "", false
	}
	head = cmp.Or(st.Branches.Current, st.Status.Branch, all[0])
	for _, cand := range all {
		if cand != head {
			return cand, head, true
		}
	}
	return "", "", false
}

func (a *view) submitGitNewBranch(st *TabState) {
	if st == nil {
		return
	}
	name := strings.TrimSpace(st.NewBranchName)
	if name == "" {
		return
	}
	a.runGitMutation(st, locales.GitBranchesNew(), func(ctx context.Context, root string) error {
		return gitutil.CreateBranch(ctx, root, name)
	}, func() {
		st.CreatingBranch = false
		st.NewBranchName = ""
		a.loadGitBranches(st, true)
	})
}

type (
	gitBrViewKey struct {
		loading          bool
		cmpBase, cmpHead string
	}
	gitBrCmpKey struct {
		loading    bool
		gen, count int
	}
	gitBrWTKey struct {
		n         int
		root, cwd string
	}
)

type gitBranchFlatKind uint8

const (
	gitBranchRowLocal gitBranchFlatKind = iota
	gitBranchRowRemoteHeader
	gitBranchRowRemote
)

type gitBranchFlatRow struct {
	kind gitBranchFlatKind
	name string
}

func (a *view) buildGitBranchesView(tabID int, st *TabState) {
	c, pal, panelRev := ui.Current(), theme.Reader(), a.app.PanelSignals().GitRev
	if !st.BranchesLoaded && !st.BranchesLoading {
		c.Post(func() { a.loadGitBranches(st, false) })
	}
	host := ui.Column().Key(fmt.Sprintf("git-br-wrap-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	hostSize := host.Size()
	canSplitMemo := ui.NewMemo(func() bool { return a.gitCanSplitWidth(hostSize.Get().Width) })

	host.Children(func() {
		ui.DynamicOn(func() gitBrViewKey {
			_ = panelRev.Get()
			return gitBrViewKey{loading: st.BranchesLoading && len(st.Branches.Local) == 0 && len(st.Branches.Remote) == 0, cmpBase: st.CompareBase, cmpHead: st.CompareHead}
		}, func(bk gitBrViewKey) {
			if bk.loading {
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.CommonLoading).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
				return
			}
			if bk.cmpBase != "" && bk.cmpHead != "" {
				a.buildGitBranchCompareView(tabID, st, canSplitMemo.Get)
				return
			}
			a.buildGitBranchListView(tabID, st)
		})
	})
}

func filterGitBranches(st *TabState, query string) (locals, remotes []string) {
	q := strings.ToLower(strings.TrimSpace(query))
	matches := func(name string) bool {
		return q == "" || strings.Contains(strings.ToLower(name), q)
	}
	for _, br := range st.Branches.Local {
		if matches(br) {
			locals = append(locals, br)
		}
	}
	allRemotes := st.Branches.Remote
	if up := strings.TrimSpace(st.Status.Upstream); up != "" && !slices.Contains(allRemotes, up) {
		allRemotes = append([]string{up}, allRemotes...)
	}
	for _, br := range allRemotes {
		if matches(br) {
			remotes = append(remotes, br)
		}
	}
	return locals, remotes
}

func (a *view) buildGitBranchListView(tabID int, st *TabState) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	sc := kit.EnsureScroll(&st.BranchesScroll)
	filterSig := ui.NewSignal(st.BranchFilter)
	firstSync := true
	ui.Watch(panelRev.Get, func(_, _ uint64) {
		if firstSync {
			firstSync = false
			return
		}
		if filterSig.Peek() != st.BranchFilter {
			filterSig.Set(st.BranchFilter)
		}
	})

	ui.Column().Key(fmt.Sprintf("git-br-list-host-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		a.buildGitBranchListHeader(tabID, st, filterSig)

		rowsMemo := ui.NewMemoFunc(func() []gitBranchFlatRow {
			_ = panelRev.Get()
			locals, remotes := filterGitBranches(st, filterSig.Get())
			out := make([]gitBranchFlatRow, 0, len(locals)+len(remotes)+1)
			for _, br := range locals {
				out = append(out, gitBranchFlatRow{kind: gitBranchRowLocal, name: br})
			}
			if len(remotes) > 0 {
				out = append(out, gitBranchFlatRow{kind: gitBranchRowRemoteHeader})
				for _, br := range remotes {
					out = append(out, gitBranchFlatRow{kind: gitBranchRowRemote, name: br})
				}
			}
			return out
		}, slices.Equal)

		remoteCountMemo := ui.NewMemo(func() int {
			_ = panelRev.Get()
			_, remotes := filterGitBranches(st, filterSig.Get())
			return len(remotes)
		})

		listWrap := ui.Box().Key(fmt.Sprintf("git-br-list-wrap-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		wrapSize := listWrap.Size()
		listWrap.Children(func() {
			ui.Show(func() bool { return len(rowsMemo.Get()) == 0 && strings.TrimSpace(filterSig.Get()) != "" }, func() {
				ui.Box().Style(s.Width(s.Fill), s.Padding(20, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.GitBranchesFilterEmpty).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
			}, func() {
				listEl := ui.List(rowsMemo, func(r gitBranchFlatRow) gitBranchFlatRow { return r }, func(row gitBranchFlatRow, _ ui.ListRow) {
					if row.kind == gitBranchRowRemoteHeader {
						buildGitRemoteBranchGroupHeader(remoteCountMemo.Get)
						return
					}
					a.buildGitBranchRow(tabID, st, row.name, row.kind == gitBranchRowRemote)
				}).RowHeight(30).RowStyle(s.Radius(0)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 6, 10, 6))
				listEl.Key(fmt.Sprintf("git-br-list-%d", tabID)).TrackScroll(sc).Scrollbars(false)
				layout.AttachNativeListPhysics(fmt.Sprintf("git-br-scroll-%d", tabID), listWrap, listEl.Element, sc, layout.NativeScrollOptions{
					TopInset: 4, BottomInset: func() float32 { return 4 },
				})
				buildGitScrollFades(fmt.Sprintf("git-br-fade-%d", tabID), sc, wrapSize, pal, func() bool { return true })
			})
		})
	})
}

func (a *view) buildGitBranchListHeader(tabID int, st *TabState, filterSig *ui.Signal[string]) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	creatingMemo := ui.NewMemo(watchRev(panelRev, func() bool { return st.CreatingBranch }))
	busyFn := a.gitBusyReader(st)

	ui.Column().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 6, 4, 6)).Children(func() {
		ui.Show(watchRev(panelRev, func() bool { return len(st.Worktrees) > 1 }), func() {
			ui.DynamicOn(func() gitBrWTKey {
				_ = panelRev.Get()
				return gitBrWTKey{n: len(st.Worktrees), root: st.Status.Root, cwd: st.Cwd}
			}, func(gitBrWTKey) {
				buildGitPlainGroupHeader(locales.GitBranchesWorkspace, func() int {
					_ = panelRev.Get()
					return len(st.Worktrees)
				}, nil)
				for i, wt := range st.Worktrees {
					a.buildGitCheckoutRow(tabID, fmt.Sprintf("git-chk-%d-%d", tabID, i), st, wt)
				}
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 6, 4, 6), s.Gap(6), s.Align(s.Center)).Children(func() {
			faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
			ui.Text(locales.GitBranchesLocal).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(faintCol), s.SingleLine(true), s.NoShrink(true))
			ui.Text(func() string {
				_ = panelRev.Get()
				locals, _ := filterGitBranches(st, filterSig.Get())
				return fmt.Sprintf("%d", len(locals))
			}).Style(
				s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(faintCol), s.SingleLine(true), s.NoShrink(true),
			)
			ui.Spacer().Style(s.MinWidth(4))
			ui.Show(watchRev(panelRev, func() bool {
				_, _, ok := defaultGitComparePair(st)
				return ok
			}), func() {
				action.IconButton(action.IconSpec{
					Key:        fmt.Sprintf("git-br-cmp-any-%d", tabID),
					Icon:       icons.GitCompare,
					Label:      locales.GitBranchesCompare,
					Tooltip:    locales.GitBranchesCompare,
					Size:       22,
					IconSize:   12.5,
					Radius:     pal.Peek().RBtn,
					Disabled:   busyFn,
					ShrinkZero: true,
					OnClick: func() {
						if base, head, ok := defaultGitComparePair(st); ok {
							a.startGitBranchCompare(st, base, head)
						}
					},
				})
			})
			newTipFn := func() string {
				if creatingMemo.Get() {
					return locales.GitBranchesCancelNew()
				}
				return locales.GitBranchesNew()
			}
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        fmt.Sprintf("git-br-new-toggle-%d", tabID),
				Label:      newTipFn,
				Tooltip:    newTipFn,
				Tone:       primitive.ToneGhost,
				Radius:     primitive.RadiusBtn,
				Width:      22,
				Height:     22,
				ShrinkZero: true,
				Align:      s.Center,
				Justify:    s.Center,
				Disabled:   busyFn,
				OnClick: func() {
					st.CreatingBranch, st.NewBranchName = !st.CreatingBranch, ""
					a.app.PanelSignals().BumpGit()
				},
				Children: func(ist primitive.InteractiveState) {
					ui.Icon(func() *ui.SVG {
						if creatingMemo.Get() {
							return icons.Close
						}
						return icons.GitBranchPlus
					}).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(ist.IconColor))
				},
			})
		})

		ui.Show(creatingMemo.Get, func() {
			a.buildGitNewBranchForm(tabID, st, busyFn)
		})

		a.buildGitBranchFilterInput(tabID, st, filterSig)
	})
}

func (a *view) buildGitNewBranchForm(tabID int, st *TabState, busyFn func() bool) {
	pal := theme.Reader()
	nameSig := ui.NewSignal(st.NewBranchName)
	blankMemo := ui.NewMemo(func() bool { return strings.TrimSpace(nameSig.Get()) == "" })
	ui.Row().Key(fmt.Sprintf("git-br-new-form-%d", tabID)).Style(s.Width(s.Fill), s.Padding(0, 4, 6, 4), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 10), s.Align(s.Center),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card)) }),
		).Children(func() {
			in := ui.TextInputBase(nameSig).Placeholder(locales.GitBranchesNamePlaceholder).
				OnChange(func() { st.NewBranchName = nameSig.Peek() }).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter && strings.TrimSpace(k.Text()) != "" {
						st.NewBranchName = k.Text()
						a.submitGitNewBranch(st)
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.CreatingBranch, st.NewBranchName = false, ""
						a.app.PanelSignals().BumpGit()
						return true
					}
					return false
				})
			in.Key(fmt.Sprintf("git-br-new-in-%d", tabID)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12.5),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.TextColor(cur.Ink), s.PlaceholderColor(cur.InkFaint)) }),
			).Label(locales.GitBranchesNew).AutoFocus().Ref(&st.NewBranchInput)
		})
		action.Button(action.ButtonSpec{
			Key:      fmt.Sprintf("git-br-new-ok-%d", tabID),
			Label:    locales.GitBranchesCreateAndSwitch,
			Tooltip:  locales.GitBranchesCreateAndSwitch,
			Icon:     icons.GitBranchPlus,
			IconSize: 13.5,
			Tone:     action.TonePrimary,
			Size:     action.SizeSM,
			Disabled: func() bool { return busyFn() || blankMemo.Get() },
			OnClick: func() {
				st.NewBranchName = nameSig.Peek()
				a.submitGitNewBranch(st)
			},
		})
	})
}

func (a *view) buildGitBranchFilterInput(tabID int, st *TabState, filterSig *ui.Signal[string]) {
	pal := theme.Reader()
	ui.Row().Key(fmt.Sprintf("git-br-filter-wrap-%d", tabID)).Style(
		s.Width(s.Fill), s.Padding(2, 4, 4, 4), s.Align(s.Center),
	).Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 8), s.Gap(6), s.Align(s.Center), s.BorderWidth(1),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Icon(icons.Search).Style(s.Width(12), s.Height(12), s.NoShrink(true),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
			in := ui.TextInputBase(filterSig).Placeholder(locales.GitBranchesFilterPlaceholder).
				OnChange(func() { st.BranchFilter = filterSig.Peek() }).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape && filterSig.Peek() != "" {
						filterSig.Set("")
						st.BranchFilter = ""
						return true
					}
					return false
				})
			in.Key(fmt.Sprintf("git-br-filter-in-%d", tabID)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.TextColor(cur.Ink), s.PlaceholderColor(cur.InkFaint)) }),
			).Label(locales.GitBranchesFilterPlaceholder).Ref(&st.BranchFilterInput)
			ui.Show(func() bool { return filterSig.Get() != "" }, func() {
				action.IconButton(action.IconSpec{
					Key:        fmt.Sprintf("git-br-filter-clear-%d", tabID),
					Icon:       icons.Close,
					Label:      locales.GitP8CommentsClear,
					Tooltip:    locales.GitP8CommentsClear,
					Size:       18,
					IconSize:   11,
					Radius:     pal.Peek().RSM,
					ShrinkZero: true,
					OnClick: func() {
						filterSig.Set("")
						st.BranchFilter = ""
					},
				})
			})
		})
	})
}
