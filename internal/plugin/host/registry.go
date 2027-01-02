// Package pluginhost 实现原生插件统一宿主（多目录发现、市场验签与本地默认信任、私有 staging、四通道并发进程生命周期与 60Hz UI 合批）。
// 本文件承载 Host 核心定义、透明子包类型导出与构造入口 New。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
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
	PluginOrigin      = trust.PluginOrigin
	PluginRoot        = trust.PluginRoot
	PluginStatus      = trust.PluginStatus
	RuntimePhase      = trust.RuntimePhase
	QualifiedTool     = trust.QualifiedTool
	PluginEntry       = trust.PluginEntry
	Catalog           = trust.Catalog
	SignatureFile     = trust.SignatureFile
	TrustedKey        = trust.TrustedKey
	TrustPolicy       = trust.TrustPolicy
	VerifiedManifest  = trust.VerifiedManifest
	Verifier          = trust.Verifier
	CapabilityRouter  = capgate.Router
	CallerIdentity    = capgate.CallerIdentity
	CapabilityRequest = capgate.Request
	CapabilityHandler = capgate.Handler
	QuotaConfig       = capgate.QuotaConfig
)

const (
	OriginBuiltin          = trust.OriginBuiltin
	OriginEnvPath          = trust.OriginEnvPath
	OriginLocal            = trust.OriginLocal
	OriginMarket           = trust.OriginMarket
	OriginCommunity        = trust.OriginCommunity
	StatusEnabled          = trust.StatusEnabled
	StatusDisabled         = trust.StatusDisabled
	PhaseStopped           = trust.PhaseStopped
	PhaseStarting          = trust.PhaseStarting
	PhaseReady             = trust.PhaseReady
	PhaseDegraded          = trust.PhaseDegraded
	PhaseFaulted           = trust.PhaseFaulted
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

// Config 配置插件宿主根路径、多目录优先级来源、验签策略、能力网关、子进程启动器、时钟与生命周期预算。
type Config struct {
	DataDir             string
	PluginsDir          string
	PluginRoots         []PluginRoot
	StagingDir          string
	TrustPolicy         TrustPolicy
	CapabilityRouter    capgate.Router
	CapabilityQuota     capgate.QuotaConfig
	Launcher            ProcessLauncher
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

	OnToolsSync                  func(pluginID string, instanceGen, syncSeq uint64, tools []pluginapi.ToolDef)
	OnHostAction                 func(ctx context.Context, pluginID string, req pluginapi.UIHostActionRequest) (json.RawMessage, error)
	OnUIHTMLPublish              func(pluginID, instanceGeneration string, body pluginapi.UIPublishBody)
	OnServiceCall                func(ctx context.Context, caller capgate.CallerIdentity, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error)
	OnProviderChanged            func(pluginID string, body pluginapi.ProviderChangedBody)
	OnStateSync                  func(pluginID string, body pluginapi.StateSyncBody)
	OnInstanceStopped            func(pluginID string, instanceGen uint64)
	OnCatalogChanged             func()
	OnDiagnostic                 func(op, pluginID string, err error)
	InitialEnabledFn             func(pluginID string) bool
	InitialSessionManageGrantsFn func(pluginID string) bool
	InitialExternalMCPGrantsFn   func(pluginID string) bool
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

type pendingStart struct {
	pluginID string
	cancel   context.CancelFunc
}

type pluginTrustMeta struct {
	origin         trust.PluginOrigin
	dirPath        string
	manifestSHA256 string
	artifactSHA256 string
	uiAssetsDigest string
	keyID          string
	unsigned       bool
	localTrusted   bool
}

func trustMetaFromDiscovered(snap trust.DiscoveredPlugin) pluginTrustMeta {
	return pluginTrustMeta{
		origin:         snap.Origin,
		dirPath:        snap.DirPath,
		manifestSHA256: snap.ManifestSHA256,
		artifactSHA256: snap.ArtifactSHA256,
		uiAssetsDigest: snap.UIAssetsDigest,
		keyID:          snap.KeyID,
		unsigned:       snap.Unsigned,
		localTrusted:   snap.LocalTrusted,
	}
}

type externalPlugin struct {
	id              string
	host            *Host
	mu              sync.Mutex
	state           RuntimeState
	userDisabled    bool
	waitingDeps     bool
	waitingDepsWhy  string
	current         *trust.DiscoveredPlugin
	stagedImage     *VerifiedImage
	tools           map[string]pluginapi.ToolDef
	toolAliases     map[string]string
	dynamicTools    []pluginapi.ToolDef
	hasDynamicTools bool
	events          map[pluginapi.EventHook]struct{}
	callbacks       map[pluginapi.HostCallback]struct{}

	activeInst       *runningInstance
	retired          []*runningInstance
	turnInst         map[string]*runningInstance
	startCancel      context.CancelFunc
	startDone        chan struct{}
	lastStartErr     *pluginapi.Error
	starting         pluginTrustMeta
	startingImage    *VerifiedImage
	breaker          circuitBreaker
	cooldownTimer    Stoppable
	cooldownTimerSeq uint64
	toolsSyncSeq     uint64
	restarts         uint64
}

func (p *externalPlugin) clearStartingLocked() {
	p.startCancel = nil
	p.starting = pluginTrustMeta{}
	p.startingImage = nil
}

type hostDynamicRouter struct {
	host *Host
}

func loadCallback[T any](mu *sync.RWMutex, p *T) T {
	mu.RLock()
	defer mu.RUnlock()
	return *p
}

func storeCallback[T any](h *Host, dst *T, val T) {
	if h == nil {
		return
	}
	h.cbMu.Lock()
	*dst = val
	h.cbMu.Unlock()
}

func (r hostDynamicRouter) Invoke(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	downstream := loadCallback(&r.host.cbMu, &r.host.capRouter)
	if downstream == nil {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability router is not configured")
	}
	return downstream.Invoke(ctx, req)
}

// Host 是 Plume v2 外部插件四通道并发调度与生命周期宿主。
// 唯一合法锁序：Host.mu (L1) → externalPlugin.mu (L2) → runningInstance.mu (L3) → transport/uiBatch (L4)。
type Host struct {
	cfg        Config
	verifier   Verifier
	launcher   ProcessLauncher
	clock      Clock
	uiBatch    *UIBatch
	capGate    *capgate.Gate
	lifeCtx    context.Context
	lifeCancel context.CancelFunc
	wakeCtx    context.Context
	wakeCancel context.CancelFunc

	cbMu                         sync.RWMutex
	capRouter                    capgate.Router
	onToolsSync                  func(pluginID string, instanceGen, syncSeq uint64, tools []pluginapi.ToolDef)
	onHostAction                 func(ctx context.Context, pluginID string, req pluginapi.UIHostActionRequest) (json.RawMessage, error)
	onUIHTMLPublish              func(pluginID, instanceGeneration string, body pluginapi.UIPublishBody)
	onServiceCall                func(ctx context.Context, caller capgate.CallerIdentity, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error)
	onProviderChanged            func(pluginID string, body pluginapi.ProviderChangedBody)
	onStateSync                  func(pluginID string, body pluginapi.StateSyncBody)
	onInstanceStopped            func(pluginID string, instanceGen uint64)
	onCatalogChanged             func()
	initialSessionManageGrantsFn func(pluginID string) bool
	onExternalMCPGrantChanged    func(pluginID string, granted bool)
	initialExternalMCPGrantsFn   func(pluginID string) bool
	onDiagnostic                 func(op, pluginID string, err error)
	sessionOwnerLookup           func(ctx context.Context, sessionID string) string

	closed        atomic.Bool
	draining      atomic.Bool
	locale        atomic.Pointer[string]
	localeSending bool // 由 mu 保护，退出时与后台唤醒任务一同排空。

	hookWakeOnce sync.Once
	hookWakeCh   chan hookWakeTask

	mu                      sync.RWMutex
	snapshotSeq             uint64
	inProcSpecs             map[string]*inProcSpecRecord
	externals               map[string]*externalPlugin
	catalog                 Catalog
	serviceConflicts        map[string]string
	sessionManageGrants     map[string]bool
	sessionManageGrantsInit map[string]bool
	externalMCPGrants       map[string]bool
	externalMCPGrantsInit   map[string]bool
	reservedProcs           int // 原子追踪从 Starting 入口直至外部子进程 child.Wait() 结束的全局外部进程名额
	allInsts                map[*runningInstance]struct{}
	zeroProcsCh             chan struct{}
	zeroInstsCh             chan struct{}
	closeStarted            bool
	closeDone               chan struct{}
	closeErrs               []error
	closeErr                error
	nextStartID             uint64
	pendingStarts           map[uint64]*pendingStart
	startWG                 sync.WaitGroup
	autoStartActive         int
	autoStartDone           chan struct{}

	nextInstanceGen   atomic.Uint64
	snapshotSeqAtomic atomic.Uint64
	launchAttempts    atomic.Uint64
	droppedHooks      atomic.Uint64
	deniedCaps        atomic.Uint64
	droppedUI         atomic.Uint64
	totalRestarts     atomic.Uint64
}

// CurrentInstanceGenSeq 返回宿主当前全局单调实例代际计数器快照（无锁原子读），用于停用回调隔离随后重启用产生的新实例。
func (h *Host) CurrentInstanceGenSeq() uint64 {
	if h == nil {
		return 0
	}
	return h.nextInstanceGen.Load()
}

// New 构造 v2 插件宿主。未指定 Launcher 时固定使用拒绝型 DenyProcessLauncher，绝不隐式启动未配置启动器的外部进程。
func New(cfg Config) *Host {
	if len(cfg.PluginRoots) == 0 {
		switch {
		case cfg.PluginsDir != "":
			cfg.PluginRoots = []PluginRoot{{Origin: OriginMarket, Dir: filepath.Clean(cfg.PluginsDir)}}
		case cfg.DataDir != "":
			cfg.PluginRoots = []PluginRoot{
				{Origin: OriginLocal, Dir: filepath.Join(cfg.DataDir, "local-plugins")},
				{Origin: OriginMarket, Dir: filepath.Join(cfg.DataDir, "plugins")},
				{Origin: OriginCommunity, Dir: filepath.Join(cfg.DataDir, "community-plugins")},
			}
		}
	} else {
		roots := make([]PluginRoot, len(cfg.PluginRoots))
		copy(roots, cfg.PluginRoots)
		cfg.PluginRoots = roots
	}
	if cfg.PluginsDir == "" && cfg.DataDir != "" {
		cfg.PluginsDir = filepath.Join(cfg.DataDir, "plugins")
	}
	if cfg.StagingDir == "" && cfg.DataDir != "" {
		cfg.StagingDir = filepath.Join(cfg.DataDir, ".plugin-staging")
	}
	if cfg.Launcher == nil {
		cfg.Launcher = DenyProcessLauncher{}
	}
	if cfg.Clock == nil {
		cfg.Clock = uibatch.RealClock{}
	}
	if cfg.HostAPI.Major == 0 {
		cfg.HostAPI = pluginapi.HostAPIRange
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

	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	wakeCtx, wakeCancel := context.WithCancel(lifeCtx)
	h := &Host{
		cfg:                          cfg,
		verifier:                     NewVerifier(),
		launcher:                     cfg.Launcher,
		clock:                        cfg.Clock,
		uiBatch:                      cfg.UIBatch,
		lifeCtx:                      lifeCtx,
		lifeCancel:                   lifeCancel,
		wakeCtx:                      wakeCtx,
		wakeCancel:                   wakeCancel,
		capRouter:                    cfg.CapabilityRouter,
		onToolsSync:                  cfg.OnToolsSync,
		onHostAction:                 cfg.OnHostAction,
		onUIHTMLPublish:              cfg.OnUIHTMLPublish,
		onServiceCall:                cfg.OnServiceCall,
		onProviderChanged:            cfg.OnProviderChanged,
		onStateSync:                  cfg.OnStateSync,
		onInstanceStopped:            cfg.OnInstanceStopped,
		onCatalogChanged:             cfg.OnCatalogChanged,
		initialSessionManageGrantsFn: cfg.InitialSessionManageGrantsFn,
		initialExternalMCPGrantsFn:   cfg.InitialExternalMCPGrantsFn,
		onDiagnostic:                 cfg.OnDiagnostic,
		inProcSpecs:                  make(map[string]*inProcSpecRecord),
		externals:                    make(map[string]*externalPlugin),
		serviceConflicts:             make(map[string]string),
		sessionManageGrants:          make(map[string]bool),
		sessionManageGrantsInit:      make(map[string]bool),
		externalMCPGrants:            make(map[string]bool),
		externalMCPGrantsInit:        make(map[string]bool),
		allInsts:                     make(map[*runningInstance]struct{}),
		pendingStarts:                make(map[uint64]*pendingStart),
	}
	h.capGate = capgate.NewGate(hostDynamicRouter{host: h}, cfg.CapabilityQuota)
	h.rebuildCatalogLocked()
	return h
}

// UIBatch 返回宿主关联的纯 Go 按帧 UI 合批器。
func (h *Host) UIBatch() *UIBatch { return h.uiBatch }

func (h *Host) reportDiagnostic(op, pluginID string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	if pluginID != "" {
		log.Printf("plugin host %s [%s]: %v", op, pluginID, err)
	} else {
		log.Printf("plugin host %s: %v", op, err)
	}
	if h == nil {
		return
	}
	if cb := loadCallback(&h.cbMu, &h.onDiagnostic); cb != nil {
		cb(op, pluginID, err)
	}
}
