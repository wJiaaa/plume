// register.go 负责内置插件注册表初始化、持久化启停态加载、Agent 工具/钩子同步、运行期热切换与退出清理。
package builtin

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"plume/internal/app/shell/builtin/splitview"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	pluginruntime "plume/internal/plugin/runtime"
)

var (
	syncersMu sync.Mutex
	syncers   = map[*stateplugins.Registry]*runtimeSync{}
)

func syncerFor(reg *stateplugins.Registry) *runtimeSync {
	if reg == nil {
		return &runtimeSync{}
	}
	syncersMu.Lock()
	defer syncersMu.Unlock()
	if s, ok := syncers[reg]; ok && s != nil {
		return s
	}
	s := &runtimeSync{}
	syncers[reg] = s
	return s
}

func forgetSyncer(reg *stateplugins.Registry) {
	if reg == nil {
		return
	}
	syncersMu.Lock()
	delete(syncers, reg)
	syncersMu.Unlock()
}

// defaultBuiltinPlugins 返回随桌面端启动自动注册的进程内原生内置插件清单。
// M1 默认挂入 plume.split-view，后续 M2（多会话协作）与 M3（定时任务）在此依次扩展。
func defaultBuiltinPlugins(a *state.App) []stateplugins.BuiltinPlugin {
	return []stateplugins.BuiltinPlugin{
		splitview.New(a),
	}
}

// Init 初始化应用内置插件注册表、接入外部插件微内核并激活全部已启用的内置插件。
func Init(a *state.App, rt *pluginruntime.Runtime) error {
	return InitWithPlugins(a, rt, defaultBuiltinPlugins(a)...)
}

// InitWithPlugins 使用显式内置插件列表完成完整装配（供生产启动与自动化测试共用）。
func InitWithPlugins(a *state.App, rt *pluginruntime.Runtime, list ...stateplugins.BuiltinPlugin) error {
	if a == nil {
		return nil
	}
	reg := stateplugins.NewRegistry()
	a.AgentRuntime.Plugins = reg

	syncer := syncerFor(reg)
	var persistReady atomic.Bool

	AttachExternalRuntime(reg, rt)
	attachStateSync(a, reg, &persistReady, syncer)
	a.AgentRuntime.PluginToggleFn = func(pluginID string, enabled bool) error {
		return SetPluginEnabled(a, pluginID, enabled)
	}

	var errs []error
	registered := make([]stateplugins.BuiltinPlugin, 0, len(list))
	for _, p := range list {
		if err := reg.Register(p); err != nil {
			errs = append(errs, err)
			continue
		}
		registered = append(registered, p)
	}

	reg.ConfigureEnabled(func(id string, defaultEnabled bool) bool {
		return a.Prefs.PluginEnabled(id, defaultEnabled)
	})

	syncAgentContributions(a, reg, registered, syncer)

	if actErr := reg.ActivateAll(func(pluginID string) stateplugins.HostContext {
		return newHostContextWithSync(a, reg, pluginID, syncer)
	}); actErr != nil {
		errs = append(errs, actErr)
	}

	// 启动阶段完成激活后再开启偏好自动持久化，避免每次冷启动无改动覆盖 preferences.json。
	persistReady.Store(true)
	return errors.Join(errs...)
}

func syncAgentContributions(a *state.App, reg *stateplugins.Registry, list []stateplugins.BuiltinPlugin, syncer *runtimeSync) {
	if a == nil || a.Agent == nil || a.Agent.Registry() == nil {
		return
	}
	agentReg := a.Agent.Registry()
	for _, p := range list {
		if p == nil {
			continue
		}
		id := p.Manifest().ID
		if ac, ok := p.(stateplugins.AgentContributor); ok {
			for _, tool := range ac.AgentTools() {
				agentReg.RegisterPluginTool(id, tool)
			}
			for _, hook := range ac.AgentHooks() {
				if syncer.markHookRegistered(id, hook.Name) {
					agentReg.RegisterPluginHook(id, hook)
				}
			}
		}
		agentReg.SetPluginEnabled(id, reg.IsEnabled(id))
	}
	a.Agent.SetSessionToolFilter(reg.SessionToolFilter())
}

// SetPluginEnabled 在运行期带完整宿主上下文热启用或热停用指定内置插件。
func SetPluginEnabled(a *state.App, pluginID string, enabled bool) error {
	if a == nil || a.AgentRuntime.Plugins == nil {
		return stateplugins.ErrPluginNotFound
	}
	reg := a.AgentRuntime.Plugins
	syncer := syncerFor(reg)
	return reg.SetEnabled(pluginID, enabled, func(id string) stateplugins.HostContext {
		return newHostContextWithSync(a, reg, id, syncer)
	})
}

// WirePluginBus 预留给 M1/M3 将内置插件协同回调挂入 state.Bus，并确保设置页热启停槽已就绪。
func WirePluginBus(a *state.App) {
	if a == nil {
		return
	}
	if a.AgentRuntime.PluginToggleFn == nil && a.AgentRuntime.Plugins != nil {
		a.AgentRuntime.PluginToggleFn = func(pluginID string, enabled bool) error {
			return SetPluginEnabled(a, pluginID, enabled)
		}
	}
}

// Shutdown 在应用退出时按注册逆序停用全部已激活内置插件，并解绑外部事件桥接与同步状态。
func Shutdown(ctx context.Context, a *state.App) error {
	if a == nil || a.AgentRuntime.Plugins == nil {
		return nil
	}
	reg := a.AgentRuntime.Plugins
	reg.SetExternalEventHook(nil)
	err := reg.ShutdownAll(ctx)
	forgetSyncer(reg)
	return err
}
