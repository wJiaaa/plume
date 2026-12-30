// turn_acc.go 实现外部执行引擎流式事件聚合器 TurnAcc：支持 v2.2 文件前像事件、步数预算监控与轮末单次真实用量计费。
package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/mcpbridge"
)

// TurnAccConfig 描述构造外部执行引擎回合聚合器所需的纯后端依赖、模型规格与回调。
type TurnAccConfig struct {
	Deps              Deps
	Kernel            *agent.Kernel
	Store             *session.Store
	TurnID            string
	SessionID         string
	AgentID           string
	EngineID          string
	TurnNo            int
	Telemetry         telemetry.Observer
	HasMCPBridge      bool
	ToolSession       *mcpbridge.ToolSession
	Model             ModelSpec
	Pricing           *llm.ModelPricing
	Callbacks         agent.TurnCallbacks
	FileObs           *FileObserver
	Budget            *BudgetWatcher
	OnTitle           func(ctx context.Context, store *session.Store, sid, title string)
	InitialLastSeq    int
	HasInitialLastSeq bool
	AllowChoices      bool
}

// TurnAcc 串行聚合外部执行引擎单回合内的思考、正文、工具、文件变更与上下文估算事件，并负责终态收口与单次计费。
type TurnAcc struct {
	sem                                     chan struct{}
	finished, hasMCPBridge, allowChoices    bool
	lastInteractionCard                     *session.RecordInteractionCard
	toolSession                             *mcpbridge.ToolSession
	toolCallIDAliases                       map[string]string
	deps                                    Deps
	kernel                                  *agent.Kernel
	store                                   *session.Store
	telemetry                               telemetry.Observer
	turnID, sessionID, agentID, engineID    string
	turnNo                                  int
	model                                   ModelSpec
	pricing                                 *llm.ModelPricing
	cb                                      agent.TurnCallbacks
	fileObs                                 *FileObserver
	budget                                  *BudgetWatcher
	onTitle                                 func(ctx context.Context, store *session.Store, sid, title string)
	turnStartedAt, startedAt, firstWordAt   int64
	turnFirstWordAt                         int64
	stepIdx, lastReplySeq, lastCommittedSeq int
	totalTools, toolErrors                  int
	toolMS                                  int64
	thinking, text                          strings.Builder
	toolOrder                               []string
	tools                                   map[string]*engineToolAcc
	pendingSteps                            []*engineStepSnap
	sawAnyText, sawAnyThinking, sawAnyEvent bool
	lastEstimate                            *session.ContextEstimate
	firstStepSaveErr                        error
}

// NewTurnAcc 构造外部执行引擎回合聚合器。
func NewTurnAcc(cfg TurnAccConfig) *TurnAcc {
	nowMs := time.Now().UnixMilli()
	store := cfg.Store
	if store == nil {
		store = cfg.Deps.Store
	}
	initialCommitted := -1
	if cfg.HasInitialLastSeq {
		initialCommitted = cfg.InitialLastSeq
	}
	agentID := cmp.Or(strings.TrimSpace(cfg.AgentID), strings.TrimSpace(cfg.Model.AgentID), strings.TrimSpace(cfg.Model.ProviderID))
	engineID := cmp.Or(strings.TrimSpace(cfg.EngineID), agentID)
	telObs := cfg.Telemetry
	if telObs == nil {
		telObs = cfg.Deps.Telemetry
	}
	if telObs == nil && cfg.Kernel != nil {
		telObs = cfg.Kernel.Observer()
	}
	turnNo := cfg.TurnNo
	if turnNo <= 0 {
		turnNo = 1
	}
	acc := &TurnAcc{
		sem:              make(chan struct{}, 1),
		deps:             cfg.Deps,
		kernel:           cfg.Kernel,
		store:            store,
		telemetry:        telObs,
		turnID:           cfg.TurnID,
		sessionID:        cfg.SessionID,
		agentID:          agentID,
		engineID:         engineID,
		turnNo:           turnNo,
		hasMCPBridge:     cfg.HasMCPBridge || cfg.ToolSession != nil,
		allowChoices:     cfg.AllowChoices,
		toolSession:      cfg.ToolSession,
		model:            cfg.Model,
		pricing:          cfg.Pricing,
		cb:               cfg.Callbacks,
		fileObs:          cfg.FileObs,
		budget:           cfg.Budget,
		onTitle:          cfg.OnTitle,
		turnStartedAt:    nowMs,
		startedAt:        nowMs,
		lastReplySeq:     -1,
		lastCommittedSeq: initialCommitted,
	}
	if acc.toolSession != nil {
		// 锁序约定：ToolSession.EmitHostOutputDelta 释放自身锁后再调用本回调，此处再获取 acc.sem，绝不反转锁序。
		acc.toolSession.SetOutputDeltaHandler(acc.HandleHostOutputDelta)
	}
	return acc
}

// HandleHostOutputDelta 接收宿主 mcpbridge 执行插件工具期间推送的实时 tool.progress 增量并同步给界面。
func (acc *TurnAcc) HandleHostOutputDelta(callID, chunk string) {
	if acc == nil || callID == "" || chunk == "" {
		return
	}
	acc.sem <- struct{}{}
	if acc.finished {
		<-acc.sem
		return
	}
	var postFn func()
	if tc := acc.findToolAnyStepLocked(callID); tc != nil {
		tc.liveOutput.WriteString(chunk)
		id := tc.id
		postFn = func() { callIf2(acc.cb.OnToolOutputDelta, id, chunk) }
	}
	<-acc.sem
	if postFn != nil {
		postFn()
	}
}

// SawAnyEvent 线程安全地报告本回合是否已收到过至少一条上行流式事件。
func (acc *TurnAcc) SawAnyEvent() bool {
	if acc == nil {
		return false
	}
	acc.sem <- struct{}{}
	saw := acc.sawAnyEvent
	<-acc.sem
	return saw
}

func (acc *TurnAcc) ensureToolLocked(id, name string) *engineToolAcc {
	if acc.tools == nil {
		acc.tools = map[string]*engineToolAcc{}
	}
	if id == "" {
		id = fmt.Sprintf("eng-call-%d", len(acc.toolOrder)+1)
		if name == "" && len(acc.toolOrder) > 0 {
			id = acc.toolOrder[len(acc.toolOrder)-1]
		}
	}
	if entry, ok := acc.tools[id]; ok {
		entry.name = cmp.Or(name, entry.name)
		return entry
	}
	entry := &engineToolAcc{id: id, name: name}
	acc.tools[id] = entry
	acc.toolOrder = append(acc.toolOrder, id)
	return entry
}

// HandleEvent 在事件信号量保护下处理单条流式事件，并将所有外部 UI 回调延迟到锁外执行。
func (acc *TurnAcc) HandleEvent(ctx context.Context, ev pluginapi.EngineTurnEvent) {
	acc.sem <- struct{}{}
	if acc.finished {
		<-acc.sem
		return
	}
	// 因为 warning 属于非进度类提示（如原会话失效回落重建告警），不应将启动前即失败的回合误判为已受理进展。
	if ev.Kind != "warning" {
		acc.sawAnyEvent = true
	}
	postFn := acc.applyEventLocked(ctx, ev)
	<-acc.sem
	if acc.budget != nil {
		acc.budget.ObserveEvent(ev)
	}
	if postFn != nil {
		postFn()
	}
}

func (acc *TurnAcc) applyEventLocked(ctx context.Context, ev pluginapi.EngineTurnEvent) func() {
	switch ev.Kind {
	case "thinking":
		if ev.Text != "" {
			var stepPost func()
			if len(acc.toolOrder) > 0 {
				stepPost = acc.advanceStepLocked(ctx)
			}
			acc.thinking.WriteString(ev.Text)
			acc.sawAnyThinking = true
			return combinePostFns(stepPost, func() { callIf(acc.cb.OnThinking, ev.Text) })
		}
	case "text":
		if ev.Text != "" {
			var stepPost func()
			if len(acc.toolOrder) > 0 {
				stepPost = acc.advanceStepLocked(ctx)
			}
			nowMs := time.Now().UnixMilli()
			acc.firstWordAt = cmp.Or(acc.firstWordAt, nowMs)
			acc.turnFirstWordAt = cmp.Or(acc.turnFirstWordAt, nowMs)
			acc.text.WriteString(ev.Text)
			acc.sawAnyText = true
			return combinePostFns(stepPost, func() { callIf(acc.cb.OnText, ev.Text) })
		}
	case "tool_use_start", "tool_use_delta", "tool_start", "tool_output_delta", "tool_done":
		return acc.applyToolEventLocked(ctx, ev)
	case "file_will_write":
		acc.fileObs.RecordFileWillWrite(ev)
	case "file_changed":
		acc.fileObs.RecordFileChanged(ev)
	case "retry":
		n := llm.RetryNotice{
			Track: llm.FailureUpstream, Attempt: ev.Attempt, MaxAttempts: ev.MaxAttempts,
			Infinite: ev.MaxAttempts <= 0, Delay: time.Duration(max(0, ev.RetryAfterMs)) * time.Millisecond, Reason: ev.Text,
		}
		stepIdx := acc.stepIdx
		retryPost := acc.retryTelemetryPostFn(stepIdx, n)
		return combinePostFns(retryPost, func() { callIf(acc.cb.OnRetry, n) })
	case "reset":
		// 因为工具执行完成后在下一段正文到来前仍挂在当前步，只有当前步无工具且确有未落盘的思考/正文时才清空并回调 OnReset，避免误删已完成工具卡。
		if len(acc.toolOrder) == 0 && (acc.thinking.Len() > 0 || acc.text.Len() > 0) {
			acc.thinking.Reset()
			acc.text.Reset()
			acc.firstWordAt = 0
			return acc.cb.OnReset
		}
	case "context_estimate":
		if ev.UsedTokens > 0 || ev.WindowTokens > 0 {
			est := MergeContextEstimate(acc.lastEstimate, ev.UsedTokens, ev.WindowTokens)
			acc.lastEstimate = &est
			return func() { callIf(acc.cb.OnContextEstimate, est) }
		}
	case "compaction":
		return acc.applyCompactionEventLocked(ctx, ev)
	case "session_title":
		if title := strings.TrimSpace(ev.Text); title != "" && acc.onTitle != nil {
			onTitle, store, sid := acc.onTitle, acc.store, acc.sessionID
			return func() { onTitle(ctx, store, sid, title) }
		}
	case "step_start":
		return acc.advanceStepLocked(ctx)
	case "warning":
		if msg := strings.TrimSpace(ev.Text); msg != "" {
			return func() { callIf(acc.cb.OnWarning, msg) }
		}
	}
	return nil
}

func (acc *TurnAcc) applyToolEventLocked(ctx context.Context, ev pluginapi.EngineTurnEvent) func() {
	isPlumeMCP := false
	if acc.toolSession != nil && ev.ToolName != "" {
		ev.ToolName, isPlumeMCP = acc.toolSession.ResolveExternalToolName(ev.MCPServer, ev.ToolName)
	}
	rawCallID := ev.ToolCallID
	if mapped, ok := acc.toolCallIDAliases[rawCallID]; ok && mapped != "" {
		rawCallID = mapped
	}
	var tc *engineToolAcc
	inPending := false
	if pending := acc.findPendingToolLocked(rawCallID); pending != nil {
		tc, inPending = pending, true
		tc.name = cmp.Or(ev.ToolName, tc.name)
	} else {
		tc = acc.ensureToolLocked(rawCallID, ev.ToolName)
	}
	if isPlumeMCP {
		tc.isPlumeMCP = true
	}
	if len(ev.ToolInput) > 0 {
		tc.input = append(json.RawMessage(nil), ev.ToolInput...)
	}
	id := tc.id
	switch ev.Kind {
	case "tool_use_start":
		name := tc.name
		if tc.isPlumeMCP && acc.toolSession != nil {
			acc.toolSession.AnnounceEngineCall(id, name, tc.callBlock().Input)
		}
		subPost := acc.subagentPostFn(ev.Kind, id, name, tc.input, "", false)
		return combinePostFns(subPost, func() {
			callIf2(acc.cb.OnToolUseStart, id, name)
		})
	case "tool_use_delta":
		tc.partial.WriteString(ev.Text)
		// 因为外部 CLI 常在流式拼完参数后、发出 tool_start 前就触发 MCPVerified 预审回调，
		// 所以一旦增量 JSON 对象闭合合法即提前向 ToolSession 刷新终态参数收据，消除先审后跑时序失配。
		if tc.isPlumeMCP && acc.toolSession != nil && len(tc.input) == 0 {
			if trimmed := strings.TrimSpace(tc.partial.String()); strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
				acc.toolSession.AnnounceEngineCall(id, tc.name, json.RawMessage(trimmed))
			}
		}
		if ev.Text != "" {
			return func() { callIf2(acc.cb.OnToolUseDelta, id, ev.Text) }
		}
	case "tool_start":
		if tc.startedAt.IsZero() {
			tc.startedAt = time.Now()
		}
		call := tc.callBlock()
		if tc.isPlumeMCP && acc.toolSession != nil {
			acc.toolSession.AnnounceEngineCall(id, tc.name, call.Input)
		}
		acc.fileObs.RecordToolStartIfNeeded(call)
		// 使用 callBlock 规整后的入参，确保仅通过 tool_use_delta 增量传递参数的外部引擎也能完整入账。
		subPost := acc.subagentPostFn(ev.Kind, id, tc.name, call.Input, "", false)
		telPost := acc.toolStartTelemetryPostFn(tc.name, id, string(call.Input), tc.startedAt.UnixMilli())
		return combinePostFns(telPost, combinePostFns(subPost, func() {
			callIf(acc.cb.OnToolStart, call)
		}))
	case "tool_output_delta":
		if chunk := cmp.Or(ev.ToolOutput, ev.Text); chunk != "" {
			tc.liveOutput.WriteString(chunk)
			subPost := acc.subagentPostFn(ev.Kind, id, tc.name, ev.ToolInput, chunk, false)
			return combinePostFns(subPost, func() { callIf2(acc.cb.OnToolOutputDelta, id, chunk) })
		}
	default: // "tool_done"
		out := cmp.Or(ev.ToolOutput, tc.liveOutput.String())
		var (
			startedMs int64
			durMs     int64
		)
		if !tc.startedAt.IsZero() {
			startedMs = tc.startedAt.UnixMilli()
			durMs = max(int64(0), time.Since(tc.startedAt).Milliseconds())
		}
		var reconcilePost func()
		tr := llm.Content{
			Type: "tool_result", ToolUseID: id, Name: tc.name, Result: out,
			DiffPath: ev.DiffPath, DiffOld: ev.DiffOld, DiffNew: ev.DiffNew,
			IsError: ev.IsError, StartedAt: startedMs, DurationMs: durMs,
		}
		if tc.isPlumeMCP && acc.toolSession != nil {
			if hostExec, ok := acc.toolSession.ClaimHostExec(id, tc.name, tc.callBlock().Input); ok {
				if hostExec.CanonicalName != "" {
					tc.name = hostExec.CanonicalName
					tr.Name = hostExec.CanonicalName
				}
				if oldID, changed := acc.reconcileToolCallIDLocked(tc, inPending, hostExec.HostCallID); changed {
					id = hostExec.HostCallID
					tr.ToolUseID = id
					reconcilePost = func() { callIf2(acc.cb.OnToolCallIDReconcile, oldID, id) }
				}
				// 用宿主 mcpbridge 实际产出的无损 ToolOutput 水合结果，取代外部 CLI 有损文本回声。
				tr.Result = cmp.Or(hostExec.Output.Content, out)
				tr.Summary = hostExec.Output.Summary
				tr.Details = hostExec.Output.Details
				tr.Images = hostExec.Output.Images
				tr.Status = hostExec.Output.Status
				tr.IsError = hostExec.Output.IsError || ev.IsError
				tr.Changes = hostExec.Output.Changes
				tr.AnsweredBy = hostExec.AnsweredBy
				if hostExec.Output.DiffPath != "" && tr.DiffPath == "" {
					tr.DiffPath = hostExec.Output.DiffPath
					tr.DiffOld = hostExec.Output.DiffOld
					tr.DiffNew = hostExec.Output.DiffNew
				}
				if startedMs == 0 && hostExec.StartedAtMs > 0 {
					startedMs = hostExec.StartedAtMs
					tr.StartedAt = startedMs
				}
				if durMs == 0 && hostExec.DurationMs > 0 {
					durMs = hostExec.DurationMs
					tr.DurationMs = durMs
				}
				out = tr.Result
			}
		}
		acc.totalTools++
		acc.toolMS += durMs
		if tr.IsError {
			acc.toolErrors++
		}
		if !tr.IsError && tr.Summary == "" && tr.Result == "" {
			tr.Summary = "ok"
		}
		tc.result = &tr
		acc.fileObs.RecordToolResultIfNeeded(tr, ev.PreImageState)
		var flushPost func()
		if inPending {
			flushPost = acc.flushCompletedPendingStepsLocked(ctx)
		}
		call := tc.callBlock()
		subPost := acc.subagentPostFn("tool_done", id, tc.name, call.Input, out, tr.IsError)
		telPost := acc.toolDoneTelemetryPostFn(tc.name, id, tr.Status, tr.IsError, tr.Summary, string(call.Input), out, startedMs, durMs)
		donePost := combinePostFns(reconcilePost, func() { callIf2(acc.cb.OnToolDone, call, tr) })
		return combinePostFns(telPost, combinePostFns(subPost, combinePostFns(flushPost, donePost)))
	}
	return nil
}

// Finalize 收口本轮全部未落盘步（含中断未完成工具自动补齐合成 interrupted tool_result）、落盘上下文估算，
// 并严格按外部引擎终态真实 Usage 调用 Kernel.RecordSpend 记账一次（绝不拿 context_estimate 冒充 InputTokens）。
func (acc *TurnAcc) Finalize(ctx context.Context, result agent.TurnResult, engRes pluginapi.EngineTurnResult, runErr error) (agent.TurnResult, error) {
	if acc.toolSession != nil {
		acc.toolSession.SetOutputDeltaHandler(nil)
	}
	acc.sem <- struct{}{}
	acc.finished = true
	var fbThink, fbText string
	var fbStepPost func()
	if (!acc.sawAnyThinking && engRes.Thinking != "") || (!acc.sawAnyText && engRes.Text != "") {
		if len(acc.toolOrder) > 0 {
			fbStepPost = acc.advanceStepLocked(ctx)
		}
		if !acc.sawAnyThinking && engRes.Thinking != "" {
			acc.thinking.WriteString(engRes.Thinking)
			fbThink = engRes.Thinking
		}
		if !acc.sawAnyText && engRes.Text != "" {
			nowMs := time.Now().UnixMilli()
			acc.firstWordAt = cmp.Or(acc.firstWordAt, nowMs)
			acc.turnFirstWordAt = cmp.Or(acc.turnFirstWordAt, nowMs)
			acc.text.WriteString(engRes.Text)
			fbText = engRes.Text
		}
	}
	llmStop, stopReason, stopErr, finalErr := ResolveStopOutcome(ctx, engRes, runErr)
	finalChanges := acc.fileObs.Finish(ctx)
	pendingPost := acc.flushAllPendingStepsLocked(ctx)
	usage, lastEst, stepIdx := BuildUsage(engRes), acc.lastEstimate, acc.stepIdx
	nowMs := time.Now().UnixMilli()
	replyMsg := llm.Message{
		Role: llm.RoleAssistant, Provider: acc.agentID, Model: acc.model.ModelID,
		StopReason: llmStop, Usage: usage, StartedAt: acc.startedAt, FinishedAt: nowMs, Timestamp: nowMs,
		FileChanges: finalChanges,
	}
	savedSeq, saveErr := -1, error(nil)
	var finalSnap *engineStepSnap
	if acc.hasContentLocked() || finalChanges != nil || (stopReason == session.StopReasonError && stopErr != "") {
		bubbleErr := ""
		if stopReason == session.StopReasonError {
			bubbleErr = stopErr
		}
		finalSnap = acc.takeStepSnapLocked()
		replyMsg, savedSeq, saveErr = acc.persistStepSnapLocked(ctx, finalSnap, llmStop, bubbleErr, usage, finalChanges)
	}
	if saveErr == nil && acc.firstStepSaveErr != nil {
		saveErr = acc.firstStepSaveErr
	}
	lastSeq := acc.lastReplySeq
	totalTools, toolErrors, toolMS := acc.totalTools, acc.toolErrors, acc.toolMS
	turnStartedAt, turnFirstWordAt := acc.turnStartedAt, acc.turnFirstWordAt
	<-acc.sem

	aborted := stopReason != session.StopReasonDone
	if acc.deps.TaskSink != nil && strings.TrimSpace(acc.sessionID) != "" {
		acc.deps.TaskSink.FinishEngineTurn(acc.sessionID, acc.turnID, aborted)
	}
	if acc.deps.OnFinishSubagents != nil {
		acc.deps.OnFinishSubagents(acc.sessionID, acc.turnID, aborted)
	}
	if fbStepPost != nil {
		fbStepPost()
	}
	callIfText(acc.cb.OnThinking, fbThink)
	callIfText(acc.cb.OnText, fbText)
	if pendingPost != nil {
		pendingPost()
	}
	if savedSeq >= 0 && acc.cb.OnStepSaved != nil {
		var usageCopy *llm.Usage
		if usage != nil {
			u := *usage
			usageCopy = &u
		}
		acc.cb.OnStepSaved(stepIdx, savedSeq, usageCopy)
	}
	if lastEst != nil && acc.store != nil && acc.sessionID != "" {
		// 上下文估算落盘为辅助遥测，失败记录日志但不覆盖本轮主结果。
		if err := acc.store.UpdateContext(context.WithoutCancel(ctx), acc.sessionID, func(cur *session.ContextRecord) {
			cp := *lastEst
			cur.Estimate = &cp
		}); err != nil {
			log.Printf("plume: engine save context estimate (session=%q) failed: %v", acc.sessionID, err)
		}
	}
	// 外部引擎仅在轮末按真实 Usage 记账一次，严禁使用 lastEstimate 伪造 InputTokens。
	if acc.kernel != nil && usage != nil && acc.sessionID != "" {
		turns := stepIdx + 1
		rec := session.SpendRecord{
			SessionID:  acc.sessionID,
			Timestamp:  nowMs,
			Provider:   acc.agentID,
			Model:      acc.model.ModelID,
			Input:      usage.Input,
			Output:     usage.Output,
			CacheRead:  usage.CacheRead,
			CacheWrite: usage.CacheWrite,
			Turns:      &turns,
		}
		if totalTools > 0 {
			tc, te, tm := totalTools, toolErrors, toolMS
			rec.Tools, rec.ToolErrors, rec.ToolMS = &tc, &te, &tm
		}
		if err := acc.kernel.RecordSpend(ctx, agent.TurnSpendInput{
			Record:      rec,
			StartedAt:   turnStartedAt,
			FirstWordAt: turnFirstWordAt,
			FinishedAt:  nowMs,
			Pricing:     acc.pricing,
		}); err != nil {
			log.Printf("plume: engine record turn spend (session=%q) failed: %v", acc.sessionID, err)
		}
	}
	result.Reply, result.ReplySeq, result.Steps = replyMsg, lastSeq, stepIdx+1
	result.InteractionCard = acc.lastInteractionCard
	if saveErr != nil && finalErr == nil {
		finalErr, stopReason, stopErr = saveErr, session.StopReasonError, saveErr.Error()
	}
	result.Stop = session.TurnStop{Reason: session.StopReasonDone}
	if stopReason != session.StopReasonDone {
		result.Stop = PersistTurnStop(ctx, acc.store, acc.sessionID, stopReason, stopErr)
	}
	acc.emitFinalizeTelemetry(finalSnap, stepIdx, savedSeq, turnStartedAt, nowMs, llmStop, stopReason, stopErr, usage)
	return result, finalErr
}
