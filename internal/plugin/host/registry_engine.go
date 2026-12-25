// registry_engine.go 实现外部智能体引擎运行时 RPC（ListEngineModels / StartEngineTurn / SteerEngineTurn / UpdateEnginePermission / CancelEngineTurn）
// 与跨热重载代际（activeInst / ep.retired）的 turnInst 精准路由。
package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/transport"
	"plume/internal/plugin/host/trust"
)

func (h *Host) resolveTurnInst(pluginID, turnID, engineID string, checkEngine, requireRunning bool) (*runningInstance, error) {
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return nil, err
	}
	ep.mu.Lock()
	defer ep.mu.Unlock()
	if turnID != "" {
		if inst := ep.turnInst[turnID]; inst != nil && inst.transport != nil {
			if checkEngine {
				if cerr := checkEngineDecl(inst.manifest.Engines, engineID); cerr != nil {
					return nil, cerr
				}
			}
			return inst, nil
		}
	}
	if checkEngine {
		if cand, cerr := ep.checkCallableLocked(); cerr != nil {
			return nil, cerr
		} else if cerr = checkEngineDecl(cand.Manifest.Engines, engineID); cerr != nil {
			return nil, cerr
		}
	}
	if ep.state == StateReady && ep.activeInst != nil && ep.activeInst.transport != nil {
		return ep.activeInst, nil
	}
	if requireRunning {
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance is not running")
	}
	return nil, nil
}

// ListEngineModels 在同步钩子通道按需拉起插件并查询外部引擎模型列表（engine.models）。
func (h *Host) ListEngineModels(ctx context.Context, pluginID string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
	if _, err := h.resolveTurnInst(pluginID, "", req.EngineID, true, false); err != nil {
		return pluginapi.EngineModelsResponse{}, err
	}
	return dispatchChannelRPC(
		h, ctx, pluginID, slotHook, defaultEngineModelsTimeoutMs, "engm",
		func(c context.Context, inst *runningInstance) (pluginapi.EngineModelsResponse, error) {
			return inst.transport.ListEngineModels(c, req)
		},
	)
}

// StartEngineTurn 在工具通道按需拉起插件并发起外部引擎流式回合执行（engine.turn_start）：
// 仅对冷启动握手施加有界启动超时；回合进入流式执行后完全跟随调用方 ctx、进程存活与控制通道心跳，
// 不施加传输层空闲超时或墙钟硬上限，期间将 turnID 绑定到执行实例以支持热重载后经 ep.retired 精准排空路由。
func (h *Host) StartEngineTurn(
	ctx context.Context,
	pluginID string,
	req pluginapi.EngineTurnRequest,
	onEvent func(pluginapi.EngineTurnEvent),
) (pluginapi.EngineTurnResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" {
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId and engineId are required")
	}
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return pluginapi.EngineTurnResult{}, err
	}
	ep.mu.Lock()
	cand, cerr := ep.checkCallableLocked()
	var candSnap trust.DiscoveredPlugin
	if cerr == nil {
		cerr = checkEngineDecl(cand.Manifest.Engines, req.EngineID)
	}
	if cerr == nil {
		candSnap = *cand
	}
	ep.mu.Unlock()
	if cerr != nil {
		return pluginapi.EngineTurnResult{}, cerr
	}
	if _, lerr := h.selectLauncherFor(&candSnap); lerr != nil {
		return pluginapi.EngineTurnResult{}, lerr
	}
	if perr := checkPreAbortedContext(ctx); perr != nil {
		return pluginapi.EngineTurnResult{}, transport.ToHostPluginErr(perr, pluginapi.CodeCancelled)
	}
	isProbe, cbErr := ep.acquireBreakerProbe()
	if cbErr != nil {
		return pluginapi.EngineTurnResult{}, cbErr
	}
	// 仅对冷启动与握手施加有界超时，避免阻塞启动阶段；实例就绪后流式回合本体直接受调用方 ctx 约束。
	startCtx, cancelStart := context.WithTimeout(ctx, defaultAutoStartTimeout)
	inst, startErr := ep.ensureReadyInstance(ctx, startCtx, isProbe)
	cancelStart()
	if startErr != nil {
		return pluginapi.EngineTurnResult{}, startErr
	}
	if cerr := checkEngineDecl(inst.manifest.Engines, req.EngineID); cerr != nil {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.EngineTurnResult{}, cerr
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "engine turn cancelled before dispatch")
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine turn deadline exceeded before dispatch")
	}
	if !inst.tryAcquireTool() {
		ep.finishNeutralProbe(isProbe)
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeBusy, "plugin tool concurrency limit reached")
	}
	if berr := inst.plugin.bindTurn(req.TurnID, inst); berr != nil {
		inst.releaseTool(false)
		ep.finishNeutralProbe(isProbe)
		return pluginapi.EngineTurnResult{}, berr
	}
	defer inst.plugin.unbindTurn(req.TurnID, inst)

	res, callErr := inst.transport.StartEngineTurn(ctx, req, onEvent)
	if callErr != nil {
		inst.releaseTool(false)
		perr := transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
		userCancelled := errors.Is(ctx.Err(), context.Canceled) && perr.Code == pluginapi.CodeCancelled
		// 外部引擎回合的调用方取消或超时不计入进程级基础设施熔断，仅进程退出与协议违规计入熔断。
		ep.recordCallOutcome(inst, isProbe, callErr, userCancelled, false, fmt.Sprintf("engt:%s:%d", ep.id, h.clock.Now().UnixNano()))
		return pluginapi.EngineTurnResult{}, perr
	}
	ep.recordCallSuccess(isProbe)
	inst.releaseTool(true)
	return res, nil
}

// SteerEngineTurn 优先按 turnInst[turnID]（含已退居 ep.retired 的旧代际实例）向运行中回合追加指令。
func (h *Host) SteerEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" || req.Text == "" {
		return pluginapi.EngineTurnSteerResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId, engineId and text are required")
	}
	inst, err := h.resolveTurnInst(pluginID, req.TurnID, req.EngineID, true, true)
	if err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(defaultEngineSteerTimeoutMs)*time.Millisecond)
	defer cancel()
	if err := inst.acquireHook(callCtx); err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	resp, callErr := inst.transport.SteerEngineTurn(callCtx, req)
	inst.releaseHook(callErr == nil)
	return resp, callErr
}

// UpdateEnginePermission 优先按 turnInst[turnID]（含已退居 ep.retired 的旧代际实例）向运行中回合下发权限实时切换（engine.turn_permission），
// 经同步钩子通道执行并在 5 秒或调用方上下文截止时间前返回带代际确认的响应。
func (h *Host) UpdateEnginePermission(ctx context.Context, pluginID string, req pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" || req.Generation == 0 {
		return pluginapi.EngineTurnPermissionResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId, engineId and positive generation are required")
	}
	switch req.PermissionMode {
	case "ask", "auto", "bypass":
	default:
		return pluginapi.EngineTurnPermissionResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid engine.turn_permission permissionMode")
	}
	inst, err := h.resolveTurnInst(pluginID, req.TurnID, req.EngineID, true, true)
	if err != nil {
		return pluginapi.EngineTurnPermissionResponse{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(defaultEnginePermissionTimeoutMs)*time.Millisecond)
	defer cancel()
	if err := inst.acquireHook(callCtx); err != nil {
		return pluginapi.EngineTurnPermissionResponse{}, err
	}
	resp, callErr := inst.transport.UpdateEnginePermission(callCtx, req)
	inst.releaseHook(callErr == nil)
	return resp, callErr
}

// CancelEngineTurn 优先按 turnInst[turnID]（含 ep.retired）精准投递回合取消通知；插件未运行时静默返回 nil。
func (h *Host) CancelEngineTurn(pluginID string, body pluginapi.EngineTurnCancelBody) error {
	if h == nil || h.closed.Load() {
		return nil
	}
	inst, err := h.resolveTurnInst(pluginID, body.TurnID, "", false, false)
	if err != nil || inst == nil {
		return err
	}
	if err := checkEngineDecl(inst.manifest.Engines, ""); err != nil {
		return err
	}
	return inst.transport.CancelEngineTurn(body)
}
