package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type blockingHostWriteCloser struct {
	unblock chan struct{}
	writes  chan []byte
}

func (b *blockingHostWriteCloser) Write(p []byte) (int, error) {
	<-b.unblock
	cp := make([]byte, len(p))
	copy(cp, p)
	b.writes <- cp
	return len(p), nil
}

func (b *blockingHostWriteCloser) Close() error { return nil }

type pipeChild struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
	done   chan struct{}
}

func (p *pipeChild) PID() int              { return 999999 }
func (p *pipeChild) Stdin() io.WriteCloser { return p.stdin }
func (p *pipeChild) Stdout() io.ReadCloser { return p.stdout }
func (p *pipeChild) Stderr() io.ReadCloser { return p.stderr }
func (p *pipeChild) Kill() error {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	return nil
}
func (p *pipeChild) Wait() error {
	<-p.done
	return nil
}

type mockPipeHarness struct {
	tr     *HostTransport
	child  *pipeChild
	inR    *bufio.Reader
	outW   *io.PipeWriter
	errW   *io.PipeWriter
	outMu  sync.Mutex
	closed sync.Once
}

func newMockPipeHarness(t *testing.T, cb Callbacks) *mockPipeHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	ch := &pipeChild{stdin: inW, stdout: outR, stderr: errR, done: make(chan struct{})}
	tr := NewHostTransport(ch, cb)
	h := &mockPipeHarness{
		tr:    tr,
		child: ch,
		inR:   bufio.NewReaderSize(inR, 64*1024),
		outW:  outW,
		errW:  errW,
	}
	t.Cleanup(func() {
		h.close()
	})
	return h
}

func (h *mockPipeHarness) writePluginFrame(env pluginapi.Envelope) error {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	return pluginapi.WriteFrame(h.outW, env)
}

func (h *mockPipeHarness) close() {
	h.closed.Do(func() {
		h.tr.CloseClean()
		_ = h.outW.Close()
		_ = h.errW.Close()
		_ = h.child.Kill()
	})
}

func assertCode(t *testing.T, err error, want pluginapi.Code) *pluginapi.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", want)
	}
	var perr *pluginapi.Error
	if !errors.As(err, &perr) {
		t.Fatalf("expected *pluginapi.Error(%q), got %T: %v", want, err, err)
	}
	if perr.Code != want {
		t.Fatalf("error code = %q, want %q (msg=%q)", perr.Code, want, perr.Message)
	}
	return perr
}

// P0-3：验证宿主侧 writer 单 FIFO 顺序与并发 v2 请求线上序号严格递增。
func TestP0_3_HostWriterAndTransportStrictlyMonotoneFIFO(t *testing.T) {
	bw := &blockingHostWriteCloser{
		unblock: make(chan struct{}),
		writes:  make(chan []byte, 16),
	}
	w := newHostBoundedWriter(bw, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	if err := w.enqueue(pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpHello, TimeoutMs: 1000, Body: json.RawMessage(`{}`)}, true); err != nil {
		t.Fatal(err)
	}
	if err := w.enqueue(pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000, Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{}}`)}, false); err != nil {
		t.Fatal(err)
	}
	if err := w.enqueue(pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: "h:3", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)}, true); err != nil {
		t.Fatal(err)
	}
	close(bw.unblock)

	var gotIDs []string
	for i := 0; i < 3; i++ {
		raw := <-bw.writes
		env, err := pluginapi.DecodeFrame(raw[:len(raw)-1])
		if err != nil {
			t.Fatal(err)
		}
		gotIDs = append(gotIDs, env.ID)
	}
	if gotIDs[0] != "h:1" || gotIDs[1] != "h:2" || gotIDs[2] != "h:3" {
		t.Fatalf("host writer broke FIFO monotone order: got %v, want [h:1 h:2 h:3]", gotIDs)
	}

	h := newMockPipeHarness(t, Callbacks{PluginID: "p.mono", Generation: "inst:1"})
	const totalReqs = 24
	orderErr := make(chan error, 1)
	go func() {
		var lastSeq uint64
		for i := 0; i < totalReqs; i++ {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				orderErr <- err
				return
			}
			prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
			if !ok || prefix != 'h' || seq <= lastSeq {
				orderErr <- fmt.Errorf("wire order violated: prev=%d got=%q", lastSeq, env.ID)
				return
			}
			lastSeq = seq
			_ = h.writePluginFrame(pluginapi.Envelope{
				V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{}`),
			})
		}
		orderErr <- nil
	}()

	var wg sync.WaitGroup
	for i := 0; i < totalReqs; i++ {
		wg.Add(1)
		ctrl := i%2 == 0
		go func(isCtrl bool) {
			defer wg.Done()
			op := pluginapi.OpToolCall
			body := json.RawMessage(`{"callId":"h:1","tool":"echo","input":{}}`)
			if isCtrl {
				op = pluginapi.OpPing
				body = json.RawMessage(`{}`)
			}
			_, _, err := h.tr.Request(context.Background(), op, body, 2000, isCtrl, nil, nil)
			if err != nil {
				t.Errorf("concurrent request failed: %v", err)
			}
		}(ctrl)
	}
	wg.Wait()
	if err := <-orderErr; err != nil {
		t.Fatalf("transport concurrent wire sequence check failed: %v", err)
	}
}

// 验证宿主写队列字节配额由 pluginapi.MaxFrameBytes 派生，允许大能力响应入队且业务满载时不饿死控制帧。
func TestHostWriterCapsAndControlReserve(t *testing.T) {
	if hostWriterNormalMaxBytes < pluginapi.MaxFrameBytes+1 {
		t.Fatalf("hostWriterNormalMaxBytes=%d must accommodate MaxFrameBytes+1 (%d)", hostWriterNormalMaxBytes, pluginapi.MaxFrameBytes+1)
	}
	if hostWriterMaxBytes-hostWriterNormalMaxBytes != hostWriterReservedBytes {
		t.Fatalf("control reserve mismatch: max=%d normal=%d reserved=%d", hostWriterMaxBytes, hostWriterNormalMaxBytes, hostWriterReservedBytes)
	}

	entered := make(chan struct{})
	var enterOnce sync.Once
	bw := &blockingHostWriteCloser{
		unblock: make(chan struct{}),
		writes:  make(chan []byte, hostWriterMaxFrames+4),
	}
	origWrite := &notifyHostWriteCloser{
		inner:   bw,
		onWrite: func() { enterOnce.Do(func() { close(entered) }) },
	}
	w := newHostBoundedWriter(origWrite, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	normalEnv := pluginapi.Envelope{
		V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel,
		Body: json.RawMessage(`{"requestId":"h:1"}`),
	}
	if err := w.enqueue(normalEnv, false); err != nil {
		t.Fatalf("seed enqueue failed: %v", err)
	}
	<-entered

	// 填满普通业务帧上限后，业务帧返回 CodeBusy，但控制帧仍可凭借预留容量入队。
	for i := 0; i < hostWriterNormalMaxFrames; i++ {
		if err := w.enqueue(normalEnv, false); err != nil {
			t.Fatalf("normal enqueue %d failed: %v", i, err)
		}
	}
	assertCode(t, w.enqueue(normalEnv, false), pluginapi.CodeBusy)

	ctrlEnv := pluginapi.Envelope{
		V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: "h:99", Op: pluginapi.OpPing, TimeoutMs: 1000,
		Body: json.RawMessage(`{}`),
	}
	if err := w.enqueue(ctrlEnv, true); err != nil {
		t.Fatalf("control frame must not be starved when business queue is full: %v", err)
	}
	close(bw.unblock)

	total := hostWriterNormalMaxFrames + 2
	var last pluginapi.Envelope
	for i := 0; i < total; i++ {
		raw := <-bw.writes
		env, err := pluginapi.DecodeFrame(raw[:len(raw)-1])
		if err != nil {
			t.Fatalf("decode frame %d failed: %v", i, err)
		}
		last = env
	}
	if last.ID != "h:99" {
		t.Fatalf("expected control frame last in FIFO order, got %+v", last)
	}
}

type notifyHostWriteCloser struct {
	inner   *blockingHostWriteCloser
	onWrite func()
}

func (n *notifyHostWriteCloser) Write(p []byte) (int, error) {
	if n.onWrite != nil {
		n.onWrite()
	}
	return n.inner.Write(p)
}

func (n *notifyHostWriteCloser) Close() error { return n.inner.Close() }

// 验证四通道多路并发出站 RPC（多路 CallTool + Intercept + InvokeUIRPC + SendUIAction + CallService）
// 以及单请求精准取消 + tombstone 吸收晚回包，不波及其他在途请求。
func TestConcurrentFourChannelRPCAndPreciseCancel(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.mux", Generation: "inst:1"})

	cancelObserved := make(chan string, 2)
	allArrived := make(chan struct{})
	releaseRest := make(chan struct{})

	go func() {
		var (
			mu       sync.Mutex
			inFlight = make(map[string]pluginapi.Envelope)
			slowID   string
			signaled bool
		)
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind == pluginapi.KindNotify && env.Op == pluginapi.OpCancel {
				cb, derr := pluginapi.DecodeCancelBody(env.Body)
				if derr == nil {
					cancelObserved <- cb.RequestID
					// 模拟对端在收到 cancel 后发出晚回包，检验宿主 tombstone 静默吸收。
					_ = h.writePluginFrame(pluginapi.Envelope{
						V:     pluginapi.ProtocolVersion,
						Kind:  pluginapi.KindResponse,
						ID:    cb.RequestID,
						OK:    pluginapi.BoolPtr(false),
						Error: pluginapi.NewError(pluginapi.CodeCancelled, "late ack"),
					})
					close(releaseRest)
				}
				continue
			}
			if env.Kind != pluginapi.KindRequest {
				continue
			}
			mu.Lock()
			inFlight[env.ID] = env
			if env.Op == pluginapi.OpToolCall && strings.Contains(string(env.Body), `"slow_tool"`) {
				slowID = env.ID
			}
			if len(inFlight) == 6 && !signaled {
				signaled = true
				close(allArrived)
			}
			mu.Unlock()

			go func(e pluginapi.Envelope) {
				<-releaseRest
				mu.Lock()
				isSlow := e.ID == slowID
				mu.Unlock()
				if isSlow {
					return
				}
				var body json.RawMessage
				switch e.Op {
				case pluginapi.OpToolCall:
					body = json.RawMessage(`{"content":"fast-done"}`)
				case pluginapi.OpHookIntercept:
					body = json.RawMessage(`{"action":"allow"}`)
				case pluginapi.OpUIRPC:
					body = json.RawMessage(`{"result":{"ok":true}}`)
				case pluginapi.OpUIAction:
					body = json.RawMessage(`{}`)
				case pluginapi.OpServiceCall:
					body = json.RawMessage(`{"data":{"pong":1}}`)
				default:
					body = json.RawMessage(`{}`)
				}
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: e.ID, OK: pluginapi.BoolPtr(true), Body: body,
				})
			}(env)
		}
	}()

	slowCtx, cancelSlow := context.WithCancel(context.Background())
	defer cancelSlow()

	var (
		wg      sync.WaitGroup
		slowErr error
		fastRes pluginapi.ToolResult
		fastErr error
		icRes   pluginapi.HookInterceptResponse
		icErr   error
		rpcRes  pluginapi.UIRPCResponse
		rpcErr  error
		actErr  error
		svcRes  pluginapi.ServiceCallResponse
		svcErr  error
	)

	wg.Add(6)
	go func() {
		defer wg.Done()
		_, slowErr = h.tr.CallTool(slowCtx, pluginapi.ToolCall{CallID: "call-slow", Tool: "slow_tool", Input: json.RawMessage(`{}`)}, nil)
	}()
	go func() {
		defer wg.Done()
		fastRes, fastErr = h.tr.CallTool(context.Background(), pluginapi.ToolCall{CallID: "call-fast", Tool: "fast_tool", Input: json.RawMessage(`{}`)}, nil)
	}()
	go func() {
		defer wg.Done()
		icRes, icErr = h.tr.Intercept(context.Background(), pluginapi.HookInterceptRequest{
			Hook:    pluginapi.InterceptPromptSubmit,
			Phase:   pluginapi.PhaseBefore,
			Payload: json.RawMessage(`{"text":"hi"}`),
		})
	}()
	go func() {
		defer wg.Done()
		rpcRes, rpcErr = h.tr.InvokeUIRPC(context.Background(), pluginapi.UIRPCRequest{
			SurfaceID: "surf-1", Method: "refresh", Args: json.RawMessage(`{}`),
		})
	}()
	go func() {
		defer wg.Done()
		actErr = h.tr.SendUIAction(context.Background(), pluginapi.UIActionRequest{
			SurfaceID: "surf-1", ActionID: "save", Payload: json.RawMessage(`{}`),
		})
	}()
	go func() {
		defer wg.Done()
		svcRes, svcErr = h.tr.CallService(context.Background(), pluginapi.ServiceCallRequest{
			Service: "auth.tokens", Method: "ping", Payload: json.RawMessage(`{}`),
		})
	}()

	select {
	case <-allArrived:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for 6 concurrent requests to reach plugin")
	}

	cancelSlow()
	select {
	case cid := <-cancelObserved:
		if !strings.HasPrefix(cid, "h:") {
			t.Fatalf("unexpected cancelled id %q", cid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancel notify")
	}

	wg.Wait()
	assertCode(t, slowErr, pluginapi.CodeCancelled)
	if fastErr != nil || fastRes.Content != "fast-done" {
		t.Fatalf("fast CallTool failed: res=%+v err=%v", fastRes, fastErr)
	}
	if icErr != nil || icRes.Action != "allow" {
		t.Fatalf("Intercept failed: res=%+v err=%v", icRes, icErr)
	}
	if rpcErr != nil || string(rpcRes.Result) != `{"ok":true}` {
		t.Fatalf("InvokeUIRPC failed: res=%+v err=%v", rpcRes, rpcErr)
	}
	if actErr != nil {
		t.Fatalf("SendUIAction failed: %v", actErr)
	}
	if svcErr != nil || string(svcRes.Data) != `{"pong":1}` {
		t.Fatalf("CallService failed: res=%+v err=%v", svcRes, svcErr)
	}
}

// 验证 CallTool 接收 tool.progress 流式回调并续期活动计时器，以及静默超时触发 cancel。
func TestCallToolProgressStreamingAndTimerRenewal(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.prog", Generation: "inst:1"})
	h.tr.toolIdleTimeout = 100 * time.Millisecond

	cancelCh := make(chan string, 1)
	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind == pluginapi.KindNotify && env.Op == pluginapi.OpCancel {
				if cb, derr := pluginapi.DecodeCancelBody(env.Body); derr == nil {
					cancelCh <- cb.RequestID
				}
				continue
			}
			if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpToolCall {
				continue
			}
			tc, err := pluginapi.DecodeToolCall(env.Body)
			if err != nil {
				continue
			}
			if tc.Tool == "stream_ok" {
				go func(id, callID string) {
					ticker := time.NewTicker(35 * time.Millisecond)
					defer ticker.Stop()
					for step := 1; step <= 5; step++ {
						<-ticker.C
						pb, _ := json.Marshal(pluginapi.ToolProgress{
							CallID:  callID,
							Stage:   fmt.Sprintf("step-%d", step),
							Percent: float64(step * 20),
						})
						_ = h.writePluginFrame(pluginapi.Envelope{
							V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpToolProgress, Body: pb,
						})
					}
					_ = h.writePluginFrame(pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: id, OK: pluginapi.BoolPtr(true),
						Body: json.RawMessage(`{"content":"streamed-complete"}`),
					})
				}(env.ID, tc.CallID)
			}
		}
	}()

	var (
		progMu sync.Mutex
		stages []string
	)
	res, err := h.tr.CallTool(context.Background(), pluginapi.ToolCall{
		CallID: "call-stream-1",
		Tool:   "stream_ok",
		Input:  json.RawMessage(`{}`),
	}, func(p pluginapi.ToolProgress) {
		progMu.Lock()
		stages = append(stages, p.Stage)
		progMu.Unlock()
	})
	if err != nil {
		t.Fatalf("streamed CallTool should succeed via progress renewal, got %v", err)
	}
	if res.Content != "streamed-complete" {
		t.Fatalf("unexpected content %q", res.Content)
	}
	progMu.Lock()
	gotStages := strings.Join(stages, ",")
	progMu.Unlock()
	if gotStages != "step-1,step-2,step-3,step-4,step-5" {
		t.Fatalf("progress stages = %q, want step-1..step-5", gotStages)
	}

	_, err = h.tr.CallTool(context.Background(), pluginapi.ToolCall{
		CallID: "call-hang-1",
		Tool:   "silent_hang",
		Input:  json.RawMessage(`{}`),
	}, nil)
	assertCode(t, err, pluginapi.CodeDeadlineExceeded)
	select {
	case cid := <-cancelCh:
		if !strings.HasPrefix(cid, "h:") {
			t.Fatalf("expected h: cancel id, got %q", cid)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cancel after idle timeout")
	}
}
