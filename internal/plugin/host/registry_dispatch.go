// 宿主外部插件目录查询、四通道并发工具/钩子/命令/提及/供应商/资源/服务派发与异步事件广播。
package pluginhost

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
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

	callCtx := ctx
	if td.TimeoutMs > 0 {
		// 仅当清单显式为该工具声明了 TimeoutMs 时施加墙钟上限；未声明的工具不设默认传输超时，
		// 由进程心跳、调用方 ctx 与业务层自身 I/O 超时共同治理。
		totalBudgetMs := transport.EffectiveBudgetMs(ctx, td.TimeoutMs)
		if totalBudgetMs <= 0 {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
		}
		var cancelCall context.CancelFunc
		callCtx, cancelCall = context.WithTimeout(ctx, time.Duration(totalBudgetMs)*time.Millisecond)
		defer cancelCall()
	}

	isProbe, cbErr := ep.acquireBreakerProbe()
	if cbErr != nil {
		return pluginapi.ToolResult{}, cbErr
	}
	// 仅对冷启动与握手施加有界启动超时；实例就绪后的工具本体受 callCtx 约束。
	startCtx, cancelStart := context.WithTimeout(callCtx, defaultAutoStartTimeout)
	inst, startErr := ep.ensureReadyInstance(ctx, startCtx, isProbe)
	cancelStart()
	if startErr != nil {
		return pluginapi.ToolResult{}, startErr
	}
	if errors.Is(callCtx.Err(), context.Canceled) {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "call cancelled before dispatch")
	}
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline exceeded before dispatch")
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
	if !pluginapi.ValidInterceptorWirePhase(req.Hook, req.Phase) {
		return pluginapi.HookInterceptResponse{}, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			fmt.Sprintf("invalid hook.intercept pair (%q, %q)", req.Hook, req.Phase),
		)
	}
	if req.Hook == pluginapi.InterceptModelContext {
		var err error
		req, err = normalizeModelContextRequest(req)
		if err != nil {
			return pluginapi.HookInterceptResponse{}, err
		}
	}
	budgetMs := h.resolveInterceptorTimeoutMs(pluginID, req.Hook, req.Phase)
	resp, err := dispatchChannelRPC(h, ctx, pluginID, slotHook, budgetMs, "ic", func(c context.Context, inst *runningInstance) (pluginapi.HookInterceptResponse, error) {
		wireReq := req
		if wireReq.Hook == pluginapi.InterceptModelContext {
			gatedReq, gErr := h.gateModelContextRequestForInst(c, pluginID, inst, wireReq)
			if gErr != nil {
				return pluginapi.HookInterceptResponse{}, gErr
			}
			wireReq = gatedReq
		}
		return inst.transport.Intercept(c, wireReq)
	})
	if err != nil {
		return pluginapi.HookInterceptResponse{}, err
	}
	if req.Hook == pluginapi.InterceptModelContext {
		if trimmed := bytes.TrimSpace(resp.Patch); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			if _, pErr := pluginapi.DecodeModelContextPatch(trimmed); pErr != nil {
				return pluginapi.HookInterceptResponse{}, pErr
			}
		}
	}
	return resp, nil
}

func normalizeModelContextRequest(req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptRequest, error) {
	payload := bytes.TrimSpace(req.Payload)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
		payload = json.RawMessage(`{}`)
	}
	if _, err := pluginapi.DecodeModelContextView(payload); err != nil {
		return pluginapi.HookInterceptRequest{}, err
	}
	req.Payload = payload
	return req, nil
}

func (h *Host) gateModelContextRequestForInst(
	ctx context.Context,
	pluginID string,
	inst *runningInstance,
	req pluginapi.HookInterceptRequest,
) (pluginapi.HookInterceptRequest, error) {
	view, err := pluginapi.DecodeModelContextView(req.Payload)
	if err != nil {
		return pluginapi.HookInterceptRequest{}, err
	}
	if len(view.Messages) == 0 {
		return req, nil
	}
	ep, lookupErr := h.lookupExternal(pluginID)
	if lookupErr != nil {
		return stripModelContextViewMessages(req, view)
	}
	ep.mu.Lock()
	scope := sessionReadScopeLocked(ep, inst)
	ep.mu.Unlock()
	switch scope {
	case "all":
		return req, nil
	case "owned":
		// 严禁在持有 ep.mu 期间调用外部归属查询回调，先查可信持久化 Owner 再复核当前清单与活跃实例交集权限。
		sid := cmp.Or(strings.TrimSpace(req.SessionID), strings.TrimSpace(view.SessionID))
		trustedOwner := ""
		if sid != "" {
			if lookup := loadCallback(&h.cbMu, &h.sessionOwnerLookup); lookup != nil {
				trustedOwner = strings.TrimSpace(lookup(ctx, sid))
			}
		}
		ep.mu.Lock()
		allowed := hasSessionPathReadAccessLocked(ep, inst, trustedOwner)
		ep.mu.Unlock()
		if allowed {
			return req, nil
		}
	}
	return stripModelContextViewMessages(req, view)
}

func stripModelContextViewMessages(req pluginapi.HookInterceptRequest, view pluginapi.ModelContextView) (pluginapi.HookInterceptRequest, error) {
	view.Messages = nil
	reencoded, err := json.Marshal(view)
	if err != nil {
		return pluginapi.HookInterceptRequest{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode gated model.context view")
	}
	req.Payload = reencoded
	return req, nil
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

// ReadyLiveObserver 描述宿主当前已 Ready 且通过观察权限核验的会话实时流观察者快照。
type ReadyLiveObserver struct {
	PluginID    string
	InstGen     uint64
	Observe     pluginapi.StewardObserveScope
	AllowDrafts bool
}

// HasReadyLiveObservers 在读锁下 O(N) 快速判断是否存在至少一个已 Ready 且通过授权的 session.live 观察者。
// 供 UI 主线程采集前零遍历短路。
func (h *Host) HasReadyLiveObservers() bool {
	if h == nil || h.closed.Load() {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed.Load() {
		return false
	}
	for _, ep := range h.externals {
		ep.mu.Lock()
		_, _, ok := effectiveLiveObserverLocked(ep, ep.activeInst)
		ep.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// ReadyLiveObservers 返回当前全部已 Ready 且通过授权的 session.live 观察者快照（按 PluginID 确定性排序）。
func (h *Host) ReadyLiveObservers() []ReadyLiveObserver {
	if h == nil || h.closed.Load() {
		return nil
	}
	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return nil
	}
	var out []ReadyLiveObserver
	for _, ep := range h.externals {
		ep.mu.Lock()
		inst := ep.activeInst
		obs, allowDrafts, ok := effectiveLiveObserverLocked(ep, inst)
		var instGen uint64
		if ok && inst != nil {
			instGen = inst.instanceGen
		}
		ep.mu.Unlock()
		if ok {
			out = append(out, ReadyLiveObserver{
				PluginID:    ep.id,
				InstGen:     instGen,
				Observe:     obs,
				AllowDrafts: allowDrafts,
			})
		}
	}
	h.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].PluginID < out[j].PluginID })
	return out
}

func effectiveLiveObserverLocked(ep *externalPlugin, inst *runningInstance) (pluginapi.StewardObserveScope, bool, bool) {
	if ep == nil || ep.current == nil || ep.current.Disabled() || ep.userDisabled || ep.waitingDeps {
		return pluginapi.StewardObserveNone, false, false
	}
	if ep.state != StateReady || inst == nil || ep.activeInst != inst {
		return pluginapi.StewardObserveNone, false, false
	}
	obs := ep.current.Manifest.Observe
	if inst.manifest.Observe != obs {
		return pluginapi.StewardObserveNone, false, false
	}
	switch obs {
	case pluginapi.StewardObserveAll:
		if !externalHasCapOnInstLocked(ep, inst, pluginapi.CapSessionObserveAll) {
			return pluginapi.StewardObserveNone, false, false
		}
	case pluginapi.StewardObserveOwned:
	default:
		return pluginapi.StewardObserveNone, false, false
	}
	allowDrafts := manifestAllowsLiveDrafts(ep.current.Manifest, obs) && manifestAllowsLiveDrafts(inst.manifest, obs)
	return obs, allowDrafts, true
}

func manifestAllowsLiveDrafts(m pluginapi.Manifest, obs pluginapi.StewardObserveScope) bool {
	if !m.ObserveDrafts || m.Observe != obs {
		return false
	}
	readGrant, hasRead := findCapabilityGrant(m.Capabilities, pluginapi.CapSessionsRead)
	manageGrant, hasManage := findCapabilityGrant(m.Capabilities, pluginapi.CapSessionManage)
	readScope := strings.ToLower(strings.TrimSpace(readGrant.Scope))
	manageScope := strings.ToLower(strings.TrimSpace(manageGrant.Scope))
	switch obs {
	case pluginapi.StewardObserveAll:
		return (hasRead && readScope == "") || (hasManage && manageScope == "")
	case pluginapi.StewardObserveOwned:
		okRead := hasRead && (readScope == "" || readScope == "owned")
		okManage := hasManage && (manageScope == "" || manageScope == "owned")
		return okRead || okManage
	default:
		return false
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
