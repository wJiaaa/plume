// panel_git_actions.go 实现 Git 手风琴 Diff 异步加载与缓存、仓库变更操作、远端拉推与初始化动作。
package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/gitutil"
	"plume/internal/locales"
)

func (a *app) toggleGitChangeFile(st *gitPanelState, ch gitutil.FileChange, staged bool) {
	st.ensureMaps()
	target := st.openUnstaged
	if staged {
		target = st.openStaged
	}
	if target[ch.Path] {
		delete(target, ch.Path)
		return
	}
	target[ch.Path] = true
	a.loadGitChangeDiff(st, ch, staged)
}

func (a *app) toggleAllGitChanges(st *gitPanelState, staged, unstaged []gitutil.FileChange) {
	st.ensureMaps()
	anyOpen := false
	for _, ch := range staged {
		if st.openStaged[ch.Path] {
			anyOpen = true
			break
		}
	}
	if !anyOpen {
		for _, ch := range unstaged {
			if st.openUnstaged[ch.Path] {
				anyOpen = true
				break
			}
		}
	}
	if anyOpen {
		st.openStaged = map[string]bool{}
		st.openUnstaged = map[string]bool{}
		return
	}
	for _, ch := range staged {
		st.openStaged[ch.Path] = true
		a.loadGitChangeDiff(st, ch, true)
	}
	for _, ch := range unstaged {
		st.openUnstaged[ch.Path] = true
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

func (a *app) loadGitChangeDiff(st *gitPanelState, change gitutil.FileChange, staged bool) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	key := gitChangeDiffKey(change.Path, staged)
	a.loadGitDiffCacheEntry(st, key, change.Path, func(ctx context.Context, root string) (gitutil.FileDiffDetail, error) {
		return gitutil.LoadFileDiffDetail(ctx, root, change, staged)
	})
}

func (a *app) loadGitDiffCacheEntry(st *gitPanelState, key, displayPath string, loader func(ctx context.Context, root string) (gitutil.FileDiffDetail, error)) {
	st.ensureMaps()
	entry := st.diffCache[key]
	if entry == nil {
		entry = &gitDiffEntry{}
		st.diffCache[key] = entry
	}
	entry.loading = true
	entry.errText = ""
	entry.gen++
	gen := entry.gen
	root := st.status.Root
	update := a.update
	go func() {
		detail, err := loader(context.Background(), root)
		var ds *editor.DiffState
		fit := true
		if err == nil {
			ds, fit = buildGitEditorDiff(displayPath, detail)
		}
		update(func() {
			if entry.gen != gen {
				return
			}
			entry.loading = false
			if err != nil {
				entry.errText = err.Error()
				entry.diffState = nil
				return
			}
			entry.binary = detail.Binary
			entry.sizeBytes = detail.SizeBytes
			entry.isDir = detail.IsDir
			entry.oldEmpty = detail.OldText == ""
			entry.newEmpty = detail.NewText == ""
			entry.diffState = ds
			entry.fit = fit
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) runGitMutation(st *gitPanelState, opName string, fn func(ctx context.Context, root string) error, afterOK func()) {
	if st == nil || st.busy || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	st.busy = true
	root := st.status.Root
	update := a.update
	go func() {
		err := fn(context.Background(), root)
		update(func() {
			st.busy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, err.Error()), Type: "error"})
				return
			}
			if afterOK != nil {
				afterOK()
			}
			a.refreshGitPanel(st)
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) runGitRemoteSync(st *gitPanelState, kind, opName string, fn func(ctx context.Context, root string) error) {
	if st == nil || !st.status.IsRepo || st.status.Root == "" {
		return
	}
	if st.syncKind != "" {
		if st.syncKind == kind {
			a.cancelGitRemoteSync(st)
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.syncKind = kind
	st.syncCancel = cancel
	root := st.status.Root
	update := a.update
	go func() {
		err := fn(ctx, root)
		update(func() {
			st.syncKind = ""
			st.syncCancel = nil
			if err != nil && !errors.Is(err, context.Canceled) {
				a.pushToast(ui.Toast{Title: locales.GitMutationFailedToast(opName, err.Error()), Type: "error"})
			}
			a.refreshGitPanel(st)
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) cancelGitRemoteSync(st *gitPanelState) {
	if st != nil && st.syncCancel != nil {
		st.syncCancel()
		st.syncCancel = nil
	}
}

func (a *app) initGitRepoInPanel(st *gitPanelState) {
	if st == nil || st.busy || strings.TrimSpace(st.cwd) == "" {
		return
	}
	st.busy = true
	dir := st.cwd
	update := a.update
	go func() {
		err := gitutil.InitRepo(context.Background(), dir)
		update(func() {
			st.busy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitMutationFailedToast(locales.GitInitRepo(), err.Error()), Type: "error"})
				return
			}
			a.refreshGitPanel(st)
			a.refreshGitStatusFor(dir, true)
			a.notifyPopoutWindows()
		})
	}()
}

func (a *app) draftGitPrompt(c *ui.Context, prompt string) {
	if cur := strings.TrimSpace(a.input); cur == "" {
		a.input = prompt
	} else {
		a.input = cur + "\n\n" + prompt
	}
	a.pendingDraft = a.input
	a.pendingDraftSet = true
	a.pendingFocusEnd = true
	a.pendingFocus = true
	if c != nil {
		c.Invalidate()
	}
}
