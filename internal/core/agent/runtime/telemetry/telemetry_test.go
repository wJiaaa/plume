// telemetry_test.go 验证纯内存遥测包的零开销短路、凭据脱敏、UTF-8 截断与全部采集辅助行为。
package telemetry

import (
	"errors"
	"strings"
	"testing"
)

type spyObserver struct {
	enabled bool
	events  []Event
	traces  []HookTrace
}

func (s *spyObserver) Enabled() bool { return s.enabled }

func (s *spyObserver) Record(ev Event) {
	s.events = append(s.events, ev)
}

func (s *spyObserver) RecordHookTrace(_, _, _ string, trace HookTrace) {
	s.traces = append(s.traces, trace)
}

func TestClipTextAndSanitizeText(t *testing.T) {
	if got := ClipText("hello", 10); got != "hello" {
		t.Fatalf("unexpected ClipText short: %q", got)
	}
	if got := ClipText("你好世界abc", 4); got != "你好世界…" {
		t.Fatalf("unexpected ClipText unicode: %q", got)
	}
	secret := "Authorization: Bearer sk-ant-api03-verysecretvalue1234567890"
	clean := SanitizeText(secret, MaxSnippetRunes)
	if strings.Contains(clean, "verysecretvalue1234567890") {
		t.Fatalf("SanitizeText leaked secret: %q", clean)
	}
	invalidUTF8 := string([]byte{'o', 'k', 0xff, 0xfe, '!'})
	if got := SanitizeText(invalidUTF8, 16); got != "ok!" {
		t.Fatalf("SanitizeText should strip invalid UTF-8, got %q", got)
	}
}

func TestRecordHelpersShortCircuitWhenDisabledOrNil(t *testing.T) {
	disabled := &spyObserver{enabled: false}
	for _, obs := range []Observer{nil, disabled} {
		RecordSystem(obs, SystemInput{
			EngineID: "plume.default-harness", SessionID: "s1", Turn: 1, At: 1000,
			RequestID: "r1", SystemPrompt: "system text", SectionCount: 2,
		})
		RecordRequestMeta(obs, RequestEventInput{
			EngineID: "plume.default-harness", SessionID: "s1", Turn: 1, RequestID: "r1",
			MessageCount: 3, ToolCount: 1, ToolNames: []string{"bash"}, StopReason: "end_turn",
		})
		RecordThinking(obs, ThinkingInput{
			EngineID: "plume.default-harness", SessionID: "s1", Turn: 1,
			StartedAt: 1000, FinishedAt: 1100, RequestID: "r1",
			Provider: "anthropic", Model: "claude", Thinking: "think",
		})
		RecordAssistant(obs, AssistantInput{
			EngineID: "plume.default-harness", SessionID: "s1", Turn: 1, Text: "hi",
		})
		RecordRetry(obs, RetryInput{EngineID: "plume.default-harness", SessionID: "s1", Turn: 1, Attempt: 1})
		RecordCompaction(obs, CompactionInput{EngineID: "plume.default-harness", SessionID: "s1", Stage: "done"})
		RecordNotice(obs, "plume.default-harness", "s1", "c1", "done", "detail")
		RecordToolCall(obs, ToolCallInput{EngineID: "plume.default-harness", SessionID: "s1", ToolName: "read", CallID: "c1"})
		RecordToolResult(obs, ToolResultInput{EngineID: "plume.default-harness", SessionID: "s1", ToolName: "read", CallID: "c1"})
		RecordApproval(obs, ApprovalInput{
			EngineID: "plume.default-harness", SessionID: "s1", Turn: 1,
			ToolName: "bash", CallID: "c1", ReqSummary: "run cmd", Granted: true,
		})
	}
	if len(disabled.events) != 0 {
		t.Fatalf("disabled observer must not receive any event, got %d", len(disabled.events))
	}
}

func TestRecordHelpersEmitRedactedEventsWithEngineID(t *testing.T) {
	obs := &spyObserver{enabled: true}
	const eng = "plume.default-harness"

	RecordSystem(obs, SystemInput{
		EngineID: eng, SessionID: "s1", Turn: 2, At: 1000, RequestID: "req-1",
		SystemPrompt: "prompt Bearer secret_sys_12345678", SectionCount: 3,
	})
	RecordRequestMeta(obs, RequestEventInput{
		EngineID:     eng,
		SessionID:    "s1",
		Turn:         2,
		RequestID:    "req-1",
		Provider:     "anthropic",
		Model:        "claude-sonnet",
		StartedAt:    1000,
		FinishedAt:   1450,
		Status:       StatusDone,
		MessageCount: 5,
		ToolCount:    2,
		ToolNames:    []string{"read", "bash\nline2"},
		StopReason:   "tool_use",
		Usage:        &UsageSnapshot{Input: 100, Output: 25, CacheRead: 50, CostUSD: 0.012},
	})
	seqZero := 0
	seqTwo := 2
	RecordThinking(obs, ThinkingInput{
		EngineID: eng, SessionID: "s1", Turn: 2, RecordSeq: &seqZero,
		StartedAt: 1000, FinishedAt: 1200, RequestID: "req-1",
		Provider: "anthropic", Model: "claude-sonnet", Thinking: "Bearer think_secret_12345678",
	})
	RecordAssistant(obs, AssistantInput{
		EngineID: eng, SessionID: "s1", Turn: 2, RecordSeq: &seqTwo, StartedAt: 1000, FinishedAt: 1450,
		RequestID: "req-1", Provider: "anthropic", Model: "claude-sonnet",
		StopReason: "end_turn", Text: "reply with sk-ant-api03-replysecret1234567890",
	})
	RecordRetry(obs, RetryInput{
		EngineID: eng, SessionID: "s1", Turn: 2, At: 1500, RequestID: "req-1",
		Track: "upstream", Attempt: 1, MaxAttempts: 3, DelayMs: 250,
		Reason: "429", Detail: "Bearer retry_secret_12345678",
	})
	RecordCompaction(obs, CompactionInput{
		EngineID: eng, SessionID: "s1", Turn: 2, At: 1600,
		Stage: "done", Via: "model", Reason: "auto", Manual: false, BeforeMsgs: 20, AfterMsgs: 4,
	})
	RecordNotice(obs, eng, "s1", "job-1", "bg done", "Bearer notice_secret_12345678")
	RecordToolCall(obs, ToolCallInput{
		EngineID: eng, SessionID: "s1", Turn: 2, ToolName: "bash", CallID: "c1",
		RawInput: `{"token":"super_secret_input_12345"}`, StartedAt: 1700,
	})
	RecordToolResult(obs, ToolResultInput{
		EngineID: eng, SessionID: "s1", Turn: 2, ToolName: "bash", CallID: "c1",
		ResStatus: "denied", IsError: true, Summary: "denied",
		RawInput: `{"token":"super_secret_input_12345"}`, Output: "Bearer out_secret_12345678",
		Detail:    `{"matchStrategy":"block_anchor","auth":"Bearer detail_secret_12345678"}`,
		StartedAt: 1700, FinishedAt: 1850,
	})
	RecordApproval(obs, ApprovalInput{
		EngineID: eng, SessionID: "s1", Turn: 2, ToolName: "bash", CallID: "c1",
		ReqSummary: "Bearer apr_secret_12345678", Granted: false, Err: errors.New("canceled"),
	})

	if len(obs.events) != 10 {
		t.Fatalf("expected 10 recorded events, got %d", len(obs.events))
	}
	for _, ev := range obs.events {
		if ev.EngineID != eng {
			t.Fatalf("expected EngineID=%q, got %+v", eng, ev)
		}
		joined := ev.Summary + "\n" + ev.Detail + "\n" + ev.Input + "\n" + ev.Output
		for _, leak := range []string{
			"secret_sys_12345678", "think_secret_12345678", "replysecret1234567890",
			"retry_secret_12345678", "notice_secret_12345678", "super_secret_input_12345",
			"out_secret_12345678", "detail_secret_12345678", "apr_secret_12345678",
		} {
			if strings.Contains(joined, leak) {
				t.Fatalf("event %s leaked %s: %+v", ev.Source, leak, ev)
			}
		}
	}

	reqEv := obs.events[1]
	if reqEv.Source != SourceRequest || reqEv.Request == nil {
		t.Fatalf("expected SourceRequest with RequestMeta, got %+v", reqEv)
	}
	if reqEv.DurationMs != 450 || reqEv.Request.MessageCount != 5 || reqEv.Request.ToolCount != 2 || len(reqEv.Request.ToolNames) != 2 {
		t.Fatalf("unexpected RequestMeta event: %+v", reqEv)
	}
	if strings.Contains(reqEv.Request.ToolNames[1], "\n") {
		t.Fatalf("tool name should strip newlines, got %q", reqEv.Request.ToolNames[1])
	}
	if reqEv.Usage == nil || reqEv.Usage.Input != 100 || reqEv.Usage.CostUSD != 0.012 {
		t.Fatalf("unexpected Usage snapshot: %+v", reqEv.Usage)
	}
	thinkEv := obs.events[2]
	if thinkEv.RecordSeq == nil || *thinkEv.RecordSeq != 0 {
		t.Fatalf("expected thinking RecordSeq=0 preserved, got %v", thinkEv.RecordSeq)
	}
	asstEv := obs.events[3]
	if asstEv.RecordSeq == nil || *asstEv.RecordSeq != 2 {
		t.Fatalf("expected assistant RecordSeq=2 preserved, got %v", asstEv.RecordSeq)
	}
	if len(AllSources) != 14 {
		t.Fatalf("expected 14 telemetry sources (subagent retired, context kept), got %d: %v", len(AllSources), AllSources)
	}
	hasContext := false
	for _, src := range AllSources {
		if src == SourceContext {
			hasContext = true
		}
		if string(src) == "subagent" {
			t.Fatal("retired source subagent must not appear in AllSources")
		}
	}
	if !hasContext {
		t.Fatal("SourceContext must remain in AllSources for history projection")
	}

	toolRes := obs.events[8]
	if toolRes.Status != StatusCancelled || toolRes.DurationMs != 150 || !strings.Contains(toolRes.Detail, "block_anchor") {
		t.Fatalf("unexpected ToolResult event: %+v", toolRes)
	}
	aprEv := obs.events[9]
	if aprEv.Status != StatusInterrupted || aprEv.Turn != 2 {
		t.Fatalf("expected approval error -> StatusInterrupted turn=2, got %+v", aprEv)
	}
}
