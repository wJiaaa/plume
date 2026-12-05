// Package builtin 负责进程内原生内置插件的宿主能力门面、外部微内核事件/目录桥接与生命周期装配。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 plume/internal/plugin/host 或 pkg/pluginsdk。
// host_ctx.go 实现面向内置插件的 HostContext 宿主能力门面与隔离偏好存储。
package builtin

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/session"
)

var _ stateplugins.HostContext = (*HostContext)(nil)

type runtimeSync struct {
	prefsMu         sync.Mutex
	registeredHooks map[string]struct{}
	hooksMu         sync.Mutex
}

func (s *runtimeSync) markHookRegistered(pluginID, hookName string) bool {
	if s == nil || strings.TrimSpace(hookName) == "" {
		return true
	}
	key := strings.TrimSpace(pluginID) + "\x00" + strings.TrimSpace(hookName)
	s.hooksMu.Lock()
	defer s.hooksMu.Unlock()
	if s.registeredHooks == nil {
		s.registeredHooks = map[string]struct{}{}
	}
	if _, exists := s.registeredHooks[key]; exists {
		return false
	}
	s.registeredHooks[key] = struct{}{}
	return true
}

// HostContext 为单个内置插件提供最小宿主能力门面，内部封装 *state.App 而不向 state/plugins 泄漏。
type HostContext struct {
	app      *state.App
	reg      *stateplugins.Registry
	pluginID string
	ctx      context.Context
	syncer   *runtimeSync
}

// NewHostContext 构造绑定指定应用实例、注册表与插件 ID 的宿主上下文。
func NewHostContext(a *state.App, reg *stateplugins.Registry, pluginID string) *HostContext {
	return newHostContextWithSync(a, reg, pluginID, &runtimeSync{})
}

func newHostContextWithSync(a *state.App, reg *stateplugins.Registry, pluginID string, syncer *runtimeSync) *HostContext {
	var base context.Context
	if a != nil {
		base = a.LifeCtx
	}
	if base == nil {
		base = context.Background()
	}
	if syncer == nil {
		syncer = &runtimeSync{}
	}
	return &HostContext{
		app:      a,
		reg:      reg,
		pluginID: pluginID,
		ctx:      base,
		syncer:   syncer,
	}
}

func (h *HostContext) registry() *stateplugins.Registry {
	if h == nil {
		return nil
	}
	if h.reg != nil {
		return h.reg
	}
	if h.app != nil {
		return h.app.AgentRuntime.Plugins
	}
	return nil
}

// Context 返回绑定宿主生命周期的上下文，应用退出时自动取消。
func (h *HostContext) Context() context.Context {
	if h != nil && h.ctx != nil {
		return h.ctx
	}
	return context.Background()
}

// PluginID 返回当前宿主上下文所属内置插件的唯一标识。
func (h *HostContext) PluginID() string {
	if h == nil {
		return ""
	}
	return h.pluginID
}

// DataDir 返回 Plume 应用数据根目录路径。
func (h *HostContext) DataDir() string {
	if h == nil || h.app == nil {
		return ""
	}
	return h.app.DataDir
}

// Store 返回会话持久化 SQLite 存储句柄（只读/测试空态下可能为 nil）。
func (h *HostContext) Store() *session.Store {
	if h == nil || h.app == nil {
		return nil
	}
	return h.app.Store
}

// AgentRegistry 返回核心 Agent 工具与钩子注册表（未初始化时为 nil）。
func (h *HostContext) AgentRegistry() *agent.Registry {
	if h == nil || h.app == nil || h.app.Agent == nil {
		return nil
	}
	return h.app.Agent.Registry()
}

// Prefs 返回绑定当前插件 ID 的隔离偏好读写句柄，保存后自动触发异步持久化落盘。
func (h *HostContext) Prefs() stateplugins.PluginPrefStore {
	if h == nil {
		return &pluginPrefStore{}
	}
	return &pluginPrefStore{
		app:      h.app,
		pluginID: h.pluginID,
		syncer:   h.syncer,
	}
}

// IsPluginEnabled 查询指定内置插件当前是否处于启用状态。
func (h *HostContext) IsPluginEnabled(id string) bool {
	return h.registry().IsEnabled(id)
}

// Dispatch 将回调安全投递至 UI 主线程执行；无主窗口更新器（如无头单测）时同步执行。
func (h *HostContext) Dispatch(fn func()) {
	if fn == nil {
		return
	}
	if h != nil && h.app != nil && h.app.Update != nil {
		h.app.Update(fn)
		return
	}
	fn()
}

// OpenSession 请求宿主按指定目标载体打开目标会话。
func (h *HostContext) OpenSession(sessionID string, opts stateplugins.OpenSessionOptions) {
	if h == nil || h.app == nil {
		return
	}
	a := h.app
	h.Dispatch(func() {
		if opts.Target == stateplugins.OpenTargetWindow && a.Bus.OpenSessionWindow != nil {
			a.Bus.OpenSessionWindow(sessionID)
			return
		}
		if a.Bus.OpenSession != nil {
			a.Bus.OpenSession(sessionID)
		}
	})
}

// EmitEvent 向全量已启用插件订阅者及外部桥接通道广播只读会话事件。
func (h *HostContext) EmitEvent(ev stateplugins.SessionEvent) {
	h.registry().PublishEvent(ev)
}

// PublishEvent 是 EmitEvent 的语义化别名，方便宿主与内置插件统一发布生命周期事件。
func (h *HostContext) PublishEvent(ev stateplugins.SessionEvent) {
	h.EmitEvent(ev)
}

// Subscribe 注册只读会话事件监听器并返回幂等退订函数。
func (h *HostContext) Subscribe(fn func(stateplugins.SessionEvent)) func() {
	return h.registry().Subscribe(fn)
}

// NotifyToast 在主窗口或当前聚焦子窗口弹出轻量通知提示。
func (h *HostContext) NotifyToast(text string, isError bool) {
	if h == nil || h.app == nil || strings.TrimSpace(text) == "" {
		return
	}
	a := h.app
	toastType := ""
	if isError {
		toastType = "error"
	}
	h.Dispatch(func() {
		a.PushToast(ui.Toast{Title: text, Type: toastType})
	})
}

// RequestRepaint 请求主窗口安排一次轻量重绘。
func (h *HostContext) RequestRepaint() {
	if h == nil || h.app == nil || h.app.Update == nil {
		return
	}
	h.app.Update(func() {})
}

// RegisterAgentTool 以当前插件命名空间向核心 Agent 注册表动态注册工具。
func (h *HostContext) RegisterAgentTool(t agent.Tool) {
	if t == nil {
		return
	}
	if reg := h.AgentRegistry(); reg != nil {
		reg.RegisterPluginTool(h.pluginID, t)
	}
}

// RegisterAgentHook 以当前插件命名空间向核心 Agent 注册表动态注册循环钩子（具名钩子按插件去重防热启停重复叠加）。
func (h *HostContext) RegisterAgentHook(hook agent.Hook) {
	reg := h.AgentRegistry()
	if reg == nil {
		return
	}
	if !h.syncer.markHookRegistered(h.pluginID, hook.Name) {
		return
	}
	reg.RegisterPluginHook(h.pluginID, hook)
}

type pluginPrefStore struct {
	app      *state.App
	pluginID string
	syncer   *runtimeSync
}

func (s *pluginPrefStore) Load(dst any) error {
	if s == nil || s.app == nil {
		return errors.New("builtin: app unavailable")
	}
	if s.syncer != nil {
		s.syncer.prefsMu.Lock()
		defer s.syncer.prefsMu.Unlock()
	}
	return s.app.Prefs.LoadPluginSettings(s.pluginID, dst)
}

func (s *pluginPrefStore) Save(src any) error {
	if s == nil || s.app == nil {
		return errors.New("builtin: app unavailable")
	}
	if s.syncer != nil {
		s.syncer.prefsMu.Lock()
		defer s.syncer.prefsMu.Unlock()
	}
	if err := s.app.Prefs.SavePluginSettings(s.pluginID, src); err != nil {
		return err
	}
	s.app.SavePreferences()
	return nil
}
