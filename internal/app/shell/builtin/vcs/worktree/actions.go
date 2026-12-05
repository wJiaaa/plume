// actions.go 实现工作树合并到基分支、合并后一键归档、从基分支同步、冲突解决/放弃、手动清理与设置页删除动作。
package worktree

import (
	"context"
	"strings"
	"time"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
)

func (p *Plugin) setComposerBusy(sessionID string) bool {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	if p.composer.busySessionID != "" {
		return false
	}
	p.composer.busySessionID = sessionID
	p.composer.menuOpen = false
	return true
}

func (p *Plugin) clearComposerBusy(sessionID string) {
	p.uiMu.Lock()
	if p.composer.busySessionID == sessionID {
		p.composer.busySessionID = ""
	}
	p.uiMu.Unlock()
}

func (p *Plugin) isComposerBusy(sessionID string) bool {
	p.uiMu.Lock()
	busy := p.composer.busySessionID != "" && p.composer.busySessionID == sessionID
	p.uiMu.Unlock()
	return busy
}

func (p *Plugin) runMergeToBase(sessionID string, archiveAfter bool) {
	if p.engine == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if p.isSessionRunning(sessionID) {
		p.pushToast(locales.WtChipRunningDisabled(), "warning")
		return
	}
	if !p.setComposerBusy(sessionID) {
		return
	}
	p.requestRepaint()

	go func() {
		defer func() {
			p.clearComposerBusy(sessionID)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 30*time.Second)
		defer cancel()
		res, err := p.engine.MergeToBase(ctx, sessionID, p.isSessionRunning(sessionID))
		if err != nil {
			p.pushToast(locales.WtMergeFailedToast(err.Error()), "error")
			return
		}
		if res.AlreadyUpToDate {
			p.pushToast(locales.WtMergeUpToDateToast(res.SourceBranch, res.BaseBranch), "info")
		} else {
			p.pushToast(locales.WtMergeSuccessToast(res.SourceBranch, res.BaseBranch), "success")
		}
		p.refreshProbeAsync(sessionID)
		p.refreshGitAndManaged(sessionID)
		if archiveAfter && p.app != nil && p.app.Bus.SetSessionArchived != nil {
			p.runUI(func() {
				p.app.Bus.SetSessionArchived(sessionID, true)
			})
		}
	}()
}

func (p *Plugin) runSyncFromBase(sessionID string) {
	if p.engine == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if p.isSessionRunning(sessionID) {
		p.pushToast(locales.WtChipRunningDisabled(), "warning")
		return
	}
	if !p.setComposerBusy(sessionID) {
		return
	}
	p.requestRepaint()

	go func() {
		defer func() {
			p.clearComposerBusy(sessionID)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 30*time.Second)
		defer cancel()
		res, err := p.engine.SyncFromBase(ctx, sessionID, p.isSessionRunning(sessionID))
		if err != nil {
			p.pushToast(locales.WtSyncFailedToast(err.Error()), "error")
			return
		}
		if rec, ok, _ := p.engine.Store().GetSession(sessionID); ok {
			st := wt.ProbeSession(ctx, rec)
			p.setRecordSnapshot(sessionID, rec, &st)
		}
		switch {
		case res.Conflicted:
			p.pushToast(locales.WtSyncConflictToast(res.BaseBranch, len(res.ConflictFiles)), "warning")
		case res.AlreadyUpToDate:
			p.pushToast(locales.WtSyncUpToDateToast(res.BaseBranch), "info")
		default:
			p.pushToast(locales.WtSyncSuccessToast(res.BaseBranch), "success")
		}
		p.refreshGitAndManaged(sessionID)
	}()
}

func (p *Plugin) runAbortSync(sessionID string) {
	if p.engine == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if !p.setComposerBusy(sessionID) {
		return
	}
	p.requestRepaint()

	go func() {
		defer func() {
			p.clearComposerBusy(sessionID)
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 15*time.Second)
		defer cancel()
		if err := p.engine.AbortSync(ctx, sessionID); err != nil {
			p.pushToast(locales.WtSyncFailedToast(err.Error()), "error")
			return
		}
		if rec, ok, _ := p.engine.Store().GetSession(sessionID); ok {
			st := wt.ProbeSession(ctx, rec)
			p.setRecordSnapshot(sessionID, rec, &st)
		}
		p.pushToast(locales.WtSyncAbortToast(), "success")
		p.refreshGitAndManaged(sessionID)
	}()
}

func (p *Plugin) sendConflictToAgent(sessionID, base string, files []string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString("- ")
		b.WriteString(f)
		b.WriteByte('\n')
	}
	prompt := locales.WtConflictPrompt(base, strings.TrimSpace(b.String()))
	p.SendDiffCommentsToAgent(sessionID, prompt, false)
}

func (p *Plugin) runManualClean() {
	if p.engine == nil {
		return
	}
	p.uiMu.Lock()
	if p.settings.cleaning {
		p.uiMu.Unlock()
		return
	}
	p.settings.cleaning = true
	p.uiMu.Unlock()
	p.requestRepaint()

	go func() {
		defer func() {
			p.uiMu.Lock()
			p.settings.cleaning = false
			p.uiMu.Unlock()
			p.requestRepaint()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 30*time.Second)
		defer cancel()
		_, active := p.collectSessionIDs()
		res, err := p.engine.AutoClean(ctx, active, true)
		if err != nil {
			p.pushToast(locales.WtSettingsDeleteFailedToast(err.Error()), "error")
			return
		}
		p.reloadConfigAndRecords()
		p.refreshManagedListAsync()
		p.pushToast(locales.WtSettingsCleanedToast(len(res.CleanedSessionIDs)), "success")
	}()
}

func (p *Plugin) runDeleteManagedWorktree(item wt.ManagedWorktree) {
	if p.engine == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(p.lifeContext(), 20*time.Second)
		defer cancel()
		if err := p.engine.RemoveOnDelete(ctx, item.SessionID); err != nil {
			p.pushToast(locales.WtSettingsDeleteFailedToast(err.Error()), "error")
			return
		}
		p.removeSnapshot(item.SessionID)
		p.refreshManagedListAsync()
		p.pushToast(locales.WtSettingsDeleteSuccessToast(item.Record.Branch), "success")
	}()
}

func (p *Plugin) refreshGitAndManaged(sessionID string) {
	if p.app != nil && p.app.Bus.RefreshGitStatusFor != nil {
		if snap, ok := p.snapshotOf(sessionID); ok {
			cwd := snap.Record.CWD
			repo := snap.Record.RepoRoot
			p.runUI(func() {
				if cwd != "" {
					p.app.Bus.RefreshGitStatusFor(cwd, true)
				}
				if repo != "" {
					p.app.Bus.RefreshGitStatusFor(repo, true)
				}
			})
		}
	}
	p.refreshManagedListAsync()
}
