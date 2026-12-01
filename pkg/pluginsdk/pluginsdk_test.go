package pluginsdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const testManifestSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const testNonce = "0123456789abcdef0123456789abcdef"

var (
	testEmptyObjectSpec = pluginapi.ObjectSpec{Type: "object"}
	testEchoTextSpec    = pluginapi.ObjectSpec{
		Type:       "object",
		Properties: map[string]pluginapi.FieldSpec{"text": {Type: "string"}},
		Required:   []string{"text"},
	}
)

type pipeHarness struct {
	t      *testing.T
	hostW  *io.PipeWriter
	hostR  *bufio.Reader
	done   chan struct{}
	errMu  struct{ err error }
	cancel context.CancelFunc
}

func startServer(t *testing.T, srv *Server) *pipeHarness {
	t.Helper()
	h2pR, h2pW := io.Pipe()
	p2hR, p2hW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	h := &pipeHarness{
		t:      t,
		hostW:  h2pW,
		hostR:  bufio.NewReader(p2hR),
		done:   done,
		cancel: cancel,
	}
	go func() {
		defer close(done)
		h.errMu.err = srv.Serve(ctx, h2pR, p2hW)
		_ = p2hW.Close()
	}()
	t.Cleanup(func() {
		cancel()
		_ = h2pW.Close()
		_ = p2hR.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Errorf("server did not stop in cleanup")
		}
	})
	return h
}

func (h *pipeHarness) send(env pluginapi.Envelope) {
	h.t.Helper()
	if err := pluginapi.WriteFrame(h.hostW, env); err != nil {
		h.t.Fatalf("WriteFrame failed: %v", err)
	}
}

func (h *pipeHarness) read() pluginapi.Envelope {
	h.t.Helper()
	env, err := pluginapi.ReadFrame(h.hostR)
	if err != nil {
		h.t.Fatalf("ReadFrame failed: %v", err)
	}
	return env
}

func (h *pipeHarness) handshake(id, version string) pluginapi.HelloResponse {
	h.t.Helper()
	body, _ := json.Marshal(pluginapi.HelloRequest{
		PluginID:       id,
		PluginVersion:  version,
		ManifestSHA256: testManifestSHA,
		API:            pluginapi.V1Range,
		Nonce:          testNonce,
	})
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpHello, TimeoutMs: 3000, Body: body,
	})
	resp := h.read()
	if resp.Kind != pluginapi.KindResponse || resp.ID != "h:1" || resp.OK == nil || !*resp.OK {
		h.t.Fatalf("hello failed: %+v err=%+v", resp, resp.Error)
	}
	hr, err := pluginapi.DecodeHelloResponse(resp.Body)
	if err != nil {
		h.t.Fatalf("DecodeHelloResponse failed: %v", err)
	}
	return hr
}

func TestServerHandshakeToolPingBusyCancelPanicAndShutdown(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "fixture.example",
		Version: "1.0.0",
		API:     pluginapi.V1Range,
	})

	blockStarted := make(chan struct{})
	blockCancelled := make(chan struct{})
	if err := srv.ToolWithSchema("echo", testEchoTextSpec, func(ctx context.Context, call pluginapi.ToolCall, host Host) (pluginapi.ToolResult, error) {
		return pluginapi.ToolResult{Output: call.Input}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.ToolWithSchema("wait", testEmptyObjectSpec, func(ctx context.Context, call pluginapi.ToolCall, host Host) (pluginapi.ToolResult, error) {
		close(blockStarted)
		<-ctx.Done()
		close(blockCancelled)
		return pluginapi.ToolResult{}, ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.ToolWithSchema("boom", testEmptyObjectSpec, func(ctx context.Context, call pluginapi.ToolCall, host Host) (pluginapi.ToolResult, error) {
		panic("secret stack value")
	}); err != nil {
		t.Fatal(err)
	}
	var gotHook pluginapi.HookEvent
	if err := srv.On(pluginapi.HookSessionOpened, func(ctx context.Context, ev pluginapi.HookEvent) error {
		gotHook = ev
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var gotAction uischema.ActionEvent
	if err := srv.OnAction(func(ctx context.Context, ev uischema.ActionEvent, host Host) error {
		gotAction = ev
		// ui.action 中不应允许发起 capability.request。
		if _, err := host.Request(ctx, pluginapi.CapWorkspaceRead, json.RawMessage(`{}`)); err == nil {
			t.Errorf("capability.request must be rejected inside ui.action")
		}
		return host.Publish(ctx, 2, uischema.Document{
			SchemaVersion: 1, Kind: uischema.KindCard, ID: "c1", Title: "已处理",
			Body: []uischema.Block{{Kind: uischema.BlockText, Text: "ok"}},
		})
	}); err != nil {
		t.Fatal(err)
	}

	h := startServer(t, srv)
	hr := h.handshake("fixture.example", "1.0.0")
	if hr.Selected != (pluginapi.Version{Major: 1, Minor: 0}) || hr.Nonce != testNonce || hr.ManifestSHA256 != testManifestSHA {
		t.Fatalf("unexpected hello response: %+v", hr)
	}

	// 1. 正常 tool.call。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{"text":"Plume"}}`),
	})
	resp := h.read()
	if resp.ID != "h:2" || !*resp.OK || string(resp.Body) != `{"output":{"text":"Plume"}}` {
		t.Fatalf("unexpected echo resp: %+v", resp)
	}

	// 2. 启动阻塞调用，验证单并发 busy、独立读循环 ping 畅通与 cancel 精确取消。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:3", Op: pluginapi.OpToolCall, TimeoutMs: 10000,
		Body: json.RawMessage(`{"callId":"h:3","tool":"wait","input":{}}`),
	})
	<-blockStarted

	// 并发第二调用立即返 busy。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:4", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"h:4","tool":"echo","input":{"text":"second"}}`),
	})
	busyResp := h.read()
	if busyResp.ID != "h:4" || *busyResp.OK || busyResp.Error == nil || busyResp.Error.Code != pluginapi.CodeBusy || !busyResp.Error.Retryable || busyResp.Error.RetryAfterMs != 100 {
		t.Fatalf("expected busy response, got %+v err=%+v", busyResp, busyResp.Error)
	}

	// 阻塞调用进行中，ping 仍能无阻塞响应。
	h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:5", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	pingResp := h.read()
	if pingResp.ID != "h:5" || !*pingResp.OK {
		t.Fatalf("ping failed while tool blocked: %+v", pingResp)
	}

	// 发送 cancel 通知取消 h:3。
	h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel, Body: json.RawMessage(`{"requestId":"h:3"}`)})
	<-blockCancelled
	cancelResp := h.read()
	if cancelResp.ID != "h:3" || *cancelResp.OK || cancelResp.Error.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected cancelled for h:3, got %+v err=%+v", cancelResp, cancelResp.Error)
	}

	// 3. panic 转为受控 handler_error，不泄漏 secret。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:6", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"h:6","tool":"boom","input":{}}`),
	})
	boomResp := h.read()
	if boomResp.ID != "h:6" || *boomResp.OK || boomResp.Error.Code != pluginapi.CodeHandlerError || boomResp.Error.Message != "handler panicked" {
		t.Fatalf("expected sanitized handler_error, got %+v err=%+v", boomResp, boomResp.Error)
	}

	// 4. 未知 op 返回 unsupported。
	h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:7", Op: "unknown.op", TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	unsupResp := h.read()
	if unsupResp.ID != "h:7" || *unsupResp.OK || unsupResp.Error.Code != pluginapi.CodeUnsupported {
		t.Fatalf("expected unsupported, got %+v err=%+v", unsupResp, unsupResp.Error)
	}

	// 5. hook.event 分派。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:8", Op: pluginapi.OpHookEvent, TimeoutMs: 500,
		Body: json.RawMessage(`{"name":"session.opened","eventId":"e1","sessionRef":"s1"}`),
	})
	hookResp := h.read()
	if hookResp.ID != "h:8" || !*hookResp.OK || gotHook.SessionRef != "s1" {
		t.Fatalf("hook failed: %+v got=%+v", hookResp, gotHook)
	}

	// 6. ui.action 分派与 ui.publish 自动绑定 parentId=h:9。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:9", Op: pluginapi.OpUIAction, TimeoutMs: 2000,
		Body: json.RawMessage(`{"documentId":"c1","revision":1,"actionId":"ok","values":{}}`),
	})
	pubFrame := h.read()
	if pubFrame.Kind != pluginapi.KindNotify || pubFrame.Op != pluginapi.OpUIPublish {
		t.Fatalf("expected ui.publish notify, got %+v", pubFrame)
	}
	pubBody, err := pluginapi.DecodeUIPublishBody(pubFrame.Body)
	if err != nil || pubBody.ParentID != "h:9" || pubBody.Revision != 2 {
		t.Fatalf("unexpected ui.publish body: %+v err=%v", pubBody, err)
	}
	actResp := h.read()
	if actResp.ID != "h:9" || !*actResp.OK || gotAction.ActionID != "ok" {
		t.Fatalf("ui.action failed: %+v got=%+v", actResp, gotAction)
	}

	// 7. shutdown 优雅返回 nil。
	h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:10", Op: pluginapi.OpShutdown, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	shutResp := h.read()
	if shutResp.ID != "h:10" || !*shutResp.OK {
		t.Fatalf("shutdown resp unexpected: %+v", shutResp)
	}
	select {
	case <-h.done:
		if h.errMu.err != nil {
			t.Fatalf("expected nil Serve error after shutdown, got %v", h.errMu.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not exit after shutdown")
	}
}

func TestServerCapabilityRequestCancelAndTombstone(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.cap", Version: "1.0.0", API: pluginapi.V1Range})
	if err := srv.ToolWithSchema("req_cap", testEmptyObjectSpec, func(ctx context.Context, call pluginapi.ToolCall, host Host) (pluginapi.ToolResult, error) {
		cctx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
		defer cancel()
		_, err := host.Request(cctx, pluginapi.CapWorkspaceRead, json.RawMessage(`{}`))
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeDeadlineExceeded {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected cap error")
		}
		return pluginapi.ToolResult{Output: json.RawMessage(`{"timed_out":true}`)}, nil
	}); err != nil {
		t.Fatal(err)
	}

	h := startServer(t, srv)
	h.handshake("fixture.cap", "1.0.0")

	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"h:2","tool":"req_cap","input":{}}`),
	})

	// 收到插件发出的 capability.request (p:1)，故意不回，等插件超时发 cancel(p:1)。
	capReq := h.read()
	if capReq.Kind != pluginapi.KindRequest || capReq.ID != "p:1" || capReq.Op != pluginapi.OpCapabilityRequest {
		t.Fatalf("expected p:1 capability.request, got %+v", capReq)
	}
	decodedCap, err := pluginapi.DecodeCapabilityRequest(capReq.Body)
	if err != nil || decodedCap.ParentID != "h:2" || decodedCap.Capability != pluginapi.CapWorkspaceRead {
		t.Fatalf("unexpected decoded cap req: %+v err=%v", decodedCap, err)
	}

	// 读取 cancel 通知与 tool.call 最终响应（两者顺序由控制优先决定，cancel 应先或并行到达）。
	var gotCancel, gotToolResp bool
	for !(gotCancel && gotToolResp) {
		f := h.read()
		if f.Kind == pluginapi.KindNotify && f.Op == pluginapi.OpCancel {
			cb, _ := pluginapi.DecodeCancelBody(f.Body)
			if cb.RequestID == "p:1" {
				gotCancel = true
			}
		} else if f.Kind == pluginapi.KindResponse && f.ID == "h:2" && *f.OK {
			gotToolResp = true
		}
	}

	// 迟到响应 p:1 应命中 tombstone 被静默丢弃，不影响后续 ping。
	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindResponse, ID: "p:1", OK: pluginapi.BoolPtr(false),
		Error: pluginapi.NewError(pluginapi.CodePermissionDenied, "late"),
	})
	h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:3", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	pingResp := h.read()
	if pingResp.ID != "h:3" || !*pingResp.OK {
		t.Fatalf("late tombstoned response broke session: %+v", pingResp)
	}
}

func TestServerHandshakeRejectionsAndDirectionChecks(t *testing.T) {
	t.Run("non_hello_first", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.bad", Version: "1.0.0", API: pluginapi.V1Range})
		h := startServer(t, srv)
		h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
		resp := h.read()
		if *resp.OK || resp.Error.Code != pluginapi.CodeProtocolError {
			t.Fatalf("expected protocol_error before hello, got %+v err=%+v", resp, resp.Error)
		}
		<-h.done
		if h.errMu.err == nil {
			t.Fatal("expected Serve to fail on pre-hello request")
		}
	})

	t.Run("incompatible_api_range", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.bad", Version: "1.0.0", API: pluginapi.VersionRange{Major: 1, MinMinor: 2, MaxMinor: 3}})
		h := startServer(t, srv)
		body, _ := json.Marshal(pluginapi.HelloRequest{
			PluginID:       "fixture.bad",
			PluginVersion:  "1.0.0",
			ManifestSHA256: testManifestSHA,
			API:            pluginapi.V1Range,
			Nonce:          testNonce,
		})
		h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpHello, TimeoutMs: 3000, Body: body})
		resp := h.read()
		if *resp.OK || resp.Error.Code != pluginapi.CodeIncompatible {
			t.Fatalf("expected incompatible, got %+v err=%+v", resp, resp.Error)
		}
		<-h.done
	})

	t.Run("wrong_cancel_direction", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.dir", Version: "1.0.0", API: pluginapi.V1Range})
		h := startServer(t, srv)
		h.handshake("fixture.dir", "1.0.0")
		h.send(pluginapi.Envelope{V: 1, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel, Body: json.RawMessage(`{"requestId":"p:1"}`)})
		<-h.done
		var perr *pluginapi.Error
		if !errors.As(h.errMu.err, &perr) || perr.Code != pluginapi.CodeProtocolError {
			t.Fatalf("expected protocol_error on wrong cancel direction, got %v", h.errMu.err)
		}
	})
}

type blockingWriter struct {
	unblock chan struct{}
	writes  chan []byte
}

func (b *blockingWriter) Write(p []byte) (int, error) {
	<-b.unblock
	cp := make([]byte, len(p))
	copy(cp, p)
	b.writes <- cp
	return len(p), nil
}

func TestBoundedWriterReservesControlCapacity(t *testing.T) {
	bw := &blockingWriter{
		unblock: make(chan struct{}),
		writes:  make(chan []byte, 128),
	}
	w := newBoundedWriter(bw, nil)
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
		V: 1, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel,
		Body: json.RawMessage(`{"requestId":"p:1"}`),
	}
	// 第一帧会被 loop 取出并卡在 bw.Write 上，接下来入队满 maxNormalWriterFrames 帧。
	for i := 0; i < maxNormalWriterFrames+2; i++ {
		err := w.enqueue(normalEnv, false, nil)
		if i == 0 {
			time.Sleep(10 * time.Millisecond) // 让第一帧进入 bw.Write 阻塞
		}
		if i > maxNormalWriterFrames && err == nil {
			t.Fatalf("expected normal queue full at i=%d", i)
		}
	}

	// 普通队列满载后，控制帧仍可使用预留容量入队。
	ctrlEnv := pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindResponse, ID: "h:99", OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{}`),
	}
	if err := w.enqueue(ctrlEnv, true, nil); err != nil {
		t.Fatalf("control frame must succeed using reserved capacity: %v", err)
	}
	close(bw.unblock)

	// 放行后，所有已入队帧必须严格按单一 FIFO 顺序写出：前 maxNormalWriterFrames+1 帧为普通帧，最后是控制帧 h:99，绝不越序。
	totalExpected := maxNormalWriterFrames + 2 // 第 0 帧已阻塞在 Write，队列内有 maxNormalWriterFrames 帧普通帧 + 1 帧控制帧
	var lastGot pluginapi.Envelope
	for i := 0; i < totalExpected; i++ {
		raw := <-bw.writes
		env, err := pluginapi.DecodeFrame(raw[:len(raw)-1])
		if err != nil {
			t.Fatalf("frame %d decode failed: %v", i, err)
		}
		lastGot = env
		if i < totalExpected-1 && env.ID == "h:99" {
			t.Fatalf("control frame h:99 jumped FIFO order at index %d", i)
		}
	}
	if lastGot.ID != "h:99" {
		t.Fatalf("expected control frame h:99 last in strict FIFO order, got %+v", lastGot)
	}
}

func TestTypedToolRejectsWrongInputBeforeHandler(t *testing.T) {
	echoSpec := pluginapi.ObjectSpec{
		Type:       "object",
		Properties: map[string]pluginapi.FieldSpec{"text": {Type: "string"}},
		Required:   []string{"text"},
	}

	t.Run("ToolWithSchema", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.typed", Version: "1.0.0", API: pluginapi.V1Range})
		var invocations atomic.Int32
		if err := srv.ToolWithSchema("echo", echoSpec, func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
			invocations.Add(1)
			return pluginapi.ToolResult{Output: call.Input}, nil
		}); err != nil {
			t.Fatal(err)
		}
		h := startServer(t, srv)
		h.handshake("fixture.typed", "1.0.0")

		// text 声明为 string，却传入 boolean：SDK 必须拒绝且 handler 调用次数为 0。
		h.send(pluginapi.Envelope{
			V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{"text":true}}`),
		})
		resp := h.read()
		if resp.OK == nil || *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("expected invalid_argument for wrong scalar type, got %+v err=%+v", resp, resp.Error)
		}
		if invocations.Load() != 0 {
			t.Fatalf("handler must not be invoked on invalid input, got %d", invocations.Load())
		}
	})

	t.Run("WithManifest", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.typed", Version: "1.0.0", API: pluginapi.V1Range})
		m := pluginapi.Manifest{
			ManifestVersion: 1,
			ID:              "fixture.typed",
			Version:         "1.0.0",
			DisplayName:     "Typed",
			API:             pluginapi.V1Range,
			Artifacts: map[string]pluginapi.Artifact{
				"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: testManifestSHA},
			},
			Tools: []pluginapi.ToolDef{{
				Name: "echo", Title: "Echo", Description: "Echo",
				InputSchema: echoSpec, OutputSchema: echoSpec,
			}},
		}
		if err := srv.WithManifest(m); err != nil {
			t.Fatal(err)
		}
		var invocations atomic.Int32
		if err := srv.Tool("echo", func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
			invocations.Add(1)
			return pluginapi.ToolResult{Output: call.Input}, nil
		}); err != nil {
			t.Fatal(err)
		}
		h := startServer(t, srv)
		h.handshake("fixture.typed", "1.0.0")

		h.send(pluginapi.Envelope{
			V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{"text":false}}`),
		})
		resp := h.read()
		if resp.OK == nil || *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("expected invalid_argument via WithManifest, got %+v err=%+v", resp, resp.Error)
		}
		if invocations.Load() != 0 {
			t.Fatalf("handler must not be invoked on invalid input, got %d", invocations.Load())
		}
	})

	t.Run("ToolThenWithManifest", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.typed", Version: "1.0.0", API: pluginapi.V1Range})
		var invocations atomic.Int32
		if err := srv.Tool("echo", func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
			invocations.Add(1)
			return pluginapi.ToolResult{Output: call.Input}, nil
		}); err != nil {
			t.Fatal(err)
		}
		m := pluginapi.Manifest{
			ManifestVersion: 1,
			ID:              "fixture.typed",
			Version:         "1.0.0",
			DisplayName:     "Typed",
			API:             pluginapi.V1Range,
			Artifacts: map[string]pluginapi.Artifact{
				"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: testManifestSHA},
			},
			Tools: []pluginapi.ToolDef{{
				Name: "echo", Title: "Echo", Description: "Echo",
				InputSchema: echoSpec, OutputSchema: echoSpec,
			}},
		}
		if err := srv.WithManifest(m); err != nil {
			t.Fatal(err)
		}
		h := startServer(t, srv)
		h.handshake("fixture.typed", "1.0.0")

		h.send(pluginapi.Envelope{
			V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{"text":true}}`),
		})
		resp := h.read()
		if resp.OK == nil || *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("expected invalid_argument when Tool precedes WithManifest, got %+v err=%+v", resp, resp.Error)
		}
		if invocations.Load() != 0 {
			t.Fatalf("handler must not be invoked on invalid input, got %d", invocations.Load())
		}

		// 合法类型入参必须通过校验并恰调用一次 handler。
		h.send(pluginapi.Envelope{
			V: 1, Kind: pluginapi.KindRequest, ID: "h:3", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"h:3","tool":"echo","input":{"text":"ok"}}`),
		})
		okResp := h.read()
		if okResp.OK == nil || !*okResp.OK || string(okResp.Body) != `{"output":{"text":"ok"}}` || invocations.Load() != 1 {
			t.Fatalf("expected valid input to succeed once, got resp=%+v err=%+v invocations=%d", okResp, okResp.Error, invocations.Load())
		}
	})

	t.Run("UnboundToolRefusedAtServe", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.unbound", Version: "1.0.0", API: pluginapi.V1Range})
		var invocations atomic.Int32
		if err := srv.Tool("echo", func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
			invocations.Add(1)
			return pluginapi.ToolResult{Output: call.Input}, nil
		}); err != nil {
			t.Fatal(err)
		}
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		defer func() {
			_ = inR.Close()
			_ = inW.Close()
			_ = outR.Close()
			_ = outW.Close()
		}()
		err := srv.Serve(context.Background(), inR, outW)
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidManifest {
			t.Fatalf("Serve must refuse tool without bound input schema with invalid_manifest, got %v", err)
		}
		if invocations.Load() != 0 {
			t.Fatalf("unbound handler must never run, got %d", invocations.Load())
		}
	})

	t.Run("ManifestMissingRegisteredToolRefusedAtServe", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.partial", Version: "1.0.0", API: pluginapi.V1Range})
		m := pluginapi.Manifest{
			ManifestVersion: 1,
			ID:              "fixture.partial",
			Version:         "1.0.0",
			DisplayName:     "Partial",
			API:             pluginapi.V1Range,
			Artifacts: map[string]pluginapi.Artifact{
				"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: testManifestSHA},
			},
			Tools: []pluginapi.ToolDef{{
				Name: "other", Title: "Other", Description: "Other",
				InputSchema: echoSpec, OutputSchema: echoSpec,
			}},
		}
		if err := srv.WithManifest(m); err != nil {
			t.Fatal(err)
		}
		if err := srv.Tool("echo", func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
			return pluginapi.ToolResult{Output: call.Input}, nil
		}); err != nil {
			t.Fatal(err)
		}
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		defer func() {
			_ = inR.Close()
			_ = inW.Close()
			_ = outR.Close()
			_ = outW.Close()
		}()
		err := srv.Serve(context.Background(), inR, outW)
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidManifest {
			t.Fatalf("Serve must refuse when manifest omits schema for registered tool, got %v", err)
		}
	})

	t.Run("DispatchRefusesUnboundSpecDirectly", func(t *testing.T) {
		// 即使绕过 Serve 直接构造 peer 分派 OpToolCall，缺失输入 Schema 也必须返回 invalid_manifest 且绝不调用 handler。
		srv := New(pluginapi.Identity{ID: "fixture.direct", Version: "1.0.0", API: pluginapi.V1Range})
		var invocations atomic.Int32
		if err := srv.Tool("echo", func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
			invocations.Add(1)
			return pluginapi.ToolResult{Output: call.Input}, nil
		}); err != nil {
			t.Fatal(err)
		}
		outR, outW := io.Pipe()
		defer func() {
			_ = outR.Close()
			_ = outW.Close()
		}()
		p := newPeer(context.Background(), srv, outW)
		defer func() {
			p.writer.close()
			<-p.writer.done
		}()
		reqCtx, reqCancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.dispatchBusiness(pluginapi.Envelope{
				V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
				Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{"text":true}}`),
			}, reqCtx, reqCancel)
		}()
		resp, err := pluginapi.ReadFrame(bufio.NewReader(outR))
		if err != nil {
			t.Fatalf("ReadFrame failed: %v", err)
		}
		<-done
		if resp.OK == nil || *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeInvalidManifest {
			t.Fatalf("expected invalid_manifest for unbound tool dispatch, got %+v err=%+v", resp, resp.Error)
		}
		if invocations.Load() != 0 {
			t.Fatalf("handler must not be invoked without bound schema, got %d", invocations.Load())
		}
	})
}

func TestUnexpectedGoErrorRedactedOnWire(t *testing.T) {
	const sentinel = "SECRET_USER_INPUT_MARKER_9911"
	srv := New(pluginapi.Identity{ID: "fixture.err", Version: "1.0.0", API: pluginapi.V1Range})
	if err := srv.ToolWithSchema("fail_plain", testEmptyObjectSpec, func(_ context.Context, _ pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
		return pluginapi.ToolResult{}, fmt.Errorf("failed parsing input %s at /private/secret/path", sentinel)
	}); err != nil {
		t.Fatal(err)
	}
	h := startServer(t, srv)
	h.handshake("fixture.err", "1.0.0")

	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"h:2","tool":"fail_plain","input":{}}`),
	})
	resp := h.read()
	if resp.OK == nil || *resp.OK || resp.Error == nil {
		t.Fatalf("expected error response, got %+v", resp)
	}
	if resp.Error.Code != pluginapi.CodeHandlerError || resp.Error.Retryable {
		t.Fatalf("expected non-retryable handler_error, got %+v", resp.Error)
	}
	if strings.Contains(resp.Error.Message, sentinel) || strings.Contains(resp.Error.Message, "/private/secret/path") {
		t.Fatalf("ordinary Go error leaked sensitive text onto wire: %q", resp.Error.Message)
	}
}

func TestConcurrentOutboundCapabilityRequestsStrictlyMonotone(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.mono", Version: "1.0.0", API: pluginapi.V1Range})
	const nReqs = 12
	if err := srv.ToolWithSchema("burst_caps", testEmptyObjectSpec, func(ctx context.Context, _ pluginapi.ToolCall, host Host) (pluginapi.ToolResult, error) {
		var wg sync.WaitGroup
		for i := 0; i < nReqs; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = host.Request(ctx, pluginapi.CapWorkspaceRead, json.RawMessage(`{}`))
			}()
		}
		wg.Wait()
		return pluginapi.ToolResult{Output: json.RawMessage(`{}`)}, nil
	}); err != nil {
		t.Fatal(err)
	}

	h := startServer(t, srv)
	h.handshake("fixture.mono", "1.0.0")

	h.send(pluginapi.Envelope{
		V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"h:2","tool":"burst_caps","input":{}}`),
	})

	var lastSeq uint64
	seen := 0
	for seen < nReqs {
		f := h.read()
		if f.Kind != pluginapi.KindRequest {
			t.Fatalf("expected p: request, got %+v", f)
		}
		prefix, seq, ok := pluginapi.ParseRequestID(f.ID)
		if !ok || prefix != 'p' || seq <= lastSeq {
			t.Fatalf("outbound plugin request IDs not strictly monotone: prev=%d got=%q", lastSeq, f.ID)
		}
		lastSeq = seq
		seen++
		h.send(pluginapi.Envelope{
			V: 1, Kind: pluginapi.KindResponse, ID: f.ID, OK: pluginapi.BoolPtr(false),
			Error: pluginapi.NewError(pluginapi.CodePermissionDenied, "denied"),
		})
	}
	final := h.read()
	if final.ID != "h:2" || final.OK == nil || !*final.OK {
		t.Fatalf("expected final ok response for h:2, got %+v", final)
	}
}
