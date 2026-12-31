// panel_git_diff_queue.go 维护 Git 面板标签级取消上下文、仓库代际校验与无锁信号量限流 Diff 队列。
package git

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

const maxConcurrentGitDiffs = 6

// gitDiffSem 以无锁 buffered channel 限制全仓 Git 面板同时在途的 Diff 加载协程与子进程峰值。
var gitDiffSem = make(chan struct{}, maxConcurrentGitDiffs)

func (a *view) appLifeCtx() context.Context {
	if a != nil && a.app != nil && a.app.RT != nil && a.app.RT.LifeCtx != nil {
		return a.app.RT.LifeCtx
	}
	return context.Background()
}

func (a *view) tabLifeCtx(st *TabState) context.Context {
	if st == nil {
		return a.appLifeCtx()
	}
	if st.disposed {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	if st.lifeCtx == nil {
		st.lifeCtx, st.lifeCancel = context.WithCancel(a.appLifeCtx())
	}
	return st.lifeCtx
}

func (st *TabState) cancelLife(bumpRepoGen bool) {
	if st == nil {
		return
	}
	if st.lifeCancel != nil {
		st.lifeCancel()
		st.lifeCancel = nil
	}
	st.lifeCtx = nil
	if bumpRepoGen {
		st.repoGen++
	}
}

type gitDiffBuildResult struct {
	detail      gitutil.FileDiffDetail
	oldBmp      *ui.Bitmap
	newBmp      *ui.Bitmap
	oldW, oldH  int
	newW, newH  int
	oldSz       int64
	newSz       int64
	oldTooLarge bool
	newTooLarge bool
	doc         *statewf.DiffDocument
	fit         bool
	oldEmpty    bool
	newEmpty    bool
	oldLines    []string
	newLines    []string
}

func (e *DiffEntry) clearPendingReload() {
	if e == nil {
		return
	}
	e.NeedsReload = false
	e.reloadDisplay = ""
	e.reloadAdded = 0
	e.reloadRemoved = 0
	e.reloadHasStats = false
	e.reloadLoader = nil
}

func (e *DiffEntry) clearLoadingState() {
	if e == nil {
		return
	}
	e.Loading = false
	e.LoadingRoot = ""
	e.LoadingStatusRev = 0
	e.clearPendingReload()
}

func buildGitDiffLoadResult(
	displayPath string,
	detail gitutil.FileDiffDetail,
	statAdded, statRemoved int,
	hasStats, isChangeKey bool,
) gitDiffBuildResult {
	res := gitDiffBuildResult{detail: detail, fit: true}
	if detail.IsImage && detail.ImageData != nil {
		img := detail.ImageData
		res.oldSz, res.newSz = img.OldSize, img.NewSize
		var oldPixelLarge, newPixelLarge bool
		res.oldBmp, res.oldW, res.oldH, oldPixelLarge = decodeGitDiffBitmap(img.OldBytes)
		res.newBmp, res.newW, res.newH, newPixelLarge = decodeGitDiffBitmap(img.NewBytes)
		res.oldTooLarge = img.OldTooLarge || oldPixelLarge
		res.newTooLarge = img.NewTooLarge || newPixelLarge
		return res
	}
	// editor.NewBuffer + SetLanguage 线程安全，在后台协程完成构建，主线程零同步 Diff/Buffer 构造开销。
	res.doc, res.fit = buildGitDiffDoc(displayPath, detail, statAdded, statRemoved, hasStats)
	res.oldEmpty = detail.OldText == ""
	res.newEmpty = detail.NewText == ""
	if !detail.Binary && isChangeKey {
		res.oldLines = splitDiffTextLines(detail.OldText)
		res.newLines = splitDiffTextLines(detail.NewText)
	}
	return res
}

func (a *view) applyGitDiffLoadResult(
	st *TabState,
	key, root, displayPath string,
	entry *DiffEntry,
	isChangeKey bool,
	res gitDiffBuildResult,
) {
	detail := res.detail
	entry.Binary = detail.Binary
	entry.SizeBytes = detail.SizeBytes
	entry.IsDir = detail.IsDir
	entry.IsImage = detail.IsImage
	entry.OldImageTooLarge = res.oldTooLarge
	entry.NewImageTooLarge = res.newTooLarge
	entry.OldImage = res.oldBmp
	entry.OldImgW = res.oldW
	entry.OldImgH = res.oldH
	entry.OldSizeBytes = res.oldSz
	entry.NewImage = res.newBmp
	entry.NewImgW = res.newW
	entry.NewImgH = res.newH
	entry.NewSizeBytes = res.newSz
	entry.OldEmpty = res.oldEmpty
	entry.NewEmpty = res.newEmpty
	entry.DiffDoc = res.doc
	entry.Fit = res.fit
	st.touchDiffEntry(entry)
	st.evictDiffCache(key)
	if !detail.IsImage && !detail.Binary && isChangeKey {
		scopedPath := scopedDiffCommentPath(key, displayPath)
		comments := a.diffComments()
		comments.ReconcileFile(root, scopedPath, res.oldLines, res.newLines)
		if strings.HasPrefix(key, "u:") {
			comments.ReconcileFile(root, displayPath, res.oldLines, res.newLines)
		}
	}
}

func (a *view) flushCoalescedGitDiffReload(st *TabState, key, root string, entry *DiffEntry) {
	if !entry.NeedsReload {
		return
	}
	nextDisplay := entry.reloadDisplay
	nextAdded := entry.reloadAdded
	nextRemoved := entry.reloadRemoved
	nextHasStats := entry.reloadHasStats
	nextLoader := entry.reloadLoader
	entry.clearPendingReload()
	// 合并重读前复核文件仍处于展开态，避免用户在途收起后仍触发多余后台读取。
	if nextLoader != nil && st.DiffCache[key] == entry && st.Status.Root == root && st.isDiffKeyOpen(key) {
		a.loadGitDiffCacheEntry(st, key, nextDisplay, nextAdded, nextRemoved, nextHasStats, nextLoader)
	}
}

func (a *view) loadGitDiffCacheEntry(
	st *TabState,
	key, displayPath string,
	statAdded, statRemoved int,
	hasStats bool,
	loader func(ctx context.Context, root string) (gitutil.FileDiffDetail, error),
) {
	if st == nil || st.disposed {
		return
	}
	st.EnsureMaps()
	root := st.Status.Root
	entry := st.DiffCache[key]
	if entry != nil && entry.Loading && entry.LoadingRoot == root {
		if st.StatusRev > entry.LoadingStatusRev {
			// 在途加载期间仓库状态推进时标记合并重读并保存最新 loader，待本轮结束后补发单次最新读取。
			entry.NeedsReload = true
			entry.reloadDisplay = displayPath
			entry.reloadAdded = statAdded
			entry.reloadRemoved = statRemoved
			entry.reloadHasStats = hasStats
			entry.reloadLoader = loader
		}
		st.touchDiffEntry(entry)
		return
	}
	if entry == nil {
		entry = &DiffEntry{}
		st.DiffCache[key] = entry
	}
	st.touchDiffEntry(entry)
	entry.ErrText = ""
	entry.Gen++
	gen := entry.Gen
	update := a.app.RT.DispatchFn()
	if update == nil {
		entry.clearLoadingState()
		return
	}
	tabCtx := a.tabLifeCtx(st)
	entry.Loading = true
	entry.LoadingRoot = root
	entry.LoadingStatusRev = st.StatusRev
	entry.clearPendingReload()
	st.evictDiffCache(key)
	clearLoading := func() {
		update(func() {
			if st.disposed || entry.Gen != gen {
				return
			}
			entry.clearLoadingState()
		})
	}
	isChangeKey := strings.HasPrefix(key, "s:") || strings.HasPrefix(key, "u:")
	go func() {
		// 先等信号量或取消；拿到令牌后二次检查 ctx，防止 select 随机命中令牌导致已取消任务仍拉起 git 进程。
		select {
		case gitDiffSem <- struct{}{}:
			defer func() { <-gitDiffSem }()
		case <-tabCtx.Done():
			clearLoading()
			return
		}
		if tabCtx.Err() != nil {
			clearLoading()
			return
		}
		detail, err := loader(tabCtx, root)
		if tabCtx.Err() != nil {
			clearLoading()
			return
		}
		var res gitDiffBuildResult
		if err == nil {
			res = buildGitDiffLoadResult(displayPath, detail, statAdded, statRemoved, hasStats, isChangeKey)
		}
		update(func() {
			if st.disposed || entry.Gen != gen {
				return
			}
			entry.Loading = false
			entry.LoadingRoot = ""
			entry.LoadingStatusRev = 0
			if err != nil {
				entry.ErrText = formatGitErr(err)
				entry.DiffDoc = nil
				a.flushCoalescedGitDiffReload(st, key, root, entry)
				a.app.PanelSignals().BumpGit()
				return
			}
			a.applyGitDiffLoadResult(st, key, root, displayPath, entry, isChangeKey, res)
			a.flushCoalescedGitDiffReload(st, key, root, entry)
			a.app.PanelSignals().BumpGit()
			a.notifyPopoutWindows()
		})
	}()
}

func (a *view) finishCommitGenIntoDialog(st *TabState, startRepoGen uint64, msg string, err error) {
	if st == nil || st.disposed || st.repoGen != startRepoGen {
		return
	}
	st.Busy, st.CommitAction = false, ""
	if errors.Is(err, context.Canceled) {
		a.app.PanelSignals().BumpPanelModal()
		a.app.PanelSignals().BumpGit()
		return
	}
	if err != nil || strings.TrimSpace(msg) == "" {
		desc := ""
		if err != nil {
			desc = err.Error()
		}
		a.app.PushToast(ui.Toast{Title: locales.EnvGitGenerateFailed(), Description: desc, Type: "error"})
	} else {
		st.CommitMsg = strings.TrimSpace(msg)
	}
	a.app.PanelSignals().BumpPanelModal()
	a.app.PanelSignals().BumpGit()
}
