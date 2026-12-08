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
	if b.deps.Runtime != nil {
		return b.deps.Runtime.Store
	}
	if b.deps.App != nil && b.deps.App.RT != nil {
		return b.deps.App.RT.Store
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

// OnSessionDeleted 在会话删除时清理全部插件 session_store（并推送 state.sync）、通知 TurnEngine.OnSessionDeleted 并销毁会话 MCP 桥。
func (b *SessionSyncBarrier) OnSessionDeleted(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if b == nil || sid == "" {
		return
	}
	ctx = cmp.Or(ctx, context.Background())
	b.deps.Resets.Clear(sid)
	runner := b.runner()
	if runner == nil {
		return
	}
	if resetter, ok := runner.(SessionResetter); ok && resetter != nil {
		if err := resetter.ClearPluginSessionStore(ctx, sid); err != nil {
			log.Printf("plume: clear plugin session store on delete %q failed: %v", sid, err)
		}
	}
	if regProv, ok := runner.(AgentRegistryProvider); ok && regProv != nil && regProv.AgentRegistry() != nil {
		for _, info := range regProv.AgentRegistry().ListAgents() {
			if info.Builtin {
				continue
			}
			eng := b.resolveEngine(info.ID, info.PluginID, info.EngineID, runner)
			if err := eng.OnSessionDeleted(ctx, sid); err != nil {
				log.Printf("plume: engine %q OnSessionDeleted(%q) failed: %v", info.ID, sid, err)
			}
		}
	}
	if bridge, ok := runner.(MCPBridge); ok && bridge != nil {
		bridge.DeleteSessionMCPBridge(sid)
	}
}

// OnWorkspaceMutated 在 UI 主线程无锁将规范化 CWD 的脏路径记入 state/workflow.WorkspaceDirtyTracker，
// 同时镜像至屏障内部快照以供后台引擎回合无阻塞读取并在回合受理成功后精准消标。
func (b *SessionSyncBarrier) OnWorkspaceMutated(cwd string, paths ...string) {
	if b == nil || strings.TrimSpace(cwd) == "" {
		return
	}
	if len(paths) == 0 {
		paths = []string{".workspace-mutated"}
	}
	if b.deps.App != nil {
		b.deps.App.AgentRuntime.Workflow.EnsureInit()
		b.deps.App.AgentRuntime.Workflow.WorkspaceDirty.MarkDirty(cwd, paths...)
	}
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) {
		m.MarkDirty(cwd, paths...)
	})
}

// PeekDirty 线程安全地返回目标规范化 CWD 当前待同步的脏路径副本（不消标）。
func (b *SessionSyncBarrier) PeekDirty(cwd string) []string {
	if b == nil || strings.TrimSpace(cwd) == "" {
		return nil
	}
	var snap []string
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) {
		snap = m.PeekDirty(cwd)
	})
	if len(snap) > 0 {
		return snap
	}
	if b.deps.App != nil && b.deps.App.AgentRuntime.Workflow.WorkspaceDirty != nil {
		rt := b.runtime()
		if rt == nil || !rt.HasDispatch() {
			return b.deps.App.AgentRuntime.Workflow.WorkspaceDirty.PeekDirty(cwd)
		}
	}
	return nil
}

// ConsumeDirtyIfAccepted 仅在外部引擎回合成功启动受理后按启动前快照精准消标，并同步回主线程 WorkspaceDirtyTracker。
func (b *SessionSyncBarrier) ConsumeDirtyIfAccepted(cwd string, snapshot []string) bool {
	if b == nil || strings.TrimSpace(cwd) == "" || len(snapshot) == 0 {
		return false
	}
	var consumed bool
	b.withDirtyMirror(func(m *statewf.WorkspaceDirtyTracker) {
		consumed = m.ConsumeIfAccepted(cwd, snapshot)
	})
	if b.deps.App != nil {
		app := b.deps.App
		rt := b.runtime()
		if rt != nil && rt.HasDispatch() {
			copied := append([]string(nil), snapshot...)
			rt.Dispatch(func() {
				if app.AgentRuntime.Workflow.WorkspaceDirty != nil {
					app.AgentRuntime.Workflow.WorkspaceDirty.ConsumeIfAccepted(cwd, copied)
				}
			})
		} else if app.AgentRuntime.Workflow.WorkspaceDirty != nil {
			if app.AgentRuntime.Workflow.WorkspaceDirty.ConsumeIfAccepted(cwd, snapshot) {
				consumed = true
			}
		}
	}
	return consumed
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
	var (
		records []session.Record
		sum     session.Summary
	)
	if store != nil {
		sum, _ = store.Get(ctx, sid)
		records, _ = store.Records(ctx, sid)
	}
	cont := InspectRetainedAgentContinuity(runner, records)
	if cont.SingleExternal && cont.KeepTurns > 0 {
		if caps, ok := b.lookupCapabilities(runner, cont.AgentID); ok && caps.Revert {
			eng := b.resolveEngine(cont.AgentID, cont.PluginID, cont.EngineID, runner)
			if err := eng.OnSessionTruncated(ctx, sid, cont.KeepTurns); err == nil {
				return
			} else {
				log.Printf("plume: engine revert for %q fell back to reset: %v", sid, err)
			}
		}
	}
	// 仅清目标引擎的 session_store 绑定（按保留历史最后外部引擎或会话当前 Harness/Model 定位）并置 ResetSession=true 走 Briefing 交接。
	b.deps.Resets.Mark(sid)
	targetPluginID := b.resolveResetTargetPluginID(runner, cont, sum)
	if targetPluginID != "" {
		if scoped, ok := runner.(PluginSessionResetter); ok && scoped != nil {
			if err := scoped.ClearPluginSessionStoreForPlugin(ctx, targetPluginID, sid); err != nil {
				log.Printf("plume: clear plugin %q session store for %q failed: %v", targetPluginID, sid, err)
			}
			return
		}
	}
	if resetter, ok := runner.(SessionResetter); ok && resetter != nil {
		if err := resetter.ClearPluginSessionStore(ctx, sid); err != nil {
			log.Printf("plume: clear plugin session store for %q failed: %v", sid, err)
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
	runner := b.runner()
	store := b.store()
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
	caps, ok := b.lookupCapabilities(runner, cont.AgentID)
	if !ok || !caps.Fork {
		return
	}
	eng := b.resolveEngine(cont.AgentID, cont.PluginID, cont.EngineID, runner)
	if err := eng.OnSessionForked(ctx, srcID, dstID, cont.KeepTurns); err != nil {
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
			if aid == "" || aid == extproviders.DefaultHarnessID {
				validSequence = false
			} else {
				mpid, meid, mok := runner.ResolveEngine(aid, "")
				if !mok {
					validSequence = false
				} else {
					out.LastExternalPlugin = mpid
					if out.PluginID == "" {
						out.AgentID, out.PluginID, out.EngineID = aid, mpid, meid
					} else if out.PluginID != mpid || out.EngineID != meid {
						validSequence = false
					}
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
		Runner:   runner,
		AgentID:  agentID,
		PluginID: pluginID,
		EngineID: engineID,
		Store:    b.store(),
		Runtime:  b.runtime(),
		Resets:   b.deps.Resets,
		Barrier:  b,
	})
}

func (b *SessionSyncBarrier) lookupCapabilities(runner Runner, agentID string) (pluginapi.EngineCapabilities, bool) {
	if b.deps.CapsLookupFn != nil {
		if caps, ok := b.deps.CapsLookupFn(agentID); ok {
			return caps, true
		}
	}
	if regProv, ok := runner.(AgentRegistryProvider); ok && regProv != nil && regProv.AgentRegistry() != nil {
		if info, found := regProv.AgentRegistry().FindAgent(agentID); found {
			return info.Capabilities, true
		}
	}
	if b.deps.App != nil {
		for _, m := range b.deps.App.Models {
			if m.AgentID == agentID || m.ProviderID == agentID {
				return m.EngineCaps, true
			}
		}
	}
	return pluginapi.EngineCapabilities{}, false
}

func (b *SessionSyncBarrier) resolveResetTargetPluginID(runner Runner, cont RetainedAgentContinuity, sum session.Summary) string {
	if cont.LastExternalPlugin != "" {
		return cont.LastExternalPlugin
	}
	if hid := strings.TrimSpace(sum.HarnessID); hid != "" && hid != extproviders.DefaultHarnessID {
		if pid, _, ok := runner.ResolveEngine(hid, ""); ok {
			return pid
		}
	}
	if sum.Model != "" {
		if prov, _, found := strings.Cut(sum.Model, "/"); found {
			if pid, _, ok := runner.ResolveEngine(prov, ""); ok {
				return pid
			}
		}
	}
	return ""
}
