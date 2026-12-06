// ui_bridge.go 桥接桌面壳层与插件运行时的零 IPC 工具行规则同步、HostAction 转换、供应商变更通知与跨会话观察投递。
package pluginruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/ui/engines/pluginsurface"
)

type uiBridgeCallbacks struct {
	setToolLineRules   func(owner string, rules []uischema.ToolLineRule)
	onProvidersChanged func(pluginID string)
	toolLineOwners     map[string]struct{}
}

// InvokeUIRPC 将 HTML 插件视图发起的远端调用转发至目标插件后端。
func (rt *Runtime) InvokeUIRPC(ctx context.Context, pluginID string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	if rt == nil || rt.host == nil {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.host.InvokeUIRPC(ctx, pluginID, req)
}

// MountUI 通知目标插件挂载 HTML 或原生视图槽位。
func (rt *Runtime) MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, error) {
	if rt == nil || rt.host == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.host.MountUI(ctx, pluginID, req)
}

// UnmountUI 通知目标插件卸载指定视图槽位。
func (rt *Runtime) UnmountUI(ctx context.Context, pluginID string, body pluginapi.UIUnmountBody) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.host.UnmountUI(ctx, pluginID, body)
}

// StagedUIAssets 返回目标插件经校验的不可变 UI 静态资源暂存目录与清单摘要。
func (rt *Runtime) StagedUIAssets(pluginID string) (dir, generation string, assets []pluginapi.AssetDigest, ok bool) {
	if rt == nil || rt.host == nil {
		return "", "", nil, false
	}
	return rt.host.StagedUIAssets(pluginID)
}

// OnAction 异步在后台核对实例代际并派发原生轻槽位 UI 动作，绝不在主 UI 线程阻塞等待 IPC。
func (rt *Runtime) OnAction(owner, generation string, event uischema.ActionEvent) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	parent := rt.workerBaseCtx()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		if err := rt.host.DispatchActionForGeneration(ctx, owner, generation, event); err != nil {
			rt.reportError("action", err)
		}
	}()
	return nil
}

func (rt *Runtime) deliverSnapshot(docs []pluginhost.PublishedDocument) {
	rt.mu.RLock()
	setter := rt.setSurfaces
	rt.mu.RUnlock()
	if setter == nil {
		return
	}
	if len(docs) == 0 {
		setter(nil)
		return
	}
	surfaces := make([]pluginsurface.Surface, len(docs))
	for i, d := range docs {
		surfaces[i] = pluginsurface.Surface{
			Owner:      d.PluginID,
			OwnerName:  d.DisplayName,
			Generation: d.Generation,
			Revision:   d.Revision,
			Document:   d.Document,
		}
	}
	setter(surfaces)
}

func (rt *Runtime) dispatchHTMLEvent(pluginID, surfaceID, topic string, payload any) {
	if rt == nil {
		return
	}
	rt.mu.RLock()
	fn := rt.htmlEventCb
	rt.mu.RUnlock()
	if fn != nil {
		fn(pluginID, surfaceID, topic, payload)
	}
}

// AttachToolLineRules 绑定零 IPC 工具行摘要规则同步目标（通常接入 pluginsurface.State.SetToolLineRules）。
// 传入非 nil 回调时立即同步一次当前已验证目录的全部 tool_line 规则。
func (rt *Runtime) AttachToolLineRules(fn func(owner string, rules []uischema.ToolLineRule)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.uiBridge.setToolLineRules = fn
	rt.mu.Unlock()
	if fn == nil || rt.host == nil {
		return
	}
	cat := rt.host.List()
	seenIDs := make(map[string]struct{}, len(cat.Plugins))
	for _, p := range cat.Plugins {
		seenIDs[p.ID] = struct{}{}
		active := p.Status == pluginhost.StatusEnabled && !p.UserDisabled
		rt.syncToolLineRules(p.ID, active, p.UISlots)
	}
	rt.pruneRemovedToolLineOwners(seenIDs)
}

// SetHostActionBridge 以 uischema.HostAction 契约桥接外部插件 ui.host_action 请求，执行严格解码与校验后转发至桌面壳层。
func (rt *Runtime) SetHostActionBridge(fn func(ctx context.Context, pluginID string, act uischema.HostAction) (json.RawMessage, error)) {
	if rt == nil {
		return
	}
	if fn == nil {
		rt.SetHostActionCallback(nil)
		return
	}
	rt.SetHostActionCallback(func(ctx context.Context, pluginID string, req pluginapi.UIHostActionRequest) (json.RawMessage, error) {
		act, err := decodeHostActionRequest(req)
		if err != nil {
			return nil, err
		}
		return fn(ctx, pluginID, act)
	})
}

// SetProvidersChangedCallback 绑定外部插件供应商源注册、注销或推送 provider.changed 通知后的宿主刷新回调。
func (rt *Runtime) SetProvidersChangedCallback(fn func(pluginID string)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.uiBridge.onProvidersChanged = fn
	rt.mu.Unlock()
}

// PublishObservationEvent 向跨会话观察中心投递会话事件或草稿流快照；草稿流自动经 50ms 节流合批窗口投递。
func (rt *Runtime) PublishObservationEvent(kind, sessionID, text string, isDraft bool) {
	if rt == nil || rt.obsHub == nil {
		return
	}
	eventKind := strings.TrimSpace(kind)
	sid := strings.TrimSpace(sessionID)
	if eventKind == "" || sid == "" {
		return
	}
	body := pluginapi.SessionEventBody{
		Event:     eventKind,
		SessionID: sid,
	}
	if isDraft {
		lower := strings.ToLower(eventKind)
		if lower != "draft" && !strings.HasPrefix(lower, "draft.") {
			body.Event = "draft." + eventKind
		}
		body.Draft = text
	} else if text != "" {
		raw, err := json.Marshal(map[string]any{"text": text})
		if err != nil {
			rt.reportError("observation encode", err)
			return
		}
		body.Payload = raw
	}
	rt.obsHub.Publish(body)
}

func (rt *Runtime) notifyProvidersChanged(pluginID string) {
	if rt == nil {
		return
	}
	rt.mu.RLock()
	fn := rt.uiBridge.onProvidersChanged
	rt.mu.RUnlock()
	if fn != nil {
		fn(pluginID)
	}
}

func (rt *Runtime) syncToolLineRules(pluginID string, active bool, slots []pluginapi.UISlotDecl) {
	if rt == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	rt.mu.RLock()
	setter := rt.uiBridge.setToolLineRules
	rt.mu.RUnlock()
	if setter == nil {
		return
	}
	if !active {
		rt.trackToolLineOwner(pid, false)
		setter(pid, nil)
		return
	}
	rules := rt.extractToolLineRules(slots)
	if len(rules) == 0 {
		rt.trackToolLineOwner(pid, false)
		setter(pid, nil)
		return
	}
	rt.trackToolLineOwner(pid, true)
	setter(pid, rules)
}

func (rt *Runtime) extractToolLineRules(slots []pluginapi.UISlotDecl) []uischema.ToolLineRule {
	var rules []uischema.ToolLineRule
	for _, slot := range slots {
		if slot.Kind != pluginapi.UISlotToolLine {
			continue
		}
		if raw := bytes.TrimSpace(slot.ToolLine); len(raw) > 0 && string(raw) != "null" {
			var rule uischema.ToolLineRule
			if err := json.Unmarshal(raw, &rule); err != nil {
				rt.reportError("tool_line decode", err)
				continue
			}
			if err := rule.Validate(); err != nil {
				rt.reportError("tool_line validate", err)
				continue
			}
			rules = append(rules, rule)
			continue
		}
		title := strings.TrimSpace(slot.Title)
		if title == "" || len(slot.Tools) == 0 {
			continue
		}
		for _, tool := range slot.Tools {
			rule := uischema.ToolLineRule{
				Tool: strings.TrimSpace(tool),
				Verb: title,
			}
			if err := rule.Validate(); err != nil {
				rt.reportError("tool_line validate", err)
				continue
			}
			rules = append(rules, rule)
		}
	}
	return rules
}

func (rt *Runtime) trackToolLineOwner(pluginID string, present bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if present {
		if rt.uiBridge.toolLineOwners == nil {
			rt.uiBridge.toolLineOwners = make(map[string]struct{})
		}
		rt.uiBridge.toolLineOwners[pluginID] = struct{}{}
		return
	}
	delete(rt.uiBridge.toolLineOwners, pluginID)
}

func (rt *Runtime) pruneRemovedToolLineOwners(seenIDs map[string]struct{}) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	setter := rt.uiBridge.setToolLineRules
	var stale []string
	for id := range rt.uiBridge.toolLineOwners {
		if _, ok := seenIDs[id]; !ok {
			stale = append(stale, id)
			delete(rt.uiBridge.toolLineOwners, id)
		}
	}
	rt.mu.Unlock()
	if setter == nil {
		return
	}
	for _, id := range stale {
		setter(id, nil)
	}
}

func decodeHostActionRequest(req pluginapi.UIHostActionRequest) (uischema.HostAction, error) {
	actionKind := uischema.HostActionKind(strings.TrimSpace(req.Action))
	gestureToken := strings.TrimSpace(req.GestureToken)

	var act uischema.HostAction
	raw := bytes.TrimSpace(req.Payload)
	if len(raw) > 0 && string(raw) != "null" {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid host action payload JSON: %v", err))
		}
		if _, hasKind := obj["kind"]; hasKind {
			decoded, err := uischema.DecodeHostAction(raw)
			if err != nil {
				return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
			}
			if actionKind != "" && decoded.Kind != actionKind {
				return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "host action kind mismatch")
			}
			act = decoded
			if act.GestureToken == "" {
				act.GestureToken = gestureToken
			}
		} else {
			act = uischema.HostAction{
				Kind:         actionKind,
				Payload:      obj,
				GestureToken: gestureToken,
			}
			if t, ok := obj["target"].(string); ok {
				act.Target = strings.TrimSpace(t)
			}
		}
	} else {
		act = uischema.HostAction{
			Kind:         actionKind,
			GestureToken: gestureToken,
		}
	}

	if act.Target == "" {
		switch act.Kind {
		case uischema.HostActionOpenSession, uischema.HostActionDraftInSession, uischema.HostActionSend:
			act.Target = strings.TrimSpace(req.SessionID)
		case uischema.HostActionOpenPanel, uischema.HostActionClosePanel, uischema.HostActionResize:
			act.Target = strings.TrimSpace(req.SurfaceID)
		}
	}
	if act.RequiresGesture() && act.GestureToken == "" {
		return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("host action %q requires gestureToken", act.Kind))
	}
	if err := act.Validate(); err != nil {
		return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
	return act, nil
}
