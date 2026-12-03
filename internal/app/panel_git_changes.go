// panel_git_changes.go 渲染对齐 Electron ChangesView 的固定 Diff 工具栏、通栏暂存分区头与紧凑目录树列表。
package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/ui/form"
	"plume/internal/ui/layout"
)

const (
	gitSplitMinWidth  float32 = 540
	gitWideRowMinW    float32 = 380
	gitTreeIndentBase float32 = 12
	gitTreeIndentStep float32 = 14
)

func (a *app) buildGitChangesView(c *ui.Context, tab *panelTab, st *gitPanelState, staged, unstaged []gitutil.FileChange, plan gitSyncPlan, p palette) {
	m := locales.In(c.Locale())
	if len(staged) == 0 && len(unstaged) == 0 && !st.loading {
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("git-clean-%d", tab.id),
			icon:      iconCheck,
			iconSize:  30,
			iconColor: p.inkFaint,
			title:     m.GitCleanTitle(),
			subtitle:  plan.emptyBody,
			subColor:  p.inkMuted,
			subSize:   13,
			gap:       8,
		})
		return
	}

	totalRaw := len(staged) + len(unstaged)
	if st.cachedChangesRev != st.statusRev || st.cachedChangesCount != totalRaw ||
		len(st.cachedStagedItems) != len(staged) || len(st.cachedUnstagedItems) != len(unstaged) {
		st.cachedStagedItems, st.cachedStagedAdded, st.cachedStagedRemoved = gitChangeDiffItems(staged, true)
		st.cachedUnstagedItems, st.cachedUnstagedAdded, st.cachedUnstagedRemoved = gitChangeDiffItems(unstaged, false)
		st.cachedStagedTree = nil
		st.cachedUnstagedTree = nil
		st.cachedChangesRev = st.statusRev
		st.cachedChangesCount = totalRaw
	}
	stagedItems, stagedAdded, stagedRemoved := st.cachedStagedItems, st.cachedStagedAdded, st.cachedStagedRemoved
	unstagedItems, unstagedAdded, unstagedRemoved := st.cachedUnstagedItems, st.cachedUnstagedAdded, st.cachedUnstagedRemoved
	totalFiles := len(stagedItems) + len(unstagedItems)
	totalAdded := stagedAdded + unstagedAdded
	totalRemoved := stagedRemoved + unstagedRemoved
	anyExpanded := false
	for _, ch := range staged {
		if st.openStaged[ch.Path] {
			anyExpanded = true
			break
		}
	}
	if !anyExpanded {
		for _, ch := range unstaged {
			if st.openUnstaged[ch.Path] {
				anyExpanded = true
				break
			}
		}
	}

	host := ui.Column(c.Key(fmt.Sprintf("git-changes-host-%d", tab.id))).Grow(1).MinHeight(0).FillWidth()
	hostW := host.Bounds().W
	canSplit := hostW == 0 || hostW >= gitSplitMinWidth
	reduced := a.reduceMotion(c)

	host.Children(func() {
		a.buildGitDiffToolbar(c, tab.id, totalFiles, totalAdded, totalRemoved, anyExpanded, canSplit, reduced, p, m, func() {
			a.toggleAllGitChanges(st, staged, unstaged)
		})

		scrollWrap := ui.Box(c.Key(fmt.Sprintf("git-changes-wrap-%d", tab.id))).Grow(1).MinHeight(0).FillWidth()
		scrollWrap.Children(func() {
			scroll := ui.Scroll(c.Key(fmt.Sprintf("git-changes-scroll-%d", tab.id))).Fill().
				TrackScroll(&st.changesScroll).ScrollbarStyle(layout.ScrollbarStyle(p.core))
			scroll.Children(func() {
				ui.Column(c.Key(fmt.Sprintf("git-changes-list-%d", tab.id))).FillWidth().Padding(0, 0, 12, 0).Children(func() {
					if len(stagedItems) > 0 {
						a.buildGitChangeSection(c, tab.id, st, "staged", m.GitScopeStaged(), staged, stagedItems, stagedAdded, stagedRemoved, true, canSplit, p, m)
					}
					if len(unstagedItems) > 0 {
						if len(stagedItems) > 0 {
							ui.Box(c).FillWidth().Height(8).Shrink(0)
							ui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.lineSoft)
						}
						a.buildGitChangeSection(c, tab.id, st, "unstaged", m.GitScopeUnstaged(), unstaged, unstagedItems, unstagedAdded, unstagedRemoved, false, canSplit, p, m)
					}
				})
			})
			// 存在展开文件时停用顶缘渐隐，防止遮挡贴顶的 Sticky 文件头。
			buildGitScrollFades(c, fmt.Sprintf("git-changes-fade-%d", tab.id), &st.changesScroll, scrollWrap.Bounds().H, p.shell, !anyExpanded)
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
			Key:     gitChangeDiffKey(ch.Path, staged),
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
func (a *app) buildGitDiffToolbar(c *ui.Context, tabID, files, added, removed int, expanded, canSplit, reduced bool, p palette, m locales.Messages, onToggleAll func()) {
	ui.Row(c.Key(fmt.Sprintf("git-diff-bar-%d", tabID))).Shrink(0).FillWidth().Height(34).
		Padding(0, 10, 0, 12).Gap(8).AlignItems(ui.Center).Background(p.shell).
		BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
		ui.Text(c, m.GitDiffFileCount(files)).FontSize(12).FontFeatures("tnum").
			TextColor(p.inkMuted).SingleLine().Shrink(0)
		gitDiffStatRow(c, p, added, removed, false)

		ui.Spacer(c).MinWidth(4)

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			toggleTip := m.GitDiffExpandAll()
			toggleIcon := iconChevronsUpDown
			if expanded {
				toggleTip = m.GitDiffCollapseAll()
				toggleIcon = iconChevronsDownUp
			}
			iconButton(c, p, iconButtonSpec{
				key:        fmt.Sprintf("git-toggle-all-%d", tabID),
				icon:       toggleIcon,
				label:      toggleTip,
				tooltip:    toggleTip,
				size:       22,
				iconSize:   13,
				radius:     p.rBtn,
				shrinkZero: true,
				onClick:    onToggleAll,
			})

			if canSplit {
				sel := 0
				if a.prefs.DiffSplit {
					sel = 1
				}
				opts := []form.SegmentedOption{
					{Label: m.GitDiffUnified(), Tooltip: m.GitDiffUnified(), Icon: iconRows3, IconSize: 12.5, IconOnly: true},
					{Label: m.GitDiffSplit(), Tooltip: m.GitDiffSplit(), Icon: iconColumns, IconSize: 12.5, IconOnly: true},
				}
				if form.SegmentedOptions(c, p.core, fmt.Sprintf("git-layout-seg-%d", tabID), &sel, opts, true, reduced) {
					a.prefs.DiffSplit = sel == 1
					a.savePreferences()
				}
			}

			wrapEnabled := a.prefs.diffWrapEnabled()
			wrapTip := m.GitDiffWrap()
			if wrapEnabled {
				wrapTip = m.GitDiffUnwrap()
			}
			iconButton(c, p, iconButtonSpec{
				key:        fmt.Sprintf("git-diff-wrap-%d", tabID),
				icon:       iconWrapText,
				label:      wrapTip,
				tooltip:    wrapTip,
				size:       22,
				iconSize:   13,
				radius:     p.rBtn,
				active:     wrapEnabled,
				shrinkZero: true,
				onClick: func() {
					a.prefs.DiffWrap = boolPtr(!wrapEnabled)
					a.savePreferences()
				},
			})

			treeTip := m.GitDiffTreeView()
			treeIcon := iconFolderTree
			if a.prefs.DiffTreeView {
				treeTip = m.GitDiffFlatView()
				treeIcon = iconList
			}
			iconButton(c, p, iconButtonSpec{
				key:        fmt.Sprintf("git-diff-tree-%d", tabID),
				icon:       treeIcon,
				label:      treeTip,
				tooltip:    treeTip,
				size:       22,
				iconSize:   13,
				radius:     p.rBtn,
				active:     a.prefs.DiffTreeView,
				shrinkZero: true,
				onClick: func() {
					a.prefs.DiffTreeView = !a.prefs.DiffTreeView
					a.savePreferences()
				},
			})
		})
	})
}

func (a *app) buildGitChangeSection(c *ui.Context, tabID int, st *gitPanelState, scopeKey, title string, rawChanges []gitutil.FileChange, items []gitutil.DiffItem, added, removed int, staged, canSplit bool, p palette, m locales.Messages) {
	changeByPath := make(map[string]gitutil.FileChange, len(rawChanges))
	for _, ch := range rawChanges {
		changeByPath[ch.Path] = ch
	}

	buildGitSectionBar(c, fmt.Sprintf("git-sec-%s-%d", scopeKey, tabID), title, len(items), added, removed, p, func() {
		if staged {
			iconButton(c, p, iconButtonSpec{
				key:        fmt.Sprintf("git-unstage-all-%d", tabID),
				icon:       iconMinus,
				label:      m.GitUnstageAll(),
				tooltip:    m.GitUnstageAll(),
				size:       22,
				iconSize:   13,
				radius:     p.rBtn,
				disabled:   st.busy,
				shrinkZero: true,
				onClick: func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, "")
					}, nil)
				},
			})
			return
		}
		iconButton(c, p, iconButtonSpec{
			key:        fmt.Sprintf("git-stage-all-%d", tabID),
			icon:       iconPlus,
			label:      m.GitStageAll(),
			tooltip:    m.GitStageAll(),
			size:       22,
			iconSize:   13,
			radius:     p.rBtn,
			disabled:   st.busy,
			shrinkZero: true,
			onClick: func() {
				a.runGitMutation(st, m.GitStageAll(), func(ctx context.Context, root string) error {
					return gitutil.Stage(ctx, root, "")
				}, nil)
			},
		})
	})

	isOpen := func(path string) bool {
		if staged {
			return st.openStaged[path]
		}
		return st.openUnstaged[path]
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
		if st.status.Root != "" && item.Status != 'D' && !strings.HasSuffix(item.Path, "/") {
			full := filepath.Join(st.status.Root, filepath.FromSlash(item.Path))
			iconButton(c, p, iconButtonSpec{
				key:        rowKey + "-preview",
				icon:       iconFileSearch,
				label:      m.GitDiffPreviewLabel(),
				tooltip:    m.GitDiffPreviewTooltip(),
				size:       22,
				iconSize:   12,
				radius:     p.rBtn,
				shrinkZero: true,
				onClick:    func() { a.openFilePreview(c, full) },
			})
		}
		if staged {
			iconButton(c, p, iconButtonSpec{
				key:        rowKey + "-unstage",
				icon:       iconMinus,
				label:      m.GitUnstage(),
				tooltip:    m.GitUnstage(),
				size:       22,
				iconSize:   12,
				radius:     p.rBtn,
				disabled:   st.busy,
				shrinkZero: true,
				onClick: func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, ch.Path)
					}, nil)
				},
			})
			return
		}
		iconButton(c, p, iconButtonSpec{
			key:        rowKey + "-discard",
			icon:       iconRotateCcw,
			label:      m.GitDiscardChange(),
			tooltip:    m.GitDiscardChange(),
			size:       22,
			iconSize:   12,
			radius:     p.rBtn,
			tone:       iconToneDangerHover,
			disabled:   st.busy,
			shrinkZero: true,
			onClick: func() {
				cp := ch
				st.discardConfirm = &cp
			},
		})
		iconButton(c, p, iconButtonSpec{
			key:        rowKey + "-stage",
			icon:       iconPlus,
			label:      m.GitStage(),
			tooltip:    m.GitStageChange(),
			size:       22,
			iconSize:   12,
			radius:     p.rBtn,
			disabled:   st.busy,
			shrinkZero: true,
			onClick: func() {
				a.runGitMutation(st, m.GitStage(), func(ctx context.Context, root string) error {
					return gitutil.Stage(ctx, root, ch.Path)
				}, nil)
			},
		})
	}

	if a.prefs.DiffTreeView {
		var tree *gitutil.TreeNode
		if staged {
			if st.cachedStagedTree == nil {
				st.cachedStagedTree = gitutil.BuildCompactTree(items)
			}
			tree = st.cachedStagedTree
		} else {
			if st.cachedUnstagedTree == nil {
				st.cachedUnstagedTree = gitutil.BuildCompactTree(items)
			}
			tree = st.cachedUnstagedTree
		}
		a.buildGitDiffTreeNodes(c, tabID, st, scopeKey, tree.Children, 0, isOpen, onToggle, actionsFor, canSplit, p)
		return
	}
	for _, item := range items {
		a.buildGitDiffFileItem(c, tabID, st, item, isOpen(item.Path), 10, true, canSplit, func() { onToggle(item) }, func() { actionsFor(item) }, p)
	}
}
