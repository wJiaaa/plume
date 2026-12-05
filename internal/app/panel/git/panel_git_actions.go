// panel_git_actions.go 实现 Git 手风琴 Diff 异步加载与缓存、仓库变更操作、远端拉推与初始化动作。
package git

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

func (a *view) toggleGitChangeFile(st *state.GitPanelState, ch gitutil.FileChange, staged bool) {
	st.EnsureMaps()
	target := st.OpenUnstaged
	if staged {
		target = st.OpenStaged
	}
	if target[ch.Path] {
		delete(target, ch.Path)
		return
	}
	target[ch.Path] = true
	a.loadGitChangeDiff(st, ch, staged)
}

func (a *view) toggleAllGitChanges(st *state.GitPanelState, staged, unstaged []gitutil.FileChange) {
	st.EnsureMaps()
	anyOpen := false
	for _, ch := range staged {
		if st.OpenStaged[ch.Path] {
			anyOpen = true
			break
		}
	}
	if !anyOpen {
		for _, ch := range unstaged {
			if st.OpenUnstaged[ch.Path] {
				anyOpen = true
				break
			}
		}
	}
	if anyOpen {
		st.OpenStaged = map[string]bool{}
		st.OpenUnstaged = map[string]bool{}
		return
	}
	for _, ch := range staged {
		st.OpenStaged[ch.Path] = true
		a.loadGitChangeDiff(st, ch, true)
	}
	for _, ch := range unstaged {
		st.OpenUnstaged[ch.Path] = true
		a.loadGitChangeDiff(st, ch, false)
	}
}

func buildGitEditorDiff(path string, detail gitutil.FileDiffDetail) (*editor.DiffState, bool) {
	if detail.Binary || detail.IsDir || (detail.OldText == "" && detail.NewText == "") {
		return nil, true
	}
	oldBuf := editor.NewBuffer(detail.OldText)
	newBuf := editor.NewBuffer(detail.NewText)
	if lang := editor.LanguageFor(filepath.Base(path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	ds := &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
	}
	added, deleted := ds.Stats()
	fit := added+deleted <= 1200
	ds.FitContent = fit
	return ds, fit
}

func (a *view) loadGitChangeDiff(st *state.GitPanelState, change gitutil.FileChange, staged bool) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	key := GitChangeDiffKey(change.Path, staged)
	a.loadGitDiffCacheEntry(st, key, change.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.LoadFileDiffDetail(ctx, root, change, staged)
	})
}

func (a *view) loadGitDiffCacheEntry(st *state.GitPanelState, key, displayPath string, loader func(ctx context.Context, root string) (gitutil.FileDiffDetail, error)) {
	st.EnsureMaps()
	entry := st.DiffCache[key]
	if entry == nil {
		entry = &state.GitDiffEntry{}
		st.DiffCache[key] = entry
	}
	entry.Loading = true
	entry.ErrText = ""
	entry.Gen++
	gen := entry.Gen
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		detail, err := loader(context.Background(), root)
		var ds *editor.DiffState
		fit := true
		if err == nil {
			ds, fit = buildGitEditorDiff(displayPath, detail)
		}
		update(func() {
			if entry.Gen != gen {
				return
			}
			entry.Loading = false
			if err != nil {
				entry.ErrText = err.Error()
				entry.DiffState = nil
				return
			}
			entry.Binary = detail.Binary
			entry.SizeBytes = detail.SizeBytes
			entry.IsDir = detail.IsDir
			entry.OldEmpty = detail.OldText == ""
			entry.NewEmpty = detail.NewText == ""
			entry.DiffState = ds
			entry.Fit = fit
			a.host.NotifyPopoutWindows()
		})
	}()
}

func (a *view) runGitMutation(st *state.GitPanelState, opName string, fn func(ctx context.Context, root string) error, afterOK func()) {
	if st == nil || st.Busy || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	st.Busy = true
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		err := fn(context.Background(), root)
		update(func() {
			st.Busy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, err.Error()), Type: "error"})
				return
			}
			if afterOK != nil {
				afterOK()
			}
			a.syncGitPanelAndWorkspace(st)
		})
	}()
}

func (a *view) runGitRemoteSync(st *state.GitPanelState, kind, opName string, fn func(ctx context.Context, root string) error) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	if st.SyncKind != "" {
		if st.SyncKind == kind {
			a.cancelGitRemoteSync(st)
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.SyncKind = kind
	st.SyncCancel = cancel
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		err := fn(ctx, root)
		update(func() {
			st.SyncKind = ""
			st.SyncCancel = nil
			if err != nil && !errors.Is(err, context.Canceled) {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, err.Error()), Type: "error"})
			}
			a.syncGitPanelAndWorkspace(st)
		})
	}()
}

func (a *view) cancelGitRemoteSync(st *state.GitPanelState) {
	if st != nil && st.SyncCancel != nil {
		st.SyncCancel()
		st.SyncCancel = nil
	}
}

// triggerSilentGitFetch 在面板打开或刷新后异步静默拉取远端跟踪计数，仅更新 ahead/behind，失败完全静默。
func (a *view) triggerSilentGitFetch(st *state.GitPanelState, root string) {
	if st == nil || strings.TrimSpace(root) == "" {
		return
	}
	baseCtx := a.RT.LifeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if baseCtx.Err() != nil {
		return
	}
	if !a.RT.HasDispatch() {
		return
	}
	cleanRoot := filepath.Clean(root)
	rt := a.RT
	rt.Spawn(func() {
		dist, ok := gitutil.SilentFetch(baseCtx, cleanRoot)
		if !ok || baseCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			if !st.Status.IsRepo || filepath.Clean(st.Status.Root) != cleanRoot {
				return
			}
			if dist.Upstream != "" {
				st.Status.Upstream = dist.Upstream
				st.Status.Ahead = dist.Ahead
				st.Status.Behind = dist.Behind
				if st.Status.Unpushed != nil {
					v := dist.Ahead
					st.Status.Unpushed = &v
				}
				st.StatusRev++
				if a.Workspace.GitStatus != nil && filepath.Clean(a.Workspace.GitStatus.Root) == cleanRoot {
					cp := st.Status
					a.Workspace.GitStatus = &cp
				}
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
			}
		})
	})
}

func (a *view) initGitRepoInPanel(st *state.GitPanelState) {
	if st == nil || st.Busy || strings.TrimSpace(st.Cwd) == "" {
		return
	}
	st.Busy = true
	dir := st.Cwd
	update := a.RT.Dispatch
	go func() {
		err := gitutil.InitRepo(context.Background(), dir)
		update(func() {
			st.Busy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				return
			}
			a.refreshGitPanel(st)
			a.host.RefreshGitStatusFor(dir, true)
			a.host.NotifyPopoutWindows()
		})
	}()
}

func (a *view) draftGitPrompt(c *ui.Context, prompt string) {
	if cur := strings.TrimSpace(a.Composer.Input); cur == "" {
		a.Composer.Input = prompt
	} else {
		a.Composer.Input = cur + "\n\n" + prompt
	}
	a.Composer.PendingDraft = a.Composer.Input
	a.Composer.PendingDraftSet = true
	a.Composer.PendingFocusEnd = true
	a.Composer.PendingFocus = true
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) runEnvGitCommitFlow(cwd string, pushAfter bool) {
	var turnModel agent.Model
	var pricing *llm.ModelPricing
	var providerID, modelID string
	if modelCfg, ok := a.ActiveModel(); ok && a.RT != nil && a.RT.Agent != nil {
		turnModel = a.host.CreateTurnModel(modelCfg)
		pricing = a.host.ResolveComposerModelPricing(modelCfg)
		providerID, modelID = modelCfg.ProviderID, modelCfg.ModelID
	}
	sessionID := a.CurrentID
	locale := i18n.Locale()
	ag := a.RT.Agent
	update := a.RT.Dispatch
	a.Overlays.EnvCard.GitWork.ProgressLabel = locales.EnvGitCommitting()

	go func() {
		ctx := context.Background()
		fallbackDialog := func() {
			fresh, freshErr := gitutil.Inspect(ctx, cwd)
			update(func() {
				a.Overlays.EnvCard.GitWork.ProgressLabel = ""
				if freshErr == nil && fresh.IsRepo {
					if a.Workspace.GitStatusCache == nil {
						a.Workspace.GitStatusCache = map[string]gitutil.Status{}
					}
					a.Workspace.GitStatusCache[cwd] = fresh
					if a.Workspace.GitStatusPath == cwd {
						cp := fresh
						a.Workspace.GitStatus = &cp
					}
				}
				a.syncAfterEnvOrPanelGitMutation(cwd)
				a.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Type: "error"})
				a.openEnvCommitDialog(cwd)
			})
		}
		failToast := func(opLabel string, err error) {
			update(func() {
				a.Overlays.EnvCard.GitWork.ProgressLabel = ""
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, err.Error()), Type: "error"})
				a.syncAfterEnvOrPanelGitMutation(cwd)
			})
		}

		st, err := gitutil.Inspect(ctx, cwd)
		if err != nil || !st.IsRepo || st.Root == "" {
			if err == nil {
				err = errors.New(locales.GitNoRepoTitle())
			}
			failToast(locales.GitCommit(), err)
			return
		}
		for _, ch := range st.Changes {
			if ch.Unstaged {
				if err := gitutil.Stage(ctx, st.Root, ""); err != nil {
					failToast(locales.GitCommit(), err)
					return
				}
				break
			}
		}
		patch, ok, err := gitutil.CollectCommitPatch(ctx, st.Root)
		if err != nil || !ok {
			if err == nil {
				err = errors.New(locales.EnvGitCleanReason())
			}
			failToast(locales.GitCommit(), err)
			return
		}
		if turnModel == nil || ag == nil {
			fallbackDialog()
			return
		}
		update(func() { a.Overlays.EnvCard.GitWork.ProgressLabel = locales.EnvGitGeneratingMsg() })
		msg, err := ag.GenerateCommitMessage(ctx, turnModel, sessionID, patch.Patch, string(patch.Source), locale, providerID, modelID, pricing)
		if err != nil || strings.TrimSpace(msg) == "" {
			fallbackDialog()
			return
		}
		update(func() { a.Overlays.EnvCard.GitWork.ProgressLabel = locales.EnvGitCommitting() })
		if err := gitutil.Commit(ctx, st.Root, msg); err != nil {
			failToast(locales.GitCommit(), err)
			return
		}
		if pushAfter {
			update(func() { a.Overlays.EnvCard.GitWork.ProgressLabel = locales.EnvGitPushing() })
			if err := gitutil.Push(ctx, st.Root); err != nil {
				failToast(locales.GitPush(), err)
				return
			}
		}
		doneLabel := locales.EnvGitCommitted()
		if pushAfter {
			doneLabel = locales.EnvGitCommittedAndPushed()
		}
		update(func() {
			a.Overlays.EnvCard.GitWork.ProgressLabel = ""
			a.syncAfterEnvOrPanelGitMutation(cwd)
			a.setEnvGitInlineSuccess(cwd, doneLabel)
		})
	}()
}
