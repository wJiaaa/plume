// panel_git.go 定义 Git 面板三视图状态结构，管理面板打开、仓库切换与状态刷新生命周期。
package git

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func GitChangeDiffKey(path string, staged bool) string {
	if staged {
		return "s:" + path
	}
	return "u:" + path
}

func (a *view) openGitPanel(c *ui.Context) {
	a.openGitPanelFor(c, a.CurrentSessionCWD())
}

func (a *view) openGitPanelFor(c *ui.Context, cwd string) {
	a.ClosePanelAddMenu()
	a.Panels.PanelOpen = true
	if existing := a.FindPanelTabByKind(state.PanelGit); existing != nil {
		a.DropActiveStartTab()
		a.Panels.ActivePanelTabID = existing.Id
		if existing.Git == nil {
			existing.Git = &state.GitPanelState{}
		}
		if cwd != "" && existing.Git.Cwd != cwd {
			a.switchGitPanelCWD(existing.Git, cwd)
		} else {
			if cwd != "" {
				existing.Git.Cwd = cwd
			}
			a.refreshGitPanel(existing.Git)
		}
		a.host.SyncCurrentSessionPanelPersistence()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.Panels.NextPanelTabID++
	st := &state.GitPanelState{Cwd: cwd}
	tab := &state.PanelTab{
		Id:   a.Panels.NextPanelTabID,
		Kind: state.PanelGit,
		Git:  st,
	}
	a.InsertPanelTab(tab)
	a.refreshGitPanel(st)
	a.host.SyncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) switchGitPanelCWD(st *state.GitPanelState, cwd string) {
	if st == nil {
		return
	}
	a.cancelGitRemoteSync(st)
	a.cancelSilentGitFetch(st)
	a.clearDiffDraftForState(st)
	st.RiskyRepoKind = gitutil.RiskyRepoNone
	st.Cwd = cwd
	st.RepoMenuOpen = false
	st.OpenStaged = map[string]bool{}
	st.OpenUnstaged = map[string]bool{}
	st.CollapsedDirs = map[string]bool{}
	st.DiffCache = map[string]*state.GitDiffEntry{}
	st.HistoryLoaded = false
	st.Commits = nil
	st.ExpandedCommit = ""
	st.CommitFiles = nil
	st.CommitOpenFiles = map[string]bool{}
	st.BranchesLoaded = false
	st.Branches = gitutil.BranchList{}
	st.CompareBase = ""
	st.CompareHead = ""
	st.CompareFiles = nil
	st.CompareOpenFiles = map[string]bool{}
	st.DiscardConfirm = nil
	st.DeleteBranchConfirm = ""
	a.refreshGitPanel(st)
}

func (a *view) refreshGitPanel(st *state.GitPanelState) {
	if st == nil {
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
		return
	}
	st.Loading = true
	st.ErrText = ""
	st.BrokenRepo = false
	st.Gen++
	gen := st.Gen
	prevSubRepos := append([]string(nil), st.SubRepos...)
	baseCWD := strings.TrimSpace(a.CurrentSessionCWD())
	update := a.RT.Dispatch
	go func() {
		res, err := gitutil.Inspect(context.Background(), cwd)
		var worktrees []gitutil.WorktreeRef
		var subRepos []string
		risky := gitutil.RiskyRepoNone
		if err == nil && res.IsRepo && res.Root != "" {
			risky = gitutil.DetectRiskyRepo(res.Root)
			worktrees, _ = gitutil.ListWorktrees(context.Background(), res.Root)
			subRepos = resolveSiblingSubRepos(prevSubRepos, baseCWD, cwd, res.Root)
		} else if err == nil && !res.IsRepo {
			subRepos = gitutil.DiscoverSubRepos(cwd)
		}
		update(func() {
			if st.Gen != gen {
				return
			}
			st.Loading = false
			if err != nil {
				st.ErrText = err.Error()
				st.BrokenRepo = !res.IsRepo
				st.RiskyRepoKind = gitutil.RiskyRepoNone
				if res.IsRepo {
					st.Status = res
					st.StatusRev++
				}
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				return
			}
			st.Status = res
			st.StatusRev++
			st.Worktrees = worktrees
			st.SubRepos = subRepos
			st.RiskyRepoKind = risky
			if a.Workspace.GitStatusPath == cwd {
				cp := res
				a.Workspace.GitStatus = &cp
			}
			a.reconcileGitOpenDiffs(st)
			if st.View == state.GitViewHistory {
				a.loadGitHistory(st, true)
			} else if st.View == state.GitViewBranches {
				a.loadGitBranches(st, true)
			}
			if risky == gitutil.RiskyRepoNone && res.IsRepo && res.Root != "" && res.RemoteState != gitutil.RemoteNone && res.RemoteState != "" {
				a.triggerSilentGitFetch(st, res.Root)
			}
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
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

// reconcileGitOpenDiffs 清理已消失文件的展开态，并对仍展开的改动文件重新拉取最新 Diff。
func (a *view) reconcileGitOpenDiffs(st *state.GitPanelState) {
	st.EnsureMaps()
	if !st.Status.IsRepo || len(st.Status.Changes) == 0 {
		st.OpenStaged = map[string]bool{}
		st.OpenUnstaged = map[string]bool{}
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
			delete(st.DiffCache, GitChangeDiffKey(path, true))
		}
	}
	for path := range st.OpenUnstaged {
		if ch, ok := unstagedSet[path]; ok {
			a.loadGitChangeDiff(st, ch, false)
		} else {
			delete(st.OpenUnstaged, path)
			delete(st.DiffCache, GitChangeDiffKey(path, false))
		}
	}
}

func PanelTabHasGitDialog(tab *state.PanelTab) bool {
	if tab == nil || tab.Git == nil {
		return false
	}
	st := tab.Git
	return st.CommitDialogOpen || st.DiscardConfirm != nil || st.DeleteBranchConfirm != ""
}

// hasMainGitDialog 仅检查主窗口面板及环境卡片独立提交弹窗，避免独立面板窗中的 Git 弹窗误锁主窗口。
func (a *view) hasMainGitDialog() bool {
	if a.Workspace.EnvCommitState != nil && a.Workspace.EnvCommitState.CommitDialogOpen {
		return true
	}
	for _, tab := range a.Panels.PanelTabs {
		if PanelTabHasGitDialog(tab) {
			return true
		}
	}
	return false
}

func (a *view) hasGitDialog() bool {
	if a.hasMainGitDialog() {
		return true
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && PanelTabHasGitDialog(pw.Tab) {
			return true
		}
	}
	return false
}

// gitSmallPillButton 保留给审批条等已有调用方复用的紧凑卡片按钮。
func (a *view) gitSmallPillButton(c *ui.Context, key, label string, p theme.Palette, disabled bool, onClick func()) {
	kit.ActionButton(c, p, kit.ActionButtonSpec{
		Key:      key,
		Label:    label,
		Tone:     kit.ActionToneCard,
		Size:     kit.ActionSizeXS,
		Disabled: disabled,
		OnClick:  onClick,
	})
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

// openEnvCommitDialog 从环境卡片唤起提交弹窗：若右侧已展示同仓库 Git 面板则直接复用，否则启用独立 EnvCommitState。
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
	if a.Workspace.EnvCommitState == nil {
		a.Workspace.EnvCommitState = &state.GitPanelState{}
	}
	st := a.Workspace.EnvCommitState
	if st.Cwd != cwd {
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
	if list, ok := a.Workspace.BranchCache[cwd]; ok {
		st.Branches = list
		st.BranchesLoaded = true
	}
	staged, unstaged := splitGitChanges(st.Status.Changes)
	a.openGitCommitDialog(st, len(staged), len(unstaged))
}

// buildEnvCommitDialogOverlay 在未打开右侧 Git 面板时，经主窗口全局浮层独立挂载提交与推送弹窗。
func (a *view) buildEnvCommitDialogOverlay(c *ui.Context, p theme.Palette) {
	st := a.Workspace.EnvCommitState
	if st == nil || !st.CommitDialogOpen {
		return
	}
	if cached, ok := a.cachedGitStatusFor(st.Cwd); ok && cached != nil && cached.IsRepo {
		st.Status = *cached
	}
	m := locales.In(c.Locale())
	staged, unstaged := splitGitChanges(st.Status.Changes)
	plan := ComputeGitSyncPlan(st.Status, m)
	a.buildGitCommitDialog(c, -1, st, staged, unstaged, plan, p)
}

func (a *view) setEnvGitInlineSuccess(cwd, label string) {
	if a.Overlays.EnvCard.ActiveCWD == cwd {
		a.Overlays.EnvCard.GitWork.InlineSuccess = label
		a.Overlays.EnvCard.GitWork.SuccessUntil = time.Time{}
	}
}

func (a *view) runEnvGitQuickAction(cwd string, action envview.GitActionKind) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || a.Overlays.EnvCard.GitWork.Busy() {
		return
	}
	a.Overlays.EnvCard.GitWork.InlineSuccess = ""
	a.Overlays.EnvCard.GitWork.SuccessUntil = time.Time{}
	if action == envview.GitActionCommit || action == envview.GitActionCommitPush {
		a.runEnvGitCommitFlow(cwd, action == envview.GitActionCommitPush)
		return
	}
	progress, doneLabel, opLabel := locales.EnvGitPushing(), locales.EnvGitPushed(), locales.GitPush()
	op := gitutil.Push
	switch action {
	case envview.GitActionPull:
		progress, doneLabel, opLabel, op = locales.EnvGitPulling(), locales.EnvGitPulled(), locales.GitPull(), gitutil.Pull
	case envview.GitActionPublish:
		progress, doneLabel, opLabel = locales.EnvGitPublishing(), locales.EnvGitPublished(), locales.GitPublishBranch()
	}
	a.Overlays.EnvCard.GitWork.ProgressLabel = progress
	update := a.RT.Dispatch
	go func() {
		ctx := context.Background()
		st, err := gitutil.Inspect(ctx, cwd)
		if err == nil && (!st.IsRepo || st.Root == "") {
			err = errors.New(locales.GitNoRepoTitle())
		}
		if err == nil {
			err = op(ctx, st.Root)
		}
		update(func() {
			a.Overlays.EnvCard.GitWork.ProgressLabel = ""
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, err.Error()), Type: "error"})
				a.syncAfterEnvOrPanelGitMutation(cwd)
				return
			}
			a.syncAfterEnvOrPanelGitMutation(cwd)
			a.setEnvGitInlineSuccess(cwd, doneLabel)
		})
	}()
}
