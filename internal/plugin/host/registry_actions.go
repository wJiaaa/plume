// 双层 UI 生命周期与 RPC（MountUI / UnmountUI / InvokeUIRPC / DispatchAction*）、独占 Steward 会话代管与定向会话观察投递。
package pluginhost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host/steward"
	"plume/internal/plugin/host/transport"
)

type mountUIResult struct {
	raw json.RawMessage
	gen string
}

// isAllowedStaticUnmountedUIRPC 判定允许在未挂载态（instanceGeneration=="" && mountSeq==0）执行的静态命令白名单。
func isAllowedStaticUnmountedUIRPC(method string) bool {
	switch strings.TrimSpace(method) {
	case "slot.invoke", "link.open", "panel.beforeClose", "terminal.open", "terminal.run",
		"sidechat.set_default_model", "sidechat.open_session",
		"subagents.select_task", "subagents.stop_task":
		return true
	default:
		return false
	}
}

// MountUI 在界面与事件通道通知插件挂载 HTML 视图或原生轻槽位（按需冷启动）。
// 第二个返回值为实际挂载成功实例的 instanceGenTag；若请求过期、被更新序号抢占或提交前已卸载，
// 明确返回错误且第二项恒为 ""，绝不返回假成功。
func (h *Host) MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
	if strings.TrimSpace(req.SurfaceID) == "" {
		return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "surfaceId is required")
	}
	if req.MountSeq > uint64(pluginapi.MaxSafeInt) {
		return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "mountSeq exceeds MaxSafeInt")
	}
	res, err := dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, defaultUIMountTimeoutMs, "uim", func(c context.Context, inst *runningInstance) (mountUIResult, error) {
		// 因为 UnmountUI 或新挂载可能先于本次 RPC 到达，所以先校验/分配单调序号；
		// 若 req.MountSeq 已落后于宿主记录则显式报错，绝不向调用方返回假成功。
		seq, ok := inst.beginSurfaceMount(req.SurfaceID, req.MountSeq)
		if !ok {
			return mountUIResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "ui mount request is stale or superseded")
		}
		wireReq := req
		// 因为旧外部插件可能使用严格未知字段解码，所以仅在对端宣告 FeatureUIMountSeq 时序列化 mountSeq。
		if inst.supportsFeature(pluginapi.FeatureUIMountSeq) {
			wireReq.MountSeq = seq
		} else {
			wireReq.MountSeq = 0
		}
		resp, err := inst.transport.MountUI(c, wireReq)
		if err != nil {
			return mountUIResult{}, err
		}
		// 因为在途期间可能已被卸载或被更高序号抢占，所以提交被拒时返回明确错误且不返回实例代际。
		if !inst.commitSurfaceMount(req.SurfaceID, seq) {
			return mountUIResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "ui mount superseded or unmounted before commit")
		}
		return mountUIResult{raw: resp, gen: inst.instanceGenTag}, nil
	})
	if err != nil {
		return nil, "", err
	}
	return res.raw, res.gen, nil
}

// UnmountUI 向当前运行中的插件发送视图销毁通知（绝不冷启动未运行的插件）。
// 传入非空 instanceGeneration 时仅匹配当前活跃实例代际才推进 unmountedSeq 并下发 ui.unmount；
// 若实例已重启换代或已停止则直接安全返回 nil，绝不误伤新一代际同 SurfaceID。
func (h *Host) UnmountUI(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if body.SurfaceID == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "surfaceId is required")
	}
	if body.MountSeq > uint64(pluginapi.MaxSafeInt) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "mountSeq exceeds MaxSafeInt")
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	gen := strings.TrimSpace(instanceGeneration)
	ep.mu.Lock()
	inst := ep.activeInst
	ready := ep.state == StateReady
	ep.mu.Unlock()
	if inst == nil || !ready {
		return nil
	}
	if gen != "" && inst.instanceGenTag != gen {
		return nil
	}
	stale := inst.markSurfaceUnmounted(body.SurfaceID, body.MountSeq)
	supportsMountSeq := inst.supportsFeature(pluginapi.FeatureUIMountSeq)
	// 因为旧客户端无法按 mountSeq 过滤，所以过期卸载绝不下发无序号 ui.unmount，避免误卸新表面。
	if !supportsMountSeq && stale {
		return nil
	}
	wireBody := body
	if !supportsMountSeq {
		wireBody.MountSeq = 0
	}
	return inst.transport.UnmountUI(ctx, wireBody)
}

// InvokeUIRPC 在界面与事件通道将视图或静态命令 RPC 转发至插件后端（ui.rpc，绝不被慢工具阻塞）。
// 挂载态调用（instanceGeneration != "" && mountSeq > 0）严禁冷启动新代际，必须精确命中当前活跃实例及已挂载序号；
// 非挂载态静态命令调用（两者皆空/零）仅放行白名单静态命令，半填写直接返回 CodeInvalidArgument。
func (h *Host) InvokeUIRPC(
	ctx context.Context,
	pluginID, instanceGeneration string,
	mountSeq uint64,
	req pluginapi.UIRPCRequest,
) (pluginapi.UIRPCResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	gen := strings.TrimSpace(instanceGeneration)
	if mountSeq > uint64(pluginapi.MaxSafeInt) {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "mountSeq exceeds MaxSafeInt")
	}
	if (gen != "") != (mountSeq > 0) {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "instanceGeneration and mountSeq must both be set or both be empty")
	}
	if strings.TrimSpace(req.Method) == "" {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "ui.rpc method is required")
	}
	if gen == "" {
		if !isAllowedStaticUnmountedUIRPC(req.Method) {
			return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "mounted ui.rpc requires instanceGeneration and mountSeq")
		}
		return dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, defaultUIRPCTimeoutMs, "uirpc", func(c context.Context, inst *runningInstance) (pluginapi.UIRPCResponse, error) {
			return inst.transport.InvokeUIRPC(c, req)
		})
	}
	if strings.TrimSpace(req.SurfaceID) == "" {
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "surfaceId is required for mounted ui.rpc")
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return pluginapi.UIRPCResponse{}, err
	}
	isProbe, cbErr := ep.acquireBreakerProbe()
	if cbErr != nil {
		return pluginapi.UIRPCResponse{}, cbErr
	}
	ep.mu.Lock()
	if _, cerr := ep.checkCallableLocked(); cerr != nil {
		ep.mu.Unlock()
		ep.finishNeutralProbe(isProbe)
		return pluginapi.UIRPCResponse{}, cerr
	}
	inst := ep.activeInst
	if inst == nil || ep.state != StateReady || inst.instanceGenTag != gen {
		ep.mu.Unlock()
		ep.finishNeutralProbe(isProbe)
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance generation is no longer active")
	}
	ep.mu.Unlock()

	if !inst.isSurfaceMounted(req.SurfaceID, mountSeq) {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "target ui surface mount is not active")
	}
	budgetMs := transport.EffectiveBudgetMs(ctx, defaultUIRPCTimeoutMs)
	if budgetMs <= 0 {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline already exceeded")
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	defer cancel()

	if err := inst.acquireUIEvent(callCtx); err != nil {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.UIRPCResponse{}, err
	}
	// 拿到通道槽位后再次核对挂载态，防止排队期间已完成卸载或被更高序号覆盖。
	if !inst.isSurfaceMounted(req.SurfaceID, mountSeq) {
		inst.releaseUIEvent(false)
		ep.finishNeutralProbe(isProbe)
		return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "target ui surface mount is no longer active")
	}
	res, callErr := inst.transport.InvokeUIRPC(callCtx, req)
	if callErr != nil {
		inst.releaseUIEvent(false)
		h.handleCallError(ctx, callCtx, ep, inst, isProbe, callErr, fmt.Sprintf("uirpc:%s:%d", ep.id, h.clock.Now().UnixNano()))
		return pluginapi.UIRPCResponse{}, transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	ep.recordCallSuccess(isProbe)
	inst.releaseUIEvent(true)
	return res, nil
}

func (h *Host) lookupDispatchSurface(owner, expectedGeneration, surfaceID, sessionID, docID string) (PublishedDocument, bool) {
	if cur, ok := h.uiBatch.Lookup(owner, expectedGeneration, surfaceID, sessionID, docID); ok {
		return cur, true
	}
	if sessionID == "" {
		return PublishedDocument{}, false
	}
	// reply_action 与 composer_item 支持插件发布全局表面（SessionID == ""）挂载到任意会话窗格，
	// 动作核验命中该全局表面后，将挂载窗格真实 sessionID 透传至插件动作请求，避免双分屏串会话。
	globalCur, gok := h.uiBatch.Lookup(owner, expectedGeneration, surfaceID, "", docID)
	if gok && (globalCur.Document.Slot == uischema.SlotReplyAction || globalCur.Document.Slot == uischema.SlotComposerItem) {
		return globalCur, true
	}
	return PublishedDocument{}, false
}

// allowsLiveMeterRevision 判断事件是否命中高频刷新电平的录音圆钮（meter_circle）或实时跟读高亮的回复动作（reply_action）：
// 高频进度/电平刷新期间修订号持续递增，只要目标仍处于同一未禁用状态且修订单调合法，放行暂停/停止/拖拽跳转防吞操作。
func allowsLiveMeterRevision(cur PublishedDocument, eventRev uint64) bool {
	if cur.Document.Disabled || eventRev == 0 || eventRev > cur.Revision {
		return false
	}
	if cur.Document.Slot == uischema.SlotComposerItem &&
		cur.Document.ComposerControl != nil &&
		cur.Document.ComposerControl.EffectiveMode() == uischema.ComposerModeMeterCircle {
		return true
	}
	return cur.Document.Slot == uischema.SlotReplyAction &&
		cur.Document.ReplyAction != nil &&
		cur.Document.ReplyAction.Highlight != nil
}

// DispatchActionForGeneration 按绘制时捕获的 (owner, expectedGeneration, surfaceID, sessionID, documentId, revision) 精确校验并派发 UI 动作。
// 若原实例代际已退出或已被新版本替代（即使新版本发布相同 documentId/revision），一律拒绝，绝不串投至新代 handler；
// 派发时向插件回填真实 cur.SurfaceID、cur.SlotID 与 cur.SessionID。
func (h *Host) DispatchActionForGeneration(
	ctx context.Context,
	owner, expectedGeneration, surfaceID, sessionID string,
	event uischema.ActionEvent,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if owner == "" || expectedGeneration == "" {
		return pluginapi.NewError(pluginapi.CodeNotFound, "action owner or generation is empty")
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return err
	}

	cur, ok := h.lookupDispatchSurface(owner, expectedGeneration, surfaceID, sessionID, event.DocumentID)
	if !ok {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "target ui document generation is no longer active")
	}
	if cur.Revision != event.Revision && !allowsLiveMeterRevision(cur, event.Revision) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("stale ui document revision (action=%s event=%d current=%d)", event.ActionID, event.Revision, cur.Revision))
	}
	if err := uischema.ValidateAction(cur.Document, event); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}

	ext, err := h.lookupExternal(owner)
	if err != nil {
		return err
	}

	isProbe, cbErr := ext.acquireBreakerProbe()
	if cbErr != nil {
		return cbErr
	}

	ext.mu.Lock()
	inst := ext.activeInst
	if inst == nil || inst.instanceGenTag != expectedGeneration || ext.state != StateReady {
		ext.mu.Unlock()
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance generation is no longer active")
	}
	ext.mu.Unlock()

	budgetMs := transport.EffectiveBudgetMs(ctx, defaultUIActionTimeoutMs)
	if budgetMs <= 0 {
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "action deadline exceeded")
	}
	actCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	defer cancel()

	if err := inst.acquireUIEvent(actCtx); err != nil {
		ext.finishNeutralProbe(isProbe)
		return err
	}

	payload, merr := json.Marshal(event)
	if merr != nil {
		inst.releaseUIEvent(false)
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode action event")
	}

	reqSessionID := cur.SessionID
	if reqSessionID == "" {
		reqSessionID = strings.TrimSpace(sessionID)
	}
	callToken := fmt.Sprintf("act:%s:%d:%d", ext.id, inst.pid, h.clock.Now().UnixNano())
	callErr := inst.transport.SendUIAction(actCtx, pluginapi.UIActionRequest{
		SurfaceID: cur.SurfaceID,
		SlotID:    cur.SlotID,
		ActionID:  event.ActionID,
		SessionID: reqSessionID,
		Payload:   payload,
	}, func() { inst.crashAndCleanup(false, callToken) })
	if callErr != nil {
		inst.releaseUIEvent(false)
		h.handleCallError(ctx, actCtx, ext, inst, isProbe, callErr, callToken)
		return transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	ext.recordCallSuccess(isProbe)
	inst.releaseUIEvent(true)
	return nil
}

// StewardState 返回宿主当前的独占代管会话状态快照（线程安全）。
func (h *Host) StewardState() pluginapi.StewardControlState {
	if h == nil || h.steward == nil {
		return pluginapi.StewardControlState{}
	}
	return h.steward.State()
}

// IsStewardActive 报告当前是否处于插件代管会话状态。
func (h *Host) IsStewardActive() bool {
	return h.StewardState().Active
}

// SetStewardCallback 注册代管状态变更回调（例如向 UI 主线程推送横幅状态与开关同步）。
func (h *Host) SetStewardCallback(fn func(pluginapi.StewardControlState)) {
	if h == nil || h.steward == nil {
		return
	}
	h.steward.SetCallback(fn)
}

// ClaimSteward 独占授权指定插件接管会话管理（manage: "sessions"）。
// 仅允许当前已发现、处于 StatusEnabled 且声明了 CapSessionManage 的插件接管；
// 若宿主正在由另一插件代管，本次调用将原子撤销原插件的代管权并切换为新插件。
func (h *Host) ClaimSteward(pluginID string) (pluginapi.StewardControlState, error) {
	if h == nil || h.steward == nil {
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin id is required")
	}
	return h.steward.Claim(func(commit func(pluginapi.StewardControlState)) error {
		h.mu.RLock()
		defer h.mu.RUnlock()
		if h.closed.Load() {
			return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
		}
		entry, ok := h.findCatalogPluginLocked(id)
		if !ok {
			return pluginapi.NewError(pluginapi.CodeNotFound, "plugin not found in catalog")
		}
		if entry.Status != StatusEnabled {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "disabled or untrusted plugin cannot manage sessions")
		}
		if !hasCapabilityGrant(entry.Capabilities, pluginapi.CapSessionManage) {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin does not declare session.manage capability")
		}
		observe := entry.Observe
		if observe == pluginapi.StewardObserveAll && !hasCapabilityGrant(entry.Capabilities, pluginapi.CapSessionObserveAll) {
			observe = pluginapi.StewardObserveNone
		}
		commit(steward.NewActiveState(entry.ID, entry.DisplayName, observe, h.clock.Now().Unix()))
		return nil
	})
}

// StopSteward 立即收回当前所有插件的会话代管权。
func (h *Host) StopSteward() pluginapi.StewardControlState {
	if h == nil || h.steward == nil {
		return pluginapi.StewardControlState{}
	}
	return h.steward.Clear()
}

func (h *Host) findCatalogPluginLocked(id string) (PluginEntry, bool) {
	for _, p := range h.catalog.Plugins {
		if p.ID == id {
			return p, true
		}
	}
	return PluginEntry{}, false
}

// reconcileStewardAfterRefresh 在目录刷新或停用后核验当前代管插件是否仍然启用且保有 session.manage 权限，
// 否则按原插件 ID 做 CAS 收回，绝不误清并发刚切换上的新代管插件。
func (h *Host) reconcileStewardAfterRefresh() {
	cur := h.StewardState()
	if !cur.Active {
		return
	}
	h.mu.RLock()
	entry, ok := h.findCatalogPluginLocked(cur.PluginID)
	valid := ok && entry.Status == StatusEnabled && hasCapabilityGrant(entry.Capabilities, pluginapi.CapSessionManage)
	h.mu.RUnlock()
	if !valid {
		h.steward.ClearIfPlugin(cur.PluginID)
	}
}

// EmitSessionLiveTo 仅向目标已 Ready 且通过观察权限与实例代际校验的单个插件异步推送强类型会话实时帧（session.live）。
// 绝不冷启动未运行的外部子进程，绝不阻塞调用者；当目标不具备正文草稿观察权限时在宿主侧强制剥离 TextDelta。
func (h *Host) EmitSessionLiveTo(pluginID string, instGen uint64, frame pluginapi.SessionLiveFrame, trustedOwner string) error {
	if h == nil || h.closed.Load() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId is required")
	}
	if err := frame.Validate(); err != nil {
		return err
	}

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	ep := h.externals[id]
	if ep == nil {
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q not found", id))
	}
	ep.mu.Lock()
	cand, cerr := ep.checkCallableLocked()
	if cerr != nil {
		ep.mu.Unlock()
		h.mu.RUnlock()
		return cerr
	}
	declObs := cand.Manifest.Observe
	if declObs == pluginapi.StewardObserveAll {
		if !hasCapabilityGrant(cand.Manifest.Capabilities, pluginapi.CapSessionObserveAll) {
			ep.mu.Unlock()
			h.mu.RUnlock()
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "observe=all requires session.observe.all capability")
		}
	} else if declObs != pluginapi.StewardObserveOwned {
		ep.mu.Unlock()
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin does not declare observe=all or observe=owned")
	}
	if ep.state != StateReady || ep.activeInst == nil {
		ep.mu.Unlock()
		h.mu.RUnlock()
		return nil
	}
	inst := ep.activeInst
	if instGen != 0 && inst.instanceGen != instGen {
		ep.mu.Unlock()
		h.mu.RUnlock()
		return nil
	}
	obs, allowDrafts, ok := effectiveLiveObserverLocked(ep, inst)
	ep.mu.Unlock()
	h.mu.RUnlock()
	if !ok {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin instance is not authorized for session.live")
	}

	if obs == pluginapi.StewardObserveOwned {
		owner := strings.TrimSpace(trustedOwner)
		if owner == "" {
			if lookup := loadCallback(&h.cbMu, &h.sessionOwnerLookup); lookup != nil {
				owner = strings.TrimSpace(lookup(context.Background(), frame.SessionID))
			}
		}
		if owner == "" || !strings.EqualFold(owner, id) {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "session is not owned by plugin")
		}
	}
	if !allowDrafts && frame.TextDelta != "" {
		frame.TextDelta = ""
	}
	if !inst.enqueueSessionLive(frame) {
		h.droppedHooks.Add(1)
		return pluginapi.NewError(pluginapi.CodeBusy, "session live queue full")
	}
	return nil
}
