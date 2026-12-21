package state

import (
	"encoding/json"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

func TestDeriveChildSessionLiveMeta(t *testing.T) {
	t.Run("empty_session_id_returns_zero", func(t *testing.T) {
		got := DeriveChildSessionLiveMeta("  ", []*PendingApproval{{Req: agent.ApprovalRequest{SessionID: "c1"}}}, nil)
		if got != (ChildSessionLiveMeta{}) {
			t.Fatalf("expected zero meta, got %+v", got)
		}
	})

	t.Run("approval_reconnecting_active_tool_and_writing", func(t *testing.T) {
		approvals := []*PendingApproval{
			nil,
			{Req: agent.ApprovalRequest{SessionID: "other"}},
			{Req: agent.ApprovalRequest{SessionID: "child-1"}},
		}
		msgs := []*ChatMessage{
			{Mine: true, Text: "start"},
			{
				Mine:  false,
				Retry: &llm.RetryNotice{Attempt: 2},
				ToolCalls: []*ToolCallEntry{
					{Name: "read_file", Done: true, Summary: "done read"},
					{Name: "bash", Done: false, Input: json.RawMessage(`{"description":"running tests"}`), Summary: "fallback"},
				},
			},
		}
		got := DeriveChildSessionLiveMeta("child-1", approvals, msgs)
		if !got.WaitingApproval || !got.Reconnecting || got.CurrentActivity != "running tests" || !got.Writing {
			t.Fatalf("unexpected meta: %+v", got)
		}
		if msgs[1].ToolCalls[1].ParsedArgs.Valid {
			t.Fatal("DeriveChildSessionLiveMeta 不得改写输入 ToolCallEntry.ParsedArgs 缓存")
		}
	})

	t.Run("assistant_text_only_marks_writing_without_active_tool", func(t *testing.T) {
		msgs := []*ChatMessage{{Mine: false, Text: "streaming reply"}}
		got := DeriveChildSessionLiveMeta("child-2", nil, msgs)
		if got.WaitingApproval || got.Reconnecting || got.CurrentActivity != "" || !got.Writing {
			t.Fatalf("unexpected meta: %+v", got)
		}
	})

	t.Run("last_user_message_without_active_tool_not_writing", func(t *testing.T) {
		msgs := []*ChatMessage{
			{Mine: false, Text: "done", ToolCalls: []*ToolCallEntry{{Name: "bash", Done: true}}},
			{Mine: true, Text: "follow up"},
		}
		got := DeriveChildSessionLiveMeta("child-3", nil, msgs)
		if got.Writing || got.CurrentActivity != "" || got.WaitingApproval || got.Reconnecting {
			t.Fatalf("unexpected meta: %+v", got)
		}
	})
}
