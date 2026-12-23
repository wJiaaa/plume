// telemetry_test.go 验证 telemetry.observe/list 能力的合并投影查询、脱敏、分页与权限/参数门控。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

func TestCapextTelemetryObserveListProjectionRedactionAndPagination(t *testing.T) {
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

	uSeq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "check Authorization: Bearer user_secret_token_123456"}},
		Timestamp: 1700000001000,
	})
	if err != nil {
		t.Fatal(err)
	}
	aSeq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:       llm.RoleAssistant,
		Provider:   "anthropic",
		Model:      "claude-test",
		StartedAt:  1700000001100,
		FinishedAt: 1700000001400,
		Timestamp:  1700000001400,
		StopReason: llm.StopToolUse,
		Content: []llm.Content{
			{Type: "tool_use", ID: "c-1", Name: "bash", Input: json.RawMessage(`{"cmd":"echo Bearer tool_secret_987654"}`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AppendTraceEvent(ctx, session.TraceEvent{
		SessionID:  sess.ID,
		EngineID:   "plume.default-harness",
		At:         1700000001400,
		Turn:       1,
		RecordSeq:  &aSeq,
		Source:     "request",
		Status:     "done",
		Summary:    "request step 1 -> tool_use",
		RequestID:  "req-1",
		Provider:   "anthropic",
		Model:      "claude-test",
		StartedAt:  1700000001100,
		FinishedAt: 1700000001400,
		DurationMs: 300,
		Usage:      &session.TraceUsage{Input: 80, Output: 20, CostUSD: 0.005},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Timestamp: 1700000001700,
		Content: []llm.Content{{
			Type:       "tool_result",
			ToolUseID:  "c-1",
			Name:       "bash",
			Result:     "ok sk-ant-api03-resultsecret1234567890",
			Summary:    "bash done",
			StartedAt:  1700000001450,
			DurationMs: 200,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = uSeq

	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{Store: store})
	caller := capgate.CallerIdentity{
		PluginID:     "com.plumeai.trace",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapTelemetryObserve, Reason: "inspect trace"}},
	}

	// 1. 门控检查：未授权插件被拒绝，非法动作被拒绝。
	noCapCaller := capgate.CallerIdentity{PluginID: "com.example.other"}
	if err := capgate.CheckAccess(noCapCaller, pluginapi.CapTelemetryObserve, pluginapi.TelemetryObserveActionList, nil); err == nil {
		t.Fatal("caller without telemetry.observe must be denied")
	}
	if err := capgate.CheckAccess(caller, pluginapi.CapTelemetryObserve, "delete", nil); err == nil {
		t.Fatal("unsupported telemetry.observe action must be rejected")
	}

	// 2. 分页读取第 1 页（limit=2）与第 2 页。
	req1Payload, _ := json.Marshal(pluginapi.TelemetryListRequest{SessionID: sess.ID, Offset: 0, Limit: 2})
	raw1, err := router.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapTelemetryObserve,
		Action:     pluginapi.TelemetryObserveActionList,
		Payload:    req1Payload,
	})
	if err != nil {
		t.Fatalf("telemetry.observe/list page 1 failed: %v", err)
	}
	var page1 pluginapi.TelemetryListResponse
	if err := json.Unmarshal(raw1, &page1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	if page1.Total != 4 || len(page1.Entries) != 2 || !page1.HasMore || page1.NextOffset != 2 || page1.EngineID != "plume.default-harness" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	req2Payload, _ := json.Marshal(pluginapi.TelemetryListRequest{SessionID: sess.ID, Offset: page1.NextOffset, Limit: 10})
	raw2, err := router.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapTelemetryObserve,
		Action:     pluginapi.TelemetryObserveActionList,
		Payload:    req2Payload,
	})
	if err != nil {
		t.Fatalf("telemetry.observe/list page 2 failed: %v", err)
	}
	var page2 pluginapi.TelemetryListResponse
	if err := json.Unmarshal(raw2, &page2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	if len(page2.Entries) != 2 || page2.HasMore || page2.NextOffset != 4 {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// 3. 核验全部条目脱敏且 tool-call 保留精确时间戳。
	all := append(page1.Entries, page2.Entries...)
	for _, ev := range all {
		joined := ev.Summary + "\n" + ev.Detail + "\n" + ev.Input + "\n" + ev.Output
		for _, leak := range []string{"user_secret_token_123456", "tool_secret_987654", "resultsecret1234567890"} {
			if strings.Contains(joined, leak) {
				t.Fatalf("telemetry.observe/list leaked secret %q in %+v", leak, ev)
			}
		}
	}
	if all[2].Source != pluginapi.TelemetrySourceToolCall || all[2].StartedAt != 1700000001450 || all[2].DurationMs != 200 {
		t.Fatalf("unexpected tool-call entry: %+v", all[2])
	}

	// 4. 查询不存在的会话返回 CodeNotFound。
	missPayload, _ := json.Marshal(pluginapi.TelemetryListRequest{SessionID: "sess-missing"})
	_, err = router.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapTelemetryObserve,
		Action:     pluginapi.TelemetryObserveActionList,
		Payload:    missPayload,
	})
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeNotFound {
		t.Fatalf("expected CodeNotFound for missing session, got %v", err)
	}
}
