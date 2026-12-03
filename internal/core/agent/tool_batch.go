// tool_batch.go 负责模型单轮输出的工具调用批处理（并发只读工具、串行写工具）与单工具审批执行。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func (a *Agent) executeToolBatch(
	ctx context.Context,
	tc *ToolContext,
	calls []llm.Content,
	hooks []Hook,
	cb TurnCallbacks,
) []llm.Content {
	results := make([]llm.Content, len(calls))
	var cbMu sync.Mutex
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
		if cb.OnToolOutputDelta != nil {
			callID := call.ID
			callTC.OnOutput = func(chunk string) {
				cbMu.Lock()
				cb.OnToolOutputDelta(callID, chunk)
				cbMu.Unlock()
			}
		}
		out := a.runSingleTool(ctx, &callTC, call, hooks)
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
			DurationMs: time.Since(start).Milliseconds(),
		}
		results[i] = res
		if cb.OnToolDone != nil {
			cbMu.Lock()
			cb.OnToolDone(call, res)
			cbMu.Unlock()
		}
	}

	i := 0
	for i < len(calls) {
		tool, ok := a.registry.Lookup(calls[i].Name)
		if ok && tool.ReadOnly() {
			// 把相邻的只读工具打成一个并发组同时跑。
			j := i + 1
			for j < len(calls) {
				nextTool, nextOK := a.registry.Lookup(calls[j].Name)
				if !nextOK || !nextTool.ReadOnly() {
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
	return results
}

func (a *Agent) runSingleTool(ctx context.Context, tc *ToolContext, call llm.Content, hooks []Hook) ToolOutput {
	if ctx.Err() != nil {
		return ToolOutput{Content: "已停止执行。", IsError: true, Status: "stopped", Summary: locales.ToolStatusStopped()}
	}
	for _, h := range hooks {
		if h.BeforeTool != nil {
			if override := h.BeforeTool(ctx, tc, call); override != nil {
				return *override
			}
		}
	}
	tool, ok := a.registry.Lookup(call.Name)
	if !ok {
		return ToolOutput{
			Content: fmt.Sprintf("未注册的工具：%s", call.Name),
			IsError: true,
			Summary: locales.AgentUnknownToolSummary(call.Name),
		}
	}
	if call.InputMalformed {
		return ToolOutput{
			Content: fmt.Sprintf("工具 %s 的参数 JSON 不完整或格式无效，已跳过执行，请重新输出合法的 JSON 对象参数。", call.Name),
			IsError: true,
			Summary: fmt.Sprintf("%s: 参数 JSON 无效", call.Name),
		}
	}
	in := call.Input
	if len(in) == 0 || !json.Valid(in) {
		in = json.RawMessage(`{}`)
	}
	out := tool.Execute(ctx, tc, in)
	for _, h := range hooks {
		if h.AfterTool != nil {
			out = h.AfterTool(ctx, tc, call, out)
		}
	}
	return out
}
