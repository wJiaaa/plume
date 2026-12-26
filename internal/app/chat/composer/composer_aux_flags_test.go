// composer_aux_flags_test.go 回归验证草稿落盘后（UiKey != Id）composerAuxFlags 与 hasDockedPlanForPane 正确命中正式会话计划，
// 并在右侧停靠栏存活或 TodoInTranscript 开启时避免误占输入框上方间距。
package composer

import (
	"encoding/json"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestComposerAuxFlagsMatchesPersistedDraftSessionKey(t *testing.T) {
	a := &state.App{}
	a.AgentRuntime.Workflow.EnsureInit()
	a.EnsurePanes()

	// 先在 Id 为空时读取 UiKey，固定为 draft-0x...，再模拟首条消息落盘赋予正式 Id。
	sv := &state.SessionView{}
	draftKey := sv.UiKey()
	const realID = "sess-persisted-001"
	sv.Id = realID
	if sv.UiKey() != draftKey || sv.UiKey() == realID {
		t.Fatalf("期望落盘后 UiKey 保持草稿键且不同于 Id: uiKey=%q id=%q", sv.UiKey(), sv.Id)
	}

	a.CurrentID = realID
	a.Views = map[string]*state.SessionView{realID: sv}
	a.AgentRuntime.Workflow.Plans.SyncTodos(realID, "草稿落盘计划", []corewf.TodoItem{
		{ID: "s1", Content: "执行中步骤", Status: corewf.TodoInProgress},
	})

	cp := a.ActivePane()
	cp.SessionID = realID
	v := newView(a, nil)
	pc := paneComposer{cp: cp, panes: &a.Composer.Panes, currentID: func() string { return realID }}

	if !v.hasDockedPlanForPane(cp, sv) {
		t.Fatal("草稿落盘后 hasDockedPlanForPane 必须按 sv.Id 命中底部停靠计划")
	}
	planOrTodo, _ := v.composerAuxFlags(pc, false, false, func() *state.SessionView { return sv }, nil)
	if !planOrTodo {
		t.Fatal("草稿落盘后 composerAuxFlags 必须返回 planOrTodo=true")
	}

	// 右侧停靠计划卡仍存活（例如退场中）时，底部辅助槽不得抢占间距。
	envSt := a.EnvCardStateFor(cp)
	envSt.SetRightPlanAlive(true)
	planOrTodo, _ = v.composerAuxFlags(pc, false, false, func() *state.SessionView { return sv }, nil)
	if planOrTodo {
		t.Fatal("右侧计划卡存活时 composerAuxFlags 不应返回 planOrTodo=true")
	}

	// 切换为纯旧待办：TodoInTranscript=true 时底部辅助槽同样不占位。
	a.AgentRuntime.Workflow.Plans.CleanupSession(realID, draftKey)
	envSt.SetRightPlanAlive(false)
	raw, _ := json.Marshal(corewf.TodoDetails{
		Todos: []corewf.TodoItem{{ID: "t1", Content: "旧待办", Status: corewf.TodoInProgress}},
	})
	sv.Messages = []*state.ChatMessage{{
		Id:        1,
		ToolCalls: []*state.ToolCallEntry{{Id: "tw-1", Name: "todo_write", Done: true, Details: raw}},
	}}
	planOrTodo, _ = v.composerAuxFlags(pc, false, false, func() *state.SessionView { return sv }, nil)
	if !planOrTodo {
		t.Fatal("非嵌入态旧待办应返回 planOrTodo=true")
	}
	a.Prefs.SetTodoPosition("transcript")
	planOrTodo, _ = v.composerAuxFlags(pc, false, false, func() *state.SessionView { return sv }, nil)
	if planOrTodo {
		t.Fatal("TodoInTranscript 开启时旧待办不应在 composerAuxFlags 返回 planOrTodo=true")
	}
}

func TestComposerAuxSlotOmitsActiveSpawnedChildStrip(t *testing.T) {
	a := newComposerTestApp()
	a.Prefs.SetReduceMotion("on")
	a.EnsurePanes()

	parentView := &state.SessionView{Id: "sess-parent"}
	childView := &state.SessionView{
		Id:             "sess-spawned",
		Cancel:         func() {},
		ActiveToolStep: "正在查看 index.md",
	}
	a.CurrentID = parentView.Id
	a.ReplaceSessionList([]session.Summary{
		{ID: parentView.Id, Title: "主会话"},
		{
			ID:              childView.Id,
			Title:           "审查工作区改动",
			SpawnedFromMeta: &session.SpawnedFromInfo{SessionID: parentView.Id},
			CreatedAt:       100,
		},
	})
	a.Views[parentView.Id] = parentView
	a.Views[childView.Id] = childView

	cp := a.ActivePane()
	cp.SessionID = parentView.Id
	v := newView(a, &Host{})
	pc := v.composerBinding(cp)

	planOrTodo, queue := v.composerAuxFlags(pc, false, false, func() *state.SessionView { return parentView }, nil)
	if planOrTodo || queue {
		t.Fatalf("活跃派生会话不应占据输入框辅助槽标记：planOrTodo=%v queue=%v", planOrTodo, queue)
	}

	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	pal.Reduced = true
	var hostEl ui.Element
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			hostEl = ui.Column().Key("aux-host").Style(s.Width(s.Fill))
			hostEl.Children(func() {
				v.buildComposerAuxSlot(pc, theme.Reader(), false, nil, false, func() *state.SessionView { return parentView }, func() float32 { return 640 })
			})
		})
	}, 640, 240)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if hostEl.Bounds().H > 0.5 || tt.HasText("审查工作区改动") || tt.HasText("正在查看 index.md") {
		t.Fatalf("输入框上方不得展示派生会话运行条，h=%.1f texts=%q", hostEl.Bounds().H, tt.Texts())
	}
	assertComposerReactiveClean(t, tt)
}
