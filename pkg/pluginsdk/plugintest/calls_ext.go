// calls_ext.go 提供 Harness 面向供应商源、自定义资源、双层 UI 与异步事件通知的测试调用方法。
package plugintest

import (
	"encoding/json"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// ListProviders 调用插件 provider.list。
func (h *Harness) ListProviders() (pluginapi.ProviderListResponse, error) {
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpProviderList, json.RawMessage(`{}`))
	if err != nil {
		return pluginapi.ProviderListResponse{}, err
	}
	var out pluginapi.ProviderListResponse
	return out, json.Unmarshal(respBody, &out)
}

// SaveProvider 调用插件 provider.save。
func (h *Harness) SaveProvider(req pluginapi.ProviderSaveRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	_, err = h.sendRequest(ctx, pluginapi.OpProviderSave, body)
	return err
}

// RemoveProvider 调用插件 provider.remove。
func (h *Harness) RemoveProvider(req pluginapi.ProviderRemoveRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	_, err = h.sendRequest(ctx, pluginapi.OpProviderRemove, body)
	return err
}

// FailProvider 调用插件 provider.failed。
func (h *Harness) FailProvider(req pluginapi.ProviderFailedRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	_, err = h.sendRequest(ctx, pluginapi.OpProviderFailed, body)
	return err
}

// ListResources 调用插件 resource.list。
func (h *Harness) ListResources(req pluginapi.ResourceListRequest) (pluginapi.ResourceListResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.ResourceListResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpResourceList, body)
	if err != nil {
		return pluginapi.ResourceListResponse{}, err
	}
	var out pluginapi.ResourceListResponse
	return out, json.Unmarshal(respBody, &out)
}

// ReadResource 调用插件 resource.read。
func (h *Harness) ReadResource(req pluginapi.ResourceReadRequest) (pluginapi.ResourceReadResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.ResourceReadResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpResourceRead, body)
	if err != nil {
		return pluginapi.ResourceReadResponse{}, err
	}
	var out pluginapi.ResourceReadResponse
	return out, json.Unmarshal(respBody, &out)
}

// MountUI 向插件发送 ui.mount 视图挂载请求。
func (h *Harness) MountUI(req pluginapi.UIMountRequest) error {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	_, err = h.sendRequest(ctx, pluginapi.OpUIMount, body)
	return err
}

// UnmountUI 向插件发送 ui.unmount 视图卸载请求。
func (h *Harness) UnmountUI(body pluginapi.UIUnmountBody) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	_, err = h.sendRequest(ctx, pluginapi.OpUIUnmount, raw)
	return err
}

// CallUIRPC 模拟 HTML 前端经 Bridge 发起的 ui.rpc 后端调用。
func (h *Harness) CallUIRPC(req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	body, err := json.Marshal(req)
	if err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	respBody, err := h.sendRequest(ctx, pluginapi.OpUIRPC, body)
	if err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	var out pluginapi.UIRPCResponse
	return out, json.Unmarshal(respBody, &out)
}

// TriggerUIAction 模拟原生轻槽位交互或菜单动作触发（ui.action）。
func (h *Harness) TriggerUIAction(req pluginapi.UIActionRequest) error {
	if req.SessionID == "" {
		req.SessionID = h.sessionID
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := h.defaultTimeoutCtx()
	defer cancel()
	_, err = h.sendRequest(ctx, pluginapi.OpUIAction, body)
	return err
}

// EmitHook 向插件推送异步只读生命周期事件通知（hook.event）。
func (h *Harness) EmitHook(ev pluginapi.HookEvent) error {
	if ev.SessionID == "" {
		ev.SessionID = h.sessionID
	}
	if ev.EventID == "" {
		ev.EventID = "ev:1"
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return h.sendNotify(pluginapi.OpHookEvent, body)
}

// EmitSessionEvent 向插件推送会话观察通知（session.event）。
func (h *Harness) EmitSessionEvent(ev pluginapi.SessionEventBody) error {
	if ev.SessionID == "" {
		ev.SessionID = h.sessionID
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return h.sendNotify(pluginapi.OpSessionEvent, body)
}

// EmitStateSync 向插件推送控制通道状态同步通知（state.sync）。
func (h *Harness) EmitStateSync(body pluginapi.StateSyncBody) error {
	if len(body.Data) == 0 {
		body.Data = json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return h.sendNotify(pluginapi.OpStateSync, raw)
}
