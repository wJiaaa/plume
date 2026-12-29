// panel_git_changes.go 渲染对齐 Electron ChangesView 的固定 Diff 工具栏、通栏暂存分区头与紧凑目录树列表。
package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	gitWideRowMinW    float32 = 380
	gitTreeIndentBase float32 = 12
	gitTreeIndentStep float32 = 14
)

func (a *view) gitCanSplitWidth(measured float32) bool {
	if measured <= 0 && a.host != nil && a.host.PanelBoundsWidth != nil {
		measured = a.host.PanelBoundsWidth()
	}
	// 因为首帧尚未测宽时若默认放行分栏会导致窄面板误按分栏挂载，仅在实测宽度达到阈值后才允许分栏。
	return measured >= diffstream.SplitMinWidth
}

type gitChangesToolbarKey struct {
	files, added, removed              int
	anyExpanded, canSplit, split, wrap bool
	treeView, reduced                  bool
}

type gitCommentsKey struct {
	root  string
	count int
}

// gitChangeRowID 是改动列表文件行的稳定身份键（repo, section, path），避免 StatusRev 递增导致整表行重建。
type gitChangeRowID struct {
	repo    string
	section string
	path    string
}

func (id gitChangeRowID) rowKey() string {
	return id.repo + "|" + id.section + "|" + id.path
}

func (a *view) ensureGitChangesCache(st *TabState) (*gitChangesCache, []gitutil.FileChange, []gitutil.FileChange) {
	if st == nil {
		return &gitChangesCache{}, nil, nil
	}
	cache := &st.changesCache
	rawLen := len(st.Status.Changes)
	if cache.valid && cache.rev == st.StatusRev && cache.rawLen == rawLen && cache.cwd == st.Cwd {
		return cache, cache.stagedChanges, cache.unstagedChanges
	}
	staged, unstaged := splitGitChanges(st.Status.Changes)
	cache.stagedChanges = staged
	cache.unstagedChanges = unstaged
	cache.stagedChangeByPath = indexGitChangesByPath(staged)
	cache.unstagedChangeByPath = indexGitChangesByPath(unstaged)
	cache.stagedItems, cache.stagedAdded, cache.stagedRemoved = gitChangeDiffItems(staged, true)
	cache.unstagedItems, cache.unstagedAdded, cache.unstagedRemoved = gitChangeDiffItems(unstaged, false)
	cache.stagedItemByPath = indexGitDiffItemsByPath(cache.stagedItems)
	cache.unstagedItemByPath = indexGitDiffItemsByPath(cache.unstagedItems)
	cache.stagedTree = nil
	cache.stagedTreeByPath = nil
	cache.unstagedTree = nil
	cache.unstagedTreeByPath = nil
	cache.rev = st.StatusRev
	cache.rawLen = rawLen
	cache.count = len(staged) + len(unstaged)
	cache.cwd = st.Cwd
	cache.valid = true
	return cache, staged, unstaged
}

func indexGitChangesByPath(changes []gitutil.FileChange) map[string]gitutil.FileChange {
	if len(changes) == 0 {
		return nil
	}
	out := make(map[string]gitutil.FileChange, len(changes))
	for _, ch := range changes {
		out[ch.Path] = ch
	}
	return out
}

func indexGitDiffItemsByPath(items []gitutil.DiffItem) map[string]gitutil.DiffItem {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]gitutil.DiffItem, len(items))
	for _, it := range items {
		out[it.Path] = it
	}
	return out
}

func (a *view) findGitChange(st *TabState, staged bool, path string) (gitutil.FileChange, bool) {
	cache, _, _ := a.ensureGitChangesCache(st)
	if staged {
		ch, ok := cache.stagedChangeByPath[path]
		return ch, ok
	}
	ch, ok := cache.unstagedChangeByPath[path]
	return ch, ok
}

func (a *view) findGitChangeItem(st *TabState, staged bool, path string) gitutil.DiffItem {
	cache, _, _ := a.ensureGitChangesCache(st)
	if staged {
		if it, ok := cache.stagedItemByPath[path]; ok {
			return it
		}
	} else if it, ok := cache.unstagedItemByPath[path]; ok {
		return it
	}
	return gitutil.DiffItem{Key: GitChangeDiffKey(path, staged), Path: path}
}

func (a *view) buildGitChangesView(tabID int, st *TabState) {
	c, pal, panelRev := ui.Current(), theme.Reader(), a.app.PanelSignals().GitRev
	isCleanMemo := ui.NewMemo(func() bool {
		_ = panelRev.Get()
		cache, _, _ := a.ensureGitChangesCache(st)
		return cache.count == 0 && !st.Loading
	})
	host := ui.Column().Key(fmt.Sprintf("git-changes-host-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	hostSize := host.Size()
	canSplitMemo := ui.NewMemo(func() bool { return a.gitCanSplitWidth(hostSize.Get().Width) })

	host.Children(func() {
		ui.DynamicOn(isCleanMemo.Get, func(clean bool) {
			if clean {
				feedback.EmptyState(feedback.EmptySpec{
					Key:       fmt.Sprintf("git-clean-%d", tabID),
					Icon:      icons.Check,
					IconSize:  30,
					IconColor: pal.Peek().InkFaint,
					Title:     locales.GitCleanTitle,
					Subtitle: func() string {
						_ = panelRev.Get()
						return ComputeGitSyncPlan(st.Status, locales.In(c.Locale())).EmptyBody
					},
					SubColor: pal.Peek().InkMuted,
					SubSize:  13,
					Gap:      8,
				})
				return
			}
			anyExpandedMemo := ui.NewMemo(func() bool {
				_ = panelRev.Get()
				if len(st.OpenStaged) == 0 && len(st.OpenUnstaged) == 0 {
					return false
				}
				_, sc, uc := a.ensureGitChangesCache(st)
				for _, ch := range sc {
					if st.OpenStaged[ch.Path] {
						return true
					}
				}
				for _, ch := range uc {
					if st.OpenUnstaged[ch.Path] {
						return true
					}
				}
				return false
			})
			toolbarKeyMemo := ui.NewMemo(func() gitChangesToolbarKey {
				_ = panelRev.Get()
				cache, _, _ := a.ensureGitChangesCache(st)
				return gitChangesToolbarKey{
					files: len(cache.stagedItems) + len(cache.unstagedItems), added: cache.stagedAdded + cache.unstagedAdded,
					removed: cache.stagedRemoved + cache.unstagedRemoved, anyExpanded: anyExpandedMemo.Get(),
					canSplit: canSplitMemo.Get(), split: a.app.Prefs.DiffSplit(), wrap: a.app.Prefs.DiffWrapEnabled(),
					treeView: a.app.Prefs.DiffTreeView(), reduced: a.app.ReduceMotion() || pal.Get().Reduced,
				}
			})
			ui.DynamicOn(toolbarKeyMemo.Get, func(tk gitChangesToolbarKey) {
				a.buildGitDiffToolbar(tabID, tk.files, tk.added, tk.removed, tk.anyExpanded, tk.canSplit, tk.reduced, func() {
					_, sc, uc := a.ensureGitChangesCache(st)
					a.toggleAllGitChanges(st, sc, uc)
				})
			})
			sc := kit.EnsureScroll(&st.ChangesScroll)
			scrollWrap := ui.Box().Key(fmt.Sprintf("git-changes-wrap-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			wrapSize := scrollWrap.Size()
			scrollWrap.Children(func() {
				layout.NativeScroll(fmt.Sprintf("git-changes-scroll-%d", tabID), sc, layout.NativeScrollOptions{
					TopInset: 4, BottomInset: func() float32 { return 4 },
				}, func() {
					hasStagedMemo := ui.NewMemo(watchRev(panelRev, func() bool {
						cache, _, _ := a.ensureGitChangesCache(st)
						return len(cache.stagedItems) > 0
					}))
					hasUnstagedMemo := ui.NewMemo(watchRev(panelRev, func() bool {
						cache, _, _ := a.ensureGitChangesCache(st)
						return len(cache.unstagedItems) > 0
					}))
					ui.Column().Key(fmt.Sprintf("git-changes-list-%d", tabID)).Style(s.Width(s.Fill), s.Padding(0, 0, 12, 0)).Children(func() {
						ui.Show(hasStagedMemo.Get, func() {
							a.buildGitChangeSection(tabID, st, true, canSplitMemo.Get)
						})
						ui.Show(func() bool { return hasStagedMemo.Get() && hasUnstagedMemo.Get() }, func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(8), s.NoShrink(true))
							ui.Box().Style(
								s.Width(s.Fill), s.Height(1), s.NoShrink(true),
								s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
							)
						})
						ui.Show(hasUnstagedMemo.Get, func() {
							a.buildGitChangeSection(tabID, st, false, canSplitMemo.Get)
						})
					})
				}).Style(s.Width(s.Fill), s.Height(s.Fill))
				buildGitScrollFades(fmt.Sprintf("git-changes-fade-%d", tabID), sc, wrapSize, pal, func() bool { return !anyExpandedMemo.Get() })
			})
		})

		ui.DynamicOn(func() gitCommentsKey {
			_ = panelRev.Get()
			if st.Status.Root == "" {
				return gitCommentsKey{}
			}
			return gitCommentsKey{root: st.Status.Root, count: gitDiffComments.Count(st.Status.Root)}
		}, func(ck gitCommentsKey) {
			if ck.root == "" || ck.count == 0 {
				return
			}
			repoRoot, count := ck.root, ck.count
			diffstream.CommentsBar(diffstream.CommentsBarSpec{
				Key:        fmt.Sprintf("git-comments-bar-%d", tabID),
				Count:      count,
				CountLabel: func() string { return locales.GitP8CommentsCount(count) },
				ClearLabel: locales.GitP8CommentsClear,
				SendLabel:  locales.GitP8CommentsSend,
				OnClear: func() {
					a.clearDiffComments(repoRoot)
				},
				OnSend: func() {
					a.deliverDiffComments(st, repoRoot)
				},
			})
		})
	})
}

func (a *view) clearDiffComments(repoRoot string) {
	gitDiffComments.Clear(repoRoot)
	a.setDiffDraftFor(repoRoot, nil)
	a.app.PanelSignals().BumpGit()
}

// deliverDiffComments 剥离评论路径的内部暂存/未暂存作用域前缀并格式化提示词，
// 优先经宿主通用会话投递回调发送，回调为空时回退为追加输入框草稿，投递后清空该仓库评论。
func (a *view) deliverDiffComments(st *TabState, repoRoot string) {
	comments := gitDiffComments.List(repoRoot)
	if len(comments) == 0 {
		return
	}
	cleaned := make([]diffstream.DiffComment, len(comments))
	for i, cm := range comments {
		cm.Path = cleanDiffCommentPath(cm.Path)
		cleaned[i] = cm
	}
	prompt := diffstream.FormatCommentsPrompt(repoRoot, cleaned)
	if prompt == "" {
		return
	}
	targetSID, popout := a.resolveGitTabOwnerSessionID(st)
	if a.host.SendDiffCommentsToAgent != nil {
		a.host.SendDiffCommentsToAgent(targetSID, prompt, popout)
	} else {
		a.draftGitPrompt(prompt)
	}
	a.clearDiffComments(repoRoot)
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
func (a *view) buildGitDiffToolbar(tabID, files, added, removed int, expanded, canSplit, reduced bool, onToggleAll func()) {
	wrapEnabled := ui.Untrack(a.app.Prefs.DiffWrapEnabled)
	wrapTip := locales.GitDiffWrap
	if wrapEnabled {
		wrapTip = locales.GitDiffUnwrap
	}
	diffstream.Toolbar(diffstream.ToolbarSpec{
		Key:            fmt.Sprintf("git-diff-bar-%d", tabID),
		FileCountText:  func() string { return locales.GitDiffFileCount(files) },
		TotalAdded:     added,
		TotalRemoved:   removed,
		AnyExpanded:    expanded,
		CanSplit:       canSplit,
		Split:          a.app.Prefs.DiffSplit,
		Wrap:           wrapEnabled,
		Reduced:        reduced,
		ExpandAllTip:   locales.GitDiffExpandAll,
		CollapseAllTip: locales.GitDiffCollapseAll,
		UnifiedLabel:   locales.GitDiffUnified,
		SplitLabel:     locales.GitDiffSplit,
		WrapTip:        wrapTip,
		OnToggleAll:    onToggleAll,
		OnSplitChange: func(split bool) {
			a.app.Prefs.SetDiffSplit(split)
			a.app.SavePreferences()
			a.app.PanelSignals().BumpGit()
		},
		OnWrapToggle: func() {
			a.app.Prefs.SetDiffWrap(prefs.BoolPtr(!wrapEnabled))
			a.app.SavePreferences()
			a.app.PanelSignals().BumpGit()
		},
		TailSlot: func() {
			treeTip, treeIcon := locales.GitDiffTreeView, icons.FolderTree
			if ui.Untrack(a.app.Prefs.DiffTreeView) {
				treeTip, treeIcon = locales.GitDiffFlatView, icons.List
			}
			action.IconButton(action.IconSpec{
				Key:        fmt.Sprintf("git-diff-tree-%d", tabID),
				Icon:       treeIcon,
				Label:      treeTip,
				Tooltip:    treeTip,
				Size:       22,
				IconSize:   13,
				Radius:     theme.Reader().Peek().RBtn,
				Active:     a.app.Prefs.DiffTreeView,
				ShrinkZero: true,
				OnClick: func() {
					a.app.Prefs.SetDiffTreeView(!a.app.Prefs.DiffTreeView())
					a.app.SavePreferences()
					a.app.PanelSignals().BumpGit()
				},
			})
		},
	})
}

func (a *view) buildGitChangeSection(tabID int, st *TabState, staged bool, canSplitFn func() bool) {
	scopeKey, titleFn := "unstaged", locales.GitScopeUnstaged
	if staged {
		scopeKey, titleFn = "staged", locales.GitScopeStaged
	}
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	busyFn := a.gitBusyReader(st)

	countFn := watchRev(panelRev, func() int {
		cache, _, _ := a.ensureGitChangesCache(st)
		if staged {
			return len(cache.stagedItems)
		}
		return len(cache.unstagedItems)
	})
	statsFn := func() (int, int) {
		_ = panelRev.Get()
		cache, _, _ := a.ensureGitChangesCache(st)
		if staged {
			return cache.stagedAdded, cache.stagedRemoved
		}
		return cache.unstagedAdded, cache.unstagedRemoved
	}

	buildGitSectionBar(fmt.Sprintf("git-sec-%s-%d", scopeKey, tabID), titleFn, countFn, statsFn, func() {
		if staged {
			action.IconButton(action.IconSpec{
				Key:        fmt.Sprintf("git-unstage-all-%d", tabID),
				Icon:       icons.Minus,
				Label:      locales.GitUnstageAll,
				Tooltip:    locales.GitUnstageAll,
				Size:       22,
				IconSize:   13,
				Radius:     pal.Peek().RBtn,
				Disabled:   busyFn,
				ShrinkZero: true,
				OnClick: func() {
					a.runGitMutation(st, locales.GitUnstage(), func(ctx context.Context, root string) error { return gitutil.Unstage(ctx, root, "") }, nil)
				},
			})
			return
		}
		action.IconButton(action.IconSpec{
			Key:        fmt.Sprintf("git-stage-all-%d", tabID),
			Icon:       icons.Plus,
			Label:      locales.GitStageAll,
			Tooltip:    locales.GitStageAll,
			Size:       22,
			IconSize:   13,
			Radius:     pal.Peek().RBtn,
			Disabled:   busyFn,
			ShrinkZero: true,
			OnClick: func() {
				a.runGitMutation(st, locales.GitStageAll(), func(ctx context.Context, root string) error { return gitutil.Stage(ctx, root, "") }, nil)
			},
		})
	})

	ui.DynamicOn(a.app.Prefs.DiffTreeView, func(treeView bool) {
		if treeView {
			a.buildGitChangeTreeLevel(tabID, st, staged, "", 0, canSplitFn)
			return
		}
		rowIDsMemo := ui.NewMemoFunc(func() []gitChangeRowID {
			_ = panelRev.Get()
			cache, _, _ := a.ensureGitChangesCache(st)
			items := cache.unstagedItems
			if staged {
				items = cache.stagedItems
			}
			repo := st.Status.Root
			out := make([]gitChangeRowID, len(items))
			for i, it := range items {
				out[i] = gitChangeRowID{repo: repo, section: scopeKey, path: it.Path}
			}
			return out
		}, slices.Equal)
		ui.For(rowIDsMemo, func(id gitChangeRowID) gitChangeRowID { return id }, func(id gitChangeRowID) {
			a.buildGitChangeFileRow(tabID, st, id, 10, true, canSplitFn)
		})
	})
}

func (a *view) buildGitChangeFileRow(tabID int, st *TabState, id gitChangeRowID, indent float32, showDir bool, canSplitFn func() bool) {
	staged := id.section == "staged"
	pal, panelRev := theme.Reader(), a.app.PanelSignals().GitRev
	busyFn := a.gitBusyReader(st)
	diffKey := GitChangeDiffKey(id.path, staged)
	rowKey := id.rowKey()
	readItem := watchRev(panelRev, func() gitutil.DiffItem {
		return a.findGitChangeItem(st, staged, id.path)
	})
	openFn := watchRev(panelRev, func() bool {
		if staged {
			return st.OpenStaged[id.path]
		}
		return st.OpenUnstaged[id.path]
	})
	a.buildGitDiffFileItem(gitDiffFileItemSpec{
		tabID:       tabID,
		st:          st,
		rowKey:      rowKey,
		diffKey:     diffKey,
		path:        id.path,
		readItem:    readItem,
		openFn:      openFn,
		indent:      indent,
		showDir:     showDir,
		canSplitFn:  canSplitFn,
		commentable: true,
		onToggle: func() {
			if ch, ok := a.findGitChange(st, staged, id.path); ok {
				a.toggleGitChangeFile(st, ch, staged)
			}
		},
		extraActions: func() {
			actKey := fmt.Sprintf("git-ch-%d-%s", tabID, rowKey)
			ui.Show(func() bool {
				_ = panelRev.Get()
				return st.Status.Root != "" && readItem().Status != 'D' && !strings.HasSuffix(id.path, "/")
			}, func() {
				action.IconButton(action.IconSpec{
					Key:        actKey + "-preview",
					Icon:       icons.FileSearch,
					Label:      locales.GitDiffPreviewLabel,
					Tooltip:    locales.GitDiffPreviewTooltip,
					Size:       22,
					IconSize:   12,
					Radius:     pal.Peek().RBtn,
					ShrinkZero: true,
					OnClick: func() {
						if a.host.OpenFilePreview != nil && st.Status.Root != "" {
							a.host.OpenFilePreview(filepath.Join(st.Status.Root, filepath.FromSlash(id.path)))
						}
					},
				})
			})
			if staged {
				action.IconButton(action.IconSpec{
					Key:        actKey + "-unstage",
					Icon:       icons.Minus,
					Label:      locales.GitUnstage,
					Tooltip:    locales.GitUnstage,
					Size:       22,
					IconSize:   12,
					Radius:     pal.Peek().RBtn,
					Disabled:   busyFn,
					ShrinkZero: true,
					OnClick: func() {
						a.runGitMutation(st, locales.GitUnstage(), func(ctx context.Context, root string) error {
							return gitutil.Unstage(ctx, root, id.path)
						}, nil)
					},
				})
				return
			}
			action.IconButton(action.IconSpec{
				Key:        actKey + "-discard",
				Icon:       icons.RotateCcw,
				Label:      locales.GitDiscardChange,
				Tooltip:    locales.GitDiscardChange,
				Size:       22,
				IconSize:   12,
				Radius:     pal.Peek().RBtn,
				Tone:       action.IconToneDangerHover,
				Disabled:   busyFn,
				ShrinkZero: true,
				OnClick: a.onOverlayAction(func() {
					if ch, ok := a.findGitChange(st, false, id.path); ok {
						cp := ch
						st.DiscardConfirm = &cp
					}
				}),
			})
			action.IconButton(action.IconSpec{
				Key:        actKey + "-stage",
				Icon:       icons.Plus,
				Label:      locales.GitStage,
				Tooltip:    locales.GitStageChange,
				Size:       22,
				IconSize:   12,
				Radius:     pal.Peek().RBtn,
				Disabled:   busyFn,
				ShrinkZero: true,
				OnClick: func() {
					a.runGitMutation(st, locales.GitStage(), func(ctx context.Context, root string) error {
						return gitutil.Stage(ctx, root, id.path)
					}, nil)
				},
			})
		},
	})
}

func (a *view) generateCommitMessageIntoDialog(st *TabState) {
	if st == nil || st.disposed || st.Busy || st.CommitAction != "" || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	genPlan := a.resolveCommitGenPlan(true)
	if !genPlan.canGenerate() {
		a.app.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: genPlan.reason, Type: "error"})
		return
	}
	st.Busy, st.CommitAction = true, "generating"
	a.app.PanelSignals().BumpPanelModal()
	a.app.PanelSignals().BumpGit()
	root := st.Status.Root
	startRepoGen := st.repoGen
	tabCtx := a.tabLifeCtx(st)
	sessionID := a.app.PanelSessionID()
	locale := cmp.Or(st.CommitLang, i18n.Locale())
	runOneshot := a.host.RunOneshotText
	rt := a.app.RT
	var ag *agent.Kernel
	if rt != nil {
		ag = rt.Agent
	}
	exec := func() (string, error) {
		patch, ok, err := gitutil.CollectCommitPatch(tabCtx, root)
		if err != nil || !ok {
			return "", cmp.Or(err, errors.New(locales.EnvGitCleanReason()))
		}
		return generateCommitMessageThreeTier(tabCtx, ag, genPlan, runOneshot, sessionID, root, patch.Patch, string(patch.Source), locale)
	}
	dispatch := rt.DispatchFn()
	if dispatch == nil {
		msg, err := exec()
		a.finishCommitGenIntoDialog(st, startRepoGen, msg, err)
		return
	}
	rt.Spawn(func() {
		msg, err := exec()
		dispatch(func() {
			a.finishCommitGenIntoDialog(st, startRepoGen, msg, err)
		})
	})
}
