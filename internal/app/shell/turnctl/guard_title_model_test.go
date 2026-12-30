// guard_title_model_test.go 验证独立标题模型（失效不静默回退）与停机状态持久化恢复。
package turnctl_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnhost"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type noopModel struct{}

func (noopModel) Stream(context.Context, []llm.Message, func(string)) (llm.Message, error) {
	return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone}, nil
}

func newTurnCtlHarness(t *testing.T) (*state.App, *session.Store, *sessionctl.Controller, *turnctl.Controller, chan func()) {
	t.Helper()
	dir := t.TempDir()
	st, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	updates := make(chan func(), 128)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  dir,
		Store:    st,
		Dispatch: func(fn func()) { updates <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:               rt,
		DataDir:          dir,
		NewProviderModel: func(pane.ComposerModel) agent.Model { return noopModel{} },
		Prefs:            prefs.NewStore(prefs.DefaultPreferences()),
		Views:            map[string]*state.SessionView{},
	}
	a.PushHistory("")
	sc := sessionctl.New(a)
	tc := turnctl.New(a, sc)
	tc.SidebarSess = &sidebarsess.Host{
		Deps: sidebarsess.Deps{
			AllDisplayProviders: func() []llm.ProviderConfig { return a.Providers },
		},
	}
	tc.TurnHost = &turnhost.Host{
		TurnOps: turnhost.TurnOps{
			CreateTurnModel: func(m pane.ComposerModel) agent.Model { return noopModel{} },
		},
	}
	return a, st, sc, tc, updates
}

func waitUntilTurnCtl(t *testing.T, updates chan func(), desc string, cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case fn := <-updates:
			fn()
		case <-deadline:
			t.Fatalf("等待超时: %s", desc)
		}
	}
}

func TestIndependentTitleModelNeverFallsBackOnMissing(t *testing.T) {
	a, _, _, tc, _ := newTurnCtlHarness(t)
	a.ReplaceModels([]pane.ComposerModel{
		{Id: "p/main", ProviderID: "p", ModelID: "main", Name: "Main"},
		{Id: "p/fast", ProviderID: "p", ModelID: "fast", Name: "Fast"},
	})
	mainModel := a.Models()[0]
	longText := "请帮我详细分析一下服务端高并发场景下的连接池泄漏原因与修复方案"

	// 1. 未配置 TitleModel 时跟随主模型。
	a.Prefs.SetTitleModel("")
	_, prov, mid, _, ok := tc.ResolveAutoTitleTarget("", longText, mainModel)
	if !ok || prov != "p" || mid != "main" {
		t.Fatalf("未配置独立标题模型应跟随主模型，got ok=%v prov=%q mid=%q", ok, prov, mid)
	}

	// 2. 配置有效轻量模型时优先使用该轻量模型。
	a.Prefs.SetTitleModel("p/fast")
	_, prov, mid, _, ok = tc.ResolveAutoTitleTarget("", longText, mainModel)
	if !ok || prov != "p" || mid != "fast" {
		t.Fatalf("配置有效 TitleModel 应选 p/fast，got ok=%v prov=%q mid=%q", ok, prov, mid)
	}

	// 3. 配置失效/下线模型时必须跳过起标题，绝不回退主模型。
	a.Prefs.SetTitleModel("p/deleted-model")
	mdl, _, _, _, ok := tc.ResolveAutoTitleTarget("", longText, mainModel)
	if ok || mdl != nil {
		t.Fatalf("TitleModel 不可用时必须跳过而非回退主模型，got ok=%v mdl=%v", ok, mdl)
	}
}

func TestShowSessionRestoresPersistedTurnStop(t *testing.T) {
	a, store, sc, _, updates := newTurnCtlHarness(t)
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "run"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "halfway"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTurnStop(ctx, s.ID, &session.TurnStop{
		Reason: session.StopReasonStalled,
		Error:  "检测到重复执行相同调用且无进展，本轮已自动停止",
	}); err != nil {
		t.Fatal(err)
	}

	sc.ShowSession(s.ID)
	waitUntilTurnCtl(t, updates, "加载会话停机状态", func() bool {
		v := a.Views[s.ID]
		return v != nil && !v.Loading
	})
	v := a.Views[s.ID]
	if v.LastStop == nil || v.LastStop.Reason != session.StopReasonStalled {
		t.Fatalf("showSession 应还原持久化的 TurnStop=stalled，got=%+v", v.LastStop)
	}
}

func TestFinishReplyStalledAlignsTruncatedTextAndClearsTools(t *testing.T) {
	a, store, _, tc, _ := newTurnCtlHarness(t)
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	truncated := "正常开头。\n好。执行。写。"
	reply := &statetranscript.ChatMessage{
		Id:       1,
		Mine:     false,
		Text:     "正常开头。\n好。执行。写。多出的未截断文本",
		Thinking: "先检查文件",
		ToolCalls: []*statetranscript.ToolCallEntry{
			{Id: "call-1", Name: "read"},
		},
	}
	view := &state.SessionView{
		Id:       s.ID,
		Messages: []*statetranscript.ChatMessage{reply},
	}
	a.Views[s.ID] = view

	tc.FinishReply(view, reply, agent.TurnResult{
		Reply: llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "thinking", Text: "先检查文件"},
				{Type: "text", Text: truncated},
			},
			StopReason: llm.StopDone,
		},
		Stop: session.TurnStop{
			Reason: session.StopReasonStalled,
			Error:  locales.LoopTextRepeated(),
		},
	}, nil)

	if reply.Text != truncated {
		t.Fatalf("FinishReply 后界面正文应与存盘截短正文一致，got=%q want=%q", reply.Text, truncated)
	}
	if reply.Thinking != "先检查文件" {
		t.Fatalf("思考内容不应被清空，got=%q", reply.Thinking)
	}
	if len(reply.ToolCalls) != 0 {
		t.Fatalf("未执行的工具调用应被清除，got=%d", len(reply.ToolCalls))
	}
	if view.LastStop == nil || view.LastStop.Reason != session.StopReasonStalled || view.LastStop.Error != locales.LoopTextRepeated() {
		t.Fatalf("LastStop 应为 stalled + 复读提示，got=%+v", view.LastStop)
	}
}
