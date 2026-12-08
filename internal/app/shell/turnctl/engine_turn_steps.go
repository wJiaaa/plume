// engine_turn_steps.go 实现外部插件引擎的步边界状态机、并发未结清步队列与按步 SQLite 持久化。
package turnctl

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type engineToolAcc struct {
	id, name            string
	input               json.RawMessage
	partial, liveOutput strings.Builder
	startedAt           time.Time
	result              *llm.Content
}

func (tc *engineToolAcc) callBlock() llm.Content {
	inp := tc.input
	if len(inp) == 0 && tc.partial.Len() > 0 {
		inp = json.RawMessage(tc.partial.String())
	}
	return llm.Content{Type: "tool_use", ID: tc.id, Name: tc.name, Input: inp}
}

type engineStepSnap struct {
	stepIdx     int
	startedAt   int64
	firstWordAt int64
	finishedAt  int64
	thinking    string
	text        string
	toolOrder   []string
	tools       map[string]*engineToolAcc
}

func (s *engineStepSnap) allToolsDone() bool {
	for _, id := range s.toolOrder {
		if tc := s.tools[id]; tc == nil || tc.result == nil {
			return false
		}
	}
	return true
}

func (acc *engineTurnAcc) hasContentLocked() bool {
	return acc.thinking.Len() > 0 || acc.text.Len() > 0 || len(acc.toolOrder) > 0
}

func (acc *engineTurnAcc) takeStepSnapLocked() *engineStepSnap {
	snap := &engineStepSnap{
		stepIdx:     acc.stepIdx,
		startedAt:   acc.startedAt,
		firstWordAt: acc.firstWordAt,
		finishedAt:  time.Now().UnixMilli(),
		thinking:    acc.thinking.String(),
		text:        acc.text.String(),
		toolOrder:   acc.toolOrder,
		tools:       acc.tools,
	}
	acc.thinking.Reset()
	acc.text.Reset()
	acc.toolOrder, acc.tools, acc.firstWordAt = nil, nil, 0
	return snap
}

// advanceStepLocked 将当前非空步收口并推进到下一步：
// 前序无未结清步且本步工具均已完成时立即落盘并回调 OnStepSaved + OnStepStart；
// 否则先入 FIFO 队列保序并立即发 OnStepStart，确保并发工具场景下正文仍落在工具下方。
func (acc *engineTurnAcc) advanceStepLocked(ctx context.Context) func() {
	if !acc.hasContentLocked() {
		return nil
	}
	snap := acc.takeStepSnapLocked()
	acc.stepIdx++
	acc.startedAt = time.Now().UnixMilli()
	nextStep := acc.stepIdx
	if len(acc.pendingSteps) == 0 && snap.allToolsDone() {
		// 中间步落盘失败不阻断后续流式输出，终态继续写回。
		_, savedSeq, _ := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		return func() {
			if savedSeq >= 0 {
				callIf2(acc.cb.OnStepSaved, snap.stepIdx, savedSeq)
			}
			callIf2(acc.cb.OnStepStart, nextStep, -1)
		}
	}
	acc.pendingSteps = append(acc.pendingSteps, snap)
	return func() {
		callIf2(acc.cb.OnStepStart, nextStep, -1)
	}
}

func (acc *engineTurnAcc) findPendingToolLocked(id string) *engineToolAcc {
	if id == "" {
		return nil
	}
	for _, snap := range acc.pendingSteps {
		if tc, ok := snap.tools[id]; ok {
			return tc
		}
	}
	return nil
}

type savedStepSeq struct {
	stepIdx int
	seq     int
}

func (acc *engineTurnAcc) makeStepSavedPostFn(saved []savedStepSeq) func() {
	if len(saved) == 0 || acc.cb.OnStepSaved == nil {
		return nil
	}
	cb := acc.cb.OnStepSaved
	return func() {
		for _, s := range saved {
			cb(s.stepIdx, s.seq)
		}
	}
}

func (acc *engineTurnAcc) flushCompletedPendingStepsLocked(ctx context.Context) func() {
	var saved []savedStepSeq
	for len(acc.pendingSteps) > 0 && acc.pendingSteps[0].allToolsDone() {
		snap := acc.pendingSteps[0]
		acc.pendingSteps = acc.pendingSteps[1:]
		if _, savedSeq, _ := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil); savedSeq >= 0 {
			saved = append(saved, savedStepSeq{stepIdx: snap.stepIdx, seq: savedSeq})
		}
	}
	return acc.makeStepSavedPostFn(saved)
}

func (acc *engineTurnAcc) flushAllPendingStepsLocked(ctx context.Context) (func(), error) {
	var (
		firstErr error
		saved    []savedStepSeq
	)
	for _, snap := range acc.pendingSteps {
		_, savedSeq, err := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		if savedSeq >= 0 {
			saved = append(saved, savedStepSeq{stepIdx: snap.stepIdx, seq: savedSeq})
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	acc.pendingSteps = nil
	return acc.makeStepSavedPostFn(saved), firstErr
}

// applyCompactionEventLocked 处理外部引擎回合中途发出的自动压缩事件：更新上下文估算、持久化 CompactionRun 并回传回调闭包。
func (acc *engineTurnAcc) applyCompactionEventLocked(ctx context.Context, ev EngineTurnEvent) func() {
	nowMs := time.Now().UnixMilli()
	status := "done"
	errText := ""
	if ev.IsError {
		status = "failed"
		errText = strings.TrimSpace(ev.Text)
	}
	run := session.CompactionRun{
		ID:       fmt.Sprintf("cmp-engine-%d-%d", nowMs, engineTurnSeq.Add(1)),
		At:       nowMs,
		AfterSeq: acc.lastReplySeq,
		Manual:   false,
		Status:   status,
		Via:      "engine",
		Error:    errText,
	}
	var estPtr *session.ContextEstimate
	if ev.UsedTokens > 0 || ev.WindowTokens > 0 {
		est := mergeEngineContextEstimate(acc.lastEstimate, ev.UsedTokens, ev.WindowTokens)
		est.At = nowMs
		est.Compacted = !ev.IsError
		acc.lastEstimate = &est
		cp := est
		estPtr = &cp
	}
	if acc.store != nil && acc.sessionID != "" {
		if err := acc.store.UpdateContext(context.WithoutCancel(ctx), acc.sessionID, func(cur *session.ContextRecord) {
			cur.Runs = append(cur.Runs, run)
			if estPtr != nil {
				if estPtr.WindowTokens == 0 && cur.Estimate != nil && cur.Estimate.WindowTokens > 0 {
					estPtr.WindowTokens = cur.Estimate.WindowTokens
				}
				cp := *estPtr
				cur.Estimate = &cp
			}
		}); err != nil {
			log.Printf("plume: persist mid-turn engine compaction for %q failed: %v", acc.sessionID, err)
		} else if estPtr != nil {
			cp := *estPtr
			acc.lastEstimate = &cp
		}
	}
	return func() {
		if estPtr != nil {
			callIf(acc.cb.OnContextEstimate, *estPtr)
		}
		callIf(acc.cb.OnCompaction, run)
	}
}

func (acc *engineTurnAcc) persistStepSnapLocked(
	ctx context.Context,
	snap *engineStepSnap,
	stopReason, errMsg string,
	usage *llm.Usage,
	fileChanges *llm.FileChangeRef,
) (llm.Message, int, error) {
	nowMs := cmp.Or(snap.finishedAt, time.Now().UnixMilli())
	content := make([]llm.Content, 0, 2+len(snap.toolOrder))
	if snap.thinking != "" {
		content = append(content, llm.Content{Type: "thinking", Thinking: snap.thinking})
	}
	if snap.text != "" {
		content = append(content, llm.Content{Type: "text", Text: snap.text})
	}
	var toolResults []llm.Content
	for _, id := range snap.toolOrder {
		tc := snap.tools[id]
		if tc == nil {
			continue
		}
		content = append(content, tc.callBlock())
		if tc.result != nil {
			toolResults = append(toolResults, *tc.result)
		}
	}
	msg := llm.Message{
		Role: llm.RoleAssistant, Content: content, Provider: acc.model.ProviderID, Model: acc.model.ModelID,
		Usage: usage, StopReason: stopReason, ErrorMessage: errMsg,
		StartedAt: snap.startedAt, FirstWordAt: snap.firstWordAt, FinishedAt: nowMs, Timestamp: nowMs,
		FileChanges: fileChanges,
	}
	if acc.store == nil || acc.sessionID == "" {
		return msg, -1, nil
	}
	saveCtx := context.WithoutCancel(ctx)
	seq, err := acc.store.AppendReturningSeq(saveCtx, acc.sessionID, msg)
	if err != nil {
		return msg, -1, err
	}
	acc.lastReplySeq = seq
	if len(toolResults) > 0 {
		if _, tErr := acc.store.AppendReturningSeq(saveCtx, acc.sessionID, llm.Message{Role: llm.RoleUser, Content: toolResults, Timestamp: nowMs}); tErr != nil {
			return msg, seq, tErr
		}
	}
	return msg, seq, nil
}

func combinePostFns(first, second func()) func() {
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	return func() {
		first()
		second()
	}
}

// acceptSteer 在持有 acc.sem 期间顺序落盘已受理的外部引擎插话消息：
// 若当前步已有输出且存在 OnSteered 回调，先收口旧步再落盘插话并返回回调闭包（OnStepSaved -> OnSteered -> OnStepStart）；
// 否则仅按序落盘用户消息，交由调用方插在流式占位气泡之前。
func (acc *engineTurnAcc) acceptSteer(ctx context.Context, store *session.Store, sessionID string, item session.QueueItem) (handled bool, userSeq int, postFn func()) {
	acc.sem <- struct{}{}
	if !acc.finished && acc.hasContentLocked() && acc.cb.OnSteered != nil {
		snap := acc.takeStepSnapLocked()
		acc.stepIdx++
		acc.startedAt = time.Now().UnixMilli()
		nextStep := acc.stepIdx
		savedSeq := -1
		if len(acc.pendingSteps) == 0 && snap.allToolsDone() {
			_, savedSeq, _ = acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		} else {
			acc.pendingSteps = append(acc.pendingSteps, snap)
		}
		userSeq = persistSteeredEngineUserMessage(ctx, store, sessionID, item)
		<-acc.sem
		onStepSaved, onSteered, onStepStart := acc.cb.OnStepSaved, acc.cb.OnSteered, acc.cb.OnStepStart
		return true, userSeq, func() {
			if savedSeq >= 0 {
				callIf2(onStepSaved, snap.stepIdx, savedSeq)
			}
			onSteered(item, userSeq)
			callIf2(onStepStart, nextStep, -1)
		}
	}
	userSeq = persistSteeredEngineUserMessage(ctx, store, sessionID, item)
	<-acc.sem
	return false, userSeq, nil
}

func persistSteeredEngineUserMessage(ctx context.Context, store *session.Store, sessionID string, item session.QueueItem) int {
	if store == nil || sessionID == "" {
		return -1
	}
	msg := llm.Message{
		Role:        llm.RoleUser,
		Content:     []llm.Content{{Type: "text", Text: item.Text}},
		DisplayText: item.DisplayText,
		Timestamp:   time.Now().UnixMilli(),
		Steered:     true,
	}
	seq, err := store.AppendReturningSeq(context.WithoutCancel(ctx), sessionID, msg)
	if err != nil {
		log.Printf("plume: persist steered engine message for %q failed: %v", sessionID, err)
		return -1
	}
	return seq
}

const engineLifecycleActionTimeout = 5 * time.Second

// HandleEngineSessionTruncated 在会话截断后优先调用外部引擎原生 revert 保留前序上下文，失败或归零时退回 MarkEngineSessionReset。
func (t *Controller) HandleEngineSessionTruncated(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	if !t.tryEngineLifecycleAction(cmp.Or(ctx, context.Background()), sid, "", "revert") {
		t.MarkEngineSessionReset(ctx, sid)
	}
}

// HandleEngineSessionForked 在会话分叉后尽力通知外部引擎执行原生 fork，失败时静默留待首轮 Briefing 交接。
func (t *Controller) HandleEngineSessionForked(ctx context.Context, sourceSessionID, forkedSessionID string) {
	srcID, dstID := strings.TrimSpace(sourceSessionID), strings.TrimSpace(forkedSessionID)
	if t == nil || srcID == "" || dstID == "" {
		return
	}
	t.tryEngineLifecycleAction(cmp.Or(ctx, context.Background()), dstID, srcID, "fork")
}

func (t *Controller) tryEngineLifecycleAction(ctx context.Context, targetSessionID, sourceSessionID, action string) bool {
	if t.EngineRunner == nil || t.App == nil || t.App.RT == nil || t.App.RT.Store == nil {
		return false
	}
	store := t.App.RT.Store
	sum, err := store.Get(ctx, targetSessionID)
	if err != nil {
		return false
	}
	msgs, err := store.Messages(ctx, targetSessionID)
	if err != nil {
		return false
	}
	pluginID, engineID, keepTurns, ok := resolveEngineLifecycleTarget(t.EngineRunner, msgs)
	if !ok || keepTurns <= 0 {
		return false
	}
	timeout := engineLifecycleActionTimeout
	if action == "fork" {
		timeout = 2 * time.Second
	}
	actCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req := EngineTurnRequest{
		TurnID:    fmt.Sprintf("eng-%s-%s-%d", action, targetSessionID, engineTurnSeq.Add(1)),
		SessionID: targetSessionID, EngineID: engineID, CWD: strings.TrimSpace(sum.CWD),
		Action: action, KeepTurns: keepTurns, SourceSessionID: sourceSessionID,
	}
	res, runErr := runEngineActionTurn(actCtx, t.EngineRunner, pluginID, req, action, false, nil)
	if runErr != nil || res.StopReason != "done" {
		if runErr != nil {
			log.Printf("plume: engine %s action for %q fell back: %v", action, targetSessionID, runErr)
		}
		return false
	}
	return true
}

func engineSubagentPostFn(rt *state.Runtime, sessionID, turnID, kind, callID, name string, input json.RawMessage, out string, isErr bool) func() {
	if rt == nil || name != "subagent" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	ev := shellbuiltin.EngineSubagentEvent{
		SessionID: sessionID, TurnID: turnID, Kind: kind, ToolCallID: callID,
		ToolInput: append(json.RawMessage(nil), input...), ToolOutput: out, IsError: isErr,
	}
	return func() { shellbuiltin.ReportEngineSubagentEvent(rt, ev) }
}
