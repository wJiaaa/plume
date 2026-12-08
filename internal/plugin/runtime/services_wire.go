// services_wire.go 负责将托管 Node、跨插件服务 DAG、高阶能力 capext、capgate 统一门禁与命令/提及/供应商子系统总装进 Runtime。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/providers"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/host/services"
	"plume/internal/plugin/runtime/agentbridge"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/plugin/runtime/noderuntime"
)

func (rt *Runtime) initSubsystems(cfg *pluginhost.Config) {
	if rt.dataDir != "" {
		rt.nodeRT = noderuntime.New(noderuntime.Config{
			DataDir:     rt.dataDir,
			BaseContext: rt.baseCtx,
		})
		if cfg.NodeBinaryResolver == nil {
			cfg.NodeBinaryResolver = rt.nodeRT.Resolver()
			rt.managedNodeActive = true
		}
	}
	rt.svcReg = services.NewRegistry()
	rt.obsHub = capext.NewObservationHub(func(pluginID string, body pluginapi.SessionEventBody) {
		if rt.host == nil {
			return
		}
		if err := rt.host.EmitSessionEventTo(pluginID, body); err != nil {
			var perr *pluginapi.Error
			if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited && perr.Code != pluginapi.CodePermissionDenied) {
				rt.reportError("observation:"+pluginID, err)
			}
		}
	})
	rt.initEngineAndProcSubsystems()
}

func (rt *Runtime) wireHostCallbacks() {
	if rt.host == nil {
		return
	}
	rt.svcRouter = services.NewRouter(rt.svcReg, rt.host)
	rt.cmdHub = extproviders.NewCommandHub(rt.host)
	rt.mentionHub = extproviders.NewMentionHub(rt.host)
	rt.wireEngineHostCallbacks()

	rt.host.SetServiceCallCallback(func(ctx context.Context, caller capgate.CallerIdentity, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error) {
		inject := rt.pluginInjectList(caller.PluginID)
		return rt.svcRouter.Route(ctx, caller, inject, req)
	})
	rt.host.SetProviderChangedCallback(func(pluginID string, body pluginapi.ProviderChangedBody) {
		if rt.baseCtx != nil && rt.baseCtx.Err() != nil {
			return
		}
		rt.mu.RLock()
		ph := rt.providerHub
		rt.mu.RUnlock()
		if ph != nil {
			ph.OnProviderChanged(pluginID, body)
		}
		if rt.agentReg != nil {
			rt.agentReg.OnProviderChanged(pluginID)
		}
		if rt.baseCtx == nil || rt.baseCtx.Err() == nil {
			rt.notifyProvidersChanged(pluginID)
		}
	})
	rt.host.SetStateSyncCallback(rt.handlePluginStateSync)
	rt.host.SetDiagnosticCallback(func(op, pluginID string, err error) {
		if op == "service_conflict" {
			return // reconcileServices 已统一经 reportError("service-conflict", ...) 上报，避免重复触发。
		}
		label := "host"
		if op != "" {
			label = "host:" + op
		}
		if pluginID != "" {
			label += ":" + pluginID
		}
		rt.reportError(label, err)
	})
}

func (rt *Runtime) pluginInjectList(pluginID string) []string {
	if rt == nil || rt.host == nil {
		return nil
	}
	for _, p := range rt.host.List().Plugins {
		if p.ID == pluginID {
			return append([]string(nil), p.Inject...)
		}
	}
	return nil
}

// BindProviderRegistry 将外部插件模型供应商源与本体 providers.Registry 绑定。
func (rt *Runtime) BindProviderRegistry(reg *providers.Registry) {
	if rt == nil || reg == nil || rt.host == nil {
		return
	}
	ph := extproviders.NewProviderHub(reg, rt.host)
	rt.mu.Lock()
	rt.providerHub = ph
	rt.mu.Unlock()
	rt.syncSubsystems()
}

// BindExtendedCapabilities 向能力网关路由器注册 SessionAccess、Steward 代管及模型/媒体/资源/Git/回收站处理器。
// 当 deps.ResourceBridge 未显式提供时默认装配委托至 Host.ListResources/ReadResource 的真实桥接，并立即同步清单声明资源。
func (rt *Runtime) BindExtendedCapabilities(deps capext.Deps) {
	if rt == nil || rt.capRouter == nil {
		return
	}
	if deps.DataDir == "" {
		deps.DataDir = rt.dataDir
	}
	if deps.ResourceBridge == nil && rt.host != nil {
		deps.ResourceBridge = hostResourceBridge{host: rt.host}
	}
	if deps.Agents == nil && rt.agentReg != nil {
		deps.Agents = rt.agentReg
	}
	rt.manifestResMu.Lock()
	capext.RegisterAll(rt.capRouter, deps)
	rt.mu.Lock()
	rt.resourceRouterBound = deps.Resources != nil
	rt.manifestResources = nil
	rt.mu.Unlock()
	rt.manifestResMu.Unlock()
	if deps.Resources != nil && rt.host != nil {
		rt.syncManifestResources(rt.host.List())
	}
}

// InvokeCapability 允许受信桌面 UI 桥接层（如 pluginui）以对应已启用外部插件身份经 capgate.Gate
// 走统一鉴权与滑动窗口限流读写 settings/store/human 等受控能力。
func (rt *Runtime) InvokeCapability(ctx context.Context, pluginID string, cap pluginapi.Capability, action, sessionID string, payload json.RawMessage) (json.RawMessage, error) {
	if rt == nil || rt.capGate == nil || rt.host == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	var entry *pluginhost.PluginEntry
	for _, p := range rt.host.List().Plugins {
		if p.ID == pid {
			cp := p
			entry = &cp
			break
		}
	}
	if entry == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "plugin not found")
	}
	if entry.Status != pluginhost.StatusEnabled || entry.UserDisabled {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin is disabled or unavailable")
	}
	st := rt.host.StewardState()
	caller := capgate.CallerIdentity{
		PluginID:      entry.ID,
		Generation:    entry.Generation,
		Origin:        string(entry.Origin),
		DirPath:       entry.Dir,
		Capabilities:  effectiveBridgeCapabilities(*entry, cap),
		Observe:       entry.Observe,
		Manage:        entry.Manage,
		StewardActive: st.Active && st.PluginID == entry.ID,
	}
	req := capgate.Request{
		Caller:     caller,
		Capability: cap,
		Action:     action,
		SessionID:  sessionID,
		Payload:    payload,
	}
	return rt.capGate.Invoke(ctx, req)
}

func effectiveBridgeCapabilities(entry pluginhost.PluginEntry, cap pluginapi.Capability) []pluginapi.CapabilityGrant {
	grants := make([]pluginapi.CapabilityGrant, len(entry.Capabilities))
	hasCap := false
	for i, g := range entry.Capabilities {
		cp := g
		cp.Domains = slices.Clone(g.Domains)
		cp.Binaries = slices.Clone(g.Binaries)
		grants[i] = cp
		if g.Name == cap {
			hasCap = true
		}
	}
	// 若插件声明了 settings 界面槽位，前端设置页通过受信 UI Bridge 读写自身 settings.json 仍受 capgate 限流保护。
	if !hasCap && entry.HasSettings && (cap == pluginapi.CapSettingsRead || cap == pluginapi.CapSettingsWrite) {
		grants = append(grants, pluginapi.CapabilityGrant{Name: cap})
	}
	return grants
}

// SetUIHTMLPublishCallback 绑定接收外部插件 HTML 视图增量事件推送的宿主回调。
func (rt *Runtime) SetUIHTMLPublishCallback(fn func(pluginID string, body pluginapi.UIPublishBody)) {
	if rt == nil || rt.host == nil {
		return
	}
	rt.host.SetUIHTMLPublishCallback(fn)
}

// SetUIHTMLPublishEventCallback 以纯标量签名桥接 HTML 视图事件广播与 state.sync 状态推送，避免应用壳层引入 pkg/pluginapi。
func (rt *Runtime) SetUIHTMLPublishEventCallback(fn func(pluginID, surfaceID, topic string, payload any)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.htmlEventCb = fn
	rt.mu.Unlock()
	if fn == nil {
		rt.SetUIHTMLPublishCallback(nil)
		return
	}
	rt.SetUIHTMLPublishCallback(func(pluginID string, body pluginapi.UIPublishBody) {
		var payload any
		if len(body.Payload) > 0 {
			if err := json.Unmarshal(body.Payload, &payload); err != nil {
				rt.reportError("ui.publish decode", err)
				return
			}
		}
		fn(pluginID, body.SurfaceID, body.Event, payload)
	})
}

// SetHostActionCallback 绑定接收外部插件 ui.host_action 请求的宿主回调。
func (rt *Runtime) SetHostActionCallback(fn func(ctx context.Context, pluginID string, req pluginapi.UIHostActionRequest) (json.RawMessage, error)) {
	if rt == nil || rt.host == nil {
		return
	}
	rt.host.SetHostActionCallback(fn)
}

// NodeRuntime 返回托管单一版本 Node 运行时管理器。
func (rt *Runtime) NodeRuntime() *noderuntime.Manager {
	if rt == nil {
		return nil
	}
	return rt.nodeRT
}

// ServiceRegistry 返回跨插件命名服务依赖图注册表。
func (rt *Runtime) ServiceRegistry() *services.Registry {
	if rt == nil {
		return nil
	}
	return rt.svcReg
}

// CommandHub 返回外部插件 `/` 与 `$` 动态命令聚合中心。
func (rt *Runtime) CommandHub() *extproviders.CommandHub {
	if rt == nil {
		return nil
	}
	return rt.cmdHub
}

// MentionHub 返回外部插件 200ms 硬超时 `@` 提及聚合中心。
func (rt *Runtime) MentionHub() *extproviders.MentionHub {
	if rt == nil {
		return nil
	}
	return rt.mentionHub
}

// ProviderHub 返回外部插件模型供应商源中心。
func (rt *Runtime) ProviderHub() *extproviders.ProviderHub {
	if rt == nil {
		return nil
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.providerHub
}

// ObservationHub 返回带 50ms 草稿节流的跨会话观察推送中心。
func (rt *Runtime) ObservationHub() *capext.ObservationHub {
	if rt == nil {
		return nil
	}
	return rt.obsHub
}

// HookAdapter 返回外部插件六大洋葱拦截钩子适配器。
func (rt *Runtime) HookAdapter() *agentbridge.HookAdapter {
	if rt == nil {
		return nil
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.hookAdapter
}

func (rt *Runtime) closeSubsystems() {
	if rt.obsHub != nil {
		rt.obsHub.Close()
	}
	rt.closeEngineAndProcSubsystems()
	rt.clearServiceLifecycleQueue()
}

func (rt *Runtime) notifyInstanceClosed(pluginID, instanceGen string) {
	if rt == nil {
		return
	}
	rt.mu.RLock()
	fn := rt.onInstanceClosed
	rt.mu.RUnlock()
	if fn != nil {
		fn(pluginID, instanceGen)
	}
}
