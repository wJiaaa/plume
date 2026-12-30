package sessionctl_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestFastModelAndThinkingSwitchPersistsFinalSelectionInOrder(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{}
	a.ReplaceModels([]pane.ComposerModel{{Id: "magpie/company/a"}, {Id: "magpie/company/b"}})
	a.EnsurePanes()
	host := &modelmenu.Host{SaveSelection: sessionctl.New(a).SaveSelection}
	a.RT = rt
	a.CurrentID = s1.ID
	a.Composer.Panes.Primary.SessionID = s1.ID
	a.ReplaceSessionList([]session.Summary{s1})

	// 连续快切 A -> B -> A -> B 与 low -> high，经 DBWriter 串行队列后磁盘最终结果必须严格为 B / high。
	for i := 0; i < 16; i++ {
		modelmenu.ChooseModel(a, host, 0)
		modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingLow)
		modelmenu.ChooseModel(a, host, 1)
		modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
	}
	rt.FlushDB()

	got, err := store.Get(ctx, s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "magpie/company/b" || got.ThinkingEffort != string(llm.ThinkingHigh) {
		t.Fatalf("快切模型/思考档位后磁盘结果发生回退：got model=%q effort=%q want magpie/company/b high", got.Model, got.ThinkingEffort)
	}
}

func TestChooseModelSyncsPersistedHarnessID(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: store})
	defer rt.Close(time.Second, nil, nil)

	a := &state.App{}
	a.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		{Id: "eng-codex/gpt-5.4", AgentID: "eng-codex", PluginID: "com.plumeai.codex", ProviderID: "eng-codex", ModelID: "gpt-5.4", Name: "Codex 5.4"},
	})
	a.EnsurePanes()
	host := &modelmenu.Host{SaveSelection: sessionctl.New(a).SaveSelection}
	a.RT = rt
	a.CurrentID = s1.ID
	a.Composer.Panes.Primary.SessionID = s1.ID
	a.ReplaceSessionList([]session.Summary{s1})

	// 1. 切换到外部引擎模型 -> 同步写入持久化 HarnessID=eng-codex。
	modelmenu.ChooseModel(a, host, 1)
	rt.FlushDB()
	gotExt, err := store.Get(ctx, s1.ID)
	if err != nil || gotExt.Model != "eng-codex/gpt-5.4" || gotExt.HarnessID != "eng-codex" {
		t.Fatalf("切换到外部引擎应同步持久化 HarnessID=eng-codex，got=%+v err=%v", gotExt, err)
	}

	// 2. 仅切换思考档位 -> 不应清空已持久化的 HarnessID。
	modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
	rt.FlushDB()
	gotEffort, err := store.Get(ctx, s1.ID)
	if err != nil || gotEffort.HarnessID != "eng-codex" || gotEffort.ThinkingEffort != string(llm.ThinkingHigh) {
		t.Fatalf("仅改思考档位不应清除 HarnessID，got=%+v err=%v", gotEffort, err)
	}

	// 3. 切回直连模型 -> 同步清空持久化 HarnessID。
	modelmenu.ChooseModel(a, host, 0)
	rt.FlushDB()
	gotDirect, err := store.Get(ctx, s1.ID)
	if err != nil || gotDirect.Model != "openai/gpt-5" || gotDirect.HarnessID != "" {
		t.Fatalf("切回直连模型应同步清空 HarnessID，got=%+v err=%v", gotDirect, err)
	}
}

func TestFailedSelectionRestoresLastCommitAndKeepsOtherFields(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	original, err := store.CreateWithOptions(ctx, session.CreateOptions{Model: "p/a", ThinkingEffort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 16)
	rt := state.NewRuntime(state.RuntimeOptions{Store: store, Dispatch: func(fn func()) { updates <- fn }})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT: rt, CurrentID: original.ID, Sessions: []session.Summary{original},
	}
	a.ReplaceModels([]pane.ComposerModel{{Id: "p/a"}, {Id: "p/b"}})
	host := &modelmenu.Host{SaveSelection: sessionctl.New(a).SaveSelection}
	modelmenu.ChooseModel(a, host, 1)
	rt.FlushDB()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// 首次成功的回包尚未应用时再切一次模型，并独立修改思考档位。
	modelmenu.ChooseModel(a, host, 0)
	modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
	a.PatchSessionSummary(a.Sessions[0].ID, func(s *session.Summary) {
		s.Title = "新标题"
	})
	rt.FlushDB()
	if a.Sessions[0].Model != "p/a" || a.Sessions[0].ThinkingEffort != "high" {
		t.Fatal("提交后应立即显示最新选择")
	}
	for len(updates) != 0 {
		(<-updates)()
	}
	got := a.Sessions[0]
	if got.Model != "p/b" || got.ThinkingEffort != "low" || got.Title != "新标题" || a.ModelIdx() != 1 || len(a.PendingToasts) == 0 {
		t.Fatalf("失败恢复后 model=%q effort=%q title=%q index=%d", got.Model, got.ThinkingEffort, got.Title, a.ModelIdx())
	}
}
