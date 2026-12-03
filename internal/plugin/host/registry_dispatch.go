// 宿主统一工具调用（内置与外部）、钩子广播与工具目录查询（List / Call / Emit）。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/transport"
)

// List 返回当前已验证目录的不可变只读快照，绝不触发磁盘扫描或进程启动。
func (h *Host) List() Catalog {
	h.mu.RLock()
	cat := h.catalog
	h.mu.RUnlock()
	return cloneCatalog(cat)
}

// Call 按 pluginID/localName 统一路由工具调用，覆盖内置与外部插件的 schema 校验、单并发槽、预算、隔离边界与熔断。
func (h *Host) Call(ctx context.Context, qualifiedTool string, input json.RawMessage) (pluginapi.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pluginID, localName, ok := splitQualifiedTool(qualifiedTool)
	if !ok {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "invalid qualified tool name")
	}
	if len(input) == 0 {
		input = json.RawMessage(`{}`)
	}

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	builtin := h.builtins[pluginID]
	ext := h.externals[pluginID]
	h.mu.RUnlock()

	if builtin != nil {
		return h.callBuiltin(ctx, builtin, localName, input)
	}
	if ext != nil {
		return h.callExternal(ctx, ext, localName, input)
	}
	return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("plugin %q not found", pluginID))
}

func (h *Host) callBuiltin(ctx context.Context, b *builtinEntry, localName string, input json.RawMessage) (pluginapi.ToolResult, error) {
	td, exists := b.tools[localName]
	if !exists {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("tool %q not found", localName))
	}
	if err := td.InputSchema.ValidateValue(input); err != nil {
		return pluginapi.ToolResult{}, err
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}
	toolBudgetMs := td.TimeoutMs
	if toolBudgetMs == 0 {
		toolBudgetMs = pluginapi.DefaultToolTimeoutMs
	}
	budgetMs := transport.EffectiveBudgetMs(ctx, toolBudgetMs)
	if budgetMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
	}

	// 内置插件与外部插件共享相同的单并发业务准入，忙时立即返 busy。
	if !b.tryAcquireSlot() {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeBusy, "builtin plugin is busy with an active request")
	}
	defer b.releaseSlot()

	callCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	defer cancel()

	res, err := b.adapter.Invoke(callCtx, pluginapi.ToolCall{
		CallID: fmt.Sprintf("b:%d", h.clock.Now().UnixNano()),
		Tool:   localName,
		Input:  input,
	})
	if err != nil {
		var perr *pluginapi.Error
		if errors.As(err, &perr) {
			return pluginapi.ToolResult{}, perr
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "builtin tool timed out")
		}
		if errors.Is(err, context.Canceled) || errors.Is(callCtx.Err(), context.Canceled) {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "builtin tool cancelled")
		}
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
	}
	out := res.Output
	if len(out) == 0 {
		out = json.RawMessage(`{}`)
	}
	if err := td.OutputSchema.ValidateValue(out); err != nil {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}
	return pluginapi.ToolResult{Output: out}, nil
}

func (h *Host) callExternal(ctx context.Context, p *externalPlugin, localName string, input json.RawMessage) (pluginapi.ToolResult, error) {
	// 1. 检查清单禁用状态与工具存在性（不启动进程）。
	p.mu.Lock()
	cand := p.current
	if cand == nil {
		p.mu.Unlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "plugin unavailable")
	}
	if cand.Disabled() {
		code := cand.DisabledCode
		reason := cand.DisabledReason
		p.mu.Unlock()
		return pluginapi.ToolResult{}, pluginapi.NewError(code, reason)
	}
	td, toolExists := p.tools[localName]
	p.mu.Unlock()

	if !toolExists {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("tool %q not found", localName))
	}

	// 2. 隔离启动器不可用时，在第一条插件指令前直接拒绝，零 PID。
	if !h.launcher.Available() {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "OS isolation backend is unavailable")
	}

	// 3. 入参 schema 校验失败直接返回 invalid_argument（不启动进程、不计熔断）。
	if err := td.InputSchema.ValidateValue(input); err != nil {
		return pluginapi.ToolResult{}, err
	}

	// 4. 预先已取消/已超期的 context 直接返回且绝不启动进程、绝不计入熔断。
	if err := checkPreAbortedContext(ctx); err != nil {
		return pluginapi.ToolResult{}, err
	}

	// 5. 计算总预算（冷启动和握手也计入调用者总预算）。
	toolBudgetMs := td.TimeoutMs
	if toolBudgetMs == 0 {
		toolBudgetMs = pluginapi.DefaultToolTimeoutMs
	}
	totalBudgetMs := transport.EffectiveBudgetMs(ctx, toolBudgetMs)
	if totalBudgetMs <= 0 {
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline already exceeded")
	}
	callCtx, cancelCall := context.WithTimeout(ctx, time.Duration(totalBudgetMs)*time.Millisecond)
	defer cancelCall()

	// 6. 熔断检查 + 抢占单并发业务执行槽（冷启动单飞保障）。
	isProbe, err := p.acquireBusinessSlot()
	if err != nil {
		return pluginapi.ToolResult{}, err
	}
	slotReleased := false
	var boundInst *runningInstance
	releaseSlotOnce := func(inst *runningInstance, touchActivity bool) {
		if !slotReleased {
			slotReleased = true
			p.releaseSlot(inst, touchActivity)
		}
	}
	defer func() {
		if !slotReleased {
			releaseSlotOnce(boundInst, false)
		}
	}()

	// 7. 获取或懒启动对应代际进程（传入原始 caller ctx 以准确区分用户主动取消与宿主预算超时）。
	inst, startErr := p.ensureReadyInstance(ctx, callCtx, isProbe)
	if startErr != nil {
		return pluginapi.ToolResult{}, startErr
	}
	boundInst = inst

	// 8. 发起 tool.call（剩余预算 = 总预算减去启动握手耗时）。
	if errors.Is(ctx.Err(), context.Canceled) {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "call cancelled before dispatch")
	}
	remMs := transport.EffectiveBudgetMs(callCtx, toolBudgetMs)
	if remMs <= 0 {
		tok := fmt.Sprintf("call-dl:%s:%d", p.id, h.clock.Now().UnixNano())
		p.recordCallOutcome(inst, isProbe, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "budget exhausted after startup"), false, true, tok)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "call deadline exceeded after startup")
	}

	reqBody, err := json.Marshal(pluginapi.ToolCall{
		CallID: "h:1", // transport.request 会覆写为实际信封 ID
		Tool:   localName,
		Input:  input,
	})
	if err != nil {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to marshal tool call")
	}

	callToken := fmt.Sprintf("call:%s:%d:%d", p.id, inst.pid, h.clock.Now().UnixNano())
	var (
		cancelMu         sync.Mutex
		cancelDone       bool
		deferredToCancel bool
		slotFreedByAsync bool
	)

	// 仅在本地取消/超时且登记了 250ms cancelGrace（localAborted == true）时，才移交槽位给 ACK/强杀回调；
	// 对端在截止前直接返回终态错误（localAborted == false）立即由 defer 恰释放一次槽位。
	onCancelAck := func() {
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			p.releaseSlot(inst, true)
		}
	}
	onCancelTimeout := func() {
		inst.crashAndCleanup(false, callToken)
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			p.releaseSlot(inst, false)
		}
	}

	respBody, localAborted, callErr := inst.transport.Request(callCtx, pluginapi.OpToolCall, reqBody, remMs, false, onCancelAck, onCancelTimeout)
	if callErr != nil {
		userCancelled := false
		var perr *pluginapi.Error
		if errors.As(callErr, &perr) {
			userCancelled = localAborted && perr.Code == pluginapi.CodeCancelled && errors.Is(ctx.Err(), context.Canceled)
		}
		if localAborted {
			inst.mu.Lock()
			stillStopping := inst.stopping
			inst.mu.Unlock()
			if !stillStopping {
				cancelMu.Lock()
				if !cancelDone {
					deferredToCancel = true
					slotReleased = true
				}
				cancelMu.Unlock()
			}
		}
		p.recordCallOutcome(inst, isProbe, callErr, userCancelled, localAborted, callToken)
		return pluginapi.ToolResult{}, transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}

	// 9. 宿主严格复验返回结果，不信任插件输出。
	tr, err := pluginapi.DecodeToolResult(respBody)
	if err != nil {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, err
	}
	if err := td.OutputSchema.ValidateValue(tr.Output); err != nil {
		p.finishNeutralProbe(isProbe)
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidResult, err.Error())
	}

	p.recordCallSuccess(isProbe)
	releaseSlotOnce(inst, true)
	return tr, nil
}

// Emit 向已声明该 hook 的内置插件（经异步有界队列 32）和当前已 Ready 的外部实例广播只读事件。
// 绝不冷启动未运行的外部子进程，绝不因慢内置/外部 hook 阻塞广播者。
func (h *Host) Emit(ev pluginapi.HookEvent) {
	if err := ev.Validate(); err != nil {
		return
	}
	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return
	}
	var builtins []*builtinEntry
	for _, b := range h.builtins {
		if _, ok := b.hooks[ev.Name]; ok {
			builtins = append(builtins, b)
		}
	}
	var readyInsts []*runningInstance
	for _, ep := range h.externals {
		ep.mu.Lock()
		if ep.current != nil && !ep.current.Disabled() && ep.state == StateReady && ep.activeInst != nil {
			if _, ok := ep.hooks[ev.Name]; ok {
				readyInsts = append(readyInsts, ep.activeInst)
			}
		}
		ep.mu.Unlock()
	}
	h.mu.RUnlock()

	for _, b := range builtins {
		if !b.enqueueHook(ev) {
			h.droppedHooks.Add(1)
		}
	}
	for _, inst := range readyInsts {
		if !inst.enqueueHook(ev) {
			h.droppedHooks.Add(1)
		}
	}
}
