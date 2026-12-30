// turn_steps.go 实现外部引擎步边界状态机、未结清步保序、中断 tool_use 合成 interrupted tool_result 与配对原子落盘。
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

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type engineToolAcc struct {
	id, name            string
	isPlumeMCP          bool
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
	return llm.Content{Type: "tool_use", ID: tc.id, Name: tc.name, Input: sanitizeToolInputJSON(inp)}
}

func sanitizeToolInputJSON(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	if json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	wrapped, err := json.Marshal(map[string]string{"_raw": trimmed})
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(wrapped)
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

func (acc *TurnAcc) hasContentLocked() bool {
	return acc.thinking.Len() > 0 || acc.text.Len() > 0 || len(acc.toolOrder) > 0
}

func (acc *TurnAcc) takeStepSnapLocked() *engineStepSnap {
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

func (acc *TurnAcc) recordStepSaveErrLocked(stepIdx int, err error) {
	if err == nil {
		return
	}
	log.Printf("plume: engine persist step %d (session=%q) failed: %v", stepIdx, acc.sessionID, err)
	if acc.firstStepSaveErr == nil {
		acc.firstStepSaveErr = fmt.Errorf("persist engine step %d: %w", stepIdx, err)
	}
}

func (acc *TurnAcc) advanceStepLocked(ctx context.Context) func() {
	if !acc.hasContentLocked() {
		return nil
	}
	snap := acc.takeStepSnapLocked()
	acc.stepIdx++
	acc.startedAt = time.Now().UnixMilli()
	nextStep := acc.stepIdx
	if len(acc.pendingSteps) == 0 && snap.allToolsDone() {
		// 中间步落盘失败不阻断后续流式输出，但记日志并保留首错，确保 Finalize 上报失败而非静默 done。
		_, savedSeq, err := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		acc.recordStepSaveErrLocked(snap.stepIdx, err)
		telPost := acc.stepTelemetryPostFn(snap, llm.StopToolUse, telemetry.StatusDone, "", nil, savedSeq)
		return combinePostFns(telPost, func() {
			if savedSeq >= 0 && acc.cb.OnStepSaved != nil {
				acc.cb.OnStepSaved(snap.stepIdx, savedSeq, nil)
			}
			callIf2(acc.cb.OnStepStart, nextStep, -1)
		})
	}
	acc.pendingSteps = append(acc.pendingSteps, snap)
	telPost := acc.stepTelemetryPostFn(snap, llm.StopToolUse, telemetry.StatusDone, "", nil, -1)
	return combinePostFns(telPost, func() {
		callIf2(acc.cb.OnStepStart, nextStep, -1)
	})
}

func (acc *TurnAcc) findPendingToolLocked(id string) *engineToolAcc {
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

func (acc *TurnAcc) findToolAnyStepLocked(id string) *engineToolAcc {
	if id == "" {
		return nil
	}
	if tc, ok := acc.tools[id]; ok {
		return tc
	}
	return acc.findPendingToolLocked(id)
}

// reconcileToolCallIDLocked 在 mcpbridge HTTP 抢先于外部引擎 tool_start 到达时，
// 将外部引擎侧临时 CallID 原子对齐至宿主执行时实际传给插件的 HostCallID，保证落盘与卡片挂载单身份一致。
func (acc *TurnAcc) reconcileToolCallIDLocked(tc *engineToolAcc, inPending bool, newID string) (oldID string, changed bool) {
	if tc == nil || newID == "" || tc.id == newID {
		return "", false
	}
	oldID = tc.id
	if acc.toolCallIDAliases == nil {
		acc.toolCallIDAliases = map[string]string{}
	}
	acc.toolCallIDAliases[oldID] = newID
	tc.id = newID
	if !inPending {
		if cur, ok := acc.tools[oldID]; ok && cur == tc {
			delete(acc.tools, oldID)
			acc.tools[newID] = tc
		}
		for i, id := range acc.toolOrder {
			if id == oldID {
				acc.toolOrder[i] = newID
				break
			}
		}
		return oldID, true
	}
	for _, snap := range acc.pendingSteps {
		if cur, ok := snap.tools[oldID]; ok && cur == tc {
			delete(snap.tools, oldID)
			snap.tools[newID] = tc
			for i, id := range snap.toolOrder {
				if id == oldID {
					snap.toolOrder[i] = newID
					break
				}
			}
			break
		}
	}
	return oldID, true
}

type savedStepSeq struct {
	stepIdx int
	seq     int
}

func (acc *TurnAcc) makeStepSavedPostFn(saved []savedStepSeq) func() {
	if len(saved) == 0 || acc.cb.OnStepSaved == nil {
		return nil
	}
	cb := acc.cb.OnStepSaved
	return func() {
		for _, s := range saved {
			cb(s.stepIdx, s.seq, nil)
		}
	}
}

func (acc *TurnAcc) flushCompletedPendingStepsLocked(ctx context.Context) func() {
	var saved []savedStepSeq
	for len(acc.pendingSteps) > 0 && acc.pendingSteps[0].allToolsDone() {
		snap := acc.pendingSteps[0]
		acc.pendingSteps = acc.pendingSteps[1:]
		_, savedSeq, err := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		acc.recordStepSaveErrLocked(snap.stepIdx, err)
		if savedSeq >= 0 {
			saved = append(saved, savedStepSeq{stepIdx: snap.stepIdx, seq: savedSeq})
		}
	}
	return acc.makeStepSavedPostFn(saved)
}

func (acc *TurnAcc) flushAllPendingStepsLocked(ctx context.Context) func() {
	var saved []savedStepSeq
	for _, snap := range acc.pendingSteps {
		_, savedSeq, err := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
		acc.recordStepSaveErrLocked(snap.stepIdx, err)
		if savedSeq >= 0 {
			saved = append(saved, savedStepSeq{stepIdx: snap.stepIdx, seq: savedSeq})
		}
	}
	acc.pendingSteps = nil
	return acc.makeStepSavedPostFn(saved)
}

func (acc *TurnAcc) applyCompactionEventLocked(ctx context.Context, ev pluginapi.EngineTurnEvent) func() {
	nowMs := time.Now().UnixMilli()
	status, errText := "done", ""
	if ev.IsError {
		status, errText = "failed", strings.TrimSpace(ev.Text)
	}
	run := session.CompactionRun{
		ID:       fmt.Sprintf("cmp-engine-%d-%d", nowMs, turnSeq.Add(1)),
		At:       nowMs,
		AfterSeq: acc.lastReplySeq,
		Manual:   false,
		Status:   status,
		Via:      "engine",
		Error:    errText,
	}
	var estPtr *session.ContextEstimate
	if ev.UsedTokens > 0 || ev.WindowTokens > 0 {
		est := MergeContextEstimate(acc.lastEstimate, ev.UsedTokens, ev.WindowTokens)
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
	compPost := acc.compactionTelemetryPostFn(nowMs, status, errText)
	return combinePostFns(compPost, func() {
		if estPtr != nil {
			callIf(acc.cb.OnContextEstimate, *estPtr)
		}
		callIf(acc.cb.OnCompaction, run)
	})
}

// persistStepSnapLocked 对任意中断未完成的 tool_use 自动补齐合成 interrupted tool_result，
// 并将 Assistant(tool_use) + User(tool_result) + 执行 AgentID 通过单 SQLite 事务 AppendRecords 原子配对落盘。
func (acc *TurnAcc) persistStepSnapLocked(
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
			continue
		}
		// 中断未完成的 tool_use 自动补齐合成 interrupted tool_result，保证历史 1:1 配对不断裂。
		toolResults = append(toolResults, llm.Content{
			Type:      "tool_result",
			ToolUseID: tc.id,
			Name:      tc.name,
			Result:    "Tool execution was interrupted.",
			IsError:   true,
			Status:    "stopped",
			Summary:   "interrupted",
		})
	}
	msg := llm.Message{
		Role: llm.RoleAssistant, Content: content, Provider: acc.agentID, Model: acc.model.ModelID,
		Usage: usage, StopReason: stopReason, ErrorMessage: errMsg,
		StartedAt: snap.startedAt, FirstWordAt: snap.firstWordAt, FinishedAt: nowMs, Timestamp: nowMs,
		FileChanges: fileChanges,
	}
	if acc.store == nil || acc.sessionID == "" {
		return msg, -1, nil
	}
	saveCtx := context.WithoutCancel(ctx)
	var interactionCard *session.RecordInteractionCard
	if len(toolResults) == 0 && acc.allowChoices && errMsg == "" && stopReason == llm.StopDone {
		if tail := workflow.ResolveReplyTail(msg.Text()); tail.Choices != nil {
			cardID := workflow.BuildChoiceCardIDForStep(acc.sessionID, fmt.Sprintf("%s:s%d", acc.turnID, acc.stepIdx))
			interactionCard = workflow.NewInteractionCard(cardID, *tail.Choices)
		}
	}
	assistantRec := session.Record{
		Message:         msg,
		FromPlugin:      acc.agentID,
		InteractionCard: interactionCard,
	}
	if len(toolResults) == 0 {
		seq, err := acc.store.AppendRecord(saveCtx, acc.sessionID, assistantRec)
		if err != nil {
			return msg, -1, err
		}
		acc.lastReplySeq = seq
		acc.lastCommittedSeq = seq
		acc.lastInteractionCard = interactionCard
		return msg, seq, nil
	}
	toolRec := session.Record{
		Message:    llm.Message{Role: llm.RoleUser, Content: toolResults, Timestamp: nowMs},
		FromPlugin: acc.agentID,
	}
	seq, err := acc.store.AppendRecords(saveCtx, acc.sessionID, []session.Record{assistantRec, toolRec})
	if err != nil {
		return msg, -1, err
	}
	acc.lastReplySeq = seq
	// 因为 AppendRecords 原子写入了 assistant 与 tool_result 两条记录，所以最新落盘锚点位于 tool_result（seq+1），避免补存拆散工具配对。
	acc.lastCommittedSeq = seq + 1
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

// AcceptSteerResult 区分外部引擎插话的步骤拆分、本地落盘序号、补存锚点与写入错误。
type AcceptSteerResult struct {
	Handled        bool
	UserSeq        int
	AnchorAfterSeq int
	PersistErr     error
	PostFn         func()
}

func (acc *TurnAcc) resolveAnchorSeqLocked(ctx context.Context, store *session.Store, sessionID string) int {
	if acc.lastCommittedSeq >= 0 {
		return acc.lastCommittedSeq
	}
	targetStore := store
	if targetStore == nil {
		targetStore = acc.store
	}
	targetSID := cmp.Or(sessionID, acc.sessionID)
	if targetStore != nil && targetSID != "" {
		if latest, err := targetStore.LatestRecordSeq(context.WithoutCancel(ctx), targetSID); err == nil {
			return latest
		}
	}
	return -1
}

// AcceptSteer 在持有 acc.sem 期间顺序落盘已受理的外部引擎插话消息，分别报告步骤拆分、本地保存结果与原位补存锚点。
func (acc *TurnAcc) AcceptSteer(ctx context.Context, store *session.Store, sessionID string, item session.QueueItem) AcceptSteerResult {
	acc.sem <- struct{}{}
	if !acc.finished && acc.hasContentLocked() && acc.cb.OnSteered != nil {
		snap := acc.takeStepSnapLocked()
		acc.stepIdx++
		acc.startedAt = time.Now().UnixMilli()
		nextStep := acc.stepIdx
		savedSeq := -1
		if len(acc.pendingSteps) == 0 && snap.allToolsDone() {
			var stepErr error
			_, savedSeq, stepErr = acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
			acc.recordStepSaveErrLocked(snap.stepIdx, stepErr)
		} else {
			acc.pendingSteps = append(acc.pendingSteps, snap)
		}
		telPost := acc.stepTelemetryPostFn(snap, llm.StopToolUse, telemetry.StatusDone, "", nil, savedSeq)
		anchorSeq := acc.resolveAnchorSeqLocked(ctx, store, sessionID)
		userSeq, persistErr := PersistSteeredUserMessage(ctx, store, sessionID, item)
		if persistErr == nil && userSeq >= 0 {
			acc.lastCommittedSeq = userSeq
		}
		<-acc.sem
		onStepSaved, onSteered, onStepStart := acc.cb.OnStepSaved, acc.cb.OnSteered, acc.cb.OnStepStart
		return AcceptSteerResult{
			Handled:        true,
			UserSeq:        userSeq,
			AnchorAfterSeq: anchorSeq,
			PersistErr:     persistErr,
			PostFn: combinePostFns(telPost, func() {
				if savedSeq >= 0 && onStepSaved != nil {
					onStepSaved(snap.stepIdx, savedSeq, nil)
				}
				onSteered(item, userSeq)
				callIf2(onStepStart, nextStep, -1)
			}),
		}
	}
	anchorSeq := acc.resolveAnchorSeqLocked(ctx, store, sessionID)
	userSeq, persistErr := PersistSteeredUserMessage(ctx, store, sessionID, item)
	if persistErr == nil && userSeq >= 0 {
		acc.lastCommittedSeq = userSeq
	}
	<-acc.sem
	return AcceptSteerResult{
		Handled:        false,
		UserSeq:        userSeq,
		AnchorAfterSeq: anchorSeq,
		PersistErr:     persistErr,
	}
}

// AcceptMidTurnDelivery 在持有 acc.sem 期间顺序落盘已受理的协作或后台投递记录（保留 Delivery 与 Peer），
// 返回是否已拆分当前步、落盘序号、后置 UI 回调与写入错误（供调用方仅在 err==nil 时调用 CollabHub.Ack）。
func (acc *TurnAcc) AcceptMidTurnDelivery(ctx context.Context, store *session.Store, sessionID string, rec session.Record) (bool, int, func(), error) {
	acc.sem <- struct{}{}
	hasCardMeta := rec.Delivery != nil || rec.Peer != nil
	if !acc.finished && acc.hasContentLocked() && hasCardMeta && acc.cb.OnDelivery != nil {
		snap := acc.takeStepSnapLocked()
		acc.stepIdx++
		acc.startedAt = time.Now().UnixMilli()
		nextStep := acc.stepIdx
		savedSeq := -1
		if len(acc.pendingSteps) == 0 && snap.allToolsDone() {
			var stepErr error
			_, savedSeq, stepErr = acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
			acc.recordStepSaveErrLocked(snap.stepIdx, stepErr)
		} else {
			acc.pendingSteps = append(acc.pendingSteps, snap)
		}
		telPost := acc.stepTelemetryPostFn(snap, llm.StopToolUse, telemetry.StatusDone, "", nil, savedSeq)
		delivSeq, persistErr := PersistMidTurnDeliveryMessage(ctx, store, sessionID, rec)
		if persistErr == nil && delivSeq >= 0 {
			acc.lastCommittedSeq = delivSeq
			rec.Seq = delivSeq
		}
		<-acc.sem
		onStepSaved, onDelivery, onStepStart := acc.cb.OnStepSaved, acc.cb.OnDelivery, acc.cb.OnStepStart
		return true, delivSeq, combinePostFns(telPost, func() {
			if savedSeq >= 0 && onStepSaved != nil {
				onStepSaved(snap.stepIdx, savedSeq, nil)
			}
			if persistErr == nil {
				onDelivery(rec, delivSeq)
			}
			callIf2(onStepStart, nextStep, -1)
		}), persistErr
	}
	delivSeq, persistErr := PersistMidTurnDeliveryMessage(ctx, store, sessionID, rec)
	if persistErr == nil && delivSeq >= 0 {
		acc.lastCommittedSeq = delivSeq
	}
	<-acc.sem
	return false, delivSeq, nil, persistErr
}

func (acc *TurnAcc) subagentPostFn(kind, callID, name string, input json.RawMessage, out string, isErr bool) func() {
	sink := acc.deps.TaskSink
	onEvent := acc.deps.OnSubagentEvent
	if (sink == nil && onEvent == nil) || name != "subagent" || strings.TrimSpace(acc.sessionID) == "" {
		return nil
	}
	sessionID := acc.sessionID
	turnID := acc.turnID
	provider := cmp.Or(strings.TrimSpace(acc.agentID), strings.TrimSpace(acc.model.ProviderID))
	inputCopy := append(json.RawMessage(nil), input...)
	return func() {
		if sink != nil {
			sink.ApplyEngineEvent(delivery.EngineTaskEvent{
				ParentSessionID: sessionID,
				TurnID:          turnID,
				Kind:            kind,
				ToolCallID:      callID,
				Provider:        provider,
				ToolInput:       append(json.RawMessage(nil), inputCopy...),
				ToolOutput:      out,
				IsError:         isErr,
			})
		}
		if onEvent != nil {
			onEvent(SubagentEvent{
				SessionID:  sessionID,
				TurnID:     turnID,
				Kind:       kind,
				ToolCallID: callID,
				ToolInput:  append(json.RawMessage(nil), inputCopy...),
				ToolOutput: out,
				IsError:    isErr,
			})
		}
	}
}
