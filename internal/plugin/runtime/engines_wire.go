// engines_wire.go 负责将 procstdio.Manager 代际路由、实例停止子进程精确回收与一等公民 AgentRegistry
// 总装进 Runtime，并直接基于 pkg/pluginapi 暴露外部引擎回合执行、按目录分桶斜杠命令与会话存储清理门面。
package pluginruntime

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/plugin/runtime/procstdio"
)

func (rt *Runtime) initEngineAndProcSubsystems() {
	envPolicy := &pluginEnvPolicy{dataDir: rt.dataDir}
	rt.procMgr = procstdio.New(procstdio.Config{
		DataDir: rt.dataDir,
		WithholdEnv: func(pluginID string) func(name string) bool {
			return envPolicy.withholder(rt.pluginEnvSubject(pluginID))
		},
		OnInstanceEvent: func(pluginID string, instanceGen uint64, ev pluginapi.ProcessStdioEvent) {
			if rt.host == nil {
				return
			}
			if err := rt.host.SendProcessStdioEventToGeneration(pluginID, instanceGen, ev); err != nil {
				var perr *pluginapi.Error
				if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited) {
					rt.reportError("process.stdio:"+pluginID, err)
				}
			}
		},
	})
	rt.termStreams = capext.NewTerminalStreamManager(capext.TerminalStreamConfig{
		OnInstanceEvent: func(pluginID string, instanceGen uint64, ev pluginapi.TerminalStreamEvent) {
			if rt.host == nil {
				return
			}
			if err := rt.host.SendTerminalStreamEventToGeneration(pluginID, instanceGen, ev); err != nil {
				var perr *pluginapi.Error
				if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited) {
					rt.reportError("terminal.stream:"+pluginID, err)
				}
			}
		},
		OnStreamClosed: func(pluginID, streamID string) {
			if fn := rt.sessions.onTermStreamClosed.Load(); fn != nil && *fn != nil {
				(*fn)(pluginID, streamID)
			}
		},
	})
	rt.audioIO = capext.NewAudioIOManager(capext.AudioIOConfig{
		OnInstanceEvent: func(pluginID string, instanceGen uint64, ev pluginapi.AudioIOEvent) {
			if rt.host == nil {
				return
			}
			if err := rt.host.SendAudioIOEventToGeneration(pluginID, instanceGen, ev); err != nil {
				var perr *pluginapi.Error
				if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited) {
					rt.reportError("audio.io:"+pluginID, err)
				}
			}
		},
	})
	if rt.capRouter != nil {
		rt.capRouter.RegisterExtra(pluginapi.CapProcessStdio, rt.procMgr.HandleCapability)
		rt.capRouter.RegisterExtra(pluginapi.CapTerminalStream, rt.termStreams.HandleCapability)
		rt.capRouter.RegisterExtra(pluginapi.CapAudioIO, rt.audioIO.HandleCapability)
	}
	rt.initMCPBridge()
}

func (rt *Runtime) wireEngineHostCallbacks() {
	if rt.host == nil {
		return
	}
	rt.agentReg = extproviders.NewAgentRegistry(extproviders.AgentRegistryConfig{
		Invoker: rt.host,
		DataDir: rt.dataDir,
		BaseCtx: rt.workerBaseCtx(),
	})
	rt.agentReg.OnCWDCommandsChanged(rt.notifyEngineCommandsChanged)
	rt.host.SetInstanceStoppedCallback(rt.handleInstanceStopped)
}

func (rt *Runtime) closeEngineAndProcSubsystems() {
	rt.closeMCPBridge()
	if rt.procMgr != nil {
		rt.procMgr.CloseAll()
	}
	if rt.termStreams != nil {
		rt.termStreams.CloseAll()
	}
	if rt.audioIO != nil {
		rt.audioIO.CloseAll()
	}
}

func (rt *Runtime) syncPluginEngine(
	pluginID string,
	active bool,
	meta extproviders.EnginePluginMeta,
	engines []pluginapi.EngineDecl,
) (changed bool, err error) {
	if !active && rt.procMgr != nil {
		rt.procMgr.ClosePlugin(pluginID)
	}
	if !active && rt.termStreams != nil {
		rt.termStreams.ClosePlugin(pluginID)
	}
	if !active && rt.audioIO != nil {
		rt.audioIO.ClosePlugin(pluginID)
	}
	if rt.agentReg == nil {
		return false, nil
	}
	if active && len(engines) > 0 {
		return rt.agentReg.SyncPlugin(pluginID, meta, engines)
	}
	return rt.removePluginEngine(pluginID)
}

func (rt *Runtime) prunePluginEngine(pluginID string) (bool, error) {
	if rt.procMgr != nil {
		rt.procMgr.ClosePlugin(pluginID)
	}
	if rt.termStreams != nil {
		rt.termStreams.ClosePlugin(pluginID)
	}
	if rt.audioIO != nil {
		rt.audioIO.ClosePlugin(pluginID)
	}
	return rt.removePluginEngine(pluginID)
}

func (rt *Runtime) removePluginEngine(pluginID string) (bool, error) {
	if rt.agentReg == nil {
		return false, nil
	}
	return rt.agentReg.RemovePlugin(pluginID)
}

// AgentRegistry 返回一等公民智能体引擎注册表。
func (rt *Runtime) AgentRegistry() *extproviders.AgentRegistry {
	if rt == nil {
		return nil
	}
	return rt.agentReg
}

// InstanceGen 返回指定插件当前活跃实例的单调代际号（未运行或不存在时返回 0）。
func (rt *Runtime) InstanceGen(pluginID string) uint64 {
	if rt == nil || rt.host == nil {
		return 0
	}
	gen, ok := rt.host.InstanceGen(strings.TrimSpace(pluginID))
	if !ok {
		return 0
	}
	return gen
}

// ProcStdio 返回受控子进程管道管理器。
func (rt *Runtime) ProcStdio() *procstdio.Manager {
	if rt == nil {
		return nil
	}
	return rt.procMgr
}

// TerminalStreams 返回通用流式原生终端网关管理器。
func (rt *Runtime) TerminalStreams() *capext.TerminalStreamManager {
	if rt == nil {
		return nil
	}
	return rt.termStreams
}

// SetOnTerminalStreamClosedCallback 绑定逻辑终端流关闭时的宿主管线清理回调（供 pluginui.Manager 释放常驻中继）。
func (rt *Runtime) SetOnTerminalStreamClosedCallback(fn func(pluginID, streamID string)) {
	if rt == nil {
		return
	}
	if fn == nil {
		rt.sessions.onTermStreamClosed.Store(nil)
		return
	}
	rt.sessions.onTermStreamClosed.Store(&fn)
}

// ResolveEngineProvider 根据规范 AgentID 解析对应的外部引擎插件与引擎标识。
func (rt *Runtime) ResolveEngineProvider(agentID string) (pluginID, engineID string, ok bool) {
	if rt == nil || rt.agentReg == nil {
		return "", "", false
	}
	return rt.agentReg.ResolveProvider(agentID)
}

// RunEngineTurn 直接使用 pkg/pluginapi 值类型发起外部执行引擎流式回合，零中间镜像拷贝。
func (rt *Runtime) RunEngineTurn(
	ctx context.Context,
	pluginID string,
	req pluginapi.EngineTurnRequest,
	onEvent func(pluginapi.EngineTurnEvent),
) (pluginapi.EngineTurnResult, error) {
	if rt == nil || rt.agentReg == nil {
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	req.TurnID = strings.TrimSpace(req.TurnID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.EngineID = strings.TrimSpace(req.EngineID)
	req.ModelID = strings.TrimSpace(req.ModelID)
	req.PermissionMode = strings.TrimSpace(req.PermissionMode)
	req.Action = strings.TrimSpace(req.Action)
	req.SourceSessionID = strings.TrimSpace(req.SourceSessionID)
	req.ExtraRoots = sanitizeEngineExtraRoots(req.ExtraRoots)
	if len(req.Attachments) > 0 {
		atts := make([]pluginapi.MediaRef, 0, len(req.Attachments))
		for _, a := range req.Attachments {
			uri := strings.TrimSpace(a.URI)
			if uri == "" {
				continue
			}
			atts = append(atts, pluginapi.MediaRef{
				URI:      uri,
				MediaURI: strings.TrimSpace(a.MediaURI),
				MimeType: strings.TrimSpace(a.MimeType),
				Alt:      strings.TrimSpace(a.Alt),
			})
		}
		req.Attachments = atts
	}
	if len(req.MCPServers) > 0 {
		srvs := make([]pluginapi.EngineMCPServer, 0, len(req.MCPServers))
		for _, s := range req.MCPServers {
			var hdrs map[string]string
			if len(s.Headers) > 0 {
				hdrs = maps.Clone(s.Headers)
			}
			srvs = append(srvs, pluginapi.EngineMCPServer{
				Name:    strings.TrimSpace(s.Name),
				URL:     strings.TrimSpace(s.URL),
				Headers: hdrs,
			})
		}
		req.MCPServers = srvs
	}
	var wireEvent func(pluginapi.EngineTurnEvent)
	if onEvent != nil {
		wireEvent = func(ev pluginapi.EngineTurnEvent) {
			if len(ev.ToolInput) > 0 {
				ev.ToolInput = bytes.Clone(ev.ToolInput)
			}
			onEvent(ev)
		}
	}
	extKnown, turnCtxKnown, featErr := rt.applyEngineTurnFeatures(pluginID, &req)
	if featErr != nil {
		return pluginapi.EngineTurnResult{}, featErr
	}
	res, err := rt.dispatchEngineTurnWithFallback(ctx, pluginID, req, wireEvent, extKnown, turnCtxKnown)
	if err != nil {
		return pluginapi.EngineTurnResult{}, normalizeEngineTurnErr(ctx, err)
	}
	return res, nil
}

func (rt *Runtime) applyEngineTurnFeatures(pluginID string, req *pluginapi.EngineTurnRequest) (extKnown, turnCtxKnown bool, err error) {
	if rt.host == nil {
		return false, false, nil
	}
	supported, known := rt.host.PluginHasFeature(pluginID, pluginapi.FeatureEngineExtV1)
	extKnown = known
	if known && !supported {
		if req.Action == "revert" || req.Action == "fork" {
			return extKnown, false, pluginapi.NewError(pluginapi.CodeUnsupported, "engine plugin does not advertise engine.ext.v1")
		}
		req.ExtraRoots = nil
	}
	tcSupported, tcKnown := rt.host.PluginHasFeature(pluginID, pluginapi.FeatureEngineTurnContextV1)
	turnCtxKnown = tcKnown
	if tcKnown && !tcSupported && req.TurnContext != "" {
		foldLegacyTurnContext(req)
	}
	return extKnown, turnCtxKnown, nil
}

func (rt *Runtime) dispatchEngineTurnWithFallback(
	ctx context.Context,
	pluginID string,
	req pluginapi.EngineTurnRequest,
	wireEvent func(pluginapi.EngineTurnEvent),
	extKnown, turnCtxKnown bool,
) (pluginapi.EngineTurnResult, error) {
	res, err := rt.agentReg.RunTurn(ctx, pluginID, req, wireEvent)
	if err != nil && !extKnown && len(req.ExtraRoots) > 0 && isUnknownExtraRootsErr(err) {
		req.ExtraRoots = nil
		res, err = rt.agentReg.RunTurn(ctx, pluginID, req, wireEvent)
	}
	if err != nil && !turnCtxKnown && req.TurnContext != "" && isUnknownTurnContextErr(err) {
		foldLegacyTurnContext(&req)
		res, err = rt.agentReg.RunTurn(ctx, pluginID, req, wireEvent)
	}
	return res, err
}

// SteerEngineTurn 向运行中的外部引擎回合追加纯文本指令并返回插件受理状态。
func (rt *Runtime) SteerEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (accepted bool, message string, err error) {
	if rt == nil || rt.agentReg == nil {
		return false, "", pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	req.TurnID = strings.TrimSpace(req.TurnID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.EngineID = strings.TrimSpace(req.EngineID)
	resp, err := rt.agentReg.SteerTurn(ctx, pluginID, req)
	if err != nil {
		return false, "", err
	}
	return resp.Accepted, resp.Message, nil
}

// UpdateEnginePermission 向运行中的外部引擎回合下发实时权限切换（engine.turn_permission）并返回带代际确认的响应。
func (rt *Runtime) UpdateEnginePermission(ctx context.Context, pluginID string, req pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, error) {
	if rt == nil || rt.agentReg == nil {
		return pluginapi.EngineTurnPermissionResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	req.TurnID = strings.TrimSpace(req.TurnID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.EngineID = strings.TrimSpace(req.EngineID)
	req.PermissionMode = strings.TrimSpace(req.PermissionMode)
	return rt.agentReg.UpdateTurnPermission(ctx, pluginID, req)
}

// CancelEngineTurn 请求取消正在运行的外部引擎回合。
func (rt *Runtime) CancelEngineTurn(pluginID, turnID, sessionID, reason string) error {
	if rt == nil || rt.agentReg == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	return rt.agentReg.CancelTurn(pluginID, pluginapi.EngineTurnCancelBody{
		TurnID:    strings.TrimSpace(turnID),
		SessionID: strings.TrimSpace(sessionID),
		Reason:    strings.TrimSpace(reason),
	})
}

// BindTurnToolContext 将外部引擎回合的 *agent.ToolContext 及权威身份上下文登记到能力路由器，
// 使审批与人工提问路由可按 turnID 严格核验插件归属、引擎级命名空间与实例代际。
func (rt *Runtime) BindTurnToolContext(turnID, pluginID, engineID string, instanceGen uint64, tc *agent.ToolContext) {
	if rt == nil || rt.capRouter == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if instanceGen == 0 && pid != "" && rt.host != nil {
		if gen, ok := rt.host.InstanceGen(pid); ok {
			instanceGen = gen
		}
	}
	rt.capRouter.BindCall(turnID, pid, engineID, instanceGen, tc)
}

// UnbindTurnToolContext 在外部引擎回合结束时解除对应的 *agent.ToolContext 绑定。
func (rt *Runtime) UnbindTurnToolContext(turnID string) {
	if rt == nil || rt.capRouter == nil {
		return
	}
	rt.capRouter.UnbindCall(turnID)
}

type engineTurnCauseError struct {
	err   error
	cause error
}

func (e *engineTurnCauseError) Error() string   { return e.err.Error() }
func (e *engineTurnCauseError) Unwrap() []error { return []error{e.err, e.cause} }

// normalizeEngineTurnErr 将跨进程传输层的取消/调用方超时错误补齐标准 context 哨兵，
// 既保留原始 *pluginapi.Error 语义，又让桌面壳层准确区分用户中止（StopReasonAborted）与异常失败。
func normalizeEngineTurnErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if !errors.As(err, &perr) {
		return err
	}
	if perr.Code == pluginapi.CodeCancelled {
		return &engineTurnCauseError{err: err, cause: context.Canceled}
	}
	if perr.Code == pluginapi.CodeDeadlineExceeded && ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &engineTurnCauseError{err: err, cause: context.DeadlineExceeded}
	}
	return err
}

// EngineSlashCommandsForCWD 返回指定外部引擎在目标工作目录下的斜杠命令快照（按规范 AgentID 查表，未命中时异步刷新且不阻塞调用方）。
func (rt *Runtime) EngineSlashCommandsForCWD(agentID, cwd string) []pluginapi.EngineSlashCommand {
	if rt == nil || rt.agentReg == nil {
		return nil
	}
	return rt.agentReg.SlashCommands(agentID, cwd)
}

// ClearPluginSessionStore 清理指定会话下全部插件持久化在 session_store 中的条目并推送 state.sync 通知。
func (rt *Runtime) ClearPluginSessionStore(ctx context.Context, sessionID string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	_, err := rt.capRouter.ClearSessionStore(ctx, sessionID)
	return err
}

// ClearPluginSessionStoreForPlugin 经 capimpl 统一文件锁清理指定插件在 session_store 中对应会话的绑定文件并推送 state.sync，
// 避免多引擎历史截断重置时误伤同一会话内其他无关插件的持久化状态或与并发 KV 写入竞态。
func (rt *Runtime) ClearPluginSessionStoreForPlugin(ctx context.Context, pluginID, sessionID string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	_, err := rt.capRouter.ClearSessionStoreForPlugin(ctx, pluginID, sessionID)
	return err
}

func sanitizeEngineExtraRoots(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, min(len(raw), pluginapi.MaxEngineExtraRoots))
	for _, r := range raw {
		t := strings.TrimSpace(r)
		if t == "" || len(t) > 4096 || strings.IndexByte(t, 0) >= 0 {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= pluginapi.MaxEngineExtraRoots {
			break
		}
	}
	return out
}

func isUnknownExtraRootsErr(err error) bool {
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
		return false
	}
	return strings.Contains(strings.ToLower(perr.Message), "extraroots")
}

func isUnknownTurnContextErr(err error) bool {
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
		return false
	}
	return strings.Contains(strings.ToLower(perr.Message), "turncontext")
}

// foldLegacyTurnContext 为尚未宣告 engine.turn_context.v1 的旧版外部引擎插件将 TurnContext
// 无损合入 SystemPromptAppend（严格受 MaxEngineSystemPromptBytes 约束），确保旧插件零报错平滑降级。
func foldLegacyTurnContext(req *pluginapi.EngineTurnRequest) {
	if req == nil {
		return
	}
	tc := strings.TrimSpace(req.TurnContext)
	req.TurnContext = ""
	if tc == "" {
		return
	}
	base := strings.TrimSpace(req.SystemPromptAppend)
	if base == "" {
		req.SystemPromptAppend = truncateUTF8Bytes(tc, pluginapi.MaxEngineSystemPromptBytes)
		return
	}
	combined := base + "\n\n" + tc
	if len(combined) <= pluginapi.MaxEngineSystemPromptBytes {
		req.SystemPromptAppend = combined
		return
	}
	// 优先保留尾部动态回合上下文（含 P0 撤回/中断通知），对静态前缀做 UTF-8 安全裁切避免超限拒包。
	const sep = "\n\n"
	if len(tc) >= pluginapi.MaxEngineSystemPromptBytes {
		req.SystemPromptAppend = truncateUTF8Bytes(tc, pluginapi.MaxEngineSystemPromptBytes)
		return
	}
	availBase := pluginapi.MaxEngineSystemPromptBytes - len(tc) - len(sep)
	if availBase <= 0 {
		req.SystemPromptAppend = tc
		return
	}
	req.SystemPromptAppend = truncateUTF8Bytes(base, availBase) + sep + tc
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && cut < len(s) && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut]
}
