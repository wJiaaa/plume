// panel_git_branches.go 渲染对齐 Electron BranchesView 的本地/远程分支列表、新建分支、删除与双分支 Diff 对比视图。
package git

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) loadGitBranches(st *state.GitPanelState, force bool) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	if !force && (st.BranchesLoaded || st.BranchesLoading) {
		return
	}
	st.BranchesLoading = true
	st.BranchesGen++
	gen := st.BranchesGen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		list, err := gitutil.ListBranches(context.Background(), root)
		update(func() {
			if st.BranchesGen != gen {
				return
			}
			st.BranchesLoading = false
			st.BranchesLoaded = true
			if err != nil {
				st.Branches = gitutil.BranchList{}
				return
			}
			st.Branches = list
			a.host.NotifyPopoutWindows()
		})
	}()
}

func (a *view) startGitBranchCompare(st *state.GitPanelState, base, head string) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" || base == "" || head == "" {
		return
	}
	st.EnsureMaps()
	st.CompareBase = base
	st.CompareHead = head
	st.CompareLoading = true
	st.CompareFiles = nil
	st.CompareOpenFiles = map[string]bool{}
	st.CompareGen++
	gen := st.CompareGen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		files, err := gitutil.RefDiffFiles(context.Background(), root, base, head)
		update(func() {
			if st.CompareGen != gen || st.CompareBase != base || st.CompareHead != head {
				return
			}
			st.CompareLoading = false
			if err != nil {
				st.CompareFiles = nil
				return
			}
			st.CompareFiles = files
			a.host.NotifyPopoutWindows()
		})
	}()
}

func (a *view) toggleGitCompareFile(st *state.GitPanelState, base, head string, ch gitutil.RefFileChange) {
	st.EnsureMaps()
	key := "r:" + base + ".." + head + ":" + ch.Path
	if st.CompareOpenFiles[ch.Path] {
		delete(st.CompareOpenFiles, ch.Path)
		return
	}
	st.CompareOpenFiles[ch.Path] = true
	fileCopy := ch
	a.loadGitDiffCacheEntry(st, key, ch.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.RefFileDiffDetail(ctx, root, base, head, fileCopy)
	})
}

func (a *view) submitGitNewBranch(st *state.GitPanelState) {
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

func (a *view) buildGitBranchesView(c *ui.Context, tab *state.PanelTab, st *state.GitPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	if !st.BranchesLoaded && !st.BranchesLoading {
		a.loadGitBranches(st, false)
	}
	if st.BranchesLoading && len(st.Branches.Local) == 0 && len(st.Branches.Remote) == 0 {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
			ui.Text(c, m.CommonLoading()).FontSize(12.5).TextColor(p.InkFaint)
		})
		return
	}

	host := ui.Box(c.Key(fmt.Sprintf("git-br-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
	canSplit := host.Bounds().W == 0 || host.Bounds().W >= gitSplitMinWidth

	host.Children(func() {
		layout.NativeScroll(c, p, fmt.Sprintf("git-br-scroll-%d", tab.Id), &st.BranchesScroll, layout.NativeScrollOptions{
			Reduced:     a.ReduceMotion(c),
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c.Key(fmt.Sprintf("git-br-list-%d", tab.Id))).FillWidth().Padding(4, 6, 10, 6).Children(func() {
				if st.CompareBase != "" && st.CompareHead != "" {
					a.buildGitBranchCompareView(c, tab.Id, st, canSplit, p, m)
					return
				}
				a.buildGitBranchListView(c, tab.Id, st, p, m)
			})
		}).Fill()
		buildGitScrollFades(c, fmt.Sprintf("git-br-fade-%d", tab.Id), &st.BranchesScroll, host.Bounds().H, p.Shell, len(st.CompareOpenFiles) == 0)
	})
}

func (a *view) buildGitBranchCompareView(c *ui.Context, tabID int, st *state.GitPanelState, canSplit bool, p theme.Palette, m locales.Messages) {
	var totalAdd, totalRem int
	for _, f := range st.CompareFiles {
		totalAdd += f.Added
		totalRem += f.Removed
	}
	ui.Row(c.Key(fmt.Sprintf("git-cmp-head-%d", tabID))).FillWidth().Padding(6, 4, 8, 4).Gap(6).
		Margin(0, 0, 4, 0).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        fmt.Sprintf("git-cmp-back-%d", tabID),
			Icon:       icons.ArrowLeft,
			Label:      m.GitBranchesBack(),
			Tooltip:    m.GitBranchesBack(),
			Size:       22,
			IconSize:   13,
			Radius:     p.RBtn,
			ShrinkZero: true,
			OnClick: func() {
				st.CompareBase = ""
				st.CompareHead = ""
				st.CompareFiles = nil
			},
		})
		ui.Text(c, st.CompareBase).FontSize(13).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		ui.Text(c, "→").FontSize(12.5).TextColor(p.InkFaint).SingleLine().Shrink(0)
		ui.Text(c, st.CompareHead).FontSize(13).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
		ui.Spacer(c).MinWidth(4)
		if !st.CompareLoading {
			gitDiffStatRow(c, p, totalAdd, totalRem, false)
		}
	})

	switch {
	case st.CompareLoading:
		ui.Box(c).FillWidth().Padding(24, 12).Center().Children(func() {
			ui.Text(c, m.GitBranchesComparing()).FontSize(13).TextColor(p.InkFaint)
		})
	case len(st.CompareFiles) == 0:
		ui.Box(c).FillWidth().Padding(24, 12).Center().Children(func() {
			ui.Text(c, m.GitBranchesIdentical()).FontSize(13).TextColor(p.InkFaint)
		})
	default:
		for _, f := range st.CompareFiles {
			fc := f
			item := gitutil.DiffItem{
				Key:     "r:" + st.CompareBase + ".." + st.CompareHead + ":" + fc.Path,
				Path:    fc.Path,
				OldPath: fc.OldPath,
				Status:  fc.Status,
				Added:   fc.Added,
				Removed: fc.Removed,
				Binary:  fc.Binary,
			}
			a.buildGitDiffFileItem(c, tabID, st, item, st.CompareOpenFiles[fc.Path], 10, true, canSplit, false, func() {
				a.toggleGitCompareFile(st, st.CompareBase, st.CompareHead, fc)
			}, nil, p)
		}
	}
}

func (a *view) buildGitBranchListView(c *ui.Context, tabID int, st *state.GitPanelState, p theme.Palette, m locales.Messages) {
	current := st.Branches.Current
	if current == "" {
		current = st.Status.Branch
	}

	if len(st.Worktrees) > 1 {
		buildGitPlainGroupHeader(c, m.GitBranchesWorkspace(), len(st.Worktrees), p, nil)
		for i, wt := range st.Worktrees {
			a.buildGitCheckoutRow(c, fmt.Sprintf("git-chk-%d-%d", tabID, i), st, wt, p, m)
		}
	}

	buildGitPlainGroupHeader(c, m.GitBranchesLocal(), len(st.Branches.Local), p, func() {
		ic := icons.GitBranchPlus
		tip := m.GitBranchesNew()
		if st.CreatingBranch {
			ic = icons.Close
			tip = m.GitBranchesCancelNew()
		}
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        fmt.Sprintf("git-br-new-toggle-%d", tabID),
			Icon:       ic,
			Label:      tip,
			Tooltip:    tip,
			Size:       22,
			IconSize:   13,
			Radius:     p.RBtn,
			Disabled:   st.Busy,
			ShrinkZero: true,
			OnClick: func() {
				st.CreatingBranch = !st.CreatingBranch
				st.NewBranchName = ""
				if st.CreatingBranch {
					st.NewBranchInput.Focus(c)
				}
			},
		})
	})

	if st.CreatingBranch {
		ui.Row(c.Key(fmt.Sprintf("git-br-new-form-%d", tabID))).FillWidth().Padding(0, 4, 6, 4).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Height(26).Padding(0, 10).Radius(p.RBtn).Background(p.Card).AlignItems(ui.Center).Children(func() {
				in := ui.TextInputBase(c.Key(fmt.Sprintf("git-br-new-in-%d", tabID)), &st.NewBranchName).
					Label(m.GitBranchesNew()).Placeholder(m.GitBranchesNamePlaceholder()).PlaceholderColor(p.InkFaint).
					FontSize(12.5).TextColor(p.Ink).Grow(1).MinWidth(0).Bind(&st.NewBranchInput)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter && strings.TrimSpace(st.NewBranchName) != "" {
						a.submitGitNewBranch(st)
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.CreatingBranch = false
						st.NewBranchName = ""
						return true
					}
					return false
				})
			})
			kit.ActionButton(c, p, kit.ActionButtonSpec{
				Key:      fmt.Sprintf("git-br-new-ok-%d", tabID),
				Label:    m.GitBranchesCreateAndSwitch(),
				Tooltip:  m.GitBranchesCreateAndSwitch(),
				Icon:     icons.GitBranchPlus,
				IconSize: 13.5,
				Tone:     kit.ActionTonePrimary,
				Size:     kit.ActionSizeSM,
				Disabled: st.Busy || strings.TrimSpace(st.NewBranchName) == "",
				OnClick:  func() { a.submitGitNewBranch(st) },
			})
		})
	}

	for _, br := range st.Branches.Local {
		a.buildGitBranchRow(c, tabID, st, br, br == current, false, current, p, m)
	}

	// 将上游分支补回远端比较列表，便于直接对比本地与上游差异（对齐 BranchesView.tsx）。
	remotes := st.Branches.Remote
	if up := st.Status.Upstream; up != "" {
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
