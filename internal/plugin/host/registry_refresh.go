// 插件目录扫描刷新、冷启停用态回放、预 staging 校验、热重载目录同步与常驻插件自动预热（Host.Refresh / Host.StartAutoPlugins）。
package pluginhost

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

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

	discovered, err := trust.DiscoverPluginRoots(h.cfg.PluginRoots, h.verifier, h.cfg.TrustPolicy, h.cfg.HostAPI, h.cfg.Target)
	if err != nil {
		return h.List(), err
	}

	// 第一阶段（L1 -> L2 只读采集）：找出已激活或已暂存旧映像的插件及首次发现的插件 ID，便于在锁外完成 staging 与冷启禁用态判定。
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
		return cat, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	for _, cand := range discovered {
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
		if hasLiveOrStaged && oldCand != nil && !oldCand.Disabled() && !cand.Disabled() && candidateChanged(oldCand, cand) {
			toPreStage = append(toPreStage, preCheckItem{cand: cand})
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	// 锁外执行冷启动持久化禁用态回放查询、新候选 staging 核验与旧 staging 完整性校验（绝不持锁回调或磁盘散列）。
	var initialDisabled map[string]bool
	if h.cfg.InitialEnabledFn != nil && len(newCandIDs) > 0 {
		initialDisabled = make(map[string]bool, len(newCandIDs))
		for _, id := range newCandIDs {
			if !h.cfg.InitialEnabledFn(id) {
				initialDisabled[id] = true
			}
		}
	}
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
		toStop    []*runningInstance
		toCancels []context.CancelFunc
	)

	h.mu.Lock()
	if h.closed.Load() {
		cat := h.catalog
		h.mu.Unlock()
		return cat, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}

	seen := make(map[string]struct{}, len(discovered))
	for _, cand := range discovered {
		seen[cand.ID] = struct{}{}

		existing, ok := h.externals[cand.ID]
		if !ok {
			tools, aliases := toolMapsFromCand(cand)
			ep := &externalPlugin{
				id:           cand.ID,
				host:         h,
				userDisabled: initialDisabled[cand.ID],
				current:      cand,
				tools:        tools,
				toolAliases:  aliases,
				events:       eventMap(cand),
				breaker:      newCircuitBreaker(h.cfg.CircuitWindow, h.cfg.CircuitOpenDuration, h.cfg.CircuitThreshold),
			}
			ep.state = ep.idleFallbackStateLocked()
			h.externals[cand.ID] = ep
			continue
		}

		existing.mu.Lock()
		h.reconcileExistingPluginLocked(existing, cand, preStaged, oldStagedValid, &toStop, &toCancels)
		existing.mu.Unlock()
	}

	// 已从磁盘删除的插件：立即停止接单、撤销在途启动并终止其存活进程。
	for id, ep := range h.externals {
		if _, stillThere := seen[id]; stillThere {
			continue
		}
		ep.mu.Lock()
		if ep.startCancel != nil {
			toCancels = append(toCancels, ep.startCancel)
			ep.clearStartingLocked()
		}
		if ep.activeInst != nil {
			toStop = append(toStop, ep.activeInst)
			ep.activeInst = nil
		}
		toStop = append(toStop, ep.retired...)
		ep.retired = nil
		ep.stagedImage = nil
		ep.mu.Unlock()
		delete(h.externals, id)
		h.uiBatch.InvalidatePlugin(id, "")
	}

	scheduleAutoStart := !h.closed.Load() && h.hasAutoStartCandidatesLocked()
	if scheduleAutoStart {
		h.startWG.Add(1)
	}
	h.rebuildCatalogLocked()
	cat := h.catalog
	h.mu.Unlock()

	h.stopInstancesAsync(toCancels, toStop)
	h.reconcileStewardAfterRefresh()
	if scheduleAutoStart {
		go func() {
			defer h.startWG.Done()
			h.StartAutoPlugins(h.lifeCtx)
		}()
	}
	return cat, nil
}

func (h *Host) hasAutoStartCandidatesLocked() bool {
	if !h.launcher.Available() {
		return false
	}
	for _, ep := range h.externals {
		ep.mu.Lock()
		eligible := ep.isAutoStartCandidateLocked()
		ep.mu.Unlock()
		if eligible {
			return true
		}
	}
	return false
}

func candidateChanged(oldCand, cand *trust.DiscoveredPlugin) bool {
	return oldCand.Generation != cand.Generation ||
		oldCand.KeyID != cand.KeyID ||
		oldCand.Unsigned != cand.Unsigned ||
		oldCand.LocalTrusted != cand.LocalTrusted ||
		oldCand.LocalDevMode != cand.LocalDevMode
}

func (h *Host) reconcileExistingPluginLocked(
	existing *externalPlugin,
	cand *trust.DiscoveredPlugin,
	preStaged map[string]preStageResult,
	oldStagedValid map[string]bool,
	toStop *[]*runningInstance,
	toCancels *[]context.CancelFunc,
) {
	policy := h.cfg.TrustPolicy

	// 1. 按各代自身签名/本地指纹身份独立重核：无论磁盘新候选如何，已撤销/不再受信的退役、活跃与在途实例必须立即摘除停止。
	if len(existing.retired) > 0 {
		keptRetired := existing.retired[:0]
		for _, ri := range existing.retired {
			if !isIdentityStillTrusted(policy, existing.id, ri.originDir, ri.manifestSHA256, ri.artifactSHA256, ri.uiAssetsDigest, ri.signerKeyID, ri.devUnsigned, ri.localTrusted) {
				*toStop = append(*toStop, ri)
			} else {
				keptRetired = append(keptRetired, ri)
			}
		}
		existing.retired = keptRetired
	}
	if existing.startCancel != nil && !isIdentityStillTrusted(policy, existing.id, existing.startingDirPath, existing.startingManifestSHA, existing.startingArtifactSHA, existing.startingUIDigest, existing.startingKeyID, existing.startingUnsigned, existing.startingLocalTrust) {
		*toCancels = append(*toCancels, existing.startCancel)
		existing.clearStartingLocked()
	}
	if existing.activeInst != nil && !isIdentityStillTrusted(policy, existing.id, existing.activeInst.originDir, existing.activeInst.manifestSHA256, existing.activeInst.artifactSHA256, existing.activeInst.uiAssetsDigest, existing.activeInst.signerKeyID, existing.activeInst.devUnsigned, existing.activeInst.localTrusted) {
		*toStop = append(*toStop, existing.activeInst)
		existing.activeInst = nil
		if existing.state == StateReady {
			existing.state = existing.idleFallbackStateLocked()
		}
	}

	oldCand := existing.current
	oldTrustOK := oldCand != nil && !oldCand.Disabled() && isIdentityStillTrusted(policy, oldCand.ID, oldCand.DirPath, oldCand.ManifestSHA256, oldCand.ArtifactSHA256, oldCand.UIAssetsDigest, oldCand.KeyID, oldCand.Unsigned, oldCand.LocalTrusted)
	if !oldTrustOK {
		existing.stagedImage = nil
	}
	inFlightVerified := oldTrustOK &&
		existing.startCancel != nil &&
		existing.startingImage != nil &&
		existing.startingImage.Generation == oldCand.Generation &&
		isIdentityStillTrusted(policy, existing.id, existing.startingDirPath, existing.startingManifestSHA, existing.startingArtifactSHA, existing.startingUIDigest, existing.startingKeyID, existing.startingUnsigned, existing.startingLocalTrust)
	oldUsable := oldTrustOK && (existing.activeInst != nil || oldStagedValid[cand.ID] || inFlightVerified)

	// 2. 独立评估磁盘新候选 cand。
	// 若本地非开发插件目录内容发生变更（local_digest_changed / local_approval_required），必须立即挂起并要求重新审阅权限，绝不静默继续运行旧版。
	if cand.Disabled() {
		localMutated := cand.LocalTrustPending && oldCand != nil && oldCand.LocalTrusted && oldCand.DirPath == cand.DirPath
		if !oldUsable || localMutated {
			quarantineExistingLocked(existing, cand, toStop, toCancels)
		}
		return
	}

	// 3. 新候选清单与双轨信任均合法。
	if oldCand == nil || oldCand.Disabled() || !oldTrustOK || candidateChanged(oldCand, cand) {
		if ps, checked := preStaged[cand.ID]; checked && ps.gen == cand.Generation {
			if ps.err != nil {
				if oldUsable {
					// 新候选产物或 UI 资产不完整/摘要不符：保留仍受信的旧版映像与存活 PID，绝不撤旧。
					return
				}
				bad := *cand
				bad.DisabledCode = trust.CodeFromErr(ps.err, pluginapi.CodeUntrusted)
				bad.DisabledReason = ps.err.Error()
				quarantineExistingLocked(existing, &bad, toStop, toCancels)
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
		existing.hasDynamicTools = false
		existing.dynamicTools = nil
		existing.tools, existing.toolAliases = toolMapsFromCand(cand)
		existing.events = eventMap(cand)
		if existing.state == StateQuarantined || existing.state == StateReady {
			existing.state = existing.idleFallbackStateLocked()
		}
		return
	}

	if oldCand.Origin != cand.Origin || oldCand.DirPath != cand.DirPath || !slices.Equal(oldCand.Shadows, cand.Shadows) {
		existing.current = cand
	}
}

func quarantineExistingLocked(
	existing *externalPlugin,
	cand *trust.DiscoveredPlugin,
	toStop *[]*runningInstance,
	toCancels *[]context.CancelFunc,
) {
	if existing.startCancel != nil {
		*toCancels = append(*toCancels, existing.startCancel)
		existing.clearStartingLocked()
	}
	existing.current = cand
	existing.stagedImage = nil
	existing.hasDynamicTools = false
	existing.dynamicTools = nil
	existing.tools = nil
	existing.toolAliases = nil
	existing.events = nil
	existing.state = StateQuarantined
	if existing.activeInst != nil {
		*toStop = append(*toStop, existing.activeInst)
		existing.activeInst = nil
	}
}

func (h *Host) stopInstancesAsync(toCancels []context.CancelFunc, toStop []*runningInstance) {
	for _, cancel := range toCancels {
		cancel()
	}
	if len(toStop) == 1 {
		_ = toStop[0].terminate(true, h.cfg.ShutdownGrace)
		return
	}
	if len(toStop) > 1 {
		var stopWG sync.WaitGroup
		for _, inst := range toStop {
			stopWG.Add(1)
			go func(ri *runningInstance) {
				defer stopWG.Done()
				_ = ri.terminate(true, h.cfg.ShutdownGrace)
			}(inst)
		}
		stopWG.Wait()
	}
}

// CurrentLocale 返回宿主当前解析后的界面语言（zh-Hans 或 en），供新启动插件注入 PLUME_LOCALE。
func (h *Host) CurrentLocale() string {
	if h != nil {
		if v, ok := h.locale.Load().(string); ok && v != "" {
			return v
		}
	}
	return pluginapi.LocaleZhHans
}

// SetLocale 更新宿主当前界面语言，并向全部已运行的外部插件单向广播 state.sync(scope="locale")，绝不冷启未运行插件。
func (h *Host) SetLocale(ctx context.Context, locale string) {
	if h == nil || h.closed.Load() {
		return
	}
	norm := pluginapi.NormalizeLocale(locale)
	h.locale.Store(norm)
	raw, err := json.Marshal(struct {
		Locale string `json:"locale"`
	}{Locale: norm})
	if err != nil {
		return
	}
	body := pluginapi.StateSyncBody{Scope: pluginapi.StateScopeLocale, Data: raw}
	h.mu.RLock()
	insts := make([]*runningInstance, 0, len(h.externals))
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.state == StateReady && ep.activeInst != nil {
			insts = append(insts, ep.activeInst)
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()
	for _, inst := range insts {
		if inst.transport != nil {
			_ = inst.transport.SendStateSync(ctx, body)
		}
	}
}
