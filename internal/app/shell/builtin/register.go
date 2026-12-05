// register.go 负责内置插件注册表初始化、持久化启停态加载、Agent 工具/钩子同步、运行期热切换与退出清理。
package builtin

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	collabreview "plume/internal/app/shell/builtin/collab/review"
	collabsessions "plume/internal/app/shell/builtin/collab/sessions"
	collabsidechat "plume/internal/app/shell/builtin/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/builtin/collab/spawnsession"
	collabsubagents "plume/internal/app/shell/builtin/collab/subagents"
	"plume/internal/app/shell/builtin/ops/dailyquote"
	opsimage "plume/internal/app/shell/builtin/ops/image"
	opsnativeui "plume/internal/app/shell/builtin/ops/nativeui"
	"plume/internal/app/shell/builtin/ops/screenshot"
	opsssh "plume/internal/app/shell/builtin/ops/ssh"
	opsusage "plume/internal/app/shell/builtin/ops/usage"
	"plume/internal/app/shell/builtin/scheduled"
	"plume/internal/app/shell/builtin/splitview"
	vcspr "plume/internal/app/shell/builtin/vcs/pullrequests"
	vcsworktree "plume/internal/app/shell/builtin/vcs/worktree"
	webbrowser "plume/internal/app/shell/builtin/web/browser"
	webpreview "plume/internal/app/shell/builtin/web/preview"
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
// 包含 Phase 7 协作/分屏/定时任务、Phase 8 工作树/拉取请求与 Phase 9 浏览器/交互网页/SSH/统计/每日一句/生图画廊/全局截屏。
func defaultBuiltinPlugins(a *state.App) []stateplugins.BuiltinPlugin {
	return []stateplugins.BuiltinPlugin{
		splitview.New(a),
		collabsubagents.New(a),
		collabsidechat.New(a),
		collabspawnsession.New(a),
		collabsessions.New(a),
		collabreview.New(a),
		scheduled.New(a),
		vcsworktree.New(a),
		vcspr.New(a),
		opsnativeui.New(a),
		opsssh.New(a),
		opsusage.New(a),
		webbrowser.New(a),
		webpreview.New(a),
		dailyquote.New(a),
		opsimage.New(a),
		screenshot.New(a),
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

	// 先同步各插件初始启用开关与会话工具过滤器，再 ActivateAll，使各插件打开持久化存储与运行时后再注册工具/钩子，
	// 避免 agent.Registry 绑定到 Activate 之前的临时内存实例。
	prepareAgentPluginStates(a, reg, registered)

	if actErr := reg.ActivateAll(func(pluginID string) stateplugins.HostContext {
		return newHostContextWithSync(a, reg, pluginID, syncer)
	}); actErr != nil {
		errs = append(errs, actErr)
	}

	syncAgentContributions(a, reg, registered)
	wireRegisteredPluginBuses(a, reg)

	// 启动阶段完成激活后再开启偏好自动持久化，避免每次冷启动无改动覆盖 preferences.json。
	persistReady.Store(true)
	return errors.Join(errs...)
}

func prepareAgentPluginStates(a *state.App, reg *stateplugins.Registry, list []stateplugins.BuiltinPlugin) {
	if a == nil || a.Agent == nil || a.Agent.Registry() == nil {
		return
	}
	agentReg := a.Agent.Registry()
	for _, p := range list {
		if p == nil {
			continue
		}
		id := p.Manifest().ID
		agentReg.SetPluginEnabled(id, reg.IsEnabled(id))
	}
	a.Agent.SetSessionToolFilter(reg.SessionToolFilter())
}

func syncAgentContributions(a *state.App, reg *stateplugins.Registry, list []stateplugins.BuiltinPlugin) {
	if a == nil || a.Agent == nil || a.Agent.Registry() == nil {
		return
	}
	for _, p := range list {
		syncPluginAgentContribution(a, reg, p)
	}
	a.Agent.SetSessionToolFilter(reg.SessionToolFilter())
}

func syncPluginAgentContribution(a *state.App, reg *stateplugins.Registry, p stateplugins.BuiltinPlugin) {
	if a == nil || a.Agent == nil || a.Agent.Registry() == nil || p == nil {
		return
	}
	agentReg := a.Agent.Registry()
	id := p.Manifest().ID
	if ac, ok := p.(stateplugins.AgentContributor); ok {
		for _, tool := range ac.AgentTools() {
			agentReg.RegisterPluginTool(id, tool)
		}
		for _, hook := range ac.AgentHooks() {
			agentReg.RegisterPluginHook(id, hook)
		}
	}
	agentReg.SetPluginEnabled(id, reg.IsEnabled(id))
}

// SetPluginEnabled 在运行期带完整宿主上下文热启用或热停用指定内置插件。
func SetPluginEnabled(a *state.App, pluginID string, enabled bool) error {
	if a == nil || a.AgentRuntime.Plugins == nil {
		return stateplugins.ErrPluginNotFound
	}
	reg := a.AgentRuntime.Plugins
	syncer := syncerFor(reg)
	if err := reg.SetEnabled(pluginID, enabled, func(id string) stateplugins.HostContext {
		return newHostContextWithSync(a, reg, id, syncer)
	}); err != nil {
		return err
	}
	if enabled {
		if p, ok := reg.Plugin(pluginID); ok {
			syncPluginAgentContribution(a, reg, p)
		}
		wireRegisteredPluginBuses(a, reg)
	}
	return nil
}

// RegisterProtocols 在主窗口创建前注册所有内置插件所需的自定义 WebView 协议（如 plume-local / plume-preview）。
func RegisterProtocols() {
	webbrowser.RegisterProtocol()
	webpreview.RegisterProtocol()
}

// WirePluginBus 将内置插件协同回调挂入 state.Bus，并确保设置页热启停槽与外链分流已就绪。
func WirePluginBus(a *state.App) {
	if a == nil {
		return
	}
	if a.AgentRuntime.PluginToggleFn == nil && a.AgentRuntime.Plugins != nil {
		a.AgentRuntime.PluginToggleFn = func(pluginID string, enabled bool) error {
			return SetPluginEnabled(a, pluginID, enabled)
		}
	}
	wireRegisteredPluginBuses(a, a.AgentRuntime.Plugins)
}

func wireRegisteredPluginBuses(a *state.App, reg *stateplugins.Registry) {
	if a == nil || reg == nil {
		return
	}
	if p, ok := reg.Plugin("plume.browser"); ok {
		if bp, ok := p.(*webbrowser.Plugin); ok {
			bp.WireOpenURL()
		}
	}
	if p, ok := reg.Plugin(vcsworktree.PluginID); ok {
		if wtPlugin, ok := p.(*vcsworktree.Plugin); ok {
			wtPlugin.WireBus(a)
		}
	}
	if p, ok := reg.Plugin("plume.screenshot"); ok && reg.IsEnabled("plume.screenshot") {
		if sp, ok := p.(*screenshot.Plugin); ok {
			a.Bus.OpenGlobalScreenshot = sp.TriggerCapture
		}
	}
	if p, ok := reg.Plugin("plume.native-ui"); ok && reg.IsEnabled("plume.native-ui") {
		if np, ok := p.(*opsnativeui.Plugin); ok {
			a.Bus.RecordNativeUIDiagnostic = func(sessionID, blockKey, message string) {
				if reg.IsEnabled("plume.native-ui") && np.Diagnostics() != nil {
					np.Diagnostics().Record(sessionID, blockKey, message)
				}
			}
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
