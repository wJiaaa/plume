// telemetry_test.go 验证 Runtime.NewTelemetryObserver 订阅门控、按会话单调 seq、超限兜底裁剪、HookTrace 过滤与 PublishSessionTruncated。
package pluginruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/session"
	pluginhost "plume/internal/plugin/host"
)

func makeTelemetryReceiverStream(ch chan<- pluginapi.HookEvent, starts *atomic.Int32) func(context.Context, io.Reader, io.Writer) error {
	return func(ctx context.Context, r io.Reader, w io.Writer) error {
		if starts != nil {
			starts.Add(1)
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
				raw, _ := json.Marshal(pluginapi.HelloResponse{
					PluginID:       req.PluginID,
					PluginVersion:  req.PluginVersion,
					ManifestSHA256: req.ManifestSHA256,
					Selected:       pluginapi.Version{Major: pluginapi.ProtocolVersion, Minor: 12},
					Nonce:          req.Nonce,
					Concurrency:    req.Concurrency,
				})
				if err := pluginapi.WriteFrame(w, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: raw,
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
				if json.Unmarshal(env.Body, &ev) == nil && ch != nil {
					ch <- ev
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

func TestRuntimeTelemetryObserverSeqTruncationAndOversizedFallback(t *testing.T) {
	ctx := context.Background()
	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir()}, nil)
	defer func() { _ = rt.Close(ctx) }()

	obs := rt.NewTelemetryObserver()
	if obs.Enabled() {
		t.Fatal("observer must be disabled when no telemetry subscriber is ready")
	}

	hookCh := make(chan pluginapi.HookEvent, 16)
	var starts atomic.Int32
	if err := rt.RegisterBuiltinContractPlugin(BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.trace-rx",
			Version:         "1.0.0",
			DisplayName:     "Trace Receiver",
			API:             pluginapi.V2_12Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Events: []pluginapi.EventHook{
				pluginapi.EventTelemetry,
				pluginapi.EventSessionTruncated,
				pluginapi.EventSessionDeleted,
			},
			Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapTelemetryObserve, Reason: "observe telemetry"}},
			Tools: []pluginapi.ToolDef{{
				Name:        "wake",
				Description: "wake receiver",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}},
		},
		RunStream: makeTelemetryReceiverStream(hookCh, &starts),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin: %v", err)
	}
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	// 1. 休眠态下 observer 仍短路，PublishSessionTruncated 亦绝不冷启动插件。
	if obs.Enabled() {
		t.Fatal("dormant subscriber must keep observer disabled")
	}
	obs.Record(telemetry.Event{SessionID: "s1", At: 1000, Source: telemetry.SourceUser, Summary: "ignored"})
	rt.PublishSessionTruncated(ctx, "s1", 1700000001000)
	if starts.Load() != 0 {
		t.Fatalf("telemetry/truncated must not cold-start dormant plugin, starts=%d", starts.Load())
	}

	// 2. 拉起插件至 Ready 态。
	if _, err := rt.Host().Call(ctx, "plume.trace-rx/wake", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("wake receiver failed: %v", err)
	}
	if !obs.Enabled() {
		t.Fatal("ready subscriber must enable telemetry observer")
	}

	readEvent := func() pluginapi.HookEvent {
		t.Helper()
		select {
		case ev := <-hookCh:
			return ev
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for hook event")
			return pluginapi.HookEvent{}
		}
	}

	// 3. 按会话分配单调 seq，且包含 EngineID / RequestMeta / Usage。
	obs.Record(telemetry.Event{
		SessionID: "s1",
		EngineID:  "plume.default-harness",
		At:        1700000000100,
		Turn:      1,
		Source:    telemetry.SourceRequest,
		Status:    telemetry.StatusDone,
		Summary:   "step 1 Bearer secret_token_12345678",
		Provider:  "anthropic",
		Model:     "claude-sonnet",
		Usage:     &telemetry.UsageSnapshot{Input: 100, Output: 50, CostUSD: 0.01},
		Request:   &telemetry.RequestMeta{MessageCount: 3, ToolCount: 2, ToolNames: []string{"read", "bash"}, StopReason: "end_turn"},
	})
	obs.Record(telemetry.Event{
		SessionID: "s1",
		EngineID:  "plume.default-harness",
		At:        1700000000200,
		Turn:      1,
		Source:    telemetry.SourceAssistant,
		Status:    telemetry.StatusDone,
		Summary:   "reply",
		Output:    "hello",
	})

	// 4. RecordHookTrace 过滤 step.end / context.compact / 空层，仅放行真实钩子轨迹。
	obs.RecordHookTrace("s1", "c1", "r1", telemetry.HookTrace{Hook: "step.end", Layers: []telemetry.HookPass{{Plugin: "p1", Outcome: "next"}}})
	obs.RecordHookTrace("s1", "c1", "r1", telemetry.HookTrace{Hook: "context.compact", Layers: []telemetry.HookPass{{Plugin: "p1", Outcome: "next"}}})
	obs.RecordHookTrace("s1", "c1", "r1", telemetry.HookTrace{Hook: "tool.execute"})
	obs.RecordHookTrace("s1", "c1", "r1", telemetry.HookTrace{
		Hook:   "tool.execute",
		Inner:  "ran",
		Layers: []telemetry.HookPass{{Plugin: "hooks.user", Order: 1, Outcome: "next", ChangedInput: true}},
	})

	// 5. 超出 MaxPayloadBytes 的巨型事件触发兜底裁剪仍可合法解码。
	obs.Record(telemetry.Event{
		SessionID: "s1",
		EngineID:  "codex",
		At:        1700000000300,
		Source:    telemetry.SourceToolResult,
		Status:    telemetry.StatusDone,
		Summary:   "huge tool output",
		Input:     strings.Repeat("i", 160*1024),
		Output:    strings.Repeat("o", 160*1024),
		Detail:    strings.Repeat("d", 160*1024),
	})

	ev1, err := pluginapi.DecodeTelemetryEvent(readEvent())
	if err != nil {
		t.Fatalf("DecodeTelemetryEvent #1: %v", err)
	}
	if ev1.Seq != 1 || ev1.EngineID != "plume.default-harness" || ev1.Request == nil || ev1.Request.ToolCount != 2 {
		t.Fatalf("unexpected telemetry event #1: %+v", ev1)
	}
	if strings.Contains(ev1.Summary, "secret_token_12345678") {
		t.Fatalf("telemetry summary was not redacted: %q", ev1.Summary)
	}

	ev2, err := pluginapi.DecodeTelemetryEvent(readEvent())
	if err != nil || ev2.Seq != 2 || ev2.Source != pluginapi.TelemetrySourceAssistant {
		t.Fatalf("unexpected telemetry event #2: ev=%+v err=%v", ev2, err)
	}

	ev3, err := pluginapi.DecodeTelemetryEvent(readEvent())
	if err != nil || ev3.Seq != 3 || ev3.Source != pluginapi.TelemetrySourceHook || ev3.HookTrace == nil || ev3.HookTrace.Hook != "tool.execute" {
		t.Fatalf("unexpected hook telemetry event #3: ev=%+v err=%v", ev3, err)
	}

	rawEv4 := readEvent()
	if len(rawEv4.Payload) > pluginapi.MaxPayloadBytes {
		t.Fatalf("oversized telemetry payload was not trimmed: len=%d", len(rawEv4.Payload))
	}
	ev4, err := pluginapi.DecodeTelemetryEvent(rawEv4)
	if err != nil || ev4.Seq != 4 || ev4.EngineID != "codex" {
		t.Fatalf("unexpected trimmed telemetry event #4: ev=%+v err=%v", ev4, err)
	}

	// 6. PublishSessionTruncated 正确编码 CutoffMs。
	rt.PublishSessionTruncated(ctx, "s1", 1700000009999)
	truncHook := readEvent()
	truncPayload, err := pluginapi.DecodeSessionTruncatedPayload(truncHook)
	if err != nil || truncPayload.CutoffMs != 1700000009999 {
		t.Fatalf("DecodeSessionTruncatedPayload failed: got=%+v err=%v", truncPayload, err)
	}

	// 7. session.deleted 必须清理该会话的 seq 计数器，后续同 ID 重建从 seq=1 起步。
	rt.PublishLifecycle(ctx, pluginapi.HookEvent{Name: pluginapi.EventSessionDeleted, SessionID: "s1"})
	delHook := readEvent()
	if delHook.Name != pluginapi.EventSessionDeleted {
		t.Fatalf("expected session.deleted event, got %+v", delHook)
	}
	obs.Record(telemetry.Event{SessionID: "s1", At: 1700000010000, Source: telemetry.SourceUser, Summary: "reborn"})
	reborn, err := pluginapi.DecodeTelemetryEvent(readEvent())
	if err != nil || reborn.Seq != 1 {
		t.Fatalf("expected seq reset to 1 after session.deleted cleanup, got ev=%+v err=%v", reborn, err)
	}
}

func TestRuntimeTelemetryConcurrentRecordPreservesSeqOrder(t *testing.T) {
	ctx := context.Background()
	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir()}, nil)
	defer func() { _ = rt.Close(ctx) }()

	const workers = 8
	const perWorker = 4
	const total = workers * perWorker

	hookCh := make(chan pluginapi.HookEvent, total+8)
	if err := rt.RegisterBuiltinContractPlugin(BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.trace-conc",
			Version:         "1.0.0",
			DisplayName:     "Trace Concurrent",
			API:             pluginapi.V2_12Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Events:          []pluginapi.EventHook{pluginapi.EventTelemetry},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapTelemetryObserve, Reason: "observe"}},
			Tools: []pluginapi.ToolDef{{
				Name:        "wake",
				Description: "wake",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}},
		},
		RunStream: makeTelemetryReceiverStream(hookCh, nil),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin: %v", err)
	}
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	if _, err := rt.Host().Call(ctx, "plume.trace-conc/wake", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("wake receiver: %v", err)
	}

	obs := rt.NewTelemetryObserver()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		workerIdx := w
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < perWorker; j++ {
				payload := strings.Repeat("a", (workerIdx%4)*2048)
				obs.Record(telemetry.Event{
					SessionID: "s-conc",
					EngineID:  "plume.default-harness",
					At:        1700000000000 + int64(workerIdx*10+j),
					Turn:      1,
					Source:    telemetry.SourceToolCall,
					Status:    telemetry.StatusRunning,
					Summary:   "tool read",
					Input:     payload,
				})
			}
		}()
	}
	close(start)
	wg.Wait()

	for wantSeq := int64(1); wantSeq <= total; wantSeq++ {
		select {
		case raw := <-hookCh:
			ev, err := pluginapi.DecodeTelemetryEvent(raw)
			if err != nil {
				t.Fatalf("decode #%d: %v", wantSeq, err)
			}
			if ev.Seq != wantSeq {
				t.Fatalf("concurrent telemetry seq out of order: got=%d want=%d", ev.Seq, wantSeq)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for telemetry seq %d/%d", wantSeq, total)
		}
	}
}

func TestRuntimeTelemetryDefaultPersistWithoutPluginAndLivePushWhenReady(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	rt := NewWithConfig(pluginhost.Config{DataDir: tmp}, nil)
	defer func() { _ = rt.Close(ctx) }()
	rt.SetSessionStore(store)

	obs := rt.NewTelemetryObserver()
	// 1. 即使未安装任何遥测插件，绑定 sessionStore 后宿主默认始终开启轻量落盘。
	if !obs.Enabled() {
		t.Fatal("observer must be enabled when sessionStore is bound even without telemetry plugins")
	}
	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001000, Turn: 1,
		Source: telemetry.SourceLifecycle, Status: telemetry.StatusRunning, Summary: "turn start",
	})
	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001050, Turn: 1,
		Source: telemetry.SourceUser, Status: telemetry.StatusDone, Summary: "user text should not duplicate",
	})
	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001200, Turn: 1,
		Source: telemetry.SourceRequest, Status: telemetry.StatusDone, Summary: "request Bearer secret_persist_123456",
		RequestID: "r1", Usage: &telemetry.UsageSnapshot{Input: 50, Output: 10, CostUSD: 0.002},
	})

	rawPersisted, err := store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListRawTraceEvents: %v", err)
	}
	if len(rawPersisted) != 2 || rawPersisted[0].Source != "lifecycle" || rawPersisted[1].Source != "request" {
		t.Fatalf("expected only lightweight lifecycle+request persisted without user duplication, got=%+v", rawPersisted)
	}
	if strings.Contains(rawPersisted[1].Summary, "secret_persist_123456") {
		t.Fatalf("persisted trace event leaked secret: %q", rawPersisted[1].Summary)
	}

	// 2. 注册休眠态 onDemand 插件后继续落盘，绝不冷启动该插件。
	hookCh := make(chan pluginapi.HookEvent, 8)
	var starts atomic.Int32
	if err := rt.RegisterBuiltinContractPlugin(BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.trace-ondemand",
			Version:         "1.0.0",
			DisplayName:     "Trace OnDemand",
			API:             pluginapi.V2_12Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Events:          []pluginapi.EventHook{pluginapi.EventTelemetry},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapTelemetryObserve, Reason: "observe"}},
			Tools: []pluginapi.ToolDef{{
				Name:        "wake",
				Description: "wake",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}},
		},
		RunStream: makeTelemetryReceiverStream(hookCh, &starts),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin: %v", err)
	}
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001300, Turn: 1,
		Source: telemetry.SourceApproval, Status: telemetry.StatusDone, Summary: "approval bash: approved",
	})
	if starts.Load() != 0 {
		t.Fatalf("persisting trace must not wake dormant onDemand plugin, starts=%d", starts.Load())
	}
	rawPersisted, err = store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil || len(rawPersisted) != 3 {
		t.Fatalf("expected 3 persisted events while dormant, got=%d err=%v", len(rawPersisted), err)
	}

	// 3. 唤醒插件后，事件先落盘再自动实时推送给已就绪插件。
	if _, err := rt.Host().Call(ctx, "plume.trace-ondemand/wake", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("wake plugin: %v", err)
	}
	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001400, Turn: 1,
		Source: telemetry.SourceLifecycle, Status: telemetry.StatusDone, Summary: "turn end: done",
	})
	select {
	case rawHook := <-hookCh:
		ev, derr := pluginapi.DecodeTelemetryEvent(rawHook)
		if derr != nil || ev.Summary != "turn end: done" || ev.Seq != 1 {
			t.Fatalf("unexpected live pushed event: ev=%+v err=%v", ev, derr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live telemetry push")
	}
	rawPersisted, err = store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil || len(rawPersisted) != 4 || rawPersisted[3].Summary != "turn end: done" {
		t.Fatalf("expected live event also persisted first, got=%+v err=%v", rawPersisted, err)
	}

	// 4. 实时遥测出站瘦身不伤落盘：system.Input 完整持久化且保持去重，live 副本剥离 Input/Output、Detail 脱敏限幅 <=4KiB 且保留 RecordSeq=0。
	sysPrompt := "SYSTEM_PROMPT_BODY_" + strings.Repeat("S", 6000) + " Bearer sys_secret_token_9999"
	bigDetail := "DETAIL_HEAD Bearer detail_secret_8888 " + strings.Repeat("详", 3000)
	zeroSeq := 0
	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001500, Turn: 2, RecordSeq: &zeroSeq,
		Source: telemetry.SourceSystem, Status: telemetry.StatusDone, Summary: "system prompt",
		Input: sysPrompt, Output: "huge-output-" + strings.Repeat("O", 5000), Detail: bigDetail,
	})
	// 相同 system.Input 第二次上报应在 sessions.db trace_events 内保持去重。
	obs.Record(telemetry.Event{
		SessionID: sess.ID, EngineID: "plume.default-harness", At: 1700000001600, Turn: 3, RecordSeq: &zeroSeq,
		Source: telemetry.SourceSystem, Status: telemetry.StatusDone, Summary: "system prompt",
		Input: sysPrompt,
	})

	select {
	case rawHook := <-hookCh:
		liveEv, derr := pluginapi.DecodeTelemetryEvent(rawHook)
		if derr != nil {
			t.Fatalf("DecodeTelemetryEvent live slim: %v", derr)
		}
		if liveEv.Input != "" || liveEv.Output != "" {
			t.Fatalf("live telemetry must strip Input/Output, got input=%d output=%d", len(liveEv.Input), len(liveEv.Output))
		}
		if len(liveEv.Detail) > maxLiveTelemetryDetailBytes || strings.Contains(liveEv.Detail, "detail_secret_8888") {
			t.Fatalf("live telemetry Detail must be redacted and <= %d bytes, len=%d detail=%q", maxLiveTelemetryDetailBytes, len(liveEv.Detail), liveEv.Detail)
		}
		if liveEv.RecordSeq == nil || *liveEv.RecordSeq != 0 {
			t.Fatalf("live telemetry must preserve RecordSeq=0, got %v", liveEv.RecordSeq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slimmed live telemetry event")
	}
	<-hookCh // drain second system live event

	rawPersisted, err = store.ListRawTraceEvents(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListRawTraceEvents after system prompt: %v", err)
	}
	sysCount := 0
	for _, te := range rawPersisted {
		if te.Source != "system" {
			continue
		}
		sysCount++
		if !strings.HasPrefix(te.Input, "SYSTEM_PROMPT_BODY_") || strings.Contains(te.Input, "sys_secret_token_9999") {
			t.Fatalf("persisted system.Input must preserve full redacted prompt, got len=%d", len(te.Input))
		}
		if te.RecordSeq == nil || *te.RecordSeq != 0 {
			t.Fatalf("persisted trace_events must preserve RecordSeq=0, got %v", te.RecordSeq)
		}
	}
	if sysCount != 1 {
		t.Fatalf("persisted system.Input deduplication broken: expected 1 system row, got %d", sysCount)
	}
}
