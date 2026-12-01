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
	manifest pluginapi.Manifest
	adapter  BuiltinAdapter
	tools    map[string]pluginapi.ToolDef
	hooks    map[pluginapi.Hook]struct{}
}

type externalPlugin struct {
	id      string
	host    *Host
	mu      sync.Mutex
	state   RuntimeState
	current *discoveredPlugin
	tools   map[string]pluginapi.ToolDef
	hooks   map[pluginapi.Hook]struct{}

	activeInst *runningInstance
	retired    []*runningInstance
	slotBusy   bool
	breaker    circuitBreaker
	restarts   uint64
}

// Host 是 Plume 插件统一调度与生命周期宿主，内置与外部插件共用同一注册表与校验链路。
type Host struct {
	cfg      Config
	verifier Verifier
	launcher SandboxLauncher
	clock    Clock
	uiBatch  *UIBatch

	mu          sync.RWMutex
	closed      bool
	snapshotSeq uint64
	builtins    map[string]*builtinEntry
	externals   map[string]*externalPlugin
	catalog     Catalog

	launchAttempts atomic.Uint64
	droppedHooks   atomic.Uint64
	deniedCaps     atomic.Uint64
	droppedUI      atomic.Uint64
	totalRestarts  atomic.Uint64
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
		cfg:       cfg,
		verifier:  NewVerifier(),
		launcher:  cfg.Launcher,
		clock:     cfg.Clock,
		uiBatch:   cfg.UIBatch,
		builtins:  make(map[string]*builtinEntry),
		externals: make(map[string]*externalPlugin),
	}
	h.rebuildCatalogLocked()
	return h
}

// UIBatch 返回宿主关联的纯 Go 按帧 UI 合批器。
func (h *Host) UIBatch() *UIBatch { return h.uiBatch }

// RegisterBuiltin 在编译期/装配期登记受信内置插件，与外部插件共用同一工具命名空间、schema 校验与钩子路由。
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
	if h.closed {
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
	h.builtins[manifest.ID] = &builtinEntry{
		manifest: manifest,
		adapter:  adapter,
		tools:    tools,
		hooks:    hooks,
	}
	h.rebuildCatalogLocked()
	return nil
}

// Refresh 重新扫描插件目录并原子更新已验证索引；扫描超过 128 项或目录非法时保留上次良好索引。
// 绝不启动任何外部进程。
func (h *Host) Refresh(_ context.Context) (Catalog, error) {
	h.mu.RLock()
	closed := h.closed
	h.mu.RUnlock()
	if closed {
		return h.List(), pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}

	discovered, err := discoverPlugins(h.cfg.PluginsDir, h.verifier, h.cfg.TrustPolicy, h.cfg.HostAPI, h.cfg.Target)
	if err != nil {
		// 扫描失败（如超 128 项或根为 symlink）时保留上次已验证索引。
		return h.List(), err
	}

	var toStop []*runningInstance

	h.mu.Lock()
	if h.closed {
		cat := h.catalog
		h.mu.Unlock()
		return cat, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}

	seen := make(map[string]struct{}, len(discovered))
	for _, cand := range discovered {
		seen[cand.id] = struct{}{}
		// 禁止外部插件覆盖内置插件 ID。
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
		oldCand := existing.current
		if cand.disabled() {
			// 若原映像合法且候选是无效覆盖，按“删除/撤销立即停单；无效候选不替换良好映像”策略区分：
			// 当候选因签名被撤销（revoked）或文件缺失失效时立刻禁用并停止旧进程；
			// 若原映像良好且仅为无效新版本，仍优先标记状态或保留良好映像。
			if oldCand != nil && !oldCand.disabled() && !strings.Contains(cand.disabledReason, "revoked") {
				// 检查原映像磁盘文件是否仍完好：若已不存在则必须禁用。
				if checkArtifactPathNoSymlink(oldCand.dirPath, oldCand.artifact.Path) != nil {
					existing.current = cand
					existing.tools = nil
					existing.hooks = nil
					existing.state = StateQuarantined
					if existing.activeInst != nil {
						toStop = append(toStop, existing.activeInst)
						existing.activeInst = nil
					}
				}
			} else {
				existing.current = cand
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

		// 新候选有效：若代际变化，旧代不再接新调用，在途调用结束后回收；新调用按需起新代。
		if oldCand == nil || oldCand.disabled() || oldCand.generation != cand.generation {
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
		}
		existing.mu.Unlock()
	}

	// 已从磁盘删除的插件：立即停止接单并终止其存活进程。
	for id, ep := range h.externals {
		if _, stillThere := seen[id]; stillThere {
			continue
		}
		ep.mu.Lock()
		if ep.activeInst != nil {
			toStop = append(toStop, ep.activeInst)
			ep.activeInst = nil
		}
		toStop = append(toStop, ep.retired...)
		ep.retired = nil
		ep.mu.Unlock()
		delete(h.externals, id)
		h.uiBatch.InvalidatePlugin(id, "")
	}

	h.rebuildCatalogLocked()
	cat := h.catalog
	h.mu.Unlock()

	for _, inst := range toStop {
		_ = inst.terminate(true, h.cfg.ShutdownGrace)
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

// Call 按 pluginID/localName 统一路由工具调用，覆盖内置与外部插件的 schema 校验、预算、隔离边界与熔断。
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
	if h.closed {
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
	toolBudgetMs := td.TimeoutMs
	if toolBudgetMs == 0 {
		toolBudgetMs = pluginapi.DefaultToolTimeoutMs
	}
	budgetMs := effectiveBudgetMs(ctx, toolBudgetMs)
	if budgetMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
	}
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

	// 4. 计算总预算（冷启动和握手也计入调用者总预算）。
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

	// 5. 熔断检查 + 抢占单并发业务执行槽（冷启动单飞保障）。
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

	// 6. 获取或懒启动对应代际进程。
	inst, startErr := p.ensureReadyInstance(callCtx, isProbe)
	if startErr != nil {
		return pluginapi.ToolResult{}, startErr
	}

	// 7. 发起 tool.call（剩余预算 = 总预算减去启动握手耗时）。
	remMs := effectiveBudgetMs(callCtx, toolBudgetMs)
	if remMs <= 0 {
		tok := fmt.Sprintf("call-dl:%s:%d", p.id, h.clock.Now().UnixNano())
		p.recordCallOutcome(inst, isProbe, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "budget exhausted after startup"), false, tok)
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

	// 若取消/超时，异步等待 cancel ack（最多 250ms）再释放业务槽或强杀；通过互斥锁避免快回执与返回竞态。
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
		// 250ms 无终结回执 → 在释放槽位前强杀回收本代并摘除，确保下次调用必然起新代；共享 callToken 不重复计熔断。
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

	respBody, callErr := inst.transport.request(callCtx, pluginapi.OpToolCall, reqBody, remMs, false, onCancelAck, onCancelTimeout)
	if callErr != nil {
		userCancelled := false
		var perr *pluginapi.Error
		if errors.As(callErr, &perr) {
			userCancelled = perr.Code == pluginapi.CodeCancelled && errors.Is(ctx.Err(), context.Canceled)
			if perr.Code == pluginapi.CodeCancelled || perr.Code == pluginapi.CodeDeadlineExceeded {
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
		}
		p.recordCallOutcome(inst, isProbe, callErr, userCancelled, callToken)
		return pluginapi.ToolResult{}, toHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}

	// 8. 宿主严格复验返回结果，不信任插件输出。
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

// Emit 向已声明该 hook 的内置插件和当前已 Ready 的外部实例广播只读事件。
// 绝不冷启动未运行的外部子进程，绝不阻塞调用方。
func (h *Host) Emit(ev pluginapi.HookEvent) {
	if err := ev.Validate(); err != nil {
		return
	}
	h.mu.RLock()
	if h.closed {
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
		bctx, cancel := context.WithTimeout(context.Background(), time.Duration(defaultHookTimeoutMs)*time.Millisecond)
		_ = b.adapter.OnHook(bctx, ev)
		cancel()
	}
	for _, inst := range readyInsts {
		if !inst.enqueueHook(ev) {
			h.droppedHooks.Add(1)
		}
	}
}

// DispatchAction 将用户显式触发的 UI 动作经完整文档/revision/字段校验后路由到原插件的当前代际。
// 未知事件、过期 revision、跨插件 documentId 或非法字段值一律拦截，绝不调用插件。
func (h *Host) DispatchAction(ctx context.Context, owner string, event uischema.ActionEvent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if owner == "" {
		return pluginapi.NewError(pluginapi.CodeNotFound, "action owner is empty")
	}

	// 1. 严格比对宿主当前已验证的 UI 文档快照（防跨插件、防过期 revision、防伪造字段/类型）。
	cur, ok := h.uiBatch.LookupCurrent(owner, event.DocumentID)
	if !ok {
		return pluginapi.NewError(pluginapi.CodeNotFound, "target ui document not found for owner")
	}
	if cur.Revision != event.Revision {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "stale ui document revision")
	}
	if err := uischema.ValidateAction(cur.Document, event); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}

	h.mu.RLock()
	if h.closed {
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	builtin := h.builtins[owner]
	ext := h.externals[owner]
	h.mu.RUnlock()

	if builtin != nil {
		actCtx, cancel := context.WithTimeout(ctx, time.Duration(defaultUIActionTimeoutMs)*time.Millisecond)
		defer cancel()
		return builtin.adapter.OnAction(actCtx, event)
	}
	if ext == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "owner plugin not found")
	}

	// 2. 绑定原插件且要求仍在同一存活代际（不冷启动、不把旧代动作发给新代）。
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
	if inst == nil || inst.generation != cur.Generation || ext.state != StateReady {
		ext.mu.Unlock()
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin generation is no longer active")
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

	respBody, callErr := inst.transport.request(actCtx, pluginapi.OpUIAction, body, budgetMs, false, onAck, onTimeout)
	if callErr != nil {
		var perr *pluginapi.Error
		userCancelled := false
		if errors.As(callErr, &perr) {
			userCancelled = perr.Code == pluginapi.CodeCancelled && errors.Is(ctx.Err(), context.Canceled)
			if perr.Code == pluginapi.CodeCancelled || perr.Code == pluginapi.CodeDeadlineExceeded {
				cancelMu.Lock()
				if !cancelDone {
					deferredToCancel = true
					slotReleased = true
				}
				cancelMu.Unlock()
			}
		}
		ext.recordCallOutcome(inst, isProbe, callErr, userCancelled, callToken)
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

// Close 拒绝所有新请求，关闭 UI 合批器，有界（默认 <=2s）终止并回收全部子进程单元。
func (h *Host) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	closeCtx, cancel := context.WithTimeout(ctx, h.cfg.CloseBudget)
	defer cancel()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	var insts []*runningInstance
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.activeInst != nil {
			insts = append(insts, ep.activeInst)
			ep.activeInst = nil
		}
		insts = append(insts, ep.retired...)
		ep.retired = nil
		ep.state = StateStopping
		ep.mu.Unlock()
	}
	h.mu.Unlock()

	if h.uiBatch != nil {
		h.uiBatch.Close()
	}

	var (
		wg    sync.WaitGroup
		errMu sync.Mutex
		errs  []error
	)
	for _, inst := range insts {
		wg.Add(1)
		go func(ri *runningInstance) {
			defer wg.Done()
			grace := h.cfg.ShutdownGrace
			if dl, ok := closeCtx.Deadline(); ok {
				rem := time.Until(dl) / 2
				if rem < grace {
					grace = rem
				}
			}
			if grace < 0 {
				grace = 0
			}
			if err := ri.terminate(grace > 0, grace); err != nil {
				errMu.Lock()
				errs = append(errs, err)
				errMu.Unlock()
			}
		}(inst)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-closeCtx.Done():
		errMu.Lock()
		errs = append(errs, fmt.Errorf("plugin host close exceeded budget: %w", closeCtx.Err()))
		errMu.Unlock()
	}
	return errors.Join(errs...)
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
	total := 0
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.activeInst != nil {
			total++
		}
		total += len(ep.retired)
		ep.mu.Unlock()
	}
	return total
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
			Generation:   "builtin:" + b.manifest.Version,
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
			// 无隔离后端的外部插件保留 disabled 诊断项，但不进入可供模型或 UI 执行的工具目录。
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

// --- externalPlugin 状态机与单并发槽操作 ---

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

func (p *externalPlugin) ensureReadyInstance(ctx context.Context, isProbe bool) (*runningInstance, *pluginapi.Error) {
	p.mu.Lock()
	if p.activeInst != nil && p.state == StateReady {
		inst := p.activeInst
		p.mu.Unlock()
		return inst, nil
	}
	cand := p.current
	p.mu.Unlock()

	if cand == nil || cand.disabled() {
		p.finishNeutralProbe(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin is disabled")
	}

	// 全局存活外部进程数上限（默认 4）：超限返 busy，不无界排队。
	if p.host.countRunningProcesses() >= p.host.cfg.MaxRunning {
		p.finishNeutralProbe(isProbe)
		return nil, pluginapi.NewError(pluginapi.CodeBusy, "maximum running plugin processes reached")
	}

	p.mu.Lock()
	p.state = StateStarting
	p.mu.Unlock()

	// 1. 启动前复制到宿主不可变私有 staging 并逐字节核验 SHA-256。
	img, err := stageVerifiedBinary(p.host.cfg.StagingDir, cand)
	if err != nil {
		p.mu.Lock()
		p.state = StateQuarantined
		p.breaker.releaseProbeNeutral(isProbe)
		p.mu.Unlock()
		return nil, toHostPluginErr(err, pluginapi.CodeUntrusted)
	}

	// 2. 创建仅该子进程代际使用的私有临时目录（绝不与宿主数据目录/staging/keyring 共享）。
	tmpBase := filepath.Join(p.host.cfg.StagingDir, ".tmp")
	_ = os.MkdirAll(tmpBase, 0o700)
	childTmp, err := os.MkdirTemp(tmpBase, "run-*")
	if err != nil {
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("tmp:%s:%d", p.id, p.host.clock.Now().UnixNano()))
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to create isolated temp dir")
	}

	p.host.launchAttempts.Add(1)
	child, err := p.host.launcher.Launch(ctx, img, LaunchPolicy{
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
		perr := toHostPluginErr(err, pluginapi.CodeIsolationUnavailable)
		if perr.Code == pluginapi.CodeIsolationUnavailable || perr.Code == pluginapi.CodeUntrusted || perr.Code == pluginapi.CodeInvalidManifest {
			p.mu.Lock()
			p.state = StateDiscovered
			p.breaker.releaseProbeNeutral(isProbe)
			p.mu.Unlock()
			return nil, perr
		}
		p.finishStartInfraFailure(isProbe, fmt.Sprintf("launch:%s:%d", p.id, p.host.clock.Now().UnixNano()))
		return nil, perr
	}

	inst := newRunningInstance(p.host, p, img, childTmp, child)
	inst.mu.Lock()
	inst.activeBusiness = true
	inst.inflightBusiness = 1
	inst.mu.Unlock()

	// 3. 首请求 hello 握手（计入调用者总预算，最多 3s）。
	if _, err := inst.transport.handshake(ctx, cand.manifest, cand.manifestSHA256, p.host.cfg.HostAPI); err != nil {
		_ = inst.terminate(false, 0)
		inst.failRecorded.Store(true)
		p.finishStartInfraFailure(isProbe, inst.instanceFailToken)
		return nil, toHostPluginErr(err, pluginapi.CodeProtocolError)
	}

	p.mu.Lock()
	if p.host.isClosed() {
		p.mu.Unlock()
		_ = inst.terminate(false, 0)
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "host closed during startup")
	}
	if p.restarts > 0 {
		p.host.totalRestarts.Add(1)
	}
	p.restarts++
	p.activeInst = inst
	p.state = StateReady
	p.mu.Unlock()

	inst.startBackgroundLoops()
	return inst, nil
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

func (p *externalPlugin) recordCallOutcome(inst *runningInstance, isProbe bool, callErr error, userCancelled bool, token string) {
	perr := toHostPluginErr(callErr, pluginapi.CodeHandlerError)
	if userCancelled {
		p.finishNeutralProbe(isProbe)
		return
	}
	// 仅基础设施失败计入熔断；普通业务错误/参数错/无权限/用户取消不计。
	isInfra := false
	switch perr.Code {
	case pluginapi.CodeDeadlineExceeded, pluginapi.CodeProcessExited, pluginapi.CodeProtocolError:
		isInfra = true
	}
	if !isInfra {
		p.finishNeutralProbe(isProbe)
		return
	}

	if perr.Code == pluginapi.CodeProcessExited && inst != nil {
		// 使用实例级 token 与 handleChildExited/handleTransportFatal 去重，同一次崩溃仅计 1 次。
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

func (h *Host) isClosed() bool {
	h.mu.RLock()
	c := h.closed
	h.mu.RUnlock()
	return c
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
