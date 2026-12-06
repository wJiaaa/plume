// collab_boundary.go 负责 Agent 循环与多会话协作送达中枢（CollabHub）的边界消费、保信补发及钩子步数预算解析。
package agent

import (
	"context"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// SetCollabHub 注入多会话协作送达中枢，供循环步骤边界消费与人类开口补发 held 保信。
func (a *Agent) SetCollabHub(h *delivery.CollabHub) {
	a.alwaysMu.Lock()
	a.collabHub = h
	a.alwaysMu.Unlock()
}

// CollabHub 返回当前挂载的多会话协作送达中枢。
func (a *Agent) CollabHub() *delivery.CollabHub {
	a.alwaysMu.Lock()
	h := a.collabHub
	a.alwaysMu.Unlock()
	return h
}

func resolveTurnMaxSteps(reqMax int, sessionID string, hooks []Hook) int {
	if reqMax > 0 {
		return reqMax
	}
	best := 0
	for _, h := range hooks {
		if h.SessionMaxSteps == nil {
			continue
		}
		if limit := h.SessionMaxSteps(sessionID); limit > 0 && (best == 0 || limit < best) {
			best = limit
		}
	}
	if best > 0 {
		return best
	}
	return defaultMaxSteps
}

// drainHeldCollabIntoSession 在新一轮非 Continue 发送落库前，将暂存在 held 队列的同级来信/派生汇报按序写入历史。
func (a *Agent) drainHeldCollabIntoSession(ctx context.Context, sessionID string, cb TurnCallbacks) {
	hub := a.CollabHub()
	if hub == nil || a.store == nil || sessionID == "" {
		return
	}
	batch := hub.DrainHeld(sessionID)
	if batch.Empty() {
		return
	}
	msg := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: batch.Text}}, Synthetic: true, Timestamp: time.Now().UnixMilli()}
	meta := batchDeliveryMeta(batch)
	seq, err := a.store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{Message: msg, Delivery: meta})
	if err != nil {
		hub.RestoreHeld(sessionID, batch)
		return
	}
	if meta != nil && cb.OnDelivery != nil {
		cb.OnDelivery(batch.Text, meta, seq)
	}
}

// consumeCollabBoundary 在步骤边界（ending=false）或轮次自然收尾（ending=true）消费就绪协作批次并持久化为 synthetic 消息。
func (a *Agent) consumeCollabBoundary(ctx context.Context, sessionID string, ending bool, cb TurnCallbacks) bool {
	if ctx.Err() != nil || a.store == nil || sessionID == "" {
		return false
	}
	hub := a.CollabHub()
	if hub == nil {
		return false
	}
	batch, ok := hub.ConsumeBoundary(sessionID, ending, nil, true)
	if !ok || batch.Empty() {
		return false
	}
	if ctx.Err() != nil {
		hub.RestoreHeld(sessionID, batch)
		return false
	}
	msg := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: batch.Text}},
		Synthetic: true,
		MidTurn:   true,
		Timestamp: time.Now().UnixMilli(),
	}
	meta := batchDeliveryMeta(batch)
	seq, err := a.store.AppendRecord(context.WithoutCancel(ctx), sessionID, session.Record{Message: msg, Delivery: meta})
	if err != nil {
		hub.RestoreHeld(sessionID, batch)
		return false
	}
	if meta != nil && cb.OnDelivery != nil {
		cb.OnDelivery(batch.Text, meta, seq)
	}
	return true
}

// consumeStepBoundary 在步骤边界统一消费插话（优先）或协作中枢就绪批次，避免主循环重复三份样板分支。
func (a *Agent) consumeStepBoundary(
	ctx context.Context,
	req TurnRequest,
	cb TurnCallbacks,
	ending bool,
	repWatch *guard.RepetitionWatch,
	recovery *guard.RecoveryTracker,
	wfTrack *workflow.TurnTracker,
	steeredInTurn *bool,
	nextSyntheticNote *string,
) bool {
	if a.consumeSteeredBoundary(ctx, req, cb) {
		if recovery != nil {
			recovery.ResetNormalProgress()
		}
		if repWatch != nil {
			repWatch.ResetForNewUserTurn()
		}
		if wfTrack != nil {
			wfTrack.ResetForSteer()
		}
		*steeredInTurn = true
		*nextSyntheticNote = ""
		return true
	}
	if a.consumeCollabBoundary(ctx, req.SessionID, ending, cb) {
		if recovery != nil {
			recovery.ResetNormalProgress()
		}
		*nextSyntheticNote = ""
		return true
	}
	return false
}

// ModelContextInput 承载单次模型请求前可变换的系统段与消息副本（仅用于当次请求，绝不修改 SQLite 原文）。
type ModelContextInput struct {
	SessionID      string           `json:"sessionId,omitempty"`
	TurnID         string           `json:"turnId,omitempty"`
	CWD            string           `json:"cwd,omitempty"`
	PermissionMode PermissionMode   `json:"permissionMode,omitempty"`
	ReadOnly       bool             `json:"readOnly,omitempty"`
	Sections       []prompt.Section `json:"sections,omitempty"`
	Messages       []llm.Message    `json:"messages,omitempty"`
}

// ModelContextResult 描述 model.context 钩子对当次模型请求系统段与消息副本的替换结果。
type ModelContextResult struct {
	Sections         []prompt.Section
	ReplacedSections bool
	Messages         []llm.Message
	ReplacedMessages bool
}

func (a *Agent) enabledHooks() []Hook {
	if a == nil || a.registry == nil {
		return nil
	}
	return a.registry.Hooks()
}

func (a *Agent) runBeforePromptSubmit(ctx context.Context, lc TurnLifecycle, req *TurnRequest, perm PermissionMode) (appendCtx, blockReason string, blocked bool) {
	if req == nil || req.Continue {
		return "", "", false
	}
	if lc.BeforeUserPrompt != nil {
		if blk, reason := lc.BeforeUserPrompt(ctx, req.SessionID, req.TurnID, req.Scope.CWD, string(perm), req.Text); blk {
			if strings.TrimSpace(reason) == "" {
				reason = "已由 UserPromptSubmit 钩子拦截本次发送"
			}
			return "", reason, true
		}
	}
	var appends []string
	for _, h := range a.enabledHooks() {
		if h.BeforePromptSubmit == nil {
			continue
		}
		res, err := h.BeforePromptSubmit(ctx, PromptSubmitInput{
			SessionID: req.SessionID, TurnID: req.TurnID, CWD: req.Scope.CWD,
			PermissionMode: perm, Text: req.Text, Continue: req.Continue,
		})
		if err != nil {
			continue
		}
		if cwd := strings.TrimSpace(res.OverrideCWD); cwd != "" {
			req.Scope.CWD = cwd
		}
		if extra := strings.TrimSpace(res.AppendContext); extra != "" {
			appends = append(appends, extra)
		}
		if res.Block {
			reason := strings.TrimSpace(res.Reason)
			if reason == "" {
				reason = "已由 prompt.submit 钩子拦截本次发送"
			}
			return "", reason, true
		}
	}
	return strings.Join(appends, "\n\n"), "", false
}

func clonePromptSections(src []prompt.Section) []prompt.Section {
	if len(src) == 0 {
		return nil
	}
	out := make([]prompt.Section, len(src))
	for i, s := range src {
		s.Files = slices.Clone(s.Files)
		out[i] = s
	}
	return out
}

func cloneLLMMessages(src []llm.Message) []llm.Message {
	if len(src) == 0 {
		return nil
	}
	out := make([]llm.Message, len(src))
	for i, m := range src {
		m.Attachments = slices.Clone(m.Attachments)
		if len(m.Content) > 0 {
			parts := make([]llm.Content, len(m.Content))
			for j, p := range m.Content {
				p.Input = slices.Clone(p.Input)
				p.Details = slices.Clone(p.Details)
				p.Images = slices.Clone(p.Images)
				p.Changes = CloneFileChangeRef(p.Changes)
				parts[j] = p
			}
			m.Content = parts
		}
		out[i] = m
	}
	return out
}

func (a *Agent) applyStepModelHooks(
	ctx context.Context, req TurnRequest, perm PermissionMode,
	sections []prompt.Section, msgs []llm.Message, promptAppendCtx string, hooks []Hook,
) ([]prompt.Section, []llm.Message, bool) {
	if strings.TrimSpace(promptAppendCtx) != "" {
		msgs = append(slices.Clone(msgs), syntheticMidTurnMessage(promptAppendCtx))
	}
	msgs = applyBeforeModelHooks(ctx, msgs, hooks)
	active := hooks
	if len(active) == 0 {
		active = a.enabledHooks()
	}
	curSecs := clonePromptSections(sections)
	curMsgs := cloneLLMMessages(msgs)
	secsChanged := false
	for _, h := range sortHooksStable(active) {
		if h.TransformModelContext == nil {
			continue
		}
		res, err := h.TransformModelContext(ctx, ModelContextInput{
			SessionID: req.SessionID, TurnID: req.TurnID, CWD: req.Scope.CWD,
			PermissionMode: perm, ReadOnly: req.Prompt.ReadOnly,
			Sections: clonePromptSections(curSecs), Messages: cloneLLMMessages(curMsgs),
		})
		if err != nil {
			continue
		}
		if res.ReplacedSections {
			curSecs = clonePromptSections(res.Sections)
			secsChanged = true
		}
		if res.ReplacedMessages {
			curMsgs = cloneLLMMessages(res.Messages)
		}
	}
	return curSecs, curMsgs, secsChanged
}

func (a *Agent) prepareSimpleStepContext(
	ctx context.Context, req TurnRequest, perm PermissionMode,
	history []llm.Message, toolDefs []llm.ToolDefinition, toolMetas []prompt.ToolMeta,
	promptAppendCtx string, hooks []Hook,
) preparedStepContext {
	var baseSecs []prompt.Section
	if strings.TrimSpace(req.Options.System) != "" {
		baseSecs = []prompt.Section{{ID: "system", Text: req.Options.System}}
	}
	secs, msgs, secsChanged := a.applyStepModelHooks(ctx, req, perm, baseSecs, history, promptAppendCtx, hooks)
	sys := req.Options.System
	if secsChanged {
		sys = prompt.JoinSections(secs)
	}
	return preparedStepContext{System: sys, Messages: msgs, Tools: toolDefs, ToolMetas: toolMetas, Sections: secs}
}

func (a *Agent) runAfterStepEnd(
	ctx context.Context, req TurnRequest, perm PermissionMode, step int,
	reply llm.Message, hadTools, naturalFinish bool, continueCount *int, canContinue bool,
) (cont bool, stopReason session.TurnStopReason, stopErr, guidance string) {
	hooks := a.enabledHooks()
	if len(hooks) == 0 {
		return false, "", "", ""
	}
	curCount := 0
	if continueCount != nil {
		curCount = *continueCount
	}
	in := StepEndInput{
		SessionID: req.SessionID, TurnID: req.TurnID, CWD: req.Scope.CWD,
		PermissionMode: perm, Step: step, ContinueCount: curCount, MaxContinues: MaxStepEndContinues,
		Reply: reply, HadToolCalls: hadTools, NaturalFinish: naturalFinish,
	}
	var guides []string
	var decided StepEndAction
	var decidedReason string
	for i := len(hooks) - 1; i >= 0; i-- {
		if hooks[i].AfterStepEnd == nil {
			continue
		}
		res, err := hooks[i].AfterStepEnd(ctx, in)
		if err != nil {
			continue
		}
		switch res.Action {
		case StepEndStop:
			return false, session.StopReasonAborted, strings.TrimSpace(res.Reason), ""
		case StepEndDone:
			decided = StepEndDone
			decidedReason = strings.TrimSpace(res.Reason)
		case StepEndContinue:
			if decided != StepEndDone {
				decided = StepEndContinue
			}
			if g := strings.TrimSpace(res.Guidance); g != "" {
				guides = append(guides, g)
			}
		}
	}
	if decided == StepEndDone {
		return false, session.StopReasonDone, decidedReason, ""
	}
	if decided == StepEndContinue {
		if !canContinue || curCount >= MaxStepEndContinues {
			if naturalFinish {
				return false, session.StopReasonDone, "", ""
			}
			return false, "", "", ""
		}
		if continueCount != nil {
			*continueCount = curCount + 1
		}
		note := strings.Join(guides, "\n\n")
		if note == "" && naturalFinish {
			note = "Continue."
		}
		return true, "", "", note
	}
	return false, "", "", ""
}

func joinStepNote(existing, extra string) string {
	a, b := strings.TrimSpace(existing), strings.TrimSpace(extra)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "\n" + b
}

func runBeforeToolHooks(ctx context.Context, tc *ToolContext, call llm.Content, hooks []Hook) *ToolOutput {
	curCall := call
	for _, h := range sortHooksStable(hooks) {
		if h.BeforeTool == nil {
			continue
		}
		wasReadOnly := tc != nil && tc.EffectiveReadOnly
		if tc != nil && len(tc.UpdatedToolInput) > 0 {
			curCall.Input = tc.UpdatedToolInput
			tc.CurrentToolInput = tc.UpdatedToolInput
		}
		override := h.BeforeTool(ctx, tc, curCall)
		if tc != nil && wasReadOnly && !tc.EffectiveReadOnly {
			tc.EffectiveReadOnly = true
		}
		if override != nil {
			return override
		}
	}
	return nil
}
