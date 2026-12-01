// 插件端出站能力请求、取消通知、声明式 UI 发布与错误/预算辅助函数。
package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// Request 实现 Host.Request：从 handler context 自动绑定 parentId 向宿主发起受控能力请求。
func (p *peer) Request(ctx context.Context, capability pluginapi.Capability, args json.RawMessage) (pluginapi.CapabilityResult, error) {
	if ctx == nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "nil context")
	}
	scope := scopeFromContext(ctx)
	if scope == nil || !scope.active.Load() || !scope.allowCapability {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability request requires active tool.call context")
	}
	if !pluginapi.ValidCapability(capability) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown capability")
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if len(args) > pluginapi.MaxToolPayloadBytes {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability arguments exceed 64 KiB limit")
	}

	timeoutMs := remainingBudgetMs(ctx, defaultCapabilityBudget)
	if timeoutMs <= 0 {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "context deadline already exceeded")
	}

	reqBody, err := json.Marshal(pluginapi.CapabilityRequest{
		ParentID:   scope.parentID,
		Capability: capability,
		Arguments:  args,
	})
	if err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid capability arguments")
	}

	// 串行化分配 p:<seq>、登记 pendingOutbound 与入单 FIFO 写队列，确保并发反向请求线上序号严格递增。
	p.sendReqMu.Lock()
	p.mu.Lock()
	if !p.handshaked || p.draining {
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session is not ready")
	}
	if len(p.pendingOutbound) >= maxOutboundInflight {
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeBusy, "too many in-flight capability requests")
	}
	p.nextPluginSeq++
	reqID := pluginapi.FormatRequestID('p', p.nextPluginSeq)
	respCh := make(chan outboundResponse, 1)
	p.pendingOutbound[reqID] = respCh
	p.mu.Unlock()

	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        pluginapi.OpCapabilityRequest,
		TimeoutMs: timeoutMs,
		Body:      reqBody,
	}
	enqErr := p.writer.enqueue(env, false, nil)
	if enqErr != nil {
		p.mu.Lock()
		delete(p.pendingOutbound, reqID)
		p.tombstones.add(reqID)
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return pluginapi.CapabilityResult{}, toPluginError(enqErr, pluginapi.CodeBusy)
	}
	p.sendReqMu.Unlock()

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return pluginapi.CapabilityResult{}, resp.err
		}
		res, err := pluginapi.DecodeCapabilityResult(resp.body)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		return res, nil
	case <-ctx.Done():
		p.cancelOutbound(reqID)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability request deadline exceeded")
		}
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "capability request cancelled")
	case <-timer.C:
		p.cancelOutbound(reqID)
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability request timed out")
	case <-p.sessionCtx.Done():
		p.cancelOutbound(reqID)
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session closed")
	}
}

func (p *peer) cancelOutbound(reqID string) {
	p.mu.Lock()
	_, active := p.pendingOutbound[reqID]
	if active {
		delete(p.pendingOutbound, reqID)
		p.tombstones.add(reqID)
	}
	p.mu.Unlock()
	if !active {
		return
	}
	body, err := json.Marshal(pluginapi.CancelBody{RequestID: reqID})
	if err != nil {
		return
	}
	_ = p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   pluginapi.OpCancel,
		Body: body,
	}, true, nil)
}

// Publish 实现 Host.Publish：校验文档并向宿主发送 ui.publish 通知，parentId 自动取自当前 handler context。
func (p *peer) Publish(ctx context.Context, revision uint64, doc uischema.Document) error {
	if ctx == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "nil context")
	}
	scope := scopeFromContext(ctx)
	if scope == nil || !scope.active.Load() || !scope.allowPublish {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "ui.publish requires active tool.call or ui.action context")
	}
	if revision < 1 || revision > uischema.MaxRevision {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "revision must be in 1..2^53-1")
	}
	if err := doc.Validate(); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to marshal ui document")
	}
	if len(rawDoc) > uischema.MaxDocumentBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "ui document exceeds 64 KiB limit")
	}
	body, err := json.Marshal(pluginapi.UIPublishBody{
		ParentID: scope.parentID,
		Revision: revision,
		Document: rawDoc,
	})
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode ui.publish body")
	}
	return p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   pluginapi.OpUIPublish,
		Body: body,
	}, false, nil)
}

func (p *peer) sendOK(id string, body json.RawMessage, control bool, flushCh chan struct{}) error {
	return p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindResponse,
		ID:   id,
		OK:   pluginapi.BoolPtr(true),
		Body: body,
	}, control, flushCh)
}

func (p *peer) sendError(id string, perr *pluginapi.Error, control bool) error {
	return p.sendErrorWithFlush(id, perr, control, nil)
}

func (p *peer) sendErrorWithFlush(id string, perr *pluginapi.Error, control bool, flushCh chan struct{}) error {
	norm := normalizeError(perr)
	return p.writer.enqueue(pluginapi.Envelope{
		V:     pluginapi.ProtocolVersion,
		Kind:  pluginapi.KindResponse,
		ID:    id,
		OK:    pluginapi.BoolPtr(false),
		Error: norm,
	}, control, flushCh)
}

func normalizeError(perr *pluginapi.Error) *pluginapi.Error {
	if perr == nil {
		return pluginapi.NewError(pluginapi.CodeHandlerError, "unknown error")
	}
	code := perr.Code
	if !pluginapi.ValidCode(code) {
		code = pluginapi.CodeHandlerError
	}
	if pluginapi.IsRetryableCode(code) {
		retryAfter := perr.RetryAfterMs
		if retryAfter < 0 {
			retryAfter = 0
		}
		if code == pluginapi.CodeBusy && retryAfter == 0 {
			retryAfter = pluginapi.DefaultBusyRetryAfterMs
		}
		return pluginapi.NewRetryableError(code, perr.Message, retryAfter)
	}
	return pluginapi.NewError(code, perr.Message)
}

func toPluginError(err error, fallback pluginapi.Code) *pluginapi.Error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return normalizeError(perr)
	}
	return pluginapi.NewError(fallback, "protocol operation failed")
}

func mapHandlerError(ctx context.Context, err error) *pluginapi.Error {
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return normalizeError(perr)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline exceeded")
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled")
	}
	// 严禁将未分类普通 Go error 的 .Error() 原文发上 wire，防止泄漏用户输入、路径或内部细节。
	return pluginapi.NewError(pluginapi.CodeHandlerError, "plugin handler failed")
}

func remainingBudgetMs(ctx context.Context, defaultMs int) int {
	dl, ok := ctx.Deadline()
	if !ok {
		return defaultMs
	}
	rem := time.Until(dl)
	if rem <= 0 {
		return 0
	}
	ms := int(rem / time.Millisecond)
	if ms < pluginapi.MinTimeoutMs {
		ms = pluginapi.MinTimeoutMs
	}
	if ms > pluginapi.MaxTimeoutMs {
		ms = pluginapi.MaxTimeoutMs
	}
	return ms
}
