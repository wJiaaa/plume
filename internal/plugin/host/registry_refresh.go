// 插件目录扫描刷新、冷启停用态回放、预 staging 校验、热重载目录同步与常驻插件自动预热（Host.Refresh / Host.StartAutoPlugins）。
package pluginhost

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

type preStageResult struct {
	gen string
	img VerifiedImage
	err error
}

// Refresh 重新扫描插件目录并原子更新已验证索引；扫描超过 128 项或目录非法时保留上次良好索引。
// 替换已激活/已暂存插件代际时先在锁外暂存并逐字节核验新候选产物与 UIAssets 的 SHA-256，校验失败保留仍在服务且受信的旧映像，绝不提前撤旧。
// 绝不在扫描锁内阻塞启动外部进程；仅对声明 ActivationOnStartup 的就绪常驻插件在返回前异步受控预热。
func (h *Host) Refresh(_ context.Context) (Catalog, error) {
	if h.closed.Load() {
		return h.List(), pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}

	discoveredDisk, err := trust.DiscoverPluginRoots(h.cfg.PluginRoots, h.verifier, h.cfg.TrustPolicy, h.cfg.HostAPI, h.cfg.Target)
	if err != nil {
		return h.List(), err
	}

	// 第一阶段（L1 -> L2 只读采集）：找出已激活或已暂存旧映像的外部插件与首次发现的插件 ID，
	// 便于在锁外完成 staging 完整性校验与冷启禁用态判定；跳过测试用进程内夹具同名磁盘候选。
	type preCheckItem struct {
		cand *trust.DiscoveredPlugin
	}
	var (
		toPreStage []preCheckItem
		newCandIDs []string
	)
	oldStagedToVerify := make(map[string]VerifiedImage)

	h.mu.RLock()
	if h.closed.Load() {
		cat := h.catalog
		h.mu.RUnlock()
		return cloneCatalog(cat), pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	for _, cand := range discoveredDisk {
		if _, isInProc := h.inProcSpecs[cand.ID]; isInProc {
			continue
		}
		ep, ok := h.externals[cand.ID]
		if !ok {
			newCandIDs = append(newCandIDs, cand.ID)
			continue
		}
		ep.mu.Lock()
		oldCand := ep.current
		hasLiveOrStaged := ep.activeInst != nil || ep.stagedImage != nil || ep.startingImage != nil
		if ep.stagedImage != nil {
			oldStagedToVerify[cand.ID] = *ep.stagedImage
		} else if ep.startingImage != nil {
			oldStagedToVerify[cand.ID] = *ep.startingImage
		}
		needQuarantineRecheck := ep.state == StateQuarantined && !cand.Disabled()
		if needQuarantineRecheck || (hasLiveOrStaged && oldCand != nil && !oldCand.Disabled() && !cand.Disabled() && candidateChanged(oldCand, cand)) {
			toPreStage = append(toPreStage, preCheckItem{cand: cand})
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	// 锁外执行冷启动持久化禁用态与外部 MCP 授权回放查询、新候选 staging 核验与旧 staging 完整性校验（绝不持锁回调或磁盘散列）。
	var initialDisabled map[string]bool
	if h.cfg.InitialEnabledFn != nil && len(newCandIDs) > 0 {
		initialDisabled = make(map[string]bool, len(newCandIDs))
		for _, id := range newCandIDs {
			if !h.cfg.InitialEnabledFn(id) {
				initialDisabled[id] = true
			}
		}
	}
	initialSessionManage := collectInitialBoolMap(newCandIDs, loadCallback(&h.cbMu, &h.initialSessionManageGrantsFn))
	initialExternalMCP := collectInitialBoolMap(newCandIDs, loadCallback(&h.cbMu, &h.initialExternalMCPGrantsFn))
	preStaged := make(map[string]preStageResult, len(toPreStage))
	for _, item := range toPreStage {
		img, serr := prepareStagedImage(h.cfg.StagingDir, item.cand)
		preStaged[item.cand.ID] = preStageResult{gen: item.cand.Generation, img: img, err: serr}
	}
	oldStagedValid := make(map[string]bool, len(oldStagedToVerify))
	for id, img := range oldStagedToVerify {
		oldStagedValid[id] = verifyStagedImage(img)
	}

	// 第二阶段（L1 -> L2 原子交接）：绝不违反锁序。
	var (
		toStop      []*runningInstance
		toForceKill []*runningInstance
		toCancels   []context.CancelFunc
	)

	h.mu.Lock()
	if h.closed.Load() {
		cat := h.catalog
		h.mu.Unlock()
		return cloneCatalog(cat), pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}

	// 在持 L1 锁的原子交接阶段保留测试用进程内夹具并记录同名磁盘遮蔽，确保外部扫描不会误摘测试夹具。
	seen := make(map[string]struct{}, len(discoveredDisk)+len(h.inProcSpecs))
	h.preserveInProcFixturesLocked(discoveredDisk, seen)
	for _, cand := range discoveredDisk {
		if cand == nil {
			continue
		}
		if _, isInProc := h.inProcSpecs[cand.ID]; isInProc {
			continue
		}
		seen[cand.ID] = struct{}{}

		existing, ok := h.externals[cand.ID]
		if !ok {
			tools, aliases := toolMapsFromCand(cand)
			var stagedImg *VerifiedImage
			if ps, checked := preStaged[cand.ID]; checked && ps.gen == cand.Generation && ps.err == nil {
				imgCopy := ps.img
				stagedImg = &imgCopy
			}
			ep := &externalPlugin{
				id:           cand.ID,
				host:         h,
				userDisabled: initialDisabled[cand.ID],
				current:      cand,
				stagedImage:  stagedImg,
				tools:        tools,
				toolAliases:  aliases,
				events:       eventMap(cand),
				callbacks:    callbackMap(cand),
				breaker:      newCircuitBreaker(h.cfg.CircuitWindow, h.cfg.CircuitOpenDuration, h.cfg.CircuitThreshold),
			}
			ep.state = ep.idleFallbackStateLocked()
			h.externals[cand.ID] = ep
			applyInitialGrantLocked(h.sessionManageGrantsInit, h.sessionManageGrants, cand, initialSessionManage, pluginapi.CapSessionManage)
			applyInitialGrantLocked(h.externalMCPGrantsInit, h.externalMCPGrants, cand, initialExternalMCP, pluginapi.CapMCPExternalManage)
			continue
		}

		existing.mu.Lock()
		h.reconcileExistingPluginLocked(existing, cand, preStaged, oldStagedValid, &toStop, &toForceKill, &toCancels)
		existing.mu.Unlock()
	}

	// 已从磁盘删除的插件：立即停止接单、撤销在途启动并强杀含 ep.retired 在内的全部存活进程。
	for id, ep := range h.externals {
		if _, stillThere := seen[id]; stillThere {
			continue
		}
		ep.mu.Lock()
		ep.stopCooldownTimerLocked()
		collectAndClearRunningLocked(ep, &toCancels, &toForceKill)
		ep.stagedImage = nil
		ep.mu.Unlock()
		delete(h.externals, id)
		h.uiBatch.InvalidatePlugin(id, "")
	}

	scheduleAutoStart := !h.closed.Load() && h.hasAutoStartCandidatesLocked() && h.beginAutoStartLocked()
	h.rebuildCatalogLocked()
	cat := h.catalog
	h.mu.Unlock()

	h.stopInstances(toCancels, toStop, toForceKill)
	h.reconcileSessionManageAfterRefresh()
	h.reconcileExternalMCPAfterRefresh()
	h.notifyCatalogChanged()
	if scheduleAutoStart {
		go func() {
			defer h.leaveAutoStart()
			h.runAutoPlugins(h.lifeCtx)
		}()
	}
	return cloneCatalog(cat), nil
}

func collectInitialBoolMap(ids []string, fn func(string) bool) map[string]bool {
	if fn == nil || len(ids) == 0 {
		return nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if fn(id) {
			out[id] = true
		}
	}
	return out
}

func applyInitialGrantLocked(initMap, grants map[string]bool, cand *trust.DiscoveredPlugin, allowed map[string]bool, capName pluginapi.Capability) {
	if initMap[cand.ID] {
		return
	}
	initMap[cand.ID] = true
	if allowed[cand.ID] && hasCapabilityGrant(cand.Manifest.Capabilities, capName) {
		grants[cand.ID] = true
	}
}

func (h *Host) preserveInProcFixturesLocked(discoveredDisk []*trust.DiscoveredPlugin, seen map[string]struct{}) {
	for id, rec := range h.inProcSpecs {
		if rec == nil {
			continue
		}
		seen[id] = struct{}{}
		existing, ok := h.externals[id]
		if !ok {
			continue
		}
		cp := cloneDiscoveredPlugin(rec.template)
		for _, cand := range discoveredDisk {
			if cand != nil && cand.ID == id {
				cp.Shadows = appendShadow(cp.Shadows, cand)
			}
		}
		existing.mu.Lock()
		if existing.current == nil || !slices.Equal(existing.current.Shadows, cp.Shadows) {
			existing.current = cp
		}
		existing.mu.Unlock()
	}
}

func (h *Host) hasAutoStartCandidatesLocked() bool {
	for _, ep := range h.externals {
		ep.mu.Lock()
		eligible := ep.isAutoStartCandidateLocked() && h.launcherAvailableFor(ep.current)
		ep.mu.Unlock()
		if eligible {
			return true
		}
	}
	return false
}

func candidateChanged(oldCand, cand *trust.DiscoveredPlugin) bool {
	return oldCand.Origin != cand.Origin ||
		oldCand.Generation != cand.Generation ||
		oldCand.KeyID != cand.KeyID ||
		oldCand.Unsigned != cand.Unsigned ||
		oldCand.LocalTrusted != cand.LocalTrusted ||
		oldCand.ReservedPlumeAuthorized != cand.ReservedPlumeAuthorized
}

func (h *Host) reconcileExistingPluginLocked(
	existing *externalPlugin,
	cand *trust.DiscoveredPlugin,
	preStaged map[string]preStageResult,
	oldStagedValid map[string]bool,
	toStop *[]*runningInstance,
	toForceKill *[]*runningInstance,
	toCancels *[]context.CancelFunc,
) {
	// 1. 按各代自身签名/本地指纹身份独立重核：已撤销/不再受信的退役、活跃与在途实例必须立即强杀并清理回合映射。
	if len(existing.retired) > 0 {
		keptRetired := existing.retired[:0]
		for _, ri := range existing.retired {
			if !h.isInstanceStillTrustedLocked(existing.id, ri) {
				existing.clearTurnsForInstanceLocked(ri)
				*toForceKill = append(*toForceKill, ri)
			} else {
				keptRetired = append(keptRetired, ri)
			}
		}
		existing.retired = keptRetired
	}
	if existing.startCancel != nil && !existing.isStartingStillTrustedLocked(h) {
		*toCancels = append(*toCancels, existing.startCancel)
		existing.clearStartingLocked()
	}
	if existing.activeInst != nil && !h.isInstanceStillTrustedLocked(existing.id, existing.activeInst) {
		existing.clearTurnsForInstanceLocked(existing.activeInst)
		*toForceKill = append(*toForceKill, existing.activeInst)
		existing.activeInst = nil
		if existing.state == StateReady {
			existing.state = existing.idleFallbackStateLocked()
		}
	}

	oldCand := existing.current
	oldTrustOK := oldCand != nil && !oldCand.Disabled() && h.isCandidateStillTrustedLocked(oldCand)
	if !oldTrustOK {
		existing.stagedImage = nil
	}
	inFlightVerified := oldTrustOK &&
		existing.startCancel != nil &&
		existing.startingImage != nil &&
		existing.startingImage.Generation == oldCand.Generation &&
		existing.isStartingStillTrustedLocked(h)
	oldUsable := oldTrustOK && (existing.activeInst != nil || oldStagedValid[cand.ID] || inFlightVerified)

	// 2. 独立评估磁盘新候选 cand：本地信任目录资产异常或签名被篡改验签失败时立即隔离并强杀全代际实例。
	if cand.Disabled() {
		localCompromised := oldCand != nil && oldCand.LocalTrusted && oldCand.DirPath == cand.DirPath
		sigTampered := cand.DisabledCode == pluginapi.CodeUntrusted && isSignatureTamperReason(cand.DisabledReason)
		if !oldUsable || localCompromised || sigTampered {
			quarantineExistingLocked(existing, cand, toForceKill, toCancels)
		}
		return
	}

	// 3. 新候选清单与信任均合法。
	if oldCand == nil || oldCand.Disabled() || !oldTrustOK || existing.state == StateQuarantined || candidateChanged(oldCand, cand) {
		if ps, checked := preStaged[cand.ID]; checked && ps.gen == cand.Generation {
			if ps.err != nil {
				if oldUsable {
					// 新候选产物或 UI 资产不完整/摘要不符：保留仍受信的旧版映像与存活 PID，绝不撤旧。
					return
				}
				bad := *cand
				bad.DisabledCode = trust.CodeFromErr(ps.err, pluginapi.CodeUntrusted)
				bad.DisabledReason = ps.err.Error()
				quarantineExistingLocked(existing, &bad, toForceKill, toCancels)
				return
			}
			imgCopy := ps.img
			existing.stagedImage = &imgCopy
		} else if existing.activeInst != nil || existing.stagedImage != nil || existing.startingImage != nil {
			if oldUsable {
				return
			}
			existing.stagedImage = nil
		} else {
			// 从未激活的插件保持懒暂存。
			existing.stagedImage = nil
		}

		// 原子交接新版本：撤销过时代际的在途启动并退休旧实例。
		if existing.startCancel != nil {
			*toCancels = append(*toCancels, existing.startCancel)
			existing.clearStartingLocked()
		}
		if existing.activeInst != nil {
			oldInst := existing.activeInst
			oldInst.mu.Lock()
			oldInst.retired = true
			busy := oldInst.isBusyLocked()
			oldInst.mu.Unlock()
			existing.activeInst = nil
			if !busy {
				*toStop = append(*toStop, oldInst)
			} else {
				existing.retired = append(existing.retired, oldInst)
			}
		}
		existing.current = cand
		existing.lastStartErr = nil
		existing.hasDynamicTools = false
		existing.dynamicTools = nil
		existing.tools, existing.toolAliases = toolMapsFromCand(cand)
		existing.events = eventMap(cand)
		existing.callbacks = callbackMap(cand)
		if existing.state == StateQuarantined || existing.state == StateReady {
			existing.state = existing.idleFallbackStateLocked()
		}
		return
	}

	if existing.stagedImage == nil {
		if ps, checked := preStaged[cand.ID]; checked && ps.gen == cand.Generation && ps.err == nil {
			imgCopy := ps.img
			existing.stagedImage = &imgCopy
		}
	}
	if oldCand.Origin != cand.Origin || oldCand.DirPath != cand.DirPath || !slices.Equal(oldCand.Shadows, cand.Shadows) {
		existing.current = cand
	}
}

func isSignatureTamperReason(reason string) bool {
	return strings.Contains(reason, "Ed25519 signature") ||
		strings.Contains(reason, "manifest.sig") ||
		strings.Contains(reason, "signature file") ||
		strings.Contains(reason, "signature JSON") ||
		strings.Contains(reason, "signature field") ||
		strings.Contains(reason, "signature algorithm")
}

func quarantineExistingLocked(
	existing *externalPlugin,
	cand *trust.DiscoveredPlugin,
	toForceKill *[]*runningInstance,
	toCancels *[]context.CancelFunc,
) {
	collectAndClearRunningLocked(existing, toCancels, toForceKill)
	existing.stopCooldownTimerLocked()
	existing.current = cand
	existing.stagedImage = nil
	existing.hasDynamicTools = false
	existing.dynamicTools = nil
	existing.tools = nil
	existing.toolAliases = nil
	existing.events = nil
	existing.callbacks = nil
	existing.state = StateQuarantined
}

func (h *Host) stopInstances(toCancels []context.CancelFunc, toGraceful, toForceKill []*runningInstance) {
	for _, cancel := range toCancels {
		cancel()
	}
	total := len(toGraceful) + len(toForceKill)
	if total == 0 {
		return
	}
	var stopWG sync.WaitGroup
	stopOne := func(inst *runningInstance, graceful bool) {
		if total == 1 {
			_ = inst.terminate(graceful, h.cfg.ShutdownGrace)
			return
		}
		stopWG.Add(1)
		go func() {
			defer stopWG.Done()
			_ = inst.terminate(graceful, h.cfg.ShutdownGrace)
		}()
	}
	for _, inst := range toGraceful {
		stopOne(inst, true)
	}
	for _, inst := range toForceKill {
		stopOne(inst, false)
	}
	stopWG.Wait()
}

// CurrentLocale 返回宿主当前解析后的界面语言（zh-Hans 或 en），供新启动插件注入 PLUME_LOCALE。
func (h *Host) CurrentLocale() string {
	if h != nil {
		if v := h.locale.Load(); v != nil {
			return *v
		}
	}
	return pluginapi.LocaleZhHans
}

// SetLocale 同步发布启动语言，合并在途变更并仅通知就绪实例。
func (h *Host) SetLocale(ctx context.Context, locale string) {
	if h == nil || (ctx != nil && ctx.Err() != nil) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.draining.Load() || h.closed.Load() {
		return
	}
	norm := pluginapi.NormalizeLocale(locale)
	h.locale.Store(&norm)
	if len(h.allInsts) > 0 && !h.localeSending {
		h.localeSending = true
		h.startWG.Add(1)
		go h.broadcastLocale()
	}
}

func (h *Host) broadcastLocale() {
	defer h.startWG.Done()
	for {
		// 语言与实例列表必须一起取快照，避免旧值发到刚刚重开的实例。
		h.mu.RLock()
		locale := h.locale.Load()
		var ready []*runningInstance
		for _, ep := range h.externals {
			ep.mu.Lock()
			if ep.state == StateReady && ep.activeInst != nil {
				ready = append(ready, ep.activeInst)
			}
			ep.mu.Unlock()
		}
		h.mu.RUnlock()

		ctx, cancel := context.WithTimeout(h.wakeCtx, 3*time.Second)
		for _, inst := range ready {
			if err := inst.sendLocale(ctx, *locale); err != nil && !h.draining.Load() {
				h.reportDiagnostic("state.sync:locale", inst.plugin.id, err)
			}
		}
		cancel()
		h.mu.Lock()
		// 即使切回原语言，中间启动的实例也可能持有不同初值。
		if h.draining.Load() || h.locale.Load() == locale {
			h.localeSending = false
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
	}
}

func (inst *runningInstance) sendLocale(ctx context.Context, locale string) error {
	raw, err := json.Marshal(struct {
		Locale string `json:"locale"`
	}{Locale: locale})
	if err != nil {
		return err
	}
	return inst.transport.SendStateSync(ctx, pluginapi.StateSyncBody{Scope: pluginapi.StateScopeLocale, Data: raw})
}
