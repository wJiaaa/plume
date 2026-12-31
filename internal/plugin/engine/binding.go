// binding.go 实现外部 CLI 引擎的持久化 EngineBinding 连续性状态机、回合结算辅助以及运行期热切档（OpEngineTurnPermission）双向与 Fail-Closed 同步。
package engine

import (
	"cmp"
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
)

// DefaultLivePermissionTimeout 是向运行中外部引擎推送热切档控制指令（OpEngineTurnPermission）的默认等待 ACK 上限。
const DefaultLivePermissionTimeout = 5 * time.Second

const planApprovedContinuationPrompt = "The plan has been approved for this session. Proceed to implement the approved plan now."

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

// ActiveRunPermissionState 保存运行中外部引擎回合的并发安全当前权限快照、单调代际与 Fail-Closed 取消句柄。
type ActiveRunPermissionState struct {
	mu         sync.Mutex
	mode       agent.PermissionMode
	readOnly   bool
	gen        uint64
	cancelTurn context.CancelFunc
}

// NewActiveRunPermissionState 构造绑定外部引擎回合的运行期热切档状态（代际至少从 1 起步）。
func NewActiveRunPermissionState(
	mode agent.PermissionMode,
	readOnly bool,
	initGen uint64,
	cancel context.CancelFunc,
) *ActiveRunPermissionState {
	if initGen == 0 {
		initGen = 1
	}
	return &ActiveRunPermissionState{
		mode:       approval.NormalizeMode(mode),
		readOnly:   readOnly,
		gen:        initGen,
		cancelTurn: cancel,
	}
}

// Snapshot 返回当前回合已生效的权限档位、只读态与权限代际快照。
func (s *ActiveRunPermissionState) Snapshot() (agent.PermissionMode, bool, uint64) {
	if s == nil {
		return agent.PermissionAuto, false, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode, s.readOnly, s.gen
}

func (s *ActiveRunPermissionState) allocateGen(externalGen uint64) uint64 {
	if s == nil {
		return max(uint64(1), externalGen)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if externalGen > s.gen {
		s.gen = externalGen
	} else {
		s.gen++
	}
	return s.gen
}

func (s *ActiveRunPermissionState) commit(mode agent.PermissionMode, readOnly bool, gen uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.mode = approval.NormalizeMode(mode)
	s.readOnly = readOnly
	if gen > s.gen {
		s.gen = gen
	}
	s.mu.Unlock()
}

// Cancel 主动触发该外部引擎回合的 Fail-Closed 上下文取消。
func (s *ActiveRunPermissionState) Cancel() {
	if s == nil {
		return
	}
	s.mu.Lock()
	fn := s.cancelTurn
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// LivePermissionSyncResult 描述对运行中外部引擎回合推送热切档控制指令（OpEngineTurnPermission）的同步结果。
type LivePermissionSyncResult struct {
	Applied        bool   // 远端引擎已 ACK 新档位并在本轮生效
	DeferredNotice bool   // 放宽档位但引擎不支持 LivePermissionSwitch 或暂未受理，提示新档位将在下一轮生效
	TurnCancelled  bool   // 收紧档位时引擎不支持、超时或拒收，宿主已主动取消该外部引擎在途轮次（Fail-Closed）
	Generation     uint64 // 本次分配或远端确认的单调权限代际
	Message        string
}

// SyncExternalTurnPermission 对运行中的外部引擎回合执行双向热切档与收紧 Fail-Closed 护栏：
//   - 放宽（Rank(after) > Rank(before) 或只读转可写）：若引擎不支持 LivePermissionSwitch 或调用未受理，不中断回合，返回 DeferredNotice=true；
//   - 收紧（Rank(after) < Rank(before) 或可写转只读）：立即锁定本地状态，若引擎不支持 LivePermissionSwitch、超时、出错或返回 !Accepted，
//     立即取消在途外部引擎回合（Cancel + CancelEngineTurn），严防界面与后台权限脱节。
func SyncExternalTurnPermission(
	ctx context.Context,
	runner Runner,
	run ActiveRun,
	nextRes approval.PermissionResolution,
	nextGen uint64,
) LivePermissionSyncResult {
	prevMode := approval.NormalizeMode(agent.PermissionMode(run.PermissionMode))
	prevRO := run.ReadOnly
	if run.LiveState != nil {
		prevMode, prevRO, _ = run.LiveState.Snapshot()
	}
	nextMode := approval.NormalizeMode(nextRes.Mode)
	nextRO := nextRes.ReadOnly
	tightened := approval.Rank(nextMode) < approval.Rank(prevMode) || (!prevRO && nextRO)
	relaxed := !tightened && (approval.Rank(nextMode) > approval.Rank(prevMode) || (prevRO && !nextRO))
	gen := run.LiveState.allocateGen(nextGen)

	failClosedCancel := func(reason string) LivePermissionSyncResult {
		run.LiveState.commit(nextMode, nextRO, gen)
		run.LiveState.Cancel()
		if runner != nil && strings.TrimSpace(run.PluginID) != "" && strings.TrimSpace(run.TurnID) != "" {
			// 尽力通知远端取消；核心 Fail-Closed 取消已由 ctx cancel 同步触发。
			_ = runner.CancelEngineTurn(run.PluginID, run.TurnID, run.SessionID, reason)
		}
		return LivePermissionSyncResult{
			TurnCancelled: true,
			Generation:    gen,
			Message:       reason,
		}
	}

	if !run.Capabilities.LivePermissionSwitch {
		if tightened {
			return failClosedCancel("engine does not support live permission tightening")
		}
		return LivePermissionSyncResult{
			DeferredNotice: relaxed,
			Generation:     gen,
			Message:        "新权限档位将在下一轮生效",
		}
	}

	updater, hasUpdater := runner.(PermissionUpdater)
	if !hasUpdater || updater == nil {
		if tightened {
			return failClosedCancel("engine permission updater unavailable")
		}
		return LivePermissionSyncResult{
			DeferredNotice: relaxed,
			Generation:     gen,
			Message:        "新权限档位将在下一轮生效",
		}
	}

	callCtx, cancel := ensureDefaultDeadline(ctx, DefaultLivePermissionTimeout)
	defer cancel()
	resp, err := updater.UpdateEnginePermission(callCtx, run.PluginID, pluginapi.EngineTurnPermissionRequest{
		TurnID:         strings.TrimSpace(run.TurnID),
		SessionID:      strings.TrimSpace(run.SessionID),
		EngineID:       strings.TrimSpace(run.EngineID),
		PermissionMode: string(nextMode),
		ReadOnly:       nextRO,
		Generation:     gen,
	})
	if err != nil || !resp.Accepted {
		reason := strings.TrimSpace(resp.Message)
		if err != nil {
			reason = err.Error()
		}
		if reason == "" {
			reason = "engine rejected live permission update"
		}
		if tightened {
			return failClosedCancel(reason)
		}
		return LivePermissionSyncResult{
			DeferredNotice: true,
			Generation:     gen,
			Message:        reason,
		}
	}

	ackGen := cmp.Or(resp.Generation, gen)
	run.LiveState.commit(nextMode, nextRO, ackGen)
	return LivePermissionSyncResult{
		Applied:    true,
		Generation: ackGen,
		Message:    strings.TrimSpace(resp.Message),
	}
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

type turnRoundSettlement struct {
	ctx                  context.Context
	k                    *agent.Kernel
	store                *session.Store
	resets               *ResetTracker
	barrier              *SessionSyncBarrier
	sessionID            string
	engineID             string
	finalCWD             string
	instGen              uint64
	compiled             ExternalCompiledContext
	resetDec             engineResetDecision
	pendingCollab        *pendingTurnCollab
	dirtySnap            workspace.DirtySnapshot
	dirtyNoticeDelivered bool
	acc                  *TurnAcc
	result               agent.TurnResult
	engRes               pluginapi.EngineTurnResult
	runErr               error
}

// settleTurnRoundAfterRun 统一完成外部引擎单轮结束后的受理判定、协作批次结算、EngineBinding 提交、记忆与脏区消费及终态落库。
func settleTurnRoundAfterRun(s turnRoundSettlement) (agent.TurnResult, error) {
	hasProgress := s.acc.SawAnyEvent() || s.engRes.Text != "" || s.engRes.Thinking != ""
	preStartErr := (s.runErr != nil || s.engRes.StopReason == "error") && !hasProgress && s.ctx.Err() == nil
	accepted := (s.runErr == nil && !preStartErr) || hasProgress
	s.pendingCollab.settle(s.ctx, accepted, hasProgress, preStartErr, s.engRes.StopReason, &s.result)
	settleEngineBindingAfterTurn(s.ctx, s.store, s.resets, s.sessionID, s.engineID, s.instGen, s.compiled.Plan.Version.Epoch, s.resetDec, accepted)
	if accepted && s.k != nil {
		if lc := s.k.TurnLifecycle(); lc.OnStepAccepted != nil {
			lc.OnStepAccepted(s.sessionID, s.finalCWD, s.compiled.State.Identity.StepID, s.compiled.PromptedMemoryIDs)
		}
	}
	if accepted && s.dirtyNoticeDelivered && s.dirtySnap.Version > 0 && s.barrier != nil {
		s.barrier.ConsumeDirtyIfAcceptedForSession(s.finalCWD, s.sessionID, s.dirtySnap)
	}
	finalRes, finalErr := s.acc.Finalize(s.ctx, s.result, s.engRes, s.runErr)
	if finalRes.Stop.Reason == session.StopReasonError && preStartErr {
		finalRes.Stop.PreStart = true
		finalRes.Stop = PersistTurnStopRecord(s.ctx, s.store, s.sessionID, finalRes.Stop)
	}
	return finalRes, finalErr
}

func recomputeExternalTurnPermission(
	req *agent.TurnRequest,
	caps pluginapi.EngineCapabilities,
	origCWD string,
	initPerm agent.PermissionMode,
) (string, uint64) {
	finalCWD := strings.TrimSpace(req.Scope.CWD)
	effPerm := initPerm
	var initialPermGen uint64
	if req.LivePermission != nil && finalCWD != "" && finalCWD != origCWD {
		res, rev := req.LivePermission(finalCWD)
		if rev > 0 {
			initialPermGen = rev
		}
		if res.Mode != "" {
			effPerm = approval.NormalizeMode(res.Mode)
			req.Attendance = res.Attendance
			if res.Tightened || approval.Rank(effPerm) < approval.Rank(initPerm) {
				req.PermissionTightened = true
			}
			if res.MaxGrant == approval.GrantOnce {
				req.DisableStandingGrants = true
			}
		}
	}
	effPerm = EnforceTurnOnlyPermission(caps, effPerm, req.PermissionTightened)
	req.Permission = effPerm
	req.DisableStandingGrants = req.DisableStandingGrants || ShouldDisableStandingGrants(caps)
	return finalCWD, initialPermGen
}

// buildContinuationRequest 构造同一回合内的续跑请求：text 只发给引擎，不落成用户消息，权限与只读状态沿用 orig。
func buildContinuationRequest(orig agent.TurnRequest, text string) agent.TurnRequest {
	cont := orig
	cont.TurnID = NextTurnID("eng", orig.SessionID)
	cont.Continue = true
	cont.Text = text
	cont.DisplayText = ""
	cont.Attachments = nil
	cont.FileRefs = nil
	cont.InterruptedPrev = false
	return cont
}

// roundContinuation 记录一个外部引擎回合里已经用掉的续跑次数。
type roundContinuation struct {
	planDone bool // 计划获批后的可写续跑只衔接一次
	stepEnds int
}

// next 在一轮自然写完后决定要不要接着跑：计划获批先衔接可写续跑，否则看收尾钩子是否要求更正。
func (c *roundContinuation) next(
	ctx context.Context, k *agent.Kernel, caps pluginapi.EngineCapabilities,
	orig, cur agent.TurnRequest, res agent.TurnResult, planApproved, enableAuto bool,
) (agent.TurnRequest, bool) {
	if planApproved && !c.planDone {
		c.planDone = true
		return buildPlanContinuationRequest(orig, caps, enableAuto), true
	}
	guidance := externalStepEndGuidance(ctx, k, cur, res, c.stepEnds)
	if guidance == "" {
		return agent.TurnRequest{}, false
	}
	c.stepEnds++
	return buildContinuationRequest(cur, guidance), true
}

// externalStepEndGuidance 在外部引擎自然写完一轮后执行声明了 ExternalStepEnd 的收尾钩子，
// 返回要让引擎接着做的话；不需要接着做或续跑次数用完时返回空。
func externalStepEndGuidance(ctx context.Context, k *agent.Kernel, req agent.TurnRequest, res agent.TurnResult, continues int) string {
	if k == nil || res.ReplySeq < 0 || continues >= agent.MaxStepEndContinues {
		return ""
	}
	in := agent.StepEndInput{
		SessionID: req.SessionID, TurnID: req.TurnID, CWD: req.Scope.CWD, PermissionMode: req.Permission,
		Step: res.Steps, ContinueCount: continues, MaxContinues: agent.MaxStepEndContinues,
		Reply: res.Reply, NaturalFinish: true,
	}
	var guides []string
	for _, h := range k.EnabledHooks() {
		if !h.ExternalStepEnd || h.AfterStepEnd == nil {
			continue
		}
		out, err := h.AfterStepEnd(ctx, in)
		if err != nil {
			log.Printf("plume: engine step end hook %q (session=%q) failed: %v", h.Name, req.SessionID, err)
			continue
		}
		if g := strings.TrimSpace(out.Guidance); out.Action == agent.StepEndContinue && g != "" {
			guides = append(guides, g)
		}
	}
	return strings.Join(guides, "\n\n")
}

func buildPlanContinuationRequest(orig agent.TurnRequest, caps pluginapi.EngineCapabilities, enableAuto bool) agent.TurnRequest {
	cont := buildContinuationRequest(orig, planApprovedContinuationPrompt)
	cont.Prompt.ReadOnly = false
	if enableAuto && !cont.PermissionTightened && approval.NormalizeMode(cont.Permission) == agent.PermissionAsk {
		cont.Permission = EnforceTurnOnlyPermission(caps, agent.PermissionAuto, cont.PermissionTightened)
	}
	return cont
}

func (e *PluginTurnEngine) resolveTarget() (string, string, bool) {
	if e.cfg.PluginID != "" && e.cfg.EngineID != "" {
		return e.cfg.PluginID, e.cfg.EngineID, true
	}
	if e.cfg.Runner == nil {
		return "", "", false
	}
	return e.cfg.Runner.ResolveEngine(cmp.Or(e.cfg.AgentID, e.cfg.Model.ProviderID))
}

func (e *PluginTurnEngine) resolveStore(k *agent.Kernel) *session.Store {
	if e.cfg.Deps.Store != nil {
		return e.cfg.Deps.Store
	}
	if k != nil && k.Store() != nil {
		return k.Store()
	}
	return nil
}

func (e *PluginTurnEngine) resolveFileChanges(k *agent.Kernel) *filechanges.Manager {
	if e.cfg.Deps.FileChanges != nil {
		return e.cfg.Deps.FileChanges
	}
	if k != nil && k.FileChangesManager() != nil {
		return k.FileChangesManager()
	}
	return nil
}

func (e *PluginTurnEngine) resolveStepSoftLimit(k *agent.Kernel, req agent.TurnRequest) int {
	if e.cfg.StepSoftLimit > 0 {
		return e.cfg.StepSoftLimit
	}
	maxSteps := req.MaxSteps
	if maxSteps <= 0 && k != nil && req.SessionID != "" {
		for _, h := range k.EnabledHooks() {
			if h.SessionMaxSteps != nil {
				if lim := h.SessionMaxSteps(req.SessionID); lim > 0 && (maxSteps <= 0 || lim < maxSteps) {
					maxSteps = lim
				}
			}
		}
	}
	if maxSteps <= 0 {
		return 0
	}
	return max(1, (maxSteps*4)/5)
}
