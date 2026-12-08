// native_test.go 验证外部引擎原生子智能体事件的投影生命周期、日志限额、落盘对账、PendingSummary 排除与回合收尾。
package native

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/plugin/builtin/collab/subagents"
)

func TestApplyEventLifecycleAndPendingExclusion(t *testing.T) {
	st, err := subagents.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := subagents.NewRegistry(subagents.RegistryOptions{Store: st})
	var changes atomic.Int32
	reg.SetOnChange(func() { changes.Add(1) })

	startInput, _ := json.Marshal(map[string]any{
		"provider":       "codex",
		"childSessionId": "thr-child-1",
		"agent":          "explorer",
		"description":    "Inspect MCP bridge",
		"prompt":         "Read mcpbridge and report findings",
		"model":          "gpt-5.4",
		"status":         "running",
		"activity":       "Reading server.go",
		"toolCalls":      1,
	})
	rec, ok := ApplyEvent(reg, Event{
		ParentID:   "sess-1",
		TurnID:     "turn-1",
		Kind:       "tool_start",
		ToolCallID: "subagent-thr-child-1",
		ToolInput:  startInput,
	})
	if !ok || !rec.IsProviderNative() || rec.SessionID != "" || rec.Resumable {
		t.Fatalf("unexpected started native record: ok=%v rec=%+v", ok, rec)
	}
	if rec.Agent != "explorer" || rec.Provider != "codex" || rec.Model != "gpt-5.4" || rec.ToolCallCount != 1 {
		t.Fatalf("unexpected native metadata: %+v", rec)
	}

	// 原生子智能体不应计入 Plume 托管子任务的 PendingSummary 防空转护栏。
	if cnt, _ := reg.PendingSummary("sess-1"); cnt != 0 {
		t.Fatalf("expected PendingSummary to ignore provider_native tasks, got %d", cnt)
	}

	// 流式增量追加活动日志与最新活动文本。
	rec, ok = ApplyEvent(reg, Event{
		ParentID:   "sess-1",
		TurnID:     "turn-1",
		Kind:       "tool_output_delta",
		ToolCallID: "subagent-thr-child-1",
		ToolOutput: "→ read server.go\n→ grep handleInitialize\n",
	})
	if !ok || len(rec.ActivityLog) != 2 || rec.CurrentActivity != "→ grep handleInitialize" {
		t.Fatalf("unexpected delta state: log=%v current=%q", rec.ActivityLog, rec.CurrentActivity)
	}

	// 终态落盘后，重新打开 Store 并 Reconcile 应保留记录且 Resumable=false。
	doneInput, _ := json.Marshal(map[string]any{
		"provider":  "codex",
		"toolCalls": 3,
		"status":    "completed",
	})
	rec, ok = ApplyEvent(reg, Event{
		ParentID:   "sess-1",
		TurnID:     "turn-1",
		Kind:       "tool_done",
		ToolCallID: "subagent-thr-child-1",
		ToolInput:  doneInput,
		ToolOutput: "Found initialize handler in protocol.go.",
	})
	if !ok || rec.State != subagents.TaskDone || !rec.IsReported() || rec.ToolCallCount != 3 || rec.ResultText != "Found initialize handler in protocol.go." {
		t.Fatalf("unexpected completed record: %+v", rec)
	}
	if changes.Load() < 3 {
		t.Fatalf("expected onChange fired on updates, got %d", changes.Load())
	}

	reopened, err := subagents.OpenStore(strings.TrimSuffix(st.Path(), "/plugins/plume.subagents/subagents.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Reconcile(map[string]bool{"sess-1": true}); err != nil {
		t.Fatal(err)
	}
	loaded, found := reopened.GetTask(rec.ID)
	if !found || !loaded.IsProviderNative() || loaded.Resumable || len(loaded.ActivityLog) != 2 || loaded.ResultText != rec.ResultText {
		t.Fatalf("reconciled native task mismatch: found=%v loaded=%+v", found, loaded)
	}
}

func TestFinishForTurnAndBoundedActivityLog(t *testing.T) {
	reg := subagents.NewRegistry(subagents.RegistryOptions{})
	in, _ := json.Marshal(map[string]any{"provider": "antigravity", "label": "Codebase Researcher"})
	rec, ok := ApplyEvent(reg, Event{
		ParentID:   "sess-2",
		TurnID:     "turn-a",
		Kind:       "tool_start",
		ToolCallID: "subagent-child-1",
		ToolInput:  in,
	})
	if !ok || rec.Agent != "codebase-researcher" {
		t.Fatalf("unexpected derived agent: %+v", rec)
	}

	var lines []string
	for i := 0; i < 160; i++ {
		lines = append(lines, fmt.Sprintf("step %03d", i))
	}
	rec, _ = ApplyEvent(reg, Event{
		ParentID:   "sess-2",
		TurnID:     "turn-a",
		Kind:       "tool_output_delta",
		ToolCallID: "subagent-child-1",
		ToolOutput: strings.Join(lines, "\n"),
	})
	if len(rec.ActivityLog) != maxActivityLines || rec.ActivityLog[0] != "step 040" || rec.ActivityLog[len(rec.ActivityLog)-1] != "step 159" {
		t.Fatalf("expected bounded activity log of %d lines, got len=%d first=%q last=%q",
			maxActivityLines, len(rec.ActivityLog), rec.ActivityLog[0], rec.ActivityLog[len(rec.ActivityLog)-1])
	}

	// 不匹配的 turnID 不应提前关闭任务。
	if n := FinishForTurn(reg, "sess-2", "other-turn", true); n != 0 {
		t.Fatalf("expected 0 finished for other turn, got %d", n)
	}
	if n := FinishForTurn(reg, "sess-2", "turn-a", true); n != 1 {
		t.Fatalf("expected 1 aborted native task, got %d", n)
	}
	got, _ := reg.Store().GetTask(rec.ID)
	if got.State != subagents.TaskStopped || got.StopReason != subagents.StopAborted || got.CurrentActivity != "" {
		t.Fatalf("expected aborted native task state, got %+v", got)
	}
}

func TestExtractTaskIDFromText(t *testing.T) {
	raw := "Dispatched subagent task sa-1a2b3c4d5e6f (@explore, state=running, resource=agent://sa-1a2b3c4d5e6f)."
	if got := ExtractTaskIDFromText(raw); got != "sa-1a2b3c4d5e6f" {
		t.Fatalf("expected sa-1a2b3c4d5e6f, got %q", got)
	}
	if got := ExtractTaskIDFromText("no id here"); got != "" {
		t.Fatalf("expected empty id, got %q", got)
	}
}
