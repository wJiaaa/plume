package collab

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/ui/engines/pluginsurface"
)

// TestNativeHostOnlyServesTheViewsOwnSessions 确认宿主给原生视图的会话能力只认该插件自己的独立会话。
func TestNativeHostOnlyServesTheViewsOwnSessions(t *testing.T) {
	a, _, _ := newCollabTestState(t, newCollabTestStore(t))
	a.Models = append(a.Models, state.ComposerModel{Id: "anthropic/opus", ProviderID: "anthropic", ModelID: "opus", Name: "Opus"})
	a.Sessions = []session.Summary{
		{ID: "own", Owner: "plume.bots", Model: "openai/gpt-5", UpdatedAt: 7},
		{ID: "other", Owner: "com.example.ops"},
		{ID: "child", Owner: "plume.bots", ParentSessionID: "own"},
		{ID: "gone", Owner: "plume.bots", Archived: true},
	}
	h := New(Deps{App: a})
	t.Cleanup(h.Close)
	kit := h.NativeHost(pluginsurface.View{PluginID: "plume.bots"})

	if got := kit.Session("own"); !got.Exists || got.UpdatedAt != 7 || got.ModelID != "openai/gpt-5" {
		t.Fatalf("自己的会话应能读到状态：%+v", got)
	}
	for _, sid := range []string{"other", "child", "gone", "missing"} {
		if got := kit.Session(sid); got.Exists {
			t.Fatalf("%s 不是该插件的独立会话，不应读到：%+v", sid, got)
		}
		if got := kit.Live(sid); got != (pluginsurface.SessionLive{}) {
			t.Fatalf("%s 不应读到实时回复：%+v", sid, got)
		}
	}
	if got := h.NativeHost(pluginsurface.View{PluginID: "com.example.ops"}).Session("own"); got.Exists {
		t.Fatal("别的插件不能读这个会话")
	}

	models := kit.Models()
	if len(models) != 2 || models[1].ID != "anthropic/opus" || models[1].Name != "Opus" || kit.DefaultModel() != "openai/gpt-5" {
		t.Fatalf("模型列表或默认模型不对：%+v default=%q", models, kit.DefaultModel())
	}
	av := h.AnimalAvatars()
	if len(av.Keys) == 0 || av.Name("fox") == "" || av.Name("nope") != "" {
		t.Fatal("内置头像应有动物名，未知头像为空")
	}
}

// TestNativeHostLiveActivityUsesToolWording 确认「回复中」旁边的当前动作照主对话工具行的说法写：读文件写成读哪个文件，
// 命令带说明时直接说说明，不露出 read 这类内部工具名。
func TestNativeHostLiveActivityUsesToolWording(t *testing.T) {
	a, _, _ := newCollabTestState(t, newCollabTestStore(t))
	a.Sessions = []session.Summary{{ID: "own", Owner: "plume.bots"}}
	call := func(name, input string) *state.ToolCallEntry {
		return &state.ToolCallEntry{Id: "t-" + name, Name: name, Status: "running", Input: json.RawMessage(input)}
	}
	reading := &state.ChatMessage{Id: 2, ToolCalls: []*state.ToolCallEntry{call("read", `{"path":"/work/main.go"}`)}}
	a.Views["own"] = &state.SessionView{Id: "own", Messages: []*state.ChatMessage{{Id: 1, Mine: true, Text: "看看", Done: true}, reading}}
	h := New(Deps{App: a})
	t.Cleanup(h.Close)
	kit := h.NativeHost(pluginsurface.View{PluginID: "plume.bots"})

	if got := kit.Live("own").Activity; got == "read" || !strings.Contains(got, "main.go") {
		t.Fatalf("读文件时当前动作应写读哪个文件，不露出工具名：%q", got)
	}
	reading.ToolCalls = []*state.ToolCallEntry{call("bash", `{"command":"go test ./...","description":"跑一遍测试"}`)}
	if got := kit.Live("own").Activity; got != "跑一遍测试" {
		t.Fatalf("命令带说明时当前动作就是说明：%q", got)
	}
	reading.ToolCalls[0].Done = true
	if got := kit.Live("own").Activity; got != "" {
		t.Fatalf("没有进行中的工具调用时不应有当前动作：%q", got)
	}
}

// TestPinSessionModelWritesOnlyTheSession 确认把会话固定在某个模型上只改会话自己的选择，不动全局默认模型。
func TestPinSessionModelWritesOnlyTheSession(t *testing.T) {
	store := newCollabTestStore(t)
	a, _, _ := newCollabTestState(t, store)
	a.Models = append(a.Models, state.ComposerModel{Id: "anthropic/opus", ProviderID: "anthropic", ModelID: "opus", Name: "Opus"})
	own, err := store.CreateWithOptions(context.Background(), session.CreateOptions{Owner: "plume.bots", Model: "openai/gpt-5"})
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions = []session.Summary{own}
	h := New(Deps{App: a, Sessions: sessionctl.New(a)})
	t.Cleanup(h.Close)
	want := ui.NewSignal("anthropic/opus")
	tt := ui.NewTester(func() { h.pinSessionModel(own.ID, want.Get) }, 100, 100)
	t.Cleanup(tt.Close)
	settle := func() {
		for range 3 {
			tt.Frame()
		}
	}
	settle()
	if sum, _ := a.FindSession(own.ID); sum.Model != "anthropic/opus" || a.ModelIdx != 0 {
		t.Fatalf("会话应换到智能体的模型、全局默认不变：model=%q idx=%d", sum.Model, a.ModelIdx)
	}
	want.Set("missing/model")
	settle()
	if sum, _ := a.FindSession(own.ID); sum.Model != "anthropic/opus" {
		t.Fatalf("模型已不存在时不应改会话：%q", sum.Model)
	}
}

// TestNativeHostRendersMarkdownAndTurnTools 确认宿主按主对话的 Markdown 渲染插件正文，并且只为插件自己的会话列出
// 一轮的工具卡片：不给时间窗时是最后一轮，给了就是开始时间落在窗内的那一轮，窗内没有用户消息时什么都不列。
func TestNativeHostRendersMarkdownAndTurnTools(t *testing.T) {
	a, _, _ := newCollabTestState(t, newCollabTestStore(t))
	a.Sessions = []session.Summary{{ID: "own", Owner: "plume.bots"}, {ID: "other", Owner: "com.example.ops"}}
	turn := func(sid string) *state.SessionView {
		bash := func(id, cmd string) *state.ToolCallEntry {
			return &state.ToolCallEntry{Id: id, Name: "Bash", Status: "done", Done: true, Input: json.RawMessage(`{"command":"` + cmd + `"}`)}
		}
		return &state.SessionView{Id: sid, Messages: []*state.ChatMessage{
			{Id: 1, Mine: true, Text: "上一轮", Done: true, CreatedAt: time.UnixMilli(1000)},
			{Id: 2, Done: true, ToolCalls: []*state.ToolCallEntry{bash("t1", "echo old-turn")}},
			{Id: 3, Mine: true, Text: "这一轮", Done: true, CreatedAt: time.UnixMilli(5000)},
			{Id: 4, Done: true, ToolCalls: []*state.ToolCallEntry{bash("t2", "echo this-turn")}},
		}}
	}
	a.Views["own"], a.Views["other"] = turn("own"), turn("other")
	h := New(Deps{App: a})
	t.Cleanup(h.Close)
	kit := h.NativeHost(pluginsurface.View{PluginID: "plume.bots"})
	render := func(build func()) []string {
		tt := ui.NewTester(build, 800, 600)
		defer tt.Close()
		for range 3 {
			tt.Frame()
		}
		return tt.Texts()
	}

	md := strings.Join(render(func() {
		kit.Markdown(pluginsurface.MarkdownSpec{Key: "md", SessionID: "own", Text: "**加粗正文**"})
	}), "|")
	if !strings.Contains(md, "加粗正文") || strings.Contains(md, "**") {
		t.Fatalf("正文应按 Markdown 渲染：%q", md)
	}
	own := strings.Join(render(func() { kit.TurnTools("own-tools", "own", 0, 0) }), "|")
	if !strings.Contains(own, "this-turn") || strings.Contains(own, "old-turn") {
		t.Fatalf("不给时间窗时应只列出最后一轮的工具卡片：%q", own)
	}
	old := strings.Join(render(func() { kit.TurnTools("old-tools", "own", 900, 4000) }), "|")
	if !strings.Contains(old, "old-turn") || strings.Contains(old, "this-turn") {
		t.Fatalf("按上一轮的起止时间应只列出上一轮的工具卡片：%q", old)
	}
	if gap := render(func() { kit.TurnTools("gap-tools", "own", 2000, 4000) }); len(gap) != 0 {
		t.Fatalf("窗内没有用户消息时不应拿别的轮次充数：%q", gap)
	}
	if other := render(func() { kit.TurnTools("other-tools", "other", 0, 0) }); len(other) != 0 {
		t.Fatalf("别的插件的会话不应列出工具卡片：%q", other)
	}
}
