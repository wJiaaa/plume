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
	"plume/internal/app/state/kit"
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
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	target[ch.Path] = true
	a.loadGitChangeDiff(st, ch, staged)
	a.Signals.Notify(kit.DomainPanel)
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
		a.Signals.Notify(kit.DomainPanel)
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
	a.Signals.Notify(kit.DomainPanel)
}

const gitDiffImageMaxSide = 1024

func decodeGitDiffBitmap(raw []byte) (bmp *ui.Bitmap, w, h int) {
	if len(raw) == 0 || !kit.IsImageDimensionsSafe(raw) {
		return nil, 0, 0
	}
	b, err := ui.DecodeBitmapScaled(raw, gitDiffImageMaxSide)
	if err != nil || b == nil {
		return nil, 0, 0
	}
	iw, ih := b.Size()
	return b, iw, ih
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
		var oldBmp, newBmp *ui.Bitmap
		var oldW, oldH, newW, newH int
		var oldSz, newSz int64
		var imgTooLarge bool
		if err == nil && detail.IsImage && detail.ImageData != nil {
			img := detail.ImageData
			oldSz, newSz = img.OldSize, img.NewSize
			imgTooLarge = img.OldTooLarge || img.NewTooLarge
			oldBmp, oldW, oldH = decodeGitDiffBitmap(img.OldBytes)
			newBmp, newW, newH = decodeGitDiffBitmap(img.NewBytes)
		}
		update(func() {
			if entry.Gen != gen {
				return
			}
			entry.Loading = false
			if err != nil {
				entry.ErrText = err.Error()
				entry.DiffState = nil
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			var ds *editor.DiffState
			fit := true
			if !detail.IsImage {
				ds, fit = buildGitEditorDiff(displayPath, detail)
			}
			entry.Binary, entry.SizeBytes, entry.IsDir = detail.Binary, detail.SizeBytes, detail.IsDir
			entry.IsImage, entry.ImageTooLarge = detail.IsImage, imgTooLarge
			entry.OldImage, entry.OldImgW, entry.OldImgH, entry.OldSizeBytes = oldBmp, oldW, oldH, oldSz
			entry.NewImage, entry.NewImgW, entry.NewImgH, entry.NewSizeBytes = newBmp, newW, newH, newSz
			entry.OldText, entry.NewText = detail.OldText, detail.NewText
			entry.OldEmpty, entry.NewEmpty = detail.OldText == "", detail.NewText == ""
			entry.DiffState, entry.Fit = ds, fit
			if !detail.IsImage && !detail.Binary && (strings.HasPrefix(key, "s:") || strings.HasPrefix(key, "u:")) {
				oldLines, newLines := splitDiffTextLines(detail.OldText), splitDiffTextLines(detail.NewText)
				scopedPath := scopedDiffCommentPath(key, displayPath)
				gitDiffComments.ReconcileFile(root, scopedPath, oldLines, newLines)
				if strings.HasPrefix(key, "u:") {
					gitDiffComments.ReconcileFile(root, displayPath, oldLines, newLines)
				}
			}
			a.Signals.Notify(kit.DomainPanel)
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

func (a *view) runGitMutation(st *state.GitPanelState, opName string, fn func(ctx context.Context, root string) error, afterOK func()) {
	if st == nil || st.Busy || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	st.Busy = true
	a.Signals.Notify(kit.DomainPanel)
	root := st.Status.Root
	update := a.RT.Dispatch
	go func() {
		err := fn(context.Background(), root)
		update(func() {
			st.Busy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainPanel)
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
	a.Signals.Notify(kit.DomainPanel)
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
		a.Signals.Notify(kit.DomainPanel)
	}
}

func (a *view) initGitRepoInPanel(st *state.GitPanelState) {
	if st == nil || st.Busy || strings.TrimSpace(st.Cwd) == "" {
		return
	}
	st.Busy = true
	a.Signals.Notify(kit.DomainPanel)
	dir := st.Cwd
	update := a.RT.Dispatch
	go func() {
		err := gitutil.InitRepo(context.Background(), dir)
		update(func() {
			st.Busy = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			a.refreshGitPanel(st)
			if a.host.RefreshGitStatusFor != nil {
				a.host.RefreshGitStatusFor(dir, true)
			}
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

func (a *view) draftGitPrompt(prompt string) {
	if cur := strings.TrimSpace(a.Composer.Input); cur == "" {
		a.Composer.Input = prompt
	} else {
		a.Composer.Input = cur + "\n\n" + prompt
	}
	a.Composer.PendingDraft = a.Composer.Input
	a.Composer.PendingDraftSet = true
	a.Composer.PendingFocusEnd = true
	a.Composer.PendingFocus = true
	a.Signals.Notify(kit.DomainComposer)
}

func (a *view) runEnvGitCommitFlow(cwd string, pushAfter bool) {
	var turnModel agent.Model
	var pricing *llm.ModelPricing
	var providerID, modelID string
	if modelCfg, ok := a.ActiveModel(); ok && a.RT != nil && a.RT.Agent != nil && a.host.CreateTurnModel != nil {
		turnModel = a.host.CreateTurnModel(modelCfg)
		if a.host.ResolveComposerModelPricing != nil {
			pricing = a.host.ResolveComposerModelPricing(modelCfg)
		}
		providerID, modelID = modelCfg.ProviderID, modelCfg.ModelID
	}
	sessionID := a.CurrentID
	locale := i18n.Locale()
	ag := a.RT.Agent
	update := a.RT.Dispatch
	a.Overlays.EnvCard.GitWork.ProgressLabel = locales.EnvGitCommitting()
	a.Signals.Notify(kit.DomainOverlays)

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
				a.Signals.Notify(kit.DomainOverlays)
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
		setProgress := func(label string) {
			update(func() {
				a.Overlays.EnvCard.GitWork.ProgressLabel = label
				a.Signals.Notify(kit.DomainOverlays)
			})
		}
		setProgress(locales.EnvGitGeneratingMsg())
		msg, err := generateCommitMessageWithSpend(ctx, ag, turnModel, sessionID, patch.Patch, string(patch.Source), locale, providerID, modelID, pricing)
		if err != nil || strings.TrimSpace(msg) == "" {
			fallbackDialog()
			return
		}
		setProgress(locales.EnvGitCommitting())
		if err := gitutil.Commit(ctx, st.Root, msg); err != nil {
			failToast(locales.GitCommit(), err)
			return
		}
		if pushAfter {
			setProgress(locales.EnvGitPushing())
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
