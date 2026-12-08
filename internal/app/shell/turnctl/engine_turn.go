// engine_turn.go 定义外部插件执行引擎的解耦契约接口、单轮执行驱动、流式事件翻译与 SQLite 持久化回放。
package turnctl

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

var engineTurnSeq atomic.Uint64

// EngineMediaRef 描述随外部引擎回合传递的附件媒体引用。
type EngineMediaRef struct {
	Ref, MediaURI, MIME, Filename string
	Bytes                         int64
}

// EngineMCPServer 描述宿主向外部引擎透传的单条 HTTP MCP 服务器配置。
type EngineMCPServer struct {
	Name, URL string
	Headers   map[string]string
}

// EngineTurnRequest 描述向外部执行引擎发起单轮执行的纯 Go 请求载荷。
type EngineTurnRequest struct {
	TurnID, SessionID, EngineID, ModelID, Text, DisplayText, CWD string
	ExtraRoots                                                   []string
	PermissionMode, ThinkingEffort, SourceSessionID              string
	ReadOnly, Continue, ResetSession                             bool
	KeepTurns                                                    int
	Action, SystemPromptAppend, Briefing                         string
	Attachments                                                  []EngineMediaRef
	MCPServers                                                   []EngineMCPServer
}

// EngineTurnSteerRequest 描述向运行中外部引擎轮次注入实时插话的请求载荷。
type EngineTurnSteerRequest struct {
	TurnID, SessionID, EngineID, Text, PermissionMode string
	ReadOnly                                          *bool
}

// EngineTurnEvent 描述外部执行引擎在轮次期间推送的单条流式事件。
type EngineTurnEvent struct {
	TurnID, SessionID, Kind, Text, ToolCallID, ToolName, ToolOutput string
	ToolInput                                                       json.RawMessage
	DiffPath, DiffOld, DiffNew                                      string
	IsError                                                         bool
	Attempt, MaxAttempts, RetryAfterMs, UsedTokens, WindowTokens    int
}

// EngineTurnResult 描述外部执行引擎单轮结束后的终态结果与用量汇总。
type EngineTurnResult struct {
	StopReason, ErrorMessage, Text, Thinking                     string
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int
}

// EngineRunner 解耦 turnctl 与插件运行时，承接外部执行引擎的解析、上下文绑定、流式执行、插话与取消。
type EngineRunner interface {
	ResolveEngine(providerID, managedBy string) (pluginID, engineID string, ok bool)
	BindTurnToolContext(turnID string, tc *agent.ToolContext)
	UnbindTurnToolContext(turnID string)
	RunEngineTurn(ctx context.Context, pluginID string, req EngineTurnRequest, onEvent func(EngineTurnEvent)) (EngineTurnResult, error)
	SteerEngineTurn(ctx context.Context, pluginID string, req EngineTurnSteerRequest) (accepted bool, message string, err error)
	CancelEngineTurn(pluginID, turnID, sessionID, reason string) error
}

// EngineMCPBridge 由支持按回合暴露宿主本地 HTTP MCP 工具桥的运行器可选实现。
type EngineMCPBridge interface {
	BindTurnMCPBridge(sessionID, turnID string, isTopLevel, readOnly bool, tc *agent.ToolContext) (EngineMCPServer, bool, error)
	UnbindTurnMCPBridge(sessionID, turnID string)
}

func (t *Controller) runPluginEngineTurn(ctx context.Context, store *session.Store, turnAgent *agent.Kernel, req agent.TurnRequest, model state.ComposerModel, cb agent.TurnCallbacks) (agent.TurnResult, error) {
	result := agent.TurnResult{UserSeq: -1, ReplySeq: -1}
	fail := func(err error) (agent.TurnResult, error) {
		result.Stop = persistEngineTurnStop(ctx, store, req.SessionID, session.StopReasonError, err.Error())
		return result, err
	}
	if t == nil || t.EngineRunner == nil {
		return fail(errors.New("plugin engine runner unavailable"))
	}
	pluginID, engineID, ok := t.EngineRunner.ResolveEngine(model.ProviderID, model.ManagedBy)
	if !ok {
		return fail(fmt.Errorf("plugin engine provider %q not found", model.ProviderID))
	}
	effReadOnly := resolveEngineEffectiveReadOnly(ctx, store, turnAgent, req)
	if req.Scope.ChatWorkspace {
		if mkErr := workspace.EnsureScopeWorkspace(req.Scope); mkErr != nil {
			return fail(mkErr)
		}
	}
	fileObs, obsErr := t.beginEngineFileObservation(ctx, req, effReadOnly)
	if obsErr != nil {
		return result, obsErr
	}
	defer fileObs.close()
	var priorMsgs []llm.Message
	if store != nil && req.SessionID != "" {
		// 读取既有历史（在写入本轮用户消息之前），供 fork 或中途切入外部引擎时生成交接摘要。
		if msgs, mErr := store.Messages(ctx, req.SessionID); mErr == nil && len(msgs) > 0 {
			priorMsgs = msgs
		}
		// 清除旧停机标记失败不阻断本轮启动，由轮末终态覆盖。
		_ = store.SetTurnStop(context.WithoutCancel(ctx), req.SessionID, nil)
		if !req.Continue {
			if seq, err := appendEngineUserMessage(ctx, store, req); err != nil {
				return fail(err)
			} else {
				result.UserSeq = seq
			}
		}
	}
	sysAppend := buildEngineSystemPromptAppend(turnAgent, req, effReadOnly)
	briefing := buildEngineBriefing(trimContinueDuplicateUserMsg(priorMsgs, req), maxEngineBriefingBytes)
	turnID := fmt.Sprintf("eng-%s-%d-%d", req.SessionID, time.Now().UnixNano(), engineTurnSeq.Add(1))
	runner := t.EngineRunner
	tc := buildEngineToolContext(ctx, turnID, store, turnAgent, t.App, req, effReadOnly)
	runner.BindTurnToolContext(turnID, tc)
	defer runner.UnbindTurnToolContext(turnID)
	mcpServers, unbindMCP := bindEngineTurnMCP(runner, req, turnID, effReadOnly, tc)
	defer unbindMCP()
	sysAppend = appendEngineMCPCollabPrompt(sysAppend, turnAgent, req, effReadOnly, len(mcpServers) > 0)
	var rt *state.Runtime
	if t.App != nil {
		rt = t.App.RT
	}
	acc := &engineTurnAcc{sem: make(chan struct{}, 1), ctrl: t, rt: rt, store: store, turnID: turnID, sessionID: req.SessionID, hasMCPBridge: len(mcpServers) > 0, model: model, cb: cb, fileObs: fileObs, startedAt: time.Now().UnixMilli(), lastReplySeq: -1}
	permMode := string(agent.NormalizePermissionMode(req.Permission))
	activeRun := activeEngineRun{turnID: turnID, pluginID: pluginID, engineID: engineID, sessionID: req.SessionID, permissionMode: permMode, readOnly: effReadOnly, acc: acc}
	t.registerActiveEngine(activeRun)
	defer t.unregisterActiveEngine(activeRun)
	stopCancelWatch := watchEngineCancel(ctx, runner, pluginID, turnID, req.SessionID)
	resetSession := t.TakeEngineSessionReset(req.SessionID)
	engRes, runErr := runner.RunEngineTurn(ctx, pluginID, EngineTurnRequest{
		TurnID: turnID, SessionID: req.SessionID, EngineID: engineID, ModelID: cmp.Or(req.ModelID, model.ModelID),
		Text: req.Text, DisplayText: req.DisplayText, CWD: req.Scope.CWD, ExtraRoots: slices.Clone(req.Scope.ExtraRoots),
		PermissionMode: permMode, ThinkingEffort: string(req.Options.Thinking),
		ReadOnly: effReadOnly, Continue: req.Continue, ResetSession: resetSession,
		Attachments:        resolveEngineMediaRefs(req.Options.MediaDir, req.Attachments, req.FileRefs),
		SystemPromptAppend: sysAppend, Briefing: briefing, MCPServers: mcpServers,
	}, func(ev EngineTurnEvent) { acc.handleEvent(ctx, ev) })
	stopCancelWatch()
	t.maybeRestoreEngineSessionReset(req.SessionID, resetSession, runErr, acc, engRes)
	return acc.finalize(ctx, result, engRes, runErr)
}

type engineTurnAcc struct {
	sem                                     chan struct{}
	finished, hasMCPBridge                  bool
	ctrl                                    *Controller
	rt                                      *state.Runtime
	store                                   *session.Store
	turnID, sessionID                       string
	model                                   state.ComposerModel
	cb                                      agent.TurnCallbacks
	fileObs                                 *engineFileObserver
	startedAt, firstWordAt                  int64
	stepIdx, lastReplySeq                   int
	thinking, text                          strings.Builder
	toolOrder                               []string
	tools                                   map[string]*engineToolAcc
	pendingSteps                            []*engineStepSnap
	sawAnyText, sawAnyThinking, sawAnyEvent bool
	lastEstimate                            *session.ContextEstimate
}

func (acc *engineTurnAcc) ensureToolLocked(id, name string) *engineToolAcc {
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

func (acc *engineTurnAcc) handleEvent(ctx context.Context, ev EngineTurnEvent) {
	acc.sem <- struct{}{}
	if acc.finished {
		<-acc.sem
		return
	}
	acc.sawAnyEvent = true
	postFn := acc.applyEventLocked(ctx, ev)
	<-acc.sem
	if postFn != nil {
		postFn()
	}
}

func (acc *engineTurnAcc) applyEventLocked(ctx context.Context, ev EngineTurnEvent) func() {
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
			acc.firstWordAt = cmp.Or(acc.firstWordAt, time.Now().UnixMilli())
			acc.text.WriteString(ev.Text)
			acc.sawAnyText = true
			return combinePostFns(stepPost, func() { callIf(acc.cb.OnText, ev.Text) })
		}
	case "tool_use_start", "tool_use_delta", "tool_start", "tool_output_delta", "tool_done":
		return acc.applyToolEventLocked(ctx, ev)
	case "retry":
		n := llm.RetryNotice{
			Track: llm.FailureUpstream, Attempt: ev.Attempt, MaxAttempts: ev.MaxAttempts,
			Infinite: ev.MaxAttempts <= 0, Delay: time.Duration(max(0, ev.RetryAfterMs)) * time.Millisecond, Reason: ev.Text,
		}
		return func() { callIf(acc.cb.OnRetry, n) }
	case "context_estimate":
		if ev.UsedTokens > 0 || ev.WindowTokens > 0 {
			est := mergeEngineContextEstimate(acc.lastEstimate, ev.UsedTokens, ev.WindowTokens)
			acc.lastEstimate = &est
			return func() { callIf(acc.cb.OnContextEstimate, est) }
		}
	case "compaction":
		return acc.applyCompactionEventLocked(ctx, ev)
	case "session_title":
		if title := strings.TrimSpace(ev.Text); title != "" && acc.ctrl != nil {
			ctrl, store, sid := acc.ctrl, acc.store, acc.sessionID
			return func() { ctrl.applyStreamedEngineSessionTitle(ctx, store, sid, title) }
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

func (acc *engineTurnAcc) applyToolEventLocked(ctx context.Context, ev EngineTurnEvent) func() {
	if acc.hasMCPBridge && ev.ToolName != "" {
		ev.ToolName, _ = shellbuiltin.NormalizePlumeMCPToolName(ev.ToolName)
	}
	var tc *engineToolAcc
	inPending := false
	if pending := acc.findPendingToolLocked(ev.ToolCallID); pending != nil {
		tc, inPending = pending, true
		tc.name = cmp.Or(ev.ToolName, tc.name)
	} else {
		tc = acc.ensureToolLocked(ev.ToolCallID, ev.ToolName)
	}
	if len(ev.ToolInput) > 0 {
		tc.input = append(json.RawMessage(nil), ev.ToolInput...)
	}
	id := tc.id
	switch ev.Kind {
	case "tool_use_start":
		name := tc.name
		return combinePostFns(engineSubagentPostFn(acc.rt, acc.sessionID, acc.turnID, ev.Kind, id, name, tc.input, "", false), func() { callIf2(acc.cb.OnToolUseStart, id, name) })
	case "tool_use_delta":
		tc.partial.WriteString(ev.Text)
		if ev.Text != "" {
			return func() { callIf2(acc.cb.OnToolUseDelta, id, ev.Text) }
		}
	case "tool_start":
		if tc.startedAt.IsZero() {
			tc.startedAt = time.Now()
		}
		call := tc.callBlock()
		acc.fileObs.recordToolStartIfNeeded(call)
		return combinePostFns(engineSubagentPostFn(acc.rt, acc.sessionID, acc.turnID, ev.Kind, id, tc.name, tc.input, "", false), func() { callIf(acc.cb.OnToolStart, call) })
	case "tool_output_delta":
		if chunk := cmp.Or(ev.ToolOutput, ev.Text); chunk != "" {
			tc.liveOutput.WriteString(chunk)
			return combinePostFns(engineSubagentPostFn(acc.rt, acc.sessionID, acc.turnID, ev.Kind, id, tc.name, ev.ToolInput, chunk, false), func() { callIf2(acc.cb.OnToolOutputDelta, id, chunk) })
		}
	default: // "tool_done"
		out := cmp.Or(ev.ToolOutput, tc.liveOutput.String())
		var durMs int64
		if !tc.startedAt.IsZero() {
			durMs = max(int64(0), time.Since(tc.startedAt).Milliseconds())
		}
		tr := llm.Content{
			Type: "tool_result", ToolUseID: id, Name: tc.name, Result: out,
			DiffPath: ev.DiffPath, DiffOld: ev.DiffOld, DiffNew: ev.DiffNew, IsError: ev.IsError, DurationMs: durMs,
		}
		if !ev.IsError && out == "" {
			tr.Summary = "ok"
		}
		tc.result = &tr
		acc.fileObs.recordToolResultIfNeeded(tr)
		var flushPost func()
		if inPending {
			flushPost = acc.flushCompletedPendingStepsLocked(ctx)
		}
		call := tc.callBlock()
		subPost := engineSubagentPostFn(acc.rt, acc.sessionID, acc.turnID, "tool_done", id, tc.name, tc.input, out, ev.IsError)
		return combinePostFns(subPost, combinePostFns(flushPost, func() { callIf2(acc.cb.OnToolDone, call, tr) }))
	}
	return nil
}

func (acc *engineTurnAcc) finalize(ctx context.Context, result agent.TurnResult, engRes EngineTurnResult, runErr error) (agent.TurnResult, error) {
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
			acc.firstWordAt = cmp.Or(acc.firstWordAt, time.Now().UnixMilli())
			acc.text.WriteString(engRes.Text)
			fbText = engRes.Text
		}
	}
	llmStop, stopReason, stopErr, finalErr := resolveEngineStopOutcome(ctx, engRes, runErr)
	finalChanges := acc.fileObs.finish(ctx)
	pendingPost, pendingErr := acc.flushAllPendingStepsLocked(ctx)
	usage, lastEst, stepIdx := buildEngineUsage(engRes), acc.lastEstimate, acc.stepIdx
	nowMs := time.Now().UnixMilli()
	replyMsg := llm.Message{
		Role: llm.RoleAssistant, Provider: acc.model.ProviderID, Model: acc.model.ModelID,
		StopReason: llmStop, Usage: usage, StartedAt: acc.startedAt, FinishedAt: nowMs, Timestamp: nowMs,
		FileChanges: finalChanges,
	}
	savedSeq, saveErr := -1, error(nil)
	if acc.hasContentLocked() || finalChanges != nil || (stopReason == session.StopReasonError && stopErr != "") {
		bubbleErr := ""
		if stopReason == session.StopReasonError {
			bubbleErr = stopErr
		}
		snap := acc.takeStepSnapLocked()
		replyMsg, savedSeq, saveErr = acc.persistStepSnapLocked(ctx, snap, llmStop, bubbleErr, usage, finalChanges)
	}
	if saveErr == nil && pendingErr != nil {
		saveErr = pendingErr
	}
	lastSeq := acc.lastReplySeq
	<-acc.sem
	shellbuiltin.FinishEngineSubagents(acc.rt, acc.sessionID, acc.turnID, stopReason != session.StopReasonDone)

	if fbStepPost != nil {
		fbStepPost()
	}
	callIfText(acc.cb.OnThinking, fbThink)
	callIfText(acc.cb.OnText, fbText)
	if pendingPost != nil {
		pendingPost()
	}
	if savedSeq >= 0 {
		callIf2(acc.cb.OnStepSaved, stepIdx, savedSeq)
	}
	if lastEst != nil && acc.store != nil && acc.sessionID != "" {
		// 上下文估算落盘为辅助遥测，失败不覆盖本轮主结果。
		_ = acc.store.UpdateContext(context.WithoutCancel(ctx), acc.sessionID, func(cur *session.ContextRecord) { cp := *lastEst; cur.Estimate = &cp })
	}
	result.Reply, result.ReplySeq, result.Steps = replyMsg, lastSeq, stepIdx+1
	if saveErr != nil && finalErr == nil {
		finalErr, stopReason, stopErr = saveErr, session.StopReasonError, saveErr.Error()
	}
	result.Stop = session.TurnStop{Reason: session.StopReasonDone}
	if stopReason != session.StopReasonDone {
		result.Stop = persistEngineTurnStop(ctx, acc.store, acc.sessionID, stopReason, stopErr)
	}
	return result, finalErr
}
