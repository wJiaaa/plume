// peer_outbound.go 实现插件端向宿主发起的通用双向 RPC 请求、精准取消、通知发送与错误脱敏。
package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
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

	// 因为交互式审批卡与提问卡的等待时长由宿主会话策略控制，所以对交互式能力调用免除本地帧级墙钟超时，
	// 仅绑定调用方 ctx（显式取消或自定义截止时间）与插件会话连接存活。
	var timerC <-chan time.Time
	if !isInteractiveCapabilityBody(op, body) {
		timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
		defer timer.Stop()
		timerC = timer.C
	}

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
	case <-timerC:
		p.cancelOutbound(reqID)
		return nil, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request timed out")
	case <-p.sessionCtx.Done():
		p.cancelOutbound(reqID)
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session closed")
	}
}

func isInteractiveCapabilityBody(op pluginapi.Op, body json.RawMessage) bool {
	if op != pluginapi.OpCapabilityRequest || len(body) == 0 {
		return false
	}
	var head struct {
		Capability pluginapi.Capability `json:"capability"`
	}
	if json.Unmarshal(body, &head) != nil {
		return false
	}
	switch head.Capability {
	case pluginapi.CapApprovalRequest, pluginapi.CapApprovalAskLayer, pluginapi.CapHumanRequest:
		return true
	default:
		return false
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

const (
	maxEarlyProcBuckets = 64
	maxEarlyProcEvents  = 256
)

type procEventBucket struct {
	listeners map[uint64]func(pluginapi.ProcessStdioEvent)
	pending   []pluginapi.ProcessStdioEvent
	head      int
	draining  bool
	hadSub    bool
}

func (b *procEventBucket) pendingLen() int { return len(b.pending) - b.head }

func (b *procEventBucket) clearPending() {
	b.pending = nil
	b.head = 0
}

func (b *procEventBucket) popPending() pluginapi.ProcessStdioEvent {
	ev := b.pending[b.head]
	b.pending[b.head] = pluginapi.ProcessStdioEvent{}
	b.head++
	if b.head == len(b.pending) {
		b.clearPending()
	} else if b.head >= 64 && b.head*2 >= len(b.pending) {
		n := copy(b.pending, b.pending[b.head:])
		clear(b.pending[n:])
		b.pending = b.pending[:n]
		b.head = 0
	}
	return ev
}

func (st *engineProcState) removeEarlyOrderLocked(procID string) {
	for i, id := range st.earlyOrder {
		if id == procID {
			copy(st.earlyOrder[i:], st.earlyOrder[i+1:])
			st.earlyOrder[len(st.earlyOrder)-1] = ""
			st.earlyOrder = st.earlyOrder[:len(st.earlyOrder)-1]
			return
		}
	}
}

func (st *engineProcState) startDrainLocked(procID string, bucket *procEventBucket) {
	if st.closed || st.isStopped() || bucket.draining || bucket.pendingLen() == 0 || len(bucket.listeners) == 0 {
		return
	}
	bucket.draining = true
	if st.wg != nil {
		st.wg.Add(1)
	}
	go st.drainProcBucket(procID, bucket)
}

func (st *engineProcState) subscribeProc(procID string, fn func(pluginapi.ProcessStdioEvent)) func() {
	st.mu.Lock()
	if st.closed || st.isStopped() {
		st.mu.Unlock()
		return func() {}
	}
	st.nextListener++
	id := st.nextListener
	bucket := st.procBuckets[procID]
	if bucket == nil {
		bucket = &procEventBucket{listeners: make(map[uint64]func(pluginapi.ProcessStdioEvent))}
		st.procBuckets[procID] = bucket
	} else if !bucket.hadSub {
		st.removeEarlyOrderLocked(procID)
	}
	bucket.listeners[id] = fn
	bucket.hadSub = true
	// 异步启动单 procID 保序投递协程，确保 OnEvent 先返回 unsub 且回调内调用 Host.Capability 绝不阻塞 runReadLoop。
	st.startDrainLocked(procID, bucket)
	st.mu.Unlock()

	return func() {
		st.mu.Lock()
		if cur := st.procBuckets[procID]; cur != nil {
			delete(cur.listeners, id)
			if len(cur.listeners) == 0 && !cur.draining {
				cur.clearPending()
				delete(st.procBuckets, procID)
				st.removeEarlyOrderLocked(procID)
			}
		}
		st.mu.Unlock()
	}
}

func (st *engineProcState) dispatchProcEvent(ev pluginapi.ProcessStdioEvent) {
	st.mu.Lock()
	if st.closed || st.isStopped() {
		st.mu.Unlock()
		return
	}
	bucket := st.procBuckets[ev.ProcID]
	if bucket == nil {
		bucket = &procEventBucket{listeners: make(map[uint64]func(pluginapi.ProcessStdioEvent))}
		st.procBuckets[ev.ProcID] = bucket
		st.earlyOrder = append(st.earlyOrder, ev.ProcID)
		for len(st.earlyOrder) > maxEarlyProcBuckets {
			oldest := st.earlyOrder[0]
			st.earlyOrder = st.earlyOrder[1:]
			if b := st.procBuckets[oldest]; b != nil && !b.hadSub && !b.draining {
				delete(st.procBuckets, oldest)
			}
		}
	}
	if !bucket.hadSub {
		if len(bucket.pending) < maxEarlyProcEvents {
			bucket.pending = append(bucket.pending, ev)
		} else if ev.Kind == "exit" || ev.Kind == "error" {
			bucket.pending[len(bucket.pending)-1] = ev
		}
		st.mu.Unlock()
		return
	}
	if len(bucket.listeners) == 0 {
		if !bucket.draining {
			delete(st.procBuckets, ev.ProcID)
		}
		st.mu.Unlock()
		return
	}
	bucket.pending = append(bucket.pending, ev)
	st.startDrainLocked(ev.ProcID, bucket)
	st.mu.Unlock()
}

func (st *engineProcState) drainProcBucket(procID string, bucket *procEventBucket) {
	if st.wg != nil {
		defer st.wg.Done()
	}
	for {
		st.mu.Lock()
		if st.closed || st.isStopped() || bucket.pendingLen() == 0 || len(bucket.listeners) == 0 {
			if st.closed || st.isStopped() || len(bucket.listeners) == 0 {
				bucket.clearPending()
			}
			bucket.draining = false
			if (st.closed || st.isStopped() || len(bucket.listeners) == 0) && bucket.hadSub && st.procBuckets[procID] == bucket {
				delete(st.procBuckets, procID)
			}
			st.mu.Unlock()
			return
		}
		ev := bucket.popPending()
		ids := make([]uint64, 0, len(bucket.listeners))
		for id := range bucket.listeners {
			ids = append(ids, id)
		}
		if len(ids) > 1 {
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		}
		st.mu.Unlock()

		for _, id := range ids {
			st.mu.Lock()
			if st.closed || st.isStopped() {
				st.mu.Unlock()
				break
			}
			fn, ok := bucket.listeners[id]
			st.mu.Unlock()
			if !ok {
				continue
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						reportRecoveredPanic(st.panicOut, "proc.stdio_listener", r)
					}
				}()
				fn(ev)
			}()
		}
	}
}
