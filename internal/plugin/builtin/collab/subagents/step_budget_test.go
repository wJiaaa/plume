package subagents

import (
	"context"
	"testing"

	"plume/internal/core/agent/guard"
)

type stubStepRunner struct {
	nextID int
	reqs   []StartChildTurnReq
}

func (r *stubStepRunner) CreateChildSession(_ context.Context, _ CreateChildReq) (string, error) {
	r.nextID++
	return "child-sess-1", nil
}

func (r *stubStepRunner) StartChildTurn(_ context.Context, req StartChildTurnReq) error {
	r.reqs = append(r.reqs, req)
	return nil
}

func (r *stubStepRunner) StopChildSession(string) {}

func (r *stubStepRunner) LatestChildOutput(string) (string, guard.TodoProgress) {
	return "partial", guard.TodoProgress{}
}

func TestRegistry_StepBudgetForSessionTracksCheckpointAndSalvage(t *testing.T) {
	runner := &stubStepRunner{}
	reg := NewRegistry(RegistryOptions{Runner: runner})

	rec, err := reg.Dispatch(context.Background(), DispatchRequest{
		ParentID:    "parent-1",
		Agent:       "general",
		Description: "check steps",
		Prompt:      "do work",
		IsTopLevel:  true,
	})
	if err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	// 为该任务持久化自定义模型与思考档位，验证检查点续段与 2 步讨交接均保持原模型不回退父模型。
	stored, _ := reg.Store().GetTask(rec.ID)
	stored.Model = "custom-fast-model"
	stored.Thinking = "low"
	if err := reg.Store().SaveTask(stored); err != nil {
		t.Fatalf("SaveTask: %v", err)
	}
	if got := reg.StepBudgetForSession(rec.SessionID); got != guard.DefaultCheckpointTurns {
		t.Fatalf("initial step budget = %d, want %d", got, guard.DefaultCheckpointTurns)
	}
	if got := reg.AgentHook().SessionMaxSteps(rec.SessionID); got != guard.DefaultCheckpointTurns {
		t.Fatalf("AgentHook.SessionMaxSteps = %d, want %d", got, guard.DefaultCheckpointTurns)
	}

	// 第一次 max_turns 触发补列清单或继续，之后再无进展触发 2 步 salvage。
	reg.OnChildTurnFinished(rec.SessionID, "max_turns", "")
	firstGrant := reg.StepBudgetForSession(rec.SessionID)
	if firstGrant <= 0 {
		t.Fatalf("expected positive continuation budget, got %d", firstGrant)
	}

	// 持续无进展直到进入 salvage 模式（GrantSteps == 2）。
	for i := 0; i < 6; i++ {
		if reg.StepBudgetForSession(rec.SessionID) == guard.SalvageSteps {
			break
		}
		reg.OnChildTurnFinished(rec.SessionID, "max_turns", "")
	}
	if got := reg.StepBudgetForSession(rec.SessionID); got != guard.SalvageSteps {
		t.Fatalf("salvage step budget = %d, want %d", got, guard.SalvageSteps)
	}
	for i := 1; i < len(runner.reqs); i++ {
		if runner.reqs[i].Model != "custom-fast-model" || runner.reqs[i].Thinking != "low" {
			t.Fatalf("continuation req[%d] lost task model/thinking: got model=%q thinking=%q", i, runner.reqs[i].Model, runner.reqs[i].Thinking)
		}
	}
}
