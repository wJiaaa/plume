// Package agent 提供 Plume 插件化微内核（*agent.Kernel）、工具注册表、6 大洋葱拦截钩子、审批护栏、脱敏遥测观察与纯数值费用账本。
// kernel.go 定义 Kernel 结构、构造入口、运行时句柄存取、工具上下文装配以及会话级状态生命周期管理。
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

// Kernel 是 Plume 代理运行时公共微内核，统一承载工具注册表、洋葱钩子、永久授权、资源路由、诊断轨迹与费用账本。
// 默认 LLM 推理循环、提示词组装与上下文压缩由 internal/plugin/harness（DefaultHarness）在微内核之上驱动。
type Kernel struct {
	store    *session.Store
	registry *Registry
	// alwaysStore 为本机持久化的「永久允许」存储；为空时写永久授权显式报错，绝不回退会话内存。
	alwaysStore            *AlwaysAllowStore
	presets                *prompt.PresetStore
	scratchMgr             *scratch.Manager
	resources              *resources.Router
	fileChanges            *filechanges.Manager
	deliveryBus            *delivery.Bus
	collabHub              *delivery.CollabHub
	toolFilter             SessionToolFilter
	rt                     runtimeHandles
	alwaysMu               sync.Mutex
	onGrantCommitted       GrantCommitFunc
	onGrantSaveError       func(error)
	repWatch               map[string]*guard.RepetitionWatch
	spendTrack             *compaction.SpendPrefixTracker
	requestGate            *SerialRequestGate
	roleResolver           func(sessionID string) *RoleBinding
	policyReadOnlyResolver func(sessionID string) bool
	livePlanMode           map[string]bool
	manifests              map[string]ContextManifestSnapshot
	acceptedPrefixes       map[string]AcceptedPrefixSnapshot
	nativeActions          *workflow.NativeActionRegistry
}

// NewKernel 构造代理微内核实例并挂载会话库与工具/钩子注册表（两者均可为 nil，供轻量无盘单测使用）。
func NewKernel(store *session.Store, registry *Registry) *Kernel {
	return &Kernel{
		store:            store,
		registry:         registry,
		deliveryBus:      delivery.NewBus(),
		repWatch:         map[string]*guard.RepetitionWatch{},
		requestGate:      NewSerialRequestGate(store),
		livePlanMode:     map[string]bool{},
		manifests:        map[string]ContextManifestSnapshot{},
		acceptedPrefixes: map[string]AcceptedPrefixSnapshot{},
		nativeActions:    workflow.NewNativeActionRegistry(),
	}
}

// Store 返回微内核绑定的会话持久化库。
func (k *Kernel) Store() *session.Store {
	if k == nil {
		return nil
	}
	return k.store
}

// Registry 返回当前微内核挂载的工具与钩子注册表。
func (k *Kernel) Registry() *Registry {
	if k == nil {
		return nil
	}
	return k.registry
}

// DeliveryBus 返回微内核内置的统一投递总线，供宿主协调插话、排队与可抢占后台空闲作业。
func (k *Kernel) DeliveryBus() *delivery.Bus {
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	if k.deliveryBus == nil {
		k.deliveryBus = delivery.NewBus()
	}
	return k.deliveryBus
}

// SetPresetStore 注入本机身份与准则预设存储，供首轮人设锁定与子/分叉会话继承。
func (k *Kernel) SetPresetStore(s *prompt.PresetStore) {
	k.alwaysMu.Lock()
	k.presets = s
	k.alwaysMu.Unlock()
}

// PresetStore 返回当前挂载的身份与准则预设存储。
func (k *Kernel) PresetStore() *prompt.PresetStore {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.presets
}

// SetScratchManager 注入会话临时目录管理器，自动装配 artifact:// 与 scratch:// 只读资源路由供 read 与 FreshView 使用。
func (k *Kernel) SetScratchManager(mgr *scratch.Manager) {
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	k.scratchMgr = mgr
	if mgr == nil {
		k.resources = nil
		return
	}
	router := resources.NewRouter()
	// 内置 artifact:// 与 scratch:// scheme 固定合法且唯一，注册不会冲突。
	_ = router.Register(resources.NewArtifactHandler(mgr.Artifacts()))
	_ = router.Register(resources.NewScratchHandler(mgr))
	if k.store != nil {
		st := k.store
		router.SetSessionAuthResolver(func(ctx context.Context, sessionID string) (resources.SessionAuth, error) {
			sum, err := st.Get(ctx, sessionID)
			if err != nil {
				return resources.SessionAuth{}, err
			}
			auth := resources.SessionAuth{
				SessionID:       sum.ID,
				Owner:           sum.Owner,
				ProjectCWD:      sum.CWD,
				IsolatedContext: sum.IsolatedContext,
			}
			if resolveRole := k.RoleResolver(); resolveRole != nil {
				if role := resolveRole(sessionID); role != nil {
					auth.RoleID = role.ID
					auth.MemoryAccess = role.MemoryAccess
				}
			}
			rec, cErr := st.ContextStrict(ctx, sessionID)
			if cErr != nil {
				return resources.SessionAuth{}, cErr
			}
			if rec.State.RevocationGen > 0 {
				auth.RevocationGen = rec.State.RevocationGen
			}
			if lc := k.TurnLifecycle(); lc.MemoryEnabled != nil {
				auth.MemoryEnabled = resources.BoolPtr(lc.MemoryEnabled(sessionID, sum.CWD))
			}
			return auth, nil
		})
	}
	k.resources = router
}

// ScratchManager 返回当前挂载的会话临时目录管理器（未挂载时为 nil）。
func (k *Kernel) ScratchManager() *scratch.Manager {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.scratchMgr
}

// ArtifactStore 返回当前会话临时目录管理器对应的产物存储。
func (k *Kernel) ArtifactStore() *scratch.ArtifactStore {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	mgr := k.scratchMgr
	k.alwaysMu.Unlock()
	if mgr == nil {
		return nil
	}
	return mgr.Artifacts()
}

// ResourceRouter 返回当前微内核持有的统一 scheme:// 资源路由器，供扩展包注册 skill:// 与 mcp:// 只读处理器。
func (k *Kernel) ResourceRouter() *resources.Router {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.resources
}

// SetFileChangesManager 注入全局文件变更锁与私有快照管理器。
func (k *Kernel) SetFileChangesManager(mgr *filechanges.Manager) {
	k.alwaysMu.Lock()
	k.fileChanges = mgr
	k.alwaysMu.Unlock()
}

// FileChangesManager 返回当前挂载的文件变更管理器。
func (k *Kernel) FileChangesManager() *filechanges.Manager {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.fileChanges
}

// SetCollabHub 注入多会话协作送达中枢，供循环步骤边界消费与人类开口补发 held 保信。
func (k *Kernel) SetCollabHub(h *delivery.CollabHub) {
	k.alwaysMu.Lock()
	k.collabHub = h
	k.alwaysMu.Unlock()
}

// CollabHub 返回当前挂载的多会话协作送达中枢。
func (k *Kernel) CollabHub() *delivery.CollabHub {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.collabHub
}

// SetSessionToolFilter 注入微内核级会话工具过滤函数（与 TurnRequest.ToolFilter 按逻辑与组合生效）。
func (k *Kernel) SetSessionToolFilter(filter SessionToolFilter) {
	k.alwaysMu.Lock()
	k.toolFilter = filter
	k.alwaysMu.Unlock()
}

// SessionToolFilter 返回微内核当前生效的会话级工具过滤器，供外部引擎工具桥复用。
func (k *Kernel) SessionToolFilter() SessionToolFilter { return k.EffectiveToolFilter(nil) }

// EffectiveToolFilter 将微内核级工具过滤器与单轮请求过滤器按逻辑与组合。
func (k *Kernel) EffectiveToolFilter(reqFilter SessionToolFilter) SessionToolFilter {
	if k == nil {
		return reqFilter
	}
	k.alwaysMu.Lock()
	globalFilter := k.toolFilter
	k.alwaysMu.Unlock()
	if globalFilter == nil {
		return reqFilter
	}
	if reqFilter == nil {
		return globalFilter
	}
	return func(sessionID string, t Tool) bool {
		return globalFilter(sessionID, t) && reqFilter(sessionID, t)
	}
}

// SetTurnLifecycle 注入扩展层每轮动态工具过滤与生命周期回调。
func (k *Kernel) SetTurnLifecycle(lc TurnLifecycle) {
	k.alwaysMu.Lock()
	k.rt.lifecycle = lc
	k.alwaysMu.Unlock()
}

// TurnLifecycle 返回当前挂载的扩展层每轮生命周期回调集合。
func (k *Kernel) TurnLifecycle() TurnLifecycle {
	if k == nil {
		return TurnLifecycle{}
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.rt.lifecycle
}

// SetBgJobs 注入会话后台任务与 monitor 管理器。
func (k *Kernel) SetBgJobs(mgr *bgjobs.Manager) {
	k.alwaysMu.Lock()
	k.rt.bgJobs = mgr
	k.alwaysMu.Unlock()
}

// BgJobs 返回当前挂载的后台任务管理器。
func (k *Kernel) BgJobs() *bgjobs.Manager {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.rt.bgJobs
}

// SetWakeups 注入会话内唤醒与定时轮询管理器。
func (k *Kernel) SetWakeups(mgr *wakeups.Manager) {
	k.alwaysMu.Lock()
	k.rt.wakeups = mgr
	k.alwaysMu.Unlock()
}

// Wakeups 返回当前挂载的唤醒与定时轮询管理器。
func (k *Kernel) Wakeups() *wakeups.Manager {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.rt.wakeups
}

// SetObserver 注入脱敏遥测观察器（传 nil 则关闭遥测上报）。
func (k *Kernel) SetObserver(obs telemetry.Observer) {
	k.alwaysMu.Lock()
	k.rt.observer = obs
	k.alwaysMu.Unlock()
}

// Observer 返回当前挂载的脱敏遥测观察器（未挂载时为 nil）。
func (k *Kernel) Observer() telemetry.Observer {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.rt.observer
}

// SessionRepetitionWatch 返回指定会话的重复调用检测器；reset 为真时为新一轮用户输入清零计数。
func (k *Kernel) SessionRepetitionWatch(sessionID string, reset bool) *guard.RepetitionWatch {
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	if k.repWatch == nil {
		k.repWatch = map[string]*guard.RepetitionWatch{}
	}
	w := k.repWatch[sessionID]
	if w == nil {
		w = guard.NewRepetitionWatch()
		k.repWatch[sessionID] = w
	} else if reset {
		w.ResetForNewUserTurn()
	}
	return w
}

// ResetRepetitionWatch 在撤回或截断会话后清除重复调用检测器历史，避免被截断轮次误触发后续熔断。
func (k *Kernel) ResetRepetitionWatch(sessionID string) {
	if k == nil || sessionID == "" {
		return
	}
	k.alwaysMu.Lock()
	delete(k.repWatch, sessionID)
	k.alwaysMu.Unlock()
}

// ForgetSession 释放指定会话在内存中的重复检测、投递总线、缓存前缀追踪与上下文清单状态。
func (k *Kernel) ForgetSession(sessionID string) {
	if k == nil {
		return
	}
	k.alwaysMu.Lock()
	delete(k.repWatch, sessionID)
	delete(k.livePlanMode, sessionID)
	delete(k.manifests, sessionID)
	delete(k.acceptedPrefixes, sessionID)
	bus, tracker, gate := k.deliveryBus, k.spendTrack, k.requestGate
	k.alwaysMu.Unlock()
	if bus != nil {
		bus.ForgetSession(sessionID)
	}
	if tracker != nil {
		tracker.Forget(sessionID)
	}
	if gate != nil {
		gate.ForgetSession(sessionID)
	}
}

// SetRoleResolver 注入按会话查询持久化角色契约的回调函数，供 ContextResolver 与工具边界共享。
func (k *Kernel) SetRoleResolver(fn func(sessionID string) *RoleBinding) {
	if k == nil {
		return
	}
	k.alwaysMu.Lock()
	k.roleResolver = fn
	k.alwaysMu.Unlock()
}

// RoleResolver 返回当前微内核挂载的会话角色契约解析函数。
func (k *Kernel) RoleResolver() func(sessionID string) *RoleBinding {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.roleResolver
}

// SetPolicyReadOnlyResolver 注入权威角色策略存储的会话策略只读判定回调（含受限与损坏失忆态 fail-closed），
// 与协作态 Plan Mode 继承只读彻底解耦。
func (k *Kernel) SetPolicyReadOnlyResolver(fn func(sessionID string) bool) {
	if k == nil {
		return
	}
	k.alwaysMu.Lock()
	k.policyReadOnlyResolver = fn
	k.alwaysMu.Unlock()
}

// PolicyReadOnlyResolver 返回当前微内核挂载的策略只读判定回调。
func (k *Kernel) PolicyReadOnlyResolver() func(sessionID string) bool {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.policyReadOnlyResolver
}

// SetLivePlanMode 更新微内核维护的进程内实时 Plan Mode 开关快照（线程安全），
// 供 ContextResolver 与后台协作模块直接读取最新值，避免与异步 SQLite 落盘竞态。
func (k *Kernel) SetLivePlanMode(sessionID string, on bool) {
	sid := strings.TrimSpace(sessionID)
	if k == nil || sid == "" {
		return
	}
	k.alwaysMu.Lock()
	if k.livePlanMode == nil {
		k.livePlanMode = map[string]bool{}
	}
	k.livePlanMode[sid] = on
	k.alwaysMu.Unlock()
}

// LivePlanMode 查询指定会话在进程内的最新 Plan Mode 状态；未登记时返回 known=false 以便回落 SQLite。
func (k *Kernel) LivePlanMode(sessionID string) (on bool, known bool) {
	sid := strings.TrimSpace(sessionID)
	if k == nil || sid == "" {
		return false, false
	}
	k.alwaysMu.Lock()
	on, known = k.livePlanMode[sid]
	k.alwaysMu.Unlock()
	return on, known
}

// IsEffectivePlanReadOnly 按统一口径（实时内存快照优先 + SQLite 持久化兜底 + 真子会话沿 ParentID 继承）
// 判断指定会话当前是否处于计划模式或其继承只读态。
func (k *Kernel) IsEffectivePlanReadOnly(ctx context.Context, sessionID string) bool {
	if k == nil {
		return false
	}
	return workflow.EffectiveReadOnlyWithLookup(ctx, k.Store(), sessionID, false, k.LivePlanMode)
}

// RecordContextManifest 保存指定会话最近一次实际发往模型的只读上下文清单快照（线程安全，按副本存放）。
func (k *Kernel) RecordContextManifest(snap ContextManifestSnapshot) {
	if k == nil || strings.TrimSpace(snap.SessionID) == "" {
		return
	}
	cp := cloneContextManifestSnapshot(snap)
	k.alwaysMu.Lock()
	if k.manifests == nil {
		k.manifests = map[string]ContextManifestSnapshot{}
	}
	k.manifests[cp.SessionID] = cp
	k.alwaysMu.Unlock()
}

// ContextManifest 返回指定会话最近一次实际编译请求的只读上下文清单快照（不存在时返回 false）。
func (k *Kernel) ContextManifest(sessionID string) (ContextManifestSnapshot, bool) {
	if k == nil || strings.TrimSpace(sessionID) == "" {
		return ContextManifestSnapshot{}, false
	}
	k.alwaysMu.Lock()
	snap, ok := k.manifests[sessionID]
	k.alwaysMu.Unlock()
	if !ok {
		return ContextManifestSnapshot{}, false
	}
	return cloneContextManifestSnapshot(snap), true
}

// RecordAcceptedPrefix 保存指定会话最近一次经模型受理的编译系统段与直曝工具表，供 L1 热缓存分叉压缩逐字节复用。
func (k *Kernel) RecordAcceptedPrefix(snap AcceptedPrefixSnapshot) {
	if k == nil || strings.TrimSpace(snap.SessionID) == "" {
		return
	}
	cp := cloneAcceptedPrefixSnapshot(snap)
	k.alwaysMu.Lock()
	if k.acceptedPrefixes == nil {
		k.acceptedPrefixes = map[string]AcceptedPrefixSnapshot{}
	}
	k.acceptedPrefixes[cp.SessionID] = cp
	k.alwaysMu.Unlock()
}

// AcceptedPrefix 返回指定会话最近一次经模型受理的前缀快照副本（不存在时返回 false）。
func (k *Kernel) AcceptedPrefix(sessionID string) (AcceptedPrefixSnapshot, bool) {
	if k == nil || strings.TrimSpace(sessionID) == "" {
		return AcceptedPrefixSnapshot{}, false
	}
	k.alwaysMu.Lock()
	snap, ok := k.acceptedPrefixes[sessionID]
	k.alwaysMu.Unlock()
	if !ok {
		return AcceptedPrefixSnapshot{}, false
	}
	return cloneAcceptedPrefixSnapshot(snap), true
}

// InvalidateAcceptedPrefix 清除指定会话缓存的已受理前缀快照，在隐私撤销或策略收紧后强制 L1 分叉重新完整编译。
func (k *Kernel) InvalidateAcceptedPrefix(sessionID string) {
	if k == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	k.alwaysMu.Lock()
	delete(k.acceptedPrefixes, sessionID)
	k.alwaysMu.Unlock()
}

// NativeActions 返回微内核持有的受控原生动作白名单与点击期复核注册表。
func (k *Kernel) NativeActions() *workflow.NativeActionRegistry {
	if k == nil {
		return workflow.NewNativeActionRegistry()
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	if k.nativeActions == nil {
		k.nativeActions = workflow.NewNativeActionRegistry()
	}
	return k.nativeActions
}

func cloneContextManifestSnapshot(snap ContextManifestSnapshot) ContextManifestSnapshot {
	snap.ReadOnlyReasons = append([]string(nil), snap.ReadOnlyReasons...)
	snap.Segments = append([]ContextManifestSegment(nil), snap.Segments...)
	snap.TrimmedSegmentIDs = append([]string(nil), snap.TrimmedSegmentIDs...)
	return snap
}

// ContextResolver 构造绑定当前微内核会话库、预设存储、角色/策略解析器、实时计划态与钩子注册表的权威状态解析器。
func (k *Kernel) ContextResolver() *ContextResolver {
	if k == nil {
		return NewContextResolver(nil, nil, nil)
	}
	return NewContextResolver(k.Store(), k.PresetStore(), k.EnabledHooks).
		WithRoleLookup(k.RoleResolver()).
		WithPolicyReadOnlyLookup(k.PolicyReadOnlyResolver()).
		WithPlanModeLookup(k.LivePlanMode)
}

// RequestGate 返回线程安全的发包前串行世代准入闸门（内置默认代理与外部 CLI 共用同一实例）。
func (k *Kernel) RequestGate() *SerialRequestGate {
	if k == nil {
		return NewSerialRequestGate(nil)
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	if k.requestGate == nil {
		k.requestGate = NewSerialRequestGate(k.store)
	}
	return k.requestGate
}

// RevokeSessionPrivacy 在 RequestGate 写锁保护下原子撤销隐私并递增世代，阻断并发在途旧世代请求。
func (k *Kernel) RevokeSessionPrivacy(ctx context.Context, sessionID string, toolUseIDs []string, maskNote string) error {
	if k == nil || k.store == nil {
		return nil
	}
	err := k.RequestGate().WithInvalidationLock(sessionID, func() (ContextVersion, error) {
		if err := k.store.RevokeContextPrivacy(ctx, sessionID, toolUseIDs, maskNote); err != nil {
			return ContextVersion{}, err
		}
		rec, err := k.store.ContextStrict(ctx, sessionID)
		if err != nil {
			return ContextVersion{}, err
		}
		return ContextVersion{
			Epoch:           rec.State.Epoch,
			HistoryRevision: rec.State.HistoryRevision,
			PolicyRevision:  rec.State.PolicyRevision,
			RevocationGen:   rec.State.RevocationGen,
		}, nil
	})
	if err == nil {
		k.InvalidateAcceptedPrefix(sessionID)
	}
	return err
}

// TightenSessionPolicy 在 RequestGate 写锁保护下原子收紧会话策略并递增世代，同时标记外部引擎待重置。
func (k *Kernel) TightenSessionPolicy(ctx context.Context, sessionID string) error {
	if k == nil || k.store == nil {
		return nil
	}
	err := k.RequestGate().WithInvalidationLock(sessionID, func() (ContextVersion, error) {
		st, err := k.store.BumpContextPolicy(ctx, sessionID, true)
		if err != nil {
			return ContextVersion{}, err
		}
		return ContextVersion{
			Epoch:           st.Epoch,
			HistoryRevision: st.HistoryRevision,
			PolicyRevision:  st.PolicyRevision,
			RevocationGen:   st.RevocationGen,
		}, nil
	})
	if err == nil {
		k.InvalidateAcceptedPrefix(sessionID)
	}
	return err
}

// SpendTracker 返回线程安全的会话级缓存前缀与扩展账本列追踪器。
func (k *Kernel) SpendTracker() *compaction.SpendPrefixTracker {
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	if k.spendTrack == nil {
		k.spendTrack = compaction.NewSpendPrefixTracker()
	}
	return k.spendTrack
}

// EnsureTurnID 在调用方未提供回合标识时生成唯一 turn-* 标识符。
func EnsureTurnID(id string) string {
	if strings.TrimSpace(id) != "" {
		return id
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "turn-" + hex.EncodeToString(b[:])
}
