// panel_git_compare.go 承载双分支差异对比的数据加载、MergeBase 复用、虚拟列表渲染与分支选择器弹层。
package git

import (
	"context"
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) startGitBranchCompare(st *TabState, base, head string) {
	if st == nil || st.disposed || !st.Status.IsRepo || st.Status.Root == "" || base == "" || head == "" {
		return
	}
	st.EnsureMaps()
	st.CompareBase = base
	st.CompareHead = head
	st.CompareMergeBase = ""
	st.CompareTruncatedCount = 0
	st.CompareBaseMenuOpen = false
	st.CompareHeadMenuOpen = false
	st.CompareFiles = nil
	st.CompareOpenFiles, st.CompareGen = map[string]bool{}, st.CompareGen+1
	st.evictDiffCache("")
	update := a.app.RT.DispatchFn()
	if update == nil {
		st.CompareLoading = false
		a.app.PanelSignals().BumpGit()
		a.app.PanelSignals().BumpPanelModal()
		return
	}
	st.CompareLoading = true
	a.app.PanelSignals().BumpGit()
	a.app.PanelSignals().BumpPanelModal()
	gen, root, tabCtx := st.CompareGen, st.Status.Root, a.tabLifeCtx(st)
	go func() {
		res, err := gitutil.RefDiffFiles(tabCtx, root, base, head)
		update(func() {
			if st.disposed || st.CompareGen != gen || st.CompareBase != base || st.CompareHead != head {
				return
			}
			st.CompareLoading = false
			if err != nil {
				st.CompareFiles = nil
				st.CompareMergeBase = ""
				st.CompareTruncatedCount = 0
			} else {
				st.CompareFiles = res.Files
				st.CompareMergeBase = res.MergeBase
				st.CompareTruncatedCount = res.TruncatedCount
			}
			a.app.PanelSignals().BumpGit()
			if err == nil {
				a.notifyPopoutWindows()
			}
		})
	}()
}

func (a *view) loadGitCompareFileDiff(st *TabState, base, head, mergeBase string, ch gitutil.RefFileChange) {
	key := "r:" + base + ".." + head + ":" + ch.Path
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, ch.Added, ch.Removed, ch.Added+ch.Removed > 0, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.RefFileDiffDetail(ctx, root, base, head, mergeBase, fileCopy)
	})
}

func (a *view) toggleGitCompareFile(st *TabState, base, head string, ch gitutil.RefFileChange) {
	st.EnsureMaps()
	if st.CompareOpenFiles[ch.Path] {
		delete(st.CompareOpenFiles, ch.Path)
		st.evictDiffCache("")
		a.app.PanelSignals().BumpGit()
		return
	}
	st.CompareOpenFiles[ch.Path] = true
	a.loadGitCompareFileDiff(st, base, head, st.CompareMergeBase, ch)
	a.app.PanelSignals().BumpGit()
}

func (a *view) findGitCompareFile(st *TabState, path string) (gitutil.RefFileChange, bool) {
	for _, f := range st.CompareFiles {
		if f.Path == path {
			return f, true
		}
	}
	return gitutil.RefFileChange{Path: path}, false
}

func (a *view) flattenGitCompareRows(st *TabState) []gitFlatRow {
	if len(st.CompareFiles) == 0 {
		return nil
	}
	pair := st.CompareBase + ".." + st.CompareHead
	out := make([]gitFlatRow, 0, len(st.CompareFiles)+1)
	for _, f := range st.CompareFiles {
		out = append(out, gitFlatRow{
			kind:    gitFlatRowFile,
			repo:    pair,
			section: "compare",
			path:    f.Path,
			showDir: true,
		})
	}
	if st.CompareTruncatedCount > 0 {
		out = append(out, gitFlatRow{kind: gitFlatRowTruncated, repo: pair, section: "compare"})
	}
	return out
}

func (a *view) buildGitBranchCompareView(tabID int, st *TabState, canSplitFn func() bool) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	sc := kit.EnsureScroll(&st.BranchesScroll)
	ui.Column().Key(fmt.Sprintf("git-cmp-host-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(func() gitBrCmpKey {
			_ = panelRev.Get()
			return gitBrCmpKey{loading: st.CompareLoading, gen: st.CompareGen, count: len(st.CompareFiles)}
		}, func(ck gitBrCmpKey) {
			a.buildGitCompareHeader(tabID, st, ck.loading)
			a.buildGitCompareBranchPopovers(tabID, st)
			switch {
			case ck.loading:
				ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.GitBranchesComparing).Style(s.FontSize(13), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
			case ck.count == 0:
				ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.GitBranchesIdentical).Style(s.FontSize(13), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
			default:
				a.buildGitCompareFileList(tabID, st, sc, canSplitFn)
			}
		})
	})
}

func (a *view) buildGitCompareHeader(tabID int, st *TabState, loading bool) {
	pal := theme.Reader()
	var totalAdd, totalRem int
	for _, f := range st.CompareFiles {
		totalAdd += f.Added
		totalRem += f.Removed
	}
	ui.Row().Key(fmt.Sprintf("git-cmp-head-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10, 8, 10), s.Gap(4), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		action.IconButton(action.IconSpec{
			Key:        fmt.Sprintf("git-cmp-back-%d", tabID),
			Icon:       icons.ArrowLeft,
			Label:      locales.GitBranchesBack,
			Tooltip:    locales.GitBranchesBack,
			Size:       22,
			IconSize:   13,
			Radius:     pal.Peek().RBtn,
			ShrinkZero: true,
			OnClick: func() {
				st.CompareBase = ""
				st.CompareHead = ""
				st.CompareMergeBase = ""
				st.CompareFiles = nil
				st.CompareTruncatedCount = 0
				st.CompareOpenFiles = map[string]bool{}
				st.CompareBaseMenuOpen = false
				st.CompareHeadMenuOpen = false
				st.evictDiffCache("")
				a.app.PanelSignals().BumpGit()
				a.app.PanelSignals().BumpPanelModal()
			},
		})
		a.buildGitCompareBranchPicker(tabID, st, true, st.CompareBase)
		action.IconButton(action.IconSpec{
			Key:        fmt.Sprintf("git-cmp-swap-%d", tabID),
			Icon:       icons.ArrowRightLeft,
			Label:      locales.GitBranchesCompare,
			Tooltip:    locales.GitBranchesCompare,
			Size:       22,
			IconSize:   12,
			Radius:     pal.Peek().RBtn,
			ShrinkZero: true,
			OnClick: func() {
				a.startGitBranchCompare(st, st.CompareHead, st.CompareBase)
			},
		})
		a.buildGitCompareBranchPicker(tabID, st, false, st.CompareHead)
		ui.Spacer().Style(s.MinWidth(4))
		if !loading {
			gitDiffStatRow(totalAdd, totalRem, false)
		}
	})
}

func (a *view) buildGitCompareFileList(tabID int, st *TabState, sc *ui.ScrollState, canSplitFn func() bool) {
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	base, head, mergeBase := st.CompareBase, st.CompareHead, st.CompareMergeBase
	keyPrefix := "r:" + base + ".." + head + ":"
	listWrap := ui.Box().Key(fmt.Sprintf("git-cmp-wrap-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	wrapSize := listWrap.Size()
	listWrap.Children(func() {
		rowsMemo := ui.NewMemoFunc(func() []gitFlatRow {
			_ = panelRev.Get()
			return a.flattenGitCompareRows(st)
		}, slices.Equal)
		listEl := ui.List(rowsMemo, func(r gitFlatRow) gitFlatRow { return r }, func(row gitFlatRow, _ ui.ListRow) {
			if row.kind == gitFlatRowTruncated {
				buildGitTruncatedFooterRow(
					fmt.Sprintf("git-cmp-trunc-%d-%s", tabID, row.repo),
					watchRev(panelRev, func() int { return st.CompareTruncatedCount }),
				)
				return
			}
			path := row.path
			diffKey := keyPrefix + path
			a.buildGitDiffFileItem(gitDiffFileItemSpec{
				tabID:   tabID,
				st:      st,
				rowKey:  diffKey,
				diffKey: diffKey,
				path:    path,
				readItem: watchRev(panelRev, func() gitutil.DiffItem {
					fc, _ := a.findGitCompareFile(st, path)
					return refFileDiffItem(keyPrefix, fc)
				}),
				openFn:     watchRev(panelRev, func() bool { return st.CompareOpenFiles[path] }),
				indent:     10,
				showDir:    true,
				canSplitFn: canSplitFn,
				onToggle: func() {
					if fc, found := a.findGitCompareFile(st, path); found {
						a.toggleGitCompareFile(st, base, head, fc)
					}
				},
				onEnsureLoad: func() {
					if fc, found := a.findGitCompareFile(st, path); found {
						a.loadGitCompareFileDiff(st, base, head, mergeBase, fc)
					}
				},
			})
		}).EstimatedRowHeight(33).RowStyle(s.Radius(0)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 0, 12, 0))
		listEl.Key(fmt.Sprintf("git-cmp-list-%d", tabID)).TrackScroll(sc).Scrollbars(false)
		layout.AttachNativeListPhysics(fmt.Sprintf("git-cmp-scroll-%d", tabID), listWrap, listEl.Element, sc, layout.NativeScrollOptions{
			TopInset: 4, BottomInset: func() float32 { return 4 },
		})
		buildGitScrollFades(
			fmt.Sprintf("git-cmp-fade-%d", tabID), sc, wrapSize, pal,
			watchRev(panelRev, func() bool { return len(st.CompareOpenFiles) == 0 }),
		)
	})
}

func (a *view) buildGitCompareBranchPicker(tabID int, st *TabState, isBase bool, currentBranch string) {
	side := "head"
	anchorRef := &st.CompareHeadAnchor
	openFn := a.watchOverlayBool(func() bool { return st.CompareHeadMenuOpen })
	if isBase {
		side = "base"
		anchorRef = &st.CompareBaseAnchor
		openFn = a.watchOverlayBool(func() bool { return st.CompareBaseMenuOpen })
	}
	*anchorRef = action.Button(action.ButtonSpec{
		Key:          fmt.Sprintf("git-cmp-pick-%s-%d", side, tabID),
		Label:        func() string { return currentBranch },
		Tooltip:      func() string { return currentBranch },
		Icon:         icons.GitBranch,
		TrailingIcon: icons.ChevronDown,
		IconSize:     11.5,
		Tone:         action.ToneGhost,
		Size:         action.SizeSM,
		FontWeight:   500,
		MaxWidth:     150,
		Expanded:     openFn,
		HasExpanded:  true,
		OnClick: a.onOverlayAction(func() {
			if isBase {
				st.CompareBaseMenuOpen = !st.CompareBaseMenuOpen
				st.CompareHeadMenuOpen = false
			} else {
				st.CompareHeadMenuOpen = !st.CompareHeadMenuOpen
				st.CompareBaseMenuOpen = false
			}
		}),
	})
}

func (a *view) buildGitCompareBranchPopovers(tabID int, st *TabState) {
	renderPicker := func(isBase bool) {
		side := "head"
		if isBase {
			side = "base"
		}
		overlay.PopoverHost(func() bool {
			_ = a.app.PanelSignals().WatchPanelModal()
			if isBase {
				return st.CompareBaseMenuOpen
			}
			return st.CompareHeadMenuOpen
		}, func() {
			anchor := st.CompareHeadAnchor
			selected := st.CompareHead
			if isBase {
				anchor = st.CompareBaseAnchor
				selected = st.CompareBase
			}
			locals, remotes := gitCompareBranchChoices(st)
			overlay.Popover(overlay.PopoverSpec{
				Key:       fmt.Sprintf("git-cmp-menu-%s-%d", side, tabID),
				Anchor:    anchor,
				Placement: overlay.PlacementBottom,
				Align:     overlay.AlignStart,
				Width:     overlay.PopoverWidthDefault,
				MaxHeight: 260,
				Label:     locales.GitBranchesCompare,
				OnClose: a.onOverlayAction(func() {
					if isBase {
						st.CompareBaseMenuOpen = false
					} else {
						st.CompareHeadMenuOpen = false
					}
				}),
				Body: func(ui.Element) {
					emitList := func(sectionTitle func() string, items []string) {
						if len(items) == 0 {
							return
						}
						overlay.MenuSection("", sectionTitle, 4)
						for _, br := range items {
							branchName := br
							overlay.MenuItem(overlay.MenuItemSpec{
								Key:      fmt.Sprintf("git-cmp-opt-%s-%d-%s", side, tabID, branchName),
								Title:    func() string { return branchName },
								Icon:     icons.GitBranch,
								IconSize: 12,
								Selected: func() bool { return branchName == selected },
								OnClick: func() {
									nextBase, nextHead := st.CompareBase, st.CompareHead
									if isBase {
										nextBase = branchName
									} else {
										nextHead = branchName
									}
									a.startGitBranchCompare(st, nextBase, nextHead)
								},
							})
						}
					}
					emitList(locales.GitBranchesLocal, locals)
					if len(locals) > 0 && len(remotes) > 0 {
						overlay.MenuSeparator()
					}
					emitList(locales.GitBranchesRemote, remotes)
				},
			})
		})
	}
	renderPicker(true)
	renderPicker(false)
}
