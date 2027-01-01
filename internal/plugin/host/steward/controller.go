// 独占 Steward 会话代管并发状态容器：串行化状态跃迁与外部回调派发，支持排他认领、释放与按插件 ID 的 CAS 清理。
package steward

import (
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Controller 维护宿主当前独占的 Steward 会话代管状态与变更通知队列。
// notifyMu 串行化状态变更与回调派发，杜绝并发 Claim/Clear/ClearIfPlugin 回调乱序；
// mu 保护 state 与 onChange，确保只读查询与回调外派发不互相阻塞。
type Controller struct {
	notifyMu sync.Mutex
	mu       sync.RWMutex
	state    pluginapi.StewardControlState
	onChange func(pluginapi.StewardControlState)
}

// New 构造空闲态的 Steward 状态控制器。
func New() *Controller {
	return &Controller{}
}

// NewActiveState 构造激活态的独占 Steward 快照，并统一补齐显示名回退；权限完全遵循当前 Plume 原本配置。
func NewActiveState(
	pluginID, displayName string,
	observe pluginapi.StewardObserveScope,
	startedAtUnix int64,
) pluginapi.StewardControlState {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = pluginID
	}
	return pluginapi.StewardControlState{
		Active:         true,
		PluginID:       pluginID,
		DisplayName:    name,
		ObserveScope:   observe,
		ManageScope:    pluginapi.StewardManageSessions,
		StartedAtUnix:  startedAtUnix,
		ForbidAlwaysOK: false,
	}
}

// State 返回当前代管状态快照（线程安全）。
func (c *Controller) State() pluginapi.StewardControlState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// SetCallback 注册代管状态变更回调；回调始终在释放内部读写锁后按串行顺序触发。
func (c *Controller) SetCallback(fn func(pluginapi.StewardControlState)) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

// Set 将状态更新为 next；若状态发生变化且已注册回调，则在锁外串行触发通知。
func (c *Controller) Set(next pluginapi.StewardControlState) pluginapi.StewardControlState {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	c.mu.Lock()
	changed := c.state != next
	c.state = next
	cb := c.onChange
	c.mu.Unlock()

	if changed && cb != nil {
		cb(next)
	}
	return next
}

// Claim 在串行化通知锁内执行排他认领流程。
// 调用方可在 fn 内持有外部目录锁完成边界校验，并在释放外部锁前调用 commit(next) 原子提交状态；
// fn 返回 nil（即已释放外部锁）后，Claim 再按严格顺序触发变更回调，避免回调重入外部锁引发死锁。
func (c *Controller) Claim(
	fn func(commit func(pluginapi.StewardControlState)) error,
) (pluginapi.StewardControlState, error) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	var (
		committed bool
		changed   bool
		nextState pluginapi.StewardControlState
		cb        func(pluginapi.StewardControlState)
	)
	commit := func(next pluginapi.StewardControlState) {
		c.mu.Lock()
		changed = c.state != next
		c.state = next
		nextState = next
		cb = c.onChange
		committed = true
		c.mu.Unlock()
	}
	if err := fn(commit); err != nil {
		return pluginapi.StewardControlState{}, err
	}
	if !committed {
		return c.State(), nil
	}
	if changed && cb != nil {
		cb(nextState)
	}
	return nextState, nil
}

// Clear 立即清零当前代管状态；若此前处于激活态则触发一次停用回调。
func (c *Controller) Clear() pluginapi.StewardControlState {
	return c.Set(pluginapi.StewardControlState{})
}

// ClearIfPlugin 仅当当前代管插件恰好为 pluginID 时原子清零状态并触发停用回调，
// 防止并发刷新/停用误清已经切换上的新代管插件。
func (c *Controller) ClearIfPlugin(pluginID string) bool {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	c.mu.Lock()
	if !c.state.Active || c.state.PluginID != pluginID {
		c.mu.Unlock()
		return false
	}
	c.state = pluginapi.StewardControlState{}
	cb := c.onChange
	c.mu.Unlock()

	if cb != nil {
		cb(pluginapi.StewardControlState{})
	}
	return true
}
