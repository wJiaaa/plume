// probe_cache.go 维护 Worktree 会话记录与探测状态的内存快照，确保侧栏每帧渲染零阻塞并支持异步刷新。
package worktree

import (
	"context"
	"strings"
	"time"

	wt "plume/internal/core/workspace/gitutil/worktree"
	corescripts "plume/internal/core/workspace/project/scripts"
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

func (p *Plugin) collectSessionIDs(ctx context.Context, snapExisting, snapActive map[string]bool) (existing map[string]bool, active map[string]bool, ok bool) {
	existing = map[string]bool{}
	active = map[string]bool{}
	if p.app == nil {
		return existing, active, false
	}
	if p.app.Store != nil {
		if list, err := p.app.Store.List(ctx); err == nil {
			for _, s := range list {
				existing[s.ID] = true
				if !s.Archived {
					active[s.ID] = true
				}
			}
			return existing, active, true
		}
	}
	if snapExisting != nil || snapActive != nil {
		for id, exists := range snapExisting {
			if exists {
				existing[id] = true
			}
		}
		for id, isActive := range snapActive {
			if isActive {
				active[id] = true
				existing[id] = true
			}
		}
		return existing, active, true
	}
	ok = p.readOnUI(ctx, func() {
		existing, active = p.snapshotSessionsOnUI()
	})
	return existing, active, ok
}

func (p *Plugin) runStartupMaintenance(existingSnap, activeSnap map[string]bool, currentID string) {
	if p.engine == nil || !p.enabled.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(p.lifeContext(), 20*time.Second)
	defer cancel()
	existing, active, ok := p.collectSessionIDs(ctx, existingSnap, activeSnap)
	pruned := 0
	cleaned := 0
	if ok {
		if len(existing) > 0 {
			pruned, _ = p.engine.PruneOrphans(ctx, existing)
		}
		cres, _ := p.engine.AutoClean(ctx, active, false)
		cleaned = len(cres.CleanedSessionIDs)
	}
	if pruned > 0 || cleaned > 0 {
		p.reloadConfigAndRecords()
	}
	if ok {
		p.refreshManagedListWithSnapshot(active)
	}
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
		_, active, ok := p.collectSessionIDs(ctx, nil, activeSnap)
		if !ok {
			p.uiMu.Lock()
			p.settings.loadingList = false
			p.uiMu.Unlock()
			p.requestRepaint()
			return
		}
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

// SyncProjectSnapshotsOnUI 在 UI 主线程将项目 Worktree 开关、项目根路径与初始化回调同步至受锁快照，
// 使后台首轮建树在主线程偶发卡顿超时时仍可可靠回落，杜绝静默跳过 Worktree 隔离。
func (p *Plugin) SyncProjectSnapshotsOnUI() {
	if p == nil || p.app == nil {
		return
	}
	enabled := make(map[string]bool, len(p.app.Projects)+len(p.app.Prefs.WorktreeByProject))
	roots := make(map[string]string, len(p.app.Projects))
	for _, pr := range p.app.Projects {
		if pid := strings.TrimSpace(pr.ID); pid != "" {
			enabled[pid] = p.app.Prefs.WorktreeEnabledForProject(pid)
			roots[pid] = pr.Path
		}
	}
	for pid, on := range p.app.Prefs.WorktreeByProject {
		if clean := strings.TrimSpace(pid); clean != "" {
			enabled[clean] = on
		}
	}
	runInit := p.app.Bus.RunWorktreeInit

	p.mu.Lock()
	p.projEnabledSnap = enabled
	p.projRootSnap = roots
	if runInit != nil {
		p.runInitSnap = runInit
	}
	p.mu.Unlock()
}

func (p *Plugin) recordProjectPrefSnapshot(pid string, wtEnabled bool, projRoot string, runInit func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)) {
	clean := strings.TrimSpace(pid)
	if clean == "" {
		return
	}
	p.mu.Lock()
	if p.projEnabledSnap == nil {
		p.projEnabledSnap = map[string]bool{}
	}
	if p.projRootSnap == nil {
		p.projRootSnap = map[string]string{}
	}
	p.projEnabledSnap[clean] = wtEnabled
	if projRoot != "" {
		p.projRootSnap[clean] = projRoot
	}
	if runInit != nil {
		p.runInitSnap = runInit
	}
	p.mu.Unlock()
}

func (p *Plugin) lookupProjectPrefSnapshot(pid string) (wtEnabled bool, hasSnap bool, projRoot string, runInit func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)) {
	clean := strings.TrimSpace(pid)
	p.mu.RLock()
	if clean != "" {
		wtEnabled, hasSnap = p.projEnabledSnap[clean]
		projRoot = p.projRootSnap[clean]
	}
	runInit = p.runInitSnap
	p.mu.RUnlock()
	return wtEnabled, hasSnap, projRoot, runInit
}
