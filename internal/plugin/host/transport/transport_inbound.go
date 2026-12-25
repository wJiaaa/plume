// transport_inbound.go 实现宿主侧 v2 入站响应结算与并发反向请求（capability.request / ui.host_action / service.call）派发。
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
)

func (t *HostTransport) handleFrame(env pluginapi.Envelope) error {
	switch env.Kind {
	case pluginapi.KindResponse:
		return t.handleResponse(env)
	case pluginapi.KindRequest:
		return t.handlePluginRequest(env)
	case pluginapi.KindNotify:
		return t.handlePluginNotify(env)
	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected frame kind")
	}
}

func (t *HostTransport) handleResponse(env pluginapi.Envelope) error {
	prefix, _, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin response must reference h: request id")
	}
	t.mu.Lock()
	ch, active := t.pending[env.ID]
	if active {
		delete(t.pending, env.ID)
		t.tombstones.add(env.ID)
		t.mu.Unlock()
		if env.OK != nil && *env.OK {
			ch <- hostCallResult{body: env.Body}
		} else {
			ch <- hostCallResult{err: env.Error}
		}
		return nil
	}
	if t.tombstones.has(env.ID) {
		var ackFn func()
		if entry, waiting := t.cancelGraces[env.ID]; waiting {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			ackFn = entry.onAck
			delete(t.cancelGraces, env.ID)
		}
		t.mu.Unlock()
		if ackFn != nil {
			ackFn()
		}
		return nil
	}
	t.mu.Unlock()
	return pluginapi.NewError(pluginapi.CodeProtocolError, "response for unknown host request id")
}

func isSupportedPluginRequestOp(op pluginapi.Op) bool {
	switch op {
	case pluginapi.OpCapabilityRequest, pluginapi.OpUIHostAction, pluginapi.OpServiceCall:
		return true
	default:
		return false
	}
}

// isInteractiveCapabilityOp 判断入站反向请求是否属于长等待人工交互能力（approval.request / approval.ask_layer / human.request）。
// 此类请求豁免单帧墙钟 timeoutMs 强杀，改为完全绑定活跃回合/工具上下文与插件连接生命周期。
func isInteractiveCapabilityOp(op pluginapi.Op, raw json.RawMessage) bool {
	if op != pluginapi.OpCapabilityRequest || len(raw) == 0 {
		return false
	}
	var peek struct {
		Capability pluginapi.Capability `json:"capability"`
	}
	if err := json.Unmarshal(raw, &peek); err != nil {
		return false
	}
	switch peek.Capability {
	case pluginapi.CapApprovalRequest, pluginapi.CapApprovalAskLayer, pluginapi.CapHumanRequest:
		return true
	default:
		return false
	}
}

func (t *HostTransport) handlePluginRequest(env pluginapi.Envelope) error {
	prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'p' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin request must use p: prefix")
	}
	t.mu.Lock()
	if seq <= t.lastPluginSeq {
		t.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin request id must strictly increase")
	}
	t.lastPluginSeq = seq
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	if len(t.inboundCaps) >= hostMaxInboundInflight {
		t.mu.Unlock()
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodeBusy, "too many in-flight plugin requests"))
		return nil
	}
	if !isSupportedPluginRequestOp(env.Op) {
		t.mu.Unlock()
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported plugin-to-host operation"))
		return nil
	}
	var (
		reqCtx context.Context
		cancel context.CancelFunc
	)
	if isInteractiveCapabilityOp(env.Op, env.Body) {
		reqCtx, cancel = context.WithCancel(context.Background())
	} else {
		reqCtx, cancel = context.WithTimeout(context.Background(), time.Duration(env.TimeoutMs)*time.Millisecond)
	}
	t.inboundCaps[env.ID] = cancel
	t.mu.Unlock()

	go t.dispatchPluginRequest(reqCtx, cancel, env)
	return nil
}

func (t *HostTransport) dispatchPluginRequest(reqCtx context.Context, cancel context.CancelFunc, env pluginapi.Envelope) {
	released := false
	releaseInbound := func() {
		if released {
			return
		}
		released = true
		cancel()
		t.mu.Lock()
		delete(t.inboundCaps, env.ID)
		t.mu.Unlock()
	}
	defer releaseInbound()

	var (
		respBody json.RawMessage
		callErr  *pluginapi.Error
	)

	func() {
		defer func() {
			if r := recover(); r != nil {
				callErr = pluginapi.NewError(pluginapi.CodeHandlerError, "host inbound handler panicked")
			}
		}()
		switch env.Op {
		case pluginapi.OpCapabilityRequest:
			respBody, callErr = t.execCapabilityRequest(reqCtx, env.Body)
		case pluginapi.OpUIHostAction:
			respBody, callErr = t.execHostActionRequest(reqCtx, env.Body)
		case pluginapi.OpServiceCall:
			respBody, callErr = t.execInboundServiceCall(reqCtx, env.Body)
		default:
			callErr = pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported plugin-to-host operation")
		}
	}()

	// 先释放入站并发槽位再发送终态响应，防止插件收到回包后立刻发起的新请求误撞 CodeBusy。
	releaseInbound()

	if callErr != nil {
		if callErr.Code == pluginapi.CodePermissionDenied && t.cb.OnCapabilityDeny != nil {
			t.cb.OnCapabilityDeny()
		}
		_ = t.sendPluginError(env.ID, callErr)
		return
	}
	if err := t.sendPluginOK(env.ID, respBody); err != nil {
		_ = t.sendPluginError(env.ID, ToHostPluginErr(err, pluginapi.CodeInvalidResult))
	}
}

func (t *HostTransport) execCapabilityRequest(ctx context.Context, raw json.RawMessage) (json.RawMessage, *pluginapi.Error) {
	req, err := pluginapi.DecodeCapabilityRequest(raw)
	if err != nil {
		return nil, ToHostPluginErr(err, pluginapi.CodeInvalidArgument)
	}
	if t.cb.CapabilityRouter == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "capability router not configured")
	}
	capCtx := ctx
	// 当工具调用或外部引擎回合在宿主侧被取消时，立即级联取消其关联的在途入站能力请求，无需等待插件侧往返 cancel 帧。
	parentCtx := t.engineTurnCtx(req.CallID)
	if parentCtx == nil {
		parentCtx = t.toolCallCtx(req.CallID)
	}
	if parentCtx != nil {
		var capCancel context.CancelFunc
		capCtx, capCancel = context.WithCancel(ctx)
		defer capCancel()
		if parentCtx.Err() != nil {
			capCancel()
		} else {
			stop := context.AfterFunc(parentCtx, capCancel)
			defer stop()
		}
	}
	data, err := t.cb.CapabilityRouter.Invoke(capCtx, capgate.Request{
		Caller:     t.callerIdentity(),
		Capability: req.Capability,
		Action:     req.Action,
		CallID:     req.CallID,
		SessionID:  req.SessionID,
		Payload:    req.Payload,
	})
	if err != nil {
		return nil, mapInboundErr(capCtx, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = json.RawMessage(`{}`)
	}
	if len(data) > pluginapi.MaxCapabilityDataBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "capability result exceeds 24 MiB limit")
	}
	encoded, err := json.Marshal(pluginapi.CapabilityResult{Data: data})
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode capability result")
	}
	return encoded, nil
}

func (t *HostTransport) execHostActionRequest(ctx context.Context, raw json.RawMessage) (json.RawMessage, *pluginapi.Error) {
	var req pluginapi.UIHostActionRequest
	if err := decodeStrictBody(raw, &req, pluginapi.CodeInvalidArgument); err != nil {
		return nil, ToHostPluginErr(err, pluginapi.CodeInvalidArgument)
	}
	if req.Action == "" || len(req.Payload) > pluginapi.MaxPayloadBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid ui.host_action request")
	}
	if t.cb.OnHostAction == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "ui.host_action handler not configured")
	}
	data, err := t.cb.OnHostAction(ctx, req)
	if err != nil {
		return nil, mapInboundErr(ctx, err)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`), nil
	}
	if trimmed[0] == '{' {
		return trimmed, nil
	}
	encoded, err := json.Marshal(struct {
		Result json.RawMessage `json:"result"`
	}{Result: trimmed})
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode ui.host_action result")
	}
	return encoded, nil
}

func (t *HostTransport) execInboundServiceCall(ctx context.Context, raw json.RawMessage) (json.RawMessage, *pluginapi.Error) {
	var req pluginapi.ServiceCallRequest
	if err := decodeStrictBody(raw, &req, pluginapi.CodeInvalidArgument); err != nil {
		return nil, ToHostPluginErr(err, pluginapi.CodeInvalidArgument)
	}
	if req.Service == "" || req.Method == "" || len(req.Payload) > pluginapi.MaxPayloadBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid service.call request")
	}
	if len(req.Payload) == 0 {
		req.Payload = json.RawMessage(`{}`)
	}
	if t.cb.OnServiceCall == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "service.call handler not configured")
	}
	resp, err := t.cb.OnServiceCall(ctx, t.callerIdentity(), req)
	if err != nil {
		return nil, mapInboundErr(ctx, err)
	}
	if len(bytes.TrimSpace(resp.Data)) == 0 {
		resp.Data = json.RawMessage(`{}`)
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode service.call response")
	}
	return encoded, nil
}

func (t *HostTransport) sendPluginOK(id string, body json.RawMessage) error {
	if len(bytes.TrimSpace(body)) == 0 {
		body = json.RawMessage(`{}`)
	}
	env := pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindResponse,
		ID:   id,
		OK:   pluginapi.BoolPtr(true),
		Body: body,
	}
	err := t.writer.enqueue(env, false)
	if err != nil {
		var perr *pluginapi.Error
		if errors.As(err, &perr) && perr.Code == pluginapi.CodeBusy {
			return t.writer.enqueue(env, true)
		}
	}
	return err
}

func (t *HostTransport) sendPluginError(id string, perr *pluginapi.Error) error {
	return t.writer.enqueue(pluginapi.Envelope{
		V:     pluginapi.ProtocolVersion,
		Kind:  pluginapi.KindResponse,
		ID:    id,
		OK:    pluginapi.BoolPtr(false),
		Error: normalizeHostPluginErr(perr),
	}, true)
}

func mapInboundErr(ctx context.Context, err error) *pluginapi.Error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return normalizeHostPluginErr(perr)
	}
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "inbound request deadline exceeded")
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "inbound request cancelled")
	}
	return ToHostPluginErr(err, pluginapi.CodeHandlerError)
}
