// composer_aux_flags_test.go 回归验证草稿落盘后（UiKey != Id）composerAuxFlags 与 hasDockedPlanForPane 正确命中正式会话计划，
// 并在右侧停靠栏存活或 TodoInTranscript 开启时避免误占输入框上方间距。
package composer

import (
	"encoding/json"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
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
	panePlan := a.PlanCardStateFor(cp)
	panePlan.SetRightPlanAlive(true)
	planOrTodo, _ = v.composerAuxFlags(pc, false, false, func() *state.SessionView { return sv }, nil)
	if planOrTodo {
		t.Fatal("右侧计划卡存活时 composerAuxFlags 不应返回 planOrTodo=true")
	}

	// 切换为纯旧待办：TodoInTranscript=true 时底部辅助槽同样不占位。
	a.AgentRuntime.Workflow.Plans.CleanupSession(realID, draftKey)
	panePlan.SetRightPlanAlive(false)
	raw, _ := json.Marshal(corewf.TodoDetails{
		Todos: []corewf.TodoItem{{ID: "t1", Content: "旧待办", Status: corewf.TodoInProgress}},
	})
	sv.Messages = []*statetranscript.ChatMessage{{
		Id:        1,
		ToolCalls: []*statetranscript.ToolCallEntry{{Id: "tw-1", Name: "todo_write", Done: true, Details: raw}},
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
				v.buildComposerAuxSlot(pc, theme.Reader(), nil, false, func() *state.SessionView { return parentView }, func() float32 { return 640 })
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

func TestComposerAboveUpdatesFocusedWithoutRemakingEditor(t *testing.T) {
	a := newComposerTestApp()
	a.Prefs.SetReduceMotion("on")

	left := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	left.SessionID = "sess-above-a"
	left.StageW = 640
	right := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	right.SessionID = "sess-above-b"
	right.StageW = 640
	a.Composer.Panes.Primary = left
	a.Composer.Panes.Secondary = right
	a.Composer.Panes.ActiveID = left.ID
	a.CurrentID = left.SessionID
	a.ReplaceSessionList([]session.Summary{
		{ID: left.SessionID, Title: "左分屏", CWD: "/tmp/left"},
		{ID: right.SessionID, Title: "右分屏", CWD: "/tmp/right"},
	})
	a.Views[left.SessionID] = &state.SessionView{
		Id:       left.SessionID,
		Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 0, Mine: true, Text: "左", Done: true}},
	}
	a.Views[right.SessionID] = &state.SessionView{
		Id:       right.SessionID,
		Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 0, Mine: true, Text: "右", Done: true}},
	}

	// 双分屏中仅左屏右侧计划卡占位时，右屏 composerAuxFlags 不受左屏影响。
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.Plans.SyncTodos(right.SessionID, "右屏计划", []corewf.TodoItem{
		{ID: "r1", Content: "右屏步骤", Status: corewf.TodoInProgress},
	})
	a.PlanCardStateFor(left).SetRightPlanDocked(true)
	a.PlanCardStateFor(left).SetRightPlanAlive(true)
	vCheck := newView(a, &Host{})
	rightPlanOrTodo, _ := vCheck.composerAuxFlags(
		vCheck.composerBinding(right),
		false,
		false,
		func() *state.SessionView { return a.Views[right.SessionID] },
		nil,
	)
	if !rightPlanOrTodo {
		t.Fatal("左屏右侧计划卡占位不得抑制右屏 composerAuxFlags")
	}

	lastFocused := map[string]bool{}
	aboveCalls := map[string]int{}
	host := &Host{
		ChromeHost: ChromeHost{
			Tools: &chattools.Host{},
		},
		PluginSlotsHost: PluginSlotsHost{
			BuildComposerAbove: func(_ locales.Messages, req stateplugins.ComposerAboveReq) {
				lastFocused[req.PaneID] = req.Focused
				aboveCalls[req.PaneID]++
				tag := "unfocused"
				if req.Focused {
					tag = "focused"
				}
				ui.Text("above:" + req.PaneID + ":" + tag)
			},
		},
	}

	pal := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("comp-left").Style(s.Width(640), s.Height(s.Fill)).Children(func() {
				BuildComposerPersistentFor(a, host, left, PersistentOptions{})
			})
			ui.Box().Key("comp-right").Style(s.Width(640), s.Height(s.Fill)).Children(func() {
				BuildComposerPersistentFor(a, host, right, PersistentOptions{})
			})
		})
	}, 1280, 360)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	leftComp0, leftIn0, leftDoc0 := left.Composer.ComposerHandle, left.Composer.InputHandle, left.Composer.ComposerField.EnsureDoc()
	rightComp0, rightIn0, rightDoc0 := right.Composer.ComposerHandle, right.Composer.InputHandle, right.Composer.ComposerField.EnsureDoc()
	if !leftComp0.Valid() || !rightComp0.Valid() || !leftIn0.Valid() || !rightIn0.Valid() {
		t.Fatal("双分屏常驻输入框句柄未初始化")
	}
	if !lastFocused[pane.PrimaryID] || lastFocused[pane.SecondaryID] {
		t.Fatalf("初始 composer_above 聚焦态异常：got=%+v", lastFocused)
	}

	// 切换焦点至右屏：composer_above 实时收到更新后的 Focused，且两侧编辑器实例完全不变。
	a.Composer.Panes.SetActive(pane.SecondaryID)
	a.CommitActiveSession(right.SessionID)
	a.SyncStageNav()
	tt.Frame()
	tt.Frame()

	if lastFocused[pane.PrimaryID] || !lastFocused[pane.SecondaryID] {
		t.Fatalf("切焦至右屏后 composer_above 聚焦态未更新：got=%+v", lastFocused)
	}
	if !tt.HasText("above:primary:unfocused") || !tt.HasText("above:secondary:focused") {
		t.Fatalf("切焦后 composer_above 渲染文本未同步：texts=%q", tt.Texts())
	}
	if left.Composer.ComposerHandle != leftComp0 || left.Composer.InputHandle != leftIn0 || left.Composer.ComposerField.EnsureDoc() != leftDoc0 {
		t.Fatal("切焦更新 composer_above 不得重建左屏常驻编辑器实例")
	}
	if right.Composer.ComposerHandle != rightComp0 || right.Composer.InputHandle != rightIn0 || right.Composer.ComposerField.EnsureDoc() != rightDoc0 {
		t.Fatal("切焦更新 composer_above 不得重建右屏常驻编辑器实例")
	}

	// 再切回左屏：聚焦态同步回切且仍保持同一编辑器实例。
	a.Composer.Panes.SetActive(pane.PrimaryID)
	a.CommitActiveSession(left.SessionID)
	a.SyncStageNav()
	tt.Frame()
	tt.Frame()

	if !lastFocused[pane.PrimaryID] || lastFocused[pane.SecondaryID] {
		t.Fatalf("切回左屏后 composer_above 聚焦态未回切：got=%+v", lastFocused)
	}
	if left.Composer.ComposerHandle != leftComp0 || right.Composer.ComposerHandle != rightComp0 {
		t.Fatal("回切焦点不得重建常驻输入框")
	}
	if aboveCalls[pane.PrimaryID] < 3 || aboveCalls[pane.SecondaryID] < 3 {
		t.Fatalf("双次切焦后 composer_above 应累计更新 3 次：calls=%+v", aboveCalls)
	}
	assertComposerReactiveClean(t, tt)
}
