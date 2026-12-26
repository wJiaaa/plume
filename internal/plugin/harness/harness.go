// Package harness 实现 Plume 一号内置默认代理插件（plume.default-harness），零 GUI 依赖。
// harness.go 定义 DefaultHarness 入口、默认推理主循环（RunTurn）与极简文本对话包装（Send）。
package harness

import (
	"context"
	"errors"
	"log"

	"plume/internal/core/agent"
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// DefaultHarnessID 是 Plume 一号内置默认代理插件的稳定标识符。
const DefaultHarnessID = "plume.default-harness"

const defaultMaxSteps = guard.DefaultMaxSteps

func logPersistErr(op, sessionID string, err error) {
	if err != nil {
		log.Printf("plume: harness %s (session=%q) failed: %v", op, sessionID, err)
	}
}

// DefaultHarness 封装内置默认 LLM 推理循环、S0–S3 确定性分层编译、Persona 首句冻结与上下文压缩/超长恢复能力。
// 它是轻量级无状态调度壳，跨轮状态均收敛在注入的 *agent.Kernel 中。
type DefaultHarness struct {
	kernel *agent.Kernel
}

// NewDefaultHarness 基于微内核构造默认代理插件实例。
func NewDefaultHarness(k *agent.Kernel) *DefaultHarness {
	return &DefaultHarness{kernel: k}
}

// ID 返回默认代理插件标识符。
func (h *DefaultHarness) ID() string { return DefaultHarnessID }

// Kernel 返回关联的代理微内核。
func (h *DefaultHarness) Kernel() *agent.Kernel {
	if h == nil {
		return nil
	}
	return h.kernel
}

// Send 用 model 跑一轮纯文本对话。
func (h *DefaultHarness) Send(ctx context.Context, model agent.Model, sessionID, text string, onText func(string)) (llm.Message, error) {
	res, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sessionID,
		Text:      text,
	}, agent.TurnCallbacks{OnText: onText})
	return res.Reply, err
}

// RunTurn 执行一轮完整多步推理对话（有注册工具且模型返回 tool_use 时自动多步循环）。
func (h *DefaultHarness) RunTurn(ctx context.Context, model agent.Model, req agent.TurnRequest, cb agent.TurnCallbacks) (result agent.TurnResult, runErr error) {
	result = agent.TurnResult{UserSeq: -1, ReplySeq: -1}
	if h == nil || h.kernel == nil {
		return result, errors.New("agent kernel unavailable")
	}
	r := newTurnRunner(h, model, req, cb)
	// 所有停轮分支在返回时统一补全持久化停机原因，确保首字前取消、护栏停轮与早期错误均落盘一致。
	defer func() {
		if ctx.Err() != nil && (result.Stop.Reason == session.StopReasonAborted || runErr != nil) {
			reason := session.StopReasonAborted
			if errors.Is(context.Cause(ctx), agent.ErrTurnInterrupted) {
				reason = session.StopReasonInterrupted
			}
			result.Stop = r.finishStop(ctx, reason, "")
		} else if result.Stop.Reason == "" && runErr != nil {
			result.Stop = r.finishStop(ctx, session.StopReasonError, runErr.Error())
		}
	}()
	defer r.restoreUnsettledWake()

	if blockedReason, blocked := r.runPromptSubmitAndTightenCWD(ctx); blocked {
		r.result.Stop = r.finishStop(ctx, session.StopReasonError, blockedReason)
		return r.result, nil
	}
	if fcMgr := r.k.FileChangesManager(); fcMgr != nil {
		releasePrompt, lockErr := fcMgr.Lock.BeginPromptFor(r.req.Scope.CWD)
		if lockErr != nil {
			return r.result, lockErr
		}
		defer releasePrompt()
	}
	if err := r.appendInitialTurnRecord(ctx); err != nil {
		return r.result, err
	}
	r.initExecutionState(ctx)

	for step := 0; step < r.maxSteps; {
		out := r.runStep(ctx, step)
		switch out.action {
		case stepRetry:
			continue
		case stepContinue:
			step++
		case stepStop:
			if out.stopReason != "" {
				r.result.Stop = r.finishStop(ctx, out.stopReason, out.stopErr)
			}
			return r.result, out.err
		}
	}
	r.result.Stop = r.finishStop(ctx, session.StopReasonMaxTurns, locales.LoopMaxStepsLimit())
	return r.result, nil
}
