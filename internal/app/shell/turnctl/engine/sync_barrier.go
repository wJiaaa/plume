// sync_barrier.go 实现 4 动作 SessionSyncBarrier：会话删除同步、主线程工作区脏路径标记、截断连续性核验与分叉交接。
package engine

import (
	"cmp"
	"context"
	"log"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/extproviders"
)

// SyncBarrierDeps 汇集 SessionSyncBarrier 所需的只读依赖与回调。
type SyncBarrierDeps struct {
	App          *state.App
	Runtime      *state.Runtime
	Store        *session.Store
	RunnerFn     func() Runner
	Resets       *ResetTracker
	EngineFor    func(agentID, pluginID, engineID string) TurnEngine
	CapsLookupFn func(agentID string) (pluginapi.EngineCapabilities, bool)
}

// SessionSyncBarrier 统一协调会话删除、工作区变更、截断与分叉四类外部引擎同步屏障。
type SessionSyncBarrier struct {
	deps        SyncBarrierDeps
	dirtyGate   chan struct{}
	dirtyMirror *statewf.WorkspaceDirtyTracker
}

// NewSessionSyncBarrier 构造 4 动作会话同步屏障。
func NewSessionSyncBarrier(deps SyncBarrierDeps) *SessionSyncBarrier {
	return &SessionSyncBarrier{
		deps:        deps,
		dirtyGate:   make(chan struct{}, 1),
		dirtyMirror: statewf.NewWorkspaceDirtyTracker(),
	}
}

func (b *SessionSyncBarrier) withDirtyMirror(fn func(*statewf.WorkspaceDirtyTracker)) {
	if b == nil || b.dirtyGate == nil || b.dirtyMirror == nil {
		return
	}
	b.dirtyGate <- struct{}{}
	defer func() { <-b.dirtyGate }()
	fn(b.dirtyMirror)
}

func (b *SessionSyncBarrier) runner() Runner {
	if b == nil || b.deps.RunnerFn == nil {
		return nil
	}
	return b.deps.RunnerFn()
}

func (b *SessionSyncBarrier) store() *session.Store {
	if b == nil {
		return nil
	}
	if b.deps.Store != nil {
		return b.deps.Store
	}
	if rt := b.runtime(); rt != nil {
		return rt.Store
	}
	return nil
}

func (b *SessionSyncBarrier) runtime() *state.Runtime {
	if b == nil {
		return nil
	}
	if b.deps.Runtime != nil {
		return b.deps.Runtime
	}
	if b.deps.App != nil {
		return b.deps.App.RT
	}
	return nil
}

func (b *SessionSyncBarrier) syncAppDirty(fn func(*statewf.WorkspaceDirtyTracker) bool) bool {
	if b == nil || b.deps.App == nil {
		return false
	}
	app := b.deps.App
	if rt := b.runtime(); rt != nil && rt.HasDispatch() {
		rt.Dispatch(func() {
			if app.AgentRuntime.Workflow.WorkspaceDirty != nil {
				fn(app.AgentRuntime.Workflow.WorkspaceDirty)
			}
		})
		return false
	}
	return app.AgentRuntime.Workflow.WorkspaceDirty != nil && fn(app.AgentRuntime.Workflow.WorkspaceDirty)
}

// OnSessionDeleted 在会话删除时清理全部插件 session_store（并推送 state.sync）、清除消费水位并销毁会话 MCP 桥。
func (b *SessionSyncBarrier) OnSessionDeleted(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if b == nil || sid == "" {
		return
	}
	ctx = cmp.Or(ctx, context.Background())
	b.deps.Resets.Clear(sid)
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) { m.ForgetSession(sid) })
	b.syncAppDirty(func(t *statewf.WorkspaceDirtyTracker) bool { t.ForgetSession(sid); return false })
	runner := b.runner()
	if runner == nil {
		return
	}
	if resetter, ok := runner.(SessionResetter); ok && resetter != nil {
		if err := resetter.ClearPluginSessionStore(ctx, sid); err != nil {
			log.Printf("plume: clear plugin session store on delete %q failed: %v", sid, err)
		}
	} else if regProv, ok := runner.(AgentRegistryProvider); ok && regProv != nil && regProv.AgentRegistry() != nil {
		for _, info := range regProv.AgentRegistry().ListAgents() {
			if info.Builtin {
				continue
			}
			if err := b.resolveEngine(info.ID, info.PluginID, info.EngineID, runner).OnSessionDeleted(ctx, sid); err != nil {
				log.Printf("plume: engine %q OnSessionDeleted(%q) failed: %v", info.ID, sid, err)
			}
		}
	}
	if bridge, ok := runner.(MCPBridge); ok && bridge != nil {
		bridge.DeleteSessionMCPBridge(sid)
	}
}

// OnWorkspaceMutated 在 UI 主线程无锁将规范化 CWD 的脏路径记入 state/workflow.WorkspaceDirtyTracker，
// 同时镜像至屏障内部快照以供后台引擎回合无阻塞读取并在回合受理成功后按会话版本确认。
func (b *SessionSyncBarrier) OnWorkspaceMutated(cwd string, paths ...string) {
	key := statewf.CanonicalDirtyCWD(cwd)
	if b == nil || key == "" {
		return
	}
	if len(paths) == 0 {
		paths = []string{".workspace-mutated"}
	}
	if b.deps.App != nil {
		b.deps.App.AgentRuntime.Workflow.EnsureInit()
		b.deps.App.AgentRuntime.Workflow.WorkspaceDirty.MarkDirtyKey(key, paths...)
	}
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) { m.MarkDirtyKey(key, paths...) })
}

// PeekDirty 线程安全地返回目标规范化 CWD 当前待同步的脏路径副本（不消标）。
func (b *SessionSyncBarrier) PeekDirty(cwd string) []string {
	return b.PeekDirtyForSession(cwd, "").Paths
}

// PeekDirtyForSession 线程安全地返回目标会话在指定 CWD 中尚未确认的带版本脏路径快照（不消标）。
func (b *SessionSyncBarrier) PeekDirtyForSession(cwd, sessionID string) statewf.DirtySnapshot {
	key := statewf.CanonicalDirtyCWD(cwd)
	if b == nil || key == "" {
		return statewf.DirtySnapshot{}
	}
	var snap statewf.DirtySnapshot
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) { snap = m.PeekDirtyForSessionKey(key, sessionID) })
	if len(snap.Paths) > 0 {
		return snap
	}
	if b.deps.App != nil && b.deps.App.AgentRuntime.Workflow.WorkspaceDirty != nil {
		if rt := b.runtime(); rt == nil || !rt.HasDispatch() {
			return b.deps.App.AgentRuntime.Workflow.WorkspaceDirty.PeekDirtyForSessionKey(key, sessionID)
		}
	}
	return statewf.DirtySnapshot{}
}

// ConsumeDirtyIfAccepted 仅在外部引擎回合成功启动受理后按启动前快照精准消标，并同步回主线程 WorkspaceDirtyTracker。
func (b *SessionSyncBarrier) ConsumeDirtyIfAccepted(cwd string, snapshot []string) bool {
	if b == nil || len(snapshot) == 0 {
		return false
	}
	return b.ConsumeDirtyIfAcceptedForSession(cwd, "", statewf.DirtySnapshot{Version: 1, Paths: snapshot})
}

// ConsumeDirtyIfAcceptedForSession 仅在外部引擎回合成功启动受理后推进目标会话消费水位，并同步回主线程 WorkspaceDirtyTracker。
func (b *SessionSyncBarrier) ConsumeDirtyIfAcceptedForSession(cwd, sessionID string, snap statewf.DirtySnapshot) bool {
	key := statewf.CanonicalDirtyCWD(cwd)
	if b == nil || key == "" || snap.Version == 0 {
		return false
	}
	var consumed bool
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) {
		consumed = m.ConsumeIfAcceptedForSessionKey(key, sessionID, snap)
	})
	copied := statewf.DirtySnapshot{Version: snap.Version, Paths: append([]string(nil), snap.Paths...)}
	return b.syncAppDirty(func(t *statewf.WorkspaceDirtyTracker) bool {
		return t.ConsumeIfAcceptedForSessionKey(key, sessionID, copied)
	}) || consumed
}

// OnSessionTruncated 核验截断后保留回合的 AgentID 单一连续性：
// 若全为同一外部 AgentID 且引擎声明 Capabilities.Revert 则发原生 action="revert"；
// 若存在混合 A->B->A 历史、不支持 Revert、无保留回合或 revert 失败，则仅清目标引擎的 session_store 绑定并置 ResetSession=true。
func (b *SessionSyncBarrier) OnSessionTruncated(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if b == nil || sid == "" {
		return
	}
	ctx = cmp.Or(ctx, context.Background())
	runner := b.runner()
	if runner == nil {
		b.deps.Resets.Mark(sid)
		return
	}
	store := b.store()
	var records []session.Record
	var sum session.Summary
	if store != nil {
		sum, _ = store.Get(ctx, sid)
		records, _ = store.Records(ctx, sid)
	}
	cont := InspectRetainedAgentContinuity(runner, records)
	if cont.SingleExternal && cont.KeepTurns > 0 {
		if caps, ok := b.lookupCapabilities(runner, cont.AgentID, cont.PluginID, cont.EngineID); ok && caps.Revert {
			if err := b.resolveEngine(cont.AgentID, cont.PluginID, cont.EngineID, runner).OnSessionTruncated(ctx, sid, cont.KeepTurns); err == nil {
				return
			} else {
				log.Printf("plume: engine revert for %q fell back to reset: %v", sid, err)
			}
		}
	}
	// 仅清该会话涉及/注册的外部引擎插件 session_store（严禁退回无差别全局清库误伤非引擎插件），并置 ResetSession=true 走 Briefing 交接。
	b.deps.Resets.Mark(sid)
	if scoped, ok := runner.(PluginSessionResetter); ok && scoped != nil {
		for _, pid := range b.collectResetTargetPluginIDs(runner, cont, sum) {
			if err := scoped.ClearPluginSessionStoreForPlugin(ctx, pid, sid); err != nil {
				log.Printf("plume: clear plugin %q session store for %q failed: %v", pid, sid, err)
			}
		}
	}
}

// OnSessionForked 在分叉会话具有单一连续外部 AgentID 且引擎声明 Capabilities.Fork 时发原生 action="fork"，否则静默留待首轮 Briefing 交接。
func (b *SessionSyncBarrier) OnSessionForked(ctx context.Context, srcSessionID, dstSessionID string) {
	srcID, dstID := strings.TrimSpace(srcSessionID), strings.TrimSpace(dstSessionID)
	if b == nil || srcID == "" || dstID == "" {
		return
	}
	ctx = cmp.Or(ctx, context.Background())
	runner, store := b.runner(), b.store()
	if runner == nil || store == nil {
		return
	}
	records, err := store.Records(ctx, dstID)
	if err != nil {
		return
	}
	cont := InspectRetainedAgentContinuity(runner, records)
	if !cont.SingleExternal || cont.KeepTurns <= 0 {
		return
	}
	if caps, ok := b.lookupCapabilities(runner, cont.AgentID, cont.PluginID, cont.EngineID); !ok || !caps.Fork {
		return
	}
	if err := b.resolveEngine(cont.AgentID, cont.PluginID, cont.EngineID, runner).OnSessionForked(ctx, srcID, dstID, cont.KeepTurns); err != nil {
		log.Printf("plume: engine fork for %q fell back to briefing: %v", dstID, err)
	}
}

// RetainedAgentContinuity 描述保留历史消息中执行 AgentID 的连续性核验结果。
type RetainedAgentContinuity struct {
	SingleExternal     bool
	AgentID            string
	PluginID           string
	EngineID           string
	KeepTurns          int
	LastExternalPlugin string
	ExternalPlugins    []string
}

// InspectRetainedAgentContinuity 核验保留历史是否由单一连续外部 AgentID 按 1:1 完成回合构成；
// 遇混合引擎（如 A -> B -> A 或内置默认代理与外部引擎混用）时将 SingleExternal 置为 false，但仍记录最近一次外部插件 ID 供定向清库。
func InspectRetainedAgentContinuity(runner Runner, records []session.Record) RetainedAgentContinuity {
	var out RetainedAgentContinuity
	if runner == nil || len(records) == 0 {
		return out
	}
	var inTurn, turnHasAssistant, prevWasAssistant bool
	validSequence := true
	seenPlugins := map[string]struct{}{}
	for _, rec := range records {
		m := rec.Message
		switch m.Role {
		case llm.RoleUser:
			prevWasAssistant = false
			if m.Steered || m.MidTurn || IsToolResultOnlyMessage(m) {
				continue
			}
			if m.Synthetic || (inTurn && !turnHasAssistant) {
				validSequence = false
			}
			inTurn, turnHasAssistant, out.KeepTurns = true, false, out.KeepTurns+1
		case llm.RoleAssistant:
			if !inTurn || prevWasAssistant {
				validSequence = false
			}
			aid := cmp.Or(strings.TrimSpace(rec.FromPlugin), strings.TrimSpace(m.Provider))
			mpid, meid, mok := "", "", false
			if aid != "" && aid != extproviders.DefaultHarnessID {
				mpid, meid, mok = runner.ResolveEngine(aid, "")
			}
			if !mok {
				validSequence = false
			} else {
				out.LastExternalPlugin = mpid
				if _, dup := seenPlugins[mpid]; !dup {
					seenPlugins[mpid] = struct{}{}
					out.ExternalPlugins = append(out.ExternalPlugins, mpid)
				}
				if out.PluginID == "" {
					out.AgentID, out.PluginID, out.EngineID = aid, mpid, meid
				} else if out.PluginID != mpid || out.EngineID != meid {
					validSequence = false
				}
			}
			turnHasAssistant, prevWasAssistant = true, true
		}
	}
	if validSequence && inTurn && turnHasAssistant && out.PluginID != "" && out.KeepTurns > 0 {
		out.SingleExternal = true
	}
	return out
}

func (b *SessionSyncBarrier) resolveEngine(agentID, pluginID, engineID string, runner Runner) TurnEngine {
	if b.deps.EngineFor != nil {
		if eng := b.deps.EngineFor(agentID, pluginID, engineID); eng != nil {
			return eng
		}
	}
	return NewPluginTurnEngine(PluginEngineConfig{
		Runner: runner, AgentID: agentID, PluginID: pluginID, EngineID: engineID,
		Store: b.store(), Runtime: b.runtime(), Resets: b.deps.Resets, Barrier: b,
	})
}

func (b *SessionSyncBarrier) lookupCapabilities(runner Runner, agentID, pluginID, engineID string) (pluginapi.EngineCapabilities, bool) {
	if b.deps.CapsLookupFn != nil {
		if caps, ok := b.deps.CapsLookupFn(agentID); ok {
			return caps, true
		}
	}
	regProv, ok := runner.(AgentRegistryProvider)
	if !ok || regProv == nil || regProv.AgentRegistry() == nil {
		return pluginapi.EngineCapabilities{}, false
	}
	reg := regProv.AgentRegistry()
	if info, found := reg.FindAgent(agentID); found {
		return info.Capabilities, true
	}
	if pluginID != "" && engineID != "" {
		if info, found := reg.FindAgent(extproviders.AgentID(pluginID, engineID)); found {
			return info.Capabilities, true
		}
	}
	return pluginapi.EngineCapabilities{}, false
}

func (b *SessionSyncBarrier) collectResetTargetPluginIDs(runner Runner, cont RetainedAgentContinuity, sum session.Summary) []string {
	var out []string
	seen := map[string]struct{}{}
	add := func(pid string) {
		if pid = strings.TrimSpace(pid); pid != "" {
			if _, dup := seen[pid]; !dup {
				seen[pid], out = struct{}{}, append(out, pid)
			}
		}
	}
	for _, pid := range cont.ExternalPlugins {
		add(pid)
	}
	for _, candidate := range []string{strings.TrimSpace(sum.HarnessID), func() string { p, _, _ := strings.Cut(sum.Model, "/"); return p }()} {
		if candidate != "" && candidate != extproviders.DefaultHarnessID {
			if pid, _, ok := runner.ResolveEngine(candidate, ""); ok {
				add(pid)
			}
		}
	}
	if regProv, ok := runner.(AgentRegistryProvider); ok && regProv != nil && regProv.AgentRegistry() != nil {
		for _, info := range regProv.AgentRegistry().ListAgents() {
			if !info.Builtin {
				add(info.PluginID)
			}
		}
	}
	return out
}
