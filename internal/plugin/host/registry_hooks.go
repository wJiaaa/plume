// 宿主生命周期通知出站统一授权（含 sessions.read scope 隔离与字段级路径剥离）、有界归属唤醒池与 host.callback 定向/就绪投递。
package pluginhost

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	defaultHookWakeWorkers       = 4
	defaultHookWakeQueueCapacity = 64
	defaultHookWakeTimeout       = 15 * time.Second
)

type hookWakeTask struct {
	pluginID     string
	ev           pluginapi.HookEvent
	trustedOwner string
}

// BeginDrain 进入宿主退出排空态：立即停止受理新生命周期广播与后台归属唤醒，
// 保留对已就绪实例的 host.callback（如 app.quitting）与能力读写直至 Close。
func (h *Host) BeginDrain() {
	if h == nil {
		return
	}
	h.draining.Store(true)
	if h.wakeCancel != nil {
		h.wakeCancel()
	}
}

func eventCarriesPathSnapshot(ev pluginapi.EventHook) bool {
	return ev == pluginapi.EventSessionOpened || ev == pluginapi.EventSessionArchived || ev == pluginapi.EventSessionDeleted
}

func eventAllowsWake(ev pluginapi.EventHook) bool {
	switch ev {
	case pluginapi.EventTurnFinished, pluginapi.EventSessionOpened, pluginapi.EventSessionDeleted:
		return true
	default:
		return false
	}
}

func manifestHasEvent(events []pluginapi.EventHook, target pluginapi.EventHook) bool {
	return slices.Contains(events, target)
}

func manifestHasCallback(callbacks []pluginapi.HostCallback, target pluginapi.HostCallback) bool {
	return slices.Contains(callbacks, target)
}

func externalHasCapOnInstLocked(ep *externalPlugin, inst *runningInstance, cap pluginapi.Capability) bool {
	if ep == nil || ep.current == nil || !hasCapabilityGrant(ep.current.Manifest.Capabilities, cap) {
		return false
	}
	if inst != nil && !hasCapabilityGrant(inst.manifest.Capabilities, cap) {
		return false
	}
	return true
}

func canCandidateReceiveHookEventLocked(ep *externalPlugin, ev pluginapi.EventHook, trustedOwner string) bool {
	if ep == nil || ep.current == nil || ep.current.Disabled() || ep.userDisabled || ep.waitingDeps {
		return false
	}
	if _, subscribed := ep.events[ev]; !subscribed {
		return false
	}
	if ev == pluginapi.EventTelemetry && !externalHasCapOnInstLocked(ep, nil, pluginapi.CapTelemetryObserve) {
		return false
	}
	if ev == pluginapi.EventSessionWorkspaceChanged && !hasSessionPathReadAccessLocked(ep, nil, trustedOwner) {
		return false
	}
	return true
}

// authorizeOutboundHookEventLocked 对单次出站 hook.event 执行双重清单/实例订阅核验、能力与 scope 授权检查，
// 并在缺乏该会话路径读取权限时仅做字段级 CWD 剥离（绝不清空 session.archived 的 archived 布尔值）。
func authorizeOutboundHookEventLocked(
	ep *externalPlugin,
	inst *runningInstance,
	ev pluginapi.HookEvent,
	trustedOwner string,
) (pluginapi.HookEvent, bool) {
	if ep == nil || ep.current == nil || ep.current.Disabled() || ep.userDisabled || ep.waitingDeps {
		return ev, false
	}
	if _, subscribed := ep.events[ev.Name]; !subscribed {
		return ev, false
	}
	if inst != nil && !manifestHasEvent(inst.manifest.Events, ev.Name) {
		return ev, false
	}
	if ev.Name == pluginapi.EventTelemetry && !externalHasCapOnInstLocked(ep, inst, pluginapi.CapTelemetryObserve) {
		return ev, false
	}
	if ev.Name == pluginapi.EventSessionWorkspaceChanged && !hasSessionPathReadAccessLocked(ep, inst, trustedOwner) {
		return ev, false
	}

	outEv := ev
	if eventCarriesPathSnapshot(ev.Name) && len(outEv.Payload) > 0 && !hasSessionPathReadAccessLocked(ep, inst, trustedOwner) {
		outEv.Payload = stripHookEventPathPayload(ev.Name, outEv.Payload)
	}
	return outEv, true
}

func stripHookEventPathPayload(name pluginapi.EventHook, raw json.RawMessage) json.RawMessage {
	if name == pluginapi.EventSessionArchived {
		var p pluginapi.SessionArchivedPayload
		if err := json.Unmarshal(raw, &p); err == nil {
			p.CWD = ""
			if stripped, merr := json.Marshal(p); merr == nil {
				return stripped
			}
		}
	}
	return stripJSONCWDField(raw)
}

func stripJSONCWDField(raw json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil
	}
	for k := range fields {
		if strings.EqualFold(k, "cwd") {
			delete(fields, k)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	stripped, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	return stripped
}

// HasEventSubscribers 在读锁下快速判断是否存在至少一个已启用且处于活跃 Ready 态并订阅 ev 的外部或内置实例；
// 当 ev 为 EventTelemetry 或 EventSessionWorkspaceChanged 时，额外复核清单与活跃实例的能力授权。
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
		inst := ep.activeInst
		ready := ep.state == StateReady && inst != nil && canReceiveEventAnySessionLocked(ep, inst, ev)
		ep.mu.Unlock()
		if ready {
			return true
		}
	}
	return false
}

func canReceiveEventAnySessionLocked(ep *externalPlugin, inst *runningInstance, ev pluginapi.EventHook) bool {
	if ep == nil || ep.current == nil || ep.current.Disabled() || ep.userDisabled || ep.waitingDeps {
		return false
	}
	if _, subscribed := ep.events[ev]; !subscribed {
		return false
	}
	if inst != nil && !manifestHasEvent(inst.manifest.Events, ev) {
		return false
	}
	if ev == pluginapi.EventTelemetry {
		return externalHasCapOnInstLocked(ep, inst, pluginapi.CapTelemetryObserve)
	}
	if ev == pluginapi.EventSessionWorkspaceChanged {
		return sessionReadScopeLocked(ep, inst) != ""
	}
	return true
}

// Emit 向当前已 Ready 且通过出站授权的订阅实例异步广播纯通知事件（hook.event）。
// 绝不冷启动未运行的外部子进程，绝不阻塞调用方。
func (h *Host) Emit(ev pluginapi.HookEvent) {
	h.EmitHook(ev, "", nil)
}

// EmitHook 向全部已 Ready 且通过出站授权的订阅者异步推送 hook.event notify；
// 对 wakeTargets 中已启用、未隔离、订阅该事件且当前未 Ready 的目标，提交至有界后台唤醒池执行单飞 EnsureReady，
// 唤醒后在目标实例上复核订阅与授权并仅投递一次纯 hook.event notify（绝不阻塞调用方或全局转发协程）。
func (h *Host) EmitHook(ev pluginapi.HookEvent, trustedOwner string, wakeTargets []string) {
	if h == nil || h.closed.Load() || h.draining.Load() {
		return
	}
	if err := ev.Validate(); err != nil {
		return
	}
	owner := strings.TrimSpace(trustedOwner)

	var wakeSet map[string]struct{}
	if eventAllowsWake(ev.Name) && len(wakeTargets) > 0 {
		wakeSet = make(map[string]struct{}, len(wakeTargets))
		for _, rawPID := range wakeTargets {
			if pid := strings.TrimSpace(rawPID); pid != "" {
				wakeSet[pid] = struct{}{}
			}
		}
	}

	h.mu.RLock()
	if h.closed.Load() || h.draining.Load() {
		h.mu.RUnlock()
		return
	}
	type readyDelivery struct {
		inst *runningInstance
		ev   pluginapi.HookEvent
	}
	var readyInsts []readyDelivery
	var wakeIDs []string
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.state == StateReady && ep.activeInst != nil {
			if outEv, ok := authorizeOutboundHookEventLocked(ep, ep.activeInst, ev, owner); ok {
				readyInsts = append(readyInsts, readyDelivery{inst: ep.activeInst, ev: outEv})
			}
		} else if _, wantWake := wakeSet[ep.id]; wantWake {
			if ep.state != StateQuarantined && canCandidateReceiveHookEventLocked(ep, ev.Name, owner) {
				wakeIDs = append(wakeIDs, ep.id)
			}
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	for _, target := range readyInsts {
		if !target.inst.enqueueHook(target.ev) {
			h.droppedHooks.Add(1)
		}
	}
	if len(wakeIDs) == 0 {
		return
	}
	sort.Strings(wakeIDs)
	for _, pid := range wakeIDs {
		h.enqueueHookWake(hookWakeTask{
			pluginID:     pid,
			ev:           ev,
			trustedOwner: owner,
		})
	}
}

func (h *Host) ensureHookWakeWorkers() chan hookWakeTask {
	h.hookWakeOnce.Do(func() {
		h.mu.Lock()
		if h.closed.Load() || h.draining.Load() {
			h.mu.Unlock()
			return
		}
		ch := make(chan hookWakeTask, defaultHookWakeQueueCapacity)
		h.hookWakeCh = ch
		// 因为 startWG.Wait() 在 Host.Close 释放 L1 锁后调用，所以在 L1 锁内 Add 保证零 WaitGroup 竞态。
		h.startWG.Add(defaultHookWakeWorkers)
		h.mu.Unlock()
		for range defaultHookWakeWorkers {
			go h.hookWakeWorker(ch)
		}
	})
	h.mu.RLock()
	ch := h.hookWakeCh
	h.mu.RUnlock()
	return ch
}

func (h *Host) enqueueHookWake(task hookWakeTask) {
	if h == nil || h.closed.Load() || h.draining.Load() {
		return
	}
	ch := h.ensureHookWakeWorkers()
	if ch == nil {
		return
	}
	select {
	case ch <- task:
	default:
		h.droppedHooks.Add(1)
	}
}

func (h *Host) hookWakeWorker(ch <-chan hookWakeTask) {
	defer h.startWG.Done()
	for {
		select {
		case <-h.wakeCtx.Done():
			return
		case task := <-ch:
			if h.closed.Load() || h.draining.Load() || h.wakeCtx.Err() != nil {
				return
			}
			h.runHookWakeTask(task)
		}
	}
}

func (h *Host) runHookWakeTask(task hookWakeTask) {
	wakeCtx, cancel := context.WithTimeout(h.wakeCtx, defaultHookWakeTimeout)
	defer cancel()

	ep, inst, _, callCancel, isProbe, err := h.prepareReadyPluginCall(wakeCtx, task.pluginID, int(defaultHookWakeTimeout/time.Millisecond))
	if err != nil {
		return
	}
	callCancel()
	ep.recordCallSuccess(isProbe)

	ep.mu.Lock()
	outEv, ok := authorizeOutboundHookEventLocked(ep, inst, task.ev, task.trustedOwner)
	ep.mu.Unlock()
	if !ok || h.closed.Load() || h.draining.Load() {
		return
	}
	if !inst.enqueueHook(outEv) {
		h.droppedHooks.Add(1)
	}
}

func callbackRequiredCapability(cb pluginapi.HostCallback) (pluginapi.Capability, bool) {
	switch cb {
	case pluginapi.CallbackAlarmFired:
		return pluginapi.CapAlarmsManage, true
	case pluginapi.CallbackNotificationClicked:
		return pluginapi.CapUINotifications, true
	case pluginapi.CallbackShortcutTriggered:
		return pluginapi.CapGlobalShortcut, true
	case pluginapi.CallbackTurnRecovered:
		return pluginapi.CapSessionsRead, true
	case pluginapi.CallbackAppQuitting:
		return "", false
	default:
		return "", false
	}
}

func authorizeCallbackOnInstLocked(
	ep *externalPlugin,
	inst *runningInstance,
	cb pluginapi.HostCallback,
	trustedOwner string,
) *pluginapi.Error {
	if ep == nil || ep.current == nil || ep.current.Disabled() || ep.userDisabled || ep.waitingDeps {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin is not callable")
	}
	if _, subscribed := ep.callbacks[cb]; !subscribed {
		return pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q does not subscribe to callback %q", ep.id, cb))
	}
	if inst != nil && !manifestHasCallback(inst.manifest.Callbacks, cb) {
		return pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q active instance does not subscribe to callback %q", ep.id, cb))
	}
	reqCap, needCap := callbackRequiredCapability(cb)
	if !needCap {
		return nil
	}
	if cb == pluginapi.CallbackTurnRecovered {
		if !hasSessionPathReadAccessLocked(ep, inst, trustedOwner) {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("plugin %q lacks sessions.read access for callback %q", ep.id, cb))
		}
		return nil
	}
	if !externalHasCapOnInstLocked(ep, inst, reqCap) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("plugin %q lacks capability %q", ep.id, reqCap))
	}
	return nil
}

func (h *Host) resolveCallbackSessionOwner(ctx context.Context, cb pluginapi.HostCallbackRequest) string {
	if cb.Name != pluginapi.CallbackTurnRecovered || strings.TrimSpace(cb.SessionID) == "" {
		return ""
	}
	lookup := loadCallback(&h.cbMu, &h.sessionOwnerLookup)
	if lookup == nil {
		return ""
	}
	return strings.TrimSpace(lookup(ctx, strings.TrimSpace(cb.SessionID)))
}

// DeliverCallback 在界面与事件通道向指定插件定向投递宿主回调请求（host.callback），
// 校验 callbacks 订阅、配套能力与 turn.recovered 的 sessions.read(scope) 隔离，并在目标休眠时执行单飞按需唤醒。
func (h *Host) DeliverCallback(ctx context.Context, pluginID string, cb pluginapi.HostCallbackRequest) error {
	if err := cb.Validate(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	trustedOwner := h.resolveCallbackSessionOwner(ctx, cb)

	ep.mu.Lock()
	if _, cerr := ep.checkCallableLocked(); cerr != nil {
		ep.mu.Unlock()
		return cerr
	}
	if aerr := authorizeCallbackOnInstLocked(ep, ep.activeInst, cb.Name, trustedOwner); aerr != nil {
		ep.mu.Unlock()
		return aerr
	}
	ep.mu.Unlock()

	_, callErr := dispatchChannelRPC(h, ctx, pluginID, slotUIEvent, 30000, "cb", func(c context.Context, inst *runningInstance) (struct{}, error) {
		ep.mu.Lock()
		aerr := authorizeCallbackOnInstLocked(ep, inst, cb.Name, trustedOwner)
		ep.mu.Unlock()
		if aerr != nil {
			return struct{}{}, aerr
		}
		return struct{}{}, inst.transport.InvokeHostCallback(c, cb)
	})
	return callErr
}

// HasReadyCallbackSubscribers 在读锁下判断是否存在至少一个已 Ready 且通过授权的指定宿主回调订阅者。
func (h *Host) HasReadyCallbackSubscribers(cb pluginapi.HostCallback) bool {
	if h == nil || h.closed.Load() || !pluginapi.ValidHostCallback(cb) {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed.Load() {
		return false
	}
	for _, ep := range h.externals {
		ep.mu.Lock()
		inst := ep.activeInst
		ready := ep.state == StateReady && inst != nil && inst.transport != nil && authorizeCallbackOnInstLocked(ep, inst, cb, "") == nil
		ep.mu.Unlock()
		if ready {
			return true
		}
	}
	return false
}

// EnabledCallbackSubscribers 返回所有已启用、未隔离且通过指定回调能力与作用域授权的订阅插件 ID（字典序稳定）。
// 对 turn.recovered 传入可信持久化会话归属 trustedOwner 以精确过滤 sessions.read(scope=owned) 订阅者。
func (h *Host) EnabledCallbackSubscribers(cb pluginapi.HostCallback, trustedOwner string) []string {
	if h == nil || h.closed.Load() || !pluginapi.ValidHostCallback(cb) {
		return nil
	}
	owner := strings.TrimSpace(trustedOwner)
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed.Load() {
		return nil
	}
	var ids []string
	for _, ep := range h.externals {
		ep.mu.Lock()
		ok := ep.state != StateQuarantined && authorizeCallbackOnInstLocked(ep, ep.activeInst, cb, owner) == nil
		id := ep.id
		ep.mu.Unlock()
		if ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// DeliverCallbackToReadyInstances 持锁快照当前所有已 Ready 且通过授权的 (pluginID, inst, instGen) 实例，
// 随后严格绑定已捕获的运行实例并发投递 host.callback（绝不在锁外触发任何冷启动），供 app.quitting 退出排空使用。
func (h *Host) DeliverCallbackToReadyInstances(ctx context.Context, cb pluginapi.HostCallbackRequest) int {
	if h == nil || h.closed.Load() || cb.Validate() != nil {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	trustedOwner := h.resolveCallbackSessionOwner(ctx, cb)

	type readyTarget struct {
		ep      *externalPlugin
		inst    *runningInstance
		instGen uint64
	}

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return 0
	}
	var targets []readyTarget
	for _, ep := range h.externals {
		ep.mu.Lock()
		inst := ep.activeInst
		if ep.state == StateReady && inst != nil && inst.transport != nil && authorizeCallbackOnInstLocked(ep, inst, cb.Name, trustedOwner) == nil {
			targets = append(targets, readyTarget{
				ep:      ep,
				inst:    inst,
				instGen: inst.instanceGen,
			})
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	if len(targets) == 0 {
		return 0
	}
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		delivered int
	)
	for _, target := range targets {
		wg.Add(1)
		go func(t readyTarget) {
			defer wg.Done()
			t.inst.mu.Lock()
			stopping := t.inst.stopping
			t.inst.mu.Unlock()
			if stopping {
				return
			}
			// 复核捕获的实例仍是当前活跃同代际且授权未变，严禁冷启动或投递给已替换的新代。
			t.ep.mu.Lock()
			stillValid := t.ep.activeInst == t.inst &&
				t.ep.state == StateReady &&
				t.inst.instanceGen == t.instGen &&
				authorizeCallbackOnInstLocked(t.ep, t.inst, cb.Name, trustedOwner) == nil
			t.ep.mu.Unlock()
			if !stillValid {
				return
			}
			if err := t.inst.acquireUIEvent(ctx); err != nil {
				return
			}
			callErr := t.inst.transport.InvokeHostCallback(ctx, cb)
			t.inst.releaseUIEvent(false)
			if callErr == nil {
				mu.Lock()
				delivered++
				mu.Unlock()
			}
		}(target)
	}
	wg.Wait()
	return delivered
}
