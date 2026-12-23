// 宿主外部插件目录查询、四通道并发工具/钩子/命令/提及/供应商/资源/服务派发与异步事件广播。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/transport"
	"plume/internal/plugin/host/trust"
)

type channelSlot int

const (
	slotTool channelSlot = iota
	slotHook
	slotUIEvent
)

// List 返回当前已验证目录的不可变只读快照，绝不触发磁盘扫描或进程启动。
func (h *Host) List() Catalog {
	h.mu.RLock()
	cat := h.catalog
	h.mu.RUnlock()
	return cloneCatalog(cat)
}

// SnapshotSeq 返回宿主目录快照单调递增版本号（零锁原子读，用于与运行时槽位缓存保持实时同步）。
func (h *Host) SnapshotSeq() uint64 {
	if h == nil {
		return 0
	}
	return h.snapshotSeqAtomic.Load()
}

// Call 按 pluginID/localName 调用外部插件工具，是 CallToolWithContext 的便捷包装。
func (h *Host) Call(ctx context.Context, qualifiedTool string, input json.RawMessage) (pluginapi.ToolResult, error) {
	return h.CallToolWithContext(ctx, qualifiedTool, pluginapi.ToolCall{Input: input}, nil)
}

// CallToolWithContext 携带完整 v2 调用上下文与可选进度流回调执行外部插件工具，
// 覆盖 JSON Schema 校验、有界工具并发信号量（满槽返回可重试 busy）、按需单飞冷启动、隔离边界与熔断。
func (h *Host) CallToolWithContext(
	ctx context.Context,
	qualifiedTool string,
	call pluginapi.ToolCall,
	onProgress func(pluginapi.ToolProgress),
) (pluginapi.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pluginID, localName, ok := splitQualifiedTool(qualifiedTool)
	if !ok {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "invalid qualified tool name")
	}
	if len(call.Input) == 0 {
		call.Input = json.RawMessage(`{}`)
	}

	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return pluginapi.ToolResult{}, err
	}

	ep.mu.Lock()
	cand, cerr := ep.checkCallableLocked()
	if cerr != nil {
		ep.mu.Unlock()
		return pluginapi.ToolResult{}, cerr
	}
	candSnap := *cand
	canonical := localName
	if mapped, isAlias := ep.toolAliases[localName]; isAlias {
		canonical = mapped
	}
	td, toolExists := ep.tools[canonical]
	ep.mu.Unlock()
	if !toolExists {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("tool %q not found", localName))
	}
	if _, lerr := h.selectLauncherFor(&candSnap); lerr != nil {
		return pluginapi.ToolResult{}, lerr
	}
	// 批准共享域只发给内置插件：旧版外部插件严格解码 tool.call，多一个不认识的字段就会拒收这次调用。
	if candSnap.Origin != OriginBuiltin {
		call.ApprovalScope = ""
	}
	if err := pluginapi.ValidateJSONValue(td.InputSchema, call.Input); err != nil {
		return pluginapi.ToolResult{}, err
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}

	capMs := td.TimeoutMs
	if capMs == 0 {
		capMs = pluginapi.DefaultToolTimeoutMs
	}
	if onProgress != nil && capMs < pluginapi.MaxTimeoutMs {
		capMs = pluginapi.MaxTimeoutMs
	}
	totalBudgetMs := transport.EffectiveBudgetMs(ctx, capMs)
	if totalBudgetMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
	}
	callCtx, cancelCall := context.WithTimeout(ctx, time.Duration(totalBudgetMs)*time.Millisecond)
	defer cancelCall()

	isProbe, cbErr := ep.acquireBreakerProbe()
	if cbErr != nil {
		return pluginapi.ToolResult{}, cbErr
	}
	inst, startErr := ep.ensureReadyInstance(ctx, callCtx, isProbe)
	if startErr != nil {
		return pluginapi.ToolResult{}, startErr
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "call cancelled before dispatch")
	}
	if !inst.tryAcquireTool() {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeBusy, "plugin tool concurrency limit reached")
	}

	call.Tool = canonical
	callToken := fmt.Sprintf("call:%s:%d:%d", ep.id, inst.pid, h.clock.Now().UnixNano())
	res, callErr := inst.transport.CallTool(callCtx, call, onProgress)
	if callErr != nil {
		inst.releaseTool(false)
		h.handleCallError(ctx, callCtx, ep, inst, isProbe, callErr, callToken, true)
		return pluginapi.ToolResult{}, transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	ep.recordCallSuccess(isProbe)
	inst.releaseTool(true)
	return res, nil
}

// Intercept 在同步钩子通道向指定插件发送分阶段洋葱拦截请求（hook.intercept）。
// 若清单为该拦截器声明了合法 TimeoutMs，则采用该预算（兼容 PhaseBoth 覆盖 Before/After），否则沿用既有默认预算。
func (h *Host) Intercept(ctx context.Context, pluginID string, req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error) {
	budgetMs := h.resolveInterceptorTimeoutMs(pluginID, req.Hook, req.Phase)
	return dispatchChannelRPC(h, ctx, pluginID, slotHook, budgetMs, "ic", func(c context.Context, inst *runningInstance) (pluginapi.HookInterceptResponse, error) {
		return inst.transport.Intercept(c, req)
	})
}

func (h *Host) resolveInterceptorTimeoutMs(pluginID string, hook pluginapi.InterceptorHook, phase pluginapi.InterceptorPhase) int {
	fallback := defaultInterceptTimeoutMs
	if hook == pluginapi.InterceptPromptSubmit {
		fallback = defaultPromptSubTimeoutMs
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return fallback
	}
	ep.mu.Lock()
	var decls []pluginapi.InterceptorDecl
	if ep.activeInst != nil {
		decls = ep.activeInst.manifest.Interceptors
	} else if ep.current != nil {
		decls = ep.current.Manifest.Interceptors
	}
	ep.mu.Unlock()
	for _, d := range decls {
		if d.Hook != hook || d.TimeoutMs <= 0 {
			continue
		}
		if d.Phase == phase || (d.Phase == pluginapi.PhaseBoth && (phase == pluginapi.PhaseBefore || phase == pluginapi.PhaseAfter)) {
			return min(d.TimeoutMs, pluginapi.MaxInterceptorTimeoutMs)
		}
	}
	return fallback
}

// ListCommands 在同步钩子通道查询指定插件动态注册的命令列表（command.list）。
func (h *Host) ListCommands(ctx context.Context, pluginID string) (pluginapi.CommandListResponse, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultInterceptTimeoutMs, "cmdl", func(c context.Context, inst *runningInstance) (pluginapi.CommandListResponse, error) {
		return inst.transport.ListCommands(c)
	})
}

// ExecCommand 在工具通道执行指定插件注册的 / 或 $ 命令（command.exec）。
func (h *Host) ExecCommand(ctx context.Context, pluginID string, req pluginapi.CommandExecRequest) (pluginapi.CommandExecResponse, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotTool, defaultCommandTimeoutMs, "cmdx", func(c context.Context, inst *runningInstance) (pluginapi.CommandExecResponse, error) {
		return inst.transport.ExecCommand(c, req)
	})
}

// QueryMention 在同步钩子通道向指定插件查询 @ 提及候选列表（mention.query，200ms 预算）。
func (h *Host) QueryMention(ctx context.Context, pluginID string, req pluginapi.MentionQueryRequest) (pluginapi.MentionQueryResponse, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultMentionTimeoutMs, "ment", func(c context.Context, inst *runningInstance) (pluginapi.MentionQueryResponse, error) {
		return inst.transport.QueryMention(c, req)
	})
}

// ListProviders 在同步钩子通道拉取指定插件提供的模型供应商列表（provider.list）。
func (h *Host) ListProviders(ctx context.Context, pluginID string) (pluginapi.ProviderListResponse, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultProviderTimeoutMs, "prvl", func(c context.Context, inst *runningInstance) (pluginapi.ProviderListResponse, error) {
		return inst.transport.ListProviders(c)
	})
}

// SaveProvider 在同步钩子通道向指定插件保存模型供应商配置（provider.save）。
func (h *Host) SaveProvider(ctx context.Context, pluginID string, req pluginapi.ProviderSaveRequest) (json.RawMessage, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultProviderTimeoutMs, "prvs", func(c context.Context, inst *runningInstance) (json.RawMessage, error) {
		return inst.transport.SaveProvider(c, req)
	})
}

// RemoveProvider 在同步钩子通道请求指定插件移除模型供应商（provider.remove，含远端令牌吊销重试预算）。
func (h *Host) RemoveProvider(ctx context.Context, pluginID string, req pluginapi.ProviderRemoveRequest) error {
	_, err := dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultProviderRemoveTimeoutMs, "prvr", func(c context.Context, inst *runningInstance) (struct{}, error) {
		return struct{}{}, inst.transport.RemoveProvider(c, req)
	})
	return err
}

// NotifyProviderFailed 在同步钩子通道向指定插件通报模型供应商终局失败（provider.failed）。
func (h *Host) NotifyProviderFailed(ctx context.Context, pluginID string, req pluginapi.ProviderFailedRequest) error {
	_, err := dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultProviderTimeoutMs, "prvf", func(c context.Context, inst *runningInstance) (struct{}, error) {
		return struct{}{}, inst.transport.NotifyProviderFailed(c, req)
	})
	return err
}

// FetchProviderToken 在工具通道向指定插件按需获取模型供应商的运行期认证令牌（provider.token）。
func (h *Host) FetchProviderToken(ctx context.Context, pluginID string, req pluginapi.ProviderTokenRequest) (pluginapi.ProviderTokenResponse, error) {
	return dispatchChannelRPC(
		h, ctx, pluginID, slotTool, defaultProviderTokenTimeoutMs, "prvt",
		func(c context.Context, inst *runningInstance) (pluginapi.ProviderTokenResponse, error) {
			return inst.transport.FetchProviderToken(c, req)
		},
	)
}

// ListResources 在界面与事件通道枚举指定插件暴露的只读自定义资源（resource.list）。
func (h *Host) ListResources(ctx context.Context, pluginID string, req pluginapi.ResourceListRequest) (pluginapi.ResourceListResponse, error) {
	return dispatchChannelRPC(
		h, ctx, pluginID, slotUIEvent, defaultResourceTimeoutMs, "resl",
		func(c context.Context, inst *runningInstance) (pluginapi.ResourceListResponse, error) {
			return inst.transport.ListResources(c, req)
		},
	)
}

// ReadResource 在界面与事件通道读取指定插件提供的只读自定义资源内容（resource.read）。
func (h *Host) ReadResource(ctx context.Context, pluginID string, req pluginapi.ResourceReadRequest) (pluginapi.ResourceReadResponse, error) {
	return dispatchChannelRPC(
		h, ctx, pluginID, slotUIEvent, defaultResourceTimeoutMs, "resr",
		func(c context.Context, inst *runningInstance) (pluginapi.ResourceReadResponse, error) {
			return inst.transport.ReadResource(c, req)
		},
	)
}

// CallService 在界面与事件通道调用指定插件暴露的命名服务（service.call）。
func (h *Host) CallService(ctx context.Context, pluginID string, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, defaultServiceTimeoutMs, "svc", func(c context.Context, inst *runningInstance) (pluginapi.ServiceCallResponse, error) {
		return inst.transport.CallService(c, req)
	})
}

// HasEventSubscribers 在读锁下快速判断是否存在至少一个已启用且处于活跃 Ready 态并订阅 ev 的外部或内置实例；
// 当 ev 为 EventTelemetry 时，额外复核清单与活跃实例均已声明 CapTelemetryObserve 能力。
func (h *Host) HasEventSubscribers(ev pluginapi.EventHook) bool {
	if h == nil || h.closed.Load() || !pluginapi.ValidEventHook(ev) {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed.Load() {
		return false
	}
	for _, ep := range h.externals {
		ep.mu.Lock()
		ready := ep.state == StateReady && ep.activeInst != nil && canReceiveHookEventLocked(ep, ev)
		ep.mu.Unlock()
		if ready {
			return true
		}
	}
	return false
}

func eventRequiresSessionsRead(ev pluginapi.EventHook) bool {
	return ev == pluginapi.EventSessionWorkspaceChanged || ev == pluginapi.EventTurnRecovered
}

func eventCarriesPathSnapshot(ev pluginapi.EventHook) bool {
	return ev == pluginapi.EventSessionOpened || ev == pluginapi.EventSessionArchived || ev == pluginapi.EventSessionDeleted
}

func externalHasCapLocked(ep *externalPlugin, cap pluginapi.Capability) bool {
	if ep.current == nil || !hasCapabilityGrant(ep.current.Manifest.Capabilities, cap) {
		return false
	}
	if ep.activeInst != nil && !hasCapabilityGrant(ep.activeInst.manifest.Capabilities, cap) {
		return false
	}
	return true
}

func canReceiveHookEventLocked(ep *externalPlugin, ev pluginapi.EventHook) bool {
	if ep.current == nil || ep.current.Disabled() || ep.userDisabled || ep.waitingDeps {
		return false
	}
	if _, subscribed := ep.events[ev]; !subscribed {
		return false
	}
	if ev == pluginapi.EventTelemetry && !externalHasCapLocked(ep, pluginapi.CapTelemetryObserve) {
		return false
	}
	if eventRequiresSessionsRead(ev) && !externalHasCapLocked(ep, pluginapi.CapSessionsRead) {
		return false
	}
	return true
}

// Emit 向当前已 Ready 且订阅该事件的外部实例异步广播只读生命周期事件（hook.event）。
// 绝不冷启动未运行的外部子进程，绝不阻塞广播者。
func (h *Host) Emit(ev pluginapi.HookEvent) {
	h.emitWithOwner(context.Background(), ev, "")
}

// EmitWithOwnerWake 向已运行订阅者广播生命周期事件；若指定了会话归属插件 ownerPluginID 且其已订阅该事件但处于休眠态，
// 则额外以请求模式按需唤醒该单一归属插件（普通会话 ownerPluginID 为空，绝不冷启动任何插件）。
func (h *Host) EmitWithOwnerWake(ctx context.Context, ev pluginapi.HookEvent, ownerPluginID string) {
	h.emitWithOwner(ctx, ev, ownerPluginID)
}

func (h *Host) emitWithOwner(ctx context.Context, ev pluginapi.HookEvent, ownerPluginID string) {
	if err := ev.Validate(); err != nil {
		return
	}
	// 遥测与会话截断属于被动只读广播事件，任何情况下均禁止冷启动休眠插件。
	if ev.Name == pluginapi.EventTelemetry || ev.Name == pluginapi.EventSessionTruncated {
		ownerPluginID = ""
	}
	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return
	}
	type readyDelivery struct {
		inst *runningInstance
		ev   pluginapi.HookEvent
	}
	var readyInsts []readyDelivery
	ownerDelivered := false
	ownerShouldWake := false
	stripPath := eventCarriesPathSnapshot(ev.Name) && len(ev.Payload) > 0
	for _, ep := range h.externals {
		ep.mu.Lock()
		subscribed := canReceiveHookEventLocked(ep, ev.Name)
		if subscribed && ep.state == StateReady && ep.activeInst != nil {
			outEv := ev
			if stripPath && !externalHasCapLocked(ep, pluginapi.CapSessionsRead) {
				outEv.Payload = nil
			}
			readyInsts = append(readyInsts, readyDelivery{inst: ep.activeInst, ev: outEv})
			if ownerPluginID != "" && ep.id == ownerPluginID {
				ownerDelivered = true
			}
		} else if subscribed && ownerPluginID != "" && ep.id == ownerPluginID && ep.state != StateQuarantined {
			ownerShouldWake = true
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	for _, target := range readyInsts {
		if !target.inst.enqueueHook(target.ev) {
			h.droppedHooks.Add(1)
		}
	}
	if ownerShouldWake && !ownerDelivered {
		wakeCtx := ctx
		if wakeCtx == nil {
			wakeCtx = context.Background()
		}
		wakeCtx, cancel := context.WithTimeout(wakeCtx, 15*time.Second)
		defer cancel()
		_ = h.DeliverHookEvent(wakeCtx, ownerPluginID, ev)
	}
}

// DeliverHookEvent 在界面与事件通道向指定插件定向投递生命周期或回调事件（如 alarm.fired / notification.clicked），
// 若目标插件已启用且在清单 events 中订阅了该事件但处于休眠态，将按需受控唤醒并等待处理器确认。
func (h *Host) DeliverHookEvent(ctx context.Context, pluginID string, ev pluginapi.HookEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	ep.mu.Lock()
	if _, cerr := ep.checkCallableLocked(); cerr != nil {
		ep.mu.Unlock()
		return cerr
	}
	_, subscribed := ep.events[ev.Name]
	hasTelemetryCap := ev.Name != pluginapi.EventTelemetry || externalHasCapLocked(ep, pluginapi.CapTelemetryObserve)
	hasSessionsCap := externalHasCapLocked(ep, pluginapi.CapSessionsRead)
	ep.mu.Unlock()
	if !subscribed {
		return pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q does not subscribe to event %q", pluginID, ev.Name))
	}
	if !hasTelemetryCap {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("plugin %q lacks capability %q", pluginID, pluginapi.CapTelemetryObserve))
	}
	if eventRequiresSessionsRead(ev.Name) && !hasSessionsCap {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("plugin %q lacks capability %q", pluginID, pluginapi.CapSessionsRead))
	}
	if eventCarriesPathSnapshot(ev.Name) && len(ev.Payload) > 0 && !hasSessionsCap {
		ev.Payload = nil
	}
	_, callErr := dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, 30000, "hook", func(c context.Context, inst *runningInstance) (struct{}, error) {
		return struct{}{}, inst.transport.InvokeHookEvent(c, ev)
	})
	return callErr
}

// EmitSessionEvent 向当前已 Ready 且声明 observe="all" 或 session.observe.all 的外部实例异步推送会话观察事件（session.event）。
// 绝不冷启动未运行的外部子进程，绝不阻塞调用者。
func (h *Host) EmitSessionEvent(ev pluginapi.SessionEventBody) {
	if ev.Event == "" || ev.SessionID == "" {
		return
	}
	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return
	}
	var readyInsts []*runningInstance
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.current != nil && !ep.current.Disabled() && !ep.userDisabled && !ep.waitingDeps && ep.state == StateReady && ep.activeInst != nil {
			m := ep.current.Manifest
			if m.Observe == pluginapi.StewardObserveAll || hasCapabilityGrant(m.Capabilities, pluginapi.CapSessionObserveAll) {
				readyInsts = append(readyInsts, ep.activeInst)
			}
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	for _, inst := range readyInsts {
		if !inst.enqueueSessionEvent(ev) {
			h.droppedHooks.Add(1)
		}
	}
}

func dispatchChannelRPC[T any](
	h *Host,
	ctx context.Context,
	pluginID string,
	slot channelSlot,
	budgetMs int,
	tokenPrefix string,
	fn func(callCtx context.Context, inst *runningInstance) (T, error),
) (T, error) {
	var zero T
	ep, inst, callCtx, cancel, isProbe, err := h.prepareReadyPluginCall(ctx, pluginID, budgetMs)
	if err != nil {
		return zero, err
	}
	defer cancel()

	var release func(bool)
	switch slot {
	case slotTool:
		if !inst.tryAcquireTool() {
			ep.finishNeutralProbe(isProbe)
			return zero, pluginapi.NewError(pluginapi.CodeBusy, "plugin tool concurrency limit reached")
		}
		release = inst.releaseTool
	case slotHook:
		// 将等槽排队预算与单次 RPC 执行预算物理隔离：先以独立 queueCtx 等槽，拿到槽位后再基于外层 ctx
		// 重建满额 rpcCtx 执行本次调用，防止前序排队耗时挤压本次 RPC 并误触发熔断强杀。
		queueCtx, qCancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
		qErr := inst.acquireHook(queueCtx)
		qCancel()
		if qErr != nil {
			ep.finishNeutralProbe(isProbe)
			if ctx.Err() == nil && errors.Is(queueCtx.Err(), context.DeadlineExceeded) {
				return zero, pluginapi.NewError(pluginapi.CodeBusy, "plugin sync hook concurrency limit reached")
			}
			return zero, qErr
		}
		release = inst.releaseHook
		var rpcCancel context.CancelFunc
		callCtx, rpcCancel = context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
		defer rpcCancel()
	case slotUIEvent:
		if err := inst.acquireUIEvent(callCtx); err != nil {
			ep.finishNeutralProbe(isProbe)
			return zero, err
		}
		release = inst.releaseUIEvent
	}

	res, callErr := fn(callCtx, inst)
	if callErr != nil {
		release(false)
		h.handleCallError(ctx, callCtx, ep, inst, isProbe, callErr, fmt.Sprintf("%s:%s:%d", tokenPrefix, ep.id, h.clock.Now().UnixNano()), false)
		return zero, transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	ep.recordCallSuccess(isProbe)
	release(true)
	return res, nil
}

func (h *Host) lookupExternal(pluginID string) (*externalPlugin, *pluginapi.Error) {
	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if ep == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q not found", pluginID))
	}
	return ep, nil
}

func (h *Host) prepareReadyPluginCall(ctx context.Context, pluginID string, defaultBudgetMs int) (
	*externalPlugin, *runningInstance, context.Context, context.CancelFunc, bool, *pluginapi.Error,
) {
	if ctx == nil {
		ctx = context.Background()
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return nil, nil, nil, nil, false, err
	}
	ep.mu.Lock()
	cand, cerr := ep.checkCallableLocked()
	var candSnap trust.DiscoveredPlugin
	if cerr == nil {
		candSnap = *cand
	}
	ep.mu.Unlock()
	if cerr != nil {
		return nil, nil, nil, nil, false, cerr
	}
	if _, lerr := h.selectLauncherFor(&candSnap); lerr != nil {
		return nil, nil, nil, nil, false, lerr
	}
	if perr := checkPreAbortedContext(ctx); perr != nil {
		return nil, nil, nil, nil, false, transport.ToHostPluginErr(perr, pluginapi.CodeCancelled)
	}
	budgetMs := transport.EffectiveBudgetMs(ctx, defaultBudgetMs)
	if budgetMs <= 0 {
		return nil, nil, nil, nil, false, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline already exceeded")
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	isProbe, cbErr := ep.acquireBreakerProbe()
	if cbErr != nil {
		cancel()
		return nil, nil, nil, nil, false, cbErr
	}
	inst, startErr := ep.ensureReadyInstance(ctx, callCtx, isProbe)
	if startErr != nil {
		cancel()
		return nil, nil, nil, nil, false, startErr
	}
	return ep, inst, callCtx, cancel, isProbe, nil
}

// SendStateSync 向已运行的外部插件单向推送 state.sync 通知；未运行插件静默跳过，绝不因状态变更冷启动进程。
func (h *Host) SendStateSync(ctx context.Context, pluginID string, body pluginapi.StateSyncBody) error {
	if h == nil || h.closed.Load() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	ep.mu.Lock()
	var inst *runningInstance
	if ep.state == StateReady && ep.activeInst != nil {
		inst = ep.activeInst
	}
	ep.mu.Unlock()
	if inst == nil || inst.transport == nil {
		return nil
	}
	return inst.transport.SendStateSync(ctx, body)
}

// EnsureReady 按需唤醒指定已启用插件并完成 v2 握手，返回活跃实例代际标签；已就绪时直接复用不重启。
func (h *Host) EnsureReady(ctx context.Context, pluginID string) (string, error) {
	ep, inst, _, cancel, isProbe, err := h.prepareReadyPluginCall(ctx, pluginID, defaultUIRPCTimeoutMs)
	if err != nil {
		return "", err
	}
	defer cancel()
	ep.recordCallSuccess(isProbe)
	return inst.instanceGenTag, nil
}

// WakeAndSendStateSync 向指定已启用插件投递 state.sync 通知；若插件处于休眠态则先单飞按需冷启动再投递，并刷新业务活跃时间。
func (h *Host) WakeAndSendStateSync(ctx context.Context, pluginID string, body pluginapi.StateSyncBody) error {
	_, err := dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, defaultUIRPCTimeoutMs, "sync", func(c context.Context, inst *runningInstance) (struct{}, error) {
		return struct{}{}, inst.transport.SendStateSync(c, body)
	})
	return err
}
