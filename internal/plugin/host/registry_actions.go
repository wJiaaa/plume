// 声明式插件 UI 动作路由、实例代际防串投校验（DispatchAction*）与独占 Steward 会话代管控制状态机。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host/transport"
)

// DispatchAction 将用户显式触发的 UI 动作经文档/revision/字段校验后路由到原插件当前实例代际。
// 若需绑定屏幕绘制瞬间的实例代际防升级串投，请使用 DispatchActionForGeneration。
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

	// 1. 按 (owner, expectedGeneration, docID) 精确核对当前已验证的 UI 文档快照。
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

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	builtin := h.builtins[owner]
	ext := h.externals[owner]
	h.mu.RUnlock()

	if builtin != nil {
		if builtin.instanceGen != expectedGeneration {
			return pluginapi.NewError(pluginapi.CodeProcessExited, "builtin generation mismatch")
		}
		if !builtin.tryAcquireSlot() {
			return pluginapi.NewError(pluginapi.CodeBusy, "builtin plugin is busy with an active request")
		}
		defer builtin.releaseSlot()
		actCtx, cancel := context.WithTimeout(ctx, time.Duration(defaultUIActionTimeoutMs)*time.Millisecond)
		defer cancel()
		return builtin.adapter.OnAction(actCtx, event)
	}
	if ext == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "owner plugin not found")
	}

	// 2. 绑定原插件且要求仍在同一存活运行时实例代际（不冷启动、不把旧代动作发给新代）。
	isProbe, err := ext.acquireBusinessSlot()
	if err != nil {
		return err
	}
	slotReleased := false
	var boundInst *runningInstance
	defer func() {
		if !slotReleased {
			ext.releaseSlot(boundInst, false)
		}
	}()

	ext.mu.Lock()
	inst := ext.activeInst
	if inst == nil || inst.instanceGen != expectedGeneration || ext.state != StateReady {
		ext.mu.Unlock()
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance generation is no longer active")
	}
	boundInst = inst
	ext.mu.Unlock()

	budgetMs := transport.EffectiveBudgetMs(ctx, defaultUIActionTimeoutMs)
	if budgetMs <= 0 {
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "action deadline exceeded")
	}
	actCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	defer cancel()

	body, err := json.Marshal(event)
	if err != nil {
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode action event")
	}

	callToken := fmt.Sprintf("act:%s:%d:%d", ext.id, inst.pid, h.clock.Now().UnixNano())
	var (
		cancelMu         sync.Mutex
		cancelDone       bool
		deferredToCancel bool
		slotFreedByAsync bool
	)
	onAck := func() {
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			ext.releaseSlot(inst, true)
		}
	}
	onTimeout := func() {
		inst.crashAndCleanup(false, callToken)
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			ext.releaseSlot(inst, false)
		}
	}

	respBody, localAborted, callErr := inst.transport.Request(actCtx, pluginapi.OpUIAction, body, budgetMs, false, onAck, onTimeout)
	if callErr != nil {
		var perr *pluginapi.Error
		userCancelled := false
		if errors.As(callErr, &perr) {
			userCancelled = localAborted && perr.Code == pluginapi.CodeCancelled && errors.Is(ctx.Err(), context.Canceled)
		}
		if localAborted {
			inst.mu.Lock()
			stillStopping := inst.stopping
			inst.mu.Unlock()
			if !stillStopping {
				cancelMu.Lock()
				if !cancelDone {
					deferredToCancel = true
					slotReleased = true
				}
				cancelMu.Unlock()
			}
		}
		ext.recordCallOutcome(inst, isProbe, callErr, userCancelled, localAborted, callToken)
		return transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	if err := pluginapi.DecodeEmptyObject(respBody); err != nil {
		ext.finishNeutralProbe(isProbe)
		return err
	}
	ext.recordCallSuccess(isProbe)
	slotReleased = true
	ext.releaseSlot(inst, true)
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

	// 先串行化状态变更，再在 h.mu.RLock 下原子复核 !closed 与最新目录，防止与 Close/Refresh 竞态写入脏代管态。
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
	if !slices.Contains(entry.Capabilities, pluginapi.CapSessionManage) {
		h.mu.RUnlock()
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin does not declare session.manage capability")
	}

	observe := pluginapi.StewardObserveNone
	if slices.Contains(entry.Capabilities, pluginapi.CapSessionObserveAll) {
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

// reconcileStewardAfterRefresh 在目录刷新后核验当前代管插件是否仍然启用且保有 session.manage 权限，
// 否则按原插件 ID 做 CAS 收回，绝不误清并发刚切换上的新代管插件。
func (h *Host) reconcileStewardAfterRefresh() {
	cur := h.StewardState()
	if !cur.Active {
		return
	}
	entry, ok := h.findCatalogPlugin(cur.PluginID)
	if !ok || entry.Status != StatusEnabled || !slices.Contains(entry.Capabilities, pluginapi.CapSessionManage) {
		h.steward.clearIfPlugin(cur.PluginID)
	}
}
