// services_reconcile.go 负责外部插件全量目录子系统同步、工具桥接对齐、已移除插件清理、跨插件命名服务 DAG 拓扑收敛、
// 冲突诊断上报、逆拓扑顺序重启编排与依赖就绪后的常驻插件自启调度。
package pluginruntime

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/services"
	"plume/internal/plugin/runtime/agentbridge"
	"plume/internal/plugin/runtime/extproviders"
)

// isUntrustedBuiltinNamespaceSpoof 拦截未经官方保留域授权的外部来源伪造的 plume.* 命名空间，
// 仅放行经官方 Ed25519 签名授权（ReservedPlumeAuthorized）的 OriginMarket plume.* 市场包。
func isUntrustedBuiltinNamespaceSpoof(p pluginhost.PluginEntry) bool {
	if !pluginapi.IsBuiltinNamespace(p.ID) {
		return false
	}
	return !(p.Origin == pluginhost.OriginMarket && p.ReservedPlumeAuthorized)
}

func isPluginEntryActive(p pluginhost.PluginEntry) bool {
	return !isUntrustedBuiltinNamespaceSpoof(p) && p.Status == pluginhost.StatusEnabled && !p.UserDisabled
}

// hasActiveCatalogDrift 比较宿主最新目录快照的活跃插件集合与 Runtime 已同步的 activePlugins 是否一致。
func (rt *Runtime) hasActiveCatalogDrift() bool {
	if rt == nil || rt.host == nil {
		return false
	}
	cat := rt.host.List()
	expectedActive := make(map[string]struct{}, len(cat.Plugins))
	for _, p := range cat.Plugins {
		if isPluginEntryActive(p) {
			expectedActive[p.ID] = struct{}{}
		}
	}
	rt.catalog.mu.RLock()
	defer rt.catalog.mu.RUnlock()
	if len(expectedActive) != len(rt.catalog.activePlugins) {
		return true
	}
	for id := range expectedActive {
		if _, ok := rt.catalog.activePlugins[id]; !ok {
			return true
		}
	}
	return false
}

func (rt *Runtime) syncSubsystems() {
	rt.syncSubsystemsWithDisabled("")
}

type syncDeferredError struct {
	op  string
	err error
}

type syncProviderOp struct {
	pluginID    string
	register    bool
	expectedSrc *extproviders.PluginProviderSource
}

type syncDeferredWork struct {
	stops          []func()
	errors         []syncDeferredError
	ruleCallbacks  []func()
	engineChanged  []string
	providerOps    []syncProviderOp
	providerHubRef *extproviders.ProviderHub
	mcpChanged     func()
}

type syncDispatchPlan struct {
	deferred      syncDeferredWork
	newlyDisabled []PluginDisabledEvent
	newlyEnabled  []string
	onDisabled    func(PluginDisabledEvent)
	onEnabled     func(string)
	onChanged     func()
}

func (rt *Runtime) syncSubsystemsWithDisabled(explicitDisabledID string) {
	if rt == nil || rt.host == nil {
		return
	}
	plan, _, _ := rt.commitSubsystemsState(explicitDisabledID, "")
	rt.dispatchSyncPlan(plan)
}

func (rt *Runtime) commitSubsystemsState(explicitDisabledID, togglePID string) (syncDispatchPlan, uint64, func(string, bool)) {
	if rt == nil || rt.host == nil {
		return syncDispatchPlan{}, 0, nil
	}
	// 串行化全量子系统对账，并在派发任何宿主 RPC、实例停止或外部回调前释放 syncMu，彻底杜绝回调重入自锁。
	rt.catalog.syncMu.Lock()
	defer rt.catalog.syncMu.Unlock()

	var deferred syncDeferredWork
	cat := rt.host.List()
	servicePlan := rt.reconcileServices(cat, &deferred)
	cat = rt.host.List()

	rt.toolSync.mu.RLock()
	br := rt.toolSync.agentBridge
	ha := rt.toolSync.hookAdapter
	ph := rt.toolSync.providerHub
	rt.toolSync.mu.RUnlock()
	deferred.providerHubRef = ph

	seenIDs := make(map[string]struct{}, len(cat.Plugins))
	nextActive := make(map[string]struct{}, len(cat.Plugins))
	for _, p := range cat.Plugins {
		if isUntrustedBuiltinNamespaceSpoof(p) {
			continue
		}
		seenIDs[p.ID] = struct{}{}
		active := isPluginEntryActive(p)
		if active {
			nextActive[p.ID] = struct{}{}
		}
		rt.syncPluginSubsystems(p, active, br, ha, ph, &deferred)
	}
	rt.pruneRemovedSubsystems(seenIDs, br, ha, ph, &deferred)
	rt.pruneRemovedToolLineOwners(seenIDs, &deferred)
	rt.pruneRemovedSkinOwners(seenIDs, &deferred)
	rt.pruneRemovedReplyTransformOwners(seenIDs, &deferred)
	// 仅在冷启动首轮目录扫描完成后才按最新目录清理卸载插件的残留闹钟，避免扫描前误删磁盘持久化条目。
	if rt.alarms != nil && rt.catalog.initialRefreshDone.Load() {
		rt.alarms.PrunePlugins(seenIDs)
	}
	deferred.errors = append(deferred.errors, rt.syncManifestResources(cat)...)

	plan, toggleSeq, onStateChanged := rt.finishCatalogSyncState(seenIDs, nextActive, explicitDisabledID, togglePID)
	// 先发布启用归属再启动 onStartup 处理器，防止其登记资源时看到旧的停用快照。
	rt.scheduleServiceLifecycle(servicePlan.RestartOrder, len(servicePlan.Ready) > 0)
	rt.catalog.version.Add(1)
	for _, ev := range plan.newlyDisabled {
		if cb := rt.clearDynamicMCP(ev.PluginID); cb != nil {
			deferred.mcpChanged = cb
		}
	}
	plan.deferred = deferred
	return plan, toggleSeq, onStateChanged
}

func (rt *Runtime) dispatchSyncPlan(plan syncDispatchPlan) {
	// 因为重新启用的插件启动后可能立刻派生子会话，所以启用通知先于较慢的供应商注册派发，尽早解除上次停用留下的封锁。
	for _, id := range plan.newlyEnabled {
		if plan.onEnabled != nil && !rt.IsClosed() {
			plan.onEnabled(id)
		}
	}
	rt.flushSyncDeferredWork(plan.deferred)
	if rt.IsClosed() {
		return
	}
	for _, ev := range plan.newlyDisabled {
		if rt.IsClosed() {
			return
		}
		if plan.onDisabled != nil && rt.PluginStateEpoch(ev.PluginID) == ev.StateEpoch && !rt.IsPluginEnabled(ev.PluginID) {
			plan.onDisabled(ev)
		}
	}
	if plan.onChanged != nil && !rt.IsClosed() {
		plan.onChanged()
	}
}

func (rt *Runtime) flushSyncDeferredWork(deferred syncDeferredWork) {
	for _, stopFn := range deferred.stops {
		if stopFn != nil {
			stopFn()
		}
	}
	if deferred.mcpChanged != nil && !rt.IsClosed() {
		deferred.mcpChanged()
	}
	for _, item := range deferred.errors {
		rt.reportError(item.op, item.err)
	}
	for _, cb := range deferred.ruleCallbacks {
		if cb != nil && !rt.IsClosed() {
			cb()
		}
	}
	for _, pid := range deferred.engineChanged {
		rt.notifyProvidersChanged(pid)
	}
	rt.flushProviderOps(deferred.providerHubRef, deferred.providerOps)
}

func (rt *Runtime) flushProviderOps(ph *extproviders.ProviderHub, ops []syncProviderOp) {
	if ph == nil || len(ops) == 0 {
		return
	}
	for _, op := range ops {
		if op.register {
			if !rt.isProviderPluginActive(op.pluginID) {
				continue
			}
			src, err := ph.RegisterPlugin(op.pluginID)
			if err != nil {
				rt.reportError("provider register", err)
				continue
			}
			// RegisterPlugin 期间会冷启动插件 RPC，若并发已被停用或撤销供应商声明则按精确指针条件注销。
			if !rt.isProviderPluginActive(op.pluginID) {
				rt.unregisterPluginProviderIfSource(ph, op.pluginID, src)
				continue
			}
			rt.notifyProvidersChanged(op.pluginID)
			continue
		}
		if rt.isProviderPluginActive(op.pluginID) {
			continue
		}
		rt.unregisterPluginProviderIfSource(ph, op.pluginID, op.expectedSrc)
		// 若在注销窗口内插件被并发重新启用，立即补回注册避免新启用源丢失。
		if rt.isProviderPluginActive(op.pluginID) {
			if _, err := ph.RegisterPlugin(op.pluginID); err != nil {
				rt.reportError("provider register", err)
			} else {
				rt.notifyProvidersChanged(op.pluginID)
			}
		}
	}
}

func (rt *Runtime) isProviderPluginActive(pluginID string) bool {
	if !rt.IsPluginEnabled(pluginID) || rt.host == nil {
		return false
	}
	cat := rt.host.List()
	for _, p := range cat.Plugins {
		if p.ID == pluginID {
			return isPluginEntryActive(p) && p.Providers
		}
	}
	return false
}

func (rt *Runtime) syncPluginSubsystems(
	p pluginhost.PluginEntry,
	active bool,
	br *agentbridge.Bridge,
	ha *agentbridge.HookAdapter,
	ph *extproviders.ProviderHub,
	deferred *syncDeferredWork,
) {
	rt.syncPluginBridgeTools(p, active, br)
	if ha != nil {
		if active && len(p.Interceptors) > 0 {
			ha.SetPluginMeta(p.ID, agentbridge.PluginMeta{
				Origin:       string(p.Origin),
				Capabilities: p.Capabilities,
			})
			ha.SyncPluginInterceptors(p.ID, p.Interceptors)
		} else {
			ha.RemovePluginInterceptors(p.ID)
		}
	}
	if rt.cmdHub != nil {
		if active && len(p.Commands) > 0 {
			rt.cmdHub.SyncPluginCommands(p.ID, p.Commands)
		} else {
			rt.cmdHub.RemovePlugin(p.ID)
		}
	}
	if rt.mentionHub != nil {
		if active && hasMentionSlot(p.UISlots) {
			rt.mentionHub.RegisterPlugin(p.ID)
		} else {
			rt.mentionHub.UnregisterPlugin(p.ID)
		}
	}
	if ph != nil {
		if active && p.Providers {
			deferred.providerOps = append(deferred.providerOps, syncProviderOp{pluginID: p.ID, register: true})
		} else if src, registered := ph.Source(p.ID); registered {
			deferred.providerOps = append(deferred.providerOps, syncProviderOp{pluginID: p.ID, register: false, expectedSrc: src})
		}
	}
	meta := extproviders.EnginePluginMeta{Version: p.Version, ManifestSHA256: p.Generation}
	if changed, err := rt.syncPluginEngine(p.ID, active, meta, p.Engines); err != nil {
		op := "engine unregister"
		if active && len(p.Engines) > 0 {
			op = "engine register"
		}
		deferred.errors = append(deferred.errors, syncDeferredError{op: op, err: err})
	} else if changed {
		deferred.engineChanged = append(deferred.engineChanged, p.ID)
	}
	rt.syncToolLineRules(p.ID, active, p.UISlots, deferred)
	rt.syncSkinManifests(p.ID, active, p.UISlots, deferred)
	rt.syncReplyTransformRules(p.ID, active, p.UISlots, deferred)
}

func (rt *Runtime) pruneRemovedSubsystems(
	seenIDs map[string]struct{},
	br *agentbridge.Bridge,
	ha *agentbridge.HookAdapter,
	ph *extproviders.ProviderHub,
	deferred *syncDeferredWork,
) {
	rt.catalog.mu.RLock()
	var removed []string
	for id := range rt.catalog.knownPlugins {
		if _, ok := seenIDs[id]; !ok {
			removed = append(removed, id)
		}
	}
	rt.catalog.mu.RUnlock()
	slices.Sort(removed)
	for _, id := range removed {
		rt.prunePluginBridgeTools(id, br)
		if ha != nil {
			ha.RemovePluginInterceptors(id)
		}
		if rt.cmdHub != nil {
			rt.cmdHub.RemovePlugin(id)
		}
		if rt.mentionHub != nil {
			rt.mentionHub.UnregisterPlugin(id)
		}
		if ph != nil {
			if src, registered := ph.Source(id); registered {
				deferred.providerOps = append(deferred.providerOps, syncProviderOp{pluginID: id, register: false, expectedSrc: src})
			}
		}
		if changed, err := rt.prunePluginEngine(id); err != nil {
			deferred.errors = append(deferred.errors, syncDeferredError{op: "engine unregister", err: err})
		} else if changed {
			deferred.engineChanged = append(deferred.engineChanged, id)
		}
	}
}

func (rt *Runtime) unregisterPluginProviderIfSource(ph *extproviders.ProviderHub, pluginID string, expected *extproviders.PluginProviderSource) {
	if expected == nil {
		return
	}
	removed, err := ph.UnregisterPluginIfSource(pluginID, expected)
	if err != nil {
		rt.reportError("provider unregister", err)
	} else if removed {
		rt.notifyProvidersChanged(pluginID)
	}
}

func (rt *Runtime) finishCatalogSyncState(
	seenIDs map[string]struct{},
	nextActive map[string]struct{},
	explicitDisabledID string,
	togglePID string,
) (plan syncDispatchPlan, myToggleSeq uint64, onStateChanged func(string, bool)) {
	cutoffGen := uint64(0)
	if rt.host != nil {
		cutoffGen = rt.host.CurrentInstanceGenSeq()
	}
	rt.catalog.mu.Lock()
	mountSeqFn := rt.catalog.mountSeqFn
	disabledSet := make(map[string]struct{})
	for id := range rt.catalog.activePlugins {
		if _, stillActive := nextActive[id]; !stillActive {
			disabledSet[id] = struct{}{}
		}
	}
	if explicitDisabledID != "" {
		if _, stillActive := nextActive[explicitDisabledID]; !stillActive {
			disabledSet[explicitDisabledID] = struct{}{}
		}
	}
	disabledIDs := make([]string, 0, len(disabledSet))
	for id := range disabledSet {
		disabledIDs = append(disabledIDs, id)
	}
	slices.Sort(disabledIDs)
	if rt.catalog.enabledOrder == nil {
		rt.catalog.enabledOrder = make(map[string]uint64, len(nextActive))
	}
	if rt.catalog.stateEpoch == nil {
		rt.catalog.stateEpoch = make(map[string]uint64, len(nextActive)+len(disabledIDs))
	}
	for id := range rt.catalog.enabledOrder {
		if _, stillActive := nextActive[id]; !stillActive {
			delete(rt.catalog.enabledOrder, id)
		}
	}
	var newlyEnabled []string
	for id := range nextActive {
		if _, wasActive := rt.catalog.activePlugins[id]; !wasActive {
			newlyEnabled = append(newlyEnabled, id)
		}
	}
	slices.Sort(newlyEnabled)
	for _, id := range newlyEnabled {
		rt.catalog.enableSeq++
		rt.catalog.enabledOrder[id] = rt.catalog.enableSeq
		rt.catalog.stateEpoch[id]++
	}
	var cutoffMountSeq uint64
	if len(disabledIDs) > 0 && mountSeqFn != nil {
		cutoffMountSeq = mountSeqFn()
	}
	plan.newlyEnabled = newlyEnabled
	plan.newlyDisabled = make([]PluginDisabledEvent, 0, len(disabledIDs))
	for _, id := range disabledIDs {
		rt.catalog.stateEpoch[id]++
		plan.newlyDisabled = append(plan.newlyDisabled, PluginDisabledEvent{
			PluginID:          id,
			CutoffMountSeq:    cutoffMountSeq,
			CutoffInstanceGen: cutoffGen,
			StateEpoch:        rt.catalog.stateEpoch[id],
		})
	}
	if togglePID != "" {
		if rt.catalog.toggleSeq == nil {
			rt.catalog.toggleSeq = make(map[string]uint64)
		}
		rt.catalog.toggleSeq[togglePID]++
		myToggleSeq = rt.catalog.toggleSeq[togglePID]
	}
	rt.catalog.activePlugins = nextActive
	rt.catalog.knownPlugins = seenIDs
	plan.onDisabled = rt.catalog.onPluginDisabled
	plan.onEnabled = rt.catalog.onPluginEnabled
	plan.onChanged = rt.catalog.onCatalogChanged
	onStateChanged = rt.catalog.onPluginStateChanged
	rt.catalog.mu.Unlock()
	return plan, myToggleSeq, onStateChanged
}

func hasMentionSlot(slots []pluginapi.UISlotDecl) bool {
	for _, s := range slots {
		if s.Kind == pluginapi.UISlotMentions || strings.EqualFold(strings.TrimSpace(string(s.Kind)), string(pluginapi.UISlotMentions)) {
			return true
		}
	}
	return false
}

func (rt *Runtime) reconcileServices(cat pluginhost.Catalog, deferred *syncDeferredWork) services.TransitionPlan {
	if rt.svcReg == nil || rt.host == nil {
		return services.TransitionPlan{}
	}
	specs := []services.PluginSpec{{
		PluginID: "plume.host", Generation: "1", Enabled: true,
		Provides: []pluginapi.ServiceDecl{
			{Name: "plume.plan", Version: "1"},
			{Name: "plume.mcp", Version: "1"},
		},
	}}
	for _, p := range cat.Plugins {
		if isUntrustedBuiltinNamespaceSpoof(p) {
			continue
		}
		enabled := (p.Status == pluginhost.StatusEnabled || p.DisabledCode == pluginapi.CodeDependencyMissing) && !p.UserDisabled
		gen := strings.TrimSpace(p.Generation)
		if gen == "" {
			gen = strings.TrimSpace(p.Version)
		}
		specs = append(specs, services.PluginSpec{
			PluginID:   p.ID,
			Generation: gen,
			Enabled:    enabled,
			Provides:   externalServiceDecls(p.Provides),
			Inject:     p.Inject,
		})
	}
	plan := rt.svcReg.Reconcile(specs)
	for _, id := range plan.Ready {
		if _, stopFn := rt.host.SetWaitingDepsQuiet(id, false, ""); stopFn != nil && deferred != nil {
			deferred.stops = append(deferred.stops, stopFn)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(plan.WaitingDeps)) {
		missing := plan.WaitingDeps[id]
		if diag, stopFn := rt.host.SetWaitingDepsQuiet(id, true, "missing services: "+strings.Join(missing, ", ")); deferred != nil {
			if stopFn != nil {
				deferred.stops = append(deferred.stops, stopFn)
			}
			if diag != "" {
				deferred.errors = append(deferred.errors, syncDeferredError{
					op:  "host:waiting_deps:" + id,
					err: errors.New(diag),
				})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(plan.CycleErrors)) {
		reason := plan.CycleErrors[id]
		if diag, stopFn := rt.host.SetWaitingDepsQuiet(id, true, reason); deferred != nil {
			if stopFn != nil {
				deferred.stops = append(deferred.stops, stopFn)
			}
			if diag != "" {
				deferred.errors = append(deferred.errors, syncDeferredError{
					op:  "host:waiting_deps:" + id,
					err: errors.New(diag),
				})
			}
		}
	}

	// 同步服务冲突诊断：清除已消除的旧冲突，登记新冲突并延后至 syncMu 锁外统一通过 runtime 错误通道记录。
	prevConflicts := rt.host.ServiceConflicts()
	for svc := range prevConflicts {
		if _, stillConflicted := plan.Conflicts[svc]; !stillConflicted {
			rt.host.SetServiceConflict(svc, "")
		}
	}
	for _, svc := range slices.Sorted(maps.Keys(plan.Conflicts)) {
		diag := strings.TrimSpace(plan.Conflicts[svc])
		if diag == "" {
			continue
		}
		rt.host.SetServiceConflict(svc, diag)
		if prevConflicts[svc] != diag && deferred != nil {
			deferred.errors = append(deferred.errors, syncDeferredError{
				op:  "service-conflict",
				err: errors.New(diag),
			})
		}
	}

	return plan
}

func externalServiceDecls(decls []pluginapi.ServiceDecl) []pluginapi.ServiceDecl {
	var out []pluginapi.ServiceDecl
	for _, decl := range decls {
		if decl.Name != "plume.plan" && decl.Name != "plume.mcp" {
			out = append(out, decl)
		}
	}
	return out
}

func (rt *Runtime) syncPluginBridgeTools(p pluginhost.PluginEntry, active bool, br *agentbridge.Bridge) {
	if rt == nil {
		return
	}
	pid := strings.TrimSpace(p.ID)
	if pid == "" {
		return
	}

	// 严格遵循单向锁序 toolsSyncMu -> toolSync.mu -> br.mu，持锁期间绝不调用 rt.host.*。
	rt.toolSync.toolsSyncMu.Lock()
	defer rt.toolSync.toolsSyncMu.Unlock()

	toolsToSync := p.ToolDefs
	generationChanged := false
	rt.toolSync.mu.Lock()
	if active {
		if rt.toolSync.manifestTools == nil {
			rt.toolSync.manifestTools = make(map[string]manifestToolsSnapshot)
		}
		existing, hasCached := rt.toolSync.manifestTools[pid]
		// 安装代际切换时必须立即清除旧代际动态工具缓存，杜绝退休旧实例的动态工具在新代际二次对账时复活。
		if hasCached && existing.generation != p.Generation {
			generationChanged = true
			delete(rt.toolSync.dynamicToolGen, pid)
			delete(rt.toolSync.dynamicToolSeq, pid)
			delete(rt.toolSync.dynamicToolDefs, pid)
		}
		// 因为动态 tools.sync 可能覆盖目录快照里的 ToolDefs，所以同一 Generation 仅在无动态工具或首次同步时刷新静态基线。
		if !hasCached || existing.generation != p.Generation || rt.toolSync.dynamicToolGen[pid] == 0 {
			rt.toolSync.manifestTools[pid] = manifestToolsSnapshot{
				generation: p.Generation,
				defs:       cloneRuntimeToolDefs(p.ToolDefs),
			}
		}
		// 同 Generation 插件已有运行实例推送的动态工具时，沿用最新动态工具集，避免旧目录快照交错回滚覆盖。
		if rt.toolSync.dynamicToolGen[pid] > 0 && (!hasCached || existing.generation == p.Generation) {
			if dynDefs, hasDyn := rt.toolSync.dynamicToolDefs[pid]; hasDyn {
				toolsToSync = cloneRuntimeToolDefs(dynDefs)
			}
		}
	} else {
		delete(rt.toolSync.dynamicToolGen, pid)
		delete(rt.toolSync.dynamicToolSeq, pid)
		delete(rt.toolSync.dynamicToolDefs, pid)
	}
	rt.toolSync.mu.Unlock()

	if br == nil {
		return
	}
	if active {
		br.SyncPluginTools(pid, toolsToSync)
		br.SetPluginEnabled(pid, true)
		if generationChanged {
			rt.bumpBridgeInstanceGenLocked(br, pid)
		}
		return
	}
	br.RemovePluginTools(pid)
	br.SetPluginEnabled(pid, false)
	rt.bumpBridgeInstanceGenLocked(br, pid)
}

func (rt *Runtime) prunePluginBridgeTools(pluginID string, br *agentbridge.Bridge) {
	if rt == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}

	// 严格遵循单向锁序 toolsSyncMu -> toolSync.mu -> br.mu，避免卸载清理与并发 tools.sync 交错写 br。
	rt.toolSync.toolsSyncMu.Lock()
	defer rt.toolSync.toolsSyncMu.Unlock()

	rt.toolSync.mu.Lock()
	delete(rt.toolSync.dynamicToolGen, pid)
	delete(rt.toolSync.dynamicToolSeq, pid)
	delete(rt.toolSync.dynamicToolDefs, pid)
	delete(rt.toolSync.manifestTools, pid)
	rt.toolSync.mu.Unlock()

	if br != nil {
		br.RemovePluginTools(pid)
		br.SetPluginEnabled(pid, false)
		rt.bumpBridgeInstanceGenLocked(br, pid)
	}
}
