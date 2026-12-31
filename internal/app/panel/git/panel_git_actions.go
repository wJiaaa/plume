// panel_git_actions.go 实现 Git 手风琴 Diff 异步加载与缓存、仓库变更操作、远端拉推与初始化动作。
package git

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

func (a *view) toggleGitChangeFile(st *TabState, ch gitutil.FileChange, staged bool) {
	st.EnsureMaps()
	target := st.OpenUnstaged
	if staged {
		target = st.OpenStaged
	}
	if target[ch.Path] {
		delete(target, ch.Path)
		st.evictDiffCache("")
		a.app.PanelSignals().BumpGit()
		return
	}
	target[ch.Path] = true
	a.loadGitChangeDiff(st, ch, staged)
	a.app.PanelSignals().BumpGit()
}

const maxExpandAllGitFiles = 24

func (a *view) toggleAllGitChanges(st *TabState, staged, unstaged []gitutil.FileChange) {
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
		st.evictDiffCache("")
		a.app.PanelSignals().BumpGit()
		return
	}
	total := len(staged) + len(unstaged)
	expanded := 0
	for _, ch := range staged {
		if expanded >= maxExpandAllGitFiles {
			break
		}
		st.OpenStaged[ch.Path] = true
		a.loadGitChangeDiff(st, ch, true)
		expanded++
	}
	for _, ch := range unstaged {
		if expanded >= maxExpandAllGitFiles {
			break
		}
		st.OpenUnstaged[ch.Path] = true
		a.loadGitChangeDiff(st, ch, false)
		expanded++
	}
	if total > maxExpandAllGitFiles {
		a.app.PushToast(ui.Toast{Title: locales.GitDiffExpandAllCapped(maxExpandAllGitFiles, total), Type: "info"})
	}
	a.app.PanelSignals().BumpGit()
}

const gitDiffImageMaxSide = 1024

// gitDiffImageMaxPixels 限制标准图片解码像素总数上限（64M，防高压缩比解压炸弹 OOM）。
const gitDiffImageMaxPixels = 64 * 1000 * 1000

const gitDiffFitMaxLines = 1200

// isGitDiffImageDimensionsSafe 检查标准格式图片头部的像素尺寸是否处于安全阈值内。
func isGitDiffImageDimensionsSafe(raw []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		// 仅拦截标准解码器可识别但尺寸超限的解压炸弹；WebP/BMP 等交由下游安全解码。
		return true
	}
	return cfg.Width > 0 && cfg.Height > 0 && int64(cfg.Width)*int64(cfg.Height) <= gitDiffImageMaxPixels
}

func decodeGitDiffBitmap(raw []byte) (bmp *ui.Bitmap, w, h int, tooLarge bool) {
	if len(raw) == 0 {
		return nil, 0, 0, false
	}
	if !isGitDiffImageDimensionsSafe(raw) {
		return nil, 0, 0, true
	}
	b, err := ui.DecodeBitmapScaled(raw, gitDiffImageMaxSide)
	if err != nil || b == nil {
		return nil, 0, 0, false
	}
	iw, ih := b.Size()
	return b, iw, ih, false
}

func countTextLines(text string) int {
	if text == "" {
		return 0
	}
	trimmed := strings.TrimSuffix(text, "\n")
	if trimmed == "" {
		return 1
	}
	return strings.Count(trimmed, "\n") + 1
}

// buildGitDiffDoc 仅基于线程安全的 editor.NewBuffer + SetLanguage 构造共享 DiffDocument，
// 并直接依据 numstat 增删总行数（无统计时按纯文本最大行数估算）决定 FitContent，严禁构造临时 DiffState.Stats()。
func buildGitDiffDoc(path string, detail gitutil.FileDiffDetail, added, removed int, hasStats bool) (*statewf.DiffDocument, bool) {
	if detail.Binary || detail.IsDir || (detail.OldText == "" && detail.NewText == "") {
		return nil, true
	}
	doc := statewf.NewDiffDocument(path, detail.OldText, detail.NewText)
	if hasStats {
		return doc, added+removed <= gitDiffFitMaxLines
	}
	return doc, max(countTextLines(detail.OldText), countTextLines(detail.NewText)) <= gitDiffFitMaxLines
}

func (a *view) loadGitChangeDiff(st *TabState, change gitutil.FileChange, staged bool) {
	if st == nil || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	key := GitChangeDiffKey(change.Path, staged)
	added, removed := change.UnstagedAdded, change.UnstagedRemoved
	if staged {
		added, removed = change.StagedAdded, change.StagedRemoved
	}
	hasStats := added+removed > 0
	a.loadGitDiffCacheEntry(st, key, change.Path, added, removed, hasStats, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.LoadFileDiffDetail(ctx, root, change, staged)
	})
}

func (a *view) runGitMutation(st *TabState, opName string, fn func(ctx context.Context, root string) error, afterOK func()) {
	if st == nil || st.disposed || st.Busy || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	st.Busy = true
	a.app.PanelSignals().BumpGit()
	root := st.Status.Root
	mutCWD := st.Cwd
	startRepoGen := st.repoGen
	lifeCtx := a.appLifeCtx()
	go func() {
		err := fn(lifeCtx, root)
		update(func() {
			if st.disposed {
				return
			}
			if st.repoGen != startRepoGen {
				if err != nil && !errors.Is(err, context.Canceled) {
					a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, formatGitErr(err)), Type: "error"})
				}
				a.syncAfterEnvOrPanelGitMutation(mutCWD)
				return
			}
			st.Busy = false
			if err != nil {
				a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, formatGitErr(err)), Type: "error"})
				a.app.PanelSignals().BumpGit()
				return
			}
			if afterOK != nil {
				afterOK()
			}
			a.syncGitPanelAndWorkspace(st)
		})
	}()
}

func (a *view) runGitRemoteSync(st *TabState, kind, opName string, fn func(ctx context.Context, root string) error) {
	a.runGitRemoteSyncForRoot(st, "", kind, opName, fn)
}

func (a *view) runGitRemoteSyncForRoot(st *TabState, expectedRoot, kind, opName string, fn func(ctx context.Context, root string) error) {
	if st == nil || st.disposed || !st.Status.IsRepo || st.Status.Root == "" {
		return
	}
	if expectedRoot != "" && filepath.Clean(st.Status.Root) != filepath.Clean(expectedRoot) {
		return
	}
	if st.SyncKind != "" {
		if st.SyncKind == kind {
			a.cancelGitRemoteSync(st)
		}
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.tabLifeCtx(st))
	st.SyncKind = kind
	st.SyncCancel = cancel
	a.app.PanelSignals().BumpGit()
	root := st.Status.Root
	syncCWD := st.Cwd
	startRepoGen := st.repoGen
	go func() {
		err := fn(ctx, root)
		update(func() {
			if st.disposed {
				return
			}
			if st.repoGen != startRepoGen {
				if err != nil && !errors.Is(err, context.Canceled) {
					a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, formatGitErr(err)), Type: "error"})
				}
				a.syncAfterEnvOrPanelGitMutation(syncCWD)
				return
			}
			st.SyncKind = ""
			st.SyncCancel = nil
			if err != nil && !errors.Is(err, context.Canceled) {
				a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, formatGitErr(err)), Type: "error"})
			}
			a.syncGitPanelAndWorkspace(st)
		})
	}()
}

func (a *view) cancelGitRemoteSync(st *TabState) {
	if st != nil && st.SyncCancel != nil {
		st.SyncCancel()
		st.SyncCancel = nil
		a.app.PanelSignals().BumpGit()
	}
}

func (a *view) initGitRepoInPanel(st *TabState) {
	if st == nil || st.disposed || st.Busy || strings.TrimSpace(st.Cwd) == "" {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	st.Busy = true
	a.app.PanelSignals().BumpGit()
	dir := st.Cwd
	startRepoGen := st.repoGen
	lifeCtx := a.appLifeCtx()
	go func() {
		err := gitutil.InitRepo(lifeCtx, dir)
		update(func() {
			if st.disposed {
				return
			}
			if st.repoGen != startRepoGen {
				if err != nil && !errors.Is(err, context.Canceled) {
					a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				}
				if a.host.RefreshGitStatusFor != nil {
					a.host.RefreshGitStatusFor(dir, true)
				}
				return
			}
			st.Busy = false
			if err != nil {
				a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				a.app.PanelSignals().BumpGit()
				return
			}
			a.refreshGitPanel(st)
			if a.host.RefreshGitStatusFor != nil {
				a.host.RefreshGitStatusFor(dir, true)
			}
			a.notifyPopoutWindows()
		})
	}()
}

func (a *view) draftGitPrompt(prompt string) {
	if a.host != nil && a.host.AppendComposerPrompt != nil {
		a.host.AppendComposerPrompt(prompt)
	}
}

func (a *view) runEnvGitCommitFlow(win *state.WindowScope, cwd string, pushAfter bool) {
	if win == nil {
		win = a.app.MainWindow()
	}
	genPlan := a.resolveCommitGenPlan(true)
	runOneshot := a.host.RunOneshotText
	sessionID := a.app.PanelSessionID()
	locale := i18n.Locale()
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	ag := a.app.RT.Agent
	win.EnvCard.GitWork.ProgressLabel = locales.EnvGitCommitting()
	win.EnvCard.Touch()
	a.app.PanelSignals().BumpPanelModal()
	lifeCtx := a.appLifeCtx()

	go func() {
		ctx := lifeCtx
		fallbackDialog := func(reason string) {
			fresh, freshErr := gitutil.Inspect(ctx, cwd)
			update(func() {
				win.EnvCard.GitWork.ProgressLabel = ""
				if freshErr == nil && fresh.IsRepo {
					a.app.SetGitStatusSnapshot(cwd, fresh)
				}
				a.syncAfterEnvOrPanelGitMutation(cwd)
				win.EnvCard.Touch()
				a.app.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: reason, Type: "error"})
				a.openEnvCommitDialog(cwd)
			})
		}
		failToast := func(opLabel string, err error) {
			update(func() {
				win.EnvCard.GitWork.ProgressLabel = ""
				a.app.PushToast(ui.Toast{Title: locales.GitMutationFailedToast(opLabel, formatGitErr(err)), Type: "error"})
				a.syncAfterEnvOrPanelGitMutation(cwd)
				win.EnvCard.Touch()
				a.app.PanelSignals().BumpPanelModal()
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
		if len(st.Changes) == 0 {
			failToast(locales.GitCommit(), errors.New(locales.EnvGitCleanReason()))
			return
		}
		// 因为环境卡一键提交需先校验模型可用性并基于只读合并补丁完成 AI 生成，确认文案就绪后再执行 Stage -> Commit，
		// 所以 AI 不可用、失败或取消时绝不污染工作区暂存态。
		if !genPlan.canGenerate() {
			fallbackDialog(genPlan.reasonText())
			return
		}
		patch, ok, err := gitutil.CollectCommitPatchAll(ctx, st.Root)
		if err != nil || !ok {
			if err == nil {
				err = errors.New(locales.EnvGitCleanReason())
			}
			failToast(locales.GitCommit(), err)
			return
		}
		setProgress := func(label string) {
			update(func() {
				win.EnvCard.GitWork.ProgressLabel = label
				win.EnvCard.Touch()
				a.app.PanelSignals().BumpPanelModal()
			})
		}
		setProgress(locales.EnvGitGeneratingMsg())
		msg, err := generateCommitMessageThreeTier(ctx, ag, genPlan, runOneshot, sessionID, st.Root, patch.Patch, string(patch.Source), locale)
		if err != nil || strings.TrimSpace(msg) == "" {
			desc := ""
			if err != nil {
				desc = formatGitErr(err)
			}
			fallbackDialog(desc)
			return
		}
		setProgress(locales.EnvGitCommitting())
		for _, ch := range st.Changes {
			if ch.Unstaged {
				if err := gitutil.Stage(ctx, st.Root, ""); err != nil {
					failToast(locales.GitCommit(), err)
					return
				}
				break
			}
		}
		if err := gitutil.Commit(ctx, st.Root, msg); err != nil {
			failToast(locales.GitCommit(), err)
			return
		}
		if pushAfter {
			setProgress(locales.EnvGitPushing())
			if err := gitutil.Push(ctx, st.Root); err != nil {
				update(func() { a.syncCommentsAfterCommit(st.Root, true) })
				failToast(locales.GitPush(), err)
				return
			}
		}
		doneLabel := locales.EnvGitCommitted()
		if pushAfter {
			doneLabel = locales.EnvGitCommittedAndPushed()
		}
		update(func() {
			win.EnvCard.GitWork.ProgressLabel = ""
			a.syncCommentsAfterCommit(st.Root, true)
			a.syncAfterEnvOrPanelGitMutation(cwd)
			a.setEnvGitInlineSuccessFor(win, cwd, doneLabel)
		})
	}()
}
