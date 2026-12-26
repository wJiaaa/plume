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

func (a *view) loadGitDiffCacheEntry(
	st *TabState,
	key, displayPath string,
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
		entry.Loading = false
		entry.LoadingRoot = ""
		entry.LoadingStatusRev = 0
		entry.NeedsReload = false
		entry.reloadDisplay = ""
		entry.reloadLoader = nil
		return
	}
	tabCtx := a.tabLifeCtx(st)
	entry.Loading = true
	entry.LoadingRoot = root
	entry.LoadingStatusRev = st.StatusRev
	entry.NeedsReload = false
	entry.reloadDisplay = ""
	entry.reloadLoader = nil
	st.evictDiffCache(key)
	clearLoading := func() {
		update(func() {
			if st.disposed || entry.Gen != gen {
				return
			}
			entry.Loading = false
			entry.LoadingRoot = ""
			entry.LoadingStatusRev = 0
			entry.NeedsReload = false
			entry.reloadDisplay = ""
			entry.reloadLoader = nil
		})
	}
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
			if st.disposed || entry.Gen != gen {
				return
			}
			entry.Loading = false
			entry.LoadingRoot = ""
			entry.LoadingStatusRev = 0
			scheduleCoalescedReload := func() {
				if !entry.NeedsReload {
					return
				}
				nextDisplay := entry.reloadDisplay
				nextLoader := entry.reloadLoader
				entry.NeedsReload = false
				entry.reloadDisplay = ""
				entry.reloadLoader = nil
				if nextLoader != nil && st.DiffCache[key] == entry && st.Status.Root == root {
					a.loadGitDiffCacheEntry(st, key, nextDisplay, nextLoader)
				}
			}
			if err != nil {
				entry.ErrText = err.Error()
				entry.DiffDoc = nil
				scheduleCoalescedReload()
				a.app.PanelSignals().BumpGit()
				return
			}
			var doc *statewf.DiffDocument
			fit := true
			if !detail.IsImage {
				doc, fit = buildGitDiffDoc(displayPath, detail)
			}
			entry.Binary, entry.SizeBytes, entry.IsDir = detail.Binary, detail.SizeBytes, detail.IsDir
			entry.IsImage, entry.ImageTooLarge = detail.IsImage, imgTooLarge
			entry.OldImage = oldBmp
			entry.OldImgW = oldW
			entry.OldImgH = oldH
			entry.OldSizeBytes = oldSz
			entry.NewImage = newBmp
			entry.NewImgW = newW
			entry.NewImgH = newH
			entry.NewSizeBytes = newSz
			entry.OldText, entry.NewText = detail.OldText, detail.NewText
			entry.OldEmpty, entry.NewEmpty = detail.OldText == "", detail.NewText == ""
			entry.DiffDoc, entry.Fit = doc, fit
			st.touchDiffEntry(entry)
			st.evictDiffCache(key)
			if !detail.IsImage && !detail.Binary && (strings.HasPrefix(key, "s:") || strings.HasPrefix(key, "u:")) {
				oldLines, newLines := splitDiffTextLines(detail.OldText), splitDiffTextLines(detail.NewText)
				scopedPath := scopedDiffCommentPath(key, displayPath)
				gitDiffComments.ReconcileFile(root, scopedPath, oldLines, newLines)
				if strings.HasPrefix(key, "u:") {
					gitDiffComments.ReconcileFile(root, displayPath, oldLines, newLines)
				}
			}
			scheduleCoalescedReload()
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
