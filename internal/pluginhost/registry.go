package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// BuiltinAdapter 是受信内置插件接入统一注册表的适配器契约。
type BuiltinAdapter interface {
	Invoke(ctx context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error)
	OnHook(ctx context.Context, event pluginapi.HookEvent) error
	OnAction(ctx context.Context, event uischema.ActionEvent) error
}

// Config 配置插件宿主根路径、信任策略、隔离启动器、时钟与生命周期预算。
type Config struct {
	DataDir             string
	PluginsDir          string
	StagingDir          string
	TrustPolicy         TrustPolicy
	Launcher            SandboxLauncher
	Clock               Clock
	UIBatch             *UIBatch
	HostAPI             pluginapi.VersionRange
	Target              string
	MaxRunning          int
	HeartbeatInterval   time.Duration
	HeartbeatTimeout    time.Duration
	IdleTimeout         time.Duration
	ShutdownGrace       time.Duration
	CancelGrace         time.Duration
	CircuitWindow       time.Duration
	CircuitOpenDuration time.Duration
	CircuitThreshold    int
	CloseBudget         time.Duration
}

// HostStats 汇报宿主生命周期与流控观测指标（不含任何敏感业务内容）。
type HostStats struct {
	LaunchAttempts uint64
	RunningProcs   int
	DroppedHooks   uint64
	DeniedCaps     uint64
	DroppedUI      uint64
	Restarts       uint64
}

type builtinEntry struct {
	manifest    pluginapi.Manifest
	adapter     BuiltinAdapter
	tools       map[string]pluginapi.ToolDef
	hooks       map[pluginapi.Hook]struct{}
	instanceGen string

	mu        sync.Mutex
	slotBusy  bool
	stopped   bool
	hookQueue chan pluginapi.HookEvent
	stopCh    chan struct{}
	doneCh    chan struct{}
	stopOnce  sync.Once
}

func (b *builtinEntry) tryAcquireSlot() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped || b.slotBusy {
		return false
	}
	b.slotBusy = true
	return true
}

func (b *builtinEntry) releaseSlot() {
	b.mu.Lock()
	b.slotBusy = false
	b.mu.Unlock()
}

func (b *builtinEntry) enqueueHook(ev pluginapi.HookEvent) bool {
	select {
	case <-b.stopCh:
		return false
	default:
	}
	select {
	case b.hookQueue <- ev:
		return true
	default:
		return false
	}
}

func (b *builtinEntry) stop() {
	b.stopOnce.Do(func() {
		b.mu.Lock()
		b.stopped = true
		b.mu.Unlock()
		close(b.stopCh)
	})
}

func (b *builtinEntry) hookLoop(host *Host) {
	defer close(b.doneCh)
	for {
		select {
		case <-b.stopCh:
			return
		case ev := <-b.hookQueue:
			if !b.waitAndAcquireHookSlot(time.Duration(defaultHookTimeoutMs) * time.Millisecond) {
				host.droppedHooks.Add(1)
				continue
			}
			hctx, cancel := context.WithTimeout(context.Background(), time.Duration(defaultHookTimeoutMs)*time.Millisecond)
			_ = b.adapter.OnHook(hctx, ev)
			cancel()
			b.releaseSlot()
		}
	}
}

func (b *builtinEntry) waitAndAcquireHookSlot(budget time.Duration) bool {
	if b.tryAcquireSlot() {
		return true
	}
	deadline := time.NewTimer(budget)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-b.stopCh:
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
			if b.tryAcquireSlot() {
				return true
			}
		}
	}
}

type pendingStart struct {
	pluginID string
	cancel   context.CancelFunc
}

type externalPlugin struct {
	id          string
	host        *Host
	mu          sync.Mutex
	state       RuntimeState
	current     *discoveredPlugin
	stagedImage *VerifiedImage
	tools       map[string]pluginapi.ToolDef
	hooks       map[pluginapi.Hook]struct{}

	activeInst       *runningInstance
	retired          []*runningInstance
	startCancel      context.CancelFunc
	startingKeyID    string
	startingUnsigned bool
	startingImage    *VerifiedImage
	slotBusy         bool
	breaker          circuitBreaker
	restarts         uint64
}

func (p *externalPlugin) clearStartingLocked() {
	p.startCancel = nil
	p.startingKeyID = ""
	p.startingUnsigned = false
	p.startingImage = nil
}

// Host 是 Plume 插件统一调度与生命周期宿主，内置与外部插件共用同一注册表与校验链路。
// 唯一合法锁序：Host.mu (L1) → externalPlugin.mu / builtinEntry.mu (L2) → runningInstance.mu (L3) → transport/uiBatch (L4)。
type Host struct {
	cfg      Config
	verifier Verifier
	launcher SandboxLauncher
	clock    Clock
	uiBatch  *UIBatch

	closed atomic.Bool

	mu            sync.RWMutex
	snapshotSeq   uint64
	builtins      map[string]*builtinEntry
	externals     map[string]*externalPlugin
	catalog       Catalog
	reservedProcs int // 原子追踪从 Starting 入口直至 child.Wait() 结束的全局进程名额
	allInsts      map[*runningInstance]struct{}
	zeroProcsCh   chan struct{}
	closeStarted  bool
	closeDone     chan struct{}
	closeErrs     []error
	closeErr      error
	nextStartID   uint64
	pendingStarts map[uint64]*pendingStart
	startWG       sync.WaitGroup

	nextInstanceGen atomic.Uint64
	launchAttempts  atomic.Uint64
	droppedHooks    atomic.Uint64
	deniedCaps      atomic.Uint64
	droppedUI       atomic.Uint64
	totalRestarts   atomic.Uint64
}

// New 构造插件宿主。未指定 Launcher 时固定使用拒绝型 DenySandboxLauncher，绝不以普通进程降级运行外部二进制。
func New(cfg Config) *Host {
	if cfg.PluginsDir == "" && cfg.DataDir != "" {
		cfg.PluginsDir = filepath.Join(cfg.DataDir, "plugins")
	}
	if cfg.StagingDir == "" && cfg.DataDir != "" {
		cfg.StagingDir = filepath.Join(cfg.DataDir, ".plugin-staging")
	}
	if cfg.Launcher == nil {
		cfg.Launcher = DenySandboxLauncher{}
	}
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	if cfg.HostAPI.Major == 0 {
		cfg.HostAPI = pluginapi.V1Range
	}
	if cfg.Target == "" {
		cfg.Target = CurrentPlatform()
	}
	if cfg.MaxRunning <= 0 {
		cfg.MaxRunning = defaultMaxRunningProcesses
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = defaultHeartbeatInterval
	}
	if cfg.HeartbeatTimeout <= 0 {
		cfg.HeartbeatTimeout = defaultHeartbeatTimeout
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}
	if cfg.ShutdownGrace <= 0 {
		cfg.ShutdownGrace = defaultShutdownGrace
	}
	if cfg.CancelGrace <= 0 {
		cfg.CancelGrace = defaultCancelGrace
	}
	if cfg.CircuitWindow <= 0 {
		cfg.CircuitWindow = defaultCircuitWindow
	}
	if cfg.CircuitOpenDuration <= 0 {
		cfg.CircuitOpenDuration = defaultCircuitOpenDuration
	}
	if cfg.CircuitThreshold <= 0 {
		cfg.CircuitThreshold = defaultCircuitThreshold
	}
	if cfg.CloseBudget <= 0 {
		cfg.CloseBudget = defaultCloseBudget
	}
	if cfg.UIBatch == nil {
		cfg.UIBatch = NewUIBatch(UIBatchConfig{Clock: cfg.Clock})
	}

	h := &Host{
		cfg:           cfg,
		verifier:      NewVerifier(),
		launcher:      cfg.Launcher,
		clock:         cfg.Clock,
		uiBatch:       cfg.UIBatch,
		builtins:      make(map[string]*builtinEntry),
		externals:     make(map[string]*externalPlugin),
		allInsts:      make(map[*runningInstance]struct{}),
		pendingStarts: make(map[uint64]*pendingStart),
	}
	h.rebuildCatalogLocked()
	return h
}

// UIBatch 返回宿主关联的纯 Go 按帧 UI 合批器。
func (h *Host) UIBatch() *UIBatch { return h.uiBatch }

// RegisterBuiltin 在编译期/装配期登记受信内置插件，与外部插件共用同一工具命名空间、schema 校验、单并发槽与异步钩子路由。
func (h *Host) RegisterBuiltin(manifest pluginapi.Manifest, adapter BuiltinAdapter) error {
	if adapter == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "builtin adapter must not be nil")
	}
	if err := manifest.ValidateBuiltin(); err != nil {
		return err
	}
	if _, err := pluginapi.Negotiate(h.cfg.HostAPI, manifest.API); err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed.Load() {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	if _, exists := h.builtins[manifest.ID]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("duplicate builtin plugin id %q", manifest.ID))
	}
	if _, extExists := h.externals[manifest.ID]; extExists {
		return pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("plugin id %q already exists", manifest.ID))
	}

	tools := make(map[string]pluginapi.ToolDef, len(manifest.Tools))
	for _, td := range manifest.Tools {
		tools[td.Name] = td
	}
	hooks := make(map[pluginapi.Hook]struct{}, len(manifest.Hooks))
	for _, hk := range manifest.Hooks {
		hooks[hk] = struct{}{}
	}
	entry := &builtinEntry{
		manifest:    manifest,
		adapter:     adapter,
		tools:       tools,
		hooks:       hooks,
		instanceGen: fmt.Sprintf("builtin:%s:%d", manifest.ID, h.nextInstanceGen.Add(1)),
		hookQueue:   make(chan pluginapi.HookEvent, defaultHookQueueCapacity),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	h.builtins[manifest.ID] = entry
	go entry.hookLoop(h)
	h.rebuildCatalogLocked()
	return nil
}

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

	discovered, err := discoverPlugins(h.cfg.PluginsDir, h.verifier, h.cfg.TrustPolicy, h.cfg.HostAPI, h.cfg.Target)
	if err != nil {
		return h.List(), err
	}

	// 第一阶段（L1 -> L2 只读采集）：找出已激活或已暂存旧映像的插件，便于在锁外先完成新候选 staging 验证与旧 staging 完整性复核。
	type preCheckItem struct {
		cand     *discoveredPlugin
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
		if _, isBuiltin := h.builtins[cand.id]; isBuiltin {
			continue
		}
		ep, ok := h.externals[cand.id]
		if !ok {
			continue
		}
		ep.mu.Lock()
		oldCand := ep.current
		hasLiveOrStaged := ep.activeInst != nil || ep.stagedImage != nil || ep.startingImage != nil
		if ep.stagedImage != nil {
			oldStagedToVerify[cand.id] = *ep.stagedImage
		} else if ep.startingImage != nil {
			oldStagedToVerify[cand.id] = *ep.startingImage
		}
		if hasLiveOrStaged && oldCand != nil && !oldCand.disabled() && !cand.disabled() &&
			(cand.generation != oldCand.generation || cand.keyID != oldCand.keyID || cand.unsigned != oldCand.unsigned) {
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
		preStaged[item.cand.id] = preStageResult{gen: item.cand.generation, img: img, err: serr}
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
		seen[cand.id] = struct{}{}
		if _, isBuiltin := h.builtins[cand.id]; isBuiltin {
			continue
		}

		existing, ok := h.externals[cand.id]
		if !ok {
			ep := &externalPlugin{
				id:      cand.id,
				host:    h,
				state:   StateDiscovered,
				current: cand,
				tools:   toolMap(cand),
				hooks:   hookMap(cand),
				breaker: newCircuitBreaker(h.cfg.CircuitWindow, h.cfg.CircuitOpenDuration, h.cfg.CircuitThreshold),
			}
			if cand.disabled() {
				ep.state = StateQuarantined
			}
			h.externals[cand.id] = ep
			continue
		}

		existing.mu.Lock()

		// 1. 按各代自身签名身份独立重核：无论磁盘新候选如何，已撤销/不再受信的退役实例、活跃实例与在途启动必须立即摘除停止。
		if len(existing.retired) > 0 {
			keptRetired := existing.retired[:0]
			for _, ri := range existing.retired {
				if !isPolicyTrustingManifest(h.cfg.TrustPolicy, ri.signerKeyID, existing.id, ri.devUnsigned) {
					toStop = append(toStop, ri)
				} else {
					keptRetired = append(keptRetired, ri)
				}
			}
			existing.retired = keptRetired
		}
		if existing.startCancel != nil && !isPolicyTrustingManifest(h.cfg.TrustPolicy, existing.startingKeyID, existing.id, existing.startingUnsigned) {
			toCancels = append(toCancels, existing.startCancel)
			existing.clearStartingLocked()
		}
		if existing.activeInst != nil && !isPolicyTrustingManifest(h.cfg.TrustPolicy, existing.activeInst.signerKeyID, existing.id, existing.activeInst.devUnsigned) {
			toStop = append(toStop, existing.activeInst)
			existing.activeInst = nil
			if existing.state == StateReady {
				existing.state = StateDiscovered
			}
		}

		oldCand := existing.current
		oldTrustOK := oldCand != nil && !oldCand.disabled() && isPolicyTrustingManifest(h.cfg.TrustPolicy, oldCand.keyID, oldCand.id, oldCand.unsigned)
		if !oldTrustOK {
			existing.stagedImage = nil
		}
		// 若本次在途启动已完成 stageVerifiedBinary 逐字节摘要校验且签名仍受信，即使尚未发布 Ready 也视为已验证可用旧版；
		// 未完成摘要校验前 existing.startingImage 为 nil，绝不会把未验映像视为可用。
		inFlightVerified := oldTrustOK &&
			existing.startCancel != nil &&
			existing.startingImage != nil &&
			existing.startingImage.Generation == oldCand.generation &&
			isPolicyTrustingManifest(h.cfg.TrustPolicy, existing.startingKeyID, existing.id, existing.startingUnsigned)
		oldUsable := oldTrustOK && (existing.activeInst != nil || oldStagedValid[cand.id] || inFlightVerified)

		// 2. 独立评估磁盘新候选 cand（绝不用 cand.disabledReason 文本反推在用旧代的信任状态）。
		if cand.disabled() {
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
		if oldCand == nil || oldCand.disabled() || !oldTrustOK || oldCand.generation != cand.generation || oldCand.keyID != cand.keyID || oldCand.unsigned != cand.unsigned {
			// 若正在替换已有激活实例或已暂存映像的旧代，必须验证预暂存结果成功后再原子交接。
			if ps, checked := preStaged[cand.id]; checked && ps.gen == cand.generation {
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
					bad.disabledCode = codeFromErr(ps.err, pluginapi.CodeUntrusted)
					bad.disabledReason = ps.err.Error()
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
			bad.disabledCode = pluginapi.CodeUntrusted
			bad.disabledReason = "signing key is no longer trusted"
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
	return cat, nil
}

// List 返回当前已验证目录的不可变只读快照，绝不触发磁盘扫描或进程启动。
func (h *Host) List() Catalog {
	h.mu.RLock()
	cat := h.catalog
	h.mu.RUnlock()
	return cloneCatalog(cat)
}

// Call 按 pluginID/localName 统一路由工具调用，覆盖内置与外部插件的 schema 校验、单并发槽、预算、隔离边界与熔断。
func (h *Host) Call(ctx context.Context, qualifiedTool string, input json.RawMessage) (pluginapi.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pluginID, localName, ok := splitQualifiedTool(qualifiedTool)
	if !ok {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "invalid qualified tool name")
	}
	if len(input) == 0 {
		input = json.RawMessage(`{}`)
	}

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	builtin := h.builtins[pluginID]
	ext := h.externals[pluginID]
	h.mu.RUnlock()

	if builtin != nil {
		return h.callBuiltin(ctx, builtin, localName, input)
	}
	if ext != nil {
		return h.callExternal(ctx, ext, localName, input)
	}
	return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q not found", pluginID))
}

func (h *Host) callBuiltin(ctx context.Context, b *builtinEntry, localName string, input json.RawMessage) (pluginapi.ToolResult, error) {
	td, exists := b.tools[localName]
	if !exists {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("tool %q not found", localName))
	}
	if err := td.InputSchema.ValidateValue(input); err != nil {
		return pluginapi.ToolResult{}, err
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}
	toolBudgetMs := td.TimeoutMs
	if toolBudgetMs == 0 {
		toolBudgetMs = pluginapi.DefaultToolTimeoutMs
	}
	budgetMs := effectiveBudgetMs(ctx, toolBudgetMs)
	if budgetMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
	}

	// 内置插件与外部插件共享相同的单并发业务准入，忙时立即返 busy。
	if !b.tryAcquireSlot() {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeBusy, "builtin plugin is busy with an active request")
	}
	defer b.releaseSlot()

	callCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	defer cancel()

	res, err := b.adapter.Invoke(callCtx, pluginapi.ToolCall{
		CallID: fmt.Sprintf("b:%d", h.clock.Now().UnixNano()),
		Tool:   localName,
		Input:  input,
	})
	if err != nil {
		var perr *pluginapi.Error
		if errors.As(err, &perr) {
			return pluginapi.ToolResult{}, perr
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "builtin tool timed out")
		}
		if errors.Is(err, context.Canceled) || errors.Is(callCtx.Err(), context.Canceled) {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "builtin tool cancelled")
		}
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
	}
	out := res.Output
	if len(out) == 0 {
		out = json.RawMessage(`{}`)
	}
	if err := td.OutputSchema.ValidateValue(out); err != nil {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}
	return pluginapi.ToolResult{Output: out}, nil
}

func (h *Host) callExternal(ctx context.Context, p *externalPlugin, localName string, input json.RawMessage) (pluginapi.ToolResult, error) {
	// 1. 检查清单禁用状态与工具存在性（不启动进程）。
	p.mu.Lock()
	cand := p.current
	if cand == nil {
		p.mu.Unlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "plugin unavailable")
	}
	if cand.disabled() {
		code := cand.disabledCode
		reason := cand.disabledReason
		p.mu.Unlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(code, reason)
	}
	td, toolExists := p.tools[localName]
	p.mu.Unlock()

	if !toolExists {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("tool %q not found", localName))
	}

	// 2. 隔离启动器不可用时，在第一条插件指令前直接拒绝，零 PID。
	if !h.launcher.Available() {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "OS isolation backend is unavailable")
	}

	// 3. 入参 schema 校验失败直接返回 invalid_argument（不启动进程、不计熔断）。
	if err := td.InputSchema.ValidateValue(input); err != nil {
		return pluginapi.ToolResult{}, err
	}

	// 4. 预先已取消/已超期的 context 直接返回且绝不启动进程、绝不计入熔断。
	if err := checkPreAbortedContext(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}

	// 5. 计算总预算（冷启动和握手也计入调用者总预算）。
	toolBudgetMs := td.TimeoutMs
	if toolBudgetMs == 0 {
		toolBudgetMs = pluginapi.DefaultToolTimeoutMs
	}
	totalBudgetMs := effectiveBudgetMs(ctx, toolBudgetMs)
	if totalBudgetMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
	}
	callCtx, cancelCall := context.WithTimeout(ctx, time.Duration(totalBudgetMs)*time.Millisecond)
	defer cancelCall()

	// 6. 熔断检查 + 抢占单并发业务执行槽（冷启动单飞保障）。
	isProbe, err := p.acquireBusinessSlot()
	if err != nil {
		return pluginapi.ToolResult{}, err
	}
	slotReleased := false
	releaseSlotOnce := func(inst *runningInstance, touchActivity bool) {
		if !slotReleased {
			slotReleased = true
			p.releaseSlot(inst, touchActivity)
		}
	}
	defer func() {
		if !slotReleased {
			releaseSlotOnce(nil, false)
		}
	}()

	// 7. 获取或懒启动对应代际进程（传入原始 caller ctx 以准确区分用户主动取消与宿主预算超时）。
	inst, startErr := p.ensureReadyInstance(ctx, callCtx, isProbe)
	if startErr != nil {
		return pluginapi.ToolResult{}, startErr
	}

	// 8. 发起 tool.call（剩余预算 = 总预算减去启动握手耗时）。
	if errors.Is(ctx.Err(), context.Canceled) {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "call cancelled before dispatch")
	}
	remMs := effectiveBudgetMs(callCtx, toolBudgetMs)
	if remMs <= 0 {
		tok := fmt.Sprintf("call-dl:%s:%d", p.id, h.clock.Now().UnixNano())
		p.recordCallOutcome(inst, isProbe, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "budget exhausted after startup"), false, true, tok)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline exceeded after startup")
	}

	reqBody, err := json.Marshal(pluginapi.ToolCall{
		CallID: "h:1", // transport.request 会覆写为实际信封 ID
		Tool:   localName,
		Input:  input,
	})
	if err != nil {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to marshal tool call")
	}

	callToken := fmt.Sprintf("call:%s:%d:%d", p.id, inst.pid, h.clock.Now().UnixNano())
	var (
		cancelMu         sync.Mutex
		cancelDone       bool
		deferredToCancel bool
		slotFreedByAsync bool
	)

	// 仅在本地取消/超时且登记了 250ms cancelGrace（localAborted == true）时，才移交槽位给 ACK/强杀回调；
	// 对端在截止前直接返回终态错误（localAborted == false）立即由 defer 恰释放一次槽位。
	onCancelAck := func() {
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			p.releaseSlot(inst, true)
		}
	}
	onCancelTimeout := func() {
		inst.crashAndCleanup(false, callToken)
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			p.releaseSlot(inst, false)
		}
	}

	respBody, localAborted, callErr := inst.transport.request(callCtx, pluginapi.OpToolCall, reqBody, remMs, false, onCancelAck, onCancelTimeout)
	if callErr != nil {
		userCancelled := false
		var perr *pluginapi.Error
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
		p.recordCallOutcome(inst, isProbe, callErr, userCancelled, localAborted, callToken)
		return pluginapi.ToolResult{}, toHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}

	// 9. 宿主严格复验返回结果，不信任插件输出。
	tr, err := pluginapi.DecodeToolResult(respBody)
	if err != nil {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, err
	}
	if err := td.OutputSchema.ValidateValue(tr.Output); err != nil {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}

	p.recordCallSuccess(isProbe)
	releaseSlotOnce(inst, true)
	return tr, nil
}

// Emit 向已声明该 hook 的内置插件（经异步有界队列 32）和当前已 Ready 的外部实例广播只读事件。
// 绝不冷启动未运行的外部子进程，绝不因慢内置/外部 hook 阻塞广播者。
func (h *Host) Emit(ev pluginapi.HookEvent) {
	if err := ev.Validate(); err != nil {
		return
	}
	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return
	}
	var builtins []*builtinEntry
	for _, b := range h.builtins {
		if _, ok := b.hooks[ev.Name]; ok {
			builtins = append(builtins, b)
		}
	}
	var readyInsts []*runningInstance
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.current != nil && !ep.current.disabled() && ep.state == StateReady && ep.activeInst != nil {
			if _, ok := ep.hooks[ev.Name]; ok {
				readyInsts = append(readyInsts, ep.activeInst)
			}
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	for _, b := range builtins {
		if !b.enqueueHook(ev) {
			h.droppedHooks.Add(1)
		}
	}
	for _, inst := range readyInsts {
		if !inst.enqueueHook(ev) {
			h.droppedHooks.Add(1)
		}
	}
}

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
	defer func() {
		if !slotReleased {
			ext.releaseSlot(nil, false)
		}
	}()

	ext.mu.Lock()
	inst := ext.activeInst
	if inst == nil || inst.instanceGen != expectedGeneration || ext.state != StateReady {
		ext.mu.Unlock()
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance generation is no longer active")
	}
	ext.mu.Unlock()

	budgetMs := effectiveBudgetMs(ctx, defaultUIActionTimeoutMs)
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

	respBody, localAborted, callErr := inst.transport.request(actCtx, pluginapi.OpUIAction, body, budgetMs, false, onAck, onTimeout)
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
		return toHostPluginErr(callErr, pluginapi.CodeHandlerError)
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

// Close 拒绝所有新请求，取消全部在途启动，关闭 UI 合批器；
// 所有首次、并发或重复调用均共享等待同一后台全量清理（涵盖活跃实例、在途启动、退役实例及 Refresh 摘表收尾中的实例），
// 仅当全部进程名额归零且清理完成后才返回 nil；调用方 ctx 或 CloseBudget 先耗尽时必须返回错误，绝不提前返回 nil。
func (h *Host) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(ctx, h.cfg.CloseBudget)
	defer cancel()

	doneCh := h.startCloseOnce()

	// 若清理此前已彻底完成，直接确定性核对归零并返回 nil。
	select {
	case <-doneCh:
		return h.verifyCloseSettled()
	default:
	}

	select {
	case <-doneCh:
		return h.verifyCloseSettled()
	case <-waitCtx.Done():
		return fmt.Errorf("plugin host close exceeded budget: %w", waitCtx.Err())
	}
}

func (h *Host) verifyCloseSettled() error {
	h.mu.RLock()
	rem := h.reservedProcs
	closeErr := h.closeErr
	h.mu.RUnlock()
	if rem != 0 {
		remErr := fmt.Errorf("plugin host close finished with %d outstanding process reservations", rem)
		if closeErr != nil {
			return errors.Join(closeErr, remErr)
		}
		return remErr
	}
	return closeErr
}

func (h *Host) recordCloseCleanupErr(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	h.closeErrs = append(h.closeErrs, err)
	h.mu.Unlock()
}

func (h *Host) startCloseOnce() <-chan struct{} {
	h.mu.Lock()
	if h.closeStarted {
		doneCh := h.closeDone
		h.mu.Unlock()
		return doneCh
	}
	h.closed.Store(true)
	h.closeStarted = true
	doneCh := make(chan struct{})
	h.closeDone = doneCh

	instSet := make(map[*runningInstance]struct{}, len(h.allInsts))
	var (
		startCancels []context.CancelFunc
		builtins     []*builtinEntry
	)
	for _, ps := range h.pendingStarts {
		startCancels = append(startCancels, ps.cancel)
	}
	for inst := range h.allInsts {
		instSet[inst] = struct{}{}
	}
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.startCancel != nil {
			startCancels = append(startCancels, ep.startCancel)
			ep.clearStartingLocked()
		}
		if ep.activeInst != nil {
			instSet[ep.activeInst] = struct{}{}
			ep.activeInst = nil
		}
		for _, ri := range ep.retired {
			instSet[ri] = struct{}{}
		}
		ep.retired = nil
		ep.state = StateStopping
		ep.mu.Unlock()
	}
	for _, b := range h.builtins {
		builtins = append(builtins, b)
	}
	insts := make([]*runningInstance, 0, len(instSet))
	for inst := range instSet {
		insts = append(insts, inst)
	}
	h.mu.Unlock()

	go h.runCloseOnce(doneCh, insts, startCancels, builtins)
	return doneCh
}

func (h *Host) runCloseOnce(
	doneCh chan struct{},
	insts []*runningInstance,
	startCancels []context.CancelFunc,
	builtins []*builtinEntry,
) {
	defer close(doneCh)

	for _, cfn := range startCancels {
		cfn()
	}
	if h.uiBatch != nil {
		h.uiBatch.Close()
	}
	for _, b := range builtins {
		b.stop()
	}

	grace := h.cfg.ShutdownGrace
	if half := h.cfg.CloseBudget / 2; half < grace {
		grace = half
	}
	if grace < 0 {
		grace = 0
	}

	seenInsts := make(map[*runningInstance]struct{}, len(insts))
	var wg sync.WaitGroup
	for _, inst := range insts {
		seenInsts[inst] = struct{}{}
		wg.Add(1)
		go func(ri *runningInstance) {
			defer wg.Done()
			var timer *time.Timer
			if grace > 0 {
				timer = time.AfterFunc(grace, func() {
					ri.forceKill()
				})
			} else {
				ri.forceKill()
			}
			_ = ri.terminate(grace > 0, grace)
			if timer != nil {
				timer.Stop()
			}
			ri.reportCloseCleanupErr()
		}(inst)
	}

	wg.Wait()
	h.startWG.Wait()
	for _, b := range builtins {
		<-b.doneCh
	}

	// 兜底强杀在途启动尾声新登记的实例，并严格等待全部全局进程名额（含 Refresh 摘表中的退役实例 Wait）归零。
	for {
		h.mu.Lock()
		rem := h.reservedProcs
		zeroCh := h.zeroProcsCh
		var leftover []*runningInstance
		for inst := range h.allInsts {
			leftover = append(leftover, inst)
		}
		h.mu.Unlock()

		for _, ri := range leftover {
			seenInsts[ri] = struct{}{}
			ri.forceKill()
			_ = ri.terminate(false, 0)
			ri.reportCloseCleanupErr()
		}
		if rem == 0 || zeroCh == nil {
			break
		}
		<-zeroCh
	}

	// 在发布 doneCh 前再次汇总所有涉及实例的实际清理错误，确保首次、并发与重复 Close 看到同一共享结果。
	for ri := range seenInsts {
		ri.reportCloseCleanupErr()
	}
	h.mu.Lock()
	h.closeErr = errors.Join(h.closeErrs...)
	h.mu.Unlock()
}

// Stats 返回宿主非敏感观测统计。
func (h *Host) Stats() HostStats {
	return HostStats{
		LaunchAttempts: h.launchAttempts.Load(),
		RunningProcs:   h.countRunningProcesses(),
		DroppedHooks:   h.droppedHooks.Load(),
		DeniedCaps:     h.deniedCaps.Load(),
		DroppedUI:      h.droppedUI.Load(),
		Restarts:       h.totalRestarts.Load(),
	}
}

// RunningPID 返回指定外部插件当前存活子进程的 PID（无运行实例时返回 0, false）。
func (h *Host) RunningPID(pluginID string) (int, bool) {
	h.mu.RLock()
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if ep == nil {
		return 0, false
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if ep.activeInst == nil {
		return 0, false
	}
	return ep.activeInst.pid, true
}

// InstanceGeneration 返回指定插件当前活跃运行实例的唯一实例代际（无运行实例时返回 "", false）。
func (h *Host) InstanceGeneration(pluginID string) (string, bool) {
	h.mu.RLock()
	b := h.builtins[pluginID]
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if b != nil {
		return b.instanceGen, true
	}
	if ep == nil {
		return "", false
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if ep.activeInst == nil {
		return "", false
	}
	return ep.activeInst.instanceGen, true
}

// State 返回指定外部插件当前所处状态机节点。
func (h *Host) State(pluginID string) (RuntimeState, bool) {
	h.mu.RLock()
	ep := h.externals[pluginID]
	h.mu.RUnlock()
	if ep == nil {
		return "", false
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if open, _ := ep.breaker.isOpen(h.clock.Now()); open {
		return StateOpenCircuit, true
	}
	return ep.state, true
}

func (h *Host) countRunningProcesses() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.reservedProcs
}

// tryBeginExternalStart 在仅持 L1 (h.mu) 下原子预留全局进程名额并登记在途启动，覆盖 Starting 直至 child.Wait() 完成。
func (h *Host) tryBeginExternalStart(callCtx context.Context, pluginID string) (
	startID uint64,
	startCtx context.Context,
	startCancel context.CancelFunc,
	bindInst func(*runningInstance),
	releaseGlobal func(),
	finishStart func(),
	err *pluginapi.Error,
) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed.Load() {
		return 0, nil, nil, nil, nil, nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	if h.reservedProcs >= h.cfg.MaxRunning {
		return 0, nil, nil, nil, nil, nil, pluginapi.NewError(pluginapi.CodeBusy, "maximum running plugin processes reached")
	}
	if h.reservedProcs == 0 {
		h.zeroProcsCh = make(chan struct{})
	}
	h.reservedProcs++
	h.nextStartID++
	startID = h.nextStartID
	startCtx, startCancel = context.WithCancel(callCtx)
	h.pendingStarts[startID] = &pendingStart{pluginID: pluginID, cancel: startCancel}
	h.startWG.Add(1)

	var (
		relOnce   sync.Once
		boundInst atomic.Pointer[runningInstance]
	)
	bindInst = func(inst *runningInstance) {
		boundInst.Store(inst)
		h.mu.Lock()
		h.allInsts[inst] = struct{}{}
		alreadyClosed := h.closed.Load()
		h.mu.Unlock()
		if alreadyClosed {
			inst.forceKill()
		}
	}
	releaseGlobal = func() {
		relOnce.Do(func() {
			inst := boundInst.Load()
			h.mu.Lock()
			if inst != nil {
				delete(h.allInsts, inst)
			}
			if h.reservedProcs > 0 {
				h.reservedProcs--
				if h.reservedProcs == 0 && h.zeroProcsCh != nil {
					close(h.zeroProcsCh)
					h.zeroProcsCh = nil
				}
			}
			h.mu.Unlock()
		})
	}
	var finOnce sync.Once
	finishStart = func() {
		finOnce.Do(func() {
			h.mu.Lock()
			delete(h.pendingStarts, startID)
			h.mu.Unlock()
			startCancel()
			h.startWG.Done()
		})
	}
	return startID, startCtx, startCancel, bindInst, releaseGlobal, finishStart, nil
}

func (h *Host) rebuildCatalogLocked() {
	h.snapshotSeq++
	var (
		entries []PluginEntry
		tools   []QualifiedTool
	)

	builtinIDs := make([]string, 0, len(h.builtins))
	for id := range h.builtins {
		builtinIDs = append(builtinIDs, id)
	}
	sort.Strings(builtinIDs)
	for _, id := range builtinIDs {
		b := h.builtins[id]
		qtools := make([]QualifiedTool, 0, len(b.manifest.Tools))
		for _, td := range b.manifest.Tools {
			qt := QualifiedTool{
				QualifiedName: id + "/" + td.Name,
				PluginID:      id,
				LocalName:     td.Name,
				Def:           td,
				Builtin:       true,
			}
			qtools = append(qtools, qt)
			tools = append(tools, qt)
		}
		entries = append(entries, PluginEntry{
			ID:           id,
			Version:      b.manifest.Version,
			DisplayName:  b.manifest.DisplayName,
			Builtin:      true,
			Status:       StatusEnabled,
			Generation:   b.instanceGen,
			Tools:        qtools,
			Hooks:        append([]pluginapi.Hook(nil), b.manifest.Hooks...),
			Capabilities: append([]pluginapi.Capability(nil), b.manifest.Capabilities...),
		})
	}

	extIDs := make([]string, 0, len(h.externals))
	for id := range h.externals {
		extIDs = append(extIDs, id)
	}
	sort.Strings(extIDs)
	launcherOK := h.launcher.Available()

	for _, id := range extIDs {
		ep := h.externals[id]
		ep.mu.Lock()
		cand := ep.current
		ep.mu.Unlock()
		if cand == nil {
			continue
		}
		if cand.disabled() {
			entries = append(entries, PluginEntry{
				ID:             cand.id,
				Version:        cand.manifest.Version,
				DisplayName:    cand.manifest.DisplayName,
				Builtin:        false,
				Status:         StatusDisabled,
				DisabledCode:   cand.disabledCode,
				DisabledReason: cand.disabledReason,
			})
			continue
		}
		if !launcherOK {
			entries = append(entries, PluginEntry{
				ID:             cand.id,
				Version:        cand.manifest.Version,
				DisplayName:    cand.manifest.DisplayName,
				Builtin:        false,
				Status:         StatusDisabled,
				DisabledCode:   pluginapi.CodeIsolationUnavailable,
				DisabledReason: "OS isolation backend is unavailable",
				Generation:     cand.generation,
				Hooks:          append([]pluginapi.Hook(nil), cand.manifest.Hooks...),
				Capabilities:   append([]pluginapi.Capability(nil), cand.manifest.Capabilities...),
			})
			continue
		}
		qtools := make([]QualifiedTool, 0, len(cand.manifest.Tools))
		for _, td := range cand.manifest.Tools {
			qt := QualifiedTool{
				QualifiedName: cand.id + "/" + td.Name,
				PluginID:      cand.id,
				LocalName:     td.Name,
				Def:           td,
				Builtin:       false,
			}
			qtools = append(qtools, qt)
			tools = append(tools, qt)
		}
		entries = append(entries, PluginEntry{
			ID:           cand.id,
			Version:      cand.manifest.Version,
			DisplayName:  cand.manifest.DisplayName,
			Builtin:      false,
			Status:       StatusEnabled,
			Generation:   cand.generation,
			Tools:        qtools,
			Hooks:        append([]pluginapi.Hook(nil), cand.manifest.Hooks...),
			Capabilities: append([]pluginapi.Capability(nil), cand.manifest.Capabilities...),
		})
	}

	h.catalog = Catalog{
		Plugins:     entries,
		Tools:       tools,
		SnapshotSeq: h.snapshotSeq,
	}
}

// --- externalPlugin 状态机与单并发槽操作（绝不持 L2 取 L1） ---

func (p *externalPlugin) acquireBusinessSlot() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	isProbe, cbErr := p.breaker.tryAcquireProbe(p.host.clock.Now())
	if cbErr != nil {
		return false, cbErr
	}
	if p.slotBusy {
		p.breaker.releaseProbeNeutral(isProbe)
		return false, pluginapi.NewError(pluginapi.CodeBusy, "plugin is busy with an active request")
	}
	p.slotBusy = true
	if p.activeInst != nil {
		p.activeInst.mu.Lock()
		p.activeInst.activeBusiness = true
		p.activeInst.inflightBusiness++
		p.activeInst.mu.Unlock()
	}
	return isProbe, nil
}

func (p *externalPlugin) tryAcquireHookSlot(inst *runningInstance) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slotBusy || p.activeInst != inst {
		return false
	}
	p.slotBusy = true
	inst.mu.Lock()
	inst.activeBusiness = true
	inst.inflightBusiness++
	inst.mu.Unlock()
	return true
}

func (p *externalPlugin) releaseSlot(inst *runningInstance, touchActivity bool) {
	now := p.host.clock.Now()
	p.mu.Lock()
	p.slotBusy = false
	target := inst
	if target == nil {
		target = p.activeInst
	}
	if target != nil {
		target.mu.Lock()
		target.activeBusiness = false
		if target.inflightBusiness > 0 {
			target.inflightBusiness--
		}
		if touchActivity {
			target.lastBusinessAt = now
		}
		target.mu.Unlock()
	}
	p.mu.Unlock()
}

func (p *externalPlugin) ensureReadyInstance(callerCtx, callCtx context.Context, isProbe bool) (*runningInstance, *pluginapi.Error) {
	// 1. 捕获不可变候选快照（绝不在启动途中再读可变的 p.current）。
	p.mu.Lock()
	if p.activeInst != nil && p.state == StateReady {
		inst := p.activeInst
		p.mu.Unlock()
		return inst, nil
	}
	if p.current == nil || p.current.disabled() {
		p.breaker.releaseProbeNeutral(isProbe)
		p.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin is disabled")
	}
	snap := *p.current
	var cachedImg *VerifiedImage
	if p.stagedImage != nil && p.stagedImage.Generation == snap.generation {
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
	if p.current == nil || p.current.disabled() || p.current.generation != snap.generation {
		p.breaker.releaseProbeNeutral(isProbe)
		p.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin candidate superseded before launch")
	}
	p.startCancel = startCancel
	p.startingKeyID = snap.keyID
	p.startingUnsigned = snap.unsigned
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
			if p.current != nil && p.current.generation == snap.generation {
				p.state = StateQuarantined
			}
			p.breaker.releaseProbeNeutral(isProbe)
			p.mu.Unlock()
			return nil, toHostPluginErr(err, pluginapi.CodeUntrusted)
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
		!p.current.disabled() &&
		p.current.generation == snap.generation &&
		p.startCancel != nil &&
		isPolicyTrustingManifest(h.cfg.TrustPolicy, snap.keyID, p.id, snap.unsigned)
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
		perr := toHostPluginErr(err, pluginapi.CodeIsolationUnavailable)
		if perr.Code == pluginapi.CodeIsolationUnavailable || perr.Code == pluginapi.CodeUntrusted || perr.Code == pluginapi.CodeInvalidManifest {
			p.finishStartNeutral(isProbe)
			return nil, perr
		}
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("launch:%s:%d", p.id, p.host.clock.Now().UnixNano()))
		return nil, perr
	}

	// Child 已拉起：全局名额所有权移交给 runningInstance 的唯一 Wait 协程，确保 Wait 结束前不释放名额。
	instanceGen := fmt.Sprintf("inst:%s:%d", p.id, p.host.nextInstanceGen.Add(1))
	inst := newRunningInstance(p.host, p, snap.manifest, img, instanceGen, snap.keyID, snap.unsigned, childTmp, child, bindInst, releaseGlobal)
	handedOffToInstance = true
	inst.mu.Lock()
	inst.activeBusiness = true
	inst.inflightBusiness = 1
	inst.mu.Unlock()

	// 6. 首请求 hello 握手（计入调用者总预算，最多 3s；使用不可变 snap.manifest）。
	if _, err := inst.transport.handshake(startCtx, snap.manifest, snap.manifestSHA256, p.host.cfg.HostAPI); err != nil {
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
		return nil, toHostPluginErr(err, pluginapi.CodeProtocolError)
	}

	// 7. 严格按 L1 (h.mu) → L2 (p.mu) 锁序原子检查宿主未关、签名仍受信且候选代际未过时，防止过时代际或 Close 后进程进入 Ready。
	h.mu.Lock()
	p.mu.Lock()
	validToPublish := !h.closed.Load() &&
		h.externals[p.id] == p &&
		p.current != nil &&
		!p.current.disabled() &&
		p.current.generation == snap.generation &&
		isPolicyTrustingManifest(h.cfg.TrustPolicy, snap.keyID, p.id, snap.unsigned)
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

func (p *externalPlugin) finishStartNeutral(isProbe bool) {
	p.mu.Lock()
	p.breaker.releaseProbeNeutral(isProbe)
	if p.state == StateStarting {
		p.state = StateDiscovered
	}
	p.mu.Unlock()
}

func (p *externalPlugin) finishStartInfraFailure(isProbe bool, token string) {
	now := p.host.clock.Now()
	p.mu.Lock()
	opened := p.breaker.recordInfraFailure(now, token, isProbe)
	if opened {
		p.state = StateOpenCircuit
	} else {
		p.state = StateDiscovered
	}
	p.mu.Unlock()
}

func (p *externalPlugin) finishNeutralProbe(isProbe bool) {
	if !isProbe {
		return
	}
	p.mu.Lock()
	p.breaker.releaseProbeNeutral(true)
	p.mu.Unlock()
}

func (p *externalPlugin) recordCallSuccess(isProbe bool) {
	p.mu.Lock()
	p.breaker.recordSuccess(isProbe)
	p.mu.Unlock()
}

func (p *externalPlugin) recordCallOutcome(inst *runningInstance, isProbe bool, callErr error, userCancelled, localAborted bool, token string) {
	perr := toHostPluginErr(callErr, pluginapi.CodeHandlerError)
	if userCancelled {
		p.finishNeutralProbe(isProbe)
		return
	}
	// 仅基础设施失败计入熔断：
	// - 对端正常返回的业务/终态 deadline_exceeded/cancelled（localAborted == false）不作为宿主强杀超时；
	// - 宿主实际调用超时（localAborted == true 且 CodeDeadlineExceeded）、意外退出（CodeProcessExited）、协议故障（CodeProtocolError）计入熔断。
	isInfra := false
	switch perr.Code {
	case pluginapi.CodeProcessExited, pluginapi.CodeProtocolError:
		isInfra = true
	case pluginapi.CodeDeadlineExceeded:
		isInfra = localAborted
	}
	if !isInfra {
		p.finishNeutralProbe(isProbe)
		return
	}

	if perr.Code == pluginapi.CodeProcessExited && inst != nil {
		token = inst.instanceFailToken
		inst.failRecorded.Store(true)
		go inst.terminate(false, 0)
		p.detachInstance(inst)
	}

	now := p.host.clock.Now()
	p.mu.Lock()
	opened := p.breaker.recordInfraFailure(now, token, isProbe)
	if opened {
		p.state = StateOpenCircuit
	}
	p.mu.Unlock()
}

func (p *externalPlugin) onInstanceFailure(inst *runningInstance, token string, _ bool) {
	now := p.host.clock.Now()
	p.mu.Lock()
	if p.activeInst == inst {
		p.activeInst = nil
	}
	p.removeRetiredLocked(inst)
	opened := p.breaker.recordInfraFailure(now, token, false)
	if opened {
		p.state = StateOpenCircuit
	} else if p.activeInst == nil && p.state != StateQuarantined {
		p.state = StateDiscovered
	}
	p.mu.Unlock()
}

func (p *externalPlugin) detachInstance(inst *runningInstance) {
	p.mu.Lock()
	if p.activeInst == inst {
		p.activeInst = nil
		if open, _ := p.breaker.isOpen(p.host.clock.Now()); open {
			p.state = StateOpenCircuit
		} else if p.state != StateQuarantined {
			p.state = StateDiscovered
		}
	}
	p.removeRetiredLocked(inst)
	p.mu.Unlock()
}

func (p *externalPlugin) removeRetiredLocked(inst *runningInstance) {
	for i, r := range p.retired {
		if r == inst {
			p.retired = append(p.retired[:i], p.retired[i+1:]...)
			return
		}
	}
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

func splitQualifiedTool(qualified string) (pluginID, localName string, ok bool) {
	idx := strings.IndexByte(qualified, '/')
	if idx <= 0 || idx >= len(qualified)-1 {
		return "", "", false
	}
	if strings.IndexByte(qualified[idx+1:], '/') >= 0 {
		return "", "", false
	}
	return qualified[:idx], qualified[idx+1:], true
}

func toolMap(cand *discoveredPlugin) map[string]pluginapi.ToolDef {
	if cand == nil || cand.disabled() {
		return nil
	}
	m := make(map[string]pluginapi.ToolDef, len(cand.manifest.Tools))
	for _, td := range cand.manifest.Tools {
		m[td.Name] = td
	}
	return m
}

func hookMap(cand *discoveredPlugin) map[pluginapi.Hook]struct{} {
	if cand == nil || cand.disabled() {
		return nil
	}
	m := make(map[pluginapi.Hook]struct{}, len(cand.manifest.Hooks))
	for _, h := range cand.manifest.Hooks {
		m[h] = struct{}{}
	}
	return m
}

func cloneCatalog(c Catalog) Catalog {
	out := Catalog{
		SnapshotSeq: c.SnapshotSeq,
		Plugins:     make([]PluginEntry, len(c.Plugins)),
		Tools:       make([]QualifiedTool, len(c.Tools)),
	}
	copy(out.Tools, c.Tools)
	for i, p := range c.Plugins {
		cp := p
		if len(p.Tools) > 0 {
			cp.Tools = make([]QualifiedTool, len(p.Tools))
			copy(cp.Tools, p.Tools)
		}
		if len(p.Hooks) > 0 {
			cp.Hooks = make([]pluginapi.Hook, len(p.Hooks))
			copy(cp.Hooks, p.Hooks)
		}
		if len(p.Capabilities) > 0 {
			cp.Capabilities = make([]pluginapi.Capability, len(p.Capabilities))
			copy(cp.Capabilities, p.Capabilities)
		}
		out.Plugins[i] = cp
	}
	return out
}
