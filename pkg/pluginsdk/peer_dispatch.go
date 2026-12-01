// 插件端业务处理器（tool/hook/ui.action）单并发派发与入站响应/取消通知处理。
package pluginsdk

import (
	"context"
	"encoding/json"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func (p *peer) dispatchBusiness(env pluginapi.Envelope, reqCtx context.Context, reqCancel context.CancelFunc) {
	defer func() {
		reqCancel()
		p.mu.Lock()
		delete(p.activeInbound, env.ID)
		p.busy = false
		p.mu.Unlock()
	}()

	var (
		respBody json.RawMessage
		callErr  *pluginapi.Error
	)

	func() {
		defer func() {
			if r := recover(); r != nil {
				callErr = pluginapi.NewError(pluginapi.CodeHandlerError, "handler panicked")
			}
		}()

		switch env.Op {
		case pluginapi.OpToolCall:
			call, err := pluginapi.DecodeToolCall(env.Body)
			if err != nil {
				callErr = toPluginError(err, pluginapi.CodeInvalidArgument)
				return
			}
			if call.CallID != env.ID {
				callErr = pluginapi.NewError(pluginapi.CodeProtocolError, "tool.call callId must match envelope id")
				return
			}
			fn := p.server.getTool(call.Tool)
			if fn == nil {
				callErr = pluginapi.NewError(pluginapi.CodeNotFound, "tool not registered")
				return
			}
			spec, hasSpec := p.server.getToolSpec(call.Tool)
			if !hasSpec || spec.Validate() != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidManifest, "tool input schema is not bound")
				return
			}
			if err := spec.ValidateValue(call.Input); err != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidArgument, "tool input failed schema validation")
				return
			}
			scope := &callScope{parentID: env.ID, allowCapability: true, allowPublish: true}
			scope.active.Store(true)
			defer scope.active.Store(false)

			res, err := fn(withCallScope(reqCtx, scope), call, p)
			if err != nil {
				callErr = mapHandlerError(reqCtx, err)
				return
			}
			out := res.Output
			if len(out) == 0 {
				out = json.RawMessage(`{}`)
			}
			if len(out) > pluginapi.MaxToolPayloadBytes {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidResult, "tool output exceeds 64 KiB limit")
				return
			}
			encoded, err := json.Marshal(pluginapi.ToolResult{Output: out})
			if err != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode tool result")
				return
			}
			respBody = encoded

		case pluginapi.OpHookEvent:
			ev, err := pluginapi.DecodeHookEvent(env.Body)
			if err != nil {
				callErr = toPluginError(err, pluginapi.CodeInvalidArgument)
				return
			}
			fn := p.server.getHook(ev.Name)
			if fn == nil {
				callErr = pluginapi.NewError(pluginapi.CodeNotFound, "hook handler not registered")
				return
			}
			if err := fn(reqCtx, ev); err != nil {
				callErr = mapHandlerError(reqCtx, err)
				return
			}
			respBody = json.RawMessage(`{}`)

		case pluginapi.OpUIAction:
			ev, err := uischema.DecodeActionEvent(env.Body)
			if err != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid ui action event")
				return
			}
			fn := p.server.getAction()
			if fn == nil {
				callErr = pluginapi.NewError(pluginapi.CodeUnsupported, "action handler not registered")
				return
			}
			scope := &callScope{parentID: env.ID, allowCapability: false, allowPublish: true}
			scope.active.Store(true)
			defer scope.active.Store(false)

			if err := fn(withCallScope(reqCtx, scope), ev, p); err != nil {
				callErr = mapHandlerError(reqCtx, err)
				return
			}
			respBody = json.RawMessage(`{}`)
		}
	}()

	if callErr != nil {
		if err := p.sendError(env.ID, callErr, false); err != nil {
			_ = p.sendError(env.ID, callErr, true)
		}
		return
	}
	if err := p.sendOK(env.ID, respBody, false, nil); err != nil {
		_ = p.sendError(env.ID, toPluginError(err, pluginapi.CodeBusy), true)
	}
}

func (p *peer) handleInboundResponse(env pluginapi.Envelope) error {
	prefix, _, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'p' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "response id must match plugin-initiated p: request")
	}
	p.mu.Lock()
	ch, active := p.pendingOutbound[env.ID]
	if active {
		delete(p.pendingOutbound, env.ID)
		p.tombstones.add(env.ID)
		p.mu.Unlock()
		if env.OK != nil && *env.OK {
			ch <- outboundResponse{body: env.Body}
		} else {
			ch <- outboundResponse{err: env.Error}
		}
		return nil
	}
	if p.tombstones.has(env.ID) {
		p.mu.Unlock()
		// 已终结请求的晚回包静默丢弃。
		return nil
	}
	p.mu.Unlock()
	return pluginapi.NewError(pluginapi.CodeProtocolError, "response for unknown request id")
}

func (p *peer) handleInboundNotify(env pluginapi.Envelope) error {
	p.mu.Lock()
	handshaked := p.handshaked
	p.mu.Unlock()
	if !handshaked {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "received notify before handshake")
	}
	if env.Op != pluginapi.OpCancel {
		// 宿主到插件只允许 cancel 通知；ui.publish 是 P->H 方向，方向错误即协议错。
		return pluginapi.NewError(pluginapi.CodeProtocolError, "invalid host-to-plugin notify op")
	}
	body, err := pluginapi.DecodeCancelBody(env.Body)
	if err != nil {
		return err
	}
	prefix, _, ok := pluginapi.ParseRequestID(body.RequestID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "host cancel notify may only cancel h: requests")
	}
	p.mu.Lock()
	cancel := p.activeInbound[body.RequestID]
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}
