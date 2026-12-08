// Package agent 提供 Plume 插件化微内核（*agent.Kernel）、工具注册表、6 大洋葱拦截钩子、审批护栏、脱敏诊断轨迹与纯数值费用账本。
// kernel.go 定义 Kernel 结构、构造入口、运行时句柄存取、工具上下文装配以及会话级状态生命周期管理。
package agent

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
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
	// alwaysStore 为本机持久化的「以后不再问」存储；为空时退回按会话内存 map（供无盘单测）。
	alwaysStore *AlwaysAllowStore
	presets     *prompt.PresetStore
	scratchMgr  *scratch.Manager
	resources   *resources.Router
	fileChanges *filechanges.Manager
	deliveryBus *delivery.Bus
	collabHub   *delivery.CollabHub
	toolFilter  SessionToolFilter
	rt          runtimeHandles
	alwaysMu    sync.Mutex
	alwaysAllow map[string]map[string]bool
	repWatch    map[string]*guard.RepetitionWatch
	spendTrack  *compaction.SpendPrefixTracker
}

// NewKernel 构造代理微内核实例并挂载会话库与工具/钩子注册表（两者均可为 nil，供轻量无盘单测使用）。
func NewKernel(store *session.Store, registry *Registry) *Kernel {
	return &Kernel{
		store:       store,
		registry:    registry,
		deliveryBus: delivery.NewBus(),
		alwaysAllow: map[string]map[string]bool{},
		repWatch:    map[string]*guard.RepetitionWatch{},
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
	k.resources = router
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

// SetDiagnostics 注入脱敏诊断轨迹库；若尚未显式设置自定义 Observer，同步以其作为默认观察器。
func (k *Kernel) SetDiagnostics(store *diagnostics.Store) {
	k.alwaysMu.Lock()
	k.rt.diagnostics = store
	if k.rt.observer == nil && store != nil {
		k.rt.observer = store
	}
	k.alwaysMu.Unlock()
}

// Diagnostics 返回当前挂载的脱敏诊断轨迹库。
func (k *Kernel) Diagnostics() *diagnostics.Store {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	return k.rt.diagnostics
}

// SetObserver 注入自定义诊断观察器（传 nil 则恢复回退至 Diagnostics）。
func (k *Kernel) SetObserver(obs diagnostics.Observer) {
	k.alwaysMu.Lock()
	k.rt.observer = obs
	k.alwaysMu.Unlock()
}

// Observer 返回当前生效的诊断观察器（优先显式 Observer，否则回退 Diagnostics）。
func (k *Kernel) Observer() diagnostics.Observer {
	if k == nil {
		return nil
	}
	k.alwaysMu.Lock()
	defer k.alwaysMu.Unlock()
	if k.rt.observer != nil {
		return k.rt.observer
	}
	if k.rt.diagnostics != nil {
		return k.rt.diagnostics
	}
	return nil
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

// ForgetSession 释放指定会话在内存中的重复检测、投递总线、缓存前缀追踪与会话级授权状态。
func (k *Kernel) ForgetSession(sessionID string) {
	if k == nil {
		return
	}
	k.alwaysMu.Lock()
	delete(k.alwaysAllow, sessionID)
	delete(k.repWatch, sessionID)
	bus, tracker := k.deliveryBus, k.spendTrack
	k.alwaysMu.Unlock()
	if bus != nil {
		bus.ForgetSession(sessionID)
	}
	if tracker != nil {
		tracker.Forget(sessionID)
	}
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
