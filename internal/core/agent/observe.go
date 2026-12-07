// observe.go 管理 Agent 运行期后台任务/唤醒/诊断组件挂载、顶层工具过滤与脱敏诊断轨迹上报。
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/redact"
)

// TurnLifecycle 由扩展层注入，承载每轮动态工具过滤、上下文绑定、记忆令牌列表与 9 事件生命周期钩子。
type TurnLifecycle struct {
	FilterTools      func(defs []llm.ToolDefinition, metas []prompt.ToolMeta, sessionID, cwd string) ([]llm.ToolDefinition, []prompt.ToolMeta)
	PrepareModelCtx  func(ctx context.Context, sessionID string) context.Context
	MemoryFiles      func(sessionID, cwd string) []session.MemoryFileToken
	OnSessionStart   func(ctx context.Context, sessionID, cwd, permMode string, resumed bool)
	BeforeUserPrompt func(ctx context.Context, sessionID, turnID, cwd, permMode, text string) (blocked bool, reason string)
	OnStop           func(ctx context.Context, sessionID, turnID, cwd, permMode string) (shouldContinue bool, note string)
	OnStopFailure    func(ctx context.Context, sessionID, turnID, cwd, permMode, reason string)
	OnCompacted      func(sessionID string)
	OnStepRetry      func(sessionID string)
}

type runtimeHandles struct {
	bgJobs      *bgjobs.Manager
	wakeups     *wakeups.Manager
	diagnostics *diagnostics.Store
	observer    diagnostics.Observer
	lifecycle   TurnLifecycle
}

// SetTurnLifecycle 注入扩展层每轮动态工具过滤与生命周期回调。
func (a *Agent) SetTurnLifecycle(lc TurnLifecycle) {
	a.alwaysMu.Lock()
	a.rt.lifecycle = lc
	a.alwaysMu.Unlock()
}

func (a *Agent) turnLifecycle() TurnLifecycle {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	return a.rt.lifecycle
}

// SetFileChangesManager 注入全局文件变更锁与私有快照管理器。
func (a *Agent) SetFileChangesManager(mgr *filechanges.Manager) {
	a.alwaysMu.Lock()
	a.fileChanges = mgr
	a.alwaysMu.Unlock()
}

// FileChangesManager 返回当前挂载的文件变更管理器。
func (a *Agent) FileChangesManager() *filechanges.Manager {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	return a.fileChanges
}

// SetBgJobs 注入会话后台任务与 monitor 管理器。
func (a *Agent) SetBgJobs(mgr *bgjobs.Manager) {
	a.alwaysMu.Lock()
	a.rt.bgJobs = mgr
	a.alwaysMu.Unlock()
}

// BgJobs 返回当前挂载的后台任务管理器。
func (a *Agent) BgJobs() *bgjobs.Manager {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	return a.rt.bgJobs
}

// SetWakeups 注入会话内唤醒与定时轮询管理器。
func (a *Agent) SetWakeups(mgr *wakeups.Manager) {
	a.alwaysMu.Lock()
	a.rt.wakeups = mgr
	a.alwaysMu.Unlock()
}

// Wakeups 返回当前挂载的唤醒与定时轮询管理器。
func (a *Agent) Wakeups() *wakeups.Manager {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	return a.rt.wakeups
}

// SetDiagnostics 注入脱敏诊断轨迹库；若尚未显式设置自定义 Observer，同步以其作为默认观察器。
func (a *Agent) SetDiagnostics(store *diagnostics.Store) {
	a.alwaysMu.Lock()
	a.rt.diagnostics = store
	if a.rt.observer == nil && store != nil {
		a.rt.observer = store
	}
	a.alwaysMu.Unlock()
}

// Diagnostics 返回当前挂载的脱敏诊断轨迹库。
func (a *Agent) Diagnostics() *diagnostics.Store {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	return a.rt.diagnostics
}

// SetObserver 注入自定义诊断观察器（传 nil 则恢复回退至 Diagnostics）。
func (a *Agent) SetObserver(obs diagnostics.Observer) {
	a.alwaysMu.Lock()
	a.rt.observer = obs
	a.alwaysMu.Unlock()
}

// Observer 返回当前生效的诊断观察器（优先显式 Observer，否则回退 Diagnostics）。
func (a *Agent) Observer() diagnostics.Observer {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	if a.rt.observer != nil {
		return a.rt.observer
	}
	if a.rt.diagnostics != nil {
		return a.rt.diagnostics
	}
	return nil
}

// RecordBackgroundDelivery 将后台命令完工、monitor 批次或定时唤醒送达事件脱敏记入诊断轨迹。
func (a *Agent) RecordBackgroundDelivery(sessionID, jobID, summary, detail string) {
	diagnostics.RecordNotice(a.Observer(), sessionID, jobID, summary, detail)
}

type turnTraceState struct {
	sessionID  string
	turnID     string
	turnNo     int
	isTopLevel bool
	startedAt  int64
	lastSystem string
}

func (a *Agent) isTopLevelSession(ctx context.Context, req TurnRequest) bool {
	if req.Prompt.IsSubsession || req.Prompt.IsSidechat {
		return false
	}
	if a.store != nil && strings.TrimSpace(req.SessionID) != "" {
		if sum, err := a.store.Get(ctx, req.SessionID); err == nil {
			kind := strings.ToLower(strings.TrimSpace(sum.Kind))
			if sum.IsSubsession() || kind == "sidechat" {
				return false
			}
		}
	}
	return true
}

func (a *Agent) beginTurnObservation(ctx context.Context, req *TurnRequest) turnTraceState {
	req.TurnID = ensureTurnID(req.TurnID)
	turnNo := 1
	if a.store != nil && req.SessionID != "" {
		if msgs, err := a.store.Messages(ctx, req.SessionID); err == nil {
			n := 0
			for _, m := range msgs {
				if m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic {
					n++
				}
			}
			if n > 0 {
				turnNo = n
			}
		}
	}
	st := turnTraceState{
		sessionID: req.SessionID, turnID: req.TurnID, turnNo: turnNo,
		isTopLevel: a.isTopLevelSession(ctx, *req), startedAt: time.Now().UnixMilli(),
	}
	obs := a.Observer()
	if obs == nil || strings.TrimSpace(req.SessionID) == "" {
		return st
	}
	summary := "turn start"
	if req.Continue {
		summary = "turn continue"
	}
	obs.RecordObservation(diagnostics.Observation{
		SessionID: req.SessionID, At: st.startedAt, Source: diagnostics.SourceLifecycle,
		Status: diagnostics.StatusRunning, Turn: turnNo, Summary: summary,
		Detail: redact.Text("turnId=" + req.TurnID), StartedAt: st.startedAt,
	})
	if !req.Continue && strings.TrimSpace(req.Text) != "" {
		src, sum := diagnostics.SourceUser, "user message"
		if isBackgroundDeliveryPayload(req.Text) {
			src, sum = diagnostics.SourceNotice, "background delivery"
		}
		obs.RecordObservation(diagnostics.Observation{
			SessionID: req.SessionID, At: st.startedAt, Source: src,
			Status: diagnostics.StatusDone, Turn: turnNo, Summary: sum,
			Input: redact.Text(diagnostics.ClipText(req.Text, diagnostics.MaxSnippetRunes)),
		})
	}
	return st
}

func (a *Agent) populateRuntimeToolContext(tc *ToolContext, req *TurnRequest, isTopLevel bool) {
	a.alwaysMu.Lock()
	tc.Scratch = a.scratchMgr
	tc.BgJobs = a.rt.bgJobs
	tc.Wakeups = a.rt.wakeups
	tc.Diagnostics = a.rt.diagnostics
	tc.observer = a.rt.observer
	if tc.observer == nil && a.rt.diagnostics != nil {
		tc.observer = a.rt.diagnostics
	}
	a.alwaysMu.Unlock()

	tc.TurnID = req.TurnID
	tc.IsTopLevel = isTopLevel
	if a.registry != nil {
		reg := a.registry
		tc.HasTool = func(name string) bool {
			t, ok := reg.LookupFor(tc.SessionID, name, tc.toolFilter)
			if !ok {
				return false
			}
			if !isTopLevel {
				if tl, isTL := t.(TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
					return false
				}
			}
			return true
		}
	}
}

func (a *Agent) wrapStepCallbacks(turn turnTraceState, step int, cb TurnCallbacks) TurnCallbacks {
	if a.Observer() == nil || strings.TrimSpace(turn.sessionID) == "" {
		return cb
	}
	wrapped := cb
	origOnRetry := cb.OnRetry
	wrapped.OnRetry = func(n llm.RetryNotice) {
		a.observeRetry(turn, step, n)
		if origOnRetry != nil {
			origOnRetry(n)
		}
	}
	return wrapped
}

func (a *Agent) observeRetry(turn turnTraceState, step int, n llm.RetryNotice) {
	reqID := fmt.Sprintf("%s-s%d", turn.turnID, step+1)
	diagnostics.RecordRetry(
		a.Observer(), turn.sessionID, turn.turnNo, time.Now().UnixMilli(),
		reqID, string(n.Track), n.Attempt, n.MaxAttempts, n.Infinite, n.Delay.Milliseconds(), n.Reason, n.Detail,
	)
}

func (a *Agent) observeCompaction(ev compaction.ProgressEvent) {
	diagnostics.RecordCompaction(
		a.Observer(), ev.SessionID, time.Now().UnixMilli(),
		string(ev.Stage), ev.Via, ev.Reason, ev.Error, ev.Manual, ev.BeforeMsgs, ev.AfterMsgs,
	)
}

func (a *Agent) observeModelStep(turn *turnTraceState, step int, startedAt int64, req TurnRequest, prepared preparedStepContext, reply llm.Message, modelErr, ctxErr error) {
	obs := a.Observer()
	if obs == nil || turn == nil || strings.TrimSpace(turn.sessionID) == "" {
		return
	}
	finishedAt := reply.FinishedAt
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	status, detail := diagnostics.StatusDone, ""
	if ctxErr != nil && modelErr == nil {
		status, detail = diagnostics.StatusInterrupted, redact.Text(ctxErr.Error())
	} else if modelErr != nil {
		status, detail = diagnostics.StatusError, redact.Text(modelErr.Error())
	}
	provider, modelID := strings.TrimSpace(reply.Provider), strings.TrimSpace(reply.Model)
	if provider == "" {
		provider = strings.TrimSpace(req.ProviderID)
	}
	if modelID == "" {
		modelID = strings.TrimSpace(req.ModelID)
	}
	var usageSnap *diagnostics.UsageSnapshot
	if reply.Usage != nil {
		cost, _ := computeSpendCost(*reply.Usage, req.Pricing)
		usageSnap = &diagnostics.UsageSnapshot{
			Input: max(0, reply.Usage.Input), Output: max(0, reply.Usage.Output),
			CacheRead: max(0, reply.Usage.CacheRead), CacheWrite: max(0, reply.Usage.CacheWrite), CostUSD: cost,
		}
	}
	reqID := fmt.Sprintf("%s-s%d", turn.turnID, step+1)
	if strings.TrimSpace(prepared.System) != "" && prepared.System != turn.lastSystem {
		turn.lastSystem = prepared.System
		diagnostics.RecordSystem(obs, turn.sessionID, turn.turnNo, startedAt, reqID, prepared.System, len(prepared.Sections))
	}
	msgAnys := make([]any, len(prepared.Messages))
	for i := range prepared.Messages {
		msgAnys[i] = prepared.Messages[i]
	}
	summary := fmt.Sprintf("request step %d (%d msgs, %d tools) -> %s",
		step+1, len(prepared.Messages), len(prepared.Tools), string(reply.StopReason))
	obsEntry := diagnostics.Observation{
		SessionID: turn.sessionID, At: finishedAt, Source: diagnostics.SourceRequest, Status: status,
		Turn: turn.turnNo, Summary: redact.Text(summary), Detail: detail,
		RequestID: reqID, Provider: provider, Model: modelID,
		StartedAt: startedAt, FinishedAt: finishedAt, DurationMs: max(int64(0), finishedAt-startedAt), Usage: usageSnap,
	}
	obs.RecordRequest(obsEntry, prepared.System, prepared.Tools, msgAnys)
	if thinking := replyThinkingText(reply); thinking != "" {
		diagnostics.RecordThinking(obs, turn.sessionID, turn.turnNo, startedAt, finishedAt, reqID, provider, modelID, thinking)
	}
	diagnostics.RecordAssistant(obs, turn.sessionID, turn.turnNo, startedAt, finishedAt, reqID, provider, modelID, string(reply.StopReason), reply.Text(), status, detail)
}

func replyThinkingText(reply llm.Message) string {
	var parts []string
	for _, c := range reply.Content {
		if c.Type == "thinking" && strings.TrimSpace(c.Thinking) != "" {
			parts = append(parts, c.Thinking)
		}
	}
	return strings.Join(parts, "\n")
}

func (a *Agent) observeToolStart(tc *ToolContext, call llm.Content, start time.Time) {
	if tc == nil {
		return
	}
	diagnostics.RecordToolCall(a.Observer(), tc.SessionID, call.Name, call.ID, string(call.Input), start.UnixMilli())
}

func (a *Agent) observeToolDone(tc *ToolContext, call, res llm.Content, start time.Time) {
	if tc == nil {
		return
	}
	diagnostics.RecordToolResult(a.Observer(), tc.SessionID, call.Name, call.ID, res.Status, res.IsError, res.Summary, string(call.Input), res.Result, start.UnixMilli(), res.DurationMs)
}

func observeApproval(tc *ToolContext, req ApprovalRequest, granted bool, err error) {
	if tc == nil {
		return
	}
	diagnostics.RecordApproval(tc.observer, tc.SessionID, req.ToolName, req.CallID, req.Summary, granted, err)
}

func (a *Agent) observeTurnEnd(sessionID string, reason session.TurnStopReason, errMsg string) {
	obs := a.Observer()
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	status := diagnostics.StatusDone
	switch reason {
	case session.StopReasonError, session.StopReasonStalled, session.StopReasonMaxTurns:
		status = diagnostics.StatusError
	case session.StopReasonAborted:
		status = diagnostics.StatusInterrupted
	}
	obs.RecordObservation(diagnostics.Observation{
		SessionID: sessionID, At: time.Now().UnixMilli(), Source: diagnostics.SourceLifecycle,
		Status: status, Summary: redact.Text("turn end: " + string(reason)),
		Detail: redact.Text(diagnostics.ClipText(errMsg, diagnostics.MaxSnippetRunes)),
	})
}

func isBackgroundDeliveryPayload(text string) bool {
	return strings.Contains(text, "<background_job ") ||
		strings.Contains(text, "<background_monitor ") ||
		strings.Contains(text, "<scheduled_wakeup ")
}

func newTurnID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "turn-" + hex.EncodeToString(b[:])
}

// ExecuteExternalTool 复用原生单工具管线执行外部引擎调用（含 BeforeTool、参数校验、只读门控与 AfterTool）。
func (a *Agent) ExecuteExternalTool(ctx context.Context, tc *ToolContext, name string, argsRaw json.RawMessage) ToolOutput {
	if a == nil || a.registry == nil {
		return ToolOutput{Content: fmt.Sprintf("未注册的工具：%s", name), IsError: true}
	}
	call := llm.Content{Type: "tool_use", Name: name, Input: argsRaw}
	if tc != nil {
		call.ID = tc.CallID
	}
	return a.runSingleTool(ctx, tc, call, a.registry.enabledHooks())
}
