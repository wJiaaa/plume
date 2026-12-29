// 宿主级回调注册、用户启停（SetUserEnabled）、依赖门控（SetWaitingDeps）、服务冲突诊断与动态工具同步。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

// SetCapabilityRouter 动态绑定或替换受控能力下游路由器（经宿主 capgate 统一鉴权与限流）。
func (h *Host) SetCapabilityRouter(r capgate.Router) { storeCallback(h, &h.capRouter, r) }

// SetToolsSyncCallback 注册插件运行期 tools.sync 动态工具变更回调（显式携带触发实例代际 instanceGen 与单调同步序号 syncSeq）。
func (h *Host) SetToolsSyncCallback(fn func(pluginID string, instanceGen, syncSeq uint64, tools []pluginapi.ToolDef)) {
	storeCallback(h, &h.onToolsSync, fn)
}

// SetHostActionCallback 注册插件 ui.host_action 宿主界面动作回调。
func (h *Host) SetHostActionCallback(fn func(ctx context.Context, pluginID string, req pluginapi.UIHostActionRequest) (json.RawMessage, error)) {
	storeCallback(h, &h.onHostAction, fn)
}

// SetUIHTMLPublishCallback 注册插件视图增量事件推送回调（由宿主附带真实实例代际标签）。
func (h *Host) SetUIHTMLPublishCallback(fn func(pluginID, instanceGeneration string, body pluginapi.UIPublishBody)) {
	storeCallback(h, &h.onUIHTMLPublish, fn)
}

// SetServiceCallCallback 注册跨插件命名服务调用路由器回调。
func (h *Host) SetServiceCallCallback(fn func(ctx context.Context, caller capgate.CallerIdentity, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error)) {
	storeCallback(h, &h.onServiceCall, fn)
}

// SetProviderChangedCallback 注册插件模型供应商源变更通知回调。
func (h *Host) SetProviderChangedCallback(fn func(pluginID string, body pluginapi.ProviderChangedBody)) {
	storeCallback(h, &h.onProviderChanged, fn)
}

// SetStateSyncCallback 注册插件 state.sync 状态同步回调。
func (h *Host) SetStateSyncCallback(fn func(pluginID string, body pluginapi.StateSyncBody)) {
	storeCallback(h, &h.onStateSync, fn)
}

// SetDiagnosticCallback 注册宿主后台诊断告警回调（用于常驻自启失败与服务冲突诊断）。
func (h *Host) SetDiagnosticCallback(fn func(op, pluginID string, err error)) {
	storeCallback(h, &h.onDiagnostic, fn)
}

// SetInstanceStoppedCallback 注册按单调数值代际触发的插件实例停止回调（在释放全部宿主锁后精确触发一次）。
func (h *Host) SetInstanceStoppedCallback(fn func(pluginID string, instanceGen uint64)) {
	storeCallback(h, &h.onInstanceStopped, fn)
}

// SetCatalogChangedCallback 注册插件目录快照与运行健康阶段跃迁通知回调（始终在释放全部宿主锁后触发）。
func (h *Host) SetCatalogChangedCallback(fn func()) {
	storeCallback(h, &h.onCatalogChanged, fn)
}

// SetExternalMCPGrantCallback 注册外部托管 MCP 显式授权变更回调（始终在释放全部宿主锁后触发）。
func (h *Host) SetExternalMCPGrantCallback(fn func(pluginID string, granted bool)) {
	storeCallback(h, &h.onExternalMCPGrantChanged, fn)
}

// SetInitialExternalMCPGrants 注入冷启动外部托管 MCP 授权持久化回放函数。
func (h *Host) SetInitialExternalMCPGrants(fn func(pluginID string) bool) {
	storeCallback(h, &h.initialExternalMCPGrantsFn, fn)
}

// ExternalMCPGranted 返回指定插件当前是否已获得用户显式授予的外部托管 MCP 权限。
func (h *Host) ExternalMCPGranted(pluginID string) bool {
	if h == nil || h.closed.Load() {
		return false
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if !h.externalMCPGrants[id] {
		return false
	}
	entry, ok := h.findCatalogPluginLocked(id)
	return ok && entry.Status == StatusEnabled && hasCapabilityGrant(entry.Capabilities, pluginapi.CapMCPExternalManage)
}

// SetExternalMCPGranted 显式授予或撤销指定插件的外部托管 MCP 权限（mcp.external_manage）。
// 授权时校验插件已启用且声明该能力，并优雅重启已运行的 onStartup 实例使新权限即时生效；撤销时立即触发回调清理连接器。
func (h *Host) SetExternalMCPGranted(pluginID string, granted bool) error {
	if h == nil || h.closed.Load() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin id is required")
	}

	var (
		toCancels         []context.CancelFunc
		toStop            []*runningInstance
		scheduleAutoStart bool
	)

	h.mu.Lock()
	if h.closed.Load() {
		h.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	wasGranted := h.externalMCPGrants[id]
	if granted {
		entry, ok := h.findCatalogPluginLocked(id)
		if !ok {
			h.mu.Unlock()
			return pluginapi.NewError(pluginapi.CodeNotFound, "plugin not found in catalog")
		}
		if entry.Status != StatusEnabled {
			h.mu.Unlock()
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "disabled or untrusted plugin cannot manage external MCP servers")
		}
		if !hasCapabilityGrant(entry.Capabilities, pluginapi.CapMCPExternalManage) {
			h.mu.Unlock()
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "plugin does not declare mcp.external_manage capability")
		}
		h.externalMCPGrants[id] = true
		h.externalMCPGrantsInit[id] = true
		if !wasGranted {
			if ep := h.externals[id]; ep != nil {
				ep.mu.Lock()
				if ep.activeInst != nil || ep.startCancel != nil {
					collectAndClearRunningLocked(ep, &toCancels, &toStop)
					ep.state = ep.idleFallbackStateLocked()
				}
				if ep.isAutoStartCandidateLocked() && h.launcherAvailableFor(ep.current) {
					scheduleAutoStart = true
				}
				ep.mu.Unlock()
				if scheduleAutoStart {
					scheduleAutoStart = h.beginAutoStartLocked()
				}
			}
		}
	} else {
		delete(h.externalMCPGrants, id)
		h.externalMCPGrantsInit[id] = true
	}
	h.rebuildCatalogLocked()
	h.mu.Unlock()

	if len(toCancels) > 0 || len(toStop) > 0 {
		h.stopInstances(toCancels, toStop, nil)
	}
	if cb := loadCallback(&h.cbMu, &h.onExternalMCPGrantChanged); cb != nil {
		cb(id, granted)
	}
	h.notifyCatalogChanged()
	if scheduleAutoStart {
		go func() {
			defer h.leaveAutoStart()
			h.runAutoPlugins(h.lifeCtx)
		}()
	}
	return nil
}

// reconcileExternalMCPAfterRefresh 在目录刷新后撤回已卸载或放弃 mcp.external_manage 声明的插件授权。
func (h *Host) reconcileExternalMCPAfterRefresh() {
	var revoked []string
	h.mu.Lock()
	for id := range h.externalMCPGrants {
		ep := h.externals[id]
		if ep == nil {
			delete(h.externalMCPGrants, id)
			delete(h.externalMCPGrantsInit, id)
			revoked = append(revoked, id)
			continue
		}
		entry, ok := h.findCatalogPluginLocked(id)
		if !ok || !hasCapabilityGrant(entry.Capabilities, pluginapi.CapMCPExternalManage) {
			delete(h.externalMCPGrants, id)
			revoked = append(revoked, id)
		}
	}
	h.mu.Unlock()
	if len(revoked) == 0 {
		return
	}
	if cb := loadCallback(&h.cbMu, &h.onExternalMCPGrantChanged); cb != nil {
		for _, id := range revoked {
			cb(id, false)
		}
	}
}

func (h *Host) notifyCatalogChanged() {
	if h == nil || h.closed.Load() {
		return
	}
	if cb := loadCallback(&h.cbMu, &h.onCatalogChanged); cb != nil {
		cb()
	}
}

func (h *Host) refreshCatalogAfterStateChange() {
	if h == nil || h.closed.Load() {
		return
	}
	h.mu.Lock()
	if h.closed.Load() {
		h.mu.Unlock()
		return
	}
	h.rebuildCatalogLocked()
	h.mu.Unlock()
	h.notifyCatalogChanged()
}

// SetUserEnabled 按用户意图启用或停用指定外部插件。
// 停用时立即切换为 StateDisabledByUser、撤销在途启动、优雅回收运行进程并同步刷新目录与 Steward 状态。
func (h *Host) SetUserEnabled(_ context.Context, pluginID string, enabled bool) error {
	if h == nil || h.closed.Load() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin id is required")
	}

	var (
		toCancels []context.CancelFunc
		toStop    []*runningInstance
	)

	h.mu.Lock()
	if h.closed.Load() {
		h.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	ep := h.externals[id]
	if ep == nil {
		h.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin not found")
	}

	ep.mu.Lock()
	ep.lastStartErr = nil
	if !enabled {
		ep.userDisabled = true
		ep.stopCooldownTimerLocked()
		collectAndClearRunningLocked(ep, &toCancels, &toStop)
		ep.resetDynamicToolsLocked()
		if ep.current != nil && !ep.current.Disabled() && ep.state != StateQuarantined {
			ep.state = StateDisabledByUser
		}
	} else {
		ep.userDisabled = false
		if ep.state == StateDisabledByUser {
			now := h.clock.Now()
			if open, _ := ep.breaker.isOpen(now); open {
				ep.openCircuitLocked(now)
			} else {
				ep.state = ep.idleFallbackStateLocked()
			}
		}
	}
	ep.mu.Unlock()

	h.rebuildCatalogLocked()
	h.mu.Unlock()

	if !enabled {
		h.stopInstances(toCancels, nil, toStop)
		if h.uiBatch != nil {
			h.uiBatch.InvalidatePlugin(id, "")
		}
		h.reconcileStewardAfterRefresh()
	}
	h.notifyCatalogChanged()
	return nil
}

// SetWaitingDeps 设置或解除插件的跨插件命名服务依赖等待状态（StateWaitingDeps），状态变化时通知目录订阅方。
func (h *Host) SetWaitingDeps(pluginID string, waiting bool, reason string) {
	diagReason, stopFn := h.setWaitingDeps(pluginID, waiting, reason, true)
	if stopFn != nil {
		stopFn()
	}
	if diagReason != "" {
		h.reportDiagnostic("waiting_deps", strings.TrimSpace(pluginID), errors.New(diagReason))
	}
}

// SetWaitingDepsQuiet 设置或解除跨插件命名服务依赖等待状态但不向外触发 OnCatalogChanged 或同步诊断/停机回调；
// 返回的新增诊断说明与待执行的实例停止闭包供 Runtime 在释放 syncMu 后统一派发，杜绝持锁重入死锁。
func (h *Host) SetWaitingDepsQuiet(pluginID string, waiting bool, reason string) (diagReason string, stopFn func()) {
	return h.setWaitingDeps(pluginID, waiting, reason, false)
}

func (h *Host) setWaitingDeps(pluginID string, waiting bool, reason string, notify bool) (diagReason string, stopFn func()) {
	if h == nil || h.closed.Load() {
		return "", nil
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return "", nil
	}

	var (
		toCancels []context.CancelFunc
		toStop    []*runningInstance
	)

	h.mu.Lock()
	if h.closed.Load() {
		h.mu.Unlock()
		return "", nil
	}
	ep := h.externals[id]
	if ep == nil {
		h.mu.Unlock()
		return "", nil
	}

	trimmedReason := strings.TrimSpace(reason)
	ep.mu.Lock()
	prevWaiting := ep.waitingDeps
	prevReason := ep.waitingDepsWhy
	prevState := ep.state
	ep.waitingDeps = waiting
	ep.waitingDepsWhy = trimmedReason
	if waiting {
		ep.lastStartErr = nil
		collectAndClearRunningLocked(ep, &toCancels, &toStop)
		ep.resetDynamicToolsLocked()
		if ep.current != nil && !ep.current.Disabled() && !ep.userDisabled && ep.state != StateQuarantined {
			ep.state = StateWaitingDeps
		}
	} else if ep.state == StateWaitingDeps {
		ep.state = ep.idleFallbackStateLocked()
	}
	changed := prevWaiting != ep.waitingDeps ||
		prevReason != ep.waitingDepsWhy ||
		prevState != ep.state ||
		len(toCancels) > 0 ||
		len(toStop) > 0
	ep.mu.Unlock()

	// 因为依赖等待状态与实例均未变化，所以跳过无意义的目录重建与全量通知，避免 reconcileServices 循环放大回调风暴。
	if !changed {
		h.mu.Unlock()
		return "", nil
	}
	h.rebuildCatalogLocked()
	h.mu.Unlock()

	if waiting {
		if len(toCancels) > 0 || len(toStop) > 0 {
			stopFn = func() {
				h.stopInstances(toCancels, toStop, nil)
				h.reconcileStewardAfterRefresh()
			}
		} else {
			stopFn = func() {
				h.reconcileStewardAfterRefresh()
			}
		}
		if trimmedReason != "" && trimmedReason != prevReason {
			diagReason = trimmedReason
		}
	}
	if notify {
		h.notifyCatalogChanged()
	}
	return diagReason, stopFn
}

// SetServiceConflict 记录或清除跨插件命名服务冲突诊断（diagnostic 为空时清除该服务的历史冲突记录），并上报宿主诊断告警。
func (h *Host) SetServiceConflict(serviceName, diagnostic string) {
	if h == nil || h.closed.Load() {
		return
	}
	svc := strings.TrimSpace(serviceName)
	if svc == "" {
		return
	}
	diag := strings.TrimSpace(diagnostic)

	changed := false
	h.mu.Lock()
	if !h.closed.Load() {
		if h.serviceConflicts == nil {
			h.serviceConflicts = make(map[string]string)
		}
		if diag == "" {
			delete(h.serviceConflicts, svc)
		} else if h.serviceConflicts[svc] != diag {
			h.serviceConflicts[svc] = diag
			changed = true
		}
	}
	h.mu.Unlock()

	if diag != "" && changed {
		h.reportDiagnostic("service_conflict", svc, errors.New(diag))
	}
}

// ServiceConflicts 返回当前记录的跨插件命名服务冲突诊断只读快照副本（serviceName -> 诊断说明）。
func (h *Host) ServiceConflicts() map[string]string {
	if h == nil {
		return map[string]string{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string]string, len(h.serviceConflicts))
	for svc, diag := range h.serviceConflicts {
		out[svc] = diag
	}
	return out
}

func (h *Host) applyToolsSync(pluginID string, inst *runningInstance, tools []pluginapi.ToolDef) {
	if h == nil || h.closed.Load() || inst == nil {
		return
	}
	deny := func() {
		h.deniedCaps.Add(1)
		h.reportDiagnostic("tools.sync", pluginID, pluginapi.NewError(pluginapi.CodePermissionDenied, "tools.sync requires instance and current manifest grants"))
	}
	if !hasCapabilityGrant(inst.manifest.Capabilities, pluginapi.CapToolsSync) {
		deny()
		return
	}
	cloned := cloneToolDefs(tools)
	var syncSeq uint64
	var revoked bool

	h.mu.Lock()
	if ep := h.externals[pluginID]; ep != nil && !h.closed.Load() {
		ep.mu.Lock()
		// 热更新可能已撤销旧实例的授权，提交时必须在目录锁内复核当前清单。
		revoked = ep.current == nil || !hasCapabilityGrant(ep.current.Manifest.Capabilities, pluginapi.CapToolsSync)
		if !revoked && ep.activeInst == inst && !ep.userDisabled && !ep.waitingDeps {
			ep.dynamicTools = cloned
			ep.hasDynamicTools = true
			ep.tools, ep.toolAliases = buildToolMaps(cloned)
			ep.toolsSyncSeq++
			syncSeq = ep.toolsSyncSeq
		}
		ep.mu.Unlock()
		if syncSeq != 0 {
			h.rebuildCatalogLocked()
		}
	}
	h.mu.Unlock()

	if revoked {
		deny()
	}
	if syncSeq == 0 {
		return
	}
	// 先完成带代际与单调序号校验的 Agent 工具桥接同步，再对外发布目录变化，避免目录回调观测到新 ToolCount 但工具注册表滞后。
	h.cbMu.RLock()
	cb := h.onToolsSync
	h.cbMu.RUnlock()
	if cb != nil {
		cb(pluginID, inst.instanceGen, syncSeq, cloneToolDefs(cloned))
	}
	h.notifyCatalogChanged()
}

// SendProcessStdioEvent 向当前活跃插件实例推送受控子进程 stdio 流式事件，未运行时返回 process_exited。
func (h *Host) SendProcessStdioEvent(pluginID string, ev pluginapi.ProcessStdioEvent) error {
	return h.SendProcessStdioEventToGeneration(pluginID, 0, ev)
}

// SendProcessStdioEventToGeneration 按 (pluginID, instanceGen) 精准投递受控子进程 stdio 事件（覆盖 activeInst 与 ep.retired）。
func (h *Host) SendProcessStdioEventToGeneration(pluginID string, instanceGen uint64, ev pluginapi.ProcessStdioEvent) error {
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	ep.mu.Lock()
	var inst *runningInstance
	if instanceGen == 0 {
		if ep.state == StateReady && ep.activeInst != nil && ep.activeInst.transport != nil {
			inst = ep.activeInst
		}
	} else if ep.activeInst != nil && ep.activeInst.instanceGen == instanceGen && ep.activeInst.transport != nil {
		inst = ep.activeInst
	} else {
		for _, ri := range ep.retired {
			if ri.instanceGen == instanceGen && ri.transport != nil {
				inst = ri
				break
			}
		}
	}
	ep.mu.Unlock()
	if inst == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance is not running")
	}
	return inst.transport.SendProcessStdioEvent(ev)
}

func checkPreAbortedContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline already exceeded")
		}
		return pluginapi.NewError(pluginapi.CodeCancelled, "request context already cancelled")
	}
	return nil
}

// SetSessionStewardLookup 绑定可信单会话代管归属查询，外部传输同样经统一能力网关裁决。
func (h *Host) SetSessionStewardLookup(lookup func(context.Context, string, string) bool) {
	if h != nil && h.capGate != nil {
		h.capGate.SetSessionSteward(lookup)
	}
}

// SetSessionOwnerLookup 绑定可信会话归属插件查询，供 observe="owned" 事件投递执行双重 fail-closed 复核。
func (h *Host) SetSessionOwnerLookup(lookup func(context.Context, string) string) {
	storeCallback(h, &h.sessionOwnerLookup, lookup)
}
