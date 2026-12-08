// engines_wire.go 负责将 procstdio.Manager 能力路由、实例关闭子进程联动回收与外部执行引擎中心 EngineHub
// 总装进 Runtime，并向桌面壳层暴露不泄漏 pkg/pluginapi 类型的纯 Go 标量引擎执行门面。
package pluginruntime

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/plugin/runtime/procstdio"
)

func (rt *Runtime) initEngineAndProcSubsystems() {
	rt.procMgr = procstdio.New(procstdio.Config{
		DataDir: rt.dataDir,
		OnEvent: func(pluginID string, ev pluginapi.ProcessStdioEvent) {
			if rt.host == nil {
				return
			}
			if err := rt.host.SendProcessStdioEvent(pluginID, ev); err != nil {
				var perr *pluginapi.Error
				if !errors.As(err, &perr) || (perr.Code != pluginapi.CodeNotFound && perr.Code != pluginapi.CodeProcessExited) {
					rt.reportError("process.stdio:"+pluginID, err)
				}
			}
		},
	})
	if rt.capRouter != nil {
		rt.capRouter.RegisterExtra(pluginapi.CapProcessStdio, rt.procMgr.HandleCapability)
	}
	rt.initMCPBridge()
}

func (rt *Runtime) wireEngineHostCallbacks() {
	if rt.host == nil {
		return
	}
	rt.engineHub = extproviders.NewEngineHub(nil, rt.host)
	rt.engineHub.SetBaseContext(rt.workerBaseCtx())
	rt.engineHub.OnCWDCommandsChanged(rt.notifyEngineCommandsChanged)
	rt.host.SetInstanceClosedCallback(func(pluginID, instanceGen string) {
		if rt.procMgr != nil {
			rt.procMgr.ClosePlugin(pluginID)
		}
		rt.notifyInstanceClosed(pluginID, instanceGen)
	})
}

func (rt *Runtime) closeEngineAndProcSubsystems() {
	rt.closeMCPBridge()
	if rt.procMgr != nil {
		rt.procMgr.CloseAll()
	}
}

func (rt *Runtime) syncPluginEngine(pluginID string, active bool, runtimeKind pluginapi.RuntimeKind, engines []pluginapi.EngineDecl) {
	if !active && rt.procMgr != nil {
		rt.procMgr.ClosePlugin(pluginID)
	}
	if rt.engineHub == nil {
		return
	}
	if active && len(engines) > 0 {
		if runtimeKind == pluginapi.RuntimeNode {
			rt.maybePrewarmManagedNode()
		}
		changed, err := rt.engineHub.SyncPluginEngines(pluginID, engines)
		if err != nil {
			rt.reportError("engine register", err)
		} else if changed {
			rt.notifyProvidersChanged(pluginID)
		}
		return
	}
	rt.removePluginEngine(pluginID)
}

// maybePrewarmManagedNode 在首次启用托管 Node 引擎插件且本地尚无锁定运行时时，以应用生命周期上下文后台单飞预热下载，
// 避免首次下载被 5s/10s 短 RPC 超时反复掐断，并在落位后自动刷新 EngineHub 使模型立即出现在会话页。
func (rt *Runtime) maybePrewarmManagedNode() {
	if rt == nil || !rt.managedNodeActive || rt.nodeRT == nil {
		return
	}
	if _, ok := rt.nodeRT.InstalledPath(); ok {
		return
	}
	if !rt.nodePrewarming.CompareAndSwap(false, true) {
		return
	}
	ctx := rt.workerBaseCtx()
	go func() {
		defer rt.nodePrewarming.Store(false)
		if _, err := rt.nodeRT.EnsureInstalled(ctx); err != nil {
			if !errors.Is(err, context.Canceled) {
				rt.reportError("noderuntime", err)
			}
			return
		}
		if rt.engineHub == nil || ctx.Err() != nil {
			return
		}
		for _, pid := range rt.engineHub.RefreshAll() {
			rt.notifyProvidersChanged(pid)
		}
	}()
}

func (rt *Runtime) prunePluginEngine(pluginID string) {
	if rt.procMgr != nil {
		rt.procMgr.ClosePlugin(pluginID)
	}
	rt.removePluginEngine(pluginID)
}

func (rt *Runtime) removePluginEngine(pluginID string) {
	if rt.engineHub == nil {
		return
	}
	changed, err := rt.engineHub.RemovePlugin(pluginID)
	if err != nil {
		rt.reportError("engine unregister", err)
	} else if changed {
		rt.notifyProvidersChanged(pluginID)
	}
}

// EngineHub 返回外部执行引擎聚合中心。
func (rt *Runtime) EngineHub() *extproviders.EngineHub {
	if rt == nil {
		return nil
	}
	return rt.engineHub
}

// ProcStdio 返回受控子进程管道管理器。
func (rt *Runtime) ProcStdio() *procstdio.Manager {
	if rt == nil {
		return nil
	}
	return rt.procMgr
}

// ResolveEngineProvider 根据供应商 ID 与托管标记解析对应的外部引擎插件与引擎标识。
func (rt *Runtime) ResolveEngineProvider(providerID, managedBy string) (pluginID, engineID string, ok bool) {
	if rt == nil || rt.engineHub == nil {
		return "", "", false
	}
	return rt.engineHub.ResolveProvider(providerID, managedBy)
}

// RunEngineTurn 发起一次外部执行引擎流式回合，并将上行流事件转换为纯 Go 标量结构投递给 onEvent。
func (rt *Runtime) RunEngineTurn(ctx context.Context, pluginID string, in EngineTurnInput, onEvent func(EngineTurnEvent)) (EngineTurnOutput, error) {
	if rt == nil || rt.engineHub == nil {
		return EngineTurnOutput{}, pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	req := pluginapi.EngineTurnRequest{
		TurnID:             strings.TrimSpace(in.TurnID),
		SessionID:          strings.TrimSpace(in.SessionID),
		EngineID:           strings.TrimSpace(in.EngineID),
		ModelID:            strings.TrimSpace(in.ModelID),
		Text:               in.Text,
		DisplayText:        in.DisplayText,
		CWD:                in.CWD,
		ExtraRoots:         sanitizeEngineExtraRoots(in.ExtraRoots),
		PermissionMode:     in.PermissionMode,
		ThinkingEffort:     in.ThinkingEffort,
		ReadOnly:           in.ReadOnly,
		Continue:           in.Continue,
		Action:             strings.TrimSpace(in.Action),
		ResetSession:       in.ResetSession,
		KeepTurns:          in.KeepTurns,
		SourceSessionID:    strings.TrimSpace(in.SourceSessionID),
		SystemPromptAppend: in.SystemPromptAppend,
		Briefing:           in.Briefing,
	}
	if len(in.Attachments) > 0 {
		atts := make([]pluginapi.MediaRef, 0, len(in.Attachments))
		for _, a := range in.Attachments {
			uri := strings.TrimSpace(a.Ref)
			if uri == "" {
				continue
			}
			atts = append(atts, pluginapi.MediaRef{
				URI:      uri,
				MediaURI: strings.TrimSpace(a.MediaURI),
				MimeType: strings.TrimSpace(a.MIME),
				Alt:      strings.TrimSpace(a.Filename),
			})
		}
		req.Attachments = atts
	}
	if len(in.MCPServers) > 0 {
		srvs := make([]pluginapi.EngineMCPServer, 0, len(in.MCPServers))
		for _, s := range in.MCPServers {
			var hdrs map[string]string
			if len(s.Headers) > 0 {
				hdrs = maps.Clone(s.Headers)
			}
			srvs = append(srvs, pluginapi.EngineMCPServer{Name: strings.TrimSpace(s.Name), URL: strings.TrimSpace(s.URL), Headers: hdrs})
		}
		req.MCPServers = srvs
	}
	var wireEvent func(pluginapi.EngineTurnEvent)
	if onEvent != nil {
		wireEvent = func(ev pluginapi.EngineTurnEvent) {
			onEvent(EngineTurnEvent{
				TurnID:       ev.TurnID,
				SessionID:    ev.SessionID,
				Kind:         ev.Kind,
				Text:         ev.Text,
				ToolCallID:   ev.ToolCallID,
				ToolName:     ev.ToolName,
				ToolInput:    bytes.Clone(ev.ToolInput),
				ToolOutput:   ev.ToolOutput,
				DiffPath:     ev.DiffPath,
				DiffOld:      ev.DiffOld,
				DiffNew:      ev.DiffNew,
				IsError:      ev.IsError,
				Attempt:      ev.Attempt,
				MaxAttempts:  ev.MaxAttempts,
				RetryAfterMs: ev.RetryAfterMs,
				UsedTokens:   ev.UsedTokens,
				WindowTokens: ev.WindowTokens,
			})
		}
	}
	extKnown := false
	if rt.host != nil {
		supported, known := rt.host.PluginHasFeature(pluginID, pluginapi.FeatureEngineExtV1)
		extKnown = known
		if known && !supported {
			if req.Action == "revert" || req.Action == "fork" {
				return EngineTurnOutput{}, pluginapi.NewError(pluginapi.CodeUnsupported, "engine plugin does not advertise engine.ext.v1")
			}
			req.ExtraRoots = nil
		}
	}
	res, err := rt.engineHub.RunTurn(ctx, pluginID, req, wireEvent)
	if err != nil && !extKnown && len(req.ExtraRoots) > 0 && isUnknownExtraRootsErr(err) {
		req.ExtraRoots = nil
		res, err = rt.engineHub.RunTurn(ctx, pluginID, req, wireEvent)
	}
	if err != nil {
		return EngineTurnOutput{}, normalizeEngineTurnErr(ctx, err)
	}
	return EngineTurnOutput{
		StopReason:       res.StopReason,
		ErrorMessage:     res.ErrorMessage,
		Text:             res.Text,
		Thinking:         res.Thinking,
		InputTokens:      res.InputTokens,
		OutputTokens:     res.OutputTokens,
		CacheReadTokens:  res.CacheReadTokens,
		CacheWriteTokens: res.CacheWriteTokens,
	}, nil
}

// SteerEngineTurn 向运行中的外部引擎回合追加指令并返回插件受理状态。
func (rt *Runtime) SteerEngineTurn(ctx context.Context, pluginID string, in EngineTurnSteerInput) (accepted bool, message string, err error) {
	if rt == nil || rt.engineHub == nil {
		return false, "", pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	resp, err := rt.engineHub.SteerTurn(ctx, pluginID, pluginapi.EngineTurnSteerRequest{
		TurnID:         strings.TrimSpace(in.TurnID),
		SessionID:      strings.TrimSpace(in.SessionID),
		EngineID:       strings.TrimSpace(in.EngineID),
		Text:           in.Text,
		PermissionMode: strings.TrimSpace(in.PermissionMode),
		ReadOnly:       in.ReadOnly,
	})
	if err != nil {
		return false, "", err
	}
	return resp.Accepted, resp.Message, nil
}

// CancelEngineTurn 请求取消正在运行的外部引擎回合。
func (rt *Runtime) CancelEngineTurn(pluginID, turnID, sessionID, reason string) error {
	if rt == nil || rt.engineHub == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "engine runtime unavailable")
	}
	return rt.engineHub.CancelTurn(pluginID, pluginapi.EngineTurnCancelBody{
		TurnID:    strings.TrimSpace(turnID),
		SessionID: strings.TrimSpace(sessionID),
		Reason:    strings.TrimSpace(reason),
	})
}

// BindTurnToolContext 将外部引擎回合的 *agent.ToolContext 登记到能力路由器，使审批与人工提问路由可按 turnID 定位会话。
func (rt *Runtime) BindTurnToolContext(turnID string, tc *agent.ToolContext) {
	if rt == nil || rt.capRouter == nil {
		return
	}
	rt.capRouter.BindCall(turnID, tc)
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
