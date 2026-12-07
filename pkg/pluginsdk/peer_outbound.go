// peer_outbound.go 实现插件端向宿主发起的通用双向 RPC 请求、精准取消、通知发送与错误脱敏。
package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func (p *peer) sendRequest(ctx context.Context, op pluginapi.Op, body json.RawMessage, defaultBudgetMs int) (json.RawMessage, error) {
	if ctx == nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "nil context")
	}
	if len(body) == 0 {
		body = json.RawMessage(`{}`)
	}
	if len(body) > pluginapi.MaxFrameBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "outbound request payload exceeds frame limit")
	}

	timeoutMs := remainingBudgetMs(ctx, defaultBudgetMs)
	if timeoutMs <= 0 {
		return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "context deadline already exceeded")
	}

	// 串行化分配 p:<seq>、登记 pendingOutbound 与入单 FIFO 写队列，确保并发反向请求线上序号严格递增。
	p.sendReqMu.Lock()
	p.mu.Lock()
	if !p.handshaked || p.draining {
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session is not ready")
	}
	if len(p.pendingOutbound) >= maxOutboundInflight {
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeBusy, "too many in-flight outbound requests")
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
		Op:        op,
		TimeoutMs: timeoutMs,
		Body:      body,
	}
	enqErr := p.writer.enqueue(env, false, nil)
	if enqErr != nil {
		p.mu.Lock()
		delete(p.pendingOutbound, reqID)
		p.tombstones.add(reqID)
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return nil, toPluginError(enqErr, pluginapi.CodeBusy)
	}
	p.sendReqMu.Unlock()

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return nil, resp.err
		}
		return resp.body, nil
	case <-ctx.Done():
		p.cancelOutbound(reqID)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline exceeded")
		}
		return nil, pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled")
	case <-timer.C:
		p.cancelOutbound(reqID)
		return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request timed out")
	case <-p.sessionCtx.Done():
		p.cancelOutbound(reqID)
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session closed")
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

func (p *peer) sendNotify(op pluginapi.Op, body json.RawMessage, control bool) error {
	p.mu.Lock()
	ready := p.handshaked && !p.draining
	p.mu.Unlock()
	if !ready {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session is not ready")
	}
	return p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   op,
		Body: body,
	}, control, nil)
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

func (p *peer) sendResponseError(id string, perr *pluginapi.Error) {
	if err := p.sendError(id, perr, false); err != nil {
		_ = p.sendError(id, perr, true)
	}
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
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline exceeded")
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled")
	}
	// 严禁将未分类普通 Go error 的 .Error() 原文发上 wire，防止泄漏用户输入、路径或内部堆栈细节。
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
