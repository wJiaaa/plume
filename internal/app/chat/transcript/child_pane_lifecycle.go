// child_pane_lifecycle.go 管理嵌入式子会话窗格 ChildPane 的卸载草稿落存、删会话清稿、审批认领回收与可见窗格注销。
package transcript

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

func syncChildPaneStreamWatcher(a *state.App, entry *childPaneEntry, chatPane *pane.ChatPane, visible bool, c *ui.Context) {
	if entry == nil {
		return
	}
	var want *state.SessionView
	if visible && a != nil && chatPane != nil && chatPane.SessionID != "" {
		want = a.Views[chatPane.SessionID]
	}
	if entry.watchedView == want {
		return
	}
	if entry.watchedView != nil && entry.watchedView.ActiveStreamWatchers > 0 {
		entry.watchedView.ActiveStreamWatchers--
	}
	entry.watchedView = want
	if want != nil {
		want.ActiveStreamWatchers++
	}
	// 因为此调用可能发生在组件构建或 Watch 期间，经 c.Post 延迟到帧前刷新可见态，避免构建期触发信号写入。
	if a != nil && c != nil {
		c.Post(a.SyncRunningStreamVisibility)
	}
}

func unregisterVisibleChildPane(comp *state.ComposerUIState, target *pane.ChatPane) {
	if comp == nil || target == nil {
		return
	}
	comp.VisibleChildPanes = slices.DeleteFunc(comp.VisibleChildPanes, func(existing *pane.ChatPane) bool {
		return existing == target || (target.ID != "" && existing != nil && existing.ID == target.ID)
	})
}

// Empty 报告当前包装器内是否已无任何活跃子会话窗格缓存。
func (cp *ChildPane) Empty() bool {
	return cp == nil || len(cp.panes) == 0
}

// DiscardSessionDraft 清空绑定到指定已删除会话的子窗格草稿并取消卸载回写，防止关闭收尾时把已删会话草稿写回草稿池。
func (cp *ChildPane) DiscardSessionDraft(sessionID string) {
	if cp == nil || sessionID == "" {
		return
	}
	for _, entry := range cp.panes {
		if entry == nil || entry.pane == nil || entry.pane.SessionID != sessionID {
			continue
		}
		entry.saveDraft = nil
		comp := entry.pane.EnsureComposer()
		comp.ClearMedia()
		comp.ClearText(nil)
	}
}

func (cp *ChildPane) detachEntry(entry *childPaneEntry) (*state.WindowScope, func()) {
	if entry == nil {
		return nil, nil
	}
	if entry.saveDraft != nil {
		entry.saveDraft(entry.pane)
	}
	release := entry.claimRelease
	entry.claimRelease = nil
	entry.claimedSID = ""
	if entry.watchedView != nil && entry.watchedView.ActiveStreamWatchers > 0 {
		entry.watchedView.ActiveStreamWatchers--
	}
	entry.watchedView = nil
	unregisterVisibleChildPane(entry.composer, entry.pane)
	var win *state.WindowScope
	if entry.windowForPane != nil {
		win = entry.windowForPane(entry.pane)
	}
	return win, release
}

// Release 落存可写子窗格草稿、释放指定 PaneID 的审批认领句柄、注销可见子窗格并移除其缓存的 ChatPane 状态。
func (cp *ChildPane) Release(paneID string) {
	if cp == nil {
		return
	}
	id := normalizeChildPaneID(paneID)
	entry := cp.panes[id]
	delete(cp.panes, id)
	win, release := cp.detachEntry(entry)
	if win != nil {
		win.DisposePane(id)
	}
	if release != nil {
		release()
	}
}

// ReleaseAll 落存全部可写子窗格草稿、释放审批认领句柄并清空缓存（供面板关闭或宿主停用时调用）。
func (cp *ChildPane) ReleaseAll() {
	if cp == nil {
		return
	}
	type paneDisposeTarget struct {
		win *state.WindowScope
		id  string
	}
	var releases []func()
	var disposeTargets []paneDisposeTarget
	for id, entry := range cp.panes {
		delete(cp.panes, id)
		win, release := cp.detachEntry(entry)
		if win != nil {
			disposeTargets = append(disposeTargets, paneDisposeTarget{win: win, id: id})
		}
		if release != nil {
			releases = append(releases, release)
		}
	}
	for _, tgt := range disposeTargets {
		tgt.win.DisposePane(tgt.id)
	}
	for _, fn := range releases {
		fn()
	}
}
