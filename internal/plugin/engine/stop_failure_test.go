// stop_failure_test.go 验证外部引擎所有终态按规范原因落盘并回传一致的 Stop.Reason。
package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

func TestPluginEngineStopFailureCanonicalReasons(t *testing.T) {
	for _, kind := range []string{"error", "aborted", "interrupted", "max_turns", "stalled", "done", "missing-runner"} {
		t.Run(kind, func(t *testing.T) {
			st := openTestStore(t)
			sum, err := st.Create(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			k := agent.NewKernel(st, agent.NewRegistry())
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			runner := newTestRunner()
			runner.onRun = func(context.Context, string, pluginapi.EngineTurnRequest, func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
				if kind == "aborted" {
					cancel(context.Canceled)
					return pluginapi.EngineTurnResult{}, context.Canceled
				}
				if kind == "interrupted" {
					cancel(agent.ErrTurnInterrupted)
					return pluginapi.EngineTurnResult{}, context.Canceled
				}
				if kind == "error" {
					return pluginapi.EngineTurnResult{}, errors.New("external engine failure")
				}
				return pluginapi.EngineTurnResult{StopReason: kind, Text: "response"}, nil
			}
			cfg := PluginEngineConfig{
				Runner: runner,
				Deps:   Deps{Store: st},
				Model:  ModelSpec{AgentID: "eng-a", ProviderID: "eng-a", ModelID: "sample"},
			}
			if kind == "missing-runner" {
				cfg.Runner = nil
			}
			res, _ := NewPluginTurnEngine(cfg).RunTurn(ctx, k, agent.TurnRequest{
				SessionID:  sum.ID,
				Text:       "test",
				Permission: agent.PermissionAuto,
				Scope:      workspace.Scope{CWD: t.TempDir()},
			}, agent.TurnCallbacks{})
			want := session.TurnStopReason(kind)
			if kind == "missing-runner" {
				want = session.StopReasonError
			}
			if res.Stop.Reason != want {
				t.Fatalf("Stop.Reason=%q want=%q stop=%+v", res.Stop.Reason, want, res.Stop)
			}
			rec, err := st.Context(context.Background(), sum.ID)
			if err != nil {
				t.Fatalf("store.Context: %v", err)
			}
			if kind == "done" {
				if rec.Stop != nil {
					t.Fatalf("正常完成不应残留异常 Stop：%+v", rec.Stop)
				}
				return
			}
			if rec.Stop == nil || rec.Stop.Reason != want {
				t.Fatalf("持久化 Stop.Reason=%+v want=%q", rec.Stop, want)
			}
		})
	}
}
