// rounds_test.go 验证衔接 delivery.GroupTasksByRound 的回合投影、子集过滤、独立耗时进度与自动展板状态机。
package collabdata

import (
	"testing"
	"time"

	"plume/internal/core/agent/delivery"
)

func TestProjectRoundGroupsDelegatesThreeTierMatchingAndStats(t *testing.T) {
	if got := ProjectRoundGroups(nil, nil, time.Now()); got != nil {
		t.Fatalf("空任务切片应返回 nil，got=%+v", got)
	}

	base := time.UnixMilli(1_700_000_000_000)
	tasks := []TaskSnapshot{
		{
			TaskRecord: delivery.TaskRecord{
				ID:         "sa-call",
				ToolCallID: "tc-2",
				State:      delivery.TaskDone,
				CreatedAt:  base.Add(5 * time.Second).UnixMilli(),
				StartedAt:  base.Add(5 * time.Second).UnixMilli(),
				FinishedAt: base.Add(20 * time.Second).UnixMilli(),
			},
		},
		{
			TaskRecord: delivery.TaskRecord{
				ID:         "sa-time",
				State:      delivery.TaskDone,
				CreatedAt:  base.Add(3 * time.Second).UnixMilli(),
				StartedAt:  base.Add(3 * time.Second).UnixMilli(),
				FinishedAt: base.Add(13 * time.Second).UnixMilli(),
			},
		},
		{
			TaskRecord: delivery.TaskRecord{
				ID:        "sa-orphan-active",
				State:     delivery.TaskRunning,
				StartedAt: base.Add(60 * time.Second).UnixMilli(),
			},
			WaitingApproval: true,
		},
		{
			TaskRecord: delivery.TaskRecord{
				ID:    "sa-orphan-done",
				State: delivery.TaskStopped,
			},
		},
	}
	rounds := []delivery.TaskRoundWindow{
		{RoundIdx: 0, ToolCallIDs: []string{"tc-0"}, StartMs: base.UnixMilli(), EndMs: base.Add(30 * time.Second).UnixMilli()},
		{RoundIdx: 1, ToolCallIDs: []string{"tc-2"}, StartMs: base.Add(30 * time.Second).UnixMilli()},
	}

	// 无回合窗口时退化为单个 RoundIdx=-1 尾区分组。
	noRounds := GroupTasksByRound(tasks[:2], nil)
	if len(noRounds) != 1 || noRounds[0].RoundIdx != -1 || len(noRounds[0].Tasks) != 2 {
		t.Fatalf("无回合窗口分组结果异常：%+v", noRounds)
	}

	now := base.Add(90 * time.Second)
	groups := ProjectRoundGroups(tasks, rounds, now)
	if len(groups) != 2 {
		t.Fatalf("期望 2 个回合分组，got=%d (%+v)", len(groups), groups)
	}

	g0, g1 := groups[0], groups[1]
	if g0.GroupKey != "r0" || len(g0.TaskIDs) != 2 || g0.TaskIDs[0] != "sa-time" || g0.TaskIDs[1] != "sa-orphan-done" {
		t.Fatalf("首回合应承接时间窗命中任务与孤立终态任务，got=%+v", g0)
	}
	if g0.Stats.Elapsed != "10s" || g0.Stats.Done != 1 || g0.Stats.Stopped != 1 {
		t.Fatalf("首回合耗时应独立于后续回合计算（10s），got=%+v", g0.Stats)
	}

	if g1.GroupKey != "r1" || len(g1.TaskIDs) != 2 || g1.TaskIDs[0] != "sa-call" || g1.TaskIDs[1] != "sa-orphan-active" {
		t.Fatalf("次回合应承接 ToolCallID 命中任务与孤立活跃任务，got=%+v", g1)
	}
	if g1.Stats.Running != 1 || g1.Stats.Waiting != 1 || g1.Stats.Done != 1 || g1.Stats.Progress <= 0.5 || g1.Stats.Progress >= 1 {
		t.Fatalf("次回合运行中统计异常：%+v", g1.Stats)
	}
}

func TestFilterTasksByIDsRespectsRoundScopedEmptySubset(t *testing.T) {
	tasks := []TaskSnapshot{
		{TaskRecord: delivery.TaskRecord{ID: "a"}},
		{TaskRecord: delivery.TaskRecord{ID: "b"}},
		{TaskRecord: delivery.TaskRecord{ID: "c"}},
	}

	if got := FilterTasksByIDs(tasks, nil, true); got != nil {
		t.Fatalf("roundScoped=true 且 allowed 为空时必须返回 nil，got=%+v", got)
	}
	if got := FilterTasksByIDs(tasks, nil, false); len(got) != 3 {
		t.Fatalf("roundScoped=false 且 allowed 为空时应返回全量任务，got=%d", len(got))
	}
	filtered := FilterTasksByIDs(tasks, []string{"c", "a"}, true)
	if len(filtered) != 2 || filtered[0].ID != "a" || filtered[1].ID != "c" {
		t.Fatalf("过滤应保持原任务顺序 [a c]，got=%+v", filtered)
	}
}

func TestFormatElapsedAndAutoOpenTrackerLifecycle(t *testing.T) {
	if FormatElapsed(-5*time.Second) != "0s" ||
		FormatElapsed(15*time.Second) != "15s" ||
		FormatElapsed(4*time.Minute) != "4m" ||
		FormatElapsed(4*time.Minute+31*time.Second) != "4m 31s" ||
		FormatElapsed(time.Hour+5*time.Minute) != "1h 05m" {
		t.Fatal("FormatElapsed 格式化结果不符预期")
	}

	tr := NewAutoOpenTracker()
	// 首次观测基线有历史已完成任务，不自动打开。
	tr.ObserveBaseline("p1", []TaskSnapshot{{TaskRecord: delivery.TaskRecord{ID: "t-old", State: delivery.TaskDone}}})
	if open, id := tr.Evaluate("p1", []TaskSnapshot{
		{TaskRecord: delivery.TaskRecord{ID: "t-old", State: delivery.TaskDone}},
		{TaskRecord: delivery.TaskRecord{ID: "t-new", State: delivery.TaskRunning}},
	}); !open || id != "t-new" {
		t.Fatalf("活跃任务 0→1 应自动展开并聚焦 t-new：open=%v id=%q", open, id)
	}

	// 用户手动关闭后，同波次继续新增活跃任务不得重新抢开。
	tr.MarkManualClosed("p1")
	if !tr.IsManualClosed("p1") {
		t.Fatal("应标记手动关闭状态")
	}
	if open, _ := tr.Evaluate("p1", []TaskSnapshot{
		{TaskRecord: delivery.TaskRecord{ID: "t-new", State: delivery.TaskRunning}},
		{TaskRecord: delivery.TaskRecord{ID: "t-new2", State: delivery.TaskQueued}},
	}); open {
		t.Fatal("手动关闭保护期内不应抢开")
	}

	// 整会话活跃归零后复位手动关闭保护，新一波 0→1 恢复自动展开。
	if open, _ := tr.Evaluate("p1", []TaskSnapshot{{TaskRecord: delivery.TaskRecord{ID: "t-new", State: delivery.TaskDone}}}); open || tr.IsManualClosed("p1") {
		t.Fatal("活跃归零后应清除手动关闭保护")
	}
	if open, id := tr.Evaluate("p1", []TaskSnapshot{{TaskRecord: delivery.TaskRecord{ID: "t-next", State: delivery.TaskRunning}}}); !open || id != "t-next" {
		t.Fatalf("新一波 0→1 应再次自动展开并聚焦 t-next：open=%v id=%q", open, id)
	}

	tr.ForgetSession("p1")
	if tr.IsManualClosed("p1") {
		t.Fatal("ForgetSession 应清理会话状态")
	}
}

func TestTaskToolMatchingAndProviderHumanization(t *testing.T) {
	for _, name := range []string{"task", "plume.subagents/task", "subagent", "Agent"} {
		if !MatchesTaskCardTool(name) {
			t.Fatalf("MatchesTaskCardTool(%q) 应返回 true", name)
		}
	}
	if MatchesTaskCardTool("bash") || !IsNativeSubagentTool("Agent") || IsNativeSubagentTool("task") {
		t.Fatal("工具名识别不符预期")
	}
	if got := ExtractTaskIDFromResult("Started sa-abc_123 in background"); got != "sa-abc_123" {
		t.Fatalf("ExtractTaskIDFromResult 失败：%q", got)
	}
	if NormalizeAgentName(" @Reviewer ") != "reviewer" || NormalizeAgentName("") != "general" {
		t.Fatal("NormalizeAgentName 结果不符预期")
	}
	if got := HumanizeProviderSlug("claude-code_cli"); got != "Claude Code Cli" {
		t.Fatalf("HumanizeProviderSlug 失败：%q", got)
	}
	if got := HumanizeProviderSlug("Claude Code"); got != "Claude Code" {
		t.Fatalf("已可读化的名称应原样保留：%q", got)
	}
}
