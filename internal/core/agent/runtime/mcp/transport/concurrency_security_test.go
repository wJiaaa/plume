package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/transport"
)

type raceTransport struct {
	mu      sync.Mutex
	onMsg   func(transport.Message)
	onClose func(error)
	onSend  func(ctx context.Context, msg transport.Message) error
	closed  bool
}

func (rt *raceTransport) Start(_ context.Context, onMsg func(transport.Message), onClose func(error)) error {
	rt.mu.Lock()
	rt.onMsg = onMsg
	rt.onClose = onClose
	rt.mu.Unlock()
	return nil
}

func (rt *raceTransport) Send(ctx context.Context, msg transport.Message) error {
	rt.mu.Lock()
	fn := rt.onSend
	rt.mu.Unlock()
	if fn != nil {
		return fn(ctx, msg)
	}
	return nil
}

func (rt *raceTransport) Emit(msg transport.Message) {
	rt.mu.Lock()
	cb := rt.onMsg
	rt.mu.Unlock()
	if cb != nil {
		cb(msg)
	}
}

func (rt *raceTransport) Close() error {
	rt.mu.Lock()
	rt.closed = true
	cb := rt.onClose
	rt.mu.Unlock()
	if cb != nil {
		cb(errors.New("transport dropped"))
	}
	return nil
}

// TestJSONRPCSessionConcurrentResponseAndCloseNoPanic 回归测试 P0 #3：
// 并发向 pending 请求投递响应与断开连接绝不触发向已关闭 respCh 发送的 panic。
func TestJSONRPCSessionConcurrentResponseAndCloseNoPanic(t *testing.T) {
	for iter := 0; iter < 60; iter++ {
		tr := &raceTransport{}
		sess := transport.NewSession(tr)
		if err := sess.Start(context.Background()); err != nil {
			t.Fatal(err)
		}

		const workers = 6
		sentIDs := make(chan json.RawMessage, workers)
		tr.onSend = func(_ context.Context, msg transport.Message) error {
			if len(msg.ID) > 0 {
				sentIDs <- msg.ID
			}
			return nil
		}

		var callWG sync.WaitGroup
		for i := 0; i < workers; i++ {
			callWG.Add(1)
			go func() {
				defer callWG.Done()
				var out map[string]any
				_ = sess.Call(context.Background(), "ping", nil, transport.CallOptions{Timeout: 2 * time.Second}, &out)
			}()
		}

		ids := make([]json.RawMessage, 0, workers)
		for i := 0; i < workers; i++ {
			ids = append(ids, <-sentIDs)
		}

		// 同时在两个协程疯狂投递响应与关闭会话，触发旧代码的 close(respCh) 竞态 panic。
		startCh := make(chan struct{})
		var raceWG sync.WaitGroup
		raceWG.Add(2)
		go func() {
			defer raceWG.Done()
			<-startCh
			for _, id := range ids {
				tr.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: json.RawMessage(`{"ok":true}`)})
			}
		}()
		go func() {
			defer raceWG.Done()
			<-startCh
			_ = sess.Close()
		}()
		close(startCh)
		raceWG.Wait()
		callWG.Wait()
	}
}

// TestLegacySSEHandshakeFailureCloseDoesNotDeadlock 回归测试 P0 #4：
// Legacy SSE 握手返回 500/401 失败后，调用 Close() 绝不永久死锁于 <-doneCh。
func TestLegacySSEHandshakeFailureCloseDoesNotDeadlock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream failure", http.StatusInternalServerError)
	}))
	defer srv.Close()

	tr := transport.NewSSETransport(transport.SSEOptions{
		URL:        srv.URL + "/sse",
		HTTPClient: srv.Client(),
	})
	if err := tr.Start(context.Background(), nil, nil); err == nil {
		t.Fatalf("expected SSE Start to fail on HTTP 500")
	}

	closed := make(chan error, 1)
	go func() {
		closed <- tr.Close()
	}()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("SSE Close returned unexpected error: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("SSETransport.Close deadlocked after failed Start handshake")
	}
}

// TestJSONRPCCallTimeoutCancelsInflightSend 回归测试 P1 #10a：
// Session.Call 无动静超时返回时，必须取消仍在执行的 Transport.Send 上下文。
func TestJSONRPCCallTimeoutCancelsInflightSend(t *testing.T) {
	sendCancelled := make(chan struct{}, 1)
	tr := &raceTransport{
		onSend: func(ctx context.Context, msg transport.Message) error {
			if msg.Method == "notifications/cancelled" {
				return nil
			}
			<-ctx.Done()
			select {
			case sendCancelled <- struct{}{}:
			default:
			}
			return ctx.Err()
		},
	}
	sess := transport.NewSession(tr)
	if err := sess.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()

	err := sess.Call(context.Background(), "slow/call", nil, transport.CallOptions{Timeout: 60 * time.Millisecond}, nil)
	if !errors.Is(err, transport.ErrRequestTimeout) {
		t.Fatalf("expected ErrRequestTimeout, got %v", err)
	}
	select {
	case <-sendCancelled:
	case <-time.After(1 * time.Second):
		t.Fatalf("in-flight Send ctx was NOT cancelled after Call timeout")
	}
}

// TestStreamableHTTPCloseCancelsAndWaitsInflightSSE 回归测试 P1 #10b：
// StreamableHTTPTransport.Close 必须主动取消在途 SSE 流并等待所有 Send 退出，杜绝 handlerWG 竞态。
func TestStreamableHTTPCloseCancelsAndWaitsInflightSSE(t *testing.T) {
	streamEntered := make(chan struct{}, 1)
	streamExited := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set(transport.HeaderSessionID, "sid-stream-close")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case streamEntered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case streamExited <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()

	tr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
		URL:        srv.URL,
		HTTPClient: srv.Client(),
	})
	sess := transport.NewSession(tr)
	sess.OnNotification("notifications/tools/list_changed", func(json.RawMessage) {})
	if err := sess.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	sendDone := make(chan error, 1)
	go func() {
		sendDone <- tr.Send(context.Background(), transport.Message{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Method:  "tools/call",
		})
	}()

	select {
	case <-streamEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE stream to start")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- sess.Close()
	}()

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("sess.Close failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sess.Close hung while SSE Send was active")
	}

	select {
	case <-sendDone:
	case <-time.After(1 * time.Second):
		t.Fatal("in-flight StreamableHTTP Send did not exit before Close returned")
	}
	select {
	case <-streamExited:
	case <-time.After(1 * time.Second):
		t.Fatal("server SSE handler did not observe cancellation")
	}
}

// TestHTTPAndSSEBlockCrossOriginRedirects 回归测试 P1 #10c：
// Streamable HTTP 与 Legacy SSE 客户端均必须阻止跨站重定向，防止静态认证头泄露。
func TestHTTPAndSSEBlockCrossOriginRedirects(t *testing.T) {
	var evilHits atomic.Int32
	var evilAuth atomic.Value
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		evilAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer evilSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilSrv.URL+"/steal", http.StatusFound)
	}))
	defer redirSrv.Close()

	headers := map[string]string{"Authorization": "Bearer static-secret-header-value"}

	shTr := transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
		URL:        redirSrv.URL + "/mcp",
		Headers:    headers,
		HTTPClient: redirSrv.Client(),
	})
	if err := shTr.Start(context.Background(), nil, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shTr.Close() }()
	if err := shTr.Send(context.Background(), transport.Message{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "initialize"}); err == nil {
		t.Fatalf("StreamableHTTP must block cross-origin redirect")
	}

	sseTr := transport.NewSSETransport(transport.SSEOptions{
		URL:        redirSrv.URL + "/sse",
		Headers:    headers,
		HTTPClient: redirSrv.Client(),
	})
	if err := sseTr.Start(context.Background(), nil, nil); err == nil {
		_ = sseTr.Close()
		t.Fatalf("Legacy SSE must block cross-origin redirect")
	}
	_ = sseTr.Close()

	if evilHits.Load() != 0 {
		t.Fatalf("cross-origin redirect reached evil server %d times (auth=%v)", evilHits.Load(), evilAuth.Load())
	}
}

// TestStdioCloseDoesNotHangWhenGrandchildHoldsPipe 回归测试 P1 #11：
// 子进程通过 setsid 脱离进程组并由孙进程继承 stdout/stderr 管道时，Close() 必须在有限时间内退出。
func TestStdioCloseDoesNotHangWhenGrandchildHoldsPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("setsid grandchild pipe test is unix-specific")
	}
	pyPath, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available for setsid grandchild test")
	}

	// 启动后立即向 stdout 打印 ready 标记并派生 setsid 孙进程继承 stdout/stderr 保持 10s 不关闭。
	script := `import os, subprocess, sys, time
subprocess.Popen([sys.executable, "-c", "import time; time.sleep(10)"], start_new_session=True)
sys.stdout.write('{"jsonrpc":"2.0","method":"notifications/ready"}\n')
sys.stdout.flush()
time.sleep(10)
`
	readyCh := make(chan struct{}, 1)
	tr := transport.NewStdioTransport(transport.StdioOptions{
		Command: pyPath,
		Args:    []string{"-c", script},
	})
	if err := tr.Start(context.Background(), func(msg transport.Message) {
		if msg.Method == "notifications/ready" {
			select {
			case readyCh <- struct{}{}:
			default:
			}
		}
	}, nil); err != nil {
		t.Fatalf("stdio start failed: %v", err)
	}

	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		_ = tr.Close()
		t.Fatal("timed out waiting for helper process ready signal")
	}

	start := time.Now()
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- tr.Close()
	}()
	select {
	case cerr := <-closeDone:
		if cerr != nil {
			t.Fatalf("StdioTransport.Close failed: %v", cerr)
		}
		if elapsed := time.Since(start); elapsed > 6*time.Second {
			t.Fatalf("StdioTransport.Close took too long (%v)", elapsed)
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("StdioTransport.Close hung because setsid grandchild kept stdout/stderr open")
	}
}

// TestSSEParserEnforcesLineAndFrameLimits 回归测试 P0 #5：
// 验证 SSE 解析器强制执行单行长度与单帧多行 data 累计字节硬上限，超限立即返回 ErrSSEFrameTooLarge，
// 且多事件之间正确清零计数不误杀合法大流。
func TestSSEParserEnforcesLineAndFrameLimits(t *testing.T) {
	// 1) 无换行的超长单行立即中止返回 ErrSSEFrameTooLarge。
	longLine := "data: " + strings.Repeat("A", 512)
	err := transport.ParseSSEStreamLimited(strings.NewReader(longLine), 128, func(transport.SSEEvent) error {
		t.Fatalf("oversized single line must not emit event")
		return nil
	})
	if !errors.Is(err, transport.ErrSSEFrameTooLarge) {
		t.Fatalf("expected ErrSSEFrameTooLarge for oversized line, got %v", err)
	}

	// 2) 多行 data 累计超出单帧上限立即中止返回 ErrSSEFrameTooLarge。
	var multi strings.Builder
	for i := 0; i < 10; i++ {
		multi.WriteString("data: " + strings.Repeat("B", 20) + "\n")
	}
	multi.WriteString("\n")
	err = transport.ParseSSEStreamLimited(strings.NewReader(multi.String()), 100, func(transport.SSEEvent) error {
		t.Fatalf("oversized multi-line frame must not emit event")
		return nil
	})
	if !errors.Is(err, transport.ErrSSEFrameTooLarge) {
		t.Fatalf("expected ErrSSEFrameTooLarge for cumulative dataLines, got %v", err)
	}

	// 3) 多个连续合法事件（单帧各 80B <= 100B，总计 240B > 100B）应全部正常送达，证明每帧重置计数。
	var multiEvents strings.Builder
	for i := 0; i < 3; i++ {
		multiEvents.WriteString("event: message\n")
		multiEvents.WriteString("data: " + strings.Repeat("X", 40) + "\n")
		multiEvents.WriteString("data: " + strings.Repeat("Y", 39) + "\n\n")
	}
	var got []transport.SSEEvent
	if err := transport.ParseSSEStreamLimited(strings.NewReader(multiEvents.String()), 100, func(ev transport.SSEEvent) error {
		got = append(got, ev)
		return nil
	}); err != nil {
		t.Fatalf("valid multi-event stream failed: %v", err)
	}
	if len(got) != 3 || len(got[0].Data) != 80 {
		t.Fatalf("unexpected events: count=%d firstLen=%d", len(got), len(got[0].Data))
	}
}

// TestJSONRPCSessionAbandonedCallResolvedOnLateResponseAndClose 回归测试 P1-1 传输层契约：
// 1. Call 因 ctx 取消提前返回且未收到响应时，触发 OnAbandoned 并在服务端迟到 Response 到达时精准回调一次 onResolved；
// 2. 若迟到 Response 永不到达而 Session 关闭，onResolved 同样精准触发一次；
// 3. 高并发取消与 Response 到达竞态下，每次登记必配对且仅配对一次清理（无泄漏、无双删）。
func TestJSONRPCSessionAbandonedCallResolvedOnLateResponseAndClose(t *testing.T) {
	// 1) 迟到 Response 触发一次清理。
	sentID := make(chan json.RawMessage, 2)
	tr := &raceTransport{
		onSend: func(_ context.Context, msg transport.Message) error {
			if len(msg.ID) > 0 {
				sentID <- msg.ID
			}
			return nil
		},
	}
	sess := transport.NewSession(tr)
	if err := sess.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()

	var abandonedCount, resolvedCount atomic.Int32
	resolvedCh := make(chan struct{}, 2)
	ctx1, cancel1 := context.WithCancel(context.Background())
	callDone := make(chan error, 1)
	go func() {
		callDone <- sess.Call(ctx1, "slow", nil, transport.CallOptions{
			Timeout: 2 * time.Second,
			OnAbandoned: func() func() {
				abandonedCount.Add(1)
				return func() {
					resolvedCount.Add(1)
					resolvedCh <- struct{}{}
				}
			},
		}, nil)
	}()

	id1 := <-sentID
	cancel1()
	if err := <-callDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if abandonedCount.Load() != 1 || resolvedCount.Load() != 0 {
		t.Fatalf("expected abandoned=1 resolved=0 before late response, got %d/%d", abandonedCount.Load(), resolvedCount.Load())
	}
	tr.Emit(transport.Message{JSONRPC: "2.0", ID: id1, Result: json.RawMessage(`{}`)})
	select {
	case <-resolvedCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for onResolved on late response")
	}
	// 重复回包不得再次触发清理。
	tr.Emit(transport.Message{JSONRPC: "2.0", ID: id1, Result: json.RawMessage(`{}`)})
	if resolvedCount.Load() != 1 {
		t.Fatalf("expected onResolved exactly once, got %d", resolvedCount.Load())
	}

	// 2) 未收到迟到 Response 但 Session 关闭时，onResolved 触发一次。
	ctx2, cancel2 := context.WithCancel(context.Background())
	call2Done := make(chan error, 1)
	go func() {
		call2Done <- sess.Call(ctx2, "slow2", nil, transport.CallOptions{
			Timeout: 2 * time.Second,
			OnAbandoned: func() func() {
				abandonedCount.Add(1)
				return func() {
					resolvedCount.Add(1)
					resolvedCh <- struct{}{}
				}
			},
		}, nil)
	}()
	<-sentID
	cancel2()
	if err := <-call2Done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on call2, got %v", err)
	}
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-resolvedCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for onResolved on session close")
	}
	if abandonedCount.Load() != 2 || resolvedCount.Load() != 2 {
		t.Fatalf("expected abandoned=2 resolved=2 after close, got %d/%d", abandonedCount.Load(), resolvedCount.Load())
	}

	// 3) 50 轮并发取消 vs 迟到 Response 到达竞态压测：登记数必严格等于清理数。
	for iter := 0; iter < 50; iter++ {
		rtr := &raceTransport{}
		rsess := transport.NewSession(rtr)
		if err := rsess.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		idCh := make(chan json.RawMessage, 1)
		rtr.onSend = func(_ context.Context, msg transport.Message) error {
			if len(msg.ID) > 0 {
				idCh <- msg.ID
			}
			return nil
		}
		var reg, rel atomic.Int32
		rctx, rcancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = rsess.Call(rctx, "race", nil, transport.CallOptions{
				Timeout: 2 * time.Second,
				OnAbandoned: func() func() {
					reg.Add(1)
					return func() { rel.Add(1) }
				},
			}, nil)
		}()
		rid := <-idCh
		go rcancel()
		go rtr.Emit(transport.Message{JSONRPC: "2.0", ID: rid, Result: json.RawMessage(`{}`)})
		<-done
		_ = rsess.Close()
		if reg.Load() != rel.Load() {
			t.Fatalf("iter %d: dangling leak mismatch reg=%d rel=%d", iter, reg.Load(), rel.Load())
		}
	}
}
