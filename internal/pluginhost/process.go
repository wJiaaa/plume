package pluginhost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	defaultMaxRunningProcesses = 4
	defaultHookQueueCapacity   = 32
	defaultHeartbeatInterval   = 5 * time.Second
	defaultHeartbeatTimeout    = 1 * time.Second
	defaultIdleTimeout         = 60 * time.Second
	defaultShutdownGrace       = 1 * time.Second
	defaultCancelGrace         = 250 * time.Millisecond
	defaultCircuitWindow       = 30 * time.Second
	defaultCircuitOpenDuration = 30 * time.Second
	defaultCircuitThreshold    = 3
	defaultCloseBudget         = 2 * time.Second
	defaultHookTimeoutMs       = 500
	defaultUIActionTimeoutMs   = 2000
)

// RuntimeState 表示单个外部插件实例的生命周期状态机节点。
type RuntimeState string

const (
	StateDiscovered  RuntimeState = "Discovered"
	StateStarting    RuntimeState = "Starting"
	StateReady       RuntimeState = "Ready"
	StateStopping    RuntimeState = "Stopping"
	StateQuarantined RuntimeState = "Quarantined"
	StateOpenCircuit RuntimeState = "OpenCircuit"
)

// VerifiedImage 描述已完成签名与逐字节 SHA-256 校验并复制至宿主不可变私有 staging 的可执行映像。
type VerifiedImage struct {
	PluginID       string
	Version        string
	ManifestSHA256 string
	BinarySHA256   string
	Generation     string // 安装映像摘要（manifestSha256:binarySha256）
	StagedPath     string
	Size           int64
}

// LaunchPolicy 描述外部子进程必须满足的最低 OS 隔离策略。
type LaunchPolicy struct {
	PluginID       string
	Generation     string
	TempDir        string
	MaxMemoryBytes int64
	MaxOpenFiles   int
	AllowNetwork   bool
	AllowSubprocs  bool
}

// Child 抽象由隔离启动器返回的外部进程及其 stdio 管道与进程树回收接口。
type Child interface {
	PID() int
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Kill() error
	Wait() error
}

// SandboxLauncher 是宿主启动任何外部二进制的唯一入口。
// 任何未建立满足策略的 OS 隔离边界的启动器必须在执行第一条插件指令前返回 isolation_unavailable。
type SandboxLauncher interface {
	Available() bool
	Launch(ctx context.Context, image VerifiedImage, policy LaunchPolicy) (Child, error)
}

// DenySandboxLauncher 是 Wave 1 生产默认启动器：无 OS 隔离后端时一律在启动前拒绝，零 PID。
type DenySandboxLauncher struct{}

// Available 恒返回 false。
func (DenySandboxLauncher) Available() bool { return false }

// Launch 在执行任何外部指令前返回 isolation_unavailable。
func (DenySandboxLauncher) Launch(_ context.Context, _ VerifiedImage, _ LaunchPolicy) (Child, error) {
	return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "OS isolation backend is unavailable in Wave 1 production build")
}

// verifyStagedImage 校验私有 staging 中的不可变文件是否仍存在且与预期 SHA-256 一致。
func verifyStagedImage(img VerifiedImage) bool {
	if img.StagedPath == "" || img.BinarySHA256 == "" {
		return false
	}
	info, err := os.Lstat(img.StagedPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	sum, _, err := hashRegularFile(img.StagedPath, MaxBinaryBytes)
	return err == nil && sum == img.BinarySHA256
}

// stageVerifiedBinary 将源插件二进制逐字节复制到仅宿主可写的私有 staging 目录，
// 边复制边计算 SHA-256，校验通过后设为只读可执行（0500）并原子发布到不可变代际路径。
func stageVerifiedBinary(stagingRoot string, cand *discoveredPlugin) (VerifiedImage, error) {
	if stagingRoot == "" {
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "staging root not configured")
	}
	if err := os.MkdirAll(stagingRoot, 0o700); err != nil {
		return VerifiedImage{}, fmt.Errorf("create staging root: %w", err)
	}
	genKey := sanitizePathToken(cand.generation)
	genDir := filepath.Join(stagingRoot, cand.id, genKey)
	if err := os.MkdirAll(genDir, 0o700); err != nil {
		return VerifiedImage{}, fmt.Errorf("create staging dir: %w", err)
	}

	binName := "plugin"
	if strings.HasSuffix(cand.artifact.Path, ".exe") {
		binName = "plugin.exe"
	}
	finalPath := filepath.Join(genDir, binName)

	// 如果该不可变代际文件已存在，核对其自身 SHA-256 完好后直接复用，绝不复开可写源路径。
	if info, err := os.Lstat(finalPath); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		sum, size, herr := hashRegularFile(finalPath, MaxBinaryBytes)
		if herr == nil && sum == cand.artifact.SHA256 {
			return VerifiedImage{
				PluginID:       cand.id,
				Version:        cand.manifest.Version,
				ManifestSHA256: cand.manifestSHA256,
				BinarySHA256:   cand.artifact.SHA256,
				Generation:     cand.generation,
				StagedPath:     finalPath,
				Size:           size,
			}, nil
		}
		_ = os.Chmod(finalPath, 0o600)
		_ = os.Remove(finalPath)
	}

	// 启动前再次验证源路径无 symlink 且大小受控。
	if err := checkArtifactPathNoSymlink(cand.dirPath, cand.artifact.Path); err != nil {
		return VerifiedImage{}, err
	}
	srcPath := filepath.Join(cand.dirPath, filepath.FromSlash(cand.artifact.Path))
	src, err := os.Open(srcPath)
	if err != nil {
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeUntrusted, "failed to open plugin binary")
	}
	defer src.Close()
	srcInfo, err := src.Stat()
	if err != nil || !srcInfo.Mode().IsRegular() || srcInfo.Size() <= 0 || srcInfo.Size() > MaxBinaryBytes {
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin binary invalid or exceeds 256 MiB")
	}

	randBuf := make([]byte, 8)
	_, _ = rand.Read(randBuf)
	tmpPath := filepath.Join(genDir, ".staging-"+hex.EncodeToString(randBuf))
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return VerifiedImage{}, fmt.Errorf("create staging temp file: %w", err)
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dst, hasher), io.LimitReader(src, MaxBinaryBytes+1))
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, fmt.Errorf("stage plugin binary: %v %v", copyErr, closeErr)
	}
	if written <= 0 || written > MaxBinaryBytes {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeInvalidManifest, "staged plugin binary size out of bounds")
	}
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if gotSHA != cand.artifact.SHA256 {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin binary sha256 mismatch")
	}
	if err := os.Chmod(tmpPath, 0o500); err != nil {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, fmt.Errorf("chmod staged binary: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, fmt.Errorf("publish staged binary: %w", err)
	}

	return VerifiedImage{
		PluginID:       cand.id,
		Version:        cand.manifest.Version,
		ManifestSHA256: cand.manifestSHA256,
		BinarySHA256:   gotSHA,
		Generation:     cand.generation,
		StagedPath:     finalPath,
		Size:           written,
	}, nil
}

func hashRegularFile(path string, maxBytes int64) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", 0, err
	}
	if n > maxBytes {
		return "", 0, fmt.Errorf("file exceeds max bytes")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func sanitizePathToken(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

// circuitBreaker 跟踪单插件 30s 滑动窗口内基础设施失败次数，满 3 次开路 30s，到期后允许一次半开探针。
type circuitBreaker struct {
	window       time.Duration
	openDuration time.Duration
	threshold    int

	failures     []time.Time
	recordedToks map[string]struct{}
	openUntil    time.Time
	halfOpen     bool
	probeActive  bool
}

func newCircuitBreaker(window, openDur time.Duration, threshold int) circuitBreaker {
	return circuitBreaker{
		window:       window,
		openDuration: openDur,
		threshold:    threshold,
		recordedToks: make(map[string]struct{}),
	}
}

func (cb *circuitBreaker) isOpen(now time.Time) (bool, int) {
	if !cb.openUntil.IsZero() && now.Before(cb.openUntil) {
		rem := cb.openUntil.Sub(now)
		ms := int((rem + time.Millisecond - 1) / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		return true, ms
	}
	return false, 0
}

// tryAcquireProbe 检查是否允许本次显式调用通过熔断器；若刚到半开窗口则标记探针占位。
func (cb *circuitBreaker) tryAcquireProbe(now time.Time) (isProbe bool, err *pluginapi.Error) {
	if open, retryMs := cb.isOpen(now); open {
		return false, pluginapi.NewRetryableError(pluginapi.CodeCircuitOpen, "plugin circuit breaker is open", retryMs)
	}
	if !cb.openUntil.IsZero() {
		if cb.probeActive {
			return false, pluginapi.NewError(pluginapi.CodeBusy, "plugin half-open probe in progress")
		}
		cb.halfOpen = true
		cb.probeActive = true
		return true, nil
	}
	return false, nil
}

func (cb *circuitBreaker) recordSuccess(wasProbe bool) {
	if wasProbe {
		cb.probeActive = false
		cb.halfOpen = false
		cb.openUntil = time.Time{}
		cb.failures = nil
		cb.recordedToks = make(map[string]struct{})
	}
}

func (cb *circuitBreaker) releaseProbeNeutral(wasProbe bool) {
	if wasProbe {
		cb.probeActive = false
	}
}

// recordInfraFailure 计入一次基础设施失败（同 failureToken 仅计一次），达阈值或半开探针失败则开路 30s。
func (cb *circuitBreaker) recordInfraFailure(now time.Time, token string, wasProbe bool) (opened bool) {
	if token != "" {
		if _, dup := cb.recordedToks[token]; dup {
			if wasProbe {
				cb.probeActive = false
			}
			return false
		}
		if len(cb.recordedToks) > 64 {
			cb.recordedToks = make(map[string]struct{})
		}
		cb.recordedToks[token] = struct{}{}
	}
	if wasProbe || cb.halfOpen {
		cb.probeActive = false
		cb.halfOpen = false
		cb.openUntil = now.Add(cb.openDuration)
		return true
	}
	cutoff := now.Add(-cb.window)
	kept := cb.failures[:0]
	for _, ts := range cb.failures {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	cb.failures = kept
	if len(cb.failures) >= cb.threshold {
		cb.openUntil = now.Add(cb.openDuration)
		return true
	}
	return false
}

// runningInstance 封装单个存活外部子进程及其协议连接、心跳、空闲回收与唯一 Wait。
// 严格区分安装映像身份 imageGen 与每次启动唯一的运行时实例代际 instanceGen。
type runningInstance struct {
	host        *Host
	plugin      *externalPlugin
	imageGen    string
	instanceGen string
	signerKeyID string
	devUnsigned bool
	manifest    pluginapi.Manifest
	child       Child
	pid         int
	tempDir     string
	transport   *hostTransport

	releaseGlobalOnce sync.Once
	releaseGlobal     func()

	waitDone chan struct{}
	waitErr  error

	mu               sync.Mutex
	stopping         bool
	retired          bool
	killErr          error
	lastBusinessAt   time.Time
	activeBusiness   bool
	inflightBusiness int
	stopOnce         sync.Once
	forceKillOnce    sync.Once
	forceKillCh      chan struct{}
	stopSupervisor   chan struct{}
	supervisorDone   chan struct{}
	hookQueue        chan pluginapi.HookEvent
	hookLoopDone     chan struct{}

	// 关联同一次意外崩溃/协议故障的去重令牌，防止 read EOF + wait exit 重复计数。
	instanceFailToken string
	failRecorded      atomic.Bool
	closeErrReported  atomic.Bool
}

func newRunningInstance(
	host *Host,
	p *externalPlugin,
	manifest pluginapi.Manifest,
	img VerifiedImage,
	instanceGen string,
	signerKeyID string,
	devUnsigned bool,
	tempDir string,
	child Child,
	bindInst func(*runningInstance),
	releaseGlobal func(),
) *runningInstance {
	now := host.clock.Now()
	inst := &runningInstance{
		host:              host,
		plugin:            p,
		imageGen:          img.Generation,
		instanceGen:       instanceGen,
		signerKeyID:       signerKeyID,
		devUnsigned:       devUnsigned,
		manifest:          manifest,
		child:             child,
		pid:               child.PID(),
		tempDir:           tempDir,
		releaseGlobal:     releaseGlobal,
		waitDone:          make(chan struct{}),
		lastBusinessAt:    now,
		forceKillCh:       make(chan struct{}),
		stopSupervisor:    make(chan struct{}),
		supervisorDone:    make(chan struct{}),
		hookQueue:         make(chan pluginapi.HookEvent, defaultHookQueueCapacity),
		hookLoopDone:      make(chan struct{}),
		instanceFailToken: fmt.Sprintf("inst:%s:%d:%d", p.id, child.PID(), now.UnixNano()),
	}

	allowUI := false
	for _, cap := range inst.manifest.Capabilities {
		if cap == pluginapi.CapUIPublish {
			allowUI = true
			break
		}
	}
	inst.transport = newHostTransport(child, transportCallbacks{
		pluginID:       p.id,
		displayName:    inst.manifest.DisplayName,
		generation:     instanceGen, // UI 快照绑定本次启动唯一的运行时实例代际
		allowUIPublish: allowUI,
		uiBatch:        host.uiBatch,
		clock:          host.clock,
		cancelGrace:    host.cfg.CancelGrace,
		onFatal: func(err error, protocolFault bool) {
			inst.handleTransportFatal(err, protocolFault)
		},
		onCapabilityDeny: func() {
			host.deniedCaps.Add(1)
		},
		onUIDrop: func() {
			host.droppedUI.Add(1)
		},
	})

	// 在启动唯一 Wait 协程前先将实例登记到宿主全局受管表，确保 Close 绝不漏掉已被摘表或仍在握手的实例。
	if bindInst != nil {
		bindInst(inst)
	}

	// 唯一 Wait 协程：对每个子进程恰调用一次 Wait()，完成后才释放原子预留的全局进程名额。
	go func() {
		defer func() {
			if inst.tempDir != "" {
				_ = os.RemoveAll(inst.tempDir)
			}
			inst.releaseGlobalSlot()
			close(inst.waitDone)
		}()
		inst.waitErr = child.Wait()
		inst.handleChildExited()
	}()
	return inst
}

func (inst *runningInstance) releaseGlobalSlot() {
	inst.releaseGlobalOnce.Do(func() {
		if inst.releaseGlobal != nil {
			inst.releaseGlobal()
		}
	})
}

func (inst *runningInstance) startBackgroundLoops() {
	go inst.superviseLoop()
	go inst.hookDispatchLoop()
}

func (inst *runningInstance) handleTransportFatal(_ error, protocolFault bool) {
	inst.mu.Lock()
	stopping := inst.stopping
	inst.mu.Unlock()
	if stopping {
		return
	}
	go inst.crashAndCleanup(protocolFault, "")
}

func (inst *runningInstance) handleChildExited() {
	inst.mu.Lock()
	stopping := inst.stopping
	inst.mu.Unlock()
	if stopping {
		return
	}
	go inst.crashAndCleanup(false, "")
}

func (inst *runningInstance) crashAndCleanup(protocolFault bool, explicitToken string) {
	tok := explicitToken
	if tok == "" {
		tok = inst.instanceFailToken
	}
	// 非预期崩溃/协议错：终止进程、仅作废本实例 UI 代际、记一次基础设施失败并从运行表中摘除。
	_ = inst.terminate(false, 0)
	if inst.failRecorded.CompareAndSwap(false, true) {
		inst.plugin.onInstanceFailure(inst, tok, protocolFault)
	} else {
		inst.plugin.detachInstance(inst)
	}
}

// cleanupErr 返回终止过程中由 Child.Kill 捕获的实际非超时清理错误。
func (inst *runningInstance) cleanupErr() error {
	inst.mu.Lock()
	err := inst.killErr
	inst.mu.Unlock()
	return err
}

// reportCloseCleanupErr 将本实例的清理错误幂等汇总至宿主的共享关闭错误列表。
func (inst *runningInstance) reportCloseCleanupErr() {
	err := inst.cleanupErr()
	if err == nil {
		return
	}
	if inst.closeErrReported.CompareAndSwap(false, true) {
		inst.host.recordCloseCleanupErr(err)
	}
}

// forceKill 立即打断可能正在进行的优雅关闭宽限等待，并在尚未启动停机时以非优雅模式触发强杀，不阻塞等待 Wait。
func (inst *runningInstance) forceKill() {
	inst.forceKillOnce.Do(func() {
		close(inst.forceKillCh)
	})
	go func() {
		_ = inst.terminate(false, 0)
	}()
}

// terminate 幂等关闭子进程并确保 Wait 回收完成。graceful=true 时先发 shutdown 最多等 grace。
func (inst *runningInstance) terminate(graceful bool, grace time.Duration) error {
	var waitTimeoutErr error
	inst.stopOnce.Do(func() {
		inst.mu.Lock()
		inst.stopping = true
		inst.mu.Unlock()

		close(inst.stopSupervisor)
		// 仅作废本次已退出的实例代际，绝不封杀同一安装映像的未来新实例。
		if inst.host.uiBatch != nil {
			inst.host.uiBatch.InvalidatePlugin(inst.plugin.id, inst.instanceGen)
		}

		if graceful && grace > 0 {
			sctx, cancel := context.WithTimeout(context.Background(), grace)
			stopWatch := make(chan struct{})
			go func() {
				select {
				case <-inst.forceKillCh:
					cancel()
				case <-stopWatch:
				}
			}()
			_, _, _ = inst.transport.request(sctx, pluginapi.OpShutdown, json.RawMessage(`{}`), int(grace/time.Millisecond), true, nil, nil)
			close(stopWatch)
			cancel()

			select {
			case <-inst.waitDone:
			case <-inst.forceKillCh:
			case <-time.After(grace):
			}
		}

		inst.transport.closeClean()

		select {
		case <-inst.waitDone:
		default:
			if killErr := inst.child.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
				inst.mu.Lock()
				inst.killErr = killErr
				inst.mu.Unlock()
				if inst.host.closed.Load() {
					inst.reportCloseCleanupErr()
				}
			}
			select {
			case <-inst.waitDone:
			case <-time.After(inst.host.cfg.ShutdownGrace):
				if inst.cleanupErr() == nil {
					waitTimeoutErr = fmt.Errorf("plugin %s pid=%d wait timed out", inst.plugin.id, inst.pid)
				}
			}
		}

		// 等待管道排空结束（有界）。
		select {
		case <-inst.transport.readDone:
		case <-time.After(200 * time.Millisecond):
		}
		select {
		case <-inst.transport.stderrDone:
		case <-time.After(200 * time.Millisecond):
		}

		select {
		case <-inst.waitDone:
			if inst.tempDir != "" {
				_ = os.RemoveAll(inst.tempDir)
			}
		default:
		}
	})
	if err := inst.cleanupErr(); err != nil {
		return err
	}
	return waitTimeoutErr
}

func (inst *runningInstance) superviseLoop() {
	defer close(inst.supervisorDone)
	hbInterval := inst.host.cfg.HeartbeatInterval
	idleTimeout := inst.host.cfg.IdleTimeout
	checkTick := hbInterval
	if idleTimeout < checkTick {
		checkTick = idleTimeout
	}
	if checkTick < 10*time.Millisecond {
		checkTick = 10 * time.Millisecond
	}

	ticker := time.NewTicker(checkTick)
	defer ticker.Stop()

	missedPings := 0
	lastPingAt := inst.host.clock.Now()

	for {
		select {
		case <-inst.stopSupervisor:
			return
		case <-inst.waitDone:
			return
		case <-ticker.C:
			now := inst.host.clock.Now()
			inst.mu.Lock()
			stopping := inst.stopping
			busy := inst.activeBusiness || inst.inflightBusiness > 0
			lastBiz := inst.lastBusinessAt
			retired := inst.retired
			inst.mu.Unlock()
			if stopping {
				return
			}

			// 若已被新代取代且无在途业务，优雅回收旧代。
			if retired && !busy {
				inst.gracefulRecycle()
				return
			}

			// 空闲超时检查（心跳绝不刷新 lastBusinessAt）。
			if !busy && now.Sub(lastBiz) >= idleTimeout {
				inst.gracefulRecycle()
				return
			}

			// 空闲探活心跳：每 HeartbeatInterval 发一次 ping（HeartbeatTimeout 截止），连续 2 次失败即失联。
			if now.Sub(lastPingAt) >= hbInterval {
				lastPingAt = now
				pctx, cancel := context.WithTimeout(context.Background(), inst.host.cfg.HeartbeatTimeout)
				_, _, err := inst.transport.request(pctx, pluginapi.OpPing, json.RawMessage(`{}`), int(inst.host.cfg.HeartbeatTimeout/time.Millisecond), true, nil, nil)
				cancel()
				if err != nil {
					inst.mu.Lock()
					stillStopping := inst.stopping
					inst.mu.Unlock()
					if stillStopping {
						return
					}
					missedPings++
					if missedPings >= 2 {
						inst.crashAndCleanup(false, "")
						return
					}
				} else {
					missedPings = 0
				}
			}
		}
	}
}

func (inst *runningInstance) gracefulRecycle() {
	_ = inst.terminate(true, inst.host.cfg.ShutdownGrace)
	inst.plugin.detachInstance(inst)
}

func (inst *runningInstance) enqueueHook(ev pluginapi.HookEvent) bool {
	select {
	case <-inst.stopSupervisor:
		return false
	default:
	}
	select {
	case inst.hookQueue <- ev:
		return true
	default:
		return false
	}
}

func (inst *runningInstance) hookDispatchLoop() {
	defer close(inst.hookLoopDone)
	for {
		select {
		case <-inst.stopSupervisor:
			return
		case <-inst.waitDone:
			return
		case ev := <-inst.hookQueue:
			// 在 500ms 预算内等待单并发业务槽空闲，避免与刚结束的调用竞争丢失；队列满 32 才丢弃。
			if !inst.waitAndAcquireHookSlot(time.Duration(defaultHookTimeoutMs) * time.Millisecond) {
				inst.host.droppedHooks.Add(1)
				continue
			}
			body, err := json.Marshal(ev)
			if err != nil {
				inst.plugin.releaseSlot(inst, false)
				continue
			}
			hctx, cancel := context.WithTimeout(context.Background(), time.Duration(defaultHookTimeoutMs)*time.Millisecond)
			_, _, _ = inst.transport.request(hctx, pluginapi.OpHookEvent, body, defaultHookTimeoutMs, false, nil, func() {
				go inst.crashAndCleanup(false, fmt.Sprintf("hook-timeout:%s:%d", inst.plugin.id, inst.host.clock.Now().UnixNano()))
			})
			cancel()
			inst.plugin.releaseSlot(inst, true)
		}
	}
}

func (inst *runningInstance) waitAndAcquireHookSlot(budget time.Duration) bool {
	if inst.plugin.tryAcquireHookSlot(inst) {
		return true
	}
	deadline := time.NewTimer(budget)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-inst.stopSupervisor:
			return false
		case <-inst.waitDone:
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
			if inst.plugin.tryAcquireHookSlot(inst) {
				return true
			}
		}
	}
}
