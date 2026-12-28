// collab_transfer_test.go 验证并发转交与重启后子会话的历史加载。
package turnctl

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestConcurrentTransferConsumesQueueItemOnce(t *testing.T) {
	ctx := context.Background()
	runner := newMockEngineRunner()
	var childRunCnt atomic.Int32
	runner.onRun = func(context.Context, string, pluginapi.EngineTurnRequest, func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		childRunCnt.Add(1)
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}
	tc, _, a, st, updates, engModel := newEngineTestHarness(t, runner)
	a.AgentRuntime.Workflow.FileChanges = a.RT.Data.FileChanges
	create := func(parent, owner string) session.Summary {
		item, err := st.CreateWithOptions(ctx, session.CreateOptions{Model: engModel.Id, HarnessID: engModel.EngineMeta().HarnessID(), ParentID: parent, Owner: owner})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	parentSum := create("", "")
	childSum := create(parentSum.ID, "plume.side-chat")
	q1, err := st.Enqueue(ctx, parentSum.ID, session.QueueItem{ID: "review-transfer", Text: "单次转交"})
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{parentSum, childSum})
	a.Views[parentSum.ID] = &state.SessionView{Id: parentSum.ID, Queue: []session.QueueItem{q1}}
	// 两个请求同时排入 UI，待首次转交完成删库后再执行迟到的第二个请求。
	replies := make(chan error, 2)
	startRequest := func() func() {
		go func() { replies <- tc.TransferCollabQueueItem(ctx, parentSum.ID, childSum.ID, q1.ID) }()
		select {
		case fn := <-updates:
			return fn
		case <-time.After(3 * time.Second):
			t.Fatal("等待 UI 回调超时")
			return nil
		}
	}
	first := startRequest()
	second := startRequest()
	first()
	select {
	case err := <-replies:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("首次转交未完成")
	}
	waitCond(t, updates, "首次发轮结束", func() bool {
		return childRunCnt.Load() == 1 && a.Views[childSum.ID].Cancel == nil
	})
	second()
	select {
	case err := <-replies:
		if err == nil {
			t.Fatal("过期的重复请求不能被再次受理")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("第二次转交未完成")
	}
	waitCond(t, updates, "再次发轮结束", func() bool { return a.Views[childSum.ID].Cancel == nil })
	if childRunCnt.Load() != 1 {
		t.Fatalf("同一条父队列消息到达子会话引擎 %d 次", childRunCnt.Load())
	}
}

func TestHydrationGuardForPersistedSideChatSendAndTransfer(t *testing.T) {
	ctx := context.Background()
	runner := newMockEngineRunner()
	runner.onRun = func(context.Context, string, pluginapi.EngineTurnRequest, func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}
	tc, _, a, st, updates, engModel := newEngineTestHarness(t, runner)
	a.AgentRuntime.Workflow.FileChanges = a.RT.Data.FileChanges

	parentSum, err := st.CreateWithOptions(ctx, session.CreateOptions{Model: engModel.Id, HarnessID: engModel.EngineMeta().HarnessID()})
	if err != nil {
		t.Fatal(err)
	}
	childSum, err := st.CreateWithOptions(ctx, session.CreateOptions{
		Model: engModel.Id, HarnessID: engModel.EngineMeta().HarnessID(),
		ParentID: parentSum.ID, Owner: "plume.side-chat",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, childSum.ID, llm.Message{
		Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "重启前历史提问"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, childSum.ID, llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "重启前历史回答"}},
	}); err != nil {
		t.Fatal(err)
	}
	reloadedChild, err := st.Get(ctx, childSum.ID)
	if err != nil || reloadedChild.MessageCount < 2 {
		t.Fatalf("expected persisted child history count >= 2: sum=%+v err=%v", reloadedChild, err)
	}

	// 1. P1-2: 模拟重启后未挂载视图时直接 SendToSession，必须拒占空壳并触发 ShowSession 水合。
	a.ReplaceSessionList([]session.Summary{parentSum, reloadedChild})
	delete(a.Views, childSum.ID)
	if _, err := tc.SendToSession(childSum.ID, "直投消息", commands.DeliveryFollowUp); err == nil {
		t.Fatal("SendToSession on unhydrated persisted session must not squat empty shell view")
	}
	waitCond(t, updates, "ShowSession 水合完成", func() bool {
		v := a.Views[childSum.ID]
		return v != nil && !v.Loading && len(v.Messages) == 2
	})

	// 2. P1-2: 再次模拟未挂载视图，经 TransferCollabQueueItem 转交父队列消息，必须自动先水合历史再追加新消息。
	delete(a.Views, childSum.ID)
	q1, err := st.Enqueue(ctx, parentSum.ID, session.QueueItem{ID: "q-hydrate-1", Text: "转交新消息"})
	if err != nil {
		t.Fatal(err)
	}
	a.Views[parentSum.ID] = &state.SessionView{Id: parentSum.ID, Queue: []session.QueueItem{q1}}

	done := make(chan error, 1)
	go func() {
		done <- tc.TransferCollabQueueItem(ctx, parentSum.ID, childSum.ID, q1.ID)
	}()
	deadline := time.After(5 * time.Second)
	for done != nil {
		select {
		case u := <-updates:
			u()
		case tErr := <-done:
			if tErr != nil {
				t.Fatalf("TransferCollabQueueItem after hydration failed: %v", tErr)
			}
			done = nil
		case <-deadline:
			t.Fatal("TransferCollabQueueItem timed out")
		}
	}
	waitCond(t, updates, "转交后子会话历史与新消息有序收敛", func() bool {
		v := a.Views[childSum.ID]
		return v != nil && !v.Loading && v.Cancel == nil && len(v.Messages) >= 3
	})
	msgs := a.Views[childSum.ID].Messages
	if msgs[0].Text != "重启前历史提问" || msgs[1].Text != "重启前历史回答" || msgs[2].Text != "转交新消息" {
		t.Fatalf("hydrated messages order corrupted: got [%q, %q, %q]", msgs[0].Text, msgs[1].Text, msgs[2].Text)
	}
}
