// title_refresh_test.go 验证回合空闲后过期标题检测的触发门槛、同义过滤与防竞态写入。
package turnctl

import (
	"context"
	"testing"
	"time"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type fixedRefreshTitleModel struct {
	title string
}

func (m fixedRefreshTitleModel) Stream(context.Context, []llm.Message, func(string)) (llm.Message, error) {
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: m.title}},
		StopReason: llm.StopDone,
	}, nil
}

func buildCompletedTurns(n int, userText, replyText string) []*statetranscript.ChatMessage {
	msgs := make([]*statetranscript.ChatMessage, 0, n*2)
	for i := 0; i < n; i++ {
		msgs = append(msgs,
			&statetranscript.ChatMessage{Mine: true, Text: userText},
			&statetranscript.ChatMessage{Mine: false, Text: replyText, Done: true},
		)
	}
	return msgs
}

func TestStartTitleRefreshAsyncOffersWhenTopicShifted(t *testing.T) {
	tc, _, a, store, updates, _ := newEngineTestHarness(t, newMockEngineRunner())
	ctx := context.Background()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sum, ok, err := store.SetAutoTitle(ctx, sum.ID, "排查登录报错")
	if err != nil || !ok {
		t.Fatalf("SetAutoTitle failed: ok=%v err=%v", ok, err)
	}
	a.ReplaceSessionList([]session.Summary{sum})
	a.CurrentID = sum.ID
	view := &state.SessionView{
		Id:       sum.ID,
		Messages: buildCompletedTurns(3, "把缓存淘汰策略和监控大盘重构一下", "好的，我先重构 LRU 缓存淘汰并加上指标面板。"),
	}
	a.Views[sum.ID] = view

	target := titleRefreshTarget{
		apiModel: fixedRefreshTitleModel{title: "重构缓存淘汰与监控面板"},
		provider: "native",
		modelID:  "mini",
	}
	tc.startTitleRefreshAsync(view, sum.ID, "排查登录报错", "User: 重构缓存淘汰策略\nAssistant: 已开始重构。", 1, 3, time.Now().UnixMilli(), target, a.RT.DispatchFn())

	// 轮询排空异步回调与数据库写队列，确认挂起提议写入内存与 SQLite。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		a.RT.FlushDB()
		drainUpdates(updates)
		if cur, ok := a.FindSession(sum.ID); ok && cur.PendingTitleOffer() != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	cur, ok := a.FindSession(sum.ID)
	if !ok {
		t.Fatal("session missing")
	}
	offer := cur.PendingTitleOffer()
	if offer == nil || offer.ProposedTitle != "重构缓存淘汰与监控面板" || offer.Ordinal != 1 {
		t.Fatalf("expected persisted title offer, got %+v", offer)
	}
	reloaded, err := store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PendingTitleOffer() == nil || reloaded.PendingTitleOffer().ProposedTitle != "重构缓存淘汰与监控面板" {
		t.Fatalf("expected title offer persisted in SQLite, got %+v", reloaded.PendingTitleOffer())
	}
}

func TestStartTitleRefreshAsyncSkipsSimilarTitleAndSupersededTurn(t *testing.T) {
	t.Run("similar_title_not_offered", func(t *testing.T) {
		tc, _, a, store, updates, _ := newEngineTestHarness(t, newMockEngineRunner())
		ctx := context.Background()
		sum, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sum, _, err = store.SetAutoTitle(ctx, sum.ID, "排查用户登录报错")
		if err != nil {
			t.Fatal(err)
		}
		a.ReplaceSessionList([]session.Summary{sum})
		view := &state.SessionView{
			Id:       sum.ID,
			Messages: buildCompletedTurns(3, "继续排查用户登录报错", "已经定位到登录令牌校验异常。"),
		}
		a.Views[sum.ID] = view

		target := titleRefreshTarget{
			apiModel: fixedRefreshTitleModel{title: "修复用户登录报错"},
			provider: "native",
			modelID:  "mini",
		}
		tc.startTitleRefreshAsync(view, sum.ID, "排查用户登录报错", "User: 继续排查用户登录报错", 1, 3, time.Now().UnixMilli(), target, a.RT.DispatchFn())
		a.RT.WaitTurns()
		drainUpdates(updates)
		a.RT.FlushDB()
		drainUpdates(updates)

		if cur, _ := a.FindSession(sum.ID); cur.PendingTitleOffer() != nil {
			t.Fatalf("expected similar title suppressed, got %+v", cur.PendingTitleOffer())
		}
	})

	t.Run("superseded_when_user_starts_next_turn", func(t *testing.T) {
		tc, _, a, store, updates, _ := newEngineTestHarness(t, newMockEngineRunner())
		ctx := context.Background()
		sum, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sum, _, err = store.SetAutoTitle(ctx, sum.ID, "排查登录报错")
		if err != nil {
			t.Fatal(err)
		}
		a.ReplaceSessionList([]session.Summary{sum})
		view := &state.SessionView{
			Id:       sum.ID,
			Messages: buildCompletedTurns(3, "重构缓存淘汰策略", "好的，准备重构。"),
		}
		a.Views[sum.ID] = view

		// 在回调回主线程前模拟新一轮已经开始（view.Cancel 非空），应丢弃过期提议。
		view.Cancel = func() {}
		tc.commitTitleOfferOnUI(view, sum.ID, "排查登录报错", 3, session.TitleOffer{
			Ordinal: 1, ProposedTitle: "重构缓存淘汰策略", TitleAtOffer: "排查登录报错", At: time.Now().UnixMilli(),
		})
		a.RT.FlushDB()
		drainUpdates(updates)

		reloaded, err := store.Get(ctx, sum.ID)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.PendingTitleOffer() != nil {
			t.Fatalf("expected superseded offer discarded while running, got %+v", reloaded.PendingTitleOffer())
		}
	})
}
