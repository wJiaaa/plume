// prompt_channels_test.go 验证外部引擎会话级静态前缀与回合动态上下文双通道分离、缓存稳定性及预算隔离边界。
package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

func TestExternalEngineStaticPrefixInvariantAcrossDynamicTurnChanges(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()
	sum, err := st.CreateInProject(ctx, "proj-cache", ws)
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	var turnHookNote string
	var turnEventText string
	reg.RegisterHook(agent.Hook{
		Name: "dynamic-context-hook",
		BeforePromptSubmit: func(context.Context, agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			return agent.PromptSubmitResult{AppendContext: turnHookNote}, nil
		},
		TransformModelContext: func(context.Context, agent.ModelContextInput) (agent.ModelContextResult, error) {
			upserts := []agent.ContextContribution{{
				Key:      "stable-epoch",
				Lifetime: agent.ContextLifetimeEpoch,
				Text:     "EPOCH_RULE_CONSTANT",
			}}
			if turnEventText != "" {
				upserts = append(upserts, agent.ContextContribution{
					Key:      "per-turn-event",
					Lifetime: agent.ContextLifetimeTurn,
					Text:     turnEventText,
				})
			}
			return agent.ModelContextResult{Upsert: upserts}, nil
		},
	})
	k := agent.NewKernel(st, reg)

	uiDirty := workspace.NewWorkspaceDirtyTracker()
	runner := newTestRunner()
	resets := &ResetTracker{}
	barrier := NewSessionSyncBarrier(SyncBarrierDeps{
		StoreFn:      func() *session.Store { return st },
		RunnerFn:     func() Runner { return runner },
		Resets:       resets,
		DirtyTracker: func(bool) *workspace.WorkspaceDirtyTracker { return uiDirty },
	})

	var captured []pluginapi.EngineTurnRequest
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		captured = append(captured, req)
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "ok"})
		return pluginapi.EngineTurnResult{StopReason: "done", Text: "ok"}, nil
	}

	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner:  runner,
		Deps:    Deps{Store: st},
		Resets:  resets,
		Barrier: barrier,
		Model:   ModelSpec{AgentID: "eng-a", ProviderID: "eng-a", ModelID: "m1"},
	})

	promptCfg := agent.PromptConfig{
		CustomInstructions: "Always explain trade-offs.",
		Tone:               prompt.ToneConcise,
	}

	// Turn 1: 正常回合，带有面板 A 与初始动态事件。
	turnHookNote = "<submit_note>turn-1</submit_note>"
	turnEventText = "TURN_EVENT_ONE"
	if _, err := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:    sum.ID,
		Text:         "first turn",
		Scope:        workspace.Scope{CWD: ws},
		Prompt:       promptCfg,
		PanelContext: "<panel>file_a.go</panel>",
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}

	// Turn 2: 切换右侧面板、触发文件撤回通知、标记上轮中断并开启只读 Plan 模式。
	barrier.OnWorkspaceMutated(ws, "internal/changed.go")
	turnHookNote = "<submit_note>turn-2</submit_note>"
	turnEventText = "TURN_EVENT_TWO"
	if _, err := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:       sum.ID,
		Text:            "second turn",
		Scope:           workspace.Scope{CWD: ws},
		Prompt:          agent.PromptConfig{CustomInstructions: promptCfg.CustomInstructions, Tone: promptCfg.Tone, ReadOnly: true},
		PanelContext:    "<panel>file_b.go</panel>",
		InterruptedPrev: true,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}

	if len(captured) != 2 {
		t.Fatalf("expected 2 captured turns, got %d", len(captured))
	}
	t1, t2 := captured[0], captured[1]
	if t1.SystemPromptAppend == "" || t1.SystemPromptAppend != t2.SystemPromptAppend {
		t.Fatalf("SystemPromptAppend must remain byte-for-byte identical across dynamic turn changes:\nturn1=%q\nturn2=%q",
			t1.SystemPromptAppend, t2.SystemPromptAppend)
	}
	if !strings.Contains(t1.SystemPromptAppend, "EPOCH_RULE_CONSTANT") || !strings.Contains(t1.SystemPromptAppend, "Always explain trade-offs.") {
		t.Fatalf("static prefix missing expected S1/S3 content: %q", t1.SystemPromptAppend)
	}
	for _, forbidden := range []string{"file_a.go", "file_b.go", "TURN_EVENT_ONE", "TURN_EVENT_TWO", "submit_note", "workspace_reverted_notice", "internal/changed.go"} {
		if strings.Contains(t1.SystemPromptAppend, forbidden) || strings.Contains(t2.SystemPromptAppend, forbidden) {
			t.Fatalf("dynamic content %q leaked into static SystemPromptAppend", forbidden)
		}
	}
	for _, want := range []string{"file_b.go", "TURN_EVENT_TWO", "<submit_note>turn-2</submit_note>", "<workspace_reverted_notice>", "internal/changed.go", agent.InterruptedTurnNotice} {
		if !strings.Contains(t2.TurnContext, want) {
			t.Fatalf("turn 2 TurnContext missing dynamic item %q:\n%s", want, t2.TurnContext)
		}
	}
	if !strings.Contains(t2.TurnContext, "plan") && !strings.Contains(strings.ToLower(t2.TurnContext), "plan") {
		t.Fatalf("turn 2 read-only top-level TurnContext should include Plan mode guidance:\n%s", t2.TurnContext)
	}
}
