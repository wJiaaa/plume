// 宿主侧入站协议帧路由：响应结算、插件反向能力请求拦截与声明式 UI/取消通知处理。
package pluginhost

import (
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func (t *hostTransport) handleFrame(env pluginapi.Envelope) error {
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

func (t *hostTransport) handleResponse(env pluginapi.Envelope) error {
	prefix, _, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin response must reference h: request id")
	}
	t.mu.Lock()
	ch, active := t.pending[env.ID]
	if active {
		delete(t.pending, env.ID)
		t.tombstones.add(env.ID)
		if t.activeToolCallID == env.ID {
			t.activeToolCallID = ""
		}
		if t.activeUIActionID == env.ID {
			t.activeUIActionID = ""
		}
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

func (t *hostTransport) handlePluginRequest(env pluginapi.Envelope) error {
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
	if len(t.inboundCaps) >= hostMaxInboundInflight {
		t.mu.Unlock()
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodeBusy, "too many in-flight plugin requests"))
		return nil
	}
	activeToolID := t.activeToolCallID
	t.mu.Unlock()

	if env.Op != pluginapi.OpCapabilityRequest {
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported plugin-to-host operation"))
		return nil
	}

	req, err := pluginapi.DecodeCapabilityRequest(env.Body)
	if err != nil {
		_ = t.sendPluginError(env.ID, toHostPluginErr(err, pluginapi.CodeInvalidArgument))
		return nil
	}
	if activeToolID == "" || req.ParentID != activeToolID {
		if t.cb.onCapabilityDeny != nil {
			t.cb.onCapabilityDeny()
		}
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability parentId is not an active tool.call"))
		return nil
	}

	// Wave 1 冻结策略：宿主始终拒绝所有特权能力请求，无论清单是否声明，零文件/命令/审批副作用。
	if t.cb.onCapabilityDeny != nil {
		t.cb.onCapabilityDeny()
	}
	_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability denied by host policy"))
	return nil
}

func (t *hostTransport) handlePluginNotify(env pluginapi.Envelope) error {
	switch env.Op {
	case pluginapi.OpCancel:
		body, err := pluginapi.DecodeCancelBody(env.Body)
		if err != nil {
			return err
		}
		prefix, _, ok := pluginapi.ParseRequestID(body.RequestID)
		if !ok || prefix != 'p' {
			return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin cancel notify may only cancel p: requests")
		}
		t.mu.Lock()
		cancel := t.inboundCaps[body.RequestID]
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil

	case pluginapi.OpUIPublish:
		pub, err := pluginapi.DecodeUIPublishBody(env.Body)
		if err != nil {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
			return nil
		}
		t.mu.Lock()
		validParent := (t.activeToolCallID != "" && pub.ParentID == t.activeToolCallID) ||
			(t.activeUIActionID != "" && pub.ParentID == t.activeUIActionID)
		t.mu.Unlock()

		if !validParent || !t.cb.allowUIPublish || t.cb.uiBatch == nil {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
			return nil
		}
		doc, err := uischema.Decode(pub.Document)
		if err != nil {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
			return nil
		}
		if !t.cb.uiBatch.Publish(t.cb.pluginID, t.cb.displayName, t.cb.generation, pub.Revision, doc, len(pub.Document)) {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
		}
		return nil

	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected notify op from plugin")
	}
}

func (t *hostTransport) sendPluginError(id string, perr *pluginapi.Error) error {
	return t.writer.enqueue(pluginapi.Envelope{
		V:     pluginapi.ProtocolVersion,
		Kind:  pluginapi.KindResponse,
		ID:    id,
		OK:    pluginapi.BoolPtr(false),
		Error: perr,
	}, true)
}
