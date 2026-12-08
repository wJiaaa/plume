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

func (p *Plugin) updateSnaps(fn func(next map[string]sessionSnapshot)) {
	for {
		cur := p.snaps.Load()
		size := 0
		if cur != nil {
			size = len(*cur)
		}
		next := make(map[string]sessionSnapshot, size+1)
		if cur != nil {
			for k, v := range *cur {
				next[k] = v
			}
		}
		fn(next)
		if p.snaps.CompareAndSwap(cur, &next) {
			return
		}
	}
}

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
	cfgCopy := cfg
	p.cfg.Store(&cfgCopy)
	for {
		cur := p.snaps.Load()
		next := make(map[string]sessionSnapshot, len(all))
		for sid, rec := range all {
			var prev sessionSnapshot
			if cur != nil {
				prev = (*cur)[sid]
			}
			prev.Record = rec
			next[sid] = prev
		}
		if p.snaps.CompareAndSwap(cur, &next) {
			return
		}
	}
}

func (p *Plugin) currentConfig() wt.Config {
	if cfg := p.cfg.Load(); cfg != nil {
		return cfg.Normalize()
	}
	return wt.DefaultConfig()
}

func (p *Plugin) snapshotOf(sessionID string) (sessionSnapshot, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return sessionSnapshot{}, false
	}
	if cur := p.snaps.Load(); cur != nil {
		snap, ok := (*cur)[sid]
		return snap, ok
	}
	return sessionSnapshot{}, false
}

func (p *Plugin) setRecordSnapshot(sessionID string, rec wt.SessionRecord, probe *wt.ProbeStatus) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	now := time.Now()
	p.updateSnaps(func(next map[string]sessionSnapshot) {
		snap := next[sid]
		snap.Record = rec
		if probe != nil {
			snap.Probe = *probe
			snap.ProbedAt = now
		}
		next[sid] = snap
	})
	p.requestRepaint()
}

func (p *Plugin) removeSnapshot(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	p.updateSnaps(func(next map[string]sessionSnapshot) {
		delete(next, sid)
	})
	p.probing.Delete(sid)
	p.runUI(func() {
		for k := range p.composer.menuAnchors {
			if k == sid || strings.HasSuffix(k, ":"+sid) {
				delete(p.composer.menuAnchors, k)
			}
		}
		for k := range p.composer.failAnchors {
			if k == sid || strings.HasSuffix(k, ":"+sid) {
				delete(p.composer.failAnchors, k)
			}
		}
		if p.composer.menuSessionID == sid {
			p.composer.menuOpen = false
			p.composer.menuSessionID = ""
			p.composer.menuSlotKey = ""
		}
		if p.composer.menuNote != nil && p.composer.menuNote.sessionID == sid {
			p.composer.menuNote = nil
		}
		if p.composer.failSessionID == sid {
			p.composer.failOpen = false
			p.composer.failSessionID = ""
			p.composer.failSlotKey = ""
		}
		p.notifyAllUI()
	})
}

func (p *Plugin) refreshProbeAsync(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || p.engine == nil || !p.enabled.Load() {
		return
	}
	snap, ok := p.snapshotOf(sid)
	if !ok || !snap.Record.HasActiveWorktree() {
		return
	}
	if _, already := p.probing.LoadOrStore(sid, struct{}{}); already {
		return
	}
	rec := snap.Record

	go func() {
		defer p.probing.Delete(sid)
		ctx, cancel := context.WithTimeout(p.lifeContext(), 5*time.Second)
		defer cancel()
		st := wt.ProbeSession(ctx, rec)
		now := time.Now()
		p.updateSnaps(func(next map[string]sessionSnapshot) {
			if cur, exists := next[sid]; exists {
				cur.Probe = st
				cur.ProbedAt = now
				next[sid] = cur
			}
		})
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
	if p.app.RT != nil && p.app.RT.Store != nil {
		if list, err := p.app.RT.Store.List(ctx); err == nil {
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
	if !p.loadingList.CompareAndSwap(false, true) {
		return
	}

	go func() {
		defer p.loadingList.Store(false)
		ctx, cancel := context.WithTimeout(p.lifeContext(), 10*time.Second)
		defer cancel()
		_, active, ok := p.collectSessionIDs(ctx, nil, activeSnap)
		if !ok {
			p.requestRepaint()
			return
		}
		list, err := p.engine.ListManaged(ctx, active)
		if err == nil {
			cp := append([]wt.ManagedWorktree(nil), list...)
			p.managed.Store(&cp)
			now := time.Now()
			p.updateSnaps(func(next map[string]sessionSnapshot) {
				for _, item := range list {
					next[item.SessionID] = sessionSnapshot{
						Record:   item.Record,
						Probe:    item.Probe,
						ProbedAt: now,
					}
				}
			})
		}
		p.requestRepaint()
	}()
}

// SyncProjectSnapshotsOnUI 在 UI 主线程将项目 Worktree 内存开关、项目根路径与初始化回调同步至受锁快照，
// 使后台首轮建树在主线程偶发卡顿超时时仍可可靠回落，杜绝静默跳过 Worktree 隔离。
func (p *Plugin) SyncProjectSnapshotsOnUI() {
	if p == nil || p.app == nil {
		return
	}
	curPicks := p.picks.Load()
	enabled := make(map[string]bool, len(p.app.Projects)+lenMapBool(curPicks))
	roots := make(map[string]string, len(p.app.Projects))
	for _, pr := range p.app.Projects {
		if pid := strings.TrimSpace(pr.ID); pid != "" {
			enabled[pid] = p.WorktreePickForProject(pid)
			roots[pid] = pr.Path
		}
	}
	if curPicks != nil {
		for pid, on := range *curPicks {
			if clean := strings.TrimSpace(pid); clean != "" {
				enabled[clean] = on
			}
		}
	}
	runInit := p.shellHost.RunWorktreeInit
	for {
		cur := p.projSnap.Load()
		mergedInit := runInit
		if mergedInit == nil && cur != nil {
			mergedInit = cur.runInit
		}
		next := &wtProjectSnapshots{
			enabled: enabled,
			roots:   roots,
			runInit: mergedInit,
		}
		if p.projSnap.CompareAndSwap(cur, next) {
			return
		}
	}
}

func (p *Plugin) recordProjectPrefSnapshot(pid string, wtEnabled bool, projRoot string, runInit func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)) {
	clean := strings.TrimSpace(pid)
	if clean == "" {
		return
	}
	for {
		cur := p.projSnap.Load()
		enabled := map[string]bool{}
		roots := map[string]string{}
		var nextInit func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
		if cur != nil {
			for k, v := range cur.enabled {
				enabled[k] = v
			}
			for k, v := range cur.roots {
				roots[k] = v
			}
			nextInit = cur.runInit
		}
		enabled[clean] = wtEnabled
		if projRoot != "" {
			roots[clean] = projRoot
		}
		if runInit != nil {
			nextInit = runInit
		}
		if p.projSnap.CompareAndSwap(cur, &wtProjectSnapshots{
			enabled: enabled,
			roots:   roots,
			runInit: nextInit,
		}) {
			return
		}
	}
}

func (p *Plugin) lookupProjectPrefSnapshot(pid string) (wtEnabled bool, hasSnap bool, projRoot string, runInit func(context.Context, corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)) {
	clean := strings.TrimSpace(pid)
	cur := p.projSnap.Load()
	if cur == nil {
		return false, false, "", nil
	}
	if clean != "" {
		wtEnabled, hasSnap = cur.enabled[clean]
		projRoot = cur.roots[clean]
	}
	return wtEnabled, hasSnap, projRoot, cur.runInit
}
