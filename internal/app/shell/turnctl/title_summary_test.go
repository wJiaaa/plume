// title_summary_test.go 验证自动标题晚到回包与较新会话选择、手动标题的交错收敛。
package turnctl

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type summaryTitleModel struct{}

func (summaryTitleModel) Stream(context.Context, []llm.Message, func(string)) (llm.Message, error) {
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "会话模型切换排查"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestLateAutoTitlePreservesNewerSessionFields(t *testing.T) {
	for _, source := range []string{"api", "engine"} {
		for _, manual := range []bool{false, true} {
			name := source + "/generated_title"
			if manual {
				name = source + "/manual_title"
			}
			t.Run(name, func(t *testing.T) {
				tc, sc, a, store, updates, external := newEngineTestHarness(t, newMockEngineRunner())
				ctx := context.Background()
				original, err := store.CreateWithOptions(ctx, session.CreateOptions{Model: "native/initial", ThinkingEffort: "low"})
				if err != nil {
					t.Fatal(err)
				}
				a.Models = []state.ComposerModel{{Id: original.Model}, external}
				a.Sessions = []session.Summary{original}
				a.CurrentID = original.ID
				a.EnsurePanes().Primary.SessionID = original.ID
				view := &state.SessionView{Id: original.ID}
				a.Views[original.ID] = view
				lateTitle := deferredTitleUpdate(t, source, tc, store, view)

				// 标题摘要已经读到旧模型，先完成用户后续选择，再放行该标题回包。
				host := &modelmenu.Host{SaveSelection: sc.SaveSelection}
				modelmenu.ChooseModel(a, host, 1)
				modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
				a.RT.FlushDB()
				drainUpdates(updates)
				if _, err := store.SetPinned(ctx, original.ID, true); err != nil {
					t.Fatal(err)
				}
				if _, err := store.SetUnread(ctx, original.ID, true); err != nil {
					t.Fatal(err)
				}
				a.Sessions[0].Pinned, a.Sessions[0].Unread = true, true
				if manual {
					renamed, err := store.Rename(ctx, original.ID, "用户后来确定的标题")
					if err != nil {
						t.Fatal(err)
					}
					a.Sessions[0].Title, a.Sessions[0].TitleEdited = renamed.Title, renamed.TitleEdited
				}
				want, err := store.Get(ctx, original.ID)
				if err != nil {
					t.Fatal(err)
				}
				if want.Model != external.Id || want.HarnessID != external.AgentID || want.ThinkingEffort != "high" {
					t.Fatalf("后续模型选择未落盘: %+v", want)
				}

				lateTitle()
				if got := a.Sessions[0]; !reflect.DeepEqual(got, want) {
					t.Fatalf("晚到标题覆盖了较新会话字段: got=%+v want=%+v", got, want)
				}
				if a.ModelIdx != 1 || a.ThinkingEffortForSession(original.ID) != llm.ThinkingHigh {
					t.Fatal("晚到标题改变了输入框的模型或思考档位")
				}
			})
		}
	}
}

func deferredTitleUpdate(t *testing.T, source string, tc *Controller, store *session.Store, view *state.SessionView) func() {
	t.Helper()
	callbacks := make(chan func(), 2)
	update := func(fn func()) { callbacks <- fn }
	if source == "engine" {
		_, applied, err := tc.ApplyEngineSessionTitle(context.Background(), store, view, view.Id, "会话模型切换排查", update)
		if err != nil || !applied {
			t.Fatalf("生成外部引擎标题失败: applied=%v err=%v", applied, err)
		}
	} else {
		tc.StartAutoTitleAsync(view, nil, summaryTitleModel{}, view.Id, "请排查切换模型时自动标题回包覆盖较新选择的问题", "native", "title", nil, update)
		// 首个回调只登记标题取消函数，第二个回调才应用持久化摘要。
		(<-callbacks)()
	}
	select {
	case callback := <-callbacks:
		return callback
	case <-time.After(5 * time.Second):
		t.Fatal("等待自动标题回包超时")
		return nil
	}
}

func waitReadyWithUpdates(t *testing.T, updates chan func(), ready <-chan struct{}, desc string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case fn := <-updates:
			fn()
		case <-ready:
			drainUpdates(updates)
			return
		case <-deadline:
			t.Fatalf("等待超时: %s", desc)
		}
	}
}

func TestInitialSessionTitleAppearsBeforeTurnCompletes(t *testing.T) {
	streamStarted := make(chan struct{})
	releaseTurn := make(chan struct{})
	runner := newMockEngineRunner()
	runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "正在排查中…"})
		close(streamStarted)
		<-releaseTurn
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}

	tc, _, a, _, updates, engModel := newEngineTestHarness(t, runner)
	tc.BindSessionSync()
	var popoutRefreshes, trayRefreshes int
	tc.NotifyPopoutWindows = func() { popoutRefreshes++ }
	a.Host.RefreshTray = func() { trayRefreshes++ }

	draft := a.CreateDraftView()
	a.EnsurePanes().Primary.SessionID = ""

	const prompt = "帮我查一下报错"
	if !tc.StartTurn(draft, prompt, nil, false, engModel) {
		t.Fatal("首轮短消息启动失败")
	}

	// 等待流式内容开始输出，但故意不放行本轮结束，验证标题在回答完成前已同步到界面摘要。
	waitReadyWithUpdates(t, updates, streamStarted, "流式回复开始输出")

	sid := draft.Id
	if sid == "" {
		close(releaseTurn)
		t.Fatal("草稿会话尚未转正为正式会话 ID")
	}
	waitCond(t, updates, "回答未完成前初始标题同步到主线程", func() bool {
		cur, ok := a.FindSession(sid)
		return ok && cur.Title == prompt
	})

	cur, _ := a.FindSession(sid)
	if cur.TitleEdited {
		close(releaseTurn)
		t.Fatal("首条消息推导的初始标题不应置位 TitleEdited")
	}
	if a.Signals.Signal(kit.DomainSidebar).Peek() == 0 || a.Signals.Signal(kit.DomainChat).Peek() == 0 {
		close(releaseTurn)
		t.Fatal("初始标题同步后应通知侧栏与对话顶栏信号")
	}
	if popoutRefreshes == 0 || trayRefreshes == 0 {
		close(releaseTurn)
		t.Fatalf("初始标题就绪后应同步刷新弹出窗与托盘：popout=%d tray=%d", popoutRefreshes, trayRefreshes)
	}

	close(releaseTurn)
	waitCond(t, updates, "本轮回复收尾完成", func() bool {
		return draft.Cancel == nil
	})
	if curAfter, _ := a.FindSession(sid); curAfter.Title != prompt {
		t.Fatalf("收尾后标题异常变化：got=%q want=%q", curAfter.Title, prompt)
	}
}

type blockingDirectModel struct {
	started chan struct{}
	release chan struct{}
}

func (m blockingDirectModel) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	onText("正在分析")
	close(m.started)
	<-m.release
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "正在分析并给出结论"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestInitialSessionTitleInExistingEmptySessionAndSmartUpgrade(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	tc, _, a, store, updates, _ := newEngineTestHarness(t, newMockEngineRunner())
	tc.BindSessionSync()

	nativeModel := state.ComposerModel{
		Id: "native/chat", ProviderID: "native", ModelID: "chat", Name: "Native Chat",
	}
	a.Models = []state.ComposerModel{nativeModel}
	a.NewProviderModel = func(state.ComposerModel) agent.Model {
		return blockingDirectModel{started: started, release: release}
	}
	var popoutRefreshes, trayRefreshes int
	tc.NotifyPopoutWindows = func() { popoutRefreshes++ }
	a.Host.RefreshTray = func() { trayRefreshes++ }

	emptySess, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions = []session.Summary{emptySess}
	a.CurrentID = emptySess.ID
	a.EnsurePanes().Primary.SessionID = emptySess.ID
	view := &state.SessionView{Id: emptySess.ID}
	a.Views[emptySess.ID] = view

	const prompt = "检查状态同步"
	if !tc.StartTurn(view, prompt, nil, false, nativeModel) {
		t.Fatal("已有空会话首轮启动失败")
	}

	waitReadyWithUpdates(t, updates, started, "内置模型开始流式输出")
	waitCond(t, updates, "已有空会话回答未完成前同步初始标题", func() bool {
		cur, ok := a.FindSession(emptySess.ID)
		return ok && cur.Title == prompt
	})
	if popoutRefreshes == 0 || trayRefreshes == 0 {
		close(release)
		t.Fatalf("初始标题同步应触发弹出窗与托盘刷新：popout=%d tray=%d", popoutRefreshes, trayRefreshes)
	}

	// 智能标题随后到达时，应可平滑覆盖初始截取标题。
	lateSmart := deferredTitleUpdate(t, "api", tc, store, view)
	lateSmart()
	if cur, _ := a.FindSession(emptySess.ID); cur.Title != "会话模型切换排查" {
		close(release)
		t.Fatalf("智能标题未能覆盖初始截取标题：got=%q", cur.Title)
	}

	close(release)
	waitCond(t, updates, "内置模型本轮收尾完成", func() bool {
		return view.Cancel == nil
	})
	if curAfter, _ := a.FindSession(emptySess.ID); curAfter.Title != "会话模型切换排查" {
		t.Fatalf("收尾重载后智能标题不应被回退：got=%q", curAfter.Title)
	}
}
