// 宿主侧出站握手协商、单次 RPC 调度与取消宽限处理。
package pluginhost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func (t *hostTransport) handshake(ctx context.Context, manifest pluginapi.Manifest, manifestSHA256 string, hostAPI pluginapi.VersionRange) (pluginapi.Version, error) {
	wantVersion, err := pluginapi.Negotiate(hostAPI, manifest.API)
	if err != nil {
		return pluginapi.Version{}, err
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to generate handshake nonce")
	}
	nonce := hex.EncodeToString(nonceBytes)

	body, err := json.Marshal(pluginapi.HelloRequest{
		PluginID:       manifest.ID,
		PluginVersion:  manifest.Version,
		ManifestSHA256: manifestSHA256,
		API:            hostAPI,
		Nonce:          nonce,
	})
	if err != nil {
		return pluginapi.Version{}, err
	}

	budget := effectiveBudgetMs(ctx, handshakeBudgetMs)
	if budget <= 0 {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "handshake budget exceeded")
	}
	respBody, _, err := t.request(ctx, pluginapi.OpHello, body, budget, true, nil, nil)
	if err != nil {
		return pluginapi.Version{}, err
	}
	hr, err := pluginapi.DecodeHelloResponse(respBody)
	if err != nil {
		return pluginapi.Version{}, err
	}
	if hr.PluginID != manifest.ID ||
		hr.PluginVersion != manifest.Version ||
		hr.ManifestSHA256 != manifestSHA256 ||
		hr.Nonce != nonce ||
		hr.Selected != wantVersion {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeProtocolError, "handshake response mismatch")
	}
	return hr.Selected, nil
}

// request 发起宿主到插件的单次请求；当 ctx 取消或超时时立即完成本地返回、非阻塞发 cancel，并设置 250ms 回执宽限。
// 返回值 localAborted 为 true 仅当本次调用确由宿主本地取消/超时且已登记 cancel 宽限；
// 若对端在截止前直接返回了终态响应（包括对端返回的 deadline_exceeded/cancelled 错误），localAborted 恒为 false。
func (t *hostTransport) request(
	ctx context.Context,
	op pluginapi.Op,
	body json.RawMessage,
	timeoutMs int,
	control bool,
	onCancelAck func(),
	onCancelTimeout func(),
) (json.RawMessage, bool, error) {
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

	if op == pluginapi.OpToolCall {
		t.activeToolCallID = reqID
	} else if op == pluginapi.OpUIAction {
		t.activeUIActionID = reqID
	}
	t.mu.Unlock()

	if op == pluginapi.OpToolCall {
		var tc pluginapi.ToolCall
		if err := json.Unmarshal(body, &tc); err == nil {
			tc.CallID = reqID
			if reencoded, merr := json.Marshal(tc); merr == nil {
				body = reencoded
			}
		}
	}

	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        op,
		TimeoutMs: timeoutMs,
		Body:      body,
	}
	enqErr := t.writer.enqueue(env, control)
	if enqErr != nil {
		t.mu.Lock()
		delete(t.pending, reqID)
		t.tombstones.add(reqID)
		if t.activeToolCallID == reqID {
			t.activeToolCallID = ""
		}
		if t.activeUIActionID == reqID {
			t.activeUIActionID = ""
		}
		closedNow := t.closed
		termErr := t.terminalErrLocked()
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		if closedNow {
			return nil, false, termErr
		}
		return nil, false, toHostPluginErr(enqErr, pluginapi.CodeBusy)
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
		registered := t.handleLocalAbort(reqID, onCancelAck, onCancelTimeout)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, registered, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "plugin request deadline exceeded")
		}
		return nil, registered, pluginapi.NewError(pluginapi.CodeCancelled, "plugin request cancelled")
	case <-timer.C:
		registered := t.handleLocalAbort(reqID, onCancelAck, onCancelTimeout)
		return nil, registered, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "plugin request timed out")
	}
}

// handleLocalAbort 将尚未终结的请求移入 tombstone 并登记 250ms 取消宽限。
// 仅当确实登记了 cancelGrace 回调时返回 true。
func (t *hostTransport) handleLocalAbort(reqID string, onCancelAck func(), onCancelTimeout func()) bool {
	registeredGrace := false
	t.mu.Lock()
	_, stillPending := t.pending[reqID]
	if stillPending {
		delete(t.pending, reqID)
		t.tombstones.add(reqID)
		if t.activeToolCallID == reqID {
			t.activeToolCallID = ""
		}
		if t.activeUIActionID == reqID {
			t.activeUIActionID = ""
		}
		if !t.closed && (onCancelAck != nil || onCancelTimeout != nil) {
			entry := &cancelGraceEntry{
				onAck:     onCancelAck,
				onTimeout: onCancelTimeout,
			}
			entry.timer = time.AfterFunc(t.cb.cancelGrace, func() {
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

func toHostPluginErr(err error, fallback pluginapi.Code) *pluginapi.Error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return perr
	}
	return pluginapi.NewError(fallback, fmt.Sprintf("%v", err))
}

func effectiveBudgetMs(ctx context.Context, capMs int) int {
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
