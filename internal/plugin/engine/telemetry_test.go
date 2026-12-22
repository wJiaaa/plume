// telemetry_test.go 验证外部执行引擎全链路遥测上报、EngineID 标记、脱敏与无订阅者零开销短路。
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type captureEngineTelemetry struct {
	mu      sync.Mutex
	enabled bool
	events  []telemetry.Event
}

func (c *captureEngineTelemetry) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

func (c *captureEngineTelemetry) SetEnabled(v bool) {
	c.mu.Lock()
	c.enabled = v
	c.mu.Unlock()
}

func (c *captureEngineTelemetry) Record(ev telemetry.Event) {
	c.mu.Lock()
	c.events = append(c.events, ev)
	c.mu.Unlock()
}

func (c *captureEngineTelemetry) RecordHookTrace(string, string, string, telemetry.HookTrace) {}

func (c *captureEngineTelemetry) Snapshot() []telemetry.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]telemetry.Event, len(c.events))
	copy(out, c.events)
	return out
}

func TestPluginTurnEngineTelemetryFullFlowAndRedaction(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	obs := &captureEngineTelemetry{enabled: true}
	runner := newTestRunner()
	runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		emit(pluginapi.EngineTurnEvent{Kind: "retry", Attempt: 1, MaxAttempts: 3, RetryAfterMs: 120, Text: "429 Bearer retry_secret_12345678"})
		emit(pluginapi.EngineTurnEvent{Kind: "compaction", UsedTokens: 1200, WindowTokens: 8000})
		emit(pluginapi.EngineTurnEvent{Kind: "thinking", Text: "thinking Bearer think_secret_12345678"})
		emit(pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "call-1", ToolName: "bash", ToolInput: json.RawMessage(`{"token":"tool_in_secret_12345678"}`)})
		emit(pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "call-1", ToolName: "bash", ToolOutput: "Bearer tool_out_secret_12345678"})
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "final answer with sk-ant-api03-finalanswersecret123456"})
		return pluginapi.EngineTurnResult{
			StopReason:       "done",
			InputTokens:      1000,
			OutputTokens:     250,
			CacheReadTokens:  400,
			CacheWriteTokens: 100,
		}, nil
	}

	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner:  runner,
		AgentID: "eng-a",
		Model:   ModelSpec{AgentID: "eng-a", ProviderID: "eng-a", ModelID: "coder-pro"},
		Deps:    Deps{Store: store, Telemetry: obs},
	})
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0}
	_, err = eng.RunTurn(ctx, nil, agent.TurnRequest{
		SessionID: sess.ID,
		TurnID:    "turn-ext-1",
		Text:      "please check Bearer user_secret_12345678",
		Scope:     workspace.Scope{CWD: t.TempDir()},
		Pricing:   pricing,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	events := obs.Snapshot()
	seen := map[telemetry.Source]int{}
	var reqWithUsage *telemetry.Event
	var endLifecycle *telemetry.Event
	for i := range events {
		ev := events[i]
		seen[ev.Source]++
		if ev.EngineID != "coder-a" {
			t.Fatalf("expected EngineID=coder-a on %s event, got %+v", ev.Source, ev)
		}
		joined := ev.Summary + "\n" + ev.Detail + "\n" + ev.Input + "\n" + ev.Output
		for _, leak := range []string{
			"user_secret_12345678",
			"retry_secret_12345678",
			"think_secret_12345678",
			"tool_in_secret_12345678",
			"tool_out_secret_12345678",
			"finalanswersecret123456",
		} {
			if strings.Contains(joined, leak) {
				t.Fatalf("external engine telemetry leaked %s: %+v", leak, ev)
			}
		}
		if ev.Source == telemetry.SourceRequest && ev.Usage != nil {
			cp := ev
			reqWithUsage = &cp
		}
		if ev.Source == telemetry.SourceLifecycle && ev.Status == telemetry.StatusDone {
			cp := ev
			endLifecycle = &cp
		}
	}
	for _, want := range []telemetry.Source{
		telemetry.SourceLifecycle,
		telemetry.SourceUser,
		telemetry.SourceRetry,
		telemetry.SourceCompaction,
		telemetry.SourceThinking,
		telemetry.SourceAssistant,
		telemetry.SourceToolCall,
		telemetry.SourceToolResult,
		telemetry.SourceRequest,
	} {
		if seen[want] == 0 {
			t.Fatalf("missing external engine telemetry source %s, got=%+v", want, seen)
		}
	}
	if reqWithUsage == nil || reqWithUsage.Provider != "eng-a" || reqWithUsage.Model != "coder-pro" {
		t.Fatalf("expected final SourceRequest with usage/provider/model, got %+v", reqWithUsage)
	}
	if reqWithUsage.Usage.Input != 1000 || reqWithUsage.Usage.Output != 250 || reqWithUsage.Usage.CostUSD <= 0 {
		t.Fatalf("unexpected external engine usage/cost: %+v", reqWithUsage.Usage)
	}
	if reqWithUsage.Request == nil || reqWithUsage.Request.StopReason != llm.StopDone {
		t.Fatalf("unexpected external engine RequestMeta: %+v", reqWithUsage.Request)
	}
	if endLifecycle == nil {
		t.Fatal("missing final SourceLifecycle done event")
	}

	// 验证 step 1 请求元数据包含工具名 bash。
	foundToolReq := false
	for _, ev := range events {
		if ev.Source == telemetry.SourceRequest && ev.Request != nil && slices.Contains(ev.Request.ToolNames, "bash") {
			foundToolReq = true
			break
		}
	}
	if !foundToolReq {
		t.Fatalf("expected step SourceRequest to record bash in ToolNames, got %+v", events)
	}
}

func TestPluginTurnEngineTelemetryDisabledShortCircuitAndTerminalStatuses(t *testing.T) {
	obs := &captureEngineTelemetry{enabled: false}
	runner := newTestRunner()
	runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "hello"})
		return pluginapi.EngineTurnResult{StopReason: "done", InputTokens: 10, OutputTokens: 5}, nil
	}
	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner:  runner,
		AgentID: "eng-a",
		Model:   ModelSpec{AgentID: "eng-a", ProviderID: "eng-a", ModelID: "m1"},
		Deps:    Deps{Telemetry: obs},
	})
	if _, err := eng.RunTurn(context.Background(), nil, agent.TurnRequest{
		SessionID: "s-off",
		Text:      "hi",
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn disabled failed: %v", err)
	}
	if len(obs.Snapshot()) != 0 {
		t.Fatalf("disabled observer must emit zero events, got %d", len(obs.Snapshot()))
	}

	// 启用后分别验证 error 与 interrupted 终态。
	obs.SetEnabled(true)
	runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		return pluginapi.EngineTurnResult{}, errors.New("upstream boom")
	}
	_, _ = eng.RunTurn(context.Background(), nil, agent.TurnRequest{SessionID: "s-err", Text: "boom"}, agent.TurnCallbacks{})
	var sawErrEnd bool
	for _, ev := range obs.Snapshot() {
		if ev.SessionID == "s-err" && ev.Source == telemetry.SourceLifecycle && ev.Status == telemetry.StatusError {
			sawErrEnd = true
		}
	}
	if !sawErrEnd {
		t.Fatalf("expected StatusError lifecycle end for failed turn, got %+v", obs.Snapshot())
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	runner.onRun = func(c context.Context, _ string, _ pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		return pluginapi.EngineTurnResult{}, c.Err()
	}
	_, _ = eng.RunTurn(cancelCtx, nil, agent.TurnRequest{SessionID: "s-int", Text: "stop"}, agent.TurnCallbacks{})
	var sawIntEnd bool
	for _, ev := range obs.Snapshot() {
		if ev.SessionID == "s-int" && ev.Source == telemetry.SourceLifecycle && ev.Status == telemetry.StatusInterrupted {
			sawIntEnd = true
		}
	}
	if !sawIntEnd {
		t.Fatalf("expected StatusInterrupted lifecycle end for cancelled turn, got %+v", obs.Snapshot())
	}
}
