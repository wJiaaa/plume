// server_register.go 实现 Server 的清单绑定、全部 v2 业务处理器注册与只读查找方法。
package pluginsdk

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func (s *Server) ensureMutableLocked(what string) error {
	if s.serving {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot register "+what+" while server is running")
	}
	return nil
}

// WithManifest 将已校验的 v2 清单中的工具 JSON Schema、别名、命令声明与并发上限绑定到 Server。
func (s *Server) WithManifest(manifest pluginapi.Manifest) error {
	if err := manifest.Validate(); err != nil {
		return err
	}
	if manifest.ID != s.identity.ID || manifest.Version != s.identity.Version {
		return pluginapi.NewError(pluginapi.CodeIncompatible, "manifest identity does not match server identity")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("manifest"); err != nil {
		return err
	}
	for _, td := range manifest.Tools {
		s.toolSchemas[td.Name] = cloneRaw(td.InputSchema)
		for _, alias := range td.Aliases {
			s.toolAliases[alias] = td.Name
		}
	}
	if len(manifest.Commands) > 0 {
		s.manifestCommands = append([]pluginapi.CommandDecl(nil), manifest.Commands...)
	}
	if manifest.Limits != nil && manifest.Limits.MaxToolConcurrency > 0 {
		s.toolConcurrency = manifest.Limits.MaxToolConcurrency
	}
	return nil
}

// Tool 注册本地工具及其标准 JSON Schema 处理函数。
// 若 inputSchema 非空则立即按 pluginapi.ValidateJSONSchema 校验；若为空则须在 Serve 前通过 WithManifest 绑定。
func (s *Server) Tool(name string, inputSchema json.RawMessage, fn ToolHandler) error {
	if !pluginapi.IsValidLocalName(name) || fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid tool name %q or nil handler", name))
	}
	if len(inputSchema) > 0 {
		if err := pluginapi.ValidateJSONSchema(inputSchema); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("tool"); err != nil {
		return err
	}
	if _, exists := s.tools[name]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate tool handler %q", name))
	}
	s.tools[name] = fn
	if len(inputSchema) > 0 {
		s.toolSchemas[name] = cloneRaw(inputSchema)
	}
	return nil
}

// OnHook 注册纯异步只读会话事件（hook.event，仅限 v2.12 收口后的 10 类事件）处理函数。
func (s *Server) OnHook(event string, fn HookHandler) error {
	ev := pluginapi.EventHook(event)
	if !pluginapi.ValidEventHook(ev) || fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid hook event %q or nil handler", event))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("hook"); err != nil {
		return err
	}
	if _, exists := s.hooks[ev]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate hook handler %q", event))
	}
	s.hooks[ev] = fn
	return nil
}

// OnAlarm 注册宿主闹钟到期回调（host.callback "alarm.fired"），回调直接接收解码后的 AlarmFiredPayload 与 *Host。
func (s *Server) OnAlarm(fn AlarmHandler) error {
	return s.registerOnce("alarm handler", fn == nil, func() bool {
		if s.onAlarm != nil {
			return false
		}
		s.onAlarm = fn
		return true
	})
}

// OnNotificationClicked 注册用户点击顶栏持久通知的回调（host.callback "notification.clicked"），直接接收解码载荷与 *Host。
func (s *Server) OnNotificationClicked(fn NotificationClickHandler) error {
	return s.registerOnce("notification click handler", fn == nil, func() bool {
		if s.onNotificationClick != nil {
			return false
		}
		s.onNotificationClick = fn
		return true
	})
}

// OnShortcut 注册全局快捷键触发回调（host.callback "shortcut.triggered"），直接接收 ShortcutTriggeredEvent 与 *Host。
func (s *Server) OnShortcut(fn ShortcutHandler) error {
	return s.registerOnce("shortcut handler", fn == nil, func() bool {
		if s.onShortcut != nil {
			return false
		}
		s.onShortcut = fn
		return true
	})
}

// OnTurnRecovered 注册宿主启动后崩溃中断回合恢复回调（host.callback "turn.recovered"）。
func (s *Server) OnTurnRecovered(fn TurnRecoveredHandler) error {
	return s.registerOnce("turn recovered handler", fn == nil, func() bool {
		if s.onTurnRecovered != nil {
			return false
		}
		s.onTurnRecovered = fn
		return true
	})
}

// OnAppQuitting 注册应用退出前的有界收尾回调（host.callback "app.quitting"，期间可完成最终 KV 写入）。
func (s *Server) OnAppQuitting(fn AppQuittingHandler) error {
	return s.registerOnce("app quitting handler", fn == nil, func() bool {
		if s.onAppQuitting != nil {
			return false
		}
		s.onAppQuitting = fn
		return true
	})
}

func expandInterceptPhases(phase pluginapi.InterceptorPhase) []pluginapi.InterceptorPhase {
	if phase == pluginapi.PhaseBoth {
		return []pluginapi.InterceptorPhase{pluginapi.PhaseBefore, pluginapi.PhaseAfter}
	}
	return []pluginapi.InterceptorPhase{phase}
}

// OnIntercept 注册同步分阶段洋葱拦截处理函数（hook.intercept）。
// 仅接受 pluginapi.ValidInterceptorDeclPhase 白名单矩阵内的 (hook, phase) 组合，并按展开后的具体阶段判重：
// 允许同一插件同时注册 tool.approve(before) 与 tool.approve(prompt)，禁止同阶段重叠覆盖。
func (s *Server) OnIntercept(hook pluginapi.InterceptorHook, phase pluginapi.InterceptorPhase, fn InterceptHandler) error {
	if !pluginapi.ValidInterceptorDeclPhase(hook, phase) || fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid interceptor %q (%s) or nil handler", hook, phase))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("interceptor"); err != nil {
		return err
	}
	expanded := expandInterceptPhases(phase)
	for _, concrete := range expanded {
		if _, exists := s.interceptors[interceptKey{hook: hook, phase: concrete}]; exists {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate interceptor %q (%s)", hook, concrete))
		}
	}
	for _, concrete := range expanded {
		s.interceptors[interceptKey{hook: hook, phase: concrete}] = fn
	}
	return nil
}

// OnCommand 注册单个动态命令处理函数（支持 "name"、"/name" 或 "$name"）。
func (s *Server) OnCommand(name string, fn CommandHandler) error {
	if !isValidCommandKey(name) || fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid command %q or nil handler", name))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("command"); err != nil {
		return err
	}
	if _, exists := s.commands[name]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate command handler %q", name))
	}
	s.commands[name] = fn
	return nil
}

// OnCommandList 注册动态命令列举处理函数（command.list）。
func (s *Server) OnCommandList(fn CommandListHandler) error {
	return s.registerOnce("command list handler", fn == nil, func() bool {
		if s.onCommandList != nil {
			return false
		}
		s.onCommandList = fn
		return true
	})
}

// OnMention 注册 @ 提及候选查询处理函数（mention.query）。
func (s *Server) OnMention(fn MentionHandler) error {
	return s.registerOnce("mention handler", fn == nil, func() bool {
		if s.onMention != nil {
			return false
		}
		s.onMention = fn
		return true
	})
}

// OnProvider 注册模型供应商源处理函数组（provider.list/save/remove/failed/token）。
func (s *Server) OnProvider(h ProviderHandlers) error {
	if h.List == nil && h.Save == nil && h.Remove == nil && h.Failed == nil && h.Token == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "provider handlers must provide at least one callback")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("provider handlers"); err != nil {
		return err
	}
	if s.providers != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "provider handlers already registered")
	}
	cp := h
	s.providers = &cp
	return nil
}

// OnResource 注册自定义只读 scheme:// 资源域处理函数组（resource.list/read）。
func (s *Server) OnResource(scheme string, h ResourceHandlers) error {
	if !manifestcheck.IsValidCustomScheme(scheme) || (h.List == nil && h.Read == nil) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid resource scheme %q or empty handlers", scheme))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("resource handlers"); err != nil {
		return err
	}
	if _, exists := s.resources[scheme]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate resource scheme %q", scheme))
	}
	s.resources[scheme] = h
	return nil
}

// OnService 注册对外暴露的跨插件命名服务处理函数（service.call）。
func (s *Server) OnService(name string, fn ServiceHandler) error {
	if !manifestcheck.IsValidServiceName(name) || fn == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid service %q or nil handler", name))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked("service"); err != nil {
		return err
	}
	if _, exists := s.services[name]; exists {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate service handler %q", name))
	}
	s.services[name] = fn
	return nil
}

// OnSessionLive 注册会话实时运行态与节流增量帧处理函数（session.live，同一会话按线序串行派发）。
func (s *Server) OnSessionLive(fn SessionLiveHandler) error {
	return s.registerOnce("session live handler", fn == nil, func() bool {
		if s.onSessionLive != nil {
			return false
		}
		s.onSessionLive = fn
		return true
	})
}

// OnStateSync 注册状态同步通知处理函数（state.sync）。
func (s *Server) OnStateSync(fn StateSyncHandler) error {
	return s.registerOnce("state sync handler", fn == nil, func() bool {
		if s.onStateSync != nil {
			return false
		}
		s.onStateSync = fn
		return true
	})
}

// OnUIMount 注册视图或槽位挂载处理函数（ui.mount）。
func (s *Server) OnUIMount(fn UIMountHandler) error {
	return s.registerOnce("ui mount handler", fn == nil, func() bool {
		if s.onUIMount != nil {
			return false
		}
		s.onUIMount = fn
		return true
	})
}

// OnUIUnmount 注册视图销毁处理函数（ui.unmount）。
func (s *Server) OnUIUnmount(fn UIUnmountHandler) error {
	return s.registerOnce("ui unmount handler", fn == nil, func() bool {
		if s.onUIUnmount != nil {
			return false
		}
		s.onUIUnmount = fn
		return true
	})
}

// OnUIRPC 注册 HTML 视图前端 Bridge 远程调用处理函数（ui.rpc）。
func (s *Server) OnUIRPC(fn UIRPCHandler) error {
	return s.registerOnce("ui rpc handler", fn == nil, func() bool {
		if s.onUIRPC != nil {
			return false
		}
		s.onUIRPC = fn
		return true
	})
}

// OnUIAction 注册原生轻槽位交互与菜单动作处理函数（ui.action）。
func (s *Server) OnUIAction(fn UIActionHandler) error {
	return s.registerOnce("ui action handler", fn == nil, func() bool {
		if s.onUIAction != nil {
			return false
		}
		s.onUIAction = fn
		return true
	})
}

// OnShutdown 注册插件收到 OpShutdown 时的本地有界资源与子进程清理回调（仅限本地清理，禁调 Host 出站 RPC）。
func (s *Server) OnShutdown(fn ShutdownHandler) error {
	return s.registerOnce("shutdown handler", fn == nil, func() bool {
		if s.onShutdown != nil {
			return false
		}
		s.onShutdown = fn
		return true
	})
}

func (s *Server) registerOnce(name string, isNil bool, assignIfEmpty func() bool) error {
	if isNil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, name+" must not be nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureMutableLocked(name); err != nil {
		return err
	}
	if !assignIfEmpty() {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, name+" already registered")
	}
	return nil
}

func (s *Server) lookupTool(name string) (ToolHandler, json.RawMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn, ok := s.tools[name]
	if !ok {
		if target, aliased := s.toolAliases[name]; aliased {
			name = target
			fn, ok = s.tools[name]
		}
	}
	if !ok {
		return nil, nil, false
	}
	return fn, s.toolSchemas[name], true
}

func (s *Server) lookupHook(ev pluginapi.EventHook) HookHandler {
	s.mu.RLock()
	fn := s.hooks[ev]
	s.mu.RUnlock()
	return fn
}

func (s *Server) lookupIntercept(hook pluginapi.InterceptorHook, phase pluginapi.InterceptorPhase) InterceptHandler {
	s.mu.RLock()
	fn := s.interceptors[interceptKey{hook: hook, phase: phase}]
	s.mu.RUnlock()
	return fn
}

func (s *Server) lookupShutdown() ShutdownHandler {
	s.mu.RLock()
	fn := s.onShutdown
	s.mu.RUnlock()
	return fn
}

func (s *Server) lookupCommand(prefix, name string) CommandHandler {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if prefix != "" {
		if fn := s.commands[prefix+name]; fn != nil {
			return fn
		}
	}
	if fn := s.commands[name]; fn != nil {
		return fn
	}
	if prefix == "" {
		return s.commands["/"+name]
	}
	return nil
}

func (s *Server) listResourceSchemes() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	schemes := make([]string, 0, len(s.resources))
	for k := range s.resources {
		schemes = append(schemes, k)
	}
	sort.Strings(schemes)
	return schemes
}

// Locale 返回当前宿主解析后的界面语言（zh-Hans 或 en）。
func (s *Server) Locale() string {
	if s == nil {
		return pluginapi.LocaleZhHans
	}
	if v, ok := s.locale.Load().(string); ok && v != "" {
		return v
	}
	return pluginapi.LocaleZhHans
}

// DataDir 返回宿主为当前插件分配的只读隔离数据目录（<DataDir>/plugin-data/<pluginID>）；未提供时返回空串。
func (s *Server) DataDir() string {
	if s == nil {
		return ""
	}
	if v, ok := s.dataDir.Load().(string); ok {
		return v
	}
	return ""
}

func (s *Server) setDataDir(raw string) {
	if s == nil {
		return
	}
	if clean := strings.TrimSpace(raw); clean != "" {
		s.dataDir.Store(clean)
	}
}

func (s *Server) setLocale(raw string) bool {
	if s == nil {
		return false
	}
	next := pluginapi.NormalizeLocale(raw)
	prev := s.Locale()
	s.locale.Store(next)
	return prev != next
}

// OnLocaleChanged 注册宿主界面语言切换回调（state.sync scope="locale"）。
func (s *Server) OnLocaleChanged(fn LocaleChangeHandler) error {
	return s.registerOnce("locale change handler", fn == nil, func() bool {
		if s.onLocaleChanged != nil {
			return false
		}
		s.onLocaleChanged = fn
		return true
	})
}
