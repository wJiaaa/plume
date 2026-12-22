// tasks_test.go 验证本地子智能体从终态（interrupted / failed）续跑回 running 再完成时终态字段的清理与重写。
package subsessions

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
)

func TestApplyTaskUpdateClearsStaleTerminalFieldsOnResume(t *testing.T) {
	t.Run("interrupted_to_running_to_done", func(t *testing.T) {
		rec := delivery.TaskRecord{
			ID:              "t-res-1",
			ParentSessionID: "p-1",
			ChildSessionID:  "c-1",
			State:           delivery.TaskStopped,
			StopReason:      delivery.TaskStopInterrupted,
			Error:           "stale error",
			ResultText:      "stale result",
			Yielded:         json.RawMessage(`{"old":true}`),
			YieldWarnings:   []string{"old-warn"},
			CurrentActivity: "stale step",
			StartedAt:       1000,
			FinishedAt:      2000,
			Resumable:       true,
		}
		reportedFalse := false
		resumed := 1
		applyTaskUpdate(&rec, pluginapi.SubsessionUpdateTaskRequest{
			State:        pluginapi.CollabTaskStateRunning,
			Reported:     &reportedFalse,
			ResumedCount: &resumed,
		}, 3000)

		if rec.State != delivery.TaskRunning || rec.StopReason != "" || rec.Error != "" ||
			rec.FinishedAt != 0 || rec.ResultText != "" || len(rec.Yielded) != 0 ||
			len(rec.YieldWarnings) != 0 || rec.CurrentActivity != "" || rec.StartedAt != 1000 {
			t.Fatalf("resuming interrupted task must clear stale terminal fields: %+v", rec)
		}

		resText := "fresh answer"
		applyTaskUpdate(&rec, pluginapi.SubsessionUpdateTaskRequest{
			State:      pluginapi.CollabTaskStateDone,
			ResultText: &resText,
		}, 4000)
		if rec.State != delivery.TaskDone || rec.StopReason != delivery.TaskStopDone ||
			rec.FinishedAt != 4000 || rec.ResultText != "fresh answer" || rec.Error != "" {
			t.Fatalf("completed resumed task has stale fields: %+v", rec)
		}
	})

	t.Run("failed_to_running_to_done", func(t *testing.T) {
		rec := delivery.TaskRecord{
			ID:              "t-res-2",
			ParentSessionID: "p-1",
			ChildSessionID:  "c-2",
			State:           delivery.TaskFailed,
			StopReason:      delivery.TaskStopError,
			Error:           "upstream timeout",
			StartedAt:       1000,
			FinishedAt:      2500,
			Resumable:       true,
		}
		applyTaskUpdate(&rec, pluginapi.SubsessionUpdateTaskRequest{
			State: pluginapi.CollabTaskStateRunning,
		}, 3500)
		if rec.State != delivery.TaskRunning || rec.StopReason != "" || rec.Error != "" || rec.FinishedAt != 0 {
			t.Fatalf("resuming failed task must clear stale error/stopReason/finishedAt: %+v", rec)
		}

		resText := "recovered ok"
		applyTaskUpdate(&rec, pluginapi.SubsessionUpdateTaskRequest{
			State:      pluginapi.CollabTaskStateDone,
			ResultText: &resText,
		}, 5000)
		if rec.State != delivery.TaskDone || rec.StopReason != delivery.TaskStopDone ||
			rec.FinishedAt != 5000 || rec.Error != "" || rec.ResultText != "recovered ok" {
			t.Fatalf("done after failed resume mismatch: %+v", rec)
		}
	})
}

func TestGetTaskFallsBackFromTaskIDToQueryAndToolCall(t *testing.T) {
	ledger := delivery.NewTaskLedger()
	if err := ledger.UpsertMemory(delivery.TaskRecord{
		ID:              "r1-sa-1",
		ParentSessionID: "sess-1",
		ChildSessionID:  "child-1",
		ToolCallID:      "call-r1-sa-1",
		Agent:           "explore",
		Description:     "audit",
		State:           delivery.TaskDone,
	}); err != nil {
		t.Fatalf("UpsertMemory: %v", err)
	}
	coord := NewDefaultCollabSubsessionCoordinator(CollabSubsessionConfig{TaskLedger: ledger})

	// 调用方仅持有 toolCallId 并同时填 TaskID 与 Query 时，应回退 ResolveTask 命中真实记录。
	resp, err := coord.GetTask(context.Background(), pluginapi.SubsessionGetTaskRequest{
		TaskID:          "call-r1-sa-1",
		ParentSessionID: "sess-1",
		Query:           "call-r1-sa-1",
	})
	if err != nil || !resp.Found || resp.Task == nil || resp.Task.ID != "r1-sa-1" || resp.Task.Agent != "explore" {
		t.Fatalf("expected fallback lookup by toolCallId query to find r1-sa-1/explore, got resp=%+v err=%v", resp, err)
	}

	// 确实不存在的任务仍应返回 Found=false。
	missing, err := coord.GetTask(context.Background(), pluginapi.SubsessionGetTaskRequest{
		TaskID:          "deleted-task",
		ParentSessionID: "sess-1",
		Query:           "deleted-task",
	})
	if err != nil || missing.Found {
		t.Fatalf("expected missing task Found=false, got resp=%+v err=%v", missing, err)
	}
}
