// 验证动态工具通知授权与模型补全入站截止时间。
package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func TestToolsSyncGrantAndQuota(t *testing.T) {
	caller := capgate.CallerIdentity{PluginID: "com.example.tools"}
	synced, denied := 0, 0
	h := newMockPipeHarness(t, Callbacks{
		Caller:           func() capgate.CallerIdentity { return caller },
		CapabilityRouter: capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 1, Window: time.Minute}),
		OnToolsSync:      func([]pluginapi.ToolDef) { synced++ },
		OnCapabilityDeny: func() { denied++ },
	})
	notify := func() {
		t.Helper()
		if err := h.tr.handlePluginNotify(pluginapi.Envelope{Op: pluginapi.OpToolsSync, Body: json.RawMessage(`{"tools":[]}`)}); err != nil {
			t.Fatal(err)
		}
	}
	notify()
	if synced != 0 || denied != 1 {
		t.Errorf("缺少授权时同步 %d 次，拒绝 %d 次", synced, denied)
	}
	caller.Capabilities = []pluginapi.CapabilityGrant{{Name: pluginapi.CapToolsSync}}
	notify()
	notify()
	if synced != 1 {
		t.Fatalf("配额内应仅同步一次，实际 %d", synced)
	}
}

func TestModelCompleteInboundTimeout(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{})
	gate.Register(pluginapi.CapModelComplete, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		deadline, ok := ctx.Deadline()
		want := 120 * time.Second
		if req.Action == "short" {
			want = 5 * time.Second
		}
		if left := time.Until(deadline); !ok || left > want || left < want-time.Second {
			t.Errorf("实际剩余 %v，预期 %v", left, want)
		}
		return nil, nil
	})
	h := newMockPipeHarness(t, Callbacks{
		CapabilityRouter: gate,
		Caller: func() capgate.CallerIdentity {
			return capgate.CallerIdentity{PluginID: "com.example.model", Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapModelComplete}}}
		},
	})
	for _, c := range []struct {
		id, action string
		ms         int
	}{{"p:1", "long", pluginapi.MaxTimeoutMs}, {"p:2", "short", 5000}} {
		raw, err := json.Marshal(pluginapi.CapabilityRequest{Capability: pluginapi.CapModelComplete, Action: c.action, Payload: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		env := pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: c.id, Op: pluginapi.OpCapabilityRequest, TimeoutMs: c.ms, Body: raw}
		if err := h.writePluginFrame(env); err != nil {
			t.Fatal(err)
		}
		if reply, err := pluginapi.ReadFrame(h.inR); err != nil || reply.OK == nil || !*reply.OK {
			t.Fatalf("响应 %+v, err=%v", reply, err)
		}
	}
}

func TestUIPublishViewEventRequiresGrant(t *testing.T) {
	var drops atomic.Int32
	var received atomic.Int32
	h := newMockPipeHarness(t, Callbacks{
		PluginID:        "com.example.no_ui_cap",
		AllowUIPublish:  false,
		OnUIDrop:        func() { drops.Add(1) },
		OnUIHTMLPublish: func(pluginapi.UIPublishBody) { received.Add(1) },
	})

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind == pluginapi.KindRequest && env.Op == pluginapi.OpPing {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{}`),
				})
			}
		}
	}()

	evRaw, err := json.Marshal(pluginapi.UIPublishBody{
		SurfaceID: "panel-1",
		SlotID:    "panel-slot",
		Event:     "state.updated",
		Payload:   json.RawMessage(`{"ok":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.writePluginFrame(pluginapi.Envelope{
		V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpUIPublish, Body: evRaw,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.tr.Ping(context.Background()); err != nil {
		t.Fatalf("Ping after unauthorized ui.publish failed: %v", err)
	}

	if got := received.Load(); got != 0 {
		t.Fatalf("unauthorized ui.publish view event invoked OnUIHTMLPublish %d times, want 0", got)
	}
	if got := drops.Load(); got != 1 {
		t.Fatalf("unauthorized ui.publish drop count = %d, want 1", got)
	}
}

func TestUIPublishViewEventOrderedNonBlockingAndBounded(t *testing.T) {
	var drops atomic.Int32
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once

	wantCount := 1 + hostUIHTMLPublishQueueCapacity
	delivered := make(chan string, wantCount+4)

	h := newMockPipeHarness(t, Callbacks{
		PluginID:       "com.example.ui_burst",
		AllowUIPublish: true,
		OnUIDrop:       func() { drops.Add(1) },
		OnUIHTMLPublish: func(body pluginapi.UIPublishBody) {
			firstOnce.Do(func() {
				close(firstStarted)
				<-releaseFirst
			})
			delivered <- body.Event
		},
	})

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind == pluginapi.KindRequest && env.Op == pluginapi.OpPing {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{}`),
				})
			}
		}
	}()

	sendEvent := func(name string) {
		t.Helper()
		raw, err := json.Marshal(pluginapi.UIPublishBody{
			SurfaceID: "panel-1",
			Event:     name,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.writePluginFrame(pluginapi.Envelope{
			V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpUIPublish, Body: raw,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 发送首条事件并等待其阻塞在 OnUIHTMLPublish 回调内。
	sendEvent("ev-0")
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first OnUIHTMLPublish invocation")
	}

	// 2. 在回调持续阻塞期间写满队列并额外发送 3 条溢出事件。
	const overflow = 3
	for i := 1; i <= hostUIHTMLPublishQueueCapacity+overflow; i++ {
		sendEvent(fmt.Sprintf("ev-%d", i))
	}

	// 3. 即使 OnUIHTMLPublish 仍阻塞，readStdoutLoop 仍可立即完成心跳往返，且溢出事件精准记入 OnUIDrop。
	pingCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h.tr.Ping(pingCtx); err != nil {
		t.Fatalf("Ping stalled while OnUIHTMLPublish blocked: %v", err)
	}
	if got := drops.Load(); got != overflow {
		t.Fatalf("overflow drop count = %d, want %d", got, overflow)
	}

	// 4. 解除阻塞后，已入队事件按严格 FIFO 顺序全部送达。
	close(releaseFirst)
	for i := 0; i < wantCount; i++ {
		select {
		case got := <-delivered:
			want := fmt.Sprintf("ev-%d", i)
			if got != want {
				t.Fatalf("event[%d] = %q, want %q", i, got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for event %d/%d", i, wantCount)
		}
	}

	h.tr.CloseClean()
	select {
	case <-h.tr.UIHTMLDone():
	case <-time.After(time.Second):
		t.Fatal("UIHTMLDone() did not close promptly after CloseClean")
	}
}
