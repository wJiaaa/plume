// lease.go 实现按 (pluginID, instanceGen) 绑定的运行实例级租约 PluginLease 与封装租约表 leaseTable，
// 负责在实例停止时按登记逆序锁外幂等撤销运行期动态资源，同时严守静态 Manifest 声明与持久化授权不被误清。
package pluginruntime

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const maxRevokedLeasesPerPlugin = 512

// LeaseKey 是单次插件运行实例租约的唯一键（插件 ID + 单调数值代际）。
type LeaseKey struct {
	PluginID    string
	InstanceGen uint64
}

type leaseCleanupEntry struct {
	name    string
	cleanup func()
}

// PluginLease 绑定单个运行实例代际的动态资源撤销列表，实例停止时按登记逆序在锁外幂等执行。
type PluginLease struct {
	key LeaseKey

	mu      sync.Mutex
	revoked bool
	entries []leaseCleanupEntry
}

// NewPluginLease 创建绑定指定插件与单调运行实例代际的空租约。
func NewPluginLease(pluginID string, instanceGen uint64) *PluginLease {
	return &PluginLease{
		key: LeaseKey{
			PluginID:    strings.TrimSpace(pluginID),
			InstanceGen: instanceGen,
		},
	}
}

// Key 返回该租约唯一对应的插件标识与运行实例代际。
func (l *PluginLease) Key() LeaseKey {
	if l == nil {
		return LeaseKey{}
	}
	return l.key
}

// Register 向租约追加一条实例级动态资源清理闭包；若租约已撤销或闭包为空则返回 false。
func (l *PluginLease) Register(name string, cleanup func()) bool {
	if l == nil || cleanup == nil {
		return false
	}
	label := strings.TrimSpace(name)
	if label == "" {
		label = "cleanup"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.revoked {
		return false
	}
	l.entries = append(l.entries, leaseCleanupEntry{name: label, cleanup: cleanup})
	return true
}

func (l *PluginLease) registerUnique(name string, cleanup func()) bool {
	if l == nil || cleanup == nil {
		return false
	}
	label := strings.TrimSpace(name)
	if label == "" {
		return l.Register(name, cleanup)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.revoked {
		return false
	}
	for i := range l.entries {
		if l.entries[i].name == label {
			l.entries[i].cleanup = cleanup
			return true
		}
	}
	l.entries = append(l.entries, leaseCleanupEntry{name: label, cleanup: cleanup})
	return true
}

// Revoke 标记租约失效并在锁外按登记逆序幂等执行全部清理闭包，返回实际执行的清理项数量。
func (l *PluginLease) Revoke() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	if l.revoked {
		l.mu.Unlock()
		return 0
	}
	l.revoked = true
	entries := l.entries
	l.entries = nil
	l.mu.Unlock()

	// 因为清理闭包可能反向读取或修改 Runtime/宿主状态，所以必须在释放租约锁后按登记逆序执行。
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].cleanup != nil {
			entries[i].cleanup()
		}
	}
	return len(entries)
}

// Revoked 报告该租约是否已完成撤销。
func (l *PluginLease) Revoked() bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revoked
}

// leaseTable 封装按 (pluginID, instanceGen) 索引的活跃运行实例租约表、已撤销代际有界记录及专属互斥锁。
type leaseTable struct {
	mu      sync.Mutex
	leases  map[LeaseKey]*PluginLease
	revoked map[string]map[uint64]struct{}
}

func (t *leaseTable) acquire(pluginID string, instanceGen uint64) (*PluginLease, bool) {
	key := LeaseKey{PluginID: pluginID, InstanceGen: instanceGen}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.isRevokedLocked(pluginID, instanceGen) {
		return nil, false
	}
	if t.leases == nil {
		t.leases = make(map[LeaseKey]*PluginLease)
	}
	lease := t.leases[key]
	if lease == nil {
		lease = NewPluginLease(pluginID, instanceGen)
		t.leases[key] = lease
	}
	return lease, true
}

func (t *leaseTable) isRevoked(pluginID string, instanceGen uint64) bool {
	if instanceGen == 0 {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.isRevokedLocked(pid, instanceGen)
}

func (t *leaseTable) isRevokedLocked(pluginID string, instanceGen uint64) bool {
	if gens := t.revoked[pluginID]; gens != nil {
		_, revoked := gens[instanceGen]
		return revoked
	}
	return false
}

// lockIfActive 在 instanceGen > 0 时持锁校验该实例代际尚未撤销，并返回对应的解锁函数供调用方在提交完成后释放。
func (t *leaseTable) lockIfActive(pluginID string, instanceGen uint64) (unlock func(), active bool) {
	if instanceGen == 0 {
		return func() {}, true
	}
	t.mu.Lock()
	if t.isRevokedLocked(pluginID, instanceGen) {
		t.mu.Unlock()
		return nil, false
	}
	return t.mu.Unlock, true
}

func (t *leaseTable) markRevokedLocked(pluginID string, instanceGen uint64) (alreadyRevoked bool) {
	if t.revoked == nil {
		t.revoked = make(map[string]map[uint64]struct{})
	}
	gens := t.revoked[pluginID]
	if gens == nil {
		gens = make(map[uint64]struct{})
		t.revoked[pluginID] = gens
	}
	if _, exists := gens[instanceGen]; exists {
		return true
	}
	if len(gens) >= maxRevokedLeasesPerPlugin {
		// 仅淘汰最老的一半已停止代际，保留近期代际防止迟到回调重入。
		sorted := make([]uint64, 0, len(gens))
		for g := range gens {
			sorted = append(sorted, g)
		}
		slices.Sort(sorted)
		for _, oldGen := range sorted[:len(sorted)/2] {
			delete(gens, oldGen)
		}
	}
	gens[instanceGen] = struct{}{}
	return false
}

func (t *leaseTable) takeForStop(pluginID string, instanceGen uint64) (lease *PluginLease, alreadyRevoked bool) {
	key := LeaseKey{PluginID: pluginID, InstanceGen: instanceGen}
	t.mu.Lock()
	alreadyRevoked = t.markRevokedLocked(pluginID, instanceGen)
	lease = t.leases[key]
	delete(t.leases, key)
	t.mu.Unlock()
	return lease, alreadyRevoked
}

func (t *leaseTable) closeAll() {
	t.mu.Lock()
	remaining := make([]*PluginLease, 0, len(t.leases))
	for key, lease := range t.leases {
		t.markRevokedLocked(key.PluginID, key.InstanceGen)
		if lease != nil {
			remaining = append(remaining, lease)
		}
		delete(t.leases, key)
	}
	t.mu.Unlock()

	for _, lease := range remaining {
		lease.Revoke()
	}
}

// SetOnInstanceStoppedCallback 注册插件运行实例停止（空闲退出、崩溃或热换代）时的单调数值代际回调。
func (rt *Runtime) SetOnInstanceStoppedCallback(fn func(pluginID string, instanceGen uint64)) {
	if rt == nil {
		return
	}
	rt.lifecycle.mu.Lock()
	rt.lifecycle.onInstanceStopped = fn
	rt.lifecycle.mu.Unlock()
}

// ParseInstanceGenTag 严格解析宿主实例代际标签（"inst:<pluginID>:<gen>"），拒绝跨插件标签与零代际。
func ParseInstanceGenTag(pluginID, tag string) (uint64, bool) {
	pid := strings.TrimSpace(pluginID)
	raw := strings.TrimSpace(tag)
	if pid == "" || raw == "" {
		return 0, false
	}
	prefix := "inst:" + pid + ":"
	if !strings.HasPrefix(raw, prefix) {
		return 0, false
	}
	gen, err := strconv.ParseUint(strings.TrimPrefix(raw, prefix), 10, 64)
	if err != nil || gen == 0 {
		return 0, false
	}
	return gen, true
}

// MatchInstanceGenTag 严格解析并核验事件携带的实例代际标签是否匹配宿主当前活跃运行实例；
// 空标签、格式非法、无活跃运行实例（curGen == 0）或代际不一致一律返回 false。
func (rt *Runtime) MatchInstanceGenTag(pluginID, tag string) (uint64, bool) {
	gen, ok := ParseInstanceGenTag(pluginID, tag)
	if !ok {
		return 0, false
	}
	if rt == nil {
		return gen, true
	}
	curGen := rt.InstanceGen(pluginID)
	if curGen == 0 || gen != curGen {
		return 0, false
	}
	return gen, true
}

// RegisterInstanceCleanup 为指定运行实例代际按非空 name 去重登记动态资源清理闭包（如全局热键、贴图、检视轮询与设备租约）。
// 当 instanceGen == 0 时自动查询宿主当前活跃实例代际；若无活跃代际或目标代际已停止撤销则返回 false 且不悬挂泄漏。
func (rt *Runtime) RegisterInstanceCleanup(pluginID string, instanceGen uint64, name string, cleanup func()) bool {
	if rt == nil || cleanup == nil || rt.IsClosed() {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	if instanceGen == 0 {
		if rt.host == nil {
			return false
		}
		curGen, running := rt.host.InstanceGen(pid)
		if !running || curGen == 0 {
			return false
		}
		instanceGen = curGen
	}
	lease, ok := rt.leases.acquire(pid, instanceGen)
	if !ok {
		return false
	}
	return lease.registerUnique(name, cleanup)
}

func (rt *Runtime) registerLeaseCleanupUnique(pluginID string, instanceGen uint64, name string, cleanup func()) bool {
	if rt == nil || cleanup == nil || instanceGen == 0 || rt.IsClosed() {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	lease, ok := rt.leases.acquire(pid, instanceGen)
	if !ok {
		return false
	}
	return lease.registerUnique(name, cleanup)
}

func (rt *Runtime) isLeaseRevoked(pluginID string, instanceGen uint64) bool {
	if rt == nil {
		return false
	}
	return rt.leases.isRevoked(pluginID, instanceGen)
}

// handleInstanceStopped 响应宿主单调数值代际实例停止通知：
// 在锁外按登记逆序幂等撤销该代际租约中的全部运行期动态资源，绝不误伤更新代际或目录级静态声明。
func (rt *Runtime) handleInstanceStopped(pluginID string, instanceGen uint64) {
	if rt == nil || instanceGen == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}

	lease, alreadyRevoked := rt.leases.takeForStop(pid, instanceGen)
	if alreadyRevoked && lease == nil {
		return
	}

	// 1. 按登记逆序锁外执行租约绑定的运行期动态清理闭包（外部热键/贴图、动态 MCP、MCP 会话桥、tools.sync 还原等）。
	if lease != nil {
		lease.Revoke()
	}

	// 2. 幂等回收未通过显式登记但归属该运行实例的宿主通道动态资源（严守 instanceGen 边界，不触碰更新代际）。
	if rt.procMgr != nil {
		rt.procMgr.CloseInstance(pid, instanceGen)
	}
	if rt.termStreams != nil {
		rt.termStreams.CloseInstance(pid, instanceGen)
	}
	if rt.mcpBridge != nil {
		rt.mcpBridge.CloseInstance(pid, instanceGen)
	}
	rt.clearDynamicMCPForInstance(pid, instanceGen)
	if rt.host != nil && rt.host.UIBatch() != nil {
		rt.host.UIBatch().InvalidatePlugin(pid, fmt.Sprintf("inst:%s:%d", pid, instanceGen))
	}

	// 2b. 推进 agent.Registry 中的插件实例代际，确保旧实例停止/重启后残留的延迟工具引用立即失效。
	rt.toolSync.toolsSyncMu.Lock()
	rt.toolSync.mu.RLock()
	br := rt.toolSync.agentBridge
	rt.toolSync.mu.RUnlock()
	rt.bumpBridgeInstanceGenLocked(br, pid)
	rt.toolSync.toolsSyncMu.Unlock()

	// 3. 最后锁外通知上层壳层实例停止回调。
	rt.lifecycle.mu.RLock()
	onStopped := rt.lifecycle.onInstanceStopped
	rt.lifecycle.mu.RUnlock()
	if onStopped != nil {
		onStopped(pid, instanceGen)
	}
}

func (rt *Runtime) closeAllLeases() {
	if rt == nil {
		return
	}
	rt.leases.closeAll()
}
