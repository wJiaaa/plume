// telemetry_dispatch_test.go 验证 Host.HasEventSubscribers 订阅门控、telemetry.observe 能力复核与零冷启动防线。
package pluginhost

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func makeInProcTelemetryStream(gotCh chan<- pluginapi.HookEvent, started *atomic.Int32) func(context.Context, io.Reader, io.Writer) error {
	return func(ctx context.Context, r io.Reader, w io.Writer) error {
		if started != nil {
			started.Add(1)
		}
		okTrue := true
		br := bufio.NewReader(r)
		for {
			env, err := pluginapi.ReadFrame(br)
			if err != nil {
				return err
			}
			switch env.Op {
			case pluginapi.OpHello:
				req, derr := pluginapi.DecodeHelloRequest(env.Body)
				if derr != nil {
					return derr
				}
				resp, _ := json.Marshal(pluginapi.HelloResponse{
					PluginID:       req.PluginID,
					PluginVersion:  req.PluginVersion,
					ManifestSHA256: req.ManifestSHA256,
					Selected:       pluginapi.Version{Major: pluginapi.ProtocolVersion, Minor: 12},
					Nonce:          req.Nonce,
					Concurrency:    req.Concurrency,
				})
				if err := pluginapi.WriteFrame(w, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: resp,
				}); err != nil {
					return err
				}
			case pluginapi.OpPing:
				if err := pluginapi.WriteFrame(w, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: json.RawMessage(`{}`),
				}); err != nil {
					return err
				}
			case pluginapi.OpToolCall:
				raw, _ := json.Marshal(pluginapi.ToolResult{Content: "ok", Output: json.RawMessage(`{"ok":true}`)})
				if err := pluginapi.WriteFrame(w, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: raw,
				}); err != nil {
					return err
				}
			case pluginapi.OpShutdown:
				_ = pluginapi.WriteFrame(w, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: json.RawMessage(`{}`),
				})
				return nil
			case pluginapi.OpHookEvent:
				var ev pluginapi.HookEvent
				if json.Unmarshal(env.Body, &ev) == nil && gotCh != nil {
					select {
					case gotCh <- ev:
					default:
					}
				}
				if env.Kind == pluginapi.KindRequest {
					_ = pluginapi.WriteFrame(w, pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: json.RawMessage(`{}`),
					})
				}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
}

func TestHasEventSubscribersAndTelemetryCapabilityAndNoColdWake(t *testing.T) {
	ctx := context.Background()
	h := New(Config{DataDir: t.TempDir()})
	defer func() { _ = h.Close(ctx) }()

	// 无插件时必须返回 false。
	if h.HasEventSubscribers(pluginapi.EventTelemetry) || h.HasEventSubscribers(pluginapi.EventSessionTruncated) {
		t.Fatal("empty host must report HasEventSubscribers=false")
	}

	gotCh := make(chan pluginapi.HookEvent, 8)
	var starts atomic.Int32
	if err := h.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.trace-test",
			Version:         "1.0.0",
			DisplayName:     "Trace Test",
			API:             pluginapi.V2_12Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Events:          []pluginapi.EventHook{pluginapi.EventTelemetry, pluginapi.EventSessionTruncated},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapTelemetryObserve, Reason: "test"}},
			Tools: []pluginapi.ToolDef{{
				Name:        "ping",
				Description: "wake plugin",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}},
		},
		RunStream: makeInProcTelemetryStream(gotCh, &starts),
	}); err != nil {
		t.Fatalf("RegisterInProcessPlugin: %v", err)
	}
	if _, err := h.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// 插件处于休眠态（未 Ready）：HasEventSubscribers 必须为 false，且 EmitHook 绝不能冷启动它。
	if h.HasEventSubscribers(pluginapi.EventTelemetry) {
		t.Fatal("dormant subscriber must not make HasEventSubscribers(telemetry.event)=true")
	}
	telPayload, _ := json.Marshal(pluginapi.TelemetryEvent{
		Seq: 1, SessionID: "s1", At: time.Now().UnixMilli(), Source: pluginapi.TelemetrySourceUser, Summary: "hi",
	})
	h.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventTelemetry, EventID: "e-dormant-tel", SessionID: "s1", Payload: telPayload,
	}, "plume.trace-test", []string{"plume.trace-test"})
	h.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventSessionTruncated, EventID: "e-dormant-trunc", SessionID: "s1", Payload: json.RawMessage(`{"cutoffMs":100}`),
	}, "plume.trace-test", []string{"plume.trace-test"})
	if starts.Load() != 0 {
		t.Fatalf("telemetry.event and session.truncated must never cold-wake dormant plugin, starts=%d", starts.Load())
	}

	// 通过工具调用拉起插件至 Ready 态后，HasEventSubscribers 应返回 true，且广播真实送达。
	if _, err := h.Call(ctx, "plume.trace-test/ping", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("wake plugin via Call: %v", err)
	}
	if !h.HasEventSubscribers(pluginapi.EventTelemetry) {
		t.Fatal("ready subscriber with telemetry.observe must report HasEventSubscribers(telemetry.event)=true")
	}
	if !h.HasEventSubscribers(pluginapi.EventSessionTruncated) {
		t.Fatal("ready subscriber must report HasEventSubscribers(session.truncated)=true")
	}
	if h.HasEventSubscribers(pluginapi.EventSessionOpened) {
		t.Fatal("unsubscribed event must report HasEventSubscribers=false")
	}

	h.Emit(pluginapi.HookEvent{
		Name: pluginapi.EventTelemetry, EventID: "e-ready-tel", SessionID: "s1", Payload: telPayload,
	})
	select {
	case ev := <-gotCh:
		if ev.Name != pluginapi.EventTelemetry || ev.EventID != "e-ready-tel" {
			t.Fatalf("unexpected delivered event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for telemetry.event delivery")
	}

	// 纵深防线复核：若实例缺少 CapTelemetryObserve（即使异常写入 events 表），HasEventSubscribers 与 emitWithOwner 均必须拦截。
	h.mu.RLock()
	ep := h.externals["plume.trace-test"]
	h.mu.RUnlock()
	ep.mu.Lock()
	stripped := *ep.current
	stripped.Manifest.Capabilities = nil
	ep.current = &stripped
	ep.mu.Unlock()

	if h.HasEventSubscribers(pluginapi.EventTelemetry) {
		t.Fatal("subscriber without telemetry.observe must be rejected by HasEventSubscribers")
	}
	h.Emit(pluginapi.HookEvent{
		Name: pluginapi.EventTelemetry, EventID: "e-blocked-cap", SessionID: "s1", Payload: telPayload,
	})
	select {
	case ev := <-gotCh:
		t.Fatalf("event without CapTelemetryObserve must not be delivered, got %+v", ev)
	case <-time.After(80 * time.Millisecond):
	}
	h.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventTelemetry, EventID: "e-blocked-wake", SessionID: "s1", Payload: telPayload,
	}, "plume.trace-test", []string{"plume.trace-test"})
	select {
	case ev := <-gotCh:
		t.Fatalf("EmitHook must reject telemetry.event when capability is missing, got %+v", ev)
	case <-time.After(80 * time.Millisecond):
	}
}
