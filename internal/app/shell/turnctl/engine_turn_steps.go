// engine_turn_steps.go 实现外部插件引擎的步边界状态机、并发未结清步队列与按步 SQLite 持久化。
package turnctl

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"time"

	"plume/internal/core/llm"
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

func (acc *engineTurnAcc) flushCompletedPendingStepsLocked(ctx context.Context) {
	for len(acc.pendingSteps) > 0 && acc.pendingSteps[0].allToolsDone() {
		snap := acc.pendingSteps[0]
		acc.pendingSteps = acc.pendingSteps[1:]
		_, _, _ = acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil)
	}
}

func (acc *engineTurnAcc) flushAllPendingStepsLocked(ctx context.Context) error {
	var firstErr error
	for _, snap := range acc.pendingSteps {
		if _, _, err := acc.persistStepSnapLocked(ctx, snap, llm.StopToolUse, "", nil, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	acc.pendingSteps = nil
	return firstErr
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
