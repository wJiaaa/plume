// actions.go 实现工作树合并到基分支、从基分支同步、冲突解决/放弃、菜单底部结果反馈、手动清理与设置页删除动作。
package worktree

import (
	"context"
	"strings"
	"time"

	"plume/internal/app/state"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
)

func (p *Plugin) setComposerBusy(sessionID, kind string) bool {
	next := &composerBusyOp{sessionID: sessionID, kind: kind}
	if !p.busyOp.CompareAndSwap(nil, next) {
		return false
	}
	p.composer.menuNote = nil
	return true
}

func (p *Plugin) clearComposerBusy(sessionID string) {
	for {
		cur := p.busyOp.Load()
		if cur == nil || cur.sessionID != sessionID {
			return
		}
		if p.busyOp.CompareAndSwap(cur, nil) {
			return
		}
	}
}

func (p *Plugin) isComposerBusy(sessionID string) bool {
	cur := p.busyOp.Load()
	return cur != nil && cur.sessionID != "" && cur.sessionID == sessionID
}

func (p *Plugin) composerBusyKind(sessionID string) string {
	cur := p.busyOp.Load()
	if cur == nil || cur.sessionID != sessionID {
		return ""
	}
	return cur.kind
}

func (p *Plugin) setMenuNoteOnUI(sessionID string, note *composerMenuNote) {
	p.runUI(func() {
		if note != nil {
			cp := *note
			cp.sessionID = sessionID
			p.composer.menuNote = &cp
		} else if p.composer.menuNote != nil && p.composer.menuNote.sessionID == sessionID {
			p.composer.menuNote = nil
		}
		p.notifyMenuUI()
	})
}

func (p *Plugin) isSessionArchivedAsync(ctx context.Context, sessionID string) bool {
	archived := false
	p.readOnUI(ctx, func() {
		if p.app == nil {
			return
		}
		for _, s := range p.app.Sessions {
			if s.ID == sessionID {
				archived = s.Archived
				return
			}
		}
	})
	return archived
}

func (p *Plugin) runMergeToBase(sessionID string) {
	if p.engine == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if p.isSessionRunning(sessionID) {
		p.composer.menuNote = &composerMenuNote{sessionID: sessionID, tone: "warn", text: locales.WtRefusedRunning()}
		p.requestRepaint()
		return
	}
	if !p.setComposerBusy(sessionID, "merge") {
		return
	}
	_, activeSnap := p.snapshotSessionsOnUI()
	p.requestRepaint()

	go func() {
		defer func() {
			p.clearComposerBusy(sessionID)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 30*time.Second)
		defer cancel()
		res, err := p.engine.MergeToBase(ctx, sessionID, p.isSessionRunningAsync(ctx, sessionID))
		base := strings.TrimSpace(res.BaseBranch)
		if snap, ok := p.snapshotOf(sessionID); ok {
			if base == "" {
				base = strings.TrimSpace(snap.Record.Base)
			}
			if rec, rok, _ := p.engine.Store().GetSession(sessionID); rok {
				st := wt.ProbeSession(ctx, rec)
				p.setRecordSnapshot(sessionID, rec, &st)
			}
		}
		if base == "" {
			base = "main"
		}
		note := p.describeMergeOutcome(ctx, sessionID, base, res, err)
		p.setMenuNoteOnUI(sessionID, note)
		p.refreshGitAndManaged(sessionID, activeSnap)
	}()
}

func (p *Plugin) runSyncFromBase(sessionID string) {
	if p.engine == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if p.isSessionRunning(sessionID) {
		p.composer.menuNote = &composerMenuNote{sessionID: sessionID, tone: "warn", text: locales.WtRefusedRunning()}
		p.requestRepaint()
		return
	}
	if !p.setComposerBusy(sessionID, "sync") {
		return
	}
	_, activeSnap := p.snapshotSessionsOnUI()
	p.requestRepaint()

	go func() {
		defer func() {
			p.clearComposerBusy(sessionID)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 30*time.Second)
		defer cancel()
		res, err := p.engine.SyncFromBase(ctx, sessionID, p.isSessionRunningAsync(ctx, sessionID))
		base := strings.TrimSpace(res.BaseBranch)
		if rec, ok, _ := p.engine.Store().GetSession(sessionID); ok {
			if base == "" {
				base = strings.TrimSpace(rec.Base)
			}
			st := wt.ProbeSession(ctx, rec)
			p.setRecordSnapshot(sessionID, rec, &st)
		}
		if base == "" {
			base = "main"
		}
		note := describeSyncOutcome(base, res, err)
		p.setMenuNoteOnUI(sessionID, note)
		p.refreshGitAndManaged(sessionID, activeSnap)
	}()
}

func (p *Plugin) runAbortSync(sessionID string) {
	if p.engine == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if p.isSessionRunning(sessionID) {
		p.pushToast(locales.WtChipRunningDisabled(), "warning")
		if p.composer.menuOpen && p.composer.menuSessionID == sessionID {
			p.composer.menuNote = &composerMenuNote{sessionID: sessionID, tone: "warn", text: locales.WtRefusedRunning()}
			p.notifyMenuUI()
		}
		return
	}
	if !p.setComposerBusy(sessionID, "abort") {
		return
	}
	_, activeSnap := p.snapshotSessionsOnUI()
	p.requestRepaint()

	go func() {
		defer func() {
			p.clearComposerBusy(sessionID)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 15*time.Second)
		defer cancel()
		if p.isSessionRunningAsync(ctx, sessionID) {
			p.pushToast(locales.WtChipRunningDisabled(), "warning")
			p.setMenuNoteOnUI(sessionID, &composerMenuNote{tone: "warn", text: locales.WtRefusedRunning()})
			return
		}
		if err := p.engine.AbortSync(ctx, sessionID); err != nil {
			p.setMenuNoteOnUI(sessionID, &composerMenuNote{tone: "warn", text: locales.WtRefusedFailed(err.Error())})
			return
		}
		if rec, ok, _ := p.engine.Store().GetSession(sessionID); ok {
			st := wt.ProbeSession(ctx, rec)
			p.setRecordSnapshot(sessionID, rec, &st)
		}
		p.setMenuNoteOnUI(sessionID, nil)
		p.refreshGitAndManaged(sessionID, activeSnap)
	}()
}

func (p *Plugin) archiveWorktreeSession(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	if p.shellHost.SetSessionArchived != nil {
		p.shellHost.SetSessionArchived(sessionID, true)
	}
}

func (p *Plugin) sendConflictToAgent(sessionID, base string, files []string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	prompt := locales.WtConflictPrompt(base, strings.Join(files, ", "))
	p.SendDiffCommentsToAgent(sessionID, prompt, false)
}

func (p *Plugin) runManualClean() {
	if p.engine == nil {
		return
	}
	if !p.cleaning.CompareAndSwap(false, true) {
		return
	}
	_, activeSnap := p.snapshotSessionsOnUI()
	p.requestRepaint()

	go func() {
		defer func() {
			p.cleaning.Store(false)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 30*time.Second)
		defer cancel()
		_, active, ok := p.collectSessionIDs(ctx, nil, activeSnap)
		if !ok {
			p.pushToast(locales.WtSettingsDeleteFailedToast("failed to snapshot active sessions"), "error")
			return
		}
		res, err := p.engine.AutoClean(ctx, active, true)
		if err != nil {
			p.pushToast(locales.WtSettingsDeleteFailedToast(err.Error()), "error")
			return
		}
		p.reloadConfigAndRecords()
		p.refreshManagedListWithSnapshot(active)
		p.pushToast(locales.WtSettingsCleanedToast(len(res.CleanedSessionIDs)), "success")
	}()
}

func (p *Plugin) runDeleteManagedWorktree(item wt.ManagedWorktree) {
	if p.engine == nil {
		return
	}
	_, activeSnap := p.snapshotSessionsOnUI()
	go func() {
		ctx, cancel := context.WithTimeout(p.lifeContext(), 20*time.Second)
		defer cancel()
		if err := p.engine.RemoveSafe(ctx, item.SessionID); err != nil {
			p.pushToast(locales.WtSettingsDeleteFailedToast(err.Error()), "error")
			return
		}
		p.removeSnapshot(item.SessionID)
		p.refreshManagedListWithSnapshot(activeSnap)
		p.pushToast(locales.WtSettingsDeleteSuccessToast(item.Record.Branch), "success")
	}()
}

func (p *Plugin) refreshGitAndManaged(sessionID string, activeSnap map[string]bool) {
	if snap, ok := p.snapshotOf(sessionID); ok {
		cwd := snap.Record.CWD
		repo := snap.Record.RepoRoot
		p.runUI(func() {
			if p.shellHost.RefreshGitStatusFor == nil {
				return
			}
			if cwd != "" {
				p.shellHost.RefreshGitStatusFor(cwd, true)
			}
			if repo != "" {
				p.shellHost.RefreshGitStatusFor(repo, true)
			}
		})
	}
	p.refreshManagedListWithSnapshot(activeSnap)
}

func paneHasDraft(cp *state.ChatPane) bool {
	if cp == nil {
		return false
	}
	return strings.TrimSpace(cp.Composer.Input) != "" || (cp.Composer.PendingDraftSet && strings.TrimSpace(cp.Composer.PendingDraft) != "")
}

func appendDraftToPane(cp *state.ChatPane, text string) {
	merged := text
	if c := strings.TrimSpace(cp.Composer.Input); c != "" {
		merged = c + "\n\n" + text
	}
	cp.Composer.Input = merged
	cp.Composer.PendingDraft = merged
	cp.Composer.PendingDraftSet = true
	cp.Composer.PendingFocusEnd = true
	cp.Composer.PendingFocus = true
}

func (p *Plugin) hasExistingDraftOnUI(sid string) bool {
	a := p.app
	if a == nil {
		return false
	}
	if sid != "" {
		if sw := a.Panels.SessionWindows[sid]; sw != nil && paneHasDraft(sw.Pane) {
			return true
		}
		for _, cp := range []*state.ChatPane{a.Composer.Panes.Primary, a.Composer.Panes.Secondary} {
			if cp != nil && cp.SessionID == sid && paneHasDraft(cp) {
				return true
			}
		}
		if sid != a.CurrentID {
			d, ok := a.Drafts[sid]
			return ok && strings.TrimSpace(d.Text) != ""
		}
	}
	return strings.TrimSpace(a.Composer.Input) != "" || (a.Composer.PendingDraftSet && strings.TrimSpace(a.Composer.PendingDraft) != "")
}

func (p *Plugin) applyDraftOnUI(sid, text string) {
	a := p.app
	if a == nil {
		return
	}
	if p.shellHost.ApplyComposerDraft != nil {
		p.shellHost.ApplyComposerDraft(sid, text, true, nil)
		return
	}
	if sid != "" {
		if sw := a.Panels.SessionWindows[sid]; sw != nil && sw.Pane != nil {
			appendDraftToPane(sw.Pane, text)
			return
		}
		for _, cp := range []*state.ChatPane{a.Composer.Panes.Primary, a.Composer.Panes.Secondary} {
			if cp != nil && cp.SessionID == sid && sid != a.CurrentID {
				appendDraftToPane(cp, text)
				return
			}
		}
		if sid != a.CurrentID {
			if a.Drafts == nil {
				a.Drafts = map[string]state.SessionDraft{}
			}
			d := a.Drafts[sid]
			if c := strings.TrimSpace(d.Text); c != "" {
				d.Text = c + "\n\n" + text
			} else {
				d.Text = text
			}
			a.Drafts[sid] = d
			return
		}
	}
	merged := text
	if c := strings.TrimSpace(a.Composer.Input); c != "" {
		merged = c + "\n\n" + text
	}
	a.Composer.Input, a.Composer.PendingDraft = merged, merged
	a.Composer.PendingDraftSet, a.Composer.PendingFocusEnd, a.Composer.PendingFocus = true, true, true
}
