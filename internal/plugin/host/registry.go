// Package pluginhost 实现原生插件统一宿主（发现、Ed25519 验签、私有 staging、进程生命周期、线协议与 60Hz UI 合批）。
// 本文件承载 Host 核心定义、构造入口 New 以及内置插件适配器 builtinEntry 注册管理。
package pluginhost

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/plugin/host/trust"
	"plume/internal/plugin/host/uibatch"
)

// 透明重导出子原子包公开类型与常量，便于上层 plugin/runtime 经统一宿主门面消费。
type (
	Clock             = uibatch.Clock
	Stoppable         = uibatch.Stoppable
	PublishedDocument = uibatch.PublishedDocument
	UIBatchStats      = uibatch.UIBatchStats
	UIBatchConfig     = uibatch.UIBatchConfig
	UIBatch           = uibatch.UIBatch
	PluginStatus      = trust.PluginStatus
	QualifiedTool     = trust.QualifiedTool
	PluginEntry       = trust.PluginEntry
	Catalog           = trust.Catalog
	SignatureFile     = trust.SignatureFile
	TrustedKey        = trust.TrustedKey
	TrustPolicy       = trust.TrustPolicy
	VerifiedManifest  = trust.VerifiedManifest
	Verifier          = trust.Verifier
)

const (
	StatusEnabled          = trust.StatusEnabled
	StatusDisabled         = trust.StatusDisabled
	MaxBinaryBytes         = trust.MaxBinaryBytes
	DevAllowUnsignedEnv    = trust.DevAllowUnsignedEnv
	MaxTotalPendingUIBytes = uibatch.MaxTotalPendingUIBytes
)

var (
	NewUIBatch         = uibatch.NewUIBatch
	CurrentPlatform    = trust.CurrentPlatform
	NewVerifier        = trust.NewVerifier
	SignManifest       = trust.SignManifest
	ReleaseTrustPolicy = trust.ReleasePolicy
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
	current     *trust.DiscoveredPlugin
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
	steward  *stewardController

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
		cfg.Clock = uibatch.RealClock{}
	}
	if cfg.HostAPI.Major == 0 {
		cfg.HostAPI = pluginapi.V1_1Range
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
		steward:       newStewardController(),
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
