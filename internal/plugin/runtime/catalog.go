// catalog.go 向应用壳层暴露不泄漏 internal/plugin/host 类型的插件 v2 唯一目录快照、只读启用查询与类型化生命周期事件分发入口。
package pluginruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

const hookForwardQueueSize = 256

// catalogState 封装外部插件目录活跃集、启停事务、全量对账锁、目录事件屏蔽窗口与版本/首扫状态。
type catalogState struct {
	// toggleMu 串行化外部用户启停事务（SetPluginEnabled），位于 syncMu 之外，防止快速停用/重启用交错覆写偏好或误清资源。
	toggleMu sync.Mutex

	// syncMu 串行化全量子系统与目录对账，严格位于 toolSync.toolsSyncMu 之前；持锁期间绝不调用宿主 RPC 或派发外部回调。
	syncMu sync.Mutex

	mu                   sync.RWMutex
	activePlugins        map[string]struct{}
	enabledOrder         map[string]uint64
	enableSeq            uint64
	stateEpoch           map[string]uint64
	toggleSeq            map[string]uint64
	knownPlugins         map[string]struct{}
	mountSeqFn           func() uint64
	onPluginDisabled     func(PluginDisabledEvent)
	onPluginEnabled      func(pluginID string)
	onPluginStateChanged func(pluginID string, enabled bool)
	onCatalogChanged     func()

	// suppressMu 为叶锁，仅保护屏蔽计数与待补发脏标志，绝不持锁调用外部逻辑或获取其他锁。
	suppressMu             sync.Mutex
	suppressHostCatalog    int32
	suppressedCatalogDirty bool

	version            atomic.Uint64
	initialRefreshDone atomic.Bool
}

// DeletedSessionSnapshot 描述会话删库提交前捕获的可信归属与工作目录快照，供删后异步事件授权与唤醒使用。
type DeletedSessionSnapshot struct {
	SessionID string
	Owner     string
	CWD       string
}

type deletedSessionCacheEntry struct {
	owner       string
	cwd         string
	wakeCreator string
}

type queuedHookEvent struct {
	ev            pluginapi.HookEvent
	trustedOwner  string
	wakeTargets   []string
	ownerResolved bool
}

// PluginServiceConflict 描述单个外部插件在跨插件命名服务裁决中的冲突状态（纯值类型，不暴露内部宿主类型）。
type PluginServiceConflict struct {
	Service        string
	WinnerPluginID string
	IsWinner       bool
	Others         []string
}

// PluginEntry 是面向应用壳层与设置页暴露的插件目录摘要（统一覆盖内置契约与外部插件），仅包含基础类型与公开契约类型。
type PluginEntry struct {
	ID               string
	Name             string
	Description      string
	Category         pluginapi.PluginCategory // 清单声明的插件目录分类，可能为空
	Icon             string                   // 清单声明的插件目录图标名，可能为空
	Version          string
	Generation       string
	Origin           string
	Runtime          string
	Dir              string
	Shadows          []string
	DesiredEnabled   bool
	Phase            string // "stopped" | "starting" | "ready" | "degraded" | "faulted"
	Status           string // "enabled" | "disabled" | "unavailable"
	Reason           string
	ToolCount        int
	Capabilities     []string
	HasSettings      bool
	CanDisable       bool
	ObserveAll       bool
	EnabledOrder     uint64
	Roles            []pluginapi.RoleDecl
	UISlots          []pluginapi.UISlotDecl
	AssistantPolicy  *pluginapi.AssistantPolicy
	ServiceConflicts []PluginServiceConflict
}

// CatalogVersion 返回外部插件目录与子系统同步完成后的原子单调递增版本号（混入宿主快照序避免停用窗口缓存滞后）。
func (rt *Runtime) CatalogVersion() uint64 {
	if rt == nil {
		return 0
	}
	ver := rt.catalog.version.Load()
	if rt.host != nil {
		ver += rt.host.SnapshotSeq()
	}
	return ver
}

// IsPluginEnabled 以 O(1) 零分配方式查询指定插件当前是否处于已启用激活态。
func (rt *Runtime) IsPluginEnabled(pluginID string) bool {
	if rt == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	rt.catalog.mu.RLock()
	_, ok := rt.catalog.activePlugins[pid]
	rt.catalog.mu.RUnlock()
	return ok
}

// PluginDisabledEvent 描述插件停用/卸载时在对账临界区内同步采样的不可变水位快照，
// 供壳层按精确代际与挂载序号隔离清理，防止迟到停用回调误伤随后重启用产生的新实例与新页面。
type PluginDisabledEvent struct {
	PluginID          string
	CutoffMountSeq    uint64
	CutoffInstanceGen uint64
	StateEpoch        uint64
}

// PluginStateEpoch 返回指定插件启停状态跃迁的单调版本号（只增不减），用于锁外回调复核并发重启用。
func (rt *Runtime) PluginStateEpoch(pluginID string) uint64 {
	if rt == nil {
		return 0
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return 0
	}
	rt.catalog.mu.RLock()
	epoch := rt.catalog.stateEpoch[pid]
	rt.catalog.mu.RUnlock()
	return epoch
}

// SetMountSeqProvider 注入无锁 UI 挂载序号水位读取函数，供对账提交停用态时同步采样精确 CutoffMountSeq。
func (rt *Runtime) SetMountSeqProvider(fn func() uint64) {
	if rt == nil {
		return
	}
	rt.catalog.mu.Lock()
	rt.catalog.mountSeqFn = fn
	rt.catalog.mu.Unlock()
}

// SetOnPluginDisabledCallback 绑定插件停用、撤销信任、热重载消失或卸载时的清理回调（携带同步采样水位，供壳层精准清理）。
func (rt *Runtime) SetOnPluginDisabledCallback(fn func(PluginDisabledEvent)) {
	if rt == nil {
		return
	}
	rt.catalog.mu.Lock()
	rt.catalog.onPluginDisabled = fn
	rt.catalog.mu.Unlock()
}

// SetOnPluginEnabledCallback 绑定插件转为启用态时的通知回调，与停用回调成对：首次加载、开关启用、卸载后重装、
// 更新与异常恢复都会触发。回调在锁外派发，接收方须以 IsPluginEnabled 复核当前状态，不把通知本身当作最终状态。
func (rt *Runtime) SetOnPluginEnabledCallback(fn func(pluginID string)) {
	if rt == nil {
		return
	}
	rt.catalog.mu.Lock()
	rt.catalog.onPluginEnabled = fn
	rt.catalog.mu.Unlock()
}

// SetOnPluginStateChangedCallback 绑定 SetPluginEnabled 完成宿主启停与子系统同步后的状态变更回调（锁外调用，供主壳持久化偏好并刷新局部信号）。
func (rt *Runtime) SetOnPluginStateChangedCallback(fn func(pluginID string, enabled bool)) {
	if rt == nil {
		return
	}
	rt.catalog.mu.Lock()
	rt.catalog.onPluginStateChanged = fn
	rt.catalog.mu.Unlock()
}

// SetOnCatalogChangedCallback 绑定目录变化完成 syncSubsystems 或宿主阶段跃迁后的通知回调（供壳层刷新命令/提及与 UI 槽位缓存）。
func (rt *Runtime) SetOnCatalogChangedCallback(fn func()) {
	if rt == nil {
		return
	}
	rt.catalog.mu.Lock()
	rt.catalog.onCatalogChanged = fn
	rt.catalog.mu.Unlock()
}

func (rt *Runtime) notifyCatalogChanged() {
	if rt == nil || rt.IsClosed() {
		return
	}
	rt.catalog.version.Add(1)
	rt.catalog.mu.RLock()
	onChanged := rt.catalog.onCatalogChanged
	rt.catalog.mu.RUnlock()
	if onChanged != nil && !rt.IsClosed() {
		onChanged()
	}
}

// CatalogSnapshot 读取宿主当前已校验的不可变插件目录快照（绝不触发磁盘扫描或拉起进程）。
func (rt *Runtime) CatalogSnapshot() []PluginEntry {
	if rt == nil || rt.host == nil {
		return nil
	}
	cat := rt.host.List()
	if len(cat.Plugins) == 0 {
		return nil
	}
	out := make([]PluginEntry, 0, len(cat.Plugins))
	var conflictsByPlugin map[string][]PluginServiceConflict
	if rt.svcReg != nil {
		if rawConflicts := rt.svcReg.Conflicts(); len(rawConflicts) > 0 {
			conflictsByPlugin = make(map[string][]PluginServiceConflict)
			for _, c := range rawConflicts {
				for _, pid := range c.Claimants {
					others := make([]string, 0, len(c.Claimants)-1)
					for _, other := range c.Claimants {
						if other != pid {
							others = append(others, other)
						}
					}
					conflictsByPlugin[pid] = append(conflictsByPlugin[pid], PluginServiceConflict{
						Service:        c.Service,
						WinnerPluginID: c.WinnerPluginID,
						IsWinner:       pid == c.WinnerPluginID,
						Others:         others,
					})
				}
			}
		}
	}
	rt.catalog.mu.RLock()
	enabledOrder := make(map[string]uint64, len(rt.catalog.enabledOrder))
	for k, v := range rt.catalog.enabledOrder {
		enabledOrder[k] = v
	}
	rt.catalog.mu.RUnlock()
	for _, p := range cat.Plugins {
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = p.ID
		}
		status, reason := mapExternalStatus(p)
		caps := make([]string, 0, len(p.Capabilities))
		for _, g := range p.Capabilities {
			if s := strings.TrimSpace(string(g.Name)); s != "" {
				caps = append(caps, s)
			}
		}
		obsScope, _ := pluginapi.ResolveSessionObserve(p.Capabilities)
		out = append(out, PluginEntry{
			ID:               p.ID,
			Name:             name,
			Description:      p.Description,
			Category:         p.Category,
			Icon:             p.Icon,
			Version:          p.Version,
			Generation:       p.Generation,
			Origin:           string(p.Origin),
			Runtime:          string(p.Runtime),
			Dir:              p.Dir,
			Shadows:          append([]string(nil), p.Shadows...),
			DesiredEnabled:   p.DesiredEnabled,
			Phase:            mapExternalPhase(p, status),
			Status:           status,
			Reason:           reason,
			ToolCount:        len(p.Tools),
			Capabilities:     caps,
			HasSettings:      p.HasSettings,
			CanDisable:       true,
			ObserveAll:       obsScope == pluginapi.SessionObserveAll,
			EnabledOrder:     enabledOrder[p.ID],
			Roles:            cloneRuntimeRoleDecls(p.Roles),
			UISlots:          append([]pluginapi.UISlotDecl(nil), p.UISlots...),
			AssistantPolicy:  cloneAssistantPolicy(p.AssistantPolicy),
			ServiceConflicts: conflictsByPlugin[p.ID],
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneAssistantPolicy(p *pluginapi.AssistantPolicy) *pluginapi.AssistantPolicy {
	if p == nil {
		return nil
	}
	return &pluginapi.AssistantPolicy{DenyBuiltinTools: append([]string(nil), p.DenyBuiltinTools...)}
}

func cloneRuntimeRoleDecls(roles []pluginapi.RoleDecl) []pluginapi.RoleDecl {
	if len(roles) == 0 {
		return nil
	}
	out := make([]pluginapi.RoleDecl, len(roles))
	for i, r := range roles {
		cp := r
		if r.AllowTools != nil {
			allow := make([]string, len(*r.AllowTools))
			copy(allow, *r.AllowTools)
			cp.AllowTools = &allow
		}
		cp.DenyTools = append([]string(nil), r.DenyTools...)
		cp.Interactions = append([]string(nil), r.Interactions...)
		out[i] = cp
	}
	return out
}

func mapExternalStatus(p pluginhost.PluginEntry) (status, reason string) {
	if p.UserDisabled {
		return "disabled", ""
	}
	reason = formatExternalReason(p)
	if p.Status == pluginhost.StatusEnabled {
		return "enabled", reason
	}
	if strings.TrimSpace(string(p.DisabledCode)) != "" {
		return "unavailable", reason
	}
	return "disabled", reason
}

func formatExternalReason(p pluginhost.PluginEntry) string {
	code := strings.TrimSpace(string(p.DisabledCode))
	detail := strings.TrimSpace(p.DisabledReason)
	switch {
	case code != "" && detail != "":
		if strings.HasPrefix(detail, code+":") {
			return detail
		}
		return code + ": " + detail
	case code != "":
		return code
	default:
		return detail
	}
}

func mapExternalPhase(p pluginhost.PluginEntry, status string) string {
	if phase := strings.TrimSpace(string(p.Phase)); phase != "" {
		return phase
	}
	if p.UserDisabled {
		return string(pluginhost.PhaseStopped)
	}
	if status == "unavailable" {
		if p.DisabledCode == pluginapi.CodeDependencyMissing {
			return string(pluginhost.PhaseDegraded)
		}
		return string(pluginhost.PhaseFaulted)
	}
	return string(pluginhost.PhaseStopped)
}

// PublishLifecycle 将类型化生命周期事件经校验与默认值补全后有界异步转发至宿主 Host.EmitHook。
// 绝不阻塞调用方，且绝不向实时运行态通道镜像双投递；当 baseCtx 为 nil 时改为同步投递。
func (rt *Runtime) PublishLifecycle(ctx context.Context, ev pluginapi.HookEvent) {
	if rt == nil || rt.host == nil || rt.lifecycle.closing.Load() {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if rt.IsClosed() {
		return
	}
	ev.Name = pluginapi.EventHook(strings.TrimSpace(string(ev.Name)))
	ev.SessionID = strings.TrimSpace(ev.SessionID)
	if !pluginapi.ValidEventHook(ev.Name) || ev.SessionID == "" {
		return
	}
	ev.EventID = strings.TrimSpace(ev.EventID)
	if ev.EventID == "" {
		ev.EventID = fmt.Sprintf("rt-%d", rt.lifecycle.hookSeq.Add(1))
	}
	ev.TurnID = strings.TrimSpace(ev.TurnID)
	ev.Outcome = pluginapi.HookOutcome(strings.TrimSpace(string(ev.Outcome)))
	switch ev.Name {
	case pluginapi.EventTurnStarted:
		if ev.TurnID == "" {
			ev.TurnID = "turn-" + ev.EventID
		}
	case pluginapi.EventTurnFinished:
		if ev.TurnID == "" {
			ev.TurnID = "turn-" + ev.EventID
		}
		if ev.Outcome == "" {
			ev.Outcome = pluginapi.OutcomeCompleted
		}
	}
	if err := ev.Validate(); err != nil {
		return
	}
	item := queuedHookEvent{ev: ev}
	if ev.Name == pluginapi.EventSessionDeleted {
		snap := rt.popDeletedSessionSnapshot(ev.SessionID)
		owner := snap.owner
		if owner == "" {
			owner = rt.cachedTrustedOwner(ev.SessionID)
		}
		if len(item.ev.Payload) == 0 && snap.cwd != "" {
			if raw, err := json.Marshal(pluginapi.SessionPathPayload{CWD: snap.cwd}); err == nil {
				item.ev.Payload = raw
			}
		}
		item.trustedOwner = owner
		item.wakeTargets = rt.resolveWakeTargets(item.ev, owner, snap.wakeCreator)
		item.ownerResolved = true
		rt.clearSessionEventCaches(ev.SessionID)
		if rt.liveHub != nil {
			rt.liveHub.DeleteSession(ev.SessionID)
		}
	}
	rt.enqueueOrEmitHook(ctx, item)
}

// PublishSessionDeleted 使用删库提交前捕获的可信归属与路径快照发布 session.deleted 生命周期事件，
// 确保删库后的异步事件授权与唤醒无需回查已删除记录或猜测归属。
func (rt *Runtime) PublishSessionDeleted(ctx context.Context, snap DeletedSessionSnapshot) {
	if rt == nil || rt.host == nil || rt.lifecycle.closing.Load() {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if rt.IsClosed() {
		return
	}
	sid := strings.TrimSpace(snap.SessionID)
	if sid == "" {
		return
	}
	cached := rt.popDeletedSessionSnapshot(sid)
	owner := strings.TrimSpace(snap.Owner)
	if owner == "" {
		owner = cached.owner
	}
	if owner == "" {
		owner = rt.cachedTrustedOwner(sid)
	}
	cwd := strings.TrimSpace(snap.CWD)
	if cwd == "" {
		cwd = cached.cwd
	}
	var payload json.RawMessage
	if cwd != "" {
		if raw, err := json.Marshal(pluginapi.SessionPathPayload{CWD: cwd}); err == nil {
			payload = raw
		}
	}
	ev := pluginapi.HookEvent{
		Name:      pluginapi.EventSessionDeleted,
		EventID:   fmt.Sprintf("rt-%d", rt.lifecycle.hookSeq.Add(1)),
		SessionID: sid,
		Payload:   payload,
	}
	if err := ev.Validate(); err != nil {
		return
	}
	item := queuedHookEvent{
		ev:            ev,
		trustedOwner:  owner,
		wakeTargets:   rt.resolveWakeTargets(ev, owner, cached.wakeCreator),
		ownerResolved: true,
	}
	rt.clearSessionEventCaches(sid)
	if rt.liveHub != nil {
		rt.liveHub.DeleteSession(sid)
	}
	rt.enqueueOrEmitHook(ctx, item)
}

func (rt *Runtime) enqueueOrEmitHook(ctx context.Context, item queuedHookEvent) {
	if rt.lifecycle.baseCtx == nil {
		if !item.ownerResolved {
			item.trustedOwner = rt.lookupTrustedSessionOwner(ctx, item.ev.SessionID)
			item.wakeTargets = rt.resolveWakeTargets(item.ev, item.trustedOwner, "")
		}
		rt.host.EmitHook(item.ev, item.trustedOwner, item.wakeTargets)
		return
	}
	rt.ensureHookWorker()
	if rt.lifecycle.hookCh == nil {
		return
	}
	select {
	case <-rt.lifecycle.baseCtx.Done():
		return
	case rt.lifecycle.hookCh <- item:
	default:
		// 转发队列已满时按有界策略丢弃，绝不阻塞 UI 线程或事件广播者。
	}
}

// DeliverRecoveredTurn 在启动期向所有对该会话具备读取授权的 turn.recovered 回调订阅者可靠定向投递崩溃恢复记录。
// 使用稳定的 sessionID + turnID 业务幂等键并在进程内记录已确认目标，仅当全部授权目标均确认后才返回 true 以便清库。
func (rt *Runtime) DeliverRecoveredTurn(
	ctx context.Context,
	sessionID, turnID string,
	payload pluginapi.TurnRecoveredPayload,
) bool {
	if rt == nil || rt.host == nil || rt.lifecycle.closing.Load() {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(turnID)
	if sid == "" || tid == "" {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	trustedOwner := rt.lookupTrustedSessionOwner(ctx, sid)
	subs := rt.host.EnabledCallbackSubscribers(pluginapi.CallbackTurnRecovered, trustedOwner)
	if len(subs) == 0 {
		return true
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	cb := pluginapi.HostCallbackRequest{
		Name:      pluginapi.CallbackTurnRecovered,
		EventID:   boundedCallbackEventID("turn.recovered", sid, tid),
		SessionID: sid,
		TurnID:    tid,
		Payload:   raw,
	}
	if err := cb.Validate(); err != nil {
		return false
	}
	allOK := true
	for _, pid := range subs {
		ackKey := sid + "\x00" + tid + "\x00" + pid
		if _, alreadyAcked := rt.sessions.recoveredTurnAcks.Load(ackKey); alreadyAcked {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := rt.host.DeliverCallback(callCtx, pid, cb)
		cancel()
		if err != nil {
			allOK = false
			continue
		}
		rt.sessions.recoveredTurnAcks.Store(ackKey, struct{}{})
	}
	if allOK {
		for _, pid := range subs {
			rt.sessions.recoveredTurnAcks.Delete(sid + "\x00" + tid + "\x00" + pid)
		}
	}
	return allOK
}

func (rt *Runtime) ensureHookWorker() {
	rt.lifecycle.hookOnce.Do(func() {
		rt.lifecycle.mu.Lock()
		if rt.lifecycle.closing.Load() || rt.IsClosed() {
			rt.lifecycle.mu.Unlock()
			return
		}
		ch := make(chan queuedHookEvent, hookForwardQueueSize)
		rt.lifecycle.hookCh = ch
		rt.lifecycle.hookWG.Add(1)
		rt.lifecycle.mu.Unlock()
		go func() {
			defer rt.lifecycle.hookWG.Done()
			for {
				select {
				case <-rt.lifecycle.baseCtx.Done():
					return
				case item := <-ch:
					if rt.lifecycle.baseCtx.Err() != nil || rt.lifecycle.closing.Load() {
						return
					}
					if !item.ownerResolved {
						item.trustedOwner = rt.lookupTrustedSessionOwner(rt.lifecycle.baseCtx, item.ev.SessionID)
						item.wakeTargets = rt.resolveWakeTargets(item.ev, item.trustedOwner, "")
					}
					rt.host.EmitHook(item.ev, item.trustedOwner, item.wakeTargets)
				}
			}
		}()
	})
}
