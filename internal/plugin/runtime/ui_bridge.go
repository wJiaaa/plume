// ui_bridge.go 桥接桌面壳层与插件运行时的零 IPC 工具行规则同步、HostAction 转换、供应商变更通知与强类型会话实时运行态入口。
package pluginruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/runtime/capext"
)

// SessionLiveHub 是强类型会话实时运行态中心（复用 capext.SessionLiveHub，供 Shell 与 turnhost 统一接入）。
type SessionLiveHub = capext.SessionLiveHub

// LiveStatusInput 是单个会话当前由 UI 主线程采样的不可变状态头输入。
type LiveStatusInput = capext.LiveStatusInput

type uiBridgeCallbacks struct {
	toolLines               manifestRuleSyncer[uischema.ToolLineRule]
	skins                   manifestRuleSyncer[uischema.SkinManifest]
	replyTransforms         manifestRuleSyncer[uischema.ReplyTransformRule]
	onProvidersChanged      func(pluginID string)
	onEngineCommandsChanged func(pluginID string)
}

// InvokeUIRPC 将视图或静态命令发起的远端调用转发至目标插件后端。
func (rt *Runtime) InvokeUIRPC(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	if rt == nil || rt.host == nil {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.host.InvokeUIRPC(ctx, pluginID, instanceGeneration, mountSeq, req)
}

// MountUI 通知目标插件挂载 HTML 或原生视图槽位，返回初始响应与实际挂载成功实例的 instanceGenTag。
func (rt *Runtime) MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
	if rt == nil || rt.host == nil {
		return nil, "", pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.host.MountUI(ctx, pluginID, req)
}

// InstanceGeneration 返回指定插件当前活跃运行实例的唯一实例代际标签（未运行或不存在时返回 "", false）。
func (rt *Runtime) InstanceGeneration(pluginID string) (string, bool) {
	if rt == nil || rt.host == nil {
		return "", false
	}
	return rt.host.InstanceGeneration(strings.TrimSpace(pluginID))
}

// UnmountUI 通知目标插件卸载指定实例代际的视图槽位。
func (rt *Runtime) UnmountUI(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.host.UnmountUI(ctx, pluginID, instanceGeneration, body)
}

// StagedUIAssets 返回目标插件经校验的不可变 UI 静态资源暂存目录与清单摘要。
func (rt *Runtime) StagedUIAssets(pluginID string) (dir, generation string, assets []pluginapi.AssetDigest, ok bool) {
	if rt == nil || rt.host == nil {
		return "", "", nil, false
	}
	return rt.host.StagedUIAssets(pluginID)
}

// OnAction 异步在后台核对实例代际、表面与会话作用域并派发原生轻槽位 UI 动作，绝不在主 UI 线程阻塞等待 IPC。
func (rt *Runtime) OnAction(owner, generation, surfaceID, sessionID string, event uischema.ActionEvent) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	parent := rt.workerBaseCtx()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		err := rt.host.DispatchActionForGeneration(ctx, owner, generation, surfaceID, sessionID, event)
		if err != nil {
			rt.reportError("action", err)
		}
		rt.notifyActionResult(owner, generation, surfaceID, sessionID, event.DocumentID, event.Revision, err == nil)
	}()
	return nil
}

func (rt *Runtime) verifyHostActionGesture(ctx context.Context, pluginID string, req pluginapi.UIHostActionRequest, act uischema.HostAction) error {
	rt.mu.RLock()
	verifier := rt.hostActionGestureVerifier
	rt.mu.RUnlock()
	if verifier == nil {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("host action %q gesture verifier not configured", act.Kind))
	}
	generation := pluginhost.HostActionGeneration(ctx)
	surfaceID := strings.TrimSpace(req.SurfaceID)
	token := strings.TrimSpace(act.GestureToken)
	if token == "" || !verifier(pluginID, generation, surfaceID, string(act.Kind), strings.TrimSpace(act.Target), token) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("host action %q gesture verification failed", act.Kind))
	}
	return nil
}

// AttachToolLineRules 绑定零 IPC 工具行摘要规则同步目标（通常接入 plugin/runtime/rules.Store.SetToolLineRules）。
// 传入非 nil 回调时立即同步一次当前已验证目录的全部 tool_line 规则。
func (rt *Runtime) AttachToolLineRules(fn func(owner string, rules []uischema.ToolLineRule)) {
	attachManifestRules(rt, &rt.uiBridge.toolLines, fn, rt.extractToolLineRules)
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
		if act.RequiresGesture() {
			if err := rt.verifyHostActionGesture(ctx, pluginID, req, act); err != nil {
				return nil, err
			}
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

// SetEngineCommandsChangedCallback 绑定外部引擎按工作目录斜杠命令缓存就绪后的轻量刷新回调。
func (rt *Runtime) SetEngineCommandsChangedCallback(fn func(pluginID string)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.uiBridge.onEngineCommandsChanged = fn
	rt.mu.Unlock()
}

// HasReadyLiveObservers 快速判断当前是否存在至少一个已 Ready 且通过授权的 session.live 观察者。
// 供 Shell UI 主线程在扫描 state.App 之前执行零遍历短路。
func (rt *Runtime) HasReadyLiveObservers() bool {
	if rt == nil || rt.host == nil || rt.IsClosed() {
		return false
	}
	return rt.host.HasReadyLiveObservers()
}

// EmitSessionLiveTo 向指定已就绪且通过观察权限核验的插件定向投递一帧强类型会话实时运行态帧。
// 绝不冷启休眠插件，且由宿主按观察者权限自动校验归属与正文剥离。
func (rt *Runtime) EmitSessionLiveTo(pluginID string, frame pluginapi.SessionLiveFrame) error {
	if rt == nil || rt.host == nil || rt.IsClosed() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin runtime unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId is required")
	}
	owner := rt.lookupTrustedSessionOwner(context.Background(), frame.SessionID)
	err := rt.host.EmitSessionLiveTo(pid, 0, frame, owner)
	if err != nil {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited && perr.Code != pluginapi.CodePermissionDenied) {
			rt.reportError("session.live:"+pid, err)
		}
	}
	return err
}

func (rt *Runtime) notifyProvidersChanged(pluginID string) {
	if rt == nil || rt.IsClosed() {
		return
	}
	rt.mu.RLock()
	fn := rt.uiBridge.onProvidersChanged
	rt.mu.RUnlock()
	if fn != nil && !rt.IsClosed() {
		fn(pluginID)
	}
}

func (rt *Runtime) notifyEngineCommandsChanged(pluginID string) {
	if rt == nil {
		return
	}
	rt.mu.RLock()
	fn := rt.uiBridge.onEngineCommandsChanged
	rt.mu.RUnlock()
	if fn != nil {
		fn(pluginID)
	}
}

func (rt *Runtime) syncToolLineRules(pluginID string, active bool, slots []pluginapi.UISlotDecl, deferred *syncDeferredWork) {
	cb, errs := collectManifestRuleSync(rt, &rt.uiBridge.toolLines, pluginID, active, slots, rt.extractToolLineRules)
	appendManifestRuleSync(deferred, cb, errs)
}

func (rt *Runtime) extractToolLineRules(slots []pluginapi.UISlotDecl) ([]uischema.ToolLineRule, []syncDeferredError) {
	var rules []uischema.ToolLineRule
	var errs []syncDeferredError
	for _, slot := range slots {
		if slot.Kind != pluginapi.UISlotToolLine {
			continue
		}
		if raw := bytes.TrimSpace(slot.ToolLine); len(raw) > 0 && string(raw) != "null" {
			var rule uischema.ToolLineRule
			if err := json.Unmarshal(raw, &rule); err != nil {
				errs = append(errs, syncDeferredError{op: "tool_line decode", err: err})
				continue
			}
			if err := rule.Validate(); err != nil {
				errs = append(errs, syncDeferredError{op: "tool_line validate", err: err})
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
				errs = append(errs, syncDeferredError{op: "tool_line validate", err: err})
				continue
			}
			rules = append(rules, rule)
		}
	}
	return rules, errs
}

func (rt *Runtime) pruneRemovedToolLineOwners(seenIDs map[string]struct{}, deferred *syncDeferredWork) {
	appendManifestRuleSync(deferred, collectManifestRulePrune(rt, &rt.uiBridge.toolLines, seenIDs), nil)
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
			act = uischema.HostAction{Kind: actionKind, Payload: obj, GestureToken: gestureToken}
			if t, ok := obj["target"].(string); ok {
				act.Target = strings.TrimSpace(t)
			}
		}
	} else {
		act = uischema.HostAction{Kind: actionKind, GestureToken: gestureToken}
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
