// 插件目录扫描刷新、预 staging 校验与热重载目录同步（Host.Refresh）。
package pluginhost

import (
	"context"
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
// 替换已激活/已暂存插件代际时先在锁外暂存并逐字节核验新候选 SHA-256，校验失败保留仍在服务且受信的旧映像，绝不提前撤旧。
// 绝不启动任何外部进程。
func (h *Host) Refresh(_ context.Context) (Catalog, error) {
	if h.closed.Load() {
		return h.List(), pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}

	discovered, err := trust.DiscoverPlugins(h.cfg.PluginsDir, h.verifier, h.cfg.TrustPolicy, h.cfg.HostAPI, h.cfg.Target)
	if err != nil {
		return h.List(), err
	}

	// 第一阶段（L1 -> L2 只读采集）：找出已激活或已暂存旧映像的插件，便于在锁外先完成新候选 staging 验证与旧 staging 完整性复核。
	type preCheckItem struct {
		cand     *trust.DiscoveredPlugin
		oldImage *VerifiedImage
	}
	var toPreStage []preCheckItem
	oldStagedToVerify := make(map[string]VerifiedImage)

	h.mu.RLock()
	if h.closed.Load() {
		cat := h.catalog
		h.mu.RUnlock()
		return cat, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	for _, cand := range discovered {
		if _, isBuiltin := h.builtins[cand.ID]; isBuiltin {
			continue
		}
		ep, ok := h.externals[cand.ID]
		if !ok {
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
		if hasLiveOrStaged && oldCand != nil && !oldCand.Disabled() && !cand.Disabled() &&
			(cand.Generation != oldCand.Generation || cand.KeyID != oldCand.KeyID || cand.Unsigned != oldCand.Unsigned) {
			var oi *VerifiedImage
			if ep.stagedImage != nil {
				cp := *ep.stagedImage
				oi = &cp
			}
			toPreStage = append(toPreStage, preCheckItem{cand: cand, oldImage: oi})
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	// 锁外执行新候选的 staging + 逐字节 SHA-256 核验与旧 staging 完整性校验（绝不持锁做磁盘散列）。
	preStaged := make(map[string]preStageResult, len(toPreStage))
	for _, item := range toPreStage {
		img, serr := stageVerifiedBinary(h.cfg.StagingDir, item.cand)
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
		if _, isBuiltin := h.builtins[cand.ID]; isBuiltin {
			continue
		}

		existing, ok := h.externals[cand.ID]
		if !ok {
			ep := &externalPlugin{
				id:      cand.ID,
				host:    h,
				state:   StateDiscovered,
				current: cand,
				tools:   toolMap(cand),
				hooks:   hookMap(cand),
				breaker: newCircuitBreaker(h.cfg.CircuitWindow, h.cfg.CircuitOpenDuration, h.cfg.CircuitThreshold),
			}
			if cand.Disabled() {
				ep.state = StateQuarantined
			}
			h.externals[cand.ID] = ep
			continue
		}

		existing.mu.Lock()

		// 1. 按各代自身签名身份独立重核：无论磁盘新候选如何，已撤销/不再受信的退役实例、活跃实例与在途启动必须立即摘除停止。
		if len(existing.retired) > 0 {
			keptRetired := existing.retired[:0]
			for _, ri := range existing.retired {
				if !trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, ri.signerKeyID, existing.id, ri.devUnsigned) {
					toStop = append(toStop, ri)
				} else {
					keptRetired = append(keptRetired, ri)
				}
			}
			existing.retired = keptRetired
		}
		if existing.startCancel != nil && !trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, existing.startingKeyID, existing.id, existing.startingUnsigned) {
			toCancels = append(toCancels, existing.startCancel)
			existing.clearStartingLocked()
		}
		if existing.activeInst != nil && !trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, existing.activeInst.signerKeyID, existing.id, existing.activeInst.devUnsigned) {
			toStop = append(toStop, existing.activeInst)
			existing.activeInst = nil
			if existing.state == StateReady {
				existing.state = StateDiscovered
			}
		}

		oldCand := existing.current
		oldTrustOK := oldCand != nil && !oldCand.Disabled() && trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, oldCand.KeyID, oldCand.ID, oldCand.Unsigned)
		if !oldTrustOK {
			existing.stagedImage = nil
		}
		// 若本次在途启动已完成 stageVerifiedBinary 逐字节摘要校验且签名仍受信，即使尚未发布 Ready 也视为已验证可用旧版；
		// 未完成摘要校验前 existing.startingImage 为 nil，绝不会把未验映像视为可用。
		inFlightVerified := oldTrustOK &&
			existing.startCancel != nil &&
			existing.startingImage != nil &&
			existing.startingImage.Generation == oldCand.Generation &&
			trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, existing.startingKeyID, existing.id, existing.startingUnsigned)
		oldUsable := oldTrustOK && (existing.activeInst != nil || oldStagedValid[cand.ID] || inFlightVerified)

		// 2. 独立评估磁盘新候选 cand（绝不用 cand.DisabledReason 文本反推在用旧代的信任状态）。
		if cand.Disabled() {
			// 仅当在用旧代自身已不再受信或无可用已验证映像时，才切换为禁用并撤旧；
			// 若在用旧代仍受信且可用（例如新候选签坏、未写完，或使用了另一把已撤销密钥），则仅拒绝新候选并保留旧代继续服务。
			if !oldUsable {
				if existing.startCancel != nil {
					toCancels = append(toCancels, existing.startCancel)
					existing.clearStartingLocked()
				}
				existing.current = cand
				existing.stagedImage = nil
				existing.tools = nil
				existing.hooks = nil
				existing.state = StateQuarantined
				if existing.activeInst != nil {
					toStop = append(toStop, existing.activeInst)
					existing.activeInst = nil
				}
			}
			existing.mu.Unlock()
			continue
		}

		// 新候选清单与签名均合法。
		if oldCand == nil || oldCand.Disabled() || !oldTrustOK || oldCand.Generation != cand.Generation || oldCand.KeyID != cand.KeyID || oldCand.Unsigned != cand.Unsigned {
			// 若正在替换已有激活实例或已暂存映像的旧代，必须验证预暂存结果成功后再原子交接。
			if ps, checked := preStaged[cand.ID]; checked && ps.gen == cand.Generation {
				if ps.err != nil {
					if oldUsable {
						// 新候选二进制不完整/摘要不符：保留仍受信的旧版映像与存活 PID，绝不撤旧！
						existing.mu.Unlock()
						continue
					}
					// 旧映像也不可用时，按禁用处理，绝不执行未核验新文件。
					if existing.startCancel != nil {
						toCancels = append(toCancels, existing.startCancel)
						existing.clearStartingLocked()
					}
					bad := *cand
					bad.DisabledCode = trust.CodeFromErr(ps.err, pluginapi.CodeUntrusted)
					bad.DisabledReason = ps.err.Error()
					existing.current = &bad
					existing.stagedImage = nil
					existing.tools = nil
					existing.hooks = nil
					existing.state = StateQuarantined
					if existing.activeInst != nil {
						toStop = append(toStop, existing.activeInst)
						existing.activeInst = nil
					}
					existing.mu.Unlock()
					continue
				}
				// 新候选已成功通过 staging 与逐字节 SHA-256 校验，准备原子交接。
				imgCopy := ps.img
				existing.stagedImage = &imgCopy
			} else if existing.activeInst != nil || existing.stagedImage != nil || existing.startingImage != nil {
				// 极端竞态下旧映像刚刚激活或暂存导致第一阶段未预暂存：不跳过校验，保留旧映像等待下次 Refresh 预检。
				if oldUsable {
					existing.mu.Unlock()
					continue
				}
				existing.stagedImage = nil
			} else {
				// 从未激活的插件保持懒暂存，不提前散列全部插件。
				existing.stagedImage = nil
			}

			// 原子交接新版本：撤销过时代际的在途启动并退休旧实例。
			if existing.startCancel != nil {
				toCancels = append(toCancels, existing.startCancel)
				existing.clearStartingLocked()
			}
			if existing.activeInst != nil {
				oldInst := existing.activeInst
				oldInst.mu.Lock()
				oldInst.retired = true
				busy := oldInst.activeBusiness || oldInst.inflightBusiness > 0
				oldInst.mu.Unlock()
				existing.activeInst = nil
				if !busy {
					toStop = append(toStop, oldInst)
				} else {
					existing.retired = append(existing.retired, oldInst)
				}
			}
			existing.current = cand
			existing.tools = toolMap(cand)
			existing.hooks = hookMap(cand)
			if existing.state == StateQuarantined || existing.state == StateReady {
				existing.state = StateDiscovered
			}
		} else if !oldTrustOK {
			// 同代但策略中密钥已被撤销/移除：立即撤旧。
			if existing.startCancel != nil {
				toCancels = append(toCancels, existing.startCancel)
				existing.clearStartingLocked()
			}
			bad := *cand
			bad.DisabledCode = pluginapi.CodeUntrusted
			bad.DisabledReason = "signing key is no longer trusted"
			existing.current = &bad
			existing.stagedImage = nil
			existing.tools = nil
			existing.hooks = nil
			existing.state = StateQuarantined
			if existing.activeInst != nil {
				toStop = append(toStop, existing.activeInst)
				existing.activeInst = nil
			}
		}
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

	h.rebuildCatalogLocked()
	cat := h.catalog
	h.mu.Unlock()

	for _, cancel := range toCancels {
		cancel()
	}
	if len(toStop) == 1 {
		_ = toStop[0].terminate(true, h.cfg.ShutdownGrace)
	} else if len(toStop) > 1 {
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
	h.reconcileStewardAfterRefresh()
	return cat, nil
}
