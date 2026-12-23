// peer_concurrency_test.go 验证 v2 四通道有界并发池、慢工具不阻塞控制/钩子/UI 通道、精准单请求取消与满载丢弃计数。
package pluginsdk

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestFourChannelBoundedConcurrencyAndIsolation(t *testing.T) {
	srv := NewV2(pluginapi.Identity{ID: "fixture.conc", Version: "2.0.0"})
	mustNoErr(t, srv.WithToolConcurrency(4))

	const toolCap = 4
	started := make(chan string, toolCap)
	releaseAll := make(chan struct{})
	var maxParallel atomic.Int32
	var curParallel atomic.Int32

	mustNoErr(t, srv.Tool("slow_tool", testEmptySchema, func(ctx context.Context, run ToolRun) (pluginapi.ToolResult, error) {
		n := curParallel.Add(1)
		for {
			prev := maxParallel.Load()
			if n <= prev || maxParallel.CompareAndSwap(prev, n) {
				break
			}
		}
		defer curParallel.Add(-1)

		started <- run.Call.CallID
		select {
		case <-releaseAll:
			return pluginapi.ToolResult{Content: "done:" + run.Call.CallID}, nil
		case <-ctx.Done():
			return pluginapi.ToolResult{}, ctx.Err()
		}
	}))
	mustNoErr(t, srv.OnIntercept(pluginapi.InterceptPromptSubmit, pluginapi.PhaseBefore, func(_ context.Context, _ pluginapi.HookInterceptRequest, _ *Host) (pluginapi.HookInterceptResponse, error) {
		return pluginapi.HookInterceptResponse{Action: "pass"}, nil
	}))
	mustNoErr(t, srv.OnUIRPC(func(_ context.Context, req pluginapi.UIRPCRequest, _ *Host) (pluginapi.UIRPCResponse, error) {
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"echo":"` + req.Method + `"}`)}, nil
	}))
	stateSyncGot := make(chan pluginapi.StateSyncBody, 1)
	mustNoErr(t, srv.OnStateSync(func(_ context.Context, body pluginapi.StateSyncBody) error {
		stateSyncGot <- body
		return nil
	}))

	h := startServer(t, srv)
	hr := h.handshake("fixture.conc", "2.0.0", 4)
	if hr.Concurrency != toolCap {
		t.Fatalf("expected negotiated concurrency %d, got %d", toolCap, hr.Concurrency)
	}

	// 1. 并发占满工具通道的 4 个槽位。
	for i := 0; i < toolCap; i++ {
		id := fmt.Sprintf("h:%d", i+2)
		body, _ := json.Marshal(pluginapi.ToolCall{
			CallID: fmt.Sprintf("c%d", i+1),
			Tool:   "slow_tool",
			Input:  json.RawMessage(`{}`),
		})
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: id, Op: pluginapi.OpToolCall, TimeoutMs: 10000, Body: body})
	}
	for i := 0; i < toolCap; i++ {
		waitChan(t, started, "slow_tool start")
	}
	if maxParallel.Load() != toolCap {
		t.Fatalf("expected %d concurrent tool executions, got %d", toolCap, maxParallel.Load())
	}

	// 2. 第 5 个工具请求必须立即返回可重试 CodeBusy。
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:6", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
		Body: json.RawMessage(`{"callId":"c5","tool":"slow_tool","input":{}}`),
	})
	busyResp := h.read()
	if busyResp.ID != "h:6" || *busyResp.OK || busyResp.Error == nil || busyResp.Error.Code != pluginapi.CodeBusy || !busyResp.Error.Retryable || busyResp.Error.RetryAfterMs != pluginapi.DefaultBusyRetryAfterMs {
		t.Fatalf("expected retryable busy for 5th tool call, got %+v err=%+v", busyResp, busyResp.Error)
	}

	// 3. 慢工具满载期间，控制通道（ping/state.sync）、同步钩子通道（hook.intercept）与 UI 通道（ui.rpc）全部零阻塞通过。
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: "h:7", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	if r := h.read(); r.ID != "h:7" || !*r.OK {
		t.Fatalf("ping blocked while tool channel full: %+v", r)
	}

	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpStateSync, Body: json.RawMessage(`{"scope":"store","revision":1,"data":{"a":1}}`)})
	waitChan(t, stateSyncGot, "state.sync while tools full")

	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:8", Op: pluginapi.OpHookIntercept, TimeoutMs: 1000,
		Body: json.RawMessage(`{"hook":"prompt.submit","phase":"before","payload":{}}`),
	})
	if r := h.read(); r.ID != "h:8" || !*r.OK {
		t.Fatalf("hook.intercept blocked while tool channel full: %+v", r)
	}

	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:9", Op: pluginapi.OpUIRPC, TimeoutMs: 1000,
		Body: json.RawMessage(`{"surfaceId":"s1","method":"ping_ui"}`),
	})
	if r := h.read(); r.ID != "h:9" || !*r.OK {
		t.Fatalf("ui.rpc blocked while tool channel full: %+v", r)
	}

	// 4. 精准取消 h:3，仅取消 h:3，其余 3 个并发工具保持活跃并在放行后正常返回。
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel, Body: json.RawMessage(`{"requestId":"h:3"}`)})
	cancelResp := h.read()
	if cancelResp.ID != "h:3" || *cancelResp.OK || cancelResp.Error == nil || cancelResp.Error.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected cancelled for h:3 only, got %+v err=%+v", cancelResp, cancelResp.Error)
	}

	close(releaseAll)
	gotOK := map[string]bool{}
	for len(gotOK) < toolCap-1 {
		r := h.read()
		if r.OK == nil || !*r.OK {
			t.Fatalf("expected sibling tool call to succeed after h:3 cancel, got %+v err=%+v", r, r.Error)
		}
		gotOK[r.ID] = true
	}
	for _, want := range []string{"h:2", "h:4", "h:5"} {
		if !gotOK[want] {
			t.Fatalf("missing sibling ok response for %s: %+v", want, gotOK)
		}
	}
}

func TestBackToBackSerialToolCallsAtConcurrencyOneNeverHitBusy(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.serial1", Version: "1.0.0"})
	mustNoErr(t, srv.WithToolConcurrency(1))
	mustNoErr(t, srv.Tool("echo", testEchoTextSchema, func(_ context.Context, run ToolRun) (pluginapi.ToolResult, error) {
		return pluginapi.ToolResult{Output: run.Call.Input}, nil
	}))

	h := startServer(t, srv)
	hr := h.handshake("fixture.serial1", "1.0.0", 4)
	if hr.Concurrency != 1 {
		t.Fatalf("expected negotiated concurrency min(1,4)=1, got %d", hr.Concurrency)
	}

	for i := 2; i < 60; i++ {
		id := fmt.Sprintf("h:%d", i)
		body, _ := json.Marshal(pluginapi.ToolCall{
			CallID: id,
			Tool:   "echo",
			Input:  json.RawMessage(`{"text":"ping"}`),
		})
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindRequest, ID: id, Op: pluginapi.OpToolCall, TimeoutMs: 3000, Body: body,
		})
		resp := h.read()
		if resp.Kind != pluginapi.KindResponse || resp.ID != id || resp.OK == nil || !*resp.OK {
			t.Fatalf("第 %d 次紧邻串行调用不应命中 CodeBusy：resp=%+v err=%+v", i, resp, resp.Error)
		}
	}
}

func TestUIEventChannelDropsOverflowNotifiesAndCounts(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.drop", Version: "1.0.0"})
	mustNoErr(t, srv.WithUIEventConcurrency(2))

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	mustNoErr(t, srv.OnHook(string(pluginapi.EventSessionOpened), func(_ context.Context, _ pluginapi.HookEvent) error {
		entered <- struct{}{}
		<-release
		return nil
	}))

	h := startServer(t, srv)
	h.handshake("fixture.drop", "1.0.0", 4)

	// 发送 2 条占满 UI/事件通道的异步通知。
	for i := 0; i < 2; i++ {
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent,
			Body: json.RawMessage(fmt.Sprintf(`{"name":"session.opened","eventId":"e%d","sessionId":"s1"}`, i)),
		})
	}
	<-entered
	<-entered

	// 再发 3 条溢出通知，随后用 ping 作为同步屏障确保读循环已全部处理完毕。
	for i := 2; i < 5; i++ {
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent,
			Body: json.RawMessage(fmt.Sprintf(`{"name":"session.opened","eventId":"e%d","sessionId":"s1"}`, i)),
		})
	}
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	if r := h.read(); r.ID != "h:2" || !*r.OK {
		t.Fatalf("ping failed after notify overflow: %+v", r)
	}
	if got := srv.DroppedEvents(); got != 3 {
		t.Fatalf("expected 3 dropped events, got %d", got)
	}
	close(release)
}

func TestOrderedSessionHooksPreserveWireOrderUnderBurst(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.ordered-hooks", Version: "1.0.0"})
	// 故意将 channelUIEvent 并发上限设为 2，验证 32 条连续遥测/截断/删除突发不会触顶丢包且严格保序。
	mustNoErr(t, srv.WithUIEventConcurrency(2))

	var (
		mu   sync.Mutex
		got  []string
		done = make(chan struct{})
	)
	record := func(tag string) {
		mu.Lock()
		got = append(got, tag)
		mu.Unlock()
	}
	mustNoErr(t, srv.OnHook(string(pluginapi.EventTelemetry), func(_ context.Context, ev pluginapi.HookEvent) error {
		te, err := pluginapi.DecodeTelemetryEvent(ev)
		if err != nil {
			return err
		}
		record(fmt.Sprintf("telemetry:%d", te.Seq))
		return nil
	}))
	mustNoErr(t, srv.OnHook(string(pluginapi.EventSessionTruncated), func(_ context.Context, _ pluginapi.HookEvent) error {
		record("truncated")
		return nil
	}))
	mustNoErr(t, srv.OnHook(string(pluginapi.EventSessionDeleted), func(_ context.Context, _ pluginapi.HookEvent) error {
		record("deleted")
		close(done)
		return nil
	}))

	h := startServer(t, srv)
	h.handshake("fixture.ordered-hooks", "1.0.0", 4)

	const count = 30
	want := make([]string, 0, count+2)
	for seq := int64(1); seq <= count; seq++ {
		payload, _ := json.Marshal(pluginapi.TelemetryEvent{
			Seq:       seq,
			SessionID: "s-burst",
			At:        1000 + seq,
			Source:    pluginapi.TelemetrySourceRequest,
			Summary:   fmt.Sprintf("req-%d", seq),
		})
		body, _ := json.Marshal(pluginapi.HookEvent{
			Name:      pluginapi.EventTelemetry,
			EventID:   fmt.Sprintf("e-%d", seq),
			SessionID: "s-burst",
			Payload:   payload,
		})
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent, Body: body})
		want = append(want, fmt.Sprintf("telemetry:%d", seq))
	}
	truncBody, _ := json.Marshal(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionTruncated,
		EventID:   "e-trunc",
		SessionID: "s-burst",
		Payload:   json.RawMessage(`{"cutoffMs":1000}`),
	})
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent, Body: truncBody})
	want = append(want, "truncated")

	delBody, _ := json.Marshal(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionDeleted,
		EventID:   "e-del",
		SessionID: "s-burst",
		Payload:   json.RawMessage(`{}`),
	})
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent, Body: delBody})
	want = append(want, "deleted")

	waitChan(t, done, "ordered session hook drain")
	if dropped := srv.DroppedEvents(); dropped != 0 {
		t.Fatalf("expected 0 dropped events for ordered session hook burst, got %d", dropped)
	}
	mu.Lock()
	gotSnap := append([]string(nil), got...)
	mu.Unlock()
	if !slices.Equal(gotSnap, want) {
		t.Fatalf("ordered session hooks arrived out of order:\n got=%v\nwant=%v", gotSnap, want)
	}
}
