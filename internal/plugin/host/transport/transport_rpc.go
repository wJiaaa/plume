// transport_rpc.go 实现宿主侧并发出站 RPC 引擎、通知发送、精准取消宽限与通用编解码/错误映射辅助。
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Request 发起宿主到插件的并发单次请求；支持任意多路在途请求与精准 cancel。
// 到时间没等到结果会通知插件取消，再给一段宽限：期间插件回了话调 onCancelAck，一直没回调 onCancelTimeout。
// 调用方自己取消的不登记宽限，因为这不说明插件有问题。
func (t *HostTransport) Request(
	ctx context.Context,
	op pluginapi.Op,
	body json.RawMessage,
	timeoutMs int,
	control bool,
	onCancelAck func(),
	onCancelTimeout func(),
) (json.RawMessage, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContextErr(ctx); err != nil {
		return nil, false, err
	}
	if timeoutMs < pluginapi.MinTimeoutMs {
		timeoutMs = pluginapi.MinTimeoutMs
	}
	if timeoutMs > pluginapi.MaxTimeoutMs {
		timeoutMs = pluginapi.MaxTimeoutMs
	}

	// 原子串行化：分配 h:<seq>、登记 pending 与写入单 FIFO 队列，保证同连接落线请求序号严格递增。
	t.sendReqMu.Lock()
	t.mu.Lock()
	if t.closed {
		err := t.terminalErrLocked()
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		return nil, false, err
	}
	t.nextHostSeq++
	reqID := pluginapi.FormatRequestID('h', t.nextHostSeq)
	respCh := make(chan hostCallResult, 1)
	t.pending[reqID] = respCh
	t.mu.Unlock()

	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        op,
		TimeoutMs: timeoutMs,
		Body:      body,
	}
	if enqErr := t.writer.enqueue(env, control); enqErr != nil {
		t.mu.Lock()
		delete(t.pending, reqID)
		t.tombstones.add(reqID)
		closedNow := t.closed
		termErr := t.terminalErrLocked()
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		if closedNow {
			return nil, false, termErr
		}
		return nil, false, ToHostPluginErr(enqErr, pluginapi.CodeBusy)
	}
	t.sendReqMu.Unlock()

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return nil, false, resp.err
		}
		return resp.body, false, nil
	case <-t.closedCh:
		select {
		case resp := <-respCh:
			if resp.err != nil {
				return nil, false, resp.err
			}
			return resp.body, false, nil
		default:
			return nil, false, t.terminalErr()
		}
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			registered := t.handleLocalAbort(reqID, nil, nil)
			return nil, registered, pluginapi.NewError(pluginapi.CodeCancelled, "plugin request cancelled")
		}
		registered := t.handleLocalAbort(reqID, onCancelAck, onCancelTimeout)
		return nil, registered, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "plugin request deadline exceeded")
	case <-timer.C:
		registered := t.handleLocalAbort(reqID, onCancelAck, onCancelTimeout)
		return nil, registered, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "plugin request timed out")
	}
}

func (t *HostTransport) sendNotify(ctx context.Context, op pluginapi.Op, body json.RawMessage, control bool) error {
	if ctx != nil {
		if err := checkContextErr(ctx); err != nil {
			return err
		}
	}
	t.mu.Lock()
	if t.closed {
		err := t.terminalErrLocked()
		t.mu.Unlock()
		return err
	}
	t.mu.Unlock()

	env := pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   op,
		Body: body,
	}
	if err := t.writer.enqueue(env, control); err != nil {
		t.mu.Lock()
		closedNow := t.closed
		termErr := t.terminalErrLocked()
		t.mu.Unlock()
		if closedNow {
			return termErr
		}
		return ToHostPluginErr(err, pluginapi.CodeBusy)
	}
	return nil
}

// handleLocalAbort 将尚未终结的请求移入 tombstone 并发送精准 cancel；给了回调时登记取消宽限，插件回话或连接关闭都会撤掉它。
func (t *HostTransport) handleLocalAbort(reqID string, onCancelAck func(), onCancelTimeout func()) bool {
	registeredGrace := false
	t.mu.Lock()
	_, stillPending := t.pending[reqID]
	if stillPending {
		delete(t.pending, reqID)
		t.tombstones.add(reqID)
		if !t.closed && (onCancelAck != nil || onCancelTimeout != nil) {
			entry := &cancelGraceEntry{
				onAck:     onCancelAck,
				onTimeout: onCancelTimeout,
			}
			// 插件有没有回话只能按真实时间等，不跟熔断用的可替换时钟走。
			entry.timer = time.AfterFunc(t.cb.CancelGrace, func() {
				t.mu.Lock()
				cur, exists := t.cancelGraces[reqID]
				if exists && cur == entry {
					delete(t.cancelGraces, reqID)
				} else {
					exists = false
				}
				t.mu.Unlock()
				if exists && entry.onTimeout != nil {
					entry.onTimeout()
				}
			})
			t.cancelGraces[reqID] = entry
			registeredGrace = true
		}
	}
	t.mu.Unlock()

	if !stillPending {
		return false
	}
	// 非阻塞发送 cancel 通知，不因对端未读 stdin 卡住调用方。
	cancelBody, err := json.Marshal(pluginapi.CancelBody{RequestID: reqID})
	if err == nil {
		_ = t.writer.enqueue(pluginapi.Envelope{
			V:    pluginapi.ProtocolVersion,
			Kind: pluginapi.KindNotify,
			Op:   pluginapi.OpCancel,
			Body: cancelBody,
		}, true)
	}
	return registeredGrace
}

func checkContextErr(ctx context.Context) error {
	if ctx == nil || ctx.Err() == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "context deadline exceeded")
	}
	return pluginapi.NewError(pluginapi.CodeCancelled, "context cancelled")
}

func normalizeHostPluginErr(perr *pluginapi.Error) *pluginapi.Error {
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

// ToHostPluginErr 将任意 Go error 规整为带回退错误码的结构化 *pluginapi.Error。
func ToHostPluginErr(err error, fallback pluginapi.Code) *pluginapi.Error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return normalizeHostPluginErr(perr)
	}
	return pluginapi.NewError(fallback, fmt.Sprintf("%v", err))
}

// EffectiveBudgetMs 计算结合 ctx 截止时间与上限 capMs 的有效毫秒预算（已过期返回 0）。
func EffectiveBudgetMs(ctx context.Context, capMs int) int {
	if capMs <= 0 || capMs > pluginapi.MaxTimeoutMs {
		capMs = pluginapi.MaxTimeoutMs
	}
	if ctx == nil {
		return capMs
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return capMs
	}
	rem := time.Until(dl)
	if rem <= 0 {
		return 0
	}
	remMs := int(rem / time.Millisecond)
	if remMs < pluginapi.MinTimeoutMs {
		remMs = pluginapi.MinTimeoutMs
	}
	if remMs < capMs {
		return remMs
	}
	return capMs
}

func decodeStrictBody(raw json.RawMessage, dst any, errCode pluginapi.Code) error {
	if len(raw) == 0 || len(raw) > pluginapi.MaxFrameBytes {
		return pluginapi.NewError(errCode, "invalid json payload size")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return pluginapi.NewError(errCode, err.Error())
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return pluginapi.NewError(errCode, "trailing json data")
	}
	return nil
}
