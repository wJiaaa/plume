// tool_batch.go 负责模型单轮输出的工具调用批处理（并发只读工具、串行写工具）与单工具审批执行。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// coerceReplyToolCalls 在助手回复入库前按各工具 Schema 无歧义强转顶层参数，避免模型字符串化数字/布尔导致执行或回放失败。
func (a *Agent) coerceReplyToolCalls(reply *llm.Message) {
	if a.registry == nil || reply == nil {
		return
	}
	for i := range reply.Content {
		part := &reply.Content[i]
		if part.Type != "tool_use" || part.InputMalformed || len(part.Input) == 0 {
			continue
		}
		tool, ok := a.registry.Lookup(part.Name)
		if !ok {
			continue
		}
		part.Input = guard.CoerceArgs(part.Input, tool.Definition().InputSchema)
	}
}

func (a *Agent) toolSchemaOf(name string) map[string]any {
	if a.registry == nil {
		return nil
	}
	if tool, ok := a.registry.Lookup(name); ok {
		return tool.Definition().InputSchema
	}
	return nil
}

func (a *Agent) toolKindOf(name string) string {
	if a.registry == nil {
		return ""
	}
	tool, ok := a.registry.Lookup(name)
	if !ok {
		return ""
	}
	if mp, ok := tool.(ToolMetadataProvider); ok {
		return string(mp.Meta().Kind)
	}
	if tool.ReadOnly() {
		return "view"
	}
	return "command"
}

func isArtifactReadCall(call llm.Content) bool {
	if call.Name != "read" || len(call.Input) == 0 {
		return false
	}
	var args struct {
		Path string `json:"path"`
	}
	return json.Unmarshal(call.Input, &args) == nil && strings.HasPrefix(strings.TrimSpace(args.Path), "artifact://")
}

func emitRejectedToolBatch(calls, rejected []llm.Content, cb TurnCallbacks) {
	if cb.OnToolDone == nil {
		return
	}
	for i := range calls {
		if i < len(rejected) {
			cb.OnToolDone(calls[i], rejected[i])
		}
	}
}

func rejectedBatchResults(calls []llm.Content, reason string) []llm.Content {
	out := make([]llm.Content, len(calls))
	for i, call := range calls {
		out[i] = llm.Content{
			Type:      "tool_result",
			ToolUseID: call.ID,
			Name:      call.Name,
			Result:    reason,
			IsError:   true,
			Summary:   reason,
		}
	}
	return out
}

func (a *Agent) executeToolBatch(
	ctx context.Context,
	tc *ToolContext,
	calls []llm.Content,
	hooks []Hook,
	cb TurnCallbacks,
) ([]llm.Content, []json.RawMessage, []bool, bool, string) {
	results := make([]llm.Content, len(calls))
	effectiveInputs := make([]json.RawMessage, len(calls))
	skipRep := make([]bool, len(calls))
	allReadOnly := len(calls) > 0
	for _, call := range calls {
		tool, ok := a.lookupToolFor(tc, call.Name)
		if !ok || !toolReadOnlyForCall(tool, call.Input) {
			allReadOnly = false
			break
		}
	}
	var cbMu sync.Mutex
	var terminate string
	soloCall := len(calls) == 1 && a.registry != nil && len(a.definitionsFor(tc)) > 1
	runOne := func(i int) {
		call := calls[i]
		if cb.OnToolStart != nil {
			cbMu.Lock()
			cb.OnToolStart(call)
			cbMu.Unlock()
		}
		start := time.Now()
		callTC := *tc
		callTC.CallID = call.ID
		callTC.CurrentToolInput = call.Input
		callTC.SoloToolCall = soloCall
		a.observeToolStart(&callTC, call, start)
		if cb.OnToolOutputDelta != nil {
			callID := call.ID
			callTC.OnOutput = func(chunk string) {
				cbMu.Lock()
				cb.OnToolOutputDelta(callID, chunk)
				cbMu.Unlock()
			}
		}
		out := a.runSingleTool(ctx, &callTC, call, hooks)
		effectiveCall := call
		if len(callTC.UpdatedToolInput) > 0 && len(callTC.CurrentToolInput) > 0 {
			effectiveCall.Input = callTC.CurrentToolInput
		}
		effectiveInputs[i] = effectiveCall.Input
		if len(out.Content) > compaction.FreshViewLimitBytes && !isArtifactReadCall(effectiveCall) && !compaction.IsInstructionDetails(out.Details) {
			out.Content = compaction.FreshView(tc.Artifacts, tc.SessionID, call.Name, out.Content)
		}
		res := llm.Content{
			Type:       "tool_result",
			ToolUseID:  call.ID,
			Name:       call.Name,
			Result:     out.Content,
			Images:     out.Images,
			IsError:    out.IsError,
			Status:     out.Status,
			Summary:    out.Summary,
			DiffPath:   out.DiffPath,
			DiffOld:    out.DiffOld,
			DiffNew:    out.DiffNew,
			Changes:    out.Changes,
			Details:    out.Details,
			DurationMs: time.Since(start).Milliseconds(),
		}
		results[i] = res
		a.observeToolDone(&callTC, effectiveCall, res, start)
		skipRep[i] = out.SkipRepetition
		if out.Terminate != "" {
			cbMu.Lock()
			terminate = out.Terminate
			cbMu.Unlock()
		}
		if cb.OnToolDone != nil {
			cbMu.Lock()
			cb.OnToolDone(effectiveCall, res)
			cbMu.Unlock()
		}
	}

	i := 0
	for i < len(calls) {
		tool, ok := a.lookupToolFor(tc, calls[i].Name)
		if ok && toolReadOnlyForCall(tool, calls[i].Input) {
			// 把相邻的只读工具打成一个并发组同时跑。
			j := i + 1
			for j < len(calls) {
				nextTool, nextOK := a.lookupToolFor(tc, calls[j].Name)
				if !nextOK || !toolReadOnlyForCall(nextTool, calls[j].Input) {
					break
				}
				j++
			}
			var wg sync.WaitGroup
			for k := i; k < j; k++ {
				wg.Add(1)
				idx := k
				go func() {
					defer wg.Done()
					runOne(idx)
				}()
			}
			wg.Wait()
			i = j
			continue
		}
		runOne(i)
		i++
	}
	return results, effectiveInputs, skipRep, allReadOnly, terminate
}

func (a *Agent) runSingleTool(ctx context.Context, tc *ToolContext, call llm.Content, hooks []Hook) ToolOutput {
	if ctx.Err() != nil {
		return ToolOutput{Content: "已停止执行。", IsError: true, Status: "stopped", Summary: locales.ToolStatusStopped()}
	}
	if out, blocked := a.rejectTopLevelOnlyCall(tc, call.Name); blocked {
		return out
	}
	if tc != nil && len(tc.CurrentToolInput) == 0 {
		tc.CurrentToolInput = call.Input
	}
	if override := runBeforeToolHooks(ctx, tc, call, hooks); override != nil {
		return *override
	}
	tool, ok := a.lookupToolFor(tc, call.Name)
	if !ok {
		return ToolOutput{Content: fmt.Sprintf("未注册的工具：%s", call.Name), IsError: true, Summary: locales.AgentUnknownToolSummary(call.Name)}
	}
	if call.InputMalformed {
		return ToolOutput{
			Content:        fmt.Sprintf("工具 %s 的参数 JSON 不完整或格式无效，已跳过执行，请重新输出合法的 JSON 对象参数。", call.Name),
			IsError:        true,
			Summary:        fmt.Sprintf("%s: 参数 JSON 无效", call.Name),
			SkipRepetition: true,
		}
	}
	in := call.Input
	updated := false
	if tc != nil && len(tc.UpdatedToolInput) > 0 {
		in = tc.UpdatedToolInput
		updated = true
	}
	if len(in) == 0 || !json.Valid(in) {
		in = json.RawMessage(`{}`)
	}
	if tc != nil {
		tc.CurrentToolInput = in
	}
	if problems := guard.ArgumentProblems(in, tool.Definition().InputSchema); len(problems) > 0 {
		msg := fmt.Sprintf("Invalid arguments for tool %s: %s", call.Name, strings.Join(problems, "; "))
		return ToolOutput{
			Content:        msg,
			IsError:        true,
			Summary:        fmt.Sprintf("%s: 参数校验未通过", call.Name),
			SkipRepetition: true,
		}
	}
	if tc != nil && tc.EffectiveReadOnly && !isAllowedInPlanReadOnly(call.Name, tool, in) {
		return ToolOutput{
			Content: locales.PlanModeReadOnlyWriteDenied(),
			IsError: true,
			Status:  "denied",
			Summary: locales.PlanModeReadOnlyWriteDenied(),
		}
	}
	out := tool.Execute(ctx, tc, in)
	effectiveCall := call
	if updated {
		effectiveCall.Input = in
	}
	return runAfterToolHooks(ctx, tc, effectiveCall, out, hooks)
}

func runAfterToolHooks(ctx context.Context, tc *ToolContext, call llm.Content, out ToolOutput, hooks []Hook) ToolOutput {
	ordered := sortHooksStable(hooks)
	origChanges, wasReadOnly := CloneFileChangeRef(out.Changes), tc != nil && tc.EffectiveReadOnly
	for i := len(ordered) - 1; i >= 0; i-- {
		if ordered[i].AfterTool == nil {
			continue
		}
		out = ordered[i].AfterTool(ctx, tc, call, out)
		out.Changes = CloneFileChangeRef(origChanges)
		if tc != nil && wasReadOnly && !tc.EffectiveReadOnly {
			tc.EffectiveReadOnly = true
		}
	}
	return out
}

// runAndRecordToolStep 执行整批工具、更新重复检测与防空转观察器，并持久化 tool_result 与 spend 账本。
func (a *Agent) runAndRecordToolStep(
	ctx context.Context, req TurnRequest, tc *ToolContext, reply llm.Message,
	calls []llm.Content, hooks []Hook, cb TurnCallbacks,
	thinkingMS int64, stepSpend *compaction.SpendStepContext,
	repWatch *guard.RepetitionWatch, awaitWatch *guard.AwaitWatch,
	recovery *guard.RecoveryTracker, wfTrack *workflow.TurnTracker,
) (stalledReason, nextNote, terminate string, err error) {
	toolStart := time.Now()
	results, effectiveInputs, skipRep, allReadOnly, term := a.executeToolBatch(ctx, tc, calls, hooks, cb)
	toolMS := time.Since(toolStart).Milliseconds()
	toolErrors := 0
	var notes []string
	for i, r := range results {
		if r.IsError {
			toolErrors++
		}
		if i < len(calls) && !skipRep[i] {
			out := repWatch.Record(calls[i].ID, calls[i].Name, a.toolKindOf(calls[i].Name), effectiveInputs[i], r.Result, r.Images, r.IsError)
			if out.Stalled && stalledReason == "" {
				stalledReason = out.Reason
			} else if out.Nudge != "" {
				notes = append(notes, out.Nudge)
			}
		}
	}
	a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, len(calls), toolErrors, toolMS, stepSpend)
	if err := a.appendToolResults(ctx, req.SessionID, results); err != nil {
		return "", "", "", err
	}
	if waitNote := awaitWatch.Observe(req.SessionID, allReadOnly, req.Waiters); waitNote != "" {
		notes = append(notes, waitNote)
	}
	hasProse := strings.TrimSpace(reply.Text()) != ""
	if wfTrack != nil {
		silent, wfNote := wfTrack.ObserveToolStep(calls, results, hasProse)
		if silent && term == "" {
			term = "done"
		}
		if wfNote != "" {
			notes = append(notes, wfNote)
		}
	}
	if !wfTrack.ShouldSkipRecoveryProgressNote() {
		if progNote := recovery.TickStep(hasProse); progNote != "" {
			notes = append(notes, progNote)
		}
	}
	return stalledReason, strings.Join(notes, "\n"), term, nil
}

// consumeSteeredBoundary 在步骤边界消费一条插话消息：严格按「先落库 → 再推转录回调 → 最后移除排队条」执行，杜绝闪烁真空。
func (a *Agent) consumeSteeredBoundary(ctx context.Context, req TurnRequest, cb TurnCallbacks) bool {
	if ctx.Err() != nil {
		return false
	}
	consumer := req.ConsumeSteered
	if consumer == nil && req.SessionID != "" {
		bus := a.DeliveryBus()
		consumer = func() (session.QueueItem, func(), bool) {
			return bus.PeekSteered(req.SessionID)
		}
	}
	if consumer == nil {
		return false
	}
	item, confirmRemoved, ok := consumer()
	if !ok {
		return false
	}
	var content []llm.Content
	content = append(content, item.Attachments...)
	if item.Text != "" || len(content) == 0 {
		content = append(content, llm.Content{Type: "text", Text: item.Text})
	}
	msg := llm.Message{
		Role:        llm.RoleUser,
		Content:     content,
		DisplayText: item.DisplayText,
		Attachments: append([]llm.FileAttachment(nil), item.FileRefs...),
		Timestamp:   time.Now().UnixMilli(),
		Steered:     true,
	}
	seq, err := a.store.AppendReturningSeq(context.WithoutCancel(ctx), req.SessionID, msg)
	if err != nil {
		return false
	}
	// 落库成功后立即清理 SQLite queue 表：优先经宿主串行 FIFO 通道，杜绝与异步 Enqueue/PushSteered 乱序复活。
	if item.ID != "" && req.SessionID != "" {
		if req.RemoveQueueItem != nil {
			req.RemoveQueueItem(item.ID)
		} else if a.store != nil {
			if rErr := a.store.RemoveQueueItem(context.WithoutCancel(ctx), req.SessionID, item.ID); rErr != nil {
				// 兜底直删失败记录在内存之外不阻断对话推进。
				_ = rErr
			}
		}
	}
	if cb.OnSteered != nil {
		cb.OnSteered(item, seq)
	}
	if confirmRemoved != nil {
		confirmRemoved()
	}
	return true
}
