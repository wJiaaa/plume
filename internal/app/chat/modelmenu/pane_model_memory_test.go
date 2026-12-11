// pane_model_memory_test.go 验证 modelmenu 包内按窗格解析、激活/非激活回退隔离、子窗格写入不污染主会话与跨屏重发确认。
package modelmenu

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
)

func newTestModelApp() *state.App {
	a := &state.App{
		Models: []state.ComposerModel{
			{Id: "magpie/company/a", ProviderID: "magpie", Provider: "Magpie", ModelID: "company/a", Name: "模型 A", ContextTokens: 400_000},
			{Id: "magpie/company/b", ProviderID: "magpie", Provider: "Magpie", ModelID: "company/b", Name: "模型 B"},
		},
		Gateway: magpie.Gateway{DefaultModel: "company/b"},
	}
	a.EnsurePanes()
	return a
}

func TestModelForSessionActiveVsInactiveFallback(t *testing.T) {
	a := newTestModelApp()
	a.Gateway.DefaultModel = "company/a"
	a.Sessions = []session.Summary{
		{ID: "s-active", Model: ""},
		{ID: "s-other", Model: ""},
	}
	a.CurrentID = "s-active"
	a.Composer.Panes.Primary.SessionID = "s-active"
	// 模拟单屏或兼容调用方直接设置当前激活会话的 ModelIdx=1。
	a.ModelIdx = 1

	gotActive, ok := ModelForSession(a, nil, "s-active")
	if !ok || gotActive.Id != "magpie/company/b" {
		t.Fatalf("未保存模型的激活会话应尊重当前 ModelIdx=1，got=%+v ok=%v", gotActive, ok)
	}
	gotOther, ok := ModelForSession(a, nil, "s-other")
	if !ok || gotOther.Id != "magpie/company/a" {
		t.Fatalf("未保存模型的非激活会话应回退网关默认模型，不应串用激活面板 ModelIdx，got=%+v ok=%v", gotOther, ok)
	}

	// 切换焦点到 s-other 后，SyncSessionModelAndEffortOnSwitch 必须按确定性默认链重置 ModelIdx=0。
	a.CurrentID = "s-other"
	a.Composer.Panes.Primary.SessionID = "s-other"
	SyncSessionModelAndEffortOnSwitch(a, nil)
	if a.ModelIdx != 0 {
		t.Fatalf("切到未保存模型的 s-other 后 ModelIdx 应重置为网关默认 0，got=%d", a.ModelIdx)
	}
}

func TestChooseModelAndThinkingForChildPaneDoesNotPolluteActivePane(t *testing.T) {
	a := newTestModelApp()
	a.Sessions = []session.Summary{
		{ID: "s-main", Model: "magpie/company/a", ThinkingEffort: string(llm.ThinkingLow)},
		{ID: "s-child", Model: "magpie/company/a", ThinkingEffort: string(llm.ThinkingLow)},
	}
	a.CurrentID = "s-main"
	a.Composer.Panes.Primary.SessionID = "s-main"
	SyncSessionModelAndEffortOnSwitch(a, nil)

	child := pane.NewChatPane("child-1", pane.ModeChild)
	child.SessionID = "s-child"

	ChooseModelForPane(a, nil, child, 1)
	ChooseThinkingEffortForPane(a, nil, child, llm.ThinkingHigh)

	if m, _ := ModelForPane(a, nil, child); m.Id != "magpie/company/b" {
		t.Fatalf("子窗格模型应更新为 company/b，got=%q", m.Id)
	}
	if eff := ThinkingEffortForPane(a, nil, child); eff != llm.ThinkingHigh {
		t.Fatalf("子窗格思考档位应更新为 high，got=%q", eff)
	}
	if m, _ := ModelForPane(a, nil, a.Composer.Panes.Primary); m.Id != "magpie/company/a" {
		t.Fatalf("主窗格模型不应被子窗格修改污染，got=%q", m.Id)
	}
	if eff := ThinkingEffortForPane(a, nil, a.Composer.Panes.Primary); eff != llm.ThinkingLow {
		t.Fatalf("主窗格思考档位不应被子窗格修改污染，got=%q", eff)
	}
	if a.ModelIdx != 0 {
		t.Fatalf("子窗格切模型不应改写主窗口 ModelIdx，got=%d", a.ModelIdx)
	}
}

func TestChooseModelForActiveSessionConnectingTriggersConfirmWhenModelIdxDiffers(t *testing.T) {
	a := newTestModelApp()
	a.Sessions = []session.Summary{{ID: "s1", Model: ""}}
	a.Views = map[string]*state.SessionView{
		"s1": {
			Id:       "s1",
			Cancel:   func() {},
			Messages: []*state.ChatMessage{{Id: 1, Mine: true, Text: "hi"}, {Id: 2, Mine: false}},
		},
	}
	a.CurrentID = "s1"
	a.Composer.Panes.Primary.SessionID = "s1"
	a.ModelIdx = 0

	ChooseModel(a, nil, 1)
	if a.Overlays.Confirms.ModelSwitch == nil || a.Overlays.Confirms.ModelSwitch.SessionID != "s1" {
		t.Fatalf("连接中切换模型应弹出确认框，got=%+v", a.Overlays.Confirms.ModelSwitch)
	}
}

func TestConfirmModelSwitchForInactiveSessionPreservesActiveModelIdx(t *testing.T) {
	a := newTestModelApp()
	a.Sessions = []session.Summary{
		{ID: "s1", Model: "magpie/company/a"},
		{ID: "s2", Model: "magpie/company/a"},
	}
	a.Views = map[string]*state.SessionView{
		"s1": {
			Id:       "s1",
			Cancel:   func() {},
			Messages: []*state.ChatMessage{{Id: 1, Mine: true, Seq: 0, Text: "hi"}},
		},
	}
	a.CurrentID = "s2"
	a.Composer.Panes.Primary.SessionID = "s2"
	a.ModelIdx = 0
	a.Overlays.Confirms.ModelSwitch = &state.ModelSwitchConfirmState{
		SessionID: "s1",
		ModelID:   "magpie/company/b",
		ModelIdx:  1,
	}

	ConfirmModelSwitchAndResend(a, nil)

	if sum1, ok := a.FindSession("s1"); !ok || sum1.Model != "magpie/company/b" {
		t.Fatalf("s1 应切换至 company/b，got=%+v", sum1)
	}
	if a.ModelIdx != 0 {
		t.Fatalf("非激活会话确认切模型不应覆盖激活会话 ModelIdx，got=%d want=0", a.ModelIdx)
	}
}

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

	a := newTestModelApp()
	a.RT = rt
	a.CurrentID = s1.ID
	a.Composer.Panes.Primary.SessionID = s1.ID
	a.Sessions = []session.Summary{s1}

	// 连续快切 A -> B -> A -> B 与 low -> high，经 DBWriter 串行队列后磁盘最终结果必须严格为 B / high。
	for i := 0; i < 16; i++ {
		ChooseModel(a, nil, 0)
		ChooseThinkingEffortForCurrent(a, nil, llm.ThinkingLow)
		ChooseModel(a, nil, 1)
		ChooseThinkingEffortForCurrent(a, nil, llm.ThinkingHigh)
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

	a := newTestModelApp()
	a.Models = []state.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		{Id: "eng-codex/gpt-5.4", AgentID: "eng-codex", PluginID: "com.plumeai.codex", ProviderID: "eng-codex", ModelID: "gpt-5.4", Name: "Codex 5.4"},
	}
	a.RT = rt
	a.CurrentID = s1.ID
	a.Composer.Panes.Primary.SessionID = s1.ID
	a.Sessions = []session.Summary{s1}

	// 1. 切换到外部引擎模型 -> 同步写入持久化 HarnessID=eng-codex。
	ChooseModel(a, nil, 1)
	rt.FlushDB()
	gotExt, err := store.Get(ctx, s1.ID)
	if err != nil || gotExt.Model != "eng-codex/gpt-5.4" || gotExt.HarnessID != "eng-codex" {
		t.Fatalf("切换到外部引擎应同步持久化 HarnessID=eng-codex，got=%+v err=%v", gotExt, err)
	}

	// 2. 仅切换思考档位 -> 不应清空已持久化的 HarnessID。
	ChooseThinkingEffortForCurrent(a, nil, llm.ThinkingHigh)
	rt.FlushDB()
	gotEffort, err := store.Get(ctx, s1.ID)
	if err != nil || gotEffort.HarnessID != "eng-codex" || gotEffort.ThinkingEffort != string(llm.ThinkingHigh) {
		t.Fatalf("仅改思考档位不应清除 HarnessID，got=%+v err=%v", gotEffort, err)
	}

	// 3. 切回直连模型 -> 同步清空持久化 HarnessID。
	ChooseModel(a, nil, 0)
	rt.FlushDB()
	gotDirect, err := store.Get(ctx, s1.ID)
	if err != nil || gotDirect.Model != "openai/gpt-5" || gotDirect.HarnessID != "" {
		t.Fatalf("切回直连模型应同步清空 HarnessID，got=%+v err=%v", gotDirect, err)
	}
}
