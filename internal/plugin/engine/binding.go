// binding.go 实现外部 CLI 引擎的持久化 EngineBinding 连续性状态机与 PendingReset 跨重启恢复结算。
package engine

import (
	"context"
	"strconv"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/session"
)

func formatInstanceGen(gen uint64) string {
	if gen == 0 {
		return ""
	}
	return strconv.FormatUint(gen, 10)
}

type engineResetDecision struct {
	resetSession     bool
	memResetConsumed bool
}

// resolveEngineBindingReset 联合检查内存一次性 ResetTracker 与 SQLite 持久化 EngineBinding：
// 当会话已置 PendingReset、或因隐私撤销/策略收紧/截断/切换引擎/插件实例重启导致 ContextEpoch 或
// InstanceGeneration 变化且目标引擎不支持可验证增量撤销时，在远端发包前持久化 PendingReset=true，
// 确保即使中途崩溃或远端拒收，重启后下一轮仍会强制开干净新会话。
func resolveEngineBindingReset(
	ctx context.Context,
	store *session.Store,
	resets *ResetTracker,
	sessionID, engineID string,
	instGen uint64,
	state agent.ExecutionState,
) (engineResetDecision, error) {
	sid := strings.TrimSpace(sessionID)
	eid := strings.TrimSpace(engineID)
	instGenStr := formatInstanceGen(instGen)

	memConsumed := resets.Take(sid)
	if store == nil || sid == "" {
		return engineResetDecision{
			resetSession:     memConsumed,
			memResetConsumed: memConsumed,
		}, nil
	}

	ctxRec, err := store.Context(ctx, sid)
	if err != nil {
		resets.RestoreIfUnaccepted(sid, memConsumed, false)
		return engineResetDecision{}, err
	}
	binding := ctxRec.EngineBinding
	persistentReset := false
	alreadyPending := binding != nil && binding.PendingReset

	if alreadyPending {
		persistentReset = true
	} else if !binding.IsZero() && !state.Target.SupportsIncrementalRevocation {
		engineChanged := binding.EngineID != "" && eid != "" && binding.EngineID != eid
		instChanged := binding.InstanceGeneration != "" && instGenStr != "" && binding.InstanceGeneration != instGenStr
		epochAdvanced := state.Version.Epoch > binding.ContextEpoch
		if engineChanged || instChanged || epochAdvanced {
			persistentReset = true
		}
	}

	needReset := memConsumed || persistentReset
	// 因为远端受理前应用可能崩溃或传输中断，所以必须在发包前先把 PendingReset=true 落库。
	if needReset && !alreadyPending {
		if _, err := store.MarkEnginePendingReset(context.WithoutCancel(ctx), sid, eid, instGenStr); err != nil {
			resets.RestoreIfUnaccepted(sid, memConsumed, false)
			return engineResetDecision{}, err
		}
	}
	return engineResetDecision{
		resetSession:     needReset,
		memResetConsumed: memConsumed,
	}, nil
}

// settleEngineBindingAfterTurn 仅在外部引擎确认受理本轮请求后提交 EngineBinding 并尝试清除 PendingReset；
// 若远端未受理（传输失败、启动前错误），严禁清除 PendingReset，同时回补内存 ResetTracker。
func settleEngineBindingAfterTurn(
	ctx context.Context,
	store *session.Store,
	resets *ResetTracker,
	sessionID, engineID string,
	instGen uint64,
	compiledEpoch uint64,
	dec engineResetDecision,
	accepted bool,
) {
	sid := strings.TrimSpace(sessionID)
	resets.RestoreIfUnaccepted(sid, dec.memResetConsumed, accepted)
	if !accepted || store == nil || sid == "" {
		return
	}
	// ConfirmEngineBinding 内部仅在 compiledEpoch >= live.State.Epoch 时才清除 PendingReset；
	// 若回合执行期间发生并发撤销，PendingReset 会自动保持 true。
	_, _ = store.ConfirmEngineBinding(
		context.WithoutCancel(ctx),
		sid,
		strings.TrimSpace(engineID),
		formatInstanceGen(instGen),
		compiledEpoch,
	)
}
