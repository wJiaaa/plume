// panel_git.go 定义 Git 面板三视图状态结构，管理面板打开、仓库切换与状态刷新生命周期。
package git

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

// GitChangeDiffKey 构造暂存/未暂存作用域下的唯一 Diff 缓存键。
func GitChangeDiffKey(path string, staged bool) string {
	if staged {
		return "s:" + path
	}
	return "u:" + path
}

func (a *view) openGitPanel() {
	a.openGitPanelFor(a.app.PanelSessionCWD())
}

func (a *view) openGitPanelFor(cwd string) {
	a.closePanelAddMenu()
	if a.host.OpenGitTab == nil {
		return
	}
	a.host.OpenGitTab(func(ref statewf.PanelTabRef, _ bool) error {
		if st := a.host.tabState(ref.ID); st != nil {
			if norm := ref.Owner.Normalized(); norm != (statewf.PanelOwnerKey{}) {
				st.Owner = norm
			}
			st.Visible = true
			if cwd != "" && st.Cwd != cwd {
				a.switchGitPanelCWD(st, cwd)
			} else {
				if cwd != "" {
					st.Cwd = cwd
				}
				a.refreshGitPanel(st)
			}
			a.app.PanelSignals().BumpGit()
			return nil
		}
		st := &TabState{
			Owner:   ref.Owner.Normalized(),
			Visible: true,
			Cwd:     cwd,
		}
		st.EnsureMaps()
		a.host.setTabState(ref.ID, st)
		a.refreshGitPanel(st)
		a.app.PanelSignals().BumpGit()
		return nil
	})
}

func (a *view) switchGitPanelCWD(st *TabState, cwd string) {
	if st == nil {
		return
	}
	a.cancelGitRemoteSync(st)
	a.cancelSilentGitFetch(st)
	st.cancelLife(true)
	st.Busy = false
	st.CommitAction = ""
	st.CommitDialogOpen = false
	a.clearDiffDraftIfUnused(st)
	st.RiskyRepoKind = gitutil.RiskyRepoNone
	st.Cwd = cwd
	st.RepoMenuOpen = false
	st.OpenStaged = map[string]bool{}
	st.OpenUnstaged = map[string]bool{}
	st.CollapsedDirs = map[string]bool{}
	st.clearDiffCache()
	st.DiffCache = map[string]*DiffEntry{}
	st.changesCache = gitChangesCache{}
	st.HistoryLoaded = false
	st.HistoryLoading = false
	st.HistoryLoadingMore = false
	st.HistoryHasMore = false
	st.Commits = nil
	st.CommitsRev++
	st.ExpandedCommit = ""
	st.CommitFiles = nil
	st.CommitOpenFiles = map[string]bool{}
	st.BranchesLoaded = false
	st.Branches = gitutil.BranchList{}
	st.BranchFilter = ""
	st.CompareBase = ""
	st.CompareHead = ""
	st.CompareMergeBase = ""
	st.CompareTruncatedCount = 0
	st.CompareBaseMenuOpen = false
	st.CompareHeadMenuOpen = false
	st.CompareFiles = nil
	st.CompareOpenFiles = map[string]bool{}
	st.DiscardConfirm = nil
	st.DeleteBranchConfirm = ""
	resetScrollIfSet(st.ChangesScroll)
	resetScrollIfSet(st.HistoryScroll)
	resetScrollIfSet(st.BranchesScroll)
	a.refreshGitPanel(st)
	a.app.PanelSignals().BumpGit()
	a.app.PanelSignals().BumpTabMeta()
	a.app.PanelSignals().BumpPanelModal()
}

func (a *view) refreshGitPanel(st *TabState) {
	if st == nil || st.disposed {
		return
	}
	st.EnsureMaps()
	cwd := strings.TrimSpace(st.Cwd)
	if cwd == "" {
		st.Loading = false
		st.BrokenRepo = false
		st.ErrText = ""
		st.Status = gitutil.Status{}
		st.StatusRev++
		st.Worktrees = nil
		st.SubRepos = nil
		a.app.PanelSignals().BumpGit()
		a.app.PanelSignals().BumpTabMeta()
		return
	}
	st.ErrText = ""
	st.BrokenRepo = false
	st.Gen++
	gen := st.Gen
	update := a.app.RT.DispatchFn()
	if update == nil {
		st.Loading = false
		return
	}
	st.Loading = true
	// 因为面板探测与侧栏刷新共享 WorkspaceCache[cwd]，所以发起前预占同目录代际号，但不主动置位 GitStatusBusy。
	cacheGen := a.app.BeginGitStatusProbe(cwd, false)
	tabCtx := a.tabLifeCtx(st)
	prevSubRepos := append([]string(nil), st.SubRepos...)
	baseCWD := strings.TrimSpace(a.app.PanelSessionCWD())
	go func() {
		res, err := gitutil.Inspect(tabCtx, cwd)
		var worktrees []gitutil.WorktreeRef
		var subRepos []string
		risky := gitutil.RiskyRepoNone
		if err == nil && res.IsRepo && res.Root != "" {
			risky = gitutil.DetectRiskyRepo(res.Root)
			worktrees, _ = gitutil.ListWorktrees(tabCtx, res.Root)
			subRepos = resolveSiblingSubRepos(prevSubRepos, baseCWD, cwd, res.Root)
		} else if err == nil && !res.IsRepo {
			subRepos = gitutil.DiscoverSubRepos(cwd)
		}
		update(func() {
			if st.disposed || st.Gen != gen {
				// 因为本次探测可能覆盖了更早的在途刷新代际，所以提前退出时须按代际释放 GitStatusBusy，防止忙碌态永久滞留。
				if a.app.AbandonGitStatusProbe(cwd, cacheGen) {
					a.app.Workspace.BumpWorkspace()
					a.app.PanelSignals().BumpPanelModal()
					a.app.PanelSignals().BumpGit()
				}
				return
			}
			st.Loading = false
			if err != nil {
				if a.app.AbandonGitStatusProbe(cwd, cacheGen) {
					a.app.Workspace.BumpWorkspace()
					a.app.PanelSignals().BumpPanelModal()
				}
				st.ErrText = err.Error()
				st.BrokenRepo = !res.IsRepo
				st.RiskyRepoKind = gitutil.RiskyRepoNone
				if res.IsRepo {
					st.Status = res
					st.StatusRev++
				}
				a.app.PanelSignals().BumpGit()
				a.app.PanelSignals().BumpTabMeta()
				a.notifyPopoutWindows()
				return
			}
			st.Status = res
			st.StatusRev++
			st.Worktrees = worktrees
			st.SubRepos = subRepos
			st.RiskyRepoKind = risky
			committed := a.app.CommitGitStatus(cwd, cacheGen, res)
			a.reconcileGitOpenDiffs(st)
			if st.View == ViewHistory {
				a.loadGitHistory(st, true)
			} else if st.View == ViewBranches {
				a.loadGitBranches(st, true)
			}
			if risky == gitutil.RiskyRepoNone && res.IsRepo && res.Root != "" && res.RemoteState != gitutil.RemoteNone && res.RemoteState != "" {
				a.triggerSilentGitFetch(st, res.Root)
			}
			a.app.PanelSignals().BumpGit()
			a.app.PanelSignals().BumpTabMeta()
			if committed {
				a.app.Workspace.BumpWorkspace()
				a.app.PanelSignals().BumpPanelModal()
			}
			a.notifyPopoutWindows()
		})
	}()
}

func resolveSiblingSubRepos(prev []string, baseCWD, cwd, root string) []string {
	cleanRoot, cleanCWD := filepath.Clean(root), filepath.Clean(cwd)
	contains := func(list []string) bool {
		for _, p := range list {
			cp := filepath.Clean(p)
			if cp == cleanRoot || cp == cleanCWD {
				return true
			}
		}
		return false
	}
	if len(prev) > 1 && contains(prev) {
		return prev
	}
	if baseCWD != "" && filepath.Clean(baseCWD) != cleanRoot {
		if discovered := gitutil.DiscoverSubRepos(baseCWD); len(discovered) > 1 && contains(discovered) {
			return discovered
		}
	}
	return nil
}

func sameGitScope(panelCWD, panelRoot, cwd, root string) bool {
	if cwd != "" && panelCWD != "" && filepath.Clean(panelCWD) == filepath.Clean(cwd) {
		return true
	}
	return root != "" && panelRoot != "" && filepath.Clean(panelRoot) == filepath.Clean(root)
}

func resetScrollIfSet(sc *ui.ScrollState) {
	if sc != nil {
		sc.ScrollTo(0, 0)
	}
}

func releaseAndDeleteDiffKey(st *TabState, key string) {
	if st == nil || st.DiffCache == nil {
		return
	}
	if entry := st.DiffCache[key]; entry != nil {
		releaseDiffEntry(entry)
	}
	delete(st.DiffCache, key)
}

// reconcileGitOpenDiffs 清理已消失文件的展开态与缓存条目（调用 releaseDiffEntry），并对仍展开的改动文件重新拉取最新 Diff。
func (a *view) reconcileGitOpenDiffs(st *TabState) {
	st.EnsureMaps()
	if !st.Status.IsRepo || len(st.Status.Changes) == 0 {
		st.OpenStaged = map[string]bool{}
		st.OpenUnstaged = map[string]bool{}
		for key, entry := range st.DiffCache {
			if strings.HasPrefix(key, "s:") || strings.HasPrefix(key, "u:") {
				releaseDiffEntry(entry)
				delete(st.DiffCache, key)
			}
		}
		if st.Status.IsRepo && st.Status.Root != "" {
			a.pruneOrphanDiffComments(st.Status.Root, nil, nil)
		}
		return
	}
	stagedSet := map[string]gitutil.FileChange{}
	unstagedSet := map[string]gitutil.FileChange{}
	for _, ch := range st.Status.Changes {
		if ch.Staged {
			stagedSet[ch.Path] = ch
		}
		if ch.Unstaged {
			unstagedSet[ch.Path] = ch
		}
	}
	for path := range st.OpenStaged {
		if ch, ok := stagedSet[path]; ok {
			a.loadGitChangeDiff(st, ch, true)
		} else {
			delete(st.OpenStaged, path)
			releaseAndDeleteDiffKey(st, GitChangeDiffKey(path, true))
		}
	}
	for path := range st.OpenUnstaged {
		if ch, ok := unstagedSet[path]; ok {
			a.loadGitChangeDiff(st, ch, false)
		} else {
			delete(st.OpenUnstaged, path)
			releaseAndDeleteDiffKey(st, GitChangeDiffKey(path, false))
		}
	}
	if st.Status.Root != "" {
		a.pruneOrphanDiffComments(st.Status.Root, stagedSet, unstagedSet)
	}
}

func splitGitChanges(changes []gitutil.FileChange) (staged, unstaged []gitutil.FileChange) {
	for _, ch := range changes {
		if ch.Staged {
			staged = append(staged, ch)
		}
		if ch.Unstaged {
			unstaged = append(unstaged, ch)
		}
	}
	return staged, unstaged
}

// openEnvCommitDialog 从环境卡片唤起提交弹窗：若右侧已展示同仓库 Git 面板则直接复用，否则启用 Host 私有 envCommit。
func (a *view) openEnvCommitDialog(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if panelSt := a.findVisibleGitPanelForCWD(cwd); panelSt != nil {
		if !panelSt.Status.IsRepo {
			if cached, ok := a.cachedGitStatusFor(cwd); ok && cached != nil && cached.IsRepo {
				panelSt.Status = *cached
				panelSt.StatusRev++
			}
		}
		staged, unstaged := splitGitChanges(panelSt.Status.Changes)
		a.openGitCommitDialog(panelSt, len(staged), len(unstaged))
		return
	}
	if a.host.envCommit == nil {
		a.host.envCommit = &TabState{}
	}
	st := a.host.envCommit
	if st.Cwd != cwd {
		st.cancelLife(true)
		st.Busy = false
		st.CommitAction = ""
		st.Cwd = cwd
		st.BranchesLoaded = false
		st.Branches = gitutil.BranchList{}
		st.CommitMsg = ""
		st.CommitTargetNew = false
		st.CommitNewBranch = ""
	}
	if cached, ok := a.cachedGitStatusFor(cwd); ok && cached != nil {
		st.Status = *cached
		st.StatusRev++
	}
	if list, ok := a.app.BranchesFor(cwd); ok {
		st.Branches = list
		st.BranchesLoaded = true
	}
	staged, unstaged := splitGitChanges(st.Status.Changes)
	a.openGitCommitDialog(st, len(staged), len(unstaged))
}

// buildEnvCommitDialogOverlay 在未打开右侧 Git 面板时，经主窗口全局浮层独立挂载提交与推送弹窗。
func (a *view) buildEnvCommitDialogOverlay() {
	ui.Show(func() bool {
		_ = a.app.PanelSignals().WatchPanelModal()
		_ = a.app.PanelSignals().WatchGit()
		st := a.host.envCommit
		return st != nil && st.CommitDialogOpen
	}, func() {
		st := a.host.envCommit
		if st == nil {
			return
		}
		if cached, ok := a.cachedGitStatusFor(st.Cwd); ok && cached != nil && cached.IsRepo {
			st.Status = *cached
		}
		a.buildGitCommitDialog(-1, st)
	})
}

func (a *view) setEnvGitInlineSuccessFor(win *state.WindowScope, cwd, label string) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win.EnvCard.ActiveCWD == cwd {
		win.EnvCard.GitWork.InlineSuccess = label
		win.EnvCard.GitWork.SuccessUntil = time.Time{}
		win.EnvCard.Touch()
		a.app.PanelSignals().BumpPanelModal()
	}
}

func (a *view) runEnvGitQuickAction(cwd string, action envview.GitActionKind) {
	cwd = strings.TrimSpace(cwd)
	win := a.app.CurrentWindow()
	if cwd == "" || win.EnvCard.GitWork.Busy() {
		return
	}
	win.EnvCard.GitWork.InlineSuccess = ""
	win.EnvCard.GitWork.SuccessUntil = time.Time{}
	if action == envview.GitActionCommit || action == envview.GitActionCommitPush {
		a.runEnvGitCommitFlow(win, cwd, action == envview.GitActionCommitPush)
		return
	}
	progress, doneLabel, opLabel := locales.EnvGitPushing(), locales.EnvGitPushed(), locales.GitPush()
	op := gitutil.Push
	switch action {
	case envview.GitActionPull:
		progress = locales.EnvGitPulling()
		doneLabel = locales.EnvGitPulled()
		opLabel = locales.GitPull()
		op = gitutil.Pull
	case envview.GitActionPublish:
		progress, doneLabel, opLabel = locales.EnvGitPublishing(), locales.EnvGitPublished(), locales.GitPublishBranch()
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	win.EnvCard.GitWork.ProgressLabel = progress
	win.EnvCard.Touch()
	a.app.PanelSignals().BumpPanelModal()
	lifeCtx := a.appLifeCtx()
	go func() {
		st, err := gitutil.Inspect(lifeCtx, cwd)
		if err == nil && (!st.IsRepo || st.Root == "") {
			err = errors.New(locales.GitNoRepoTitle())
		}
		if err == nil {
			err = op(lifeCtx, st.Root)
		}
		update(func() {
			win.EnvCard.GitWork.ProgressLabel = ""
			if err != nil {
				a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, formatGitErr(err)), Type: "error"})
				a.syncAfterEnvOrPanelGitMutation(cwd)
				win.EnvCard.Touch()
				a.app.PanelSignals().BumpPanelModal()
				return
			}
			a.syncAfterEnvOrPanelGitMutation(cwd)
			a.setEnvGitInlineSuccessFor(win, cwd, doneLabel)
		})
	}()
}
