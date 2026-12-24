// calls.go 提供 Harness 面向核心业务通道的便捷测试调用方法（心跳、工具、拦截器、命令、提及、服务与取消）。
package plugintest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// ToolCallOutcome 封装单次工具调用的最终富结果及期间收集到的全部流式进度通知。
type ToolCallOutcome struct {
	Result   pluginapi.ToolResult
	Progress []pluginapi.ToolProgress
}

func (h *Harness) defaultTimeoutCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(h.ctx, h.timeout)
}

// Ping 向插件发送控制通道心跳请求。
func (h *Harness) Ping(ctx context.Context) error {
	_, err := h.sendRequest(ctx, pluginapi.OpPing, json.RawMessage(`{}`))
	return err
}

// CallTool 使用默认上下文与输入编码调用指定工具，并自动收集当次调用的 ToolProgress 流。
// input 支持 nil（编码为 {}）、json.RawMessage、[]byte、string（JSON 文本）或任意可 JSON 序列化的 Go 值。
func (h *Harness) CallTool(name string, input any) (ToolCallOutcome, error) {
	rawInput, err := encodeInput(input)
	if err != nil {
		return ToolCallOutcome{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	return h.CallToolContext(ctx, pluginapi.ToolCall{
		Tool:      name,
		SessionID: h.sessionID,
		CWD:       h.cwd,
		Input:     rawInput,
	})
}

// CallToolContext 使用自定义 context 与完整 ToolCall 元数据调用工具并收集流式进度。
func (h *Harness) CallToolContext(ctx context.Context, call pluginapi.ToolCall) (ToolCallOutcome, error) {
	if call.CallID == "" {
		h.mu.Lock()
		h.nextCallSeq++
		call.CallID = fmt.Sprintf("call:%d", h.nextCallSeq)
		h.mu.Unlock()
	}
	if call.SessionID == "" {
		call.SessionID = h.sessionID
	}
	if call.CWD == "" {
		call.CWD = h.cwd
	}
	if len(call.Input) == 0 {
		call.Input = json.RawMessage(`{}`)
	}

	h.mu.Lock()
	h.progressByCall[call.CallID] = nil
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.progressByCall, call.CallID)
		h.mu.Unlock()
	}()

	body, err := json.Marshal(call)
	if err != nil {
		return ToolCallOutcome{}, err
	}
	respBody, err := h.sendRequest(ctx, pluginapi.OpToolCall, body)

	h.mu.Lock()
	prog := append([]pluginapi.ToolProgress(nil), h.progressByCall[call.CallID]...)
	h.mu.Unlock()

	if err != nil {
		return ToolCallOutcome{Progress: prog}, err
	}
	res, err := pluginapi.DecodeToolResult(respBody)
	if err != nil {
		return ToolCallOutcome{Progress: prog}, err
	}
	return ToolCallOutcome{Result: res, Progress: prog}, nil
}

// Intercept 向插件发起同步分阶段洋葱拦截请求（hook.intercept）。
func (h *Harness) Intercept(req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	if trimmed := bytes.TrimSpace(req.Payload); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		req.Payload = json.RawMessage(`{}`)
	} else {
		req.Payload = trimmed
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.HookInterceptResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpHookIntercept, body)
	if err != nil {
		return pluginapi.HookInterceptResponse{}, err
	}
	resp, err := pluginapi.DecodeHookInterceptResponse(respBody)
	if err != nil {
		return pluginapi.HookInterceptResponse{}, err
	}
	if req.Hook == pluginapi.InterceptModelContext {
		if trimmed := bytes.TrimSpace(resp.Patch); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			if _, err := pluginapi.DecodeModelContextPatch(trimmed); err != nil {
				return pluginapi.HookInterceptResponse{}, err
			}
		}
	}
	return resp, nil
}

// ListCommands 查询插件动态命令列表（command.list）。
func (h *Harness) ListCommands() (pluginapi.CommandListResponse, error) {
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpCommandList, json.RawMessage(`{}`))
	if err != nil {
		return pluginapi.CommandListResponse{}, err
	}
	var out pluginapi.CommandListResponse
	return out, json.Unmarshal(respBody, &out)
}

// ExecCommand 向插件执行一条 / 或 $ 动态命令（command.exec）。
func (h *Harness) ExecCommand(req pluginapi.CommandExecRequest) (pluginapi.CommandExecResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	if req.CWD == "" {
		req.CWD = h.cwd
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.CommandExecResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpCommandExec, body)
	if err != nil {
		return pluginapi.CommandExecResponse{}, err
	}
	var out pluginapi.CommandExecResponse
	return out, json.Unmarshal(respBody, &out)
}

// QueryMention 发起 @ 提及候选查询（mention.query）。
func (h *Harness) QueryMention(req pluginapi.MentionQueryRequest) (pluginapi.MentionQueryResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	if req.CWD == "" {
		req.CWD = h.cwd
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.MentionQueryResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpMentionQuery, body)
	if err != nil {
		return pluginapi.MentionQueryResponse{}, err
	}
	var out pluginapi.MentionQueryResponse
	return out, json.Unmarshal(respBody, &out)
}

// CallService 调用插件暴露的跨插件命名服务（service.call）。
func (h *Harness) CallService(req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	if trimmed := bytes.TrimSpace(req.Payload); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		req.Payload = json.RawMessage(`{}`)
	} else {
		req.Payload = trimmed
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.ServiceCallResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpServiceCall, body)
	if err != nil {
		return pluginapi.ServiceCallResponse{}, err
	}
	var out pluginapi.ServiceCallResponse
	return out, json.Unmarshal(respBody, &out)
}

// Cancel 向插件发送指定 h:<seq> 请求的精准取消通知。
func (h *Harness) Cancel(requestID string) error {
	raw, err := json.Marshal(pluginapi.CancelBody{RequestID: requestID})
	if err != nil {
		return err
	}
	return h.sendNotify(pluginapi.OpCancel, raw)
}

func encodeInput(input any) (json.RawMessage, error) {
	switch v := input.(type) {
	case nil:
		return json.RawMessage(`{}`), nil
	case json.RawMessage:
		if len(v) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return v, nil
	case []byte:
		if len(v) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return json.RawMessage(v), nil
	case string:
		if v == "" {
			return json.RawMessage(`{}`), nil
		}
		return json.RawMessage(v), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return b, nil
	}
}
