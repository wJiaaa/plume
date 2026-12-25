// transport_engine.go 实现 v2.1 外部智能体引擎流式回合传输、入站能力级联取消与 process.stdio_event 宿主通知派发。
package transport

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	defaultEngineModelsBudgetMs     = 30000
	defaultEngineSteerBudgetMs      = 5000
	defaultEnginePermissionBudgetMs = 5000
)

// ListEngineModels 查询外部引擎插件暴露的可用模型列表（engine.models）。
func (t *HostTransport) ListEngineModels(ctx context.Context, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return pluginapi.EngineModelsResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode engine.models")
	}
	if _, err := pluginapi.DecodeEngineModelsRequest(raw); err != nil {
		return pluginapi.EngineModelsResponse{}, err
	}
	budget := EffectiveBudgetMs(ctx, defaultEngineModelsBudgetMs)
	if budget <= 0 {
		return pluginapi.EngineModelsResponse{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine.models deadline exceeded")
	}
	respBody, _, err := t.Request(ctx, pluginapi.OpEngineModels, raw, budget, false, nil, nil)
	if err != nil {
		return pluginapi.EngineModelsResponse{}, err
	}
	return pluginapi.DecodeEngineModelsResponse(respBody)
}

// StartEngineTurn 发起外部引擎流式回合（engine.turn_start）并按 turnId 路由 engine.turn_event。
// 外部引擎回合属于长生命周期交互会话，不施加传输层空闲超时或墙钟硬上限；
// 终止仅由插件终态回包、进程存活/心跳断连（closedCh）或调用方 ctx（用户取消/辅助动作 deadline）驱动。
func (t *HostTransport) StartEngineTurn(ctx context.Context, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContextErr(ctx); err != nil {
		return pluginapi.EngineTurnResult{}, err
	}
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" {
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId and engineId are required")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode engine.turn_start")
	}
	if _, err := pluginapi.DecodeEngineTurnRequest(raw); err != nil {
		return pluginapi.EngineTurnResult{}, err
	}

	// 因为 v2 线协议要求每个请求帧携带合法范围的 timeoutMs，所以此处按调用方 ctx 或 MaxTimeoutMs 填充帧头；
	// 该字段不用于在宿主传输层或插件 SDK 侧启动墙钟硬杀计时器。
	envTimeoutMs := EffectiveBudgetMs(ctx, pluginapi.MaxTimeoutMs)
	if envTimeoutMs <= 0 {
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine turn deadline exceeded")
	}

	t.sendReqMu.Lock()
	t.mu.Lock()
	if t.closed {
		termErr := t.terminalErrLocked()
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		return pluginapi.EngineTurnResult{}, termErr
	}
	if _, dup := t.engineTurns[req.TurnID]; dup {
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "duplicate active engine turnId")
	}
	t.nextHostSeq++
	reqID := pluginapi.FormatRequestID('h', t.nextHostSeq)
	respCh := make(chan hostCallResult, 1)
	turnCtx, turnCancel := context.WithCancel(ctx)
	entry := &activeEngineTurn{
		reqID:      reqID,
		sessionID:  req.SessionID,
		onEvent:    onEvent,
		turnCtx:    turnCtx,
		turnCancel: turnCancel,
	}
	t.pending[reqID] = respCh
	t.engineTurns[req.TurnID] = entry
	t.mu.Unlock()

	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        pluginapi.OpEngineTurnStart,
		TimeoutMs: envTimeoutMs,
		Body:      raw,
	}
	if enqErr := t.writer.enqueue(env, false); enqErr != nil {
		turnCancel()
		closedNow, termErr := t.cleanupFailedEngineTurnSend(reqID, req.TurnID, entry)
		t.sendReqMu.Unlock()
		if closedNow {
			return pluginapi.EngineTurnResult{}, termErr
		}
		return pluginapi.EngineTurnResult{}, ToHostPluginErr(enqErr, pluginapi.CodeBusy)
	}
	t.sendReqMu.Unlock()

	defer func() {
		turnCancel()
		t.mu.Lock()
		if t.engineTurns[req.TurnID] == entry {
			delete(t.engineTurns, req.TurnID)
		}
		t.mu.Unlock()
	}()

	return t.awaitEngineTurnResult(ctx, reqID, req.TurnID, req.SessionID, respCh, turnCancel)
}

func (t *HostTransport) cleanupFailedEngineTurnSend(reqID, turnID string, entry *activeEngineTurn) (bool, *pluginapi.Error) {
	t.mu.Lock()
	delete(t.pending, reqID)
	t.tombstones.add(reqID)
	if t.engineTurns[turnID] == entry {
		delete(t.engineTurns, turnID)
	}
	closedNow := t.closed
	termErr := t.terminalErrLocked()
	t.mu.Unlock()
	return closedNow, termErr
}

func (t *HostTransport) awaitEngineTurnResult(
	ctx context.Context,
	reqID string,
	turnID string,
	sessionID string,
	respCh <-chan hostCallResult,
	turnCancel context.CancelFunc,
) (pluginapi.EngineTurnResult, error) {
	abortTurn := func(reason string) {
		if turnCancel != nil {
			turnCancel()
		}
		// 尽力通知插件取消当前回合；连接已断开或队列满时忽略发送错误，外层随即返回错误。
		_ = t.CancelEngineTurn(pluginapi.EngineTurnCancelBody{
			TurnID:    turnID,
			SessionID: sessionID,
			Reason:    reason,
		})
		// 未注册取消宽限回调，仅移入 tombstone 并发送 cancel，返回值恒为 false。
		_ = t.handleLocalAbort(reqID, nil, nil)
	}

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return pluginapi.EngineTurnResult{}, resp.err
		}
		return pluginapi.DecodeEngineTurnResult(resp.body)
	case <-t.closedCh:
		select {
		case resp := <-respCh:
			if resp.err != nil {
				return pluginapi.EngineTurnResult{}, resp.err
			}
			return pluginapi.DecodeEngineTurnResult(resp.body)
		default:
			return pluginapi.EngineTurnResult{}, t.terminalErr()
		}
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			abortTurn("deadline_exceeded")
			return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine turn deadline exceeded")
		}
		abortTurn("cancelled")
		return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "engine turn cancelled")
	}
}

// SteerEngineTurn 向运行中的外部引擎回合追加指令（engine.turn_steer）。
func (t *HostTransport) SteerEngineTurn(ctx context.Context, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if req.TurnID == "" || req.SessionID == "" || req.EngineID == "" || req.Text == "" {
		return pluginapi.EngineTurnSteerResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId, sessionId, engineId and text are required")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return pluginapi.EngineTurnSteerResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode engine.turn_steer")
	}
	if _, err := pluginapi.DecodeEngineTurnSteerRequest(raw); err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	budget := EffectiveBudgetMs(ctx, defaultEngineSteerBudgetMs)
	if budget <= 0 {
		return pluginapi.EngineTurnSteerResponse{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine.turn_steer deadline exceeded")
	}
	respBody, _, err := t.Request(ctx, pluginapi.OpEngineTurnSteer, raw, budget, false, nil, nil)
	if err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	return pluginapi.DecodeEngineTurnSteerResponse(respBody)
}

// UpdateEnginePermission 向运行中的外部引擎回合下发权限实时切换控制请求（engine.turn_permission）。
func (t *HostTransport) UpdateEnginePermission(ctx context.Context, req pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return pluginapi.EngineTurnPermissionResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode engine.turn_permission")
	}
	if _, err := pluginapi.DecodeEngineTurnPermissionRequest(raw); err != nil {
		return pluginapi.EngineTurnPermissionResponse{}, err
	}
	budget := EffectiveBudgetMs(ctx, defaultEnginePermissionBudgetMs)
	if budget <= 0 {
		return pluginapi.EngineTurnPermissionResponse{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine.turn_permission deadline exceeded")
	}
	respBody, _, err := t.Request(ctx, pluginapi.OpEngineTurnPermission, raw, budget, false, nil, nil)
	if err != nil {
		return pluginapi.EngineTurnPermissionResponse{}, err
	}
	return pluginapi.DecodeEngineTurnPermissionResponse(respBody)
}

// CancelEngineTurn 经控制通道发送引擎回合取消通知（engine.turn_cancel，control: true）。
func (t *HostTransport) CancelEngineTurn(body pluginapi.EngineTurnCancelBody) error {
	if body.TurnID == "" || body.SessionID == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "turnId and sessionId are required")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode engine.turn_cancel")
	}
	if _, err := pluginapi.DecodeEngineTurnCancelBody(raw); err != nil {
		return err
	}
	return t.sendNotify(nil, pluginapi.OpEngineTurnCancel, raw, true)
}

// SendProcessStdioEvent 编码并经普通业务通道发送受控子进程 stdio 流式通知（process.stdio_event）。
func (t *HostTransport) SendProcessStdioEvent(ev pluginapi.ProcessStdioEvent) error {
	if ev.ProcID == "" || ev.Kind == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "procId and kind are required")
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode process.stdio_event")
	}
	if _, err := pluginapi.DecodeProcessStdioEvent(raw); err != nil {
		return err
	}
	if len(raw) > pluginapi.MaxFrameBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio_event exceeds frame size limit")
	}
	return t.sendNotify(nil, pluginapi.OpProcessStdioEvent, raw, false)
}

func (t *HostTransport) handleEngineTurnEvent(raw json.RawMessage) {
	ev, err := pluginapi.DecodeEngineTurnEvent(raw)
	if err != nil {
		return
	}
	t.mu.Lock()
	entry := t.engineTurns[ev.TurnID]
	var onEvent func(pluginapi.EngineTurnEvent)
	if entry != nil && (entry.sessionID == "" || entry.sessionID == ev.SessionID) {
		onEvent = entry.onEvent
	}
	t.mu.Unlock()

	if onEvent != nil {
		onEvent(ev)
	}
}

func (t *HostTransport) engineTurnCtx(turnID string) context.Context {
	if turnID == "" {
		return nil
	}
	t.mu.Lock()
	entry := t.engineTurns[turnID]
	var turnCtx context.Context
	if entry != nil {
		turnCtx = entry.turnCtx
	}
	t.mu.Unlock()
	return turnCtx
}
