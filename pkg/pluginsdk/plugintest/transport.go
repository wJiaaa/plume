// transport.go 实现假宿主内存管道的双向帧读写循环、请求关联、通知收集与插件反向请求分派。
package plugintest

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func (h *Harness) sendRequest(ctx context.Context, op pluginapi.Op, body json.RawMessage) (json.RawMessage, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(h.ctx, h.timeout)
		defer cancel()
	}
	if len(body) == 0 {
		body = json.RawMessage(`{}`)
	}
	timeoutMs := int(h.timeout / time.Millisecond)
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem <= 0 {
			return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline already exceeded")
		}
		timeoutMs = int(rem / time.Millisecond)
		if timeoutMs < pluginapi.MinTimeoutMs {
			timeoutMs = pluginapi.MinTimeoutMs
		}
		if timeoutMs > pluginapi.MaxTimeoutMs {
			timeoutMs = pluginapi.MaxTimeoutMs
		}
	}

	// 持 writeMu 串行分配 h:<seq> 并落线，确保并发测试下宿主请求 ID 严格单调递增。
	h.writeMu.Lock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		h.writeMu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugintest harness closed")
	}
	h.nextHostSeq++
	reqID := pluginapi.FormatRequestID('h', h.nextHostSeq)
	respCh := make(chan hostRPCResp, 1)
	h.pendingHost[reqID] = respCh
	h.mu.Unlock()

	err := pluginapi.WriteFrame(h.hostW, pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        op,
		TimeoutMs: timeoutMs,
		Body:      body,
	})
	h.writeMu.Unlock()
	if err != nil {
		h.mu.Lock()
		delete(h.pendingHost, reqID)
		h.mu.Unlock()
		return nil, err
	}

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return nil, resp.err
		}
		return resp.body, nil
	case <-ctx.Done():
		h.mu.Lock()
		delete(h.pendingHost, reqID)
		h.mu.Unlock()
		_ = h.Cancel(reqID)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request timed out")
		}
		return nil, pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled")
	case <-h.ctx.Done():
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugintest harness stopped")
	}
}

func (h *Harness) sendNotify(op pluginapi.Op, body json.RawMessage) error {
	if len(body) == 0 {
		body = json.RawMessage(`{}`)
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	return pluginapi.WriteFrame(h.hostW, pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   op,
		Body: body,
	})
}

func (h *Harness) writePluginResponse(id string, body json.RawMessage, perr *pluginapi.Error) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	env := pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindResponse,
		ID:   id,
	}
	if perr != nil {
		env.OK = pluginapi.BoolPtr(false)
		env.Error = perr
	} else {
		env.OK = pluginapi.BoolPtr(true)
		if len(body) == 0 {
			body = json.RawMessage(`{}`)
		}
		env.Body = body
	}
	_ = pluginapi.WriteFrame(h.hostW, env)
}

func (h *Harness) runHostReadLoop() {
	for {
		env, err := pluginapi.ReadFrame(h.hostR)
		if err != nil {
			h.mu.Lock()
			h.closed = true
			for id, ch := range h.pendingHost {
				delete(h.pendingHost, id)
				ch <- hostRPCResp{err: pluginapi.NewError(pluginapi.CodeProcessExited, "plugin stream closed")}
			}
			for id, cancel := range h.activePluginReqs {
				delete(h.activePluginReqs, id)
				cancel()
			}
			h.mu.Unlock()
			return
		}
		h.handlePluginFrame(env)
	}
}

func (h *Harness) handlePluginFrame(env pluginapi.Envelope) {
	switch env.Kind {
	case pluginapi.KindResponse:
		h.mu.Lock()
		ch, ok := h.pendingHost[env.ID]
		if ok {
			delete(h.pendingHost, env.ID)
		}
		h.mu.Unlock()
		if ok {
			if env.OK != nil && *env.OK {
				ch <- hostRPCResp{body: env.Body}
			} else {
				ch <- hostRPCResp{err: env.Error}
			}
		}

	case pluginapi.KindNotify:
		h.handlePluginNotify(env)

	case pluginapi.KindRequest:
		reqCtx, reqCancel := context.WithTimeout(h.ctx, time.Duration(env.TimeoutMs)*time.Millisecond)
		h.mu.Lock()
		h.activePluginReqs[env.ID] = reqCancel
		h.mu.Unlock()

		h.reqWG.Add(1)
		go func() {
			defer h.reqWG.Done()
			defer func() {
				reqCancel()
				h.mu.Lock()
				delete(h.activePluginReqs, env.ID)
				h.mu.Unlock()
			}()
			h.handlePluginRequest(reqCtx, env)
		}()
	}
}

func (h *Harness) handlePluginNotify(env pluginapi.Envelope) {
	switch env.Op {
	case pluginapi.OpToolProgress:
		tp, err := pluginapi.DecodeToolProgress(env.Body)
		if err != nil {
			return
		}
		h.mu.Lock()
		if _, tracked := h.progressByCall[tp.CallID]; tracked {
			h.progressByCall[tp.CallID] = append(h.progressByCall[tp.CallID], tp)
		}
		h.mu.Unlock()

	case pluginapi.OpEngineTurnEvent:
		ev, err := pluginapi.DecodeEngineTurnEvent(env.Body)
		if err != nil {
			return
		}
		h.mu.Lock()
		h.engineEventsByTurn[ev.TurnID] = append(h.engineEventsByTurn[ev.TurnID], ev)
		cb := h.onEngineEvent
		h.mu.Unlock()
		if cb != nil {
			cb(ev)
		}

	case pluginapi.OpUIPublish:
		pb, err := pluginapi.DecodeUIPublishBody(env.Body)
		if err != nil {
			return
		}
		h.mu.Lock()
		h.publishedUIs = append(h.publishedUIs, pb)
		h.mu.Unlock()

	case pluginapi.OpToolsSync:
		ts, err := pluginapi.DecodeToolsSync(env.Body)
		if err != nil {
			return
		}
		h.mu.Lock()
		h.syncedTools = append(h.syncedTools, ts.Tools)
		h.mu.Unlock()

	case pluginapi.OpProviderChanged:
		var pc pluginapi.ProviderChangedBody
		if json.Unmarshal(env.Body, &pc) == nil {
			h.mu.Lock()
			h.providerChanges = append(h.providerChanges, pc)
			h.mu.Unlock()
		}

	case pluginapi.OpStateSync:
		sb, err := pluginapi.DecodeStateSyncBody(env.Body)
		if err != nil {
			return
		}
		h.mu.Lock()
		h.stateSyncs = append(h.stateSyncs, sb)
		h.mu.Unlock()

	case pluginapi.OpCancel:
		cb, err := pluginapi.DecodeCancelBody(env.Body)
		if err != nil {
			return
		}
		h.mu.Lock()
		cancel := h.activePluginReqs[cb.RequestID]
		h.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}

func (h *Harness) handlePluginRequest(ctx context.Context, env pluginapi.Envelope) {
	switch env.Op {
	case pluginapi.OpCapabilityRequest:
		req, err := pluginapi.DecodeCapabilityRequest(env.Body)
		if err != nil {
			h.writePluginResponse(env.ID, nil, toPluginAPIError(err, pluginapi.CodeProtocolError))
			return
		}
		res, err := h.backend.handleCapability(ctx, req)
		if err != nil {
			h.writePluginResponse(env.ID, nil, toPluginAPIError(err, pluginapi.CodeHandlerError))
			return
		}
		if len(res.Data) == 0 {
			res.Data = json.RawMessage(`{}`)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			h.writePluginResponse(env.ID, nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to marshal capability result"))
			return
		}
		h.writePluginResponse(env.ID, raw, nil)

	case pluginapi.OpUIHostAction:
		act, err := h.backend.handleUIHostAction(env.Body)
		if err != nil {
			h.writePluginResponse(env.ID, nil, toPluginAPIError(err, pluginapi.CodeInvalidArgument))
			return
		}
		h.mu.Lock()
		h.hostActions = append(h.hostActions, act)
		h.mu.Unlock()
		h.backend.mu.Lock()
		fn := h.backend.hostActionFn
		h.backend.mu.Unlock()
		resp := json.RawMessage(`{}`)
		if fn != nil {
			out, fnErr := fn(ctx, act)
			if fnErr != nil {
				h.writePluginResponse(env.ID, nil, toPluginAPIError(fnErr, pluginapi.CodeHandlerError))
				return
			}
			if len(out) > 0 {
				resp = out
			}
		}
		h.writePluginResponse(env.ID, resp, nil)

	case pluginapi.OpServiceCall:
		var req pluginapi.ServiceCallRequest
		if err := json.Unmarshal(env.Body, &req); err != nil || req.Service == "" || req.Method == "" {
			h.writePluginResponse(env.ID, nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid service.call request"))
			return
		}
		res, err := h.backend.handleServiceCall(ctx, req)
		if err != nil {
			h.writePluginResponse(env.ID, nil, toPluginAPIError(err, pluginapi.CodeHandlerError))
			return
		}
		if len(res.Data) == 0 {
			res.Data = json.RawMessage(`{}`)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			h.writePluginResponse(env.ID, nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to marshal service response"))
			return
		}
		h.writePluginResponse(env.ID, raw, nil)

	default:
		h.writePluginResponse(env.ID, nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported plugin-to-host op"))
	}
}

func toPluginAPIError(err error, fallback pluginapi.Code) *pluginapi.Error {
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return perr
	}
	return pluginapi.NewError(fallback, err.Error())
}
