// panel_git_branches.go 渲染对齐 Electron BranchesView 的本地/远程分支列表、新建分支、删除与双分支 Diff 对比视图。
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/layout"
)

func (a *app) loadGitBranches(st *gitPanelState, force bool) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	if !force && (st.branchesLoaded || st.branchesLoading) {
		return
	}
	st.branchesLoading = true
	st.branchesGen++
	gen := st.branchesGen
	root := st.status.Root
	update := a.update
	go func() {
		list, err := gitutil.ListBranches(context.Background(), root)
		update(func() {
			if st.branchesGen != gen {
				return
			}
			st.branchesLoading = false
			st.branchesLoaded = true
			if err != nil {
				st.branches = gitutil.BranchList{}
				return
			}
			st.branches = list
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) startGitBranchCompare(st *gitPanelState, base, head string) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" || base == "" || head == "" {
		return
	}
	st.ensureMaps()
	st.compareBase = base
	st.compareHead = head
	st.compareLoading = true
	st.compareFiles = nil
	st.compareOpenFiles = map[string]bool{}
	st.compareGen++
	gen := st.compareGen
	root := st.status.Root
	update := a.update
	go func() {
		files, err := gitutil.RefDiffFiles(context.Background(), root, base, head)
		update(func() {
			if st.compareGen != gen || st.compareBase != base || st.compareHead != head {
				return
			}
			st.compareLoading = false
			if err != nil {
				st.compareFiles = nil
				return
			}
			st.compareFiles = files
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) toggleGitCompareFile(st *gitPanelState, base, head string, ch gitutil.RefFileChange) {
	st.ensureMaps()
	key := "r:" + base + ".." + head + ":" + ch.Path
	if st.compareOpenFiles[ch.Path] {
		delete(st.compareOpenFiles, ch.Path)
		return
	}
	st.compareOpenFiles[ch.Path] = true
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.RefFileDiffDetail(ctx, root, base, head, fileCopy)
	})
}

func (a *app) submitGitNewBranch(st *gitPanelState) {
	if st == nil {
		return
	}
	name := strings.TrimSpace(st.newBranchName)
	if name == "" {
		return
	}
	a.runGitMutation(st, locales.GitBranchesNew(), func(ctx context.Context, root string) error {
		return gitutil.CreateBranch(ctx, root, name)
	}, func() {
		st.creatingBranch = false
		st.newBranchName = ""
		a.loadGitBranches(st, true)
	})
}

func (a *app) buildGitBranchesView(c *ui.Context, tab *panelTab, st *gitPanelState, p palette) {
	m := locales.In(c.Locale())
	if !st.branchesLoaded && !st.branchesLoading {
		a.loadGitBranches(st, false)
	}
	if st.branchesLoading && len(st.branches.Local) == 0 && len(st.branches.Remote) == 0 {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
			ui.Text(c, m.CommonLoading()).FontSize(12.5).TextColor(p.inkFaint)
		})
		return
	}

	host := ui.Box(c.Key(fmt.Sprintf("git-br-wrap-%d", tab.id))).Grow(1).MinHeight(0).FillWidth()
	canSplit := host.Bounds().W == 0 || host.Bounds().W >= gitSplitMinWidth

	host.Children(func() {
		scroll := ui.Scroll(c.Key(fmt.Sprintf("git-br-scroll-%d", tab.id))).Fill().
			TrackScroll(&st.branchesScroll).ScrollbarStyle(layout.ScrollbarStyle(p.core))
		scroll.Children(func() {
			ui.Column(c.Key(fmt.Sprintf("git-br-list-%d", tab.id))).FillWidth().Padding(4, 6, 10, 6).Children(func() {
				if st.compareBase != "" && st.compareHead != "" {
					a.buildGitBranchCompareView(c, tab.id, st, canSplit, p, m)
					return
				}
				a.buildGitBranchListView(c, tab.id, st, p, m)
			})
		})
		buildGitScrollFades(c, fmt.Sprintf("git-br-fade-%d", tab.id), &st.branchesScroll, host.Bounds().H, p.shell, len(st.compareOpenFiles) == 0)
	})
}

func (a *app) buildGitBranchCompareView(c *ui.Context, tabID int, st *gitPanelState, canSplit bool, p palette, m locales.Messages) {
	var totalAdd, totalRem int
	for _, f := range st.compareFiles {
		totalAdd += f.Added
		totalRem += f.Removed
	}
	ui.Row(c.Key(fmt.Sprintf("git-cmp-head-%d", tabID))).FillWidth().Padding(6, 4, 8, 4).Gap(6).
		Margin(0, 0, 4, 0).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
		iconButton(c, p, iconButtonSpec{
			key:        fmt.Sprintf("git-cmp-back-%d", tabID),
			icon:       iconArrowLeft,
			label:      m.GitBranchesBack(),
			tooltip:    m.GitBranchesBack(),
			size:       22,
			iconSize:   13,
			radius:     p.rBtn,
			shrinkZero: true,
			onClick: func() {
				st.compareBase = ""
				st.compareHead = ""
				st.compareFiles = nil
			},
		})
		ui.Text(c, st.compareBase).FontSize(13).TextColor(p.ink).SingleLine().Shrink(1).MinWidth(0)
		ui.Text(c, "→").FontSize(12.5).TextColor(p.inkFaint).SingleLine().Shrink(0)
		ui.Text(c, st.compareHead).FontSize(13).TextColor(p.ink).SingleLine().Shrink(1).MinWidth(0)
		ui.Spacer(c).MinWidth(4)
		if !st.compareLoading {
			gitDiffStatRow(c, p, totalAdd, totalRem, false)
		}
	})

	switch {
	case st.compareLoading:
		ui.Box(c).FillWidth().Padding(24, 12).Center().Children(func() {
			ui.Text(c, m.GitBranchesComparing()).FontSize(13).TextColor(p.inkFaint)
		})
	case len(st.compareFiles) == 0:
		ui.Box(c).FillWidth().Padding(24, 12).Center().Children(func() {
			ui.Text(c, m.GitBranchesIdentical()).FontSize(13).TextColor(p.inkFaint)
		})
	default:
		for _, f := range st.compareFiles {
			fc := f
			item := gitutil.DiffItem{
				Key:     "r:" + st.compareBase + ".." + st.compareHead + ":" + fc.Path,
				Path:    fc.Path,
				OldPath: fc.OldPath,
				Status:  fc.Status,
				Added:   fc.Added,
				Removed: fc.Removed,
				Binary:  fc.Binary,
			}
			a.buildGitDiffFileItem(c, tabID, st, item, st.compareOpenFiles[fc.Path], 10, true, canSplit, func() {
				a.toggleGitCompareFile(st, st.compareBase, st.compareHead, fc)
			}, nil, p)
		}
	}
}

func (a *app) buildGitBranchListView(c *ui.Context, tabID int, st *gitPanelState, p palette, m locales.Messages) {
	current := st.branches.Current
	if current == "" {
		current = st.status.Branch
	}

	if len(st.worktrees) > 1 {
		buildGitPlainGroupHeader(c, m.GitBranchesWorkspace(), len(st.worktrees), p, nil)
		for i, wt := range st.worktrees {
			a.buildGitCheckoutRow(c, fmt.Sprintf("git-chk-%d-%d", tabID, i), st, wt, p, m)
		}
	}

	buildGitPlainGroupHeader(c, m.GitBranchesLocal(), len(st.branches.Local), p, func() {
		ic := iconGitBranchPlus
		tip := m.GitBranchesNew()
		if st.creatingBranch {
			ic = iconClose
			tip = m.GitBranchesCancelNew()
		}
		iconButton(c, p, iconButtonSpec{
			key:        fmt.Sprintf("git-br-new-toggle-%d", tabID),
			icon:       ic,
			label:      tip,
			tooltip:    tip,
			size:       22,
			iconSize:   13,
			radius:     p.rBtn,
			disabled:   st.busy,
			shrinkZero: true,
			onClick: func() {
				st.creatingBranch = !st.creatingBranch
				st.newBranchName = ""
				if st.creatingBranch {
					st.newBranchInput.Focus(c)
				}
			},
		})
	})

	if st.creatingBranch {
		ui.Row(c.Key(fmt.Sprintf("git-br-new-form-%d", tabID))).FillWidth().Padding(0, 4, 6, 4).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Height(26).Padding(0, 10).Radius(p.rBtn).Background(p.card).AlignItems(ui.Center).Children(func() {
				in := ui.TextInputBase(c.Key(fmt.Sprintf("git-br-new-in-%d", tabID)), &st.newBranchName).
					Label(m.GitBranchesNew()).Placeholder(m.GitBranchesNamePlaceholder()).PlaceholderColor(p.inkFaint).
					FontSize(12.5).TextColor(p.ink).Grow(1).MinWidth(0).Bind(&st.newBranchInput)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter && strings.TrimSpace(st.newBranchName) != "" {
						a.submitGitNewBranch(st)
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.creatingBranch = false
						st.newBranchName = ""
						return true
					}
					return false
				})
			})
			actionButton(c, p, actionButtonSpec{
				key:      fmt.Sprintf("git-br-new-ok-%d", tabID),
				label:    m.GitBranchesCreateAndSwitch(),
				tooltip:  m.GitBranchesCreateAndSwitch(),
				icon:     iconGitBranchPlus,
				iconSize: 13.5,
				tone:     actionTonePrimary,
				size:     actionSizeSM,
				disabled: st.busy || strings.TrimSpace(st.newBranchName) == "",
				onClick:  func() { a.submitGitNewBranch(st) },
			})
		})
	}

	for _, br := range st.branches.Local {
		a.buildGitBranchRow(c, tabID, st, br, br == current, false, current, p, m)
	}

	// 将上游分支补回远端比较列表，便于直接对比本地与上游差异（对齐 BranchesView.tsx）。
	remotes := st.branches.Remote
	if up := st.status.Upstream; up != "" {
		found := false
		for _, r := range remotes {
			if r == up {
				found = true
				break
			}
		}
		if !found {
			remotes = append([]string{up}, remotes...)
		}
	}
	if len(remotes) > 0 {
		buildGitPlainGroupHeader(c, m.GitBranchesRemote(), len(remotes), p, nil)
		for _, br := range remotes {
			a.buildGitBranchRow(c, tabID, st, br, false, true, current, p, m)
		}
	}
}
