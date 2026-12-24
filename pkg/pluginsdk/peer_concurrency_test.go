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
	srv := New(pluginapi.Identity{ID: "fixture.conc", Version: "2.0.0"})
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
	mustNoErr(t, srv.OnHook(string(pluginapi.EventSessionFocusChanged), func(_ context.Context, _ pluginapi.HookEvent) error {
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
			Body: json.RawMessage(fmt.Sprintf(`{"name":"session.focus_changed","eventId":"e%d","sessionId":"s1","payload":{"paneId":"p1"}}`, i)),
		})
	}
	<-entered
	<-entered

	// 再发 3 条溢出通知，随后用 ping 作为同步屏障确保读循环已全部处理完毕。
	for i := 2; i < 5; i++ {
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent,
			Body: json.RawMessage(fmt.Sprintf(`{"name":"session.focus_changed","eventId":"e%d","sessionId":"s1","payload":{"paneId":"p1"}}`, i)),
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

func TestOrderedHookQueueCausalOrderAndTelemetrySubBudget(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.ordered-subbudget", Version: "1.0.0"})
	mustNoErr(t, srv.WithUIEventConcurrency(1))

	gateEntered := make(chan struct{}, 1)
	releaseGate := make(chan struct{})
	done := make(chan struct{})

	var (
		mu             sync.Mutex
		lifecycleOrder []string
		telemetryCount int
	)
	mustNoErr(t, srv.OnHook(string(pluginapi.EventSessionOpened), func(_ context.Context, _ pluginapi.HookEvent) error {
		mu.Lock()
		lifecycleOrder = append(lifecycleOrder, "opened")
		mu.Unlock()
		gateEntered <- struct{}{}
		<-releaseGate
		return nil
	}))
	mustNoErr(t, srv.OnHook(string(pluginapi.EventTelemetry), func(_ context.Context, _ pluginapi.HookEvent) error {
		mu.Lock()
		telemetryCount++
		mu.Unlock()
		return nil
	}))
	for _, pair := range []struct {
		ev  pluginapi.EventHook
		tag string
	}{
		{pluginapi.EventTurnStarted, "turn.started"},
		{pluginapi.EventTurnFinished, "turn.finished"},
		{pluginapi.EventSessionArchived, "archived"},
		{pluginapi.EventSessionTruncated, "truncated"},
		{pluginapi.EventSessionClosed, "closed"},
	} {
		tag := pair.tag
		mustNoErr(t, srv.OnHook(string(pair.ev), func(_ context.Context, _ pluginapi.HookEvent) error {
			mu.Lock()
			lifecycleOrder = append(lifecycleOrder, tag)
			mu.Unlock()
			return nil
		}))
	}
	mustNoErr(t, srv.OnHook(string(pluginapi.EventSessionDeleted), func(_ context.Context, _ pluginapi.HookEvent) error {
		mu.Lock()
		lifecycleOrder = append(lifecycleOrder, "deleted")
		mu.Unlock()
		close(done)
		return nil
	}))

	h := startServer(t, srv)
	h.handshake("fixture.ordered-subbudget", "1.0.0", 2)

	sendHook := func(ev pluginapi.HookEvent) {
		body, err := json.Marshal(ev)
		if err != nil {
			t.Fatalf("marshal hook: %v", err)
		}
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpHookEvent, Body: body})
	}

	// 1. 先卡住 session.opened，使后续入队堆积在 orderedHookQueue 中。
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventSessionOpened, EventID: "e-open", SessionID: "s-flood"})
	waitChan(t, gateEntered, "opened gate")

	// 2. 注入 220 条遥测事件（超过单会话 192 的 75% 子预算），随后发送全部关键生命周期终态事件。
	const floodCount = 220
	for i := 1; i <= floodCount; i++ {
		payload, _ := json.Marshal(pluginapi.TelemetryEvent{
			Seq: int64(i), SessionID: "s-flood", At: 1000 + int64(i),
			Source: pluginapi.TelemetrySourceRequest, Summary: fmt.Sprintf("t-%d", i),
		})
		sendHook(pluginapi.HookEvent{
			Name: pluginapi.EventTelemetry, EventID: fmt.Sprintf("e-tel-%d", i),
			SessionID: "s-flood", Payload: payload,
		})
	}
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventTurnStarted, EventID: "e-ts", SessionID: "s-flood", TurnID: "t-1"})
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventTurnFinished, EventID: "e-tf", SessionID: "s-flood", TurnID: "t-1", Outcome: pluginapi.OutcomeCompleted})
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventSessionArchived, EventID: "e-ar", SessionID: "s-flood", Payload: json.RawMessage(`{"archived":false}`)})
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventSessionTruncated, EventID: "e-tr", SessionID: "s-flood", Payload: json.RawMessage(`{"cutoffMs":1000}`)})
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventSessionClosed, EventID: "e-cl", SessionID: "s-flood"})
	sendHook(pluginapi.HookEvent{Name: pluginapi.EventSessionDeleted, EventID: "e-del", SessionID: "s-flood"})

	// Ping 屏障确保读循环已处理全部入队。
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
	if r := h.read(); r.ID != "h:2" || !*r.OK {
		t.Fatalf("ping failed: %+v", r)
	}
	close(releaseGate)
	waitChan(t, done, "all lifecycle events drained")

	mu.Lock()
	gotOrder := append([]string(nil), lifecycleOrder...)
	gotTel := telemetryCount
	mu.Unlock()

	wantOrder := []string{"opened", "turn.started", "turn.finished", "archived", "truncated", "closed", "deleted"}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("critical lifecycle events dropped or reordered under telemetry flood:\n got=%v\nwant=%v", gotOrder, wantOrder)
	}
	if gotTel != maxPendingTelemetryHooksPerSession {
		t.Fatalf("expected exactly %d telemetry events admitted under 75%% sub-budget, got %d", maxPendingTelemetryHooksPerSession, gotTel)
	}
	wantDropped := uint64(floodCount - maxPendingTelemetryHooksPerSession)
	if dropped := srv.DroppedEvents(); dropped != wantDropped {
		t.Fatalf("expected %d dropped telemetry events, got %d", wantDropped, dropped)
	}
}

func TestOrderedHookQueueNoEmptyBucketsOnFullRejection(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.nobucketleak", Version: "1.0.0"})
	p := newPeer(context.Background(), srv, ioDiscard{})
	defer func() {
		p.cancelSession()
		p.mu.Lock()
		p.closing = true
		p.mu.Unlock()
		p.businessWG.Wait()
		p.writer.close()
		<-p.writer.done
	}()

	q := p.orderedHooks
	// 预先将全局队列填满并标记为正在排空，模拟高压满载拒收。
	q.mu.Lock()
	q.totalPending = maxPendingOrderedHooksTotal
	q.telemetryPending = maxPendingTelemetryHooksTotal
	q.mu.Unlock()

	for i := 0; i < 50; i++ {
		q.enqueue(pluginapi.HookEvent{
			Name:      pluginapi.EventTelemetry,
			EventID:   fmt.Sprintf("e-tel-%d", i),
			SessionID: fmt.Sprintf("ghost-tel-%d", i),
		})
		q.enqueue(pluginapi.HookEvent{
			Name:      pluginapi.EventSessionDeleted,
			EventID:   fmt.Sprintf("e-del-%d", i),
			SessionID: fmt.Sprintf("ghost-del-%d", i),
		})
	}

	q.mu.Lock()
	leakedBuckets := len(q.buckets)
	q.mu.Unlock()
	if leakedBuckets != 0 {
		t.Fatalf("expected 0 leaked empty buckets after full rejection, got %d", leakedBuckets)
	}
	if got := srv.DroppedEvents(); got != 100 {
		t.Fatalf("expected 100 dropped events, got %d", got)
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func TestHostCallbacksAndLegacyRejectionOnWire(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.v212cb", Version: "1.0.0"})
	if srv.Identity().API != pluginapi.V2_12Range {
		t.Fatalf("New() default API = %+v, want V2_12Range", srv.Identity().API)
	}
	// OnHook 必须拒绝全部已退役或迁入 host.callback 的旧事件名。
	for _, retired := range []string{
		"session.stopped", "context.reset",
		"alarm.fired", "notification.clicked", "turn.recovered", "app.quitting",
	} {
		if err := srv.OnHook(retired, func(_ context.Context, _ pluginapi.HookEvent) error { return nil }); err == nil {
			t.Fatalf("OnHook(%q) must be rejected in v2.12", retired)
		}
	}

	var gotAlarm pluginapi.AlarmFiredPayload
	var gotNotif pluginapi.NotificationClickedPayload
	var gotShortcut pluginapi.ShortcutTriggeredEvent
	var gotRecReq pluginapi.HostCallbackRequest
	var gotRecPayload pluginapi.TurnRecoveredPayload
	var quitCalled atomic.Bool

	mustNoErr(t, srv.OnAlarm(func(_ context.Context, p pluginapi.AlarmFiredPayload, _ *Host) error {
		gotAlarm = p
		return nil
	}))
	mustNoErr(t, srv.OnNotificationClicked(func(_ context.Context, p pluginapi.NotificationClickedPayload, _ *Host) error {
		gotNotif = p
		return nil
	}))
	mustNoErr(t, srv.OnShortcut(func(_ context.Context, ev pluginapi.ShortcutTriggeredEvent, _ *Host) error {
		gotShortcut = ev
		return nil
	}))
	mustNoErr(t, srv.OnTurnRecovered(func(_ context.Context, req pluginapi.HostCallbackRequest, p pluginapi.TurnRecoveredPayload, _ *Host) error {
		gotRecReq = req
		gotRecPayload = p
		return nil
	}))
	mustNoErr(t, srv.OnAppQuitting(func(_ context.Context, _ *Host) error {
		quitCalled.Store(true)
		return nil
	}))

	// 1. 旧版宿主（v2.0..v2.11）握手必须返回 CodeIncompatible。
	hOld := startServer(t, New(pluginapi.Identity{ID: "fixture.v212only", Version: "1.0.0"}))
	oldHello, _ := json.Marshal(pluginapi.HelloRequest{
		PluginID:       "fixture.v212only",
		PluginVersion:  "1.0.0",
		ManifestSHA256: testManifestSHA,
		API:            pluginapi.VersionRange{Major: 2, MinMinor: 0, MaxMinor: 11},
		Nonce:          testNonce,
	})
	hOld.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpHello, TimeoutMs: 1000, Body: oldHello})
	oldResp := hOld.read()
	if oldResp.OK == nil || *oldResp.OK || oldResp.Error == nil || oldResp.Error.Code != pluginapi.CodeIncompatible {
		t.Fatalf("expected CodeIncompatible for legacy v2.11 host handshake, got %+v err=%+v", oldResp, oldResp.Error)
	}

	// 2. 正常 v2.12 握手后，全部 5 种 host.callback 均经 OpHostCallback 请求往返成功。
	h := startServer(t, srv)
	hr := h.handshake("fixture.v212cb", "1.0.0", 2)
	if hr.Selected != (pluginapi.Version{Major: 2, Minor: 12}) {
		t.Fatalf("expected selected 2.12, got %+v", hr.Selected)
	}

	sendCB := func(id string, req pluginapi.HostCallbackRequest) pluginapi.Envelope {
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatalf("marshal callback: %v", err)
		}
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: id, Op: pluginapi.OpHostCallback, TimeoutMs: 2000, Body: raw})
		return h.read()
	}

	if r := sendCB("h:2", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackAlarmFired, EventID: "cb-1",
		Payload: json.RawMessage(`{"alarmId":"morning","scheduledForUnixMs":1700000000000,"firedAtUnixMs":1700000001000}`),
	}); r.OK == nil || !*r.OK {
		t.Fatalf("alarm.fired callback failed: %+v err=%+v", r, r.Error)
	}
	if r := sendCB("h:3", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackNotificationClicked, EventID: "cb-2",
		Payload: json.RawMessage(`{"notificationId":"n-1","actionId":"open"}`),
	}); r.OK == nil || !*r.OK {
		t.Fatalf("notification.clicked callback failed: %+v err=%+v", r, r.Error)
	}
	if r := sendCB("h:4", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackShortcutTriggered, EventID: "cb-3",
		Payload: json.RawMessage(`{"id":"snap","accelerator":"Alt+A","gestureToken":"gt-1"}`),
	}); r.OK == nil || !*r.OK {
		t.Fatalf("shortcut.triggered callback failed: %+v err=%+v", r, r.Error)
	}
	if r := sendCB("h:5", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackTurnRecovered, EventID: "cb-4", SessionID: "s-1", TurnID: "turn-9",
		Payload: json.RawMessage(`{"stopReason":"interrupted","cwd":"/tmp/demo","permissionMode":"ask"}`),
	}); r.OK == nil || !*r.OK {
		t.Fatalf("turn.recovered callback failed: %+v err=%+v", r, r.Error)
	}
	if r := sendCB("h:6", pluginapi.HostCallbackRequest{
		Name: pluginapi.CallbackAppQuitting, EventID: "cb-5",
	}); r.OK == nil || !*r.OK {
		t.Fatalf("app.quitting callback failed: %+v err=%+v", r, r.Error)
	}

	if gotAlarm.AlarmID != "morning" || gotNotif.NotificationID != "n-1" || gotShortcut.ID != "snap" ||
		gotRecReq.SessionID != "s-1" || gotRecReq.TurnID != "turn-9" || gotRecPayload.StopReason != "interrupted" || !quitCalled.Load() {
		t.Fatalf("callback payloads mismatch: alarm=%+v notif=%+v shortcut=%+v recReq=%+v rec=%+v quit=%v",
			gotAlarm, gotNotif, gotShortcut, gotRecReq, gotRecPayload, quitCalled.Load())
	}

	// 3. 未注册回调处理器返回 CodeNotFound。
	srvEmpty := New(pluginapi.Identity{ID: "fixture.nocb", Version: "1.0.0"})
	hEmpty := startServer(t, srvEmpty)
	hEmpty.handshake("fixture.nocb", "1.0.0", 2)
	rawQuit, _ := json.Marshal(pluginapi.HostCallbackRequest{Name: pluginapi.CallbackAppQuitting, EventID: "cb-none"})
	hEmpty.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpHostCallback, TimeoutMs: 1000, Body: rawQuit})
	if r := hEmpty.read(); r.OK == nil || *r.OK || r.Error == nil || r.Error.Code != pluginapi.CodeNotFound {
		t.Fatalf("expected CodeNotFound for unregistered callback, got %+v err=%+v", r, r.Error)
	}
}

func TestSessionLivePerSessionSerialOrderAndCrossSessionParallel(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.live-order", Version: "1.0.0"})
	mustNoErr(t, srv.WithUIEventConcurrency(16))

	firstEntered := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	otherDone := make(chan struct{}, 1)
	allDone := make(chan struct{})

	var (
		mu       sync.Mutex
		inFlight atomic.Int32
		overlap  atomic.Bool
		gotSeqs  []uint64
	)
	const count = 12
	mustNoErr(t, srv.OnSessionLive(func(_ context.Context, frame pluginapi.SessionLiveFrame) error {
		if frame.SessionID == "s-other" {
			otherDone <- struct{}{}
			return nil
		}
		if inFlight.Add(1) > 1 {
			overlap.Store(true)
		}
		defer inFlight.Add(-1)

		if frame.Seq == 1 {
			firstEntered <- struct{}{}
			<-releaseFirst
		}
		mu.Lock()
		gotSeqs = append(gotSeqs, frame.Seq)
		finished := len(gotSeqs) == count
		mu.Unlock()
		if finished {
			close(allDone)
		}
		return nil
	}))

	h := startServer(t, srv)
	h.handshake("fixture.live-order", "1.0.0", 4)

	wantSeqs := make([]uint64, 0, count)
	for seq := uint64(1); seq <= count; seq++ {
		wantSeqs = append(wantSeqs, seq)
		body, _ := json.Marshal(pluginapi.SessionLiveFrame{
			SessionID: "s-serial",
			Seq:       seq,
			Phase:     pluginapi.LivePhaseStreaming,
			Running:   true,
			Active:    true,
			TextDelta: fmt.Sprintf("chunk-%d", seq),
		})
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpSessionLive, Body: body})
		if seq == 1 {
			waitChan(t, firstEntered, "s-serial seq=1 entered")
			// s-serial 阻塞期间，跨会话 s-other 必须并行执行不受阻塞。
			otherBody, _ := json.Marshal(pluginapi.SessionLiveFrame{
				SessionID: "s-other", Seq: 1, Phase: pluginapi.LivePhaseIdle,
			})
			h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpSessionLive, Body: otherBody})
			waitChan(t, otherDone, "s-other parallel delivery")
		}
	}
	close(releaseFirst)
	waitChan(t, allDone, "s-serial all live frames")

	if overlap.Load() {
		t.Fatal("same-session session.live frames executed concurrently")
	}
	mu.Lock()
	gotSnap := append([]uint64(nil), gotSeqs...)
	mu.Unlock()
	if !slices.Equal(gotSnap, wantSeqs) {
		t.Fatalf("same-session session.live frames arrived out of order: got=%v want=%v", gotSnap, wantSeqs)
	}
}
