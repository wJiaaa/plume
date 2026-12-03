// 声明式插件 UI 动作路由与实例代际防串投校验（DispatchAction*）。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host/transport"
)

// DispatchAction 将用户显式触发的 UI 动作经文档/revision/字段校验后路由到原插件当前实例代际。
// 若需绑定屏幕绘制瞬间的实例代际防升级串投，请使用 DispatchActionForGeneration。
func (h *Host) DispatchAction(ctx context.Context, owner string, event uischema.ActionEvent) error {
	if owner == "" {
		return pluginapi.NewError(pluginapi.CodeNotFound, "action owner is empty")
	}
	cur, ok := h.uiBatch.LookupCurrent(owner, event.DocumentID)
	if !ok {
		return pluginapi.NewError(pluginapi.CodeNotFound, "target ui document not found for owner")
	}
	return h.DispatchActionForGeneration(ctx, owner, cur.Generation, event)
}

// DispatchActionForGeneration 按绘制时捕获的 (owner, expectedGeneration, documentId, revision) 精确校验并派发 UI 动作。
// 若原实例代际已退出或已被新版本替代（即使新版本发布相同 documentId/revision），一律拒绝，绝不串投至新代 handler。
func (h *Host) DispatchActionForGeneration(ctx context.Context, owner, expectedGeneration string, event uischema.ActionEvent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if owner == "" || expectedGeneration == "" {
		return pluginapi.NewError(pluginapi.CodeNotFound, "action owner or generation is empty")
	}
	if err := checkPreAbortedContext(ctx); err != nil {
		return err
	}

	// 1. 按 (owner, expectedGeneration, docID) 精确核对当前已验证的 UI 文档快照。
	cur, ok := h.uiBatch.Lookup(owner, expectedGeneration, event.DocumentID)
	if !ok {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "target ui document generation is no longer active")
	}
	if cur.Revision != event.Revision {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "stale ui document revision")
	}
	if err := uischema.ValidateAction(cur.Document, event); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}

	h.mu.RLock()
	if h.closed.Load() {
		h.mu.RUnlock()
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host is closed")
	}
	builtin := h.builtins[owner]
	ext := h.externals[owner]
	h.mu.RUnlock()

	if builtin != nil {
		if builtin.instanceGen != expectedGeneration {
			return pluginapi.NewError(pluginapi.CodeProcessExited, "builtin generation mismatch")
		}
		if !builtin.tryAcquireSlot() {
			return pluginapi.NewError(pluginapi.CodeBusy, "builtin plugin is busy with an active request")
		}
		defer builtin.releaseSlot()
		actCtx, cancel := context.WithTimeout(ctx, time.Duration(defaultUIActionTimeoutMs)*time.Millisecond)
		defer cancel()
		return builtin.adapter.OnAction(actCtx, event)
	}
	if ext == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "owner plugin not found")
	}

	// 2. 绑定原插件且要求仍在同一存活运行时实例代际（不冷启动、不把旧代动作发给新代）。
	isProbe, err := ext.acquireBusinessSlot()
	if err != nil {
		return err
	}
	slotReleased := false
	var boundInst *runningInstance
	defer func() {
		if !slotReleased {
			ext.releaseSlot(boundInst, false)
		}
	}()

	ext.mu.Lock()
	inst := ext.activeInst
	if inst == nil || inst.instanceGen != expectedGeneration || ext.state != StateReady {
		ext.mu.Unlock()
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance generation is no longer active")
	}
	boundInst = inst
	ext.mu.Unlock()

	budgetMs := transport.EffectiveBudgetMs(ctx, defaultUIActionTimeoutMs)
	if budgetMs <= 0 {
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "action deadline exceeded")
	}
	actCtx, cancel := context.WithTimeout(ctx, time.Duration(budgetMs)*time.Millisecond)
	defer cancel()

	body, err := json.Marshal(event)
	if err != nil {
		ext.finishNeutralProbe(isProbe)
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode action event")
	}

	callToken := fmt.Sprintf("act:%s:%d:%d", ext.id, inst.pid, h.clock.Now().UnixNano())
	var (
		cancelMu         sync.Mutex
		cancelDone       bool
		deferredToCancel bool
		slotFreedByAsync bool
	)
	onAck := func() {
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			ext.releaseSlot(inst, true)
		}
	}
	onTimeout := func() {
		inst.crashAndCleanup(false, callToken)
		cancelMu.Lock()
		cancelDone = true
		needRelease := deferredToCancel && !slotFreedByAsync
		if needRelease {
			slotFreedByAsync = true
		}
		cancelMu.Unlock()
		if needRelease {
			ext.releaseSlot(inst, false)
		}
	}

	respBody, localAborted, callErr := inst.transport.Request(actCtx, pluginapi.OpUIAction, body, budgetMs, false, onAck, onTimeout)
	if callErr != nil {
		var perr *pluginapi.Error
		userCancelled := false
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
		ext.recordCallOutcome(inst, isProbe, callErr, userCancelled, localAborted, callToken)
		return transport.ToHostPluginErr(callErr, pluginapi.CodeHandlerError)
	}
	if err := pluginapi.DecodeEmptyObject(respBody); err != nil {
		ext.finishNeutralProbe(isProbe)
		return err
	}
	ext.recordCallSuccess(isProbe)
	slotReleased = true
	ext.releaseSlot(inst, true)
	return nil
}
