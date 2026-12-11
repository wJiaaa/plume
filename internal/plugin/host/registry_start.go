// 外部插件单飞按需冷启动、不可变 staging、双轨运行时隔离拉起与 v2 hello 并发度握手编排。
package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/transport"
	"plume/internal/plugin/host/trust"
)

func (p *externalPlugin) ensureReadyInstance(callerCtx, callCtx context.Context, isProbe bool) (*runningInstance, *pluginapi.Error) {
	for {
		p.mu.Lock()
		if p.activeInst != nil && p.state == StateReady {
			inst := p.activeInst
			p.mu.Unlock()
			return inst, nil
		}
		if _, cerr := p.checkCallableLocked(); cerr != nil {
			p.breaker.releaseProbeNeutral(isProbe)
			p.mu.Unlock()
			return nil, cerr
		}

		// 若已有并发协程正在冷启动同一插件，单飞等待其完成而非重复派生进程。
		if p.state == StateStarting && p.startDone != nil {
			waitCh := p.startDone
			p.mu.Unlock()
			select {
			case <-waitCh:
				p.mu.Lock()
				inst := p.activeInst
				st := p.state
				lastErr := p.lastStartErr
				p.mu.Unlock()
				if inst != nil && st == StateReady {
					return inst, nil
				}
				if p.host.closed.Load() {
					p.finishNeutralProbe(isProbe)
					return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
				}
				if lastErr != nil && lastErr.Code != pluginapi.CodeCancelled {
					p.finishNeutralProbe(isProbe)
					return nil, lastErr
				}
				continue
			case <-callerCtx.Done():
				p.finishNeutralProbe(isProbe)
				return nil, mapContextErr(callerCtx)
			case <-callCtx.Done():
				p.finishNeutralProbe(isProbe)
				return nil, mapContextErr(callCtx)
			}
		}

		if errors.Is(callerCtx.Err(), context.Canceled) {
			p.breaker.releaseProbeNeutral(isProbe)
			p.mu.Unlock()
			return nil, pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled before startup")
		}

		snap := *p.current
		var cachedImg *VerifiedImage
		if p.stagedImage != nil && p.stagedImage.Generation == snap.Generation {
			cp := *p.stagedImage
			cachedImg = &cp
		}
		startDone := make(chan struct{})
		p.state = StateStarting
		p.startDone = startDone
		p.lastStartErr = nil
		p.mu.Unlock()

		return p.runSingleflightStart(callerCtx, callCtx, isProbe, snap, cachedImg, startDone)
	}
}

func (p *externalPlugin) runSingleflightStart(
	callerCtx, callCtx context.Context,
	isProbe bool,
	snap trust.DiscoveredPlugin,
	cachedImg *VerifiedImage,
	startDone chan struct{},
) (readyInst *runningInstance, startErr *pluginapi.Error) {
	defer func() {
		p.mu.Lock()
		p.lastStartErr = startErr
		p.clearStartingLocked()
		if p.startDone == startDone {
			p.startDone = nil
		}
		p.mu.Unlock()
		close(startDone)
	}()

	// 1. 在未持 p.mu 时先取 L1 原子预留全局进程名额并登记在途启动，确保并发冷启动绝不超全局上限且 Close 可接管。
	_, startCtx, startCancel, bindInst, releaseGlobal, finishStart, resErr := p.host.tryBeginExternalStart(callCtx, p.id)
	if resErr != nil {
		p.finishStartNeutral(isProbe)
		return nil, resErr
	}
	defer finishStart()

	handedOffToInstance := false
	defer func() {
		if !handedOffToInstance {
			releaseGlobal()
		}
	}()

	// 2. 登记在途取消句柄与双轨信任身份，并制备/核验不可变 staging 映像。
	if cerr := p.claimStartingCandidate(snap, startCancel, isProbe); cerr != nil {
		return nil, cerr
	}
	img, serr := p.stageAndVerifyImage(snap, cachedImg, isProbe)
	if serr != nil {
		return nil, serr
	}

	// 3. 按需解析托管 Node 可执行路径、准备隔离目录并派生沙箱子进程。
	nodeBinPath, nerr := p.resolveManagedNodeBinary(callerCtx, callCtx, startCtx, img, isProbe)
	if nerr != nil {
		return nil, nerr
	}
	childTmp, pluginDataDir, derr := p.prepareLaunchDirs(callerCtx, callCtx, startCtx, isProbe)
	if derr != nil {
		return nil, derr
	}
	child, lerr := p.launchSandboxProcess(callerCtx, startCtx, snap, img, childTmp, pluginDataDir, nodeBinPath, isProbe)
	if lerr != nil {
		return nil, lerr
	}

	wantConc := resolveRequestedToolConcurrency(snap)
	genSeq := p.host.nextInstanceGen.Add(1)
	inst := newRunningInstance(p.host, p, snap, img, genSeq, childTmp, child, wantConc, bindInst, releaseGlobal)
	handedOffToInstance = true

	// 4. 完成 v2 hello 握手与并发度协商，并按 L1→L2 锁序原子发布就绪实例。
	helloResp, herr := p.negotiateAndHandshake(callerCtx, startCtx, snap, inst, wantConc, isProbe)
	if herr != nil {
		return nil, herr
	}
	if perr := p.publishReadyInstance(snap, img, inst, helloResp.Features, isProbe); perr != nil {
		return nil, perr
	}
	inst.startBackgroundLoops()
	return inst, nil
}

func (p *externalPlugin) claimStartingCandidate(
	snap trust.DiscoveredPlugin,
	startCancel context.CancelFunc,
	isProbe bool,
) *pluginapi.Error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, cerr := p.checkCallableLocked(); cerr != nil || p.current.Generation != snap.Generation {
		p.breaker.releaseProbeNeutral(isProbe)
		if p.state == StateStarting {
			p.state = p.idleFallbackStateLocked()
		}
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin candidate superseded before launch")
	}
	p.startCancel = startCancel
	p.startingOrigin = snap.Origin
	p.startingKeyID = snap.KeyID
	p.startingUnsigned = snap.Unsigned
	p.startingLocalTrust = snap.LocalTrusted
	p.startingDirPath = snap.DirPath
	p.startingManifestSHA = snap.ManifestSHA256
	p.startingArtifactSHA = snap.ArtifactSHA256
	p.startingUIDigest = snap.UIAssetsDigest
	p.startingImage = nil
	return nil
}

func (p *externalPlugin) stageAndVerifyImage(
	snap trust.DiscoveredPlugin,
	cachedImg *VerifiedImage,
	isProbe bool,
) (VerifiedImage, *pluginapi.Error) {
	var (
		img VerifiedImage
		err error
	)
	if cachedImg != nil && verifyStagedImage(*cachedImg) {
		img = *cachedImg
	} else {
		img, err = prepareStagedImage(p.host.cfg.StagingDir, &snap)
		if err != nil {
			p.mu.Lock()
			if p.current != nil && p.current.Generation == snap.Generation {
				p.state = StateQuarantined
			}
			p.breaker.releaseProbeNeutral(isProbe)
			p.mu.Unlock()
			return VerifiedImage{}, transport.ToHostPluginErr(err, pluginapi.CodeUntrusted)
		}
	}

	// 暂存复制与 SHA-256 摘要核验通过后立即登记已验证映像及本次在途启动映像。
	h := p.host
	h.mu.RLock()
	p.mu.Lock()
	stillCurrentAndTrusted := !h.closed.Load() &&
		h.externals[p.id] == p &&
		p.current != nil &&
		!p.current.Disabled() &&
		!p.userDisabled &&
		!p.waitingDeps &&
		p.current.Generation == snap.Generation &&
		p.startCancel != nil &&
		isCandidateStillTrusted(h.cfg.TrustPolicy, &snap)
	if stillCurrentAndTrusted {
		imgCopy := img
		p.stagedImage = &imgCopy
		p.startingImage = &imgCopy
	}
	p.mu.Unlock()
	h.mu.RUnlock()
	if !stillCurrentAndTrusted {
		p.finishStartNeutral(isProbe)
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin candidate superseded or untrusted after staging")
	}
	return img, nil
}

func (p *externalPlugin) resolveManagedNodeBinary(
	callerCtx, callCtx, startCtx context.Context,
	img VerifiedImage,
	isProbe bool,
) (string, *pluginapi.Error) {
	if img.Runtime != pluginapi.RuntimeNode {
		return "", nil
	}
	h := p.host
	h.cbMu.RLock()
	resolver := h.nodeBinaryResolver
	h.cbMu.RUnlock()
	if resolver == nil {
		p.finishStartNeutral(isProbe)
		return "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "managed node runtime resolver is not configured")
	}
	resolved, rerr := resolver(startCtx)
	if rerr != nil || strings.TrimSpace(resolved) == "" {
		p.finishStartNeutral(isProbe)
		if rerr != nil {
			if errors.Is(callerCtx.Err(), context.Canceled) {
				return "", pluginapi.NewError(pluginapi.CodeCancelled, "node runtime resolution cancelled by caller")
			}
			if h.closed.Load() {
				return "", pluginapi.NewError(pluginapi.CodeProcessExited, "host closed during node runtime resolution")
			}
			if errors.Is(rerr, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
				return "", pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "node runtime resolution timed out")
			}
			if errors.Is(rerr, context.Canceled) {
				return "", pluginapi.NewError(pluginapi.CodeCancelled, "node runtime resolution cancelled")
			}
			return "", transport.ToHostPluginErr(rerr, pluginapi.CodeIsolationUnavailable)
		}
		return "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "managed node binary path is empty")
	}
	return resolved, nil
}

func (p *externalPlugin) prepareLaunchDirs(
	callerCtx, callCtx, startCtx context.Context,
	isProbe bool,
) (childTmp, pluginDataDir string, perr *pluginapi.Error) {
	h := p.host
	tmpBase := filepath.Join(h.cfg.StagingDir, ".tmp")
	if err := os.MkdirAll(tmpBase, 0o700); err != nil {
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("tmp:%s:%d", p.id, h.clock.Now().UnixNano()))
		return "", "", pluginapi.NewError(pluginapi.CodeHandlerError, fmt.Sprintf("failed to create isolated temp base dir: %v", err))
	}
	childTmp, err := os.MkdirTemp(tmpBase, "run-*")
	if err != nil {
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("tmp:%s:%d", p.id, h.clock.Now().UnixNano()))
		return "", "", pluginapi.NewError(pluginapi.CodeHandlerError, "failed to create isolated temp dir")
	}
	if h.cfg.DataDir != "" {
		pluginDataDir = filepath.Join(h.cfg.DataDir, "plugin-data", p.id)
		if err := os.MkdirAll(pluginDataDir, 0o700); err != nil {
			_ = os.RemoveAll(childTmp)
			p.finishStartInfraFailure(isProbe, fmt.Sprintf("datadir:%s:%d", p.id, h.clock.Now().UnixNano()))
			return "", "", pluginapi.NewError(pluginapi.CodeHandlerError, fmt.Sprintf("failed to create plugin data dir: %v", err))
		}
	}
	if errors.Is(callerCtx.Err(), context.Canceled) {
		_ = os.RemoveAll(childTmp)
		p.finishStartNeutral(isProbe)
		return "", "", pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled before launch")
	}
	if h.closed.Load() || startCtx.Err() != nil {
		_ = os.RemoveAll(childTmp)
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			p.finishStartInfraFailure(isProbe, fmt.Sprintf("dl:%s:%d", p.id, h.clock.Now().UnixNano()))
			return "", "", pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "startup deadline exceeded")
		}
		p.finishStartNeutral(isProbe)
		return "", "", pluginapi.NewError(pluginapi.CodeProcessExited, "plugin startup aborted")
	}
	return childTmp, pluginDataDir, nil
}

func (p *externalPlugin) launchSandboxProcess(
	callerCtx, startCtx context.Context,
	snap trust.DiscoveredPlugin,
	img VerifiedImage,
	childTmp, pluginDataDir, nodeBinPath string,
	isProbe bool,
) (Child, *pluginapi.Error) {
	h := p.host
	memMB := pluginapi.DefaultMemoryMB
	if snap.Manifest.Limits != nil && snap.Manifest.Limits.MaxMemoryMB > 0 {
		memMB = snap.Manifest.Limits.MaxMemoryMB
		if memMB > pluginapi.MaxMemoryMB {
			memMB = pluginapi.MaxMemoryMB
		}
	}

	h.launchAttempts.Add(1)
	child, err := h.launcher.Launch(startCtx, img, LaunchPolicy{
		PluginID:       p.id,
		Generation:     img.Generation,
		Runtime:        img.Runtime,
		TempDir:        childTmp,
		PluginDataDir:  pluginDataDir,
		NodeBinaryPath: nodeBinPath,
		Locale:         h.CurrentLocale(),
		MaxMemoryBytes: int64(memMB) * 1024 * 1024,
		MaxOpenFiles:   128,
		AllowNetwork:   false,
		AllowSubprocs:  false,
	})
	if err == nil {
		return child, nil
	}
	_ = os.RemoveAll(childTmp)
	if errors.Is(callerCtx.Err(), context.Canceled) {
		p.finishStartNeutral(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeCancelled, "launch cancelled by caller")
	}
	if h.closed.Load() {
		p.finishStartNeutral(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host closed during launch")
	}
	perr := transport.ToHostPluginErr(err, pluginapi.CodeIsolationUnavailable)
	if perr.Code == pluginapi.CodeIsolationUnavailable || perr.Code == pluginapi.CodeUntrusted || perr.Code == pluginapi.CodeInvalidManifest {
		p.finishStartNeutral(isProbe)
		return nil, perr
	}
	p.finishStartInfraFailure(isProbe, fmt.Sprintf("launch:%s:%d", p.id, h.clock.Now().UnixNano()))
	return nil, perr
}

func resolveRequestedToolConcurrency(snap trust.DiscoveredPlugin) int {
	wantConc := pluginapi.DefaultToolConcurrency
	if snap.Manifest.Limits != nil && snap.Manifest.Limits.MaxToolConcurrency > 0 {
		wantConc = snap.Manifest.Limits.MaxToolConcurrency
	}
	return clampToolConcurrency(wantConc)
}

func (p *externalPlugin) negotiateAndHandshake(
	callerCtx, startCtx context.Context,
	snap trust.DiscoveredPlugin,
	inst *runningInstance,
	wantConc int,
	isProbe bool,
) (pluginapi.HelloResponse, *pluginapi.Error) {
	h := p.host
	wantVer, negErr := pluginapi.Negotiate(h.cfg.HostAPI, snap.Manifest.API)
	if negErr != nil {
		_ = inst.terminate(false, 0)
		inst.failRecorded.Store(true)
		p.finishStartNeutral(isProbe)
		return pluginapi.HelloResponse{}, transport.ToHostPluginErr(negErr, pluginapi.CodeIncompatible)
	}
	helloResp, herr := inst.transport.Hello(startCtx, pluginapi.HelloRequest{
		PluginID:       snap.Manifest.ID,
		PluginVersion:  snap.Manifest.Version,
		ManifestSHA256: snap.ManifestSHA256,
		API:            h.cfg.HostAPI,
		Concurrency:    wantConc,
	})
	if herr == nil && helloResp.Selected != wantVer {
		herr = pluginapi.NewError(pluginapi.CodeProtocolError, "handshake selected version mismatch")
	}
	if herr != nil {
		_ = inst.terminate(false, 0)
		inst.failRecorded.Store(true)
		if errors.Is(callerCtx.Err(), context.Canceled) {
			p.finishStartNeutral(isProbe)
			return pluginapi.HelloResponse{}, pluginapi.NewError(pluginapi.CodeCancelled, "handshake cancelled by caller")
		}
		if h.closed.Load() {
			p.finishStartNeutral(isProbe)
			return pluginapi.HelloResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host closed during handshake")
		}
		p.finishStartInfraFailure(isProbe, inst.instanceFailToken)
		return pluginapi.HelloResponse{}, transport.ToHostPluginErr(herr, pluginapi.CodeProtocolError)
	}
	effConc := wantConc
	if helloResp.Concurrency > 0 && helloResp.Concurrency < effConc {
		effConc = helloResp.Concurrency
	}
	inst.setToolConcurrency(effConc)
	return helloResp, nil
}

func (p *externalPlugin) publishReadyInstance(
	snap trust.DiscoveredPlugin,
	img VerifiedImage,
	inst *runningInstance,
	features []string,
	isProbe bool,
) *pluginapi.Error {
	// 严格按 L1 (h.mu) → L2 (p.mu) 锁序原子检查宿主未关、信任仍有效且候选代际未过时。
	h := p.host
	h.mu.Lock()
	p.mu.Lock()
	validToPublish := !h.closed.Load() &&
		h.externals[p.id] == p &&
		p.current != nil &&
		!p.current.Disabled() &&
		!p.userDisabled &&
		!p.waitingDeps &&
		p.current.Generation == snap.Generation &&
		isCandidateStillTrusted(h.cfg.TrustPolicy, &snap)
	if validToPublish {
		if p.restarts > 0 {
			h.totalRestarts.Add(1)
		}
		p.restarts++
		imgCopy := img
		p.stagedImage = &imgCopy
		p.activeInst = inst
		p.state = StateReady
		p.helloFeatureGen = snap.Generation
		p.helloFeatures = make(map[string]struct{}, len(features))
		for _, f := range features {
			p.helloFeatures[f] = struct{}{}
		}
		p.clearStartingLocked()
	}
	p.mu.Unlock()
	if validToPublish {
		h.rebuildCatalogLocked()
	}
	h.mu.Unlock()

	if !validToPublish {
		_ = inst.terminate(false, 0)
		inst.failRecorded.Store(true)
		p.finishStartNeutral(isProbe)
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin startup superseded or host closed")
	}
	return nil
}
