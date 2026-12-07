// 双层 UI 生命周期与 RPC（MountUI / UnmountUI / InvokeUIRPC / DispatchAction*）、独占 Steward 会话代管与定向会话观察投递。
package pluginhost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host/transport"
)

// MountUI 在界面与事件通道通知插件挂载 HTML 视图或原生轻槽位（按需冷启动）。
func (h *Host) MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, defaultUIMountTimeoutMs, "uim", func(c context.Context, inst *runningInstance) (json.RawMessage, error) {
		resp, err := inst.transport.MountUI(c, req)
		if err != nil {
			return nil, err
		}
		inst.markSurfaceMounted(req.SurfaceID, true)
		return resp, nil
	})
}

// UnmountUI 向当前运行中的插件发送视图销毁通知（绝不冷启动未运行的插件）。
func (h *Host) UnmountUI(ctx context.Context, pluginID string, body pluginapi.UIUnmountBody) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if body.SurfaceID == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "surfaceId is required")
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	ep.mu.Lock()
	inst := ep.activeInst
	ready := ep.state == StateReady
	ep.mu.Unlock()
	if inst == nil || !ready {
		return nil
	}
	inst.markSurfaceMounted(body.SurfaceID, false)
	return inst.transport.UnmountUI(ctx, body)
}

// InvokeUIRPC 在界面与事件通道将 HTML 前端 Bridge RPC 转发至插件后端（ui.rpc，绝不被慢工具阻塞）。
func (h *Host) InvokeUIRPC(ctx context.Context, pluginID string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	return dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, defaultUIRPCTimeoutMs, "uirpc", func(c context.Context, inst *runningInstance) (pluginapi.UIRPCResponse, error) {
		return inst.transport.InvokeUIRPC(c, req)
	})
}

// DispatchAction 将用户显式触发的原生轻槽位 UI 动作经文档/revision/字段校验后路由到原插件当前实例代际。
func (h *Host) DispatchAction(ctx context.Context, owner string, event uischema.ActionEvent) error {
	if owner == "" {
		return pluginapi.NewError(pluginapi.CodeNotFound, "action owner is empty")
	}
	cur, ok := h.uiBatch.LookupCurrent(owner, event.DocumentID)
	if !ok {
		return pluginapi.NewError(pluginapi.CodeNotFound, "target ui document not found for owner")
	}
	return h.DispatchActionForGeneration(ctx, owner, cur.Generation, event)
}

// DispatchActionForGeneration 按绘制时捕获的 (owner, expectedGeneration, documentId, revision) 精确校验并派发 UI 动作。
// 若原实例代际已退出或已被新版本替代（即使新版本发布相同 documentId/revision），一律拒绝，绝不串投至新代 handler。
func (h *Host) DispatchActionForGeneration(ctx context.Context, owner, expectedGeneration string, event uischema.ActionEvent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if owner == "" || expectedGeneration == "" {
		return pluginapi.NewError(pluginapi.CodeNotFound, "action owner or generation is empty")
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return err
	}

	cur, ok := h.uiBatch.Lookup(owner, expectedGeneration, event.DocumentID)
	if !ok {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "target ui document generation is no longer active")
	}
	if cur.Revision != event.Revision {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "stale ui document revision")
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
	if inst == nil || inst.instanceGen != expectedGeneration || ext.state != StateReady {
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

	callToken := fmt.Sprintf("act:%s:%d:%d", ext.id, inst.pid, h.clock.Now().UnixNano())
	callErr := inst.transport.SendUIAction(actCtx, pluginapi.UIActionRequest{
		SurfaceID: event.DocumentID,
		SlotID:    string(cur.Document.Slot),
		ActionID:  event.ActionID,
		Payload:   payload,
	})
	if callErr != nil {
		inst.releaseUIEvent(false)
		h.handleCallError(ctx, actCtx, ext, inst, isProbe, callErr, callToken, true)
		return transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	ext.recordCallSuccess(isProbe)
	inst.releaseUIEvent(true)
	return nil
}

type stewardController struct {
	notifyMu sync.Mutex // 串行化状态变更与回调通知，杜绝并发 Claim/Stop 回调乱序
	mu       sync.RWMutex
	state    pluginapi.StewardControlState
	onChange func(pluginapi.StewardControlState)
}

func newStewardController() *stewardController {
	return &stewardController{}
}

func (sc *stewardController) get() pluginapi.StewardControlState {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	return sc.state
}

func (sc *stewardController) setCallback(fn func(pluginapi.StewardControlState)) {
	sc.mu.Lock()
	sc.onChange = fn
	sc.mu.Unlock()
}

func (sc *stewardController) setState(next pluginapi.StewardControlState) pluginapi.StewardControlState {
	sc.notifyMu.Lock()
	defer sc.notifyMu.Unlock()
	sc.mu.Lock()
	changed := sc.state != next
	sc.state = next
	cb := sc.onChange
	sc.mu.Unlock()
	if changed && cb != nil {
		cb(next)
	}
	return next
}

func (sc *stewardController) clear() pluginapi.StewardControlState {
	return sc.setState(pluginapi.StewardControlState{})
}

func (sc *stewardController) clearIfPlugin(pluginID string) {
	sc.notifyMu.Lock()
	defer sc.notifyMu.Unlock()
	sc.mu.Lock()
	if !sc.state.Active || sc.state.PluginID != pluginID {
		sc.mu.Unlock()
		return
	}
	sc.state = pluginapi.StewardControlState{}
	cb := sc.onChange
	sc.mu.Unlock()
	if cb != nil {
		cb(pluginapi.StewardControlState{})
	}
}

// StewardState 返回宿主当前的独占代管会话状态快照（线程安全）。
func (h *Host) StewardState() pluginapi.StewardControlState {
	if h == nil || h.steward == nil {
		return pluginapi.StewardControlState{}
	}
	return h.steward.get()
}

// IsStewardActive 报告当前是否处于插件代管会话状态（激活期间强制禁用「以后不再问」）。
func (h *Host) IsStewardActive() bool {
	return h.StewardState().Active
}

// SetStewardCallback 注册代管状态变更回调（例如向 UI 主线程推送横幅状态与开关同步）。
func (h *Host) SetStewardCallback(fn func(pluginapi.StewardControlState)) {
	if h == nil || h.steward == nil {
		return
	}
	h.steward.setCallback(fn)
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

	h.steward.notifyMu.Lock()
	defer h.steward.notifyMu.Unlock()

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	var entry PluginEntry
	found := false
	for _, p := range h.catalog.Plugins {
		if p.ID == id {
			entry = p
			found = true
			break
		}
	}
	if !found {
		h.mu.RUnlock()
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodeNotFound, "plugin not found in catalog")
	}
	if entry.Status != StatusEnabled {
		h.mu.RUnlock()
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "disabled or untrusted plugin cannot manage sessions")
	}
	if !hasCapabilityGrant(entry.Capabilities, pluginapi.CapSessionManage) {
		h.mu.RUnlock()
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin does not declare session.manage capability")
	}

	observe := entry.Observe
	if observe == pluginapi.StewardObserveNone && hasCapabilityGrant(entry.Capabilities, pluginapi.CapSessionObserveAll) {
		observe = pluginapi.StewardObserveAll
	}
	displayName := strings.TrimSpace(entry.DisplayName)
	if displayName == "" {
		displayName = entry.ID
	}
	next := pluginapi.StewardControlState{
		Active:         true,
		PluginID:       entry.ID,
		DisplayName:    displayName,
		ObserveScope:   observe,
		ManageScope:    pluginapi.StewardManageSessions,
		StartedAtUnix:  h.clock.Now().Unix(),
		ForbidAlwaysOK: true,
	}
	h.steward.mu.Lock()
	changed := h.steward.state != next
	h.steward.state = next
	cb := h.steward.onChange
	h.steward.mu.Unlock()
	h.mu.RUnlock()

	if changed && cb != nil {
		cb(next)
	}
	return next, nil
}

// StopSteward 立即收回当前所有插件的会话代管权。
func (h *Host) StopSteward() pluginapi.StewardControlState {
	if h == nil || h.steward == nil {
		return pluginapi.StewardControlState{}
	}
	return h.steward.setState(pluginapi.StewardControlState{})
}

func (h *Host) findCatalogPlugin(id string) (PluginEntry, bool) {
	cat := h.List()
	for _, p := range cat.Plugins {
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
	entry, ok := h.findCatalogPlugin(cur.PluginID)
	if !ok || entry.Status != StatusEnabled || !hasCapabilityGrant(entry.Capabilities, pluginapi.CapSessionManage) {
		h.steward.clearIfPlugin(cur.PluginID)
	}
}

// EmitSessionEventTo 仅向目标已 Ready 且声明 observe="all" 的单个外部插件异步推送会话观察事件（session.event）。
// 绝不冷启动未运行的外部子进程，绝不阻塞调用者。
func (h *Host) EmitSessionEventTo(pluginID string, body pluginapi.SessionEventBody) error {
	if h == nil || h.closed.Load() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	id := strings.TrimSpace(pluginID)
	if id == "" || strings.TrimSpace(body.Event) == "" || strings.TrimSpace(body.SessionID) == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId, event and sessionId are required")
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
	if cand.Manifest.Observe != pluginapi.StewardObserveAll {
		ep.mu.Unlock()
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin does not declare observe=all")
	}
	var inst *runningInstance
	if ep.state == StateReady && ep.activeInst != nil {
		inst = ep.activeInst
	}
	ep.mu.Unlock()
	h.mu.RUnlock()

	if inst == nil {
		return nil
	}
	if !inst.enqueueSessionEvent(body) {
		h.droppedHooks.Add(1)
		return pluginapi.NewError(pluginapi.CodeBusy, "session event queue full")
	}
	return nil
}

// ListEngineModels 在同步钩子通道按需拉起插件并查询外部引擎模型列表（engine.models）。
func (h *Host) ListEngineModels(ctx context.Context, pluginID string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
	if _, err := h.activePluginInst(pluginID, req.EngineID, true, false); err != nil {
		return pluginapi.EngineModelsResponse{}, err
	}
	return dispatchChannelRPC(h, ctx, pluginID, slotHook, defaultEngineModelsTimeoutMs, "engm", func(c context.Context, inst *runningInstance) (pluginapi.EngineModelsResponse, error) {
		return inst.transport.ListEngineModels(c, req)
	})
}

// SendProcessStdioEvent 向当前活跃插件实例推送受控子进程 stdio 流式事件，未运行时返回 process_exited。
func (h *Host) SendProcessStdioEvent(pluginID string, ev pluginapi.ProcessStdioEvent) error {
	inst, err := h.activePluginInst(pluginID, "", false, true)
	if err != nil {
		return err
	}
	return inst.transport.SendProcessStdioEvent(ev)
}
