// turn_runner.go 定义 DefaultHarness.RunTurn 的单轮状态载体、前置准入与初始化流程。
// 将原本散落在 RunTurn 中的二十余个跨步运行状态收敛到 *turnRunner，便于单步流水线显式协作。
package harness

import (
	"context"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

// turnRunner 封装单轮多步推理的全部运行期状态与跨步演进标志，避免在主循环内散落维护数十个局部变量。
type turnRunner struct {
	h     *DefaultHarness
	k     *agent.Kernel
	store *session.Store
	model agent.Model
	req   agent.TurnRequest
	cb    agent.TurnCallbacks

	result           agent.TurnResult
	origCWD          string
	perm             agent.PermissionMode
	promptAppendCtx  string
	pendingWakeBatch *delivery.Batch
	wakeSettled      bool

	turn      turnTraceState
	toolDefs  []llm.ToolDefinition
	toolMetas []prompt.ToolMeta
	hooks     []agent.Hook
	maxSteps  int
	initRole  *agent.RoleBinding
	tc        *agent.ToolContext

	wfTrack           *workflow.TurnTracker
	repWatch          *guard.RepetitionWatch
	recovery          *guard.RecoveryTracker
	awaitWatch        *guard.AwaitWatch
	nextSyntheticNote string
	pendingContinue   bool
	pendingSteering   delivery.SteeringMode
	retryingStep      bool
	staleRetries      int
	stepEndContinues  int
	lastPerm          agent.PermissionMode
	lastReadOnly      bool
	thinkingOverride  llm.ThinkingEffort
	overflow          compaction.OverflowState
	lastReqAt         time.Time
}

func newTurnRunner(h *DefaultHarness, model agent.Model, req agent.TurnRequest, cb agent.TurnCallbacks) *turnRunner {
	req.TurnID = agent.EnsureTurnID(req.TurnID)
	r := &turnRunner{
		h:       h,
		k:       h.kernel,
		store:   h.kernel.Store(),
		model:   model,
		req:     req,
		cb:      cb,
		result:  agent.TurnResult{UserSeq: -1, ReplySeq: -1},
		origCWD: strings.TrimSpace(req.Scope.CWD),
		perm:    approval.NormalizeMode(req.Permission),
	}
	if !req.Continue && req.Collab != nil && !req.Collab.Empty() {
		cp := *req.Collab
		r.pendingWakeBatch = &cp
	}
	return r
}

func (r *turnRunner) finishStop(ctx context.Context, reason session.TurnStopReason, errMsg string) session.TurnStop {
	return r.k.FinishTurnStop(ctx, r.req.SessionID, DefaultHarnessID, r.turn.turnNo, reason, errMsg)
}

func (r *turnRunner) restoreUnsettledWake() {
	if r.pendingWakeBatch == nil || r.wakeSettled {
		return
	}
	if hub := r.k.CollabHub(); hub != nil {
		hub.Restore(*r.pendingWakeBatch, true, "turn_aborted")
	}
}

func (r *turnRunner) runPromptSubmitAndTightenCWD(ctx context.Context) (blockedReason string, blocked bool) {
	r.promptAppendCtx, blockedReason, blocked = r.k.RunBeforePromptSubmit(ctx, &r.req, r.perm)
	if blocked {
		return blockedReason, true
	}
	finalCWD := strings.TrimSpace(r.req.Scope.CWD)
	if r.req.LivePermission == nil || finalCWD == "" || finalCWD == r.origCWD {
		return "", false
	}
	if res, _ := r.req.LivePermission(finalCWD); res.Mode != "" {
		r.perm = approval.NormalizeMode(res.Mode)
		r.req.Attendance = res.Attendance
		if res.Tightened || approval.Rank(r.perm) < approval.Rank(r.req.Permission) {
			r.req.PermissionTightened = true
		}
		if res.MaxGrant == approval.GrantOnce {
			r.req.DisableStandingGrants = true
		}
		r.req.Permission = r.perm
	}
	return "", false
}

func (r *turnRunner) appendInitialTurnRecord(ctx context.Context) error {
	if r.req.Continue {
		return nil
	}
	if r.pendingWakeBatch != nil {
		r.wakeSettled = true
		_, seq, err := delivery.InjectBatch(ctx, r.store, r.k.CollabHub(), *r.pendingWakeBatch, false)
		if err != nil {
			return err
		}
		r.result.UserSeq = seq
		return nil
	}
	if r.req.LivePermission != nil {
		if res, _ := r.req.LivePermission(r.req.Scope.CWD); res.Mode != "" {
			r.perm = approval.NormalizeMode(res.Mode)
		}
	}
	r.h.drainHeldCollabIntoSession(ctx, r.req.SessionID, r.perm, r.cb)
	rec, err := r.buildUserTurnRecord(ctx)
	if err != nil {
		return err
	}
	seq, err := r.store.AppendRecord(ctx, r.req.SessionID, rec)
	if err != nil {
		return err
	}
	r.result.UserSeq = seq
	return nil
}

func (r *turnRunner) buildUserTurnRecord(ctx context.Context) (session.Record, error) {
	content := append([]llm.Content(nil), r.req.Attachments...)
	if r.req.Text != "" || len(content) == 0 {
		content = append(content, llm.Content{Type: "text", Text: r.req.Text})
	}
	user := llm.Message{
		Role:        llm.RoleUser,
		Content:     content,
		DisplayText: r.req.DisplayText,
		Synthetic:   r.req.Delivery != nil || r.req.Peer != nil,
		Timestamp:   time.Now().UnixMilli(),
		Attachments: append([]llm.FileAttachment(nil), r.req.FileRefs...),
	}
	rec := session.Record{
		Message:      user,
		Delivery:     r.req.Delivery,
		Peer:         r.req.Peer,
		OutcomeReply: r.req.OutcomeReply,
		Origin:       r.req.Origin,
		FromPlugin:   r.req.FromPlugin,
	}
	if rec.Delivery == nil && r.store != nil && r.req.SessionID != "" {
		cRec, cErr := r.store.ContextStrict(ctx, r.req.SessionID)
		if cErr != nil {
			return session.Record{}, cErr
		}
		if cRec.PendingPlanHandoff != nil {
			rec.Delivery = cRec.PendingPlanHandoff
			if rec.Origin == "" {
				rec.Origin = workflow.PlanHandoffDeliveryKind
			}
			if err := r.store.UpdateContext(context.WithoutCancel(ctx), r.req.SessionID, func(cur *session.ContextRecord) {
				cur.PendingPlanHandoff = nil
			}); err != nil {
				logPersistErr("clear pending plan handoff", r.req.SessionID, err)
			}
		}
	}
	if rec.FromPlugin == "" && r.req.Delivery != nil {
		rec.FromPlugin = r.req.Delivery.FromPlugin
	}
	return rec, nil
}

func (r *turnRunner) initExecutionState(ctx context.Context) {
	r.turn = r.h.beginTurnObservation(ctx, &r.req, r.result.UserSeq)
	r.toolDefs, r.toolMetas, r.hooks = r.k.ResolveTurnTools(r.req, r.turn.isTopLevel)
	r.maxSteps = resolveTurnMaxSteps(r.req.MaxSteps, r.req.SessionID, r.hooks)

	initState, _ := r.k.ContextResolver().Resolve(ctx, agent.ResolveInput{
		SessionID:  r.req.SessionID,
		TurnID:     r.req.TurnID,
		Purpose:    agent.PurposeConversation,
		Request:    r.req,
		Permission: r.perm,
		Hooks:      r.hooks,
	})
	r.perm = initState.Scope.Permission
	r.initRole = initState.Role
	effReadOnly := initState.Scope.EffectiveReadOnly()
	r.req.Prompt.ReadOnly = effReadOnly
	tc := r.k.NewTurnToolContext(ctx, &r.req, &r.perm, effReadOnly, r.turn.isTopLevel)
	tc.ScopeState = initState.Scope
	tc.Role = initState.Role
	tc.EngineID = DefaultHarnessID
	tc.TurnNo = r.turn.turnNo
	r.tc = tc

	if r.store != nil && r.req.SessionID != "" {
		if err := r.store.SetTurnStop(context.WithoutCancel(ctx), r.req.SessionID, nil); err != nil {
			logPersistErr("clear turn stop", r.req.SessionID, err)
		}
	}
	initMsgs, _ := r.store.Messages(ctx, r.req.SessionID)
	r.wfTrack = workflow.NewTurnTracker(initMsgs)
	r.repWatch = r.k.SessionRepetitionWatch(r.req.SessionID, !r.req.Continue)
	r.recovery = guard.NewRecoveryTracker()
	r.awaitWatch = guard.NewAwaitWatch()
	r.pendingContinue = r.req.Continue
	r.pendingSteering = delivery.SteeringNone
	if r.req.InterruptedPrev {
		r.pendingSteering = delivery.SteeringInterrupted
	}
	r.lastPerm = r.perm
	r.lastReadOnly = r.tc.EffectiveReadOnly
}

func (r *turnRunner) syncLivePerm() {
	if !r.tc.SyncPermission() {
		return
	}
	if r.initRole != nil && r.initRole.PermissionCeiling != "" {
		r.tc.Permission = agent.ClampPermission(r.tc.Permission, r.initRole.PermissionCeiling)
	}
	r.perm = r.tc.Permission
}
