// transport_tool.go 实现控制通道（Hello / Handshake / Ping / Shutdown）与由 ctx 和进程存活驱动的并发 CallTool。
package transport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Handshake 基于清单元数据完成 v2 hello 握手并返回协商后的协议版本。
func (t *HostTransport) Handshake(ctx context.Context, manifest pluginapi.Manifest, manifestSHA256 string, hostAPI pluginapi.VersionRange) (pluginapi.Version, error) {
	wantVersion, err := pluginapi.Negotiate(hostAPI, manifest.API)
	if err != nil {
		return pluginapi.Version{}, err
	}
	conc := pluginapi.DefaultToolConcurrency
	if manifest.Limits != nil && manifest.Limits.MaxToolConcurrency > 0 {
		conc = manifest.Limits.MaxToolConcurrency
	}
	hr, err := t.Hello(ctx, pluginapi.HelloRequest{
		PluginID:       manifest.ID,
		PluginVersion:  manifest.Version,
		ManifestSHA256: manifestSHA256,
		API:            hostAPI,
		Concurrency:    conc,
	})
	if err != nil {
		return pluginapi.Version{}, err
	}
	if hr.Selected != wantVersion {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeProtocolError, "handshake response mismatch")
	}
	return hr.Selected, nil
}

// Hello 在控制通道发起 v2 握手请求，校验身份回显、随机 nonce 与协商版本区间。
func (t *HostTransport) Hello(ctx context.Context, req pluginapi.HelloRequest) (pluginapi.HelloResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContextErr(ctx); err != nil {
		return pluginapi.HelloResponse{}, err
	}
	if req.API.Major == 0 {
		req.API = pluginapi.HostAPIRange
	}
	if err := req.API.Validate(); err != nil {
		return pluginapi.HelloResponse{}, err
	}
	if req.Nonce == "" {
		nonce, err := generateHandshakeNonce()
		if err != nil {
			return pluginapi.HelloResponse{}, err
		}
		req.Nonce = nonce
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.HelloResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode hello request")
	}
	budget := EffectiveBudgetMs(ctx, handshakeBudgetMs)
	if budget <= 0 {
		return pluginapi.HelloResponse{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "handshake budget exceeded")
	}
	respBody, _, err := t.Request(ctx, pluginapi.OpHello, body, budget, true, nil, nil)
	if err != nil {
		return pluginapi.HelloResponse{}, err
	}
	hr, err := pluginapi.DecodeHelloResponse(respBody)
	if err != nil {
		return pluginapi.HelloResponse{}, err
	}
	if hr.PluginID != req.PluginID ||
		hr.PluginVersion != req.PluginVersion ||
		hr.ManifestSHA256 != req.ManifestSHA256 ||
		hr.Nonce != req.Nonce {
		return pluginapi.HelloResponse{}, pluginapi.NewError(pluginapi.CodeProtocolError, "handshake response mismatch")
	}
	if hr.Selected.Major != req.API.Major ||
		hr.Selected.Minor < req.API.MinMinor ||
		hr.Selected.Minor > req.API.MaxMinor {
		return pluginapi.HelloResponse{}, pluginapi.NewError(pluginapi.CodeIncompatible, "handshake selected version out of host range")
	}
	return hr, nil
}

// Ping 在控制通道发起心跳探活请求。
func (t *HostTransport) Ping(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	budget := EffectiveBudgetMs(ctx, defaultPingBudgetMs)
	if budget <= 0 {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "ping budget exceeded")
	}
	respBody, _, err := t.Request(ctx, pluginapi.OpPing, json.RawMessage(`{}`), budget, true, nil, nil)
	if err != nil {
		return err
	}
	return pluginapi.DecodeEmptyObject(respBody)
}

// Shutdown 在控制通道通知插件优雅排空退出。
func (t *HostTransport) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	budget := EffectiveBudgetMs(ctx, defaultShutdownBudgetMs)
	if budget <= 0 {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "shutdown budget exceeded")
	}
	respBody, _, err := t.Request(ctx, pluginapi.OpShutdown, json.RawMessage(`{}`), budget, true, nil, nil)
	if err != nil {
		return err
	}
	return pluginapi.DecodeEmptyObject(respBody)
}

// CallTool 在工具通道发起并发 tool.call 请求并按 CallID 路由 tool.progress。
// 工具调用不施加传输层空闲超时或默认墙钟硬上限，终止仅由插件终态回包、进程存活/心跳断连（closedCh）或调用方 ctx（取消或显式 deadline）驱动。
func (t *HostTransport) CallTool(ctx context.Context, call pluginapi.ToolCall, onProgress func(pluginapi.ToolProgress)) (pluginapi.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContextErr(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}
	if !pluginapi.IsValidLocalName(call.Tool) {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid tool local name")
	}
	if len(call.Input) == 0 {
		call.Input = json.RawMessage(`{}`)
	}
	if len(call.Input) > pluginapi.MaxPayloadBytes {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "tool input exceeds 256 KiB limit")
	}

	// 因为 v2 线协议要求每个请求帧携带合法范围的 timeoutMs，所以此处按调用方 ctx 或 MaxTimeoutMs 填充帧头；
	// 该字段不用于在宿主传输层或新版插件 SDK 侧启动默认墙钟硬杀计时器。
	envTimeoutMs := EffectiveBudgetMs(ctx, pluginapi.MaxTimeoutMs)
	if envTimeoutMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "tool call deadline exceeded")
	}

	t.sendReqMu.Lock()
	t.mu.Lock()
	if t.closed {
		err := t.terminalErrLocked()
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		return pluginapi.ToolResult{}, err
	}
	if call.CallID != "" {
		if _, dup := t.toolCalls[call.CallID]; dup {
			t.mu.Unlock()
			t.sendReqMu.Unlock()
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "duplicate active tool callId")
		}
	}
	t.nextHostSeq++
	reqID := pluginapi.FormatRequestID('h', t.nextHostSeq)
	if call.CallID == "" {
		call.CallID = reqID
	}
	respCh := make(chan hostCallResult, 1)
	toolCtx, toolCancel := context.WithCancel(ctx)
	entry := &activeToolCall{
		reqID:      reqID,
		onProgress: onProgress,
		callCtx:    toolCtx,
		callCancel: toolCancel,
	}
	t.pending[reqID] = respCh
	t.toolCalls[call.CallID] = entry
	t.mu.Unlock()

	body, merr := json.Marshal(call)
	if merr != nil {
		toolCancel()
		_, _ = t.cleanupFailedToolSend(reqID, call.CallID, entry)
		t.sendReqMu.Unlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode tool.call")
	}
	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        pluginapi.OpToolCall,
		TimeoutMs: envTimeoutMs,
		Body:      body,
	}
	if enqErr := t.writer.enqueue(env, false); enqErr != nil {
		toolCancel()
		closedNow, termErr := t.cleanupFailedToolSend(reqID, call.CallID, entry)
		t.sendReqMu.Unlock()
		if closedNow {
			return pluginapi.ToolResult{}, termErr
		}
		return pluginapi.ToolResult{}, ToHostPluginErr(enqErr, pluginapi.CodeBusy)
	}
	t.sendReqMu.Unlock()

	defer func() {
		toolCancel()
		t.mu.Lock()
		if t.toolCalls[call.CallID] == entry {
			delete(t.toolCalls, call.CallID)
		}
		t.mu.Unlock()
	}()

	return t.awaitToolResult(ctx, reqID, respCh, toolCancel)
}

func (t *HostTransport) cleanupFailedToolSend(reqID, callID string, entry *activeToolCall) (bool, *pluginapi.Error) {
	t.mu.Lock()
	delete(t.pending, reqID)
	t.tombstones.add(reqID)
	if t.toolCalls[callID] == entry {
		delete(t.toolCalls, callID)
	}
	closedNow := t.closed
	termErr := t.terminalErrLocked()
	t.mu.Unlock()
	return closedNow, termErr
}

func (t *HostTransport) awaitToolResult(
	ctx context.Context,
	reqID string,
	respCh <-chan hostCallResult,
	toolCancel context.CancelFunc,
) (pluginapi.ToolResult, error) {
	select {
	case resp := <-respCh:
		if resp.err != nil {
			return pluginapi.ToolResult{}, resp.err
		}
		return pluginapi.DecodeToolResult(resp.body)
	case <-t.closedCh:
		select {
		case resp := <-respCh:
			if resp.err != nil {
				return pluginapi.ToolResult{}, resp.err
			}
			return pluginapi.DecodeToolResult(resp.body)
		default:
			return pluginapi.ToolResult{}, t.terminalErr()
		}
	case <-ctx.Done():
		if toolCancel != nil {
			toolCancel()
		}
		// 尽力通知插件取消该次工具调用；传输已关闭或队列满时忽略发送错误，外层随即返回终态错误。
		_ = t.handleLocalAbort(reqID, nil, nil)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "tool call deadline exceeded")
		}
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "tool call cancelled")
	}
}

func (t *HostTransport) toolCallCtx(callID string) context.Context {
	if callID == "" {
		return nil
	}
	t.mu.Lock()
	entry := t.toolCalls[callID]
	t.mu.Unlock()
	if entry == nil {
		return nil
	}
	return entry.callCtx
}

func generateHandshakeNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", pluginapi.NewError(pluginapi.CodeHandlerError, "failed to generate handshake nonce")
	}
	return hex.EncodeToString(b), nil
}
