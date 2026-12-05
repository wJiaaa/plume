// delivery_undo.go 编排交付卡与审核面板的单文件/整轮原子撤销、运行态校验与已开审核面板同步刷新。
package turnhost

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatfilelink "plume/internal/app/chat/filelink"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
)

// RequestDeliveryUndo 打开交付卡单文件或整轮撤销的二次确认弹窗。
func RequestDeliveryUndo(a *state.App, sessionID, cwd, turnKey, singlePath string, changeIDs []string) {
	if a == nil || len(changeIDs) == 0 {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	title := locales.DeliveryUndoAllTitle()
	detail := locales.DeliveryUndoAllDetail()
	if singlePath != "" {
		title = locales.DeliveryUndoFileTitle(filepath.Base(singlePath))
		detail = locales.DeliveryUndoFileDetail(singlePath)
	}
	a.AgentRuntime.Workflow.UndoConfirm = &statewf.DeliveryUndoConfirm{
		SessionID: sessionID,
		CWD:       cwd,
		TurnKey:   turnKey,
		Title:     title,
		Detail:    detail,
		ChangeIDs: append([]string(nil), changeIDs...),
		Single:    singlePath,
	}
}

// ExecuteDeliveryUndo 执行交付卡或审核面板确认后的单文件/整轮原子撤销，并联动审核面板锁定与结果刷新。
func ExecuteDeliveryUndo(a *state.App, _ *ui.Context) {
	req := a.AgentRuntime.Workflow.UndoConfirm
	if req == nil {
		return
	}
	a.AgentRuntime.Workflow.UndoConfirm = nil
	mgr := a.AgentRuntime.Workflow.FileChanges
	if mgr == nil || len(req.ChangeIDs) == 0 {
		return
	}
	if view := a.Views[req.SessionID]; view != nil && (view.Cancel != nil || view.Truncating || view.Compacting) {
		a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast(filechanges.ErrUndoRunning.Error()), Type: "error"})
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	entry := a.AgentRuntime.Workflow.Delivery.Entry(req.TurnKey)
	if entry.Undoing {
		return
	}
	entry.Undoing = true
	setOpenReviewUndoing(a, req.SessionID, req.TurnKey, true)
	runningCWDs := RunningCWDs(a, req.SessionID)
	update := a.Update
	sid, cwd, turnKey, ids := req.SessionID, req.CWD, req.TurnKey, append([]string(nil), req.ChangeIDs...)
	run := func() {
		restored, err := mgr.UndoFiles(sid, cwd, ids, runningCWDs)
		apply := func() {
			entry.Undoing = false
			setOpenReviewUndoing(a, sid, turnKey, false)
			a.AgentRuntime.Workflow.Delivery.Bump()
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast(err.Error()), Type: "error"})
				return
			}
			refreshOpenReviewPanelsAsync(a, mgr, sid, cwd, turnKey)
			refreshAfterDiskChange(a, cwd)
			a.PushToast(ui.Toast{Title: locales.FileUndoSuccessToast(len(restored)), Type: "success"})
			deskwin.NotifyPopoutWindows(a)
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}
	if update == nil {
		run()
		return
	}
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		run()
	}()
}

func forEachReviewPanel(a *state.App, sid, turnKey string, fn func(*statewf.ReviewPanelState)) {
	if a == nil || fn == nil {
		return
	}
	seen := map[*statewf.ReviewPanelState]bool{}
	visit := func(tab *state.PanelTab) {
		if tab == nil || tab.Kind != state.PanelReview || tab.Review == nil || seen[tab.Review] {
			return
		}
		if tab.Review.SessionID != sid || (turnKey != "" && tab.Review.TurnKey != turnKey) {
			return
		}
		seen[tab.Review] = true
		fn(tab.Review)
	}
	for _, tab := range a.PanelTabs {
		visit(tab)
	}
	for _, pw := range a.PanelWindows {
		if pw != nil {
			visit(pw.Tab)
		}
	}
	for _, sp := range a.SessionPanels {
		if sp == nil {
			continue
		}
		for _, tab := range sp.Tabs {
			visit(tab)
		}
	}
}

func setOpenReviewUndoing(a *state.App, sid, turnKey string, undoing bool) {
	forEachReviewPanel(a, sid, turnKey, func(rev *statewf.ReviewPanelState) {
		rev.Undoing = undoing
	})
}

func refreshOpenReviewPanelsAsync(a *state.App, mgr *filechanges.Manager, sid, cwd, turnKey string) {
	if a == nil || mgr == nil {
		return
	}
	forEachReviewPanel(a, sid, turnKey, func(rev *statewf.ReviewPanelState) {
		var allIDs []string
		for _, f := range rev.Summary.Files {
			allIDs = append(allIDs, f.ChangeIDs...)
		}
		origWarns := append([]string(nil), rev.Summary.Warnings...)
		origUnrecorded := rev.Summary.Unrecorded
		refs := []*llm.FileChangeRef{{IDs: allIDs}}
		mergeMeta := func(next filechanges.Summary) filechanges.Summary {
			if len(next.Warnings) == 0 && len(origWarns) > 0 {
				next.Warnings = origWarns
			}
			if !next.Unrecorded && origUnrecorded {
				next.Unrecorded = true
			}
			return next
		}
		if a.Update == nil {
			rev.Summary = mergeMeta(mgr.CollectTurnSummary(sid, cwd, refs))
			rev.DiffStates = map[string]*editor.DiffState{}
			return
		}
		update := a.Update
		a.TurnWG.Add(1)
		go func() {
			defer a.TurnWG.Done()
			nextSum := mergeMeta(mgr.CollectTurnSummary(sid, cwd, refs))
			update(func() {
				rev.Summary = nextSum
				rev.DiffStates = map[string]*editor.DiffState{}
				deskwin.NotifyPopoutWindows(a)
			})
		}()
	})
}

func refreshAfterDiskChange(a *state.App, cwd string) {
	RefreshWorkspaceAfterDiskChange(a, cwd, "")
}

// RefreshWorkspaceAfterDiskChange 在工具写文件或撤销回滚后按目标工作区精准刷新文件缓存、Git 状态与匹配面板，
// 防止后台会话修改项目 B 触发激活会话项目 A 的缓存清空与面板震荡。
func RefreshWorkspaceAfterDiskChange(a *state.App, scopeCWD, touchedPath string) {
	if a == nil {
		return
	}
	cleanScope := canonicalWorkspaceDir(scopeCWD)
	absTouched := resolveTouchedAbsPath(cleanScope, touchedPath)

	if activeWorkspaceMatchesDiskChange(a, cleanScope, absTouched) {
		chatfilelink.InvalidateFileExistCache(a)
	} else {
		invalidateExternalAndIndexForCWD(a, cleanScope, absTouched)
	}

	curCWD := canonicalWorkspaceDir(a.CurrentSessionCWD())
	gitPath := canonicalWorkspaceDir(a.GitStatusPath)
	if a.Update != nil && cleanScope != "" && (dirsOverlap(cleanScope, curCWD) || dirsOverlap(cleanScope, gitPath)) {
		sidebarproj.RefreshGitStatusFor(a, scopeCWD, true)
	}

	if cleanScope == "" || activePanelWorkspaceMatches(a, cleanScope) {
		panelframe.SyncOpenPanelsWorkspace(a, true)
	}
	syncMatchingPopoutPanelsForCWD(a, cleanScope)
}

func activeWorkspaceMatchesDiskChange(a *state.App, cleanScope, absTouched string) bool {
	if cleanScope == "" {
		return true
	}
	curCWD := canonicalWorkspaceDir(a.CurrentSessionCWD())
	existCWD := canonicalWorkspaceDir(a.FileExistCWD)
	if dirsOverlap(cleanScope, curCWD) || dirsOverlap(cleanScope, existCWD) {
		return true
	}
	if absTouched != "" && (dirsOverlap(absTouched, curCWD) || dirsOverlap(absTouched, existCWD)) {
		return true
	}
	if proj := a.CurrentProject(); proj != nil {
		for _, extra := range proj.ExtraFolders() {
			cleanExtra := canonicalWorkspaceDir(extra)
			if dirsOverlap(cleanScope, cleanExtra) || (absTouched != "" && dirsOverlap(absTouched, cleanExtra)) {
				return true
			}
		}
	}
	return false
}

func activePanelWorkspaceMatches(a *state.App, cleanScope string) bool {
	if cleanScope == "" {
		return true
	}
	if dirsOverlap(cleanScope, canonicalWorkspaceDir(a.CurrentSessionCWD())) {
		return true
	}
	if proj := a.CurrentProject(); proj != nil {
		for _, extra := range proj.ExtraFolders() {
			if dirsOverlap(cleanScope, canonicalWorkspaceDir(extra)) {
				return true
			}
		}
	}
	return false
}

func invalidateExternalAndIndexForCWD(a *state.App, cleanScope, absTouched string) {
	if a.ExtFileExistCache != nil {
		if absTouched != "" {
			delete(a.ExtFileExistCache, absTouched)
		}
		if cleanScope != "" {
			for p := range a.ExtFileExistCache {
				if dirsOverlap(cleanScope, canonicalWorkspaceDir(p)) {
					delete(a.ExtFileExistCache, p)
				}
			}
		}
	}
	if cleanScope == "" {
		return
	}
	idx := &chatfilelink.MarkdownWorkspaceIndexes
	idx.Mu.Lock()
	for root, entry := range idx.Roots {
		if entry != nil && dirsOverlap(cleanScope, canonicalWorkspaceDir(root)) {
			entry.At = time.Time{}
			if entry.Indexing {
				entry.Dirty = true
			}
		}
	}
	idx.Mu.Unlock()
}

func syncMatchingPopoutPanelsForCWD(a *state.App, cleanScope string) {
	if cleanScope == "" {
		return
	}
	for _, pw := range a.PanelWindows {
		if pw == nil || pw.Tab == nil || pw.OwnerSessionID == a.CurrentID {
			continue
		}
		switch pw.Tab.Kind {
		case state.PanelFiles:
			if pw.Tab.Files != nil && dirsOverlap(cleanScope, canonicalWorkspaceDir(pw.Tab.Files.RootPath)) && a.Bus.RebindFilesPanel != nil {
				a.Bus.RebindFilesPanel(pw.Tab.Files, pw.Tab.Files.RootPath, pw.Tab.Files.ExtraRoots, true)
			}
		case state.PanelGit:
			if pw.Tab.Git != nil && dirsOverlap(cleanScope, canonicalWorkspaceDir(pw.Tab.Git.Cwd)) && a.Bus.RefreshGitPanel != nil {
				a.Bus.RefreshGitPanel(pw.Tab.Git)
			}
		case state.PanelPreview:
			if pw.Tab.Preview != nil && dirsOverlap(cleanScope, canonicalWorkspaceDir(pw.Tab.Preview.Path)) && a.Bus.RefreshPreviewIfChanged != nil {
				a.Bus.RefreshPreviewIfChanged(pw.Tab.Preview)
			}
		}
	}
}

func resolveTouchedAbsPath(cleanScope, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	p := raw
	if !filepath.IsAbs(p) {
		if cleanScope == "" {
			return ""
		}
		p = filepath.Join(cleanScope, filepath.FromSlash(p))
	}
	return canonicalWorkspaceDir(p)
}

func canonicalWorkspaceDir(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	clean := filepath.Clean(raw)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return clean
}

func dirsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return pathWithinDir(a, b) || pathWithinDir(b, a)
}

func pathWithinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == "" || rel == "." {
		return err == nil && rel == "."
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
