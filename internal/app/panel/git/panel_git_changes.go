// panel_git_changes.go 渲染对齐 Electron ChangesView 的固定 Diff 工具栏、通栏暂存分区头与紧凑目录树列表。
package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	gitSplitMinWidth  float32 = 540
	gitWideRowMinW    float32 = 380
	gitTreeIndentBase float32 = 12
	gitTreeIndentStep float32 = 14
)

func (a *view) gitCanSplitWidth(measured float32) bool {
	if measured <= 0 {
		measured = a.Panels.PanelRect.W
	}
	return measured == 0 || measured >= gitSplitMinWidth
}

func (a *view) buildGitChangesView(tab *state.PanelTab, st *state.GitPanelState, staged, unstaged []gitutil.FileChange, plan GitSyncPlan, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	if len(staged) == 0 && len(unstaged) == 0 && !st.Loading {
		kit.PanelPlaceholder(p, kit.PlaceholderSpec{
			Key: fmt.Sprintf("git-clean-%d", tab.Id), Icon: icons.Check, IconSize: 30, IconColor: p.InkFaint,
			Title: m.GitCleanTitle(), Subtitle: plan.EmptyBody, SubColor: p.InkMuted, SubSize: 13, Gap: 8,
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

	host := ui.Column().Key(fmt.Sprintf("git-changes-host-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	hostSize := host.Size()
	reduced := a.ReduceMotion() || p.Reduced

	host.Children(func() {
		ui.DynamicOn(func() bool {
			return a.gitCanSplitWidth(hostSize.Get().Width)
		}, func(canSplit bool) {
			a.buildGitDiffToolbar(tab.Id, totalFiles, totalAdded, totalRemoved, anyExpanded, canSplit, reduced, p, m, func() {
				a.toggleAllGitChanges(st, staged, unstaged)
			})

			sc := kit.EnsureScroll(&st.ChangesScroll)
			scrollWrap := ui.Box().Key(fmt.Sprintf("git-changes-wrap-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			wrapSize := scrollWrap.Size()
			scrollWrap.Children(func() {
				layout.NativeScroll(p, fmt.Sprintf("git-changes-scroll-%d", tab.Id), sc, layout.NativeScrollOptions{
					Reduced:     reduced,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Column().Key(fmt.Sprintf("git-changes-list-%d", tab.Id)).Style(s.Width(s.Fill), s.Padding(0, 0, 12, 0)).Children(func() {
						if len(stagedItems) > 0 {
							a.buildGitChangeSection(tab.Id, st, "staged", m.GitScopeStaged(), staged, stagedItems, stagedAdded, stagedRemoved, true, canSplit, p, m)
						}
						if len(unstagedItems) > 0 {
							if len(stagedItems) > 0 {
								ui.Box().Style(s.Width(s.Fill), s.Height(8), s.NoShrink(true))
								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(p.LineSoft))
							}
							a.buildGitChangeSection(tab.Id, st, "unstaged", m.GitScopeUnstaged(), unstaged, unstagedItems, unstagedAdded, unstagedRemoved, false, canSplit, p, m)
						}
					})
				}).Style(s.Width(s.Fill), s.Height(s.Fill))
				// 存在展开文件时停用顶缘渐隐，防止遮挡贴顶的 Sticky 文件头。
				buildGitScrollFades(fmt.Sprintf("git-changes-fade-%d", tab.Id), sc, wrapSize, p.Shell, !anyExpanded)
			})
		})

		if st.Status.Root != "" {
			if comments := gitDiffComments.List(st.Status.Root); len(comments) > 0 {
				repoRoot := st.Status.Root
				diffstream.CommentsBar(p, diffstream.CommentsBarSpec{
					Key:        fmt.Sprintf("git-comments-bar-%d", tab.Id),
					Count:      len(comments),
					CountLabel: m.GitP8CommentsCount(len(comments)),
					ClearLabel: m.GitP8CommentsClear(),
					SendLabel:  m.GitP8CommentsSend(),
					OnClear: func() {
						gitDiffComments.Clear(repoRoot)
						a.setDiffDraftFor(repoRoot, nil)
						a.Signals.Notify(kit.DomainPanel)
					},
					OnSend: func() {
						cleaned := make([]diffstream.DiffComment, len(comments))
						for i, cm := range comments {
							cm.Path = cleanDiffCommentPath(cm.Path)
							cleaned[i] = cm
						}
						prompt := diffstream.FormatCommentsPrompt(repoRoot, cleaned)
						if prompt == "" {
							return
						}
						targetSID, popout := a.resolveGitTabOwnerSessionID(tab)
						if a.host.SendDiffCommentsToAgent != nil {
							a.host.SendDiffCommentsToAgent(targetSID, prompt, popout)
						} else {
							a.draftGitPrompt(prompt)
						}
						gitDiffComments.Clear(repoRoot)
						a.setDiffDraftFor(repoRoot, nil)
						a.Signals.Notify(kit.DomainPanel)
					},
				})
			}
		}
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
			Key: GitChangeDiffKey(ch.Path, staged), Path: ch.Path, OldPath: ch.OldPath,
			Status: code, Added: add, Removed: rem,
		})
	}
	return items, added, removed
}

// buildGitDiffToolbar 复用 diffstream.Toolbar 渲染 34px 固定工具栏，并附加树形/平铺切换按钮。
func (a *view) buildGitDiffToolbar(tabID, files, added, removed int, expanded, canSplit, reduced bool, p theme.Palette, m locales.Messages, onToggleAll func()) {
	wrapEnabled := a.Prefs.DiffWrapEnabled()
	wrapTip := m.GitDiffWrap()
	if wrapEnabled {
		wrapTip = m.GitDiffUnwrap()
	}
	diffstream.Toolbar(p, diffstream.ToolbarSpec{
		Key:            fmt.Sprintf("git-diff-bar-%d", tabID),
		FileCountText:  m.GitDiffFileCount(files),
		TotalAdded:     added,
		TotalRemoved:   removed,
		AnyExpanded:    expanded,
		CanSplit:       canSplit,
		Split:          a.Prefs.DiffSplit,
		Wrap:           wrapEnabled,
		Reduced:        reduced,
		ExpandAllTip:   m.GitDiffExpandAll(),
		CollapseAllTip: m.GitDiffCollapseAll(),
		UnifiedLabel:   m.GitDiffUnified(),
		SplitLabel:     m.GitDiffSplit(),
		WrapTip:        wrapTip,
		OnToggleAll:    onToggleAll,
		OnSplitChange: func(split bool) {
			a.Prefs.DiffSplit = split
			a.SavePreferences()
			a.Signals.Notify(kit.DomainPanel)
		},
		OnWrapToggle: func() {
			a.Prefs.DiffWrap = state.BoolPtr(!wrapEnabled)
			a.SavePreferences()
			a.Signals.Notify(kit.DomainPanel)
		},
		TailSlot: func() {
			treeTip := m.GitDiffTreeView()
			treeIcon := icons.FolderTree
			if a.Prefs.DiffTreeView {
				treeTip = m.GitDiffFlatView()
				treeIcon = icons.List
			}
			kit.IconButton(p, kit.IconButtonSpec{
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
					a.Signals.Notify(kit.DomainPanel)
				},
			})
		},
	})
}

func (a *view) buildGitChangeSection(tabID int, st *state.GitPanelState, scopeKey, title string, rawChanges []gitutil.FileChange, items []gitutil.DiffItem, added, removed int, staged, canSplit bool, p theme.Palette, m locales.Messages) {
	changeByPath := make(map[string]gitutil.FileChange, len(rawChanges))
	for _, ch := range rawChanges {
		changeByPath[ch.Path] = ch
	}

	buildGitSectionBar(fmt.Sprintf("git-sec-%s-%d", scopeKey, tabID), title, len(items), added, removed, p, func() {
		if staged {
			kit.IconButton(p, kit.IconButtonSpec{
				Key: fmt.Sprintf("git-unstage-all-%d", tabID), Icon: icons.Minus,
				Label: m.GitUnstageAll(), Tooltip: m.GitUnstageAll(),
				Size: 22, IconSize: 13, Radius: p.RBtn, Disabled: st.Busy, ShrinkZero: true,
				OnClick: func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, "")
					}, nil)
				},
			})
			return
		}
		kit.IconButton(p, kit.IconButtonSpec{
			Key: fmt.Sprintf("git-stage-all-%d", tabID), Icon: icons.Plus,
			Label: m.GitStageAll(), Tooltip: m.GitStageAll(),
			Size: 22, IconSize: 13, Radius: p.RBtn, Disabled: st.Busy, ShrinkZero: true,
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
			kit.IconButton(p, kit.IconButtonSpec{
				Key: rowKey + "-preview", Icon: icons.FileSearch,
				Label: m.GitDiffPreviewLabel(), Tooltip: m.GitDiffPreviewTooltip(),
				Size: 22, IconSize: 12, Radius: p.RBtn, ShrinkZero: true,
				OnClick: func() {
					if a.host.OpenFilePreview != nil {
						a.host.OpenFilePreview(full)
					}
				},
			})
		}
		if staged {
			kit.IconButton(p, kit.IconButtonSpec{
				Key: rowKey + "-unstage", Icon: icons.Minus,
				Label: m.GitUnstage(), Tooltip: m.GitUnstage(),
				Size: 22, IconSize: 12, Radius: p.RBtn, Disabled: st.Busy, ShrinkZero: true,
				OnClick: func() {
					a.runGitMutation(st, m.GitUnstage(), func(ctx context.Context, root string) error {
						return gitutil.Unstage(ctx, root, ch.Path)
					}, nil)
				},
			})
			return
		}
		kit.IconButton(p, kit.IconButtonSpec{
			Key: rowKey + "-discard", Icon: icons.RotateCcw,
			Label: m.GitDiscardChange(), Tooltip: m.GitDiscardChange(),
			Size: 22, IconSize: 12, Radius: p.RBtn, Tone: kit.IconToneDangerHover, Disabled: st.Busy, ShrinkZero: true,
			OnClick: func() {
				cp := ch
				st.DiscardConfirm = &cp
				a.Signals.Notify(kit.DomainOverlays)
			},
		})
		kit.IconButton(p, kit.IconButtonSpec{
			Key: rowKey + "-stage", Icon: icons.Plus,
			Label: m.GitStage(), Tooltip: m.GitStageChange(),
			Size: 22, IconSize: 12, Radius: p.RBtn, Disabled: st.Busy, ShrinkZero: true,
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
		a.buildGitDiffTreeNodes(tabID, st, scopeKey, tree.Children, 0, isOpen, onToggle, actionsFor, canSplit, true, p)
		return
	}
	for _, item := range items {
		it := item
		a.buildGitDiffFileItem(tabID, st, it, isOpen(it.Path), 10, true, canSplit, true, func() { onToggle(it) }, func() { actionsFor(it) }, p)
	}
}

func (a *view) generateCommitMessageIntoDialog(st *state.GitPanelState) {
	if st == nil || st.Busy || st.CommitAction != "" || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	genPlan := a.resolveCommitGenPlan(true)
	if !genPlan.canGenerate() {
		a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: genPlan.reason, Type: "error"})
		return
	}
	st.Busy, st.CommitAction = true, "generating"
	a.Signals.Notify(kit.DomainOverlays, kit.DomainPanel)
	root, sessionID, locale, runOneshot, rt := st.Status.Root, a.CurrentID, cmp.Or(st.CommitLang, i18n.Locale()), a.host.RunOneshotText, a.RT
	var ag *agent.Kernel
	if rt != nil {
		ag = rt.Agent
	}
	exec := func() (string, error) {
		ctx := context.Background()
		patch, ok, err := gitutil.CollectCommitPatch(ctx, root)
		if err != nil || !ok {
			return "", cmp.Or(err, errors.New(locales.EnvGitCleanReason()))
		}
		return generateCommitMessageThreeTier(ctx, ag, genPlan, runOneshot, sessionID, root, patch.Patch, string(patch.Source), locale)
	}
	if rt == nil || !rt.HasDispatch() {
		msg, err := exec()
		a.finishCommitGenIntoDialog(st, msg, err)
		return
	}
	rt.Spawn(func() { msg, err := exec(); rt.Dispatch(func() { a.finishCommitGenIntoDialog(st, msg, err) }) })
}
