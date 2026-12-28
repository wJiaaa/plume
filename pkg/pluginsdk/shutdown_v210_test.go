package pluginsdk

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestServerOnShutdownCancelsInFlightAndRunsCleanupBeforeOK(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "com.example.shutdown",
		Version: "1.0.0",
		API:     pluginapi.V2_14Range,
	})
	if err := srv.OnIntercept(pluginapi.InterceptToolApprove, pluginapi.PhasePrompt, func(_ context.Context, _ pluginapi.HookInterceptRequest, _ *Host) (pluginapi.HookInterceptResponse, error) {
		return pluginapi.HookInterceptResponse{}, nil
	}); err != nil {
		t.Fatalf("register prompt intercept: %v", err)
	}
	if err := srv.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhasePrompt, func(_ context.Context, _ pluginapi.HookInterceptRequest, _ *Host) (pluginapi.HookInterceptResponse, error) {
		return pluginapi.HookInterceptResponse{}, nil
	}); err == nil {
		t.Fatal("PhasePrompt on tool.execute must be rejected")
	}
	if err := srv.OnIntercept(pluginapi.InterceptToolApprove, pluginapi.PhaseBefore, func(_ context.Context, _ pluginapi.HookInterceptRequest, _ *Host) (pluginapi.HookInterceptResponse, error) {
		return pluginapi.HookInterceptResponse{}, nil
	}); err != nil {
		t.Fatalf("registering both PhasePrompt and PhaseBefore on tool.approve must succeed: %v", err)
	}
	if err := srv.OnIntercept(pluginapi.InterceptToolApprove, pluginapi.PhaseAfter, func(_ context.Context, _ pluginapi.HookInterceptRequest, _ *Host) (pluginapi.HookInterceptResponse, error) {
		return pluginapi.HookInterceptResponse{}, nil
	}); err == nil {
		t.Fatal("PhaseAfter on tool.approve must be rejected")
	}

	inFlightStarted := make(chan struct{})
	inFlightCancelled := make(chan struct{})
	if err := srv.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhaseBefore, func(ctx context.Context, _ pluginapi.HookInterceptRequest, _ *Host) (pluginapi.HookInterceptResponse, error) {
		close(inFlightStarted)
		<-ctx.Done()
		close(inFlightCancelled)
		return pluginapi.HookInterceptResponse{}, ctx.Err()
	}); err != nil {
		t.Fatalf("register tool.execute intercept: %v", err)
	}

	var cleanupRan atomic.Bool
	if err := srv.OnShutdown(func(ctx context.Context) {
		if _, ok := ctx.Deadline(); !ok {
			t.Errorf("shutdown ctx must carry deadline")
		}
		time.Sleep(30 * time.Millisecond)
		cleanupRan.Store(true)
	}); err != nil {
		t.Fatalf("register OnShutdown: %v", err)
	}

	hostToPlugR, hostToPlugW := io.Pipe()
	plugToHostR, plugToHostW := io.Pipe()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.RunStream(context.Background(), hostToPlugR, plugToHostW)
		_ = plugToHostW.Close()
	}()
	defer func() {
		_ = hostToPlugW.Close()
		_ = hostToPlugR.Close()
		_ = plugToHostR.Close()
	}()

	br := bufio.NewReader(plugToHostR)
	writeReq := func(id string, op pluginapi.Op, timeoutMs int, body any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		env := pluginapi.Envelope{
			V:         pluginapi.ProtocolVersion,
			Kind:      pluginapi.KindRequest,
			ID:        id,
			Op:        op,
			TimeoutMs: timeoutMs,
			Body:      raw,
		}
		if err := pluginapi.WriteFrame(hostToPlugW, env); err != nil {
			t.Fatalf("write frame %s: %v", id, err)
		}
	}

	// 1. Hello 握手。
	writeReq("h:1", pluginapi.OpHello, 2000, pluginapi.HelloRequest{
		PluginID:       "com.example.shutdown",
		PluginVersion:  "1.0.0",
		ManifestSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		API:            pluginapi.HostAPIRange,
		Nonce:          "0123456789abcdef0123456789abcdef",
	})
	resp, err := pluginapi.ReadFrame(br)
	if err != nil || resp.OK == nil || !*resp.OK {
		t.Fatalf("hello failed: resp=%+v err=%v", resp, err)
	}

	// 2. 启动一个挂起的拦截请求。
	writeReq("h:2", pluginapi.OpHookIntercept, 5000, pluginapi.HookInterceptRequest{
		Hook:    pluginapi.InterceptToolExecute,
		Phase:   pluginapi.PhaseBefore,
		Payload: json.RawMessage(`{"tool":"bash"}`),
	})
	select {
	case <-inFlightStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight intercept did not start")
	}

	// 3. 发送 OpShutdown，验证在途请求立刻取消、清理完成后才回 OK 且 Serve 优雅退出。
	writeReq("h:3", pluginapi.OpShutdown, 1000, map[string]any{})
	select {
	case <-inFlightCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("OpShutdown did not cancel in-flight handler")
	}

	gotShutdownOK := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f, rerr := pluginapi.ReadFrame(br)
		if rerr != nil {
			t.Fatalf("read frame waiting for shutdown OK: %v", rerr)
		}
		if f.ID == "h:3" {
			if f.OK == nil || !*f.OK {
				t.Fatalf("shutdown reply not ok: %+v", f)
			}
			if !cleanupRan.Load() {
				t.Fatal("shutdown OK arrived before OnShutdown cleanup finished")
			}
			gotShutdownOK = true
			break
		}
	}
	if !gotShutdownOK {
		t.Fatal("did not receive OpShutdown OK frame")
	}

	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error after OpShutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not exit after OpShutdown")
	}
}

func TestServerOnShutdownRecoversPanicAndBoundsStall(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "com.example.shutdownpanic",
		Version: "1.0.0",
		API:     pluginapi.V2_14Range,
	})
	if err := srv.OnShutdown(func(_ context.Context) {
		panic("boom during cleanup")
	}); err != nil {
		t.Fatalf("register OnShutdown: %v", err)
	}

	hostToPlugR, hostToPlugW := io.Pipe()
	plugToHostR, plugToHostW := io.Pipe()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.RunStream(context.Background(), hostToPlugR, plugToHostW)
		_ = plugToHostW.Close()
	}()
	defer func() {
		_ = hostToPlugW.Close()
		_ = hostToPlugR.Close()
		_ = plugToHostR.Close()
	}()

	br := bufio.NewReader(plugToHostR)
	writeReq := func(id string, op pluginapi.Op, timeoutMs int, body any) {
		raw, _ := json.Marshal(body)
		_ = pluginapi.WriteFrame(hostToPlugW, pluginapi.Envelope{
			V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: id, Op: op, TimeoutMs: timeoutMs, Body: raw,
		})
	}
	writeReq("h:1", pluginapi.OpHello, 2000, pluginapi.HelloRequest{
		PluginID:       "com.example.shutdownpanic",
		PluginVersion:  "1.0.0",
		ManifestSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		API:            pluginapi.HostAPIRange,
		Nonce:          "fedcba9876543210fedcba9876543210",
	})
	if f, err := pluginapi.ReadFrame(br); err != nil || f.OK == nil || !*f.OK {
		t.Fatalf("hello failed: %+v err=%v", f, err)
	}
	writeReq("h:2", pluginapi.OpShutdown, 500, map[string]any{})
	if f, err := pluginapi.ReadFrame(br); err != nil || f.ID != "h:2" || f.OK == nil || !*f.OK {
		t.Fatalf("expected OK after panicked OnShutdown, got %+v err=%v", f, err)
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve hung after panicked OnShutdown")
	}
}

func TestServerOnShutdownSurvivesImmediateStdinEOF(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "com.example.shutdowneof",
		Version: "1.0.0",
		API:     pluginapi.V2_14Range,
	})
	var cleanupCompleted atomic.Bool
	var ctxCancelledEarly atomic.Bool
	if err := srv.OnShutdown(func(ctx context.Context) {
		select {
		case <-time.After(40 * time.Millisecond):
			cleanupCompleted.Store(true)
		case <-ctx.Done():
			ctxCancelledEarly.Store(true)
		}
	}); err != nil {
		t.Fatalf("register OnShutdown: %v", err)
	}

	hostToPlugR, hostToPlugW := io.Pipe()
	plugToHostR, plugToHostW := io.Pipe()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.RunStream(context.Background(), hostToPlugR, plugToHostW)
		_ = plugToHostW.Close()
	}()
	defer func() {
		_ = hostToPlugR.Close()
		_ = plugToHostR.Close()
	}()

	br := bufio.NewReader(plugToHostR)
	writeReq := func(id string, op pluginapi.Op, timeoutMs int, body any) {
		raw, _ := json.Marshal(body)
		if err := pluginapi.WriteFrame(hostToPlugW, pluginapi.Envelope{
			V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: id, Op: op, TimeoutMs: timeoutMs, Body: raw,
		}); err != nil {
			t.Fatalf("write %s: %v", id, err)
		}
	}
	writeReq("h:1", pluginapi.OpHello, 2000, pluginapi.HelloRequest{
		PluginID: "com.example.shutdowneof", PluginVersion: "1.0.0",
		ManifestSHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		API:            pluginapi.HostAPIRange, Nonce: "11112222333344445555666677778888",
	})
	if f, err := pluginapi.ReadFrame(br); err != nil || f.OK == nil || !*f.OK {
		t.Fatalf("hello failed: %+v err=%v", f, err)
	}

	// 写完 OpShutdown 立即关闭 stdin 写端触发 io.EOF，验证 OnShutdown 不被提前掐断且仍回 OK。
	writeReq("h:2", pluginapi.OpShutdown, 1000, map[string]any{})
	_ = hostToPlugW.Close()

	f, err := pluginapi.ReadFrame(br)
	if err != nil || f.ID != "h:2" || f.OK == nil || !*f.OK {
		t.Fatalf("expected OpShutdown OK after immediate stdin EOF, got %+v err=%v", f, err)
	}
	if ctxCancelledEarly.Load() || !cleanupCompleted.Load() {
		t.Fatalf("OnShutdown was interrupted by stdin EOF: cancelled=%v completed=%v", ctxCancelledEarly.Load(), cleanupCompleted.Load())
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not finish after OpShutdown + EOF")
	}
}

func TestRecoveredPanicReportsDiagnosticWithoutTouchingStdout(t *testing.T) {
	var diagBuf bytes.Buffer
	var stdoutBuf bytes.Buffer
	srv := New(pluginapi.Identity{
		ID:      "com.example.panicdiag",
		Version: "1.0.0",
		API:     pluginapi.V2_14Range,
	})
	p := newPeer(context.Background(), srv, &stdoutBuf)
	p.panicOut = &diagBuf
	p.v21.panicOut = &diagBuf

	func() {
		defer p.recoverPanic("onStarted")
		panic("boom-callback")
	}()

	if stdoutBuf.Len() != 0 {
		t.Fatalf("expected panic diagnostics never to write stdout, got %q", stdoutBuf.String())
	}
	got := diagBuf.String()
	if !strings.Contains(got, "[plume-pluginsdk] panic recovered in onStarted: boom-callback") || !strings.Contains(got, "TestRecoveredPanicReportsDiagnosticWithoutTouchingStdout") {
		t.Fatalf("expected panic message and stack trace in diagnostic writer, got %q", got)
	}
}
