package engine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestTurnAccResetClearsUncommittedStepAndPreservesCommittedTools(t *testing.T) {
	ctx := context.Background()

	t.Run("mid_stream_retry_with_reset_replaces_partial_text_and_thinking", func(t *testing.T) {
		store, sid := newEngineTestStore(t)
		var (
			uiText     strings.Builder
			uiThinking strings.Builder
			resets     int
			stepStarts int
			retries    int
		)
		acc := NewTurnAcc(TurnAccConfig{
			Store:     store,
			TurnID:    "t-reset-1",
			SessionID: sid,
			AgentID:   "eng-codex",
			Model:     ModelSpec{ProviderID: "eng-codex", ModelID: "gpt-test"},
			Callbacks: agent.TurnCallbacks{
				OnThinking: func(s string) { uiThinking.WriteString(s) },
				OnText:     func(s string) { uiText.WriteString(s) },
				OnRetry:    func(llm.RetryNotice) { retries++ },
				OnReset: func() {
					resets++
					uiText.Reset()
					uiThinking.Reset()
				},
				OnStepStart: func(int, int) { stepStarts++ },
			},
		})

		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "thinking", Text: "abandoned thought"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "abandoned half reply"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "retry", Attempt: 1, Text: "stream disconnected"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "reset"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "thinking", Text: "fresh thought"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "fresh complete reply"})

		res, err := acc.Finalize(ctx, agent.TurnResult{UserSeq: 0, ReplySeq: -1}, pluginapi.EngineTurnResult{
			StopReason: "done",
			Text:       "fresh complete reply",
			Thinking:   "fresh thought",
		}, nil)
		if err != nil {
			t.Fatalf("Finalize failed: %v", err)
		}
		if resets != 1 || retries != 1 || stepStarts != 0 || res.Steps != 1 {
			t.Fatalf("expected resets=1 retries=1 stepStarts=0 steps=1, got resets=%d retries=%d stepStarts=%d steps=%d", resets, retries, stepStarts, res.Steps)
		}
		if uiText.String() != "fresh complete reply" || uiThinking.String() != "fresh thought" {
			t.Fatalf("UI state mismatch after reset: text=%q thinking=%q", uiText.String(), uiThinking.String())
		}
		recs, err := store.Records(ctx, sid)
		if err != nil {
			t.Fatalf("ReadRecords failed: %v", err)
		}
		if len(recs) != 1 {
			t.Fatalf("expected 1 persisted assistant record, got %d", len(recs))
		}
		if recs[0].Message.Text() != "fresh complete reply" {
			t.Fatalf("persisted text must not contain abandoned draft, got %q", recs[0].Message.Text())
		}
		var gotThink string
		for _, blk := range recs[0].Message.Content {
			if blk.Type == "thinking" {
				gotThink += blk.Thinking
			}
		}
		if gotThink != "fresh thought" {
			t.Fatalf("persisted thinking must not contain abandoned thought, got %q", gotThink)
		}
	})

	t.Run("reset_ignored_when_current_step_holds_completed_tools", func(t *testing.T) {
		store, sid := newEngineTestStore(t)
		var resets int
		acc := NewTurnAcc(TurnAccConfig{
			Store:     store,
			TurnID:    "t-reset-tools",
			SessionID: sid,
			AgentID:   "eng-codex",
			Model:     ModelSpec{ProviderID: "eng-codex", ModelID: "gpt-test"},
			Callbacks: agent.TurnCallbacks{
				OnReset: func() { resets++ },
			},
		})

		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "checking files"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
			Kind:       "tool_start",
			ToolCallID: "call-1",
			ToolName:   "bash",
			ToolInput:  json.RawMessage(`{"command":"ls"}`),
		})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
			Kind:       "tool_done",
			ToolCallID: "call-1",
			ToolName:   "bash",
			ToolOutput: "ok",
		})
		// 工具步尚未切步，此时若收到 reset 绝不可清空已有工具卡与前置正文。
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "reset"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "final answer"})

		if resets != 0 {
			t.Fatalf("reset with active tool step must be ignored, got resets=%d", resets)
		}
		if _, err := acc.Finalize(ctx, agent.TurnResult{UserSeq: 0, ReplySeq: -1}, pluginapi.EngineTurnResult{StopReason: "done"}, nil); err != nil {
			t.Fatalf("Finalize failed: %v", err)
		}
		recs, err := store.Records(ctx, sid)
		if err != nil {
			t.Fatalf("ReadRecords failed: %v", err)
		}
		// 期望 3 条记录：assistant(checking files + tool_use)、user(tool_result)、assistant(final answer)。
		if len(recs) != 3 {
			t.Fatalf("expected 3 records preserving tool step, got %d", len(recs))
		}
		if recs[0].Message.Text() != "checking files" || recs[2].Message.Text() != "final answer" {
			t.Fatalf("unexpected persisted texts: step0=%q step1=%q", recs[0].Message.Text(), recs[2].Message.Text())
		}
	})

	t.Run("post_tool_stream_reset_preserves_prior_tool_step_and_replaces_only_reply_step", func(t *testing.T) {
		store, sid := newEngineTestStore(t)
		var (
			curText    strings.Builder
			resets     int
			stepStarts int
		)
		acc := NewTurnAcc(TurnAccConfig{
			Store:     store,
			TurnID:    "t-reset-seq33",
			SessionID: sid,
			AgentID:   "eng-codex",
			Model:     ModelSpec{ProviderID: "eng-codex", ModelID: "gpt-test"},
			Callbacks: agent.TurnCallbacks{
				OnText: func(s string) { curText.WriteString(s) },
				OnStepStart: func(int, int) {
					stepStarts++
					curText.Reset()
				},
				OnReset: func() {
					resets++
					curText.Reset()
				},
			},
		})

		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "progress note"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
			Kind:       "tool_start",
			ToolCallID: "call-1",
			ToolName:   "bash",
			ToolInput:  json.RawMessage(`{"command":"ls"}`),
		})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{
			Kind:       "tool_done",
			ToolCallID: "call-1",
			ToolName:   "bash",
			ToolOutput: "ok",
		})
		// 第一段回复到达时自动切步落盘工具步，随后中途断流并重置为第二段完整回复。
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "# 第六讲\n- **半截"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "reset"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "# 第六讲\n完整讲解"})

		if resets != 1 || stepStarts != 1 {
			t.Fatalf("expected resets=1 stepStarts=1, got resets=%d stepStarts=%d", resets, stepStarts)
		}
		if curText.String() != "# 第六讲\n完整讲解" {
			t.Fatalf("unexpected live UI text: %q", curText.String())
		}
		if _, err := acc.Finalize(ctx, agent.TurnResult{UserSeq: 0, ReplySeq: -1}, pluginapi.EngineTurnResult{StopReason: "done"}, nil); err != nil {
			t.Fatalf("Finalize failed: %v", err)
		}
		recs, err := store.Records(ctx, sid)
		if err != nil {
			t.Fatalf("ReadRecords failed: %v", err)
		}
		if len(recs) != 3 {
			t.Fatalf("expected 3 records (tool step + reply step), got %d", len(recs))
		}
		if recs[0].Message.Text() != "progress note" || recs[2].Message.Text() != "# 第六讲\n完整讲解" {
			t.Fatalf("unexpected records: step0=%q step1=%q", recs[0].Message.Text(), recs[2].Message.Text())
		}
	})

	t.Run("retry_without_reset_preserves_partial_text_on_exhausted_failure", func(t *testing.T) {
		store, sid := newEngineTestStore(t)
		var resets int
		acc := NewTurnAcc(TurnAccConfig{
			Store:     store,
			TurnID:    "t-retry-fail",
			SessionID: sid,
			AgentID:   "eng-codex",
			Model:     ModelSpec{ProviderID: "eng-codex", ModelID: "gpt-test"},
			Callbacks: agent.TurnCallbacks{
				OnReset: func() { resets++ },
			},
		})

		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "partial before disconnect"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "retry", Attempt: 1, Text: "reconnecting"})

		if _, err := acc.Finalize(ctx, agent.TurnResult{UserSeq: 0, ReplySeq: -1}, pluginapi.EngineTurnResult{
			StopReason:   "error",
			ErrorMessage: "stream disconnected",
		}, nil); err == nil {
			t.Fatal("expected Finalize to return error for failed turn")
		}
		if resets != 0 {
			t.Fatalf("retry without reset must not call OnReset, got %d", resets)
		}
		recs, err := store.Records(ctx, sid)
		if err != nil {
			t.Fatalf("ReadRecords failed: %v", err)
		}
		if len(recs) != 1 || recs[0].Message.Text() != "partial before disconnect" {
			t.Fatalf("expected partial text preserved on failed retry, got %+v", recs)
		}
	})
}

func newEngineTestStore(t *testing.T) (*session.Store, string) {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create session failed: %v", err)
	}
	return store, sum.ID
}
