package collab

import (
	"context"
	"testing"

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
		{ID: "other", Owner: "plume.ssh"},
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
	if got := h.NativeHost(pluginsurface.View{PluginID: "plume.ssh"}).Session("own"); got.Exists {
		t.Fatal("别的插件不能读这个会话")
	}

	models := kit.Models()
	if len(models) != 2 || models[1].ID != "anthropic/opus" || models[1].Name != "Opus" || kit.DefaultModel() != "openai/gpt-5" {
		t.Fatalf("模型列表或默认模型不对：%+v default=%q", models, kit.DefaultModel())
	}
	if kit.AvatarName("fox") == "" || kit.AvatarName("nope") != "" {
		t.Fatal("内置头像应有动物名，未知头像为空")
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
