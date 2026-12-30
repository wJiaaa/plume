// transport_inbound_notify.go 处理插件发往宿主的全部入站通知（cancel / tool.progress / tools.sync / provider.changed / state.sync / ui.publish / engine.turn_event）。
package transport

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/host/uibatch"
)

func (t *HostTransport) handlePluginNotify(env pluginapi.Envelope) error {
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

	case pluginapi.OpToolProgress:
		t.handleToolProgress(env.Body)
		return nil

	case pluginapi.OpToolsSync:
		t.handleToolsSync(env.Body)
		return nil

	case pluginapi.OpProviderChanged:
		var body pluginapi.ProviderChangedBody
		if err := decodeStrictBody(env.Body, &body, pluginapi.CodeInvalidArgument); err == nil && t.cb.OnProviderChanged != nil {
			t.cb.OnProviderChanged(body)
		}
		return nil

	case pluginapi.OpStateSync:
		body, err := pluginapi.DecodeStateSyncBody(env.Body)
		if err == nil && t.cb.OnStateSync != nil {
			t.cb.OnStateSync(body)
		}
		return nil

	case pluginapi.OpUIPublish:
		t.handleUIPublish(env.Body)
		return nil

	case pluginapi.OpEngineTurnEvent:
		t.handleEngineTurnEvent(env.Body)
		return nil

	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected notify op from plugin")
	}
}

func (t *HostTransport) handleToolsSync(raw json.RawMessage) {
	caller := t.callerIdentity()
	gate, _ := t.cb.CapabilityRouter.(*capgate.Gate)
	if err := gate.AllowToolsSync(caller); err != nil {
		// 通知没有响应帧，拒绝时只审计身份和原因，避免把载荷写入日志或中断其他请求。
		if denial, ok := err.(*pluginapi.Error); ok && denial.Code == pluginapi.CodePermissionDenied {
			if t.cb.OnCapabilityDeny != nil {
				t.cb.OnCapabilityDeny()
			}
			log.Printf("plugin host tools.sync [%s]: %v", caller.PluginID, err)
		}
		return
	}
	body, err := pluginapi.DecodeToolsSync(raw)
	if err == nil && t.cb.OnToolsSync != nil {
		t.cb.OnToolsSync(body.Tools)
	}
}

func (t *HostTransport) handleToolProgress(raw json.RawMessage) {
	prog, err := pluginapi.DecodeToolProgress(raw)
	if err != nil {
		return
	}
	t.mu.Lock()
	entry := t.toolCalls[prog.CallID]
	var onProgress func(pluginapi.ToolProgress)
	if entry != nil {
		onProgress = entry.onProgress
	}
	t.mu.Unlock()

	if onProgress != nil {
		onProgress(prog)
	}
}

func (t *HostTransport) handleUIPublish(raw json.RawMessage) {
	pub, err := pluginapi.DecodeUIPublishBody(raw)
	if err != nil {
		t.notifyUIDrop()
		return
	}
	pub.SurfaceID = strings.TrimSpace(pub.SurfaceID)
	pub.SlotID = strings.TrimSpace(pub.SlotID)
	handled := false
	if len(pub.Document) > 0 {
		handled = true
		if !t.cb.AllowUIPublish || t.cb.UIBatch == nil {
			t.notifyUIDrop()
		} else {
			doc, derr := uischema.DecodeDocument(pub.Document)
			sid, scopeOK := uibatch.ParseSessionScopeFromSurfaceID(pub.SurfaceID)
			if derr != nil || !scopeOK || !t.cb.UIBatch.PublishForSession(
				t.cb.PluginID, t.cb.DisplayName, t.cb.Generation,
				pub.SurfaceID, sid, pub.SlotID,
				pub.Revision, doc, len(pub.Document),
			) {
				t.notifyUIDrop()
			}
		}
	}
	if pub.Event != "" {
		handled = true
		if !t.cb.AllowUIPublish || t.cb.OnUIHTMLPublish == nil {
			t.notifyUIDrop()
		} else {
			t.enqueueUIHTMLPublish(pub)
		}
	}
	if !handled {
		t.notifyUIDrop()
	}
}

// enqueueUIHTMLPublish 将视图事件投递至单实例有界 FIFO 队列，既保持事件严格有序，又防止慢 UI 回调卡死 readStdoutLoop。
func (t *HostTransport) enqueueUIHTMLPublish(pub pluginapi.UIPublishBody) {
	if t.closedCh == nil {
		// 因为未经 NewHostTransport 构造的白盒测试实例没有生命周期 closedCh，所以直接同步回调避免后台协程泄漏。
		t.cb.OnUIHTMLPublish(pub)
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.notifyUIDrop()
		return
	}
	ch := t.uiHTMLCh
	if ch == nil {
		ch = make(chan pluginapi.UIPublishBody, hostUIHTMLPublishQueueCapacity)
		done := make(chan struct{})
		t.uiHTMLCh = ch
		t.uiHTMLDone = done
		go t.dispatchUIHTMLLoop(ch, done)
	}
	t.mu.Unlock()

	select {
	case <-t.closedCh:
		t.notifyUIDrop()
	case ch <- pub:
	default:
		t.notifyUIDrop()
	}
}

func (t *HostTransport) dispatchUIHTMLLoop(ch <-chan pluginapi.UIPublishBody, done chan struct{}) {
	defer close(done)
	for {
		select {
		case <-t.closedCh:
			return
		default:
		}
		select {
		case <-t.closedCh:
			return
		case pub := <-ch:
			t.cb.OnUIHTMLPublish(pub)
		}
	}
}

func (t *HostTransport) notifyUIDrop() {
	if t.cb.OnUIDrop != nil {
		t.cb.OnUIDrop()
	}
}
