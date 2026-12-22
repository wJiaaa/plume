// stop_failure_test.go 通过真实 SQLite、对话循环与 shell 钩子验证异常停轮规范原因、工具取消与硬中断草稿恢复通知。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type auditStopModel struct {
	kind   string
	cancel context.CancelFunc
	calls  int
}

func (m *auditStopModel) Stream(ctx context.Context, history []llm.Message, emit func(string)) (llm.Message, error) {
	m.calls++
	switch m.kind {
	case "error":
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopError}, errors.New("audit upstream failure")
	case "aborted-empty", "interrupted":
		m.cancel()
		return llm.Message{}, nil
	case "aborted-content":
		m.cancel()
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "partial"}}}, nil
	case "max_turns", "stalled":
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{{Type: "tool_use", ID: fmt.Sprintf("call-%d", m.calls), Name: "echo", Input: json.RawMessage(`{}`)}}}, nil
	default:
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "done"}}}, nil
	}
}

func TestStopFailureCanonicalReasons(t *testing.T) {
	for _, kind := range []string{"error", "aborted-empty", "aborted-content", "max_turns", "stalled", "interrupted", "done"} {
		t.Run(kind, func(t *testing.T) {
			store, sum := openStore(t)
			reg := agent.NewRegistry()
			reg.RegisterTool(noopTool{name: "echo"})
			k := agent.NewKernel(store, reg)
			var reasons []string
			b, err := ext.NewBundle(ext.BundleConfig{DataDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := b.Close(context.Background()); err != nil {
					t.Error(err)
				}
			})
			wildcardPath := filepath.Join(t.TempDir(), "wildcard.json")
			canonicalPath := filepath.Join(t.TempDir(), "canonical.json")
			hs := hooks.HookSet{Events: map[hooks.Event][]hooks.MatcherGroup{hooks.EventStopFailure: {
				{Matcher: "*", Hooks: []hooks.HookDefinition{{Name: "audit-wildcard", Command: "/bin/cat >> " + strconv.Quote(wildcardPath)}}},
				{Matcher: "error|aborted|max_turns|stalled|interrupted", Hooks: []hooks.HookDefinition{{Name: "audit-canonical", Command: "/bin/cat >> " + strconv.Quote(canonicalPath)}}},
			}}}
			if err := b.HooksStore.SaveUserHooks(hs); err != nil {
				t.Fatal(err)
			}
			ext.BindAgentLifecycle(k, b)
			lc := k.TurnLifecycle()
			real := lc.OnStopFailure
			lc.OnStopFailure = func(ctx context.Context, sid, tid, cwd, perm, reason string) {
				reasons = append(reasons, reason)
				real(ctx, sid, tid, cwd, perm, reason)
			}
			k.SetTurnLifecycle(lc)
			ctx, cancelCause := context.WithCancelCause(context.Background())
			cancel := func() {
				if kind == "interrupted" {
					cancelCause(agent.ErrTurnInterrupted)
				} else {
					cancelCause(context.Canceled)
				}
			}
			defer cancel()
			m := &auditStopModel{kind: kind, cancel: cancel}
			steps := 20
			if kind == "max_turns" {
				steps = 1
			}
			res, err := NewDefaultHarness(k).RunTurn(ctx, m, agent.TurnRequest{SessionID: sum.ID, Text: "audit", MaxSteps: steps, Scope: workspace.Scope{CWD: t.TempDir()}, Permission: agent.PermissionAuto}, agent.TurnCallbacks{})
			wildcard, _ := os.ReadFile(wildcardPath)
			canonical, _ := os.ReadFile(canonicalPath)
			t.Logf("kind=%s stop=%s err=%v callback_reasons=%q model_calls=%d wildcard_hook_output=%s canonical_hook_output=%s", kind, res.Stop.Reason, err, reasons, m.calls, wildcard, canonical)
			if kind != "done" && len(canonical) == 0 {
				t.Errorf("真实 shell 标准原因规则未产生输出")
			}
			expected := kind
			if kind == "aborted-empty" || kind == "aborted-content" {
				expected = "aborted"
			}
			if kind == "done" {
				if len(reasons) != 0 {
					t.Errorf("normal finish invoked StopFailure")
				}
				return
			}
			if res.Stop.Reason != session.TurnStopReason(expected) {
				t.Errorf("fixture ended %s, expected %s", res.Stop.Reason, expected)
			}
			if len(reasons) != 1 || reasons[0] != expected {
				t.Errorf("want one canonical StopFailure(%q), got %q", expected, reasons)
			}
		})
	}
}

type cancelDuringTool struct {
	name   string
	cancel context.CancelFunc
}

func (c *cancelDuringTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: c.name, Description: "cancel mid-tool"}
}
func (c *cancelDuringTool) ReadOnly() bool { return true }
func (c *cancelDuringTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	c.cancel()
	return agent.ToolOutput{Content: "interrupted"}
}

func TestRunTurnCancelDuringToolSetsStopAborted(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	turnCtx, turnCancel := context.WithCancel(ctx)
	defer turnCancel()

	reg := agent.NewRegistry()
	reg.RegisterTool(&cancelDuringTool{name: "slow_probe", cancel: turnCancel})
	h := NewDefaultHarness(agent.NewKernel(store, reg))

	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "call-1",
					Name:  "slow_probe",
					Input: json.RawMessage(`{}`),
				}},
				StopReason: llm.StopToolUse,
			}, nil
		},
	}

	res, err := h.RunTurn(turnCtx, model, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "run tool",
		Permission: agent.PermissionFull,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("工具期间取消应优雅结束而非报错: %v", err)
	}
	if res.Reply.StopReason != llm.StopAborted {
		t.Fatalf("工具期间取消必须返回 StopAborted 以防 finishReply 误续发队列，实际: %q", res.Reply.StopReason)
	}
}

func TestRecoveredDraftDispatchesStopFailureOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := session.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := store.UpdateDraft(ctx, sum.ID, session.DraftHead{TurnID: "hard-interrupted-turn", CWD: cwd, Permission: "plan"}, []llm.Content{{Type: "text", Text: "partial"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = session.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := ext.NewBundle(ext.BundleConfig{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer bundle.Close(ctx)
	output := filepath.Join(t.TempDir(), "interrupted.json")
	hs := hooks.HookSet{Events: map[hooks.Event][]hooks.MatcherGroup{hooks.EventStopFailure: {{Matcher: "interrupted", Hooks: []hooks.HookDefinition{{Name: "recovered", Command: "/bin/cat >> " + strconv.Quote(output)}}}}}}
	if err := bundle.HooksStore.SaveUserHooks(hs); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ext.BindAgentLifecycle(agent.NewKernel(store, agent.NewRegistry()), bundle)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = session.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ext.BindAgentLifecycle(agent.NewKernel(store, agent.NewRegistry()), bundle)
	payload, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		SessionID  string `json:"session_id"`
		TurnID     string `json:"turn_id"`
		Reason     string `json:"reason"`
		CWD        string `json:"cwd"`
		Permission string `json:"permission_mode"`
	}
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("通知重复或JSON无效：%v payload=%s", err, payload)
	}
	if got.SessionID != sum.ID || got.TurnID != "hard-interrupted-turn" || got.Reason != "interrupted" || got.CWD != cwd || got.Permission != "plan" {
		t.Fatalf("恢复通知元数据错误：%s", payload)
	}
	rec, err := store.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PendingStopFailure != nil || rec.Stop == nil || rec.Stop.Reason != session.StopReasonInterrupted {
		t.Fatalf("一次认领后的持久化状态错误：%+v", rec)
	}
}
