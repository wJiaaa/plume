// 外部插件进程按需拉起、隔离边界启动与握手就绪编排（ensureReadyInstance）。
package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/transport"
	"plume/internal/plugin/host/trust"
)

func (p *externalPlugin) ensureReadyInstance(callerCtx, callCtx context.Context, isProbe bool) (*runningInstance, *pluginapi.Error) {
	// 1. 捕获不可变候选快照（绝不在启动途中再读可变的 p.current）。
	p.mu.Lock()
	if p.activeInst != nil && p.state == StateReady {
		inst := p.activeInst
		p.mu.Unlock()
		return inst, nil
	}
	if p.current == nil || p.current.Disabled() {
		p.breaker.releaseProbeNeutral(isProbe)
		p.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin is disabled")
	}
	snap := *p.current
	var cachedImg *VerifiedImage
	if p.stagedImage != nil && p.stagedImage.Generation == snap.Generation {
		cp := *p.stagedImage
		cachedImg = &cp
	}
	p.mu.Unlock()

	if errors.Is(callerCtx.Err(), context.Canceled) {
		p.finishNeutralProbe(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled before startup")
	}

	// 2. 在未持 p.mu 时先取 L1 原子预留全局进程名额并登记在途启动，确保并发冷启动绝不超全局上限且 Close 可接管。
	_, startCtx, startCancel, bindInst, releaseGlobal, finishStart, resErr := p.host.tryBeginExternalStart(callCtx, p.id)
	if resErr != nil {
		p.finishNeutralProbe(isProbe)
		return nil, resErr
	}
	defer finishStart()

	handedOffToInstance := false
	defer func() {
		if !handedOffToInstance {
			releaseGlobal()
		}
	}()

	// 3. 登记本次在途启动取消句柄与签名身份并复核候选未过时。
	p.mu.Lock()
	if p.current == nil || p.current.Disabled() || p.current.Generation != snap.Generation {
		p.breaker.releaseProbeNeutral(isProbe)
		p.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin candidate superseded before launch")
	}
	p.startCancel = startCancel
	p.startingKeyID = snap.KeyID
	p.startingUnsigned = snap.Unsigned
	p.startingImage = nil
	p.state = StateStarting
	p.mu.Unlock()

	clearStartCancel := func() {
		p.mu.Lock()
		p.clearStartingLocked()
		p.mu.Unlock()
	}
	defer clearStartCancel()

	// 4. 启动前核验或复制到宿主不可变私有 staging（优先复用已暂存并校验完好的不可变映像）。
	var (
		img VerifiedImage
		err error
	)
	if cachedImg != nil && verifyStagedImage(*cachedImg) {
		img = *cachedImg
	} else {
		img, err = stageVerifiedBinary(p.host.cfg.StagingDir, &snap)
		if err != nil {
			p.mu.Lock()
			if p.current != nil && p.current.Generation == snap.Generation {
				p.state = StateQuarantined
			}
			p.breaker.releaseProbeNeutral(isProbe)
			p.mu.Unlock()
			return nil, transport.ToHostPluginErr(err, pluginapi.CodeUntrusted)
		}
	}

	// 暂存复制与 SHA-256 摘要核验通过后立即登记已验证映像及本次在途启动映像，
	// 绝不拖到握手之后才登记，使握手窗口期内的 Refresh 能精准识别受信在途旧版，同时不提前认可未验映像。
	h := p.host
	h.mu.RLock()
	p.mu.Lock()
	stillCurrentAndTrusted := !h.closed.Load() &&
		h.externals[p.id] == p &&
		p.current != nil &&
		!p.current.Disabled() &&
		p.current.Generation == snap.Generation &&
		p.startCancel != nil &&
		trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, snap.KeyID, p.id, snap.Unsigned)
	if stillCurrentAndTrusted {
		imgCopy := img
		p.stagedImage = &imgCopy
		p.startingImage = &imgCopy
	}
	p.mu.Unlock()
	h.mu.RUnlock()
	if !stillCurrentAndTrusted {
		p.finishStartNeutral(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin candidate superseded or untrusted after staging")
	}

	// 5. 创建仅该子进程代际使用的私有临时目录。
	tmpBase := filepath.Join(p.host.cfg.StagingDir, ".tmp")
	_ = os.MkdirAll(tmpBase, 0o700)
	childTmp, err := os.MkdirTemp(tmpBase, "run-*")
	if err != nil {
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("tmp:%s:%d", p.id, p.host.clock.Now().UnixNano()))
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to create isolated temp dir")
	}

	// 再次检查在进入 Launch 前是否已被调用方取消或宿主关闭。
	if errors.Is(callerCtx.Err(), context.Canceled) {
		_ = os.RemoveAll(childTmp)
		p.finishStartNeutral(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled before launch")
	}
	if p.host.closed.Load() || startCtx.Err() != nil {
		_ = os.RemoveAll(childTmp)
		p.finishStartNeutral(isProbe)
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			p.finishStartInfraFailure(isProbe, fmt.Sprintf("dl:%s:%d", p.id, p.host.clock.Now().UnixNano()))
			return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "startup deadline exceeded")
		}
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin startup aborted")
	}

	p.host.launchAttempts.Add(1)
	child, err := p.host.launcher.Launch(startCtx, img, LaunchPolicy{
		PluginID:       p.id,
		Generation:     img.Generation,
		TempDir:        childTmp,
		MaxMemoryBytes: 512 * 1024 * 1024,
		MaxOpenFiles:   128,
		AllowNetwork:   false,
		AllowSubprocs:  false,
	})
	if err != nil {
		_ = os.RemoveAll(childTmp)
		if errors.Is(callerCtx.Err(), context.Canceled) {
			p.finishStartNeutral(isProbe)
			return nil, pluginapi.NewError(pluginapi.CodeCancelled, "launch cancelled by caller")
		}
		if p.host.closed.Load() {
			p.finishStartNeutral(isProbe)
			return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host closed during launch")
		}
		perr := transport.ToHostPluginErr(err, pluginapi.CodeIsolationUnavailable)
		if perr.Code == pluginapi.CodeIsolationUnavailable || perr.Code == pluginapi.CodeUntrusted || perr.Code == pluginapi.CodeInvalidManifest {
			p.finishStartNeutral(isProbe)
			return nil, perr
		}
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("launch:%s:%d", p.id, p.host.clock.Now().UnixNano()))
		return nil, perr
	}

	// Child 已拉起：全局名额所有权移交给 runningInstance 的唯一 Wait 协程，确保 Wait 结束前不释放名额。
	instanceGen := fmt.Sprintf("inst:%s:%d", p.id, p.host.nextInstanceGen.Add(1))
	inst := newRunningInstance(p.host, p, snap.Manifest, img, instanceGen, snap.KeyID, snap.Unsigned, childTmp, child, bindInst, releaseGlobal)
	handedOffToInstance = true
	inst.mu.Lock()
	inst.activeBusiness = true
	inst.inflightBusiness = 1
	inst.mu.Unlock()

	// 6. 首请求 hello 握手（计入调用者总预算，最多 3s；使用不可变 snap.Manifest）。
	if _, err := inst.transport.Handshake(startCtx, snap.Manifest, snap.ManifestSHA256, p.host.cfg.HostAPI); err != nil {
		_ = inst.terminate(false, 0)
		inst.failRecorded.Store(true)
		if errors.Is(callerCtx.Err(), context.Canceled) {
			p.finishStartNeutral(isProbe)
			return nil, pluginapi.NewError(pluginapi.CodeCancelled, "handshake cancelled by caller")
		}
		if p.host.closed.Load() {
			p.finishStartNeutral(isProbe)
			return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host closed during handshake")
		}
		p.finishStartInfraFailure(isProbe, inst.instanceFailToken)
		return nil, transport.ToHostPluginErr(err, pluginapi.CodeProtocolError)
	}

	// 7. 严格按 L1 (h.mu) → L2 (p.mu) 锁序原子检查宿主未关、签名仍受信且候选代际未过时，防止过时代际或 Close 后进程进入 Ready。
	h.mu.Lock()
	p.mu.Lock()
	validToPublish := !h.closed.Load() &&
		h.externals[p.id] == p &&
		p.current != nil &&
		!p.current.Disabled() &&
		p.current.Generation == snap.Generation &&
		trust.IsPolicyTrustingManifest(h.cfg.TrustPolicy, snap.KeyID, p.id, snap.Unsigned)
	if validToPublish {
		if p.restarts > 0 {
			h.totalRestarts.Add(1)
		}
		p.restarts++
		imgCopy := img
		p.stagedImage = &imgCopy
		p.activeInst = inst
		p.state = StateReady
		p.clearStartingLocked()
	}
	p.mu.Unlock()
	h.mu.Unlock()

	if !validToPublish {
		_ = inst.terminate(false, 0)
		inst.failRecorded.Store(true)
		p.finishStartNeutral(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin startup superseded or host closed")
	}

	inst.startBackgroundLoops()
	return inst, nil
}
