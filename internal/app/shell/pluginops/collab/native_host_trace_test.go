package collab

import (
	"slices"
	"testing"

	"plume/internal/app/state"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/engines/pluginsurface"
)

// TestNativeHostTraceReadsTodosToolAndCompaction 确认执行轨迹按会话读出计划里的待办与进行中的那一步、
// 正在调用的工具和上下文压缩，且同样只认该插件自己的独立会话。
func TestNativeHostTraceReadsTodosToolAndCompaction(t *testing.T) {
	a, _, _ := newCollabTestState(t, newCollabTestStore(t))
	a.Sessions = []session.Summary{{ID: "own", Owner: "plume.bots"}, {ID: "other", Owner: "com.example.ops"}}
	a.Views["own"] = &state.SessionView{
		Id:         "own",
		Compacting: true,
		CompactionRuns: []session.CompactionRun{
			{ID: "c1", At: 100, Status: "done"},
			{ID: "c2", At: 300, Status: "failed"},
		},
		Messages: []*state.ChatMessage{
			{Mine: true, Text: "开始"},
			{ToolCalls: []*state.ToolCallEntry{{Name: "read", Done: true}, {Name: "bash"}}},
		},
	}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.Plans.SyncTodos("own", "修复登录", []corewf.TodoItem{
		{ID: "1", Content: "读代码", Status: corewf.TodoCompleted},
		{ID: "2", Content: "跑测试", ActiveForm: "正在跑测试", Status: corewf.TodoInProgress},
		{ID: "3", Content: "提交", Status: corewf.TodoPending},
	})
	h := New(Deps{App: a})
	t.Cleanup(h.Close)
	kit := h.NativeHost(pluginsurface.View{PluginID: "plume.bots"})

	tr := kit.Trace("own")
	want := []pluginsurface.TraceTodo{{Title: "读代码", State: "completed"}, {Title: "跑测试", State: "in_progress"}, {Title: "提交", State: "pending"}}
	if !slices.Equal(tr.Todos, want) || tr.TodosDone() != 1 || tr.Step != "正在跑测试" {
		t.Fatalf("待办与当前步骤不对：%+v", tr)
	}
	if tr.Tool != "bash" || !tr.Compacting || tr.CompactedAt != 100 {
		t.Fatalf("工具与压缩不对：tool=%q compacting=%v compactedAt=%d", tr.Tool, tr.Compacting, tr.CompactedAt)
	}

	a.Views["own"].Compacting = false
	a.Views["own"].Messages[1].ToolCalls[1].Done = true
	if tr := kit.Trace("own"); tr.Tool != "" || tr.Compacting {
		t.Fatalf("工具调完、压缩结束后不应再显示：%+v", tr)
	}
	for _, sid := range []string{"other", "missing"} {
		if tr := kit.Trace(sid); len(tr.Todos) != 0 || tr.Step != "" || tr.Tool != "" || tr.Compacting || tr.CompactedAt != 0 {
			t.Fatalf("%s 不是该插件的独立会话，不应读到轨迹：%+v", sid, tr)
		}
	}
}
