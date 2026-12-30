// memory_oneshot_test.go 验证 MEMORY.md 整理的三级能力链路（直连 API / 外部引擎 oneshot 记账 / 不可用拒调）。
package turnhost

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type stubMemoryDirectModel struct {
	replyText string
	calls     *atomic.Int32
}

func (m *stubMemoryDirectModel) Stream(_ context.Context, _ []llm.Message, _ func(string)) (llm.Message, error) {
	if m.calls != nil {
		m.calls.Add(1)
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: m.replyText}},
		StopReason: llm.StopDone,
		Usage:      &llm.Usage{Input: 100, Output: 40},
	}, nil
}

func newMemoryTestApp(t *testing.T, models []pane.ComposerModel) (*state.App, *session.Store, string) {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir(), Title: "Mem Session"})
	if err != nil {
		t.Fatal(err)
	}
	ag := agent.NewKernel(store, nil)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Store:    store,
		Dispatch: func(fn func()) { fn() },
	})
	rt.Agent = ag
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:        rt,
		CurrentID: sess.ID,
	}
	a.ReplaceModels(models)
	a.SetModelIdx(0)
	return a, store, sess.ID
}

func TestMemorySummarizerThreeTierChain(t *testing.T) {
	ctx := context.Background()

	t.Run("tier1_direct_host_model_preferred_over_oneshot", func(t *testing.T) {
		models := []pane.ComposerModel{
			{Id: "codex/gpt-5.4", AgentID: "codex", ModelID: "gpt-5.4", EngineCaps: pluginapi.EngineCapabilities{OneshotText: true}},
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		a, store, sid := newMemoryTestApp(t, models)
		var directCalls, oneshotCalls atomic.Int32
		host := &Host{
			TurnOps: TurnOps{
				CreateTurnModel: func(m pane.ComposerModel) agent.Model {
					if m.Id == "openai/gpt-5" {
						return &stubMemoryDirectModel{replyText: "# Direct Memory\n- use go test", calls: &directCalls}
					}
					return nil
				},
				RunOneshotText: func(_ context.Context, _ pane.ComposerModel, _, _, _, _ string) (string, pluginapi.EngineTurnUsage, error) {
					oneshotCalls.Add(1)
					return "should-not-run", pluginapi.EngineTurnUsage{}, nil
				},
			},
		}
		sum := newAppMemorySummarizer(a, host)
		res, err := sum.Summarize(ctx, memory.SummarizeRequest{
			CanonicalProject: t.TempDir(),
			SessionIDs:       []string{sid},
			Transcripts:      "user: remember go test",
		})
		if err != nil || res.Incomplete || !strings.Contains(res.Content, "Direct Memory") {
			t.Fatalf("tier1 summarize failed: res=%+v err=%v", res, err)
		}
		if directCalls.Load() != 1 || oneshotCalls.Load() != 0 {
			t.Fatalf("expected direct=1 oneshot=0, got direct=%d oneshot=%d", directCalls.Load(), oneshotCalls.Load())
		}
		if a.AgentRuntime.MemoryPreview.SummarizeCap.Tier != stateext.MemorySummarizeTierDirect {
			t.Fatalf("expected direct capability tier, got %+v", a.AgentRuntime.MemoryPreview.SummarizeCap)
		}
		spends, err := store.QuerySpend(ctx, 0, 0)
		if err != nil || len(spends) != 1 || spends[0].SessionID != sid || spends[0].Input != 100 || spends[0].Output != 40 {
			t.Fatalf("expected direct spend recorded (100/40), got %+v err=%v", spends, err)
		}
	})

	t.Run("tier2_external_oneshot_runs_and_records_real_usage", func(t *testing.T) {
		models := []pane.ComposerModel{
			{
				Id:         "codex/gpt-5.4",
				AgentID:    "codex",
				ProviderID: "codex",
				ModelID:    "gpt-5.4",
				EngineCaps: pluginapi.EngineCapabilities{OneshotText: true},
			},
		}
		a, store, sid := newMemoryTestApp(t, models)
		var oneshotCalls atomic.Int32
		var gotModel pane.ComposerModel
		var gotSys, gotUser string
		host := &Host{
			TurnOps: TurnOps{
				RunOneshotText: func(_ context.Context, m pane.ComposerModel, _, _, sys, user string) (string, pluginapi.EngineTurnUsage, error) {
					oneshotCalls.Add(1)
					gotModel, gotSys, gotUser = m, sys, user
					return "# Oneshot Memory\n- prefer GOWORK=off", pluginapi.EngineTurnUsage{
						InputTokens:     240,
						OutputTokens:    65,
						CacheReadTokens: 30,
					}, nil
				},
			},
		}
		sum := newAppMemorySummarizer(a, host)
		res, err := sum.Summarize(ctx, memory.SummarizeRequest{
			CanonicalProject: "/tmp/demo-project",
			SessionIDs:       []string{sid},
			ExistingMemory:   "# Existing",
			Transcripts:      "user: always set GOWORK=off",
		})
		if err != nil || res.Incomplete || !strings.Contains(res.Content, "Oneshot Memory") {
			t.Fatalf("tier2 oneshot summarize failed: res=%+v err=%v", res, err)
		}
		if oneshotCalls.Load() != 1 || gotModel.AgentID != "codex" {
			t.Fatalf("expected 1 oneshot call on codex, got calls=%d model=%+v", oneshotCalls.Load(), gotModel)
		}
		if !strings.Contains(gotSys, "MEMORY.md") || !strings.Contains(gotUser, "GOWORK=off") {
			t.Fatalf("unexpected oneshot prompts: sys=%q user=%q", gotSys, gotUser)
		}
		if a.AgentRuntime.MemoryPreview.SummarizeCap.Tier != stateext.MemorySummarizeTierOneshot {
			t.Fatalf("expected oneshot capability tier, got %+v", a.AgentRuntime.MemoryPreview.SummarizeCap)
		}
		spends, err := store.QuerySpend(ctx, 0, 0)
		if err != nil || len(spends) != 1 || spends[0].SessionID != sid || spends[0].Input != 240 || spends[0].Output != 65 || spends[0].CacheRead != 30 {
			t.Fatalf("expected real oneshot usage recorded (240/65/30), got %+v err=%v", spends, err)
		}
	})

	t.Run("tier3_unsupported_external_engine_never_invoked", func(t *testing.T) {
		models := []pane.ComposerModel{
			{
				Id:         "nooneshot/m1",
				AgentID:    "nooneshot",
				ModelID:    "m1",
				EngineCaps: pluginapi.EngineCapabilities{OneshotText: false},
			},
		}
		a, _, sid := newMemoryTestApp(t, models)
		var oneshotCalls, directCalls atomic.Int32
		host := &Host{
			TurnOps: TurnOps{
				CreateTurnModel: func(pane.ComposerModel) agent.Model {
					directCalls.Add(1)
					return &stubMemoryDirectModel{replyText: "bad"}
				},
				RunOneshotText: func(_ context.Context, _ pane.ComposerModel, _, _, _, _ string) (string, pluginapi.EngineTurnUsage, error) {
					oneshotCalls.Add(1)
					return "bad", pluginapi.EngineTurnUsage{}, nil
				},
			},
		}
		sum := newAppMemorySummarizer(a, host)
		res, err := sum.Summarize(ctx, memory.SummarizeRequest{
			CanonicalProject: t.TempDir(),
			SessionIDs:       []string{sid},
			Transcripts:      "user: hello",
		})
		if err != nil || !res.Incomplete {
			t.Fatalf("tier3 must safely return Incomplete without error, got res=%+v err=%v", res, err)
		}
		if oneshotCalls.Load() != 0 || directCalls.Load() != 0 {
			t.Fatalf("tier3 must never call direct or oneshot engine, got direct=%d oneshot=%d", directCalls.Load(), oneshotCalls.Load())
		}
		capInfo := a.AgentRuntime.MemoryPreview.SummarizeCap
		if capInfo.Tier != stateext.MemorySummarizeTierUnavailable || capInfo.Reason == "" {
			t.Fatalf("expected unavailable tier with reason, got %+v", capInfo)
		}
	})
}
