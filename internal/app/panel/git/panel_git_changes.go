// panel_git_changes.go 渲染对齐 Electron ChangesView 的固定 Diff 工具栏、通栏暂存分区头与紧凑目录树列表。
package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	gitSplitMinWidth  float32 = 540
	gitWideRowMinW    float32 = 380
	gitTreeIndentBase float32 = 12
	gitTreeIndentStep float32 = 14
)

func (a *view) buildGitChangesView(c *ui.Context, tab *state.PanelTab, st *state.GitPanelState, staged, unstaged []gitutil.FileChange, plan GitSyncPlan, p theme.Palette) {
	m := locales.In(c.Locale())
	if len(staged) == 0 && len(unstaged) == 0 && !st.Loading {
		kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
			Key:       fmt.Sprintf("git-clean-%d", tab.Id),
			Icon:      icons.Check,
			IconSize:  30,
			IconColor: p.InkFaint,
			Title:     m.GitCleanTitle(),
			Subtitle:  plan.EmptyBody,
			SubColor:  p.InkMuted,
			SubSize:   13,
			Gap:       8,
		})
		return
	}

	totalRaw := len(staged) + len(unstaged)
	if st.CachedChangesRev != st.StatusRev || st.CachedChangesCount != totalRaw ||
		len(st.CachedStagedItems) != len(staged) || len(st.CachedUnstagedItems) != len(unstaged) {
		st.CachedStagedItems, st.CachedStagedAdded, st.CachedStagedRemoved = gitChangeDiffItems(staged, true)
		st.CachedUnstagedItems, st.CachedUnstagedAdded, st.CachedUnstagedRemoved = gitChangeDiffItems(unstaged, false)
		st.CachedStagedTree = nil
		st.CachedUnstagedTree = nil
		st.CachedChangesRev = st.StatusRev
		st.CachedChangesCount = totalRaw
	}
	stagedItems, stagedAdded, stagedRemoved := st.CachedStagedItems, st.CachedStagedAdded, st.CachedStagedRemoved
	unstagedItems, unstagedAdded, unstagedRemoved := st.CachedUnstagedItems, st.CachedUnstagedAdded, st.CachedUnstagedRemoved
	totalFiles := len(stagedItems) + len(unstagedItems)
	totalAdded := stagedAdded + unstagedAdded
	totalRemoved := stagedRemoved + unstagedRemoved
	anyExpanded := false
	for _, ch := range staged {
		if st.OpenStaged[ch.Path] {
			anyExpanded = true
			break
		}
	}
	if !anyExpanded {
		for _, ch := range unstaged {
			if st.OpenUnstaged[ch.Path] {
				anyExpanded = true
				break
			}
		}
	}

	host := ui.Column(c.Key(fmt.Sprintf("git-changes-host-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
	hostW := host.Bounds().W
	canSplit := hostW == 0 || hostW >= gitSplitMinWidth
	reduced := a.ReduceMotion(c)

	host.Children(func() {
		a.buildGitDiffToolbar(c, tab.Id, totalFiles, totalAdded, totalRemoved, anyExpanded, canSplit, reduced, p, m, func() {
			a.toggleAllGitChanges(st, staged, unstaged)
		})

		scrollWrap := ui.Box(c.Key(fmt.Sprintf("git-changes-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
		scrollWrap.Children(func() {
			scroll := ui.Scroll(c.Key(fmt.Sprintf("git-changes-scroll-%d", tab.Id))).Fill().
				TrackScroll(&st.ChangesScroll).ScrollbarStyle(layout.ScrollbarStyle(p))
			scroll.Children(func() {
				ui.Column(c.Key(fmt.Sprintf("git-changes-list-%d", tab.Id))).FillWidth().Padding(0, 0, 12, 0).Children(func() {
					if len(stagedItems) > 0 {
						a.buildGitChangeSection(c, tab.Id, st, "staged", m.GitScopeStaged(), staged, stagedItems, stagedAdded, stagedRemoved, true, canSplit, p, m)
					}
					if len(unstagedItems) > 0 {
						if len(stagedItems) > 0 {
							ui.Box(c).FillWidth().Height(8).Shrink(0)
							ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.LineSoft)
						}
						a.buildGitChangeSection(c, tab.Id, st, "unstaged", m.GitScopeUnstaged(), unstaged, unstagedItems, unstagedAdded, unstagedRemoved, false, canSplit, p, m)
					}
				})
			})
			// 存在展开文件时停用顶缘渐隐，防止遮挡贴顶的 Sticky 文件头。
			buildGitScrollFades(c, fmt.Sprintf("git-changes-fade-%d", tab.Id), &st.ChangesScroll, scrollWrap.Bounds().H, p.Shell, !anyExpanded)
		})
	})
}

func gitChangeDiffItems(changes []gitutil.FileChange, staged bool) (items []gitutil.DiffItem, added, removed int) {
	items = make([]gitutil.DiffItem, 0, len(changes))
	for _, ch := range changes {
		var code byte
		var add, rem int
		if staged {
			code = ch.Index
			add, rem = ch.StagedAdded, ch.StagedRemoved
		} else if ch.Untracked {
			code = '?'
			add, rem = ch.UnstagedAdded, ch.UnstagedRemoved
		} else {
			code = ch.WorkTree
			add, rem = ch.UnstagedAdded, ch.UnstagedRemoved
		}
		if code == 0 || code == ' ' {
			code = 'M'
		}
		added += add
		removed += rem
		items = append(items, gitutil.DiffItem{
			Key:     GitChangeDiffKey(ch.Path, staged),
			Path:    ch.Path,
			OldPath: ch.OldPath,
			Status:  code,
			Added:   add,
			Removed: rem,
		})
	}
	return items, added, removed
}

// buildGitDiffToolbar 渲染对齐 Electron .plume-diff-bar 的 34px 固定工具栏。
func (a *view) buildGitDiffToolbar(c *ui.Context, tabID, files, added, removed int, expanded, canSplit, reduced bool, p theme.Palette, m locales.Messages, onToggleAll func()) {
	ui.Row(c.Key(fmt.Sprintf("git-diff-bar-%d", tabID))).Shrink(0).FillWidth().Height(34).
		Padding(0, 10, 0, 12).Gap(8).AlignItems(ui.Center).Background(p.Shell).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Text(c, m.GitDiffFileCount(files)).FontSize(12).FontFeatures("tnum").
			TextColor(p.InkMuted).SingleLine().Shrink(0)
		gitDiffStatRow(c, p, added, removed, false)

		ui.Spacer(c).MinWidth(4)

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			toggleTip := m.GitDiffExpandAll()
			toggleIcon := icons.ChevronsUpDown
			if expanded {
				toggleTip = m.GitDiffCollapseAll()
				toggleIcon = icons.ChevronsDownUp
			}
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("git-toggle-all-%d", tabID),
				Icon:       toggleIcon,
				Label:      toggleTip,
				Tooltip:    toggleTip,
				Size:       22,
				IconSize:   13,
				Radius:     p.RBtn,
				ShrinkZero: true,
				OnClick:    onToggleAll,
			})

			if canSplit {
				sel := 0
				if a.Prefs.DiffSplit {
					sel = 1
				}
				opts := []form.SegmentedOption{
					{Label: m.GitDiffUnified(), Tooltip: m.GitDiffUnified(), Icon: icons.Rows3, IconSize: 12.5, IconOnly: true},
					{Label: m.GitDiffSplit(), Tooltip: m.GitDiffSplit(), Icon: icons.Columns, IconSize: 12.5, IconOnly: true},
				}
				if form.SegmentedOptions(c, p, fmt.Sprintf("git-layout-seg-%d", tabID), &sel, opts, true, reduced) {
					a.Prefs.DiffSplit = sel == 1
					a.SavePreferences()
				}
			}

			wrapEnabled := a.Prefs.DiffWrapEnabled()
			wrapTip := m.GitDiffWrap()
			if wrapEnabled {
				wrapTip = m.GitDiffUnwrap()
			}
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("git-diff-wrap-%d", tabID),
				Icon:       icons.WrapText,
				Label:      wrapTip,
				Tooltip:    wrapTip,
				Size:       22,
				IconSize:   13,
				Radius:     p.RBtn,
				Active:     wrapEnabled,
				ShrinkZero: true,
				OnClick: func() {
					a.Prefs.DiffWrap = state.BoolPtr(!wrapEnabled)
					a.SavePreferences()
				},
			})

			treeTip := m.GitDiffTreeView()
			treeIcon := icons.FolderTree
			if a.Prefs.DiffTreeView {
				treeTip = m.GitDiffFlatView()
				treeIcon = icons.List
			}
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("git-diff-tree-%d", tabID),
				Icon:       treeIcon,
				Label:      treeTip,
				Tooltip:    treeTip,
				Size:       22,
				IconSize:   13,
				Radius:     p.RBtn,
				Active:     a.Prefs.DiffTreeView,
				ShrinkZero: true,
				OnClick: func() {
					a.Prefs.DiffTreeView = !a.Prefs.DiffTreeView
					a.SavePreferences()
				},
			})
		})
	})
}

func (a *view) buildGitChangeSection(c *ui.Context, tabID int, st *state.GitPanelState, scopeKey, title string, rawChanges []gitutil.FileChange, items []gitutil.DiffItem, added, removed int, staged, canSplit bool, p theme.Palette, m locales.Messages) {
	changeByPath := make(map[string]gitutil.FileChange, len(rawChanges))
	for _, ch := range rawChanges {
		changeByPath[ch.Path] = ch
	}

	buildGitSectionBar(c, fmt.Sprintf("git-sec-%s-%d", scopeKey, tabID), title, len(items), added, removed, p, func() {
		if staged {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("git-unstage-all-%d", tabID),
				Icon:       icons.Minus,
				Label:      m.GitUnstageAll(),
				Tooltip:    m.GitUnstageAll(),
				Size:       22,
				IconSize:   13,
				Radius:     p.RBtn,
				Disabled:   st.Busy,
				ShrinkZero: true,
				OnClick: func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, "")
					}, nil)
				},
			})
			return
		}
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        fmt.Sprintf("git-stage-all-%d", tabID),
			Icon:       icons.Plus,
			Label:      m.GitStageAll(),
			Tooltip:    m.GitStageAll(),
			Size:       22,
			IconSize:   13,
			Radius:     p.RBtn,
			Disabled:   st.Busy,
			ShrinkZero: true,
			OnClick: func() {
				a.runGitMutation(st, m.GitStageAll(), func(ctx context.Context, root string) error {
					return gitutil.Stage(ctx, root, "")
				}, nil)
			},
		})
	})

	isOpen := func(path string) bool {
		if staged {
			return st.OpenStaged[path]
		}
		return st.OpenUnstaged[path]
	}
	onToggle := func(item gitutil.DiffItem) {
		if ch, ok := changeByPath[item.Path]; ok {
			a.toggleGitChangeFile(st, ch, staged)
		}
	}
	actionsFor := func(item gitutil.DiffItem) {
		ch, ok := changeByPath[item.Path]
		if !ok {
			return
		}
		rowKey := fmt.Sprintf("git-ch-%d-%s-%s", tabID, scopeKey, item.Path)
		if st.Status.Root != "" && item.Status != 'D' && !strings.HasSuffix(item.Path, "/") {
			full := filepath.Join(st.Status.Root, filepath.FromSlash(item.Path))
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        rowKey + "-preview",
				Icon:       icons.FileSearch,
				Label:      m.GitDiffPreviewLabel(),
				Tooltip:    m.GitDiffPreviewTooltip(),
				Size:       22,
				IconSize:   12,
				Radius:     p.RBtn,
				ShrinkZero: true,
				OnClick:    func() { a.Bus.OpenFilePreview(c, full) },
			})
		}
		if staged {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        rowKey + "-unstage",
				Icon:       icons.Minus,
				Label:      m.GitUnstage(),
				Tooltip:    m.GitUnstage(),
				Size:       22,
				IconSize:   12,
				Radius:     p.RBtn,
				Disabled:   st.Busy,
				ShrinkZero: true,
				OnClick: func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, ch.Path)
					}, nil)
				},
			})
			return
		}
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        rowKey + "-discard",
			Icon:       icons.RotateCcw,
			Label:      m.GitDiscardChange(),
			Tooltip:    m.GitDiscardChange(),
			Size:       22,
			IconSize:   12,
			Radius:     p.RBtn,
			Tone:       kit.IconToneDangerHover,
			Disabled:   st.Busy,
			ShrinkZero: true,
			OnClick: func() {
				cp := ch
				st.DiscardConfirm = &cp
			},
		})
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        rowKey + "-stage",
			Icon:       icons.Plus,
			Label:      m.GitStage(),
			Tooltip:    m.GitStageChange(),
			Size:       22,
			IconSize:   12,
			Radius:     p.RBtn,
			Disabled:   st.Busy,
			ShrinkZero: true,
			OnClick: func() {
				a.runGitMutation(st, m.GitStage(), func(ctx context.Context, root string) error {
					return gitutil.Stage(ctx, root, ch.Path)
				}, nil)
			},
		})
	}

	if a.Prefs.DiffTreeView {
		var tree *gitutil.TreeNode
		if staged {
			if st.CachedStagedTree == nil {
				st.CachedStagedTree = gitutil.BuildCompactTree(items)
			}
			tree = st.CachedStagedTree
		} else {
			if st.CachedUnstagedTree == nil {
				st.CachedUnstagedTree = gitutil.BuildCompactTree(items)
			}
			tree = st.CachedUnstagedTree
		}
		a.buildGitDiffTreeNodes(c, tabID, st, scopeKey, tree.Children, 0, isOpen, onToggle, actionsFor, canSplit, p)
		return
	}
	for _, item := range items {
		a.buildGitDiffFileItem(c, tabID, st, item, isOpen(item.Path), 10, true, canSplit, func() { onToggle(item) }, func() { actionsFor(item) }, p)
	}
}
