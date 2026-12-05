// observe.go 管理 Agent 运行期后台任务/唤醒/诊断组件挂载、顶层工具过滤与脱敏诊断轨迹上报。
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/redact"
)

const maxDiagSnippetRunes = 4096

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
	obs := a.Observer()
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = "background delivery"
	}
	obs.RecordObservation(diagnostics.Observation{
		SessionID: sessionID,
		At:        time.Now().UnixMilli(),
		Source:    diagnostics.SourceNotice,
		Status:    diagnostics.StatusDone,
		Summary:   redact.Text(clipDiagText(sum, 240)),
		Detail:    redact.Text(clipDiagText(detail, maxDiagSnippetRunes)),
		CallID:    strings.TrimSpace(jobID),
	})
}

type turnTraceState struct {
	sessionID  string
	turnID     string
	turnNo     int
	isTopLevel bool
	startedAt  int64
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
			Input: redact.Text(clipDiagText(req.Text, maxDiagSnippetRunes)),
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

func (a *Agent) observeModelStep(turn turnTraceState, step int, startedAt int64, req TurnRequest, prepared preparedStepContext, reply llm.Message, modelErr, ctxErr error) {
	obs := a.Observer()
	if obs == nil || strings.TrimSpace(turn.sessionID) == "" {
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
	// 仅落轻量元数据摘要，绝不含原始大请求体与完整工具表定义。
	summary := fmt.Sprintf("request step %d (%d msgs, %d tools) -> %s",
		step+1, len(prepared.Messages), len(prepared.Tools), string(reply.StopReason))
	obs.RecordObservation(diagnostics.Observation{
		SessionID: turn.sessionID, At: finishedAt, Source: diagnostics.SourceRequest, Status: status,
		Turn: turn.turnNo, Summary: redact.Text(summary), Detail: detail,
		RequestID: fmt.Sprintf("%s-s%d", turn.turnID, step+1), Provider: provider, Model: modelID,
		StartedAt: startedAt, FinishedAt: finishedAt, DurationMs: max(int64(0), finishedAt-startedAt), Usage: usageSnap,
	})
}

func (a *Agent) observeToolStart(tc *ToolContext, call llm.Content, start time.Time) {
	obs := a.Observer()
	if obs == nil || tc == nil || strings.TrimSpace(tc.SessionID) == "" {
		return
	}
	obs.RecordObservation(diagnostics.Observation{
		SessionID: tc.SessionID, At: start.UnixMilli(), Source: diagnostics.SourceToolCall,
		Status: diagnostics.StatusRunning, Summary: redact.Text("tool " + call.Name),
		Input:    redact.Text(clipDiagText(string(call.Input), maxDiagSnippetRunes)),
		ToolName: call.Name, CallID: call.ID, StartedAt: start.UnixMilli(),
	})
}

func (a *Agent) observeToolDone(tc *ToolContext, call, res llm.Content, start time.Time) {
	obs := a.Observer()
	if obs == nil || tc == nil || strings.TrimSpace(tc.SessionID) == "" {
		return
	}
	fin := time.Now().UnixMilli()
	status := diagnostics.StatusDone
	switch res.Status {
	case "stopped":
		status = diagnostics.StatusInterrupted
	case "denied":
		status = diagnostics.StatusCancelled
	default:
		if res.IsError {
			status = diagnostics.StatusError
		}
	}
	summary := strings.TrimSpace(res.Summary)
	if summary == "" {
		summary = fmt.Sprintf("%s %s", call.Name, status)
	}
	obs.RecordObservation(diagnostics.Observation{
		SessionID: tc.SessionID, At: fin, Source: diagnostics.SourceToolResult, Status: status,
		Summary:  redact.Text(clipDiagText(summary, 240)),
		Input:    redact.Text(clipDiagText(string(call.Input), maxDiagSnippetRunes)),
		Output:   redact.Text(clipDiagText(res.Result, maxDiagSnippetRunes)),
		ToolName: call.Name, CallID: call.ID, StartedAt: start.UnixMilli(), FinishedAt: fin, DurationMs: res.DurationMs,
	})
}

func observeApproval(tc *ToolContext, req ApprovalRequest, granted bool, err error) {
	if tc == nil || tc.observer == nil || strings.TrimSpace(tc.SessionID) == "" {
		return
	}
	status, outcome := diagnostics.StatusDone, "approved"
	if err != nil {
		status, outcome = diagnostics.StatusInterrupted, "error: "+err.Error()
	} else if !granted {
		status, outcome = diagnostics.StatusCancelled, "denied"
	}
	tc.observer.RecordObservation(diagnostics.Observation{
		SessionID: tc.SessionID, At: time.Now().UnixMilli(), Source: diagnostics.SourceApproval, Status: status,
		Summary: redact.Text(fmt.Sprintf("approval %s: %s", req.ToolName, outcome)),
		Detail:  redact.Text(clipDiagText(req.Summary, 400)), ToolName: req.ToolName, CallID: req.CallID,
	})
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
		Detail: redact.Text(clipDiagText(errMsg, maxDiagSnippetRunes)),
	})
}

func isBackgroundDeliveryPayload(text string) bool {
	return strings.Contains(text, "<background_job ") ||
		strings.Contains(text, "<background_monitor ") ||
		strings.Contains(text, "<scheduled_wakeup ")
}

func clipDiagText(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes]) + "…"
}

func newTurnID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "turn-" + hex.EncodeToString(b[:])
}
