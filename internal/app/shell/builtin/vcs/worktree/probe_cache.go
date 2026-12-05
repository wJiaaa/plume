// probe_cache.go 维护 Worktree 会话记录与探测状态的内存快照，确保侧栏每帧渲染零阻塞并支持异步刷新。
package worktree

import (
	"context"
	"strings"
	"time"

	wt "plume/internal/core/workspace/gitutil/worktree"
)

const probeTTL = 10 * time.Second

func (p *Plugin) reloadConfigAndRecords() {
	if p.engine == nil {
		return
	}
	cfg, err := p.engine.Config()
	if err != nil {
		cfg = wt.DefaultConfig()
	}
	all, err := p.engine.Store().LoadSessions()
	if err != nil {
		all = map[string]wt.SessionRecord{}
	}
	p.mu.Lock()
	p.cfg = cfg
	next := make(map[string]sessionSnapshot, len(all))
	for sid, rec := range all {
		prev := p.snaps[sid]
		prev.Record = rec
		next[sid] = prev
	}
	p.snaps = next
	p.mu.Unlock()
}

func (p *Plugin) currentConfig() wt.Config {
	p.mu.RLock()
	cfg := p.cfg
	p.mu.RUnlock()
	return cfg.Normalize()
}

func (p *Plugin) snapshotOf(sessionID string) (sessionSnapshot, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return sessionSnapshot{}, false
	}
	p.mu.RLock()
	snap, ok := p.snaps[sid]
	p.mu.RUnlock()
	return snap, ok
}

func (p *Plugin) setRecordSnapshot(sessionID string, rec wt.SessionRecord, probe *wt.ProbeStatus) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.mu.Lock()
	snap := p.snaps[sid]
	snap.Record = rec
	if probe != nil {
		snap.Probe = *probe
		snap.ProbedAt = time.Now()
	}
	p.snaps[sid] = snap
	p.mu.Unlock()
}

func (p *Plugin) removeSnapshot(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.mu.Lock()
	delete(p.snaps, sid)
	delete(p.probing, sid)
	p.mu.Unlock()
	p.uiMu.Lock()
	for k := range p.composer.menuAnchors {
		if k == sid || strings.HasSuffix(k, ":"+sid) {
			delete(p.composer.menuAnchors, k)
		}
	}
	if p.composer.menuSessionID == sid {
		p.composer.menuOpen = false
		p.composer.menuSessionID = ""
		p.composer.menuSlotKey = ""
	}
	p.uiMu.Unlock()
}

func (p *Plugin) refreshProbeAsync(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.engine == nil || !p.enabled.Load() {
		return
	}
	p.mu.Lock()
	if p.probing[sid] {
		p.mu.Unlock()
		return
	}
	snap, ok := p.snaps[sid]
	if !ok || !snap.Record.HasActiveWorktree() {
		p.mu.Unlock()
		return
	}
	p.probing[sid] = true
	rec := snap.Record
	p.mu.Unlock()

	go func() {
		defer func() {
			p.mu.Lock()
			delete(p.probing, sid)
			p.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(p.lifeContext(), 5*time.Second)
		defer cancel()
		st := wt.ProbeSession(ctx, rec)
		p.mu.Lock()
		if cur, exists := p.snaps[sid]; exists {
			cur.Probe = st
			cur.ProbedAt = time.Now()
			p.snaps[sid] = cur
		}
		p.mu.Unlock()
		p.requestRepaint()
	}()
}

// SessionWorktreeMark 供侧栏每帧热路径读取，纯内存零阻塞返回分支名、收回态与冲突态。
func (p *Plugin) SessionWorktreeMark(sessionID string) (branch string, detached bool, conflict bool, ok bool) {
	if !p.enabled.Load() {
		return "", false, false, false
	}
	snap, exists := p.snapshotOf(sessionID)
	if !exists || !snap.Record.HasActiveWorktree() {
		return "", false, false, false
	}
	rec := snap.Record
	detached = rec.Detached || (!snap.ProbedAt.IsZero() && !snap.Probe.Exists)
	conflict = !detached && snap.Probe.Conflicted
	if !rec.Detached && (snap.ProbedAt.IsZero() || time.Since(snap.ProbedAt) > probeTTL) {
		p.refreshProbeAsync(sessionID)
	}
	return rec.Branch, detached, conflict, true
}

// WorktreeDeleteWarning 在打开删除确认框前精确探测未提交文件与未合并提交数。
func (p *Plugin) WorktreeDeleteWarning(sessionID string) (uncommitted []string, unmerged int, branch string, ok bool) {
	if !p.enabled.Load() || p.engine == nil {
		return nil, 0, "", false
	}
	rec, exists, err := p.engine.Store().GetSession(sessionID)
	if err != nil || !exists || !rec.HasActiveWorktree() {
		return nil, 0, "", false
	}
	ctx, cancel := context.WithTimeout(p.lifeContext(), 5*time.Second)
	defer cancel()
	st := wt.ProbeSession(ctx, rec)
	p.setRecordSnapshot(sessionID, rec, &st)
	if len(st.Uncommitted) == 0 && st.UnmergedCount == 0 {
		return nil, 0, rec.Branch, false
	}
	return st.Uncommitted, st.UnmergedCount, rec.Branch, true
}

func (p *Plugin) collectSessionIDs(ctx context.Context, snapExisting, snapActive map[string]bool) (existing map[string]bool, active map[string]bool) {
	existing = map[string]bool{}
	active = map[string]bool{}
	if p.app == nil {
		return existing, active
	}
	if p.app.Store != nil {
		if list, err := p.app.Store.List(ctx); err == nil {
			for _, s := range list {
				existing[s.ID] = true
				if !s.Archived {
					active[s.ID] = true
				}
			}
			return existing, active
		}
	}
	if snapExisting != nil || snapActive != nil {
		for id, ok := range snapExisting {
			if ok {
				existing[id] = true
			}
		}
		for id, ok := range snapActive {
			if ok {
				active[id] = true
				existing[id] = true
			}
		}
		return existing, active
	}
	p.readOnUI(ctx, func() {
		existing, active = p.snapshotSessionsOnUI()
	})
	return existing, active
}

func (p *Plugin) runStartupMaintenance(existingSnap, activeSnap map[string]bool, currentID string) {
	if p.engine == nil || !p.enabled.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(p.lifeContext(), 20*time.Second)
	defer cancel()
	existing, active := p.collectSessionIDs(ctx, existingSnap, activeSnap)
	pruned := 0
	if len(existing) > 0 {
		pruned, _ = p.engine.PruneOrphans(ctx, existing)
	}
	cres, _ := p.engine.AutoClean(ctx, active, false)
	if pruned > 0 || len(cres.CleanedSessionIDs) > 0 {
		p.reloadConfigAndRecords()
	}
	p.refreshManagedListWithSnapshot(active)
	if currentID != "" {
		p.refreshProbeAsync(currentID)
	}
}

func (p *Plugin) refreshManagedListAsync() {
	_, activeSnap := p.snapshotSessionsOnUI()
	p.refreshManagedListWithSnapshot(activeSnap)
}

func (p *Plugin) refreshManagedListWithSnapshot(activeSnap map[string]bool) {
	if p.engine == nil {
		return
	}
	p.uiMu.Lock()
	if p.settings.loadingList {
		p.uiMu.Unlock()
		return
	}
	p.settings.loadingList = true
	p.uiMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(p.lifeContext(), 10*time.Second)
		defer cancel()
		_, active := p.collectSessionIDs(ctx, nil, activeSnap)
		list, err := p.engine.ListManaged(ctx, active)
		p.mu.Lock()
		if err == nil {
			p.managed = list
			for _, item := range list {
				p.snaps[item.SessionID] = sessionSnapshot{
					Record:   item.Record,
					Probe:    item.Probe,
					ProbedAt: time.Now(),
				}
			}
		}
		p.mu.Unlock()
		p.uiMu.Lock()
		p.settings.loadingList = false
		p.uiMu.Unlock()
		p.requestRepaint()
	}()
}
