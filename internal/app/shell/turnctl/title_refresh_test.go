// title_refresh_test.go 验证回合空闲后过期标题自动刷新、前台可撤销轻提示、后台纯静默与防竞态写入。
package turnctl

import (
	"context"
	"testing"
	"time"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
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

func TestStartTitleRefreshAsyncAppliesForegroundAndSupportsUndo(t *testing.T) {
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

	// 轮询排空异步回调与数据库写队列，确认自动刷新已直接落盘并同步到内存。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		a.RT.FlushDB()
		drainUpdates(updates)
		if cur, ok := a.FindSession(sum.ID); ok && cur.Title == "重构缓存淘汰与监控面板" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	cur, ok := a.FindSession(sum.ID)
	if !ok {
		t.Fatal("session missing")
	}
	if cur.Title != "重构缓存淘汰与监控面板" || cur.TitleEdited {
		t.Fatalf("expected auto-refreshed title without TitleEdited, got %+v", cur)
	}
	if cur.TitleRefresh == nil || cur.TitleRefresh.TitleTurn != 3 {
		t.Fatalf("expected TitleTurn=3 after auto refresh, got %+v", cur.TitleRefresh)
	}
	reloaded, err := store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Title != "重构缓存淘汰与监控面板" || reloaded.TitleRefresh == nil || reloaded.TitleRefresh.TitleTurn != 3 {
		t.Fatalf("expected refreshed title persisted in SQLite, got %+v", reloaded)
	}

	// 前台可见会话应入队一条带「撤销」动作的轻提示。
	if len(a.PendingToasts) != 1 {
		t.Fatalf("expected 1 undo toast for foreground session, got %d: %+v", len(a.PendingToasts), a.PendingToasts)
	}
	toast := a.PendingToasts[0]
	if toast.ID != "title-refresh-"+sum.ID || toast.Action != locales.TitleRefreshUndoAction() || toast.OnAction == nil {
		t.Fatalf("unexpected undo toast: %+v", toast)
	}

	// 点击撤销应恢复原名并永久关闭本会话后续自动换题。
	toast.OnAction()
	a.RT.FlushDB()
	drainUpdates(updates)

	reverted, ok := a.FindSession(sum.ID)
	if !ok {
		t.Fatal("session missing after undo")
	}
	if reverted.Title != "排查登录报错" || reverted.TitleEdited {
		t.Fatalf("expected title reverted to original, got %+v", reverted)
	}
	if reverted.TitleRefresh == nil || !reverted.TitleRefresh.Disabled {
		t.Fatalf("expected session disabled after undo, got %+v", reverted.TitleRefresh)
	}
	reloadedAfterUndo, err := store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedAfterUndo.Title != "排查登录报错" || reloadedAfterUndo.TitleRefresh == nil || !reloadedAfterUndo.TitleRefresh.Disabled {
		t.Fatalf("expected undo persisted in SQLite, got %+v", reloadedAfterUndo)
	}
}

func TestStartTitleRefreshAsyncSilentInBackgroundSession(t *testing.T) {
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
	// 切去其他会话，使目标会话处于后台不可见状态。
	a.CurrentID = "other-session"
	view := &state.SessionView{
		Id:       sum.ID,
		Messages: buildCompletedTurns(3, "把缓存淘汰策略重构一下", "好的，已开始重构。"),
	}
	a.Views[sum.ID] = view

	target := titleRefreshTarget{
		apiModel: fixedRefreshTitleModel{title: "重构缓存淘汰策略"},
		provider: "native",
		modelID:  "mini",
	}
	tc.startTitleRefreshAsync(view, sum.ID, "排查登录报错", "User: 重构缓存淘汰策略\nAssistant: 已开始重构。", 1, 3, time.Now().UnixMilli(), target, a.RT.DispatchFn())
	a.RT.WaitTurns()
	drainUpdates(updates)
	a.RT.FlushDB()
	drainUpdates(updates)

	cur, ok := a.FindSession(sum.ID)
	if !ok || cur.Title != "重构缓存淘汰策略" {
		t.Fatalf("expected background session title silently updated, got %+v", cur)
	}
	if len(a.PendingToasts) != 0 {
		t.Fatalf("expected zero toasts for background session, got %+v", a.PendingToasts)
	}
}

func TestStartTitleRefreshAsyncSkipsSimilarSupersededAndManualRename(t *testing.T) {
	t.Run("similar_title_not_applied", func(t *testing.T) {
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
		a.CurrentID = sum.ID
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

		if cur, _ := a.FindSession(sum.ID); cur.Title != "排查用户登录报错" {
			t.Fatalf("expected similar title suppressed, got %q", cur.Title)
		}
		if len(a.PendingToasts) != 0 {
			t.Fatalf("expected zero toasts when skipped, got %+v", a.PendingToasts)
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
		a.CurrentID = sum.ID
		view := &state.SessionView{
			Id:       sum.ID,
			Messages: buildCompletedTurns(3, "重构缓存淘汰策略", "好的，准备重构。"),
		}
		a.Views[sum.ID] = view

		// 在回调回主线程前模拟新一轮已经开始（view.Cancel 非空），应丢弃过期刷新。
		view.Cancel = func() {}
		tc.applyRefreshedTitleOnUI(view, sum.ID, "排查登录报错", "重构缓存淘汰策略", 3)
		a.RT.FlushDB()
		drainUpdates(updates)

		reloaded, err := store.Get(ctx, sum.ID)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.Title != "排查登录报错" {
			t.Fatalf("expected superseded refresh discarded while running, got %q", reloaded.Title)
		}
		if len(a.PendingToasts) != 0 {
			t.Fatalf("expected zero toasts for superseded refresh, got %+v", a.PendingToasts)
		}
	})

	t.Run("undo_does_not_overwrite_manual_rename", func(t *testing.T) {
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
		sum, ok, err := store.ApplyRefreshedTitle(ctx, sum.ID, "排查登录报错", "重构权限模块", 3)
		if err != nil || !ok {
			t.Fatalf("ApplyRefreshedTitle failed: ok=%v err=%v", ok, err)
		}
		sum, err = store.Rename(ctx, sum.ID, "手工定稿名")
		if err != nil {
			t.Fatal(err)
		}
		a.ReplaceSessionList([]session.Summary{sum})

		tc.UndoRefreshedTitle(sum.ID, "重构权限模块", "排查登录报错")
		a.RT.FlushDB()
		drainUpdates(updates)

		reloaded, err := store.Get(ctx, sum.ID)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.Title != "手工定稿名" || !reloaded.TitleEdited {
			t.Fatalf("expected manual rename preserved against late undo, got %+v", reloaded)
		}
	})
}

type blockingRefreshTitleModel struct {
	title   string
	entered chan struct{}
	release chan struct{}
}

func (m *blockingRefreshTitleModel) Stream(ctx context.Context, _ []llm.Message, _ func(string)) (llm.Message, error) {
	if m.entered != nil {
		select {
		case m.entered <- struct{}{}:
		default:
		}
	}
	select {
	case <-m.release:
	case <-ctx.Done():
		return llm.Message{}, ctx.Err()
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: m.title}},
		StopReason: llm.StopDone,
	}, nil
}

func TestTitleRefreshManualRenameNoSpuriousToastAndCancelTokenConcurrency(t *testing.T) {
	t.Run("manual_rename_in_flight_no_spurious_toast", func(t *testing.T) {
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
		a.CurrentID = sum.ID
		view := &state.SessionView{
			Id:       sum.ID,
			Messages: buildCompletedTurns(3, "重构缓存淘汰策略", "好的，准备重构。"),
		}
		a.Views[sum.ID] = view

		// 提交写库后但在主线程落 UI 前，用户已在内存手工改名（TitleEdited=true）：
		// patchRefreshedTitleOnUI 必须返回 false，不得覆盖手工名，不得弹虚假撤销 Toast。
		tc.applyRefreshedTitleOnUI(view, sum.ID, "排查登录报错", "重构缓存淘汰策略", 3)
		a.PatchSessionSummary(sum.ID, func(s *session.Summary) {
			s.Title = "用户手工定稿名"
			s.TitleEdited = true
		})
		a.RT.FlushDB()
		drainUpdates(updates)

		cur, _ := a.FindSession(sum.ID)
		if cur.Title != "用户手工定稿名" || !cur.TitleEdited {
			t.Fatalf("expected manual title preserved on UI, got %+v", cur)
		}
		if len(a.PendingToasts) != 0 {
			t.Fatalf("manual rename in flight must not enqueue spurious undo toast, got %+v", a.PendingToasts)
		}
	})

	t.Run("stale_cancel_does_not_clear_newer_title_cancel", func(t *testing.T) {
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
		a.CurrentID = sum.ID
		view := &state.SessionView{
			Id:       sum.ID,
			Messages: buildCompletedTurns(3, "重构缓存淘汰策略", "好的，准备重构。"),
		}
		a.Views[sum.ID] = view

		m1 := &blockingRefreshTitleModel{title: "旧标题提案", entered: make(chan struct{}, 1), release: make(chan struct{})}
		tc.startTitleRefreshAsync(view, sum.ID, "排查登录报错", "User: 重构缓存淘汰策略", 1, 3, time.Now().UnixMilli(), titleRefreshTarget{
			apiModel: m1, provider: "native", modelID: "mini",
		}, a.RT.DispatchFn())
		<-m1.entered

		// 取消旧刷新并立即启动新刷新，待旧刷新退场回调到达主线程后不得误清新刷新的 view.TitleCancel。
		oldCancel := view.TitleCancel
		view.TitleCancel = nil
		m2 := &blockingRefreshTitleModel{title: "重构缓存淘汰与观测大盘", entered: make(chan struct{}, 1), release: make(chan struct{})}
		tc.startTitleRefreshAsync(view, sum.ID, "排查登录报错", "User: 重构缓存淘汰策略", 2, 3, time.Now().UnixMilli(), titleRefreshTarget{
			apiModel: m2, provider: "native", modelID: "mini",
		}, a.RT.DispatchFn())
		<-m2.entered
		oldCancel()

		// 等旧刷新退场并排空主线程队列：此时新刷新仍在运行，view.TitleCancel 必须仍非 nil。
		deadline := time.Now().Add(2 * time.Second)
		for len(updates) == 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		drainUpdates(updates)
		if view.TitleCancel == nil {
			t.Fatal("stale title refresh cleanup must not clobber newer view.TitleCancel")
		}

		// 放行新刷新并等其完整收敛：标题更新且 view.TitleCancel 正常清零。
		close(m2.release)
		a.RT.WaitTurns()
		drainUpdates(updates)
		a.RT.FlushDB()
		drainUpdates(updates)
		if view.TitleCancel != nil {
			t.Fatal("active title refresh completion must clear view.TitleCancel")
		}
		if cur, _ := a.FindSession(sum.ID); cur.Title != "重构缓存淘汰与观测大盘" {
			t.Fatalf("expected newer title refresh applied, got %+v", cur)
		}
	})

	t.Run("closed_runtime_tryspawn_clears_title_cancel", func(t *testing.T) {
		tc, _, a, store, _, _ := newEngineTestHarness(t, newMockEngineRunner())
		ctx := context.Background()
		sum, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		a.ReplaceSessionList([]session.Summary{sum})
		view := &state.SessionView{Id: sum.ID}
		a.Views[sum.ID] = view

		a.RT.Close(time.Second, nil, nil)
		tc.startTitleRefreshAsync(view, sum.ID, "排查登录报错", "User: 重构缓存", 1, 3, time.Now().UnixMilli(), titleRefreshTarget{
			apiModel: fixedRefreshTitleModel{title: "不应执行"}, provider: "native", modelID: "mini",
		}, a.RT.DispatchFn())
		if view.TitleCancel != nil {
			t.Fatal("when Runtime.TrySpawn returns false, view.TitleCancel must be cleared immediately")
		}
	})

	t.Run("auto_title_install_cancels_prior_and_preserves_newer_cancel", func(t *testing.T) {
		tc, _, a, store, updates, _ := newEngineTestHarness(t, newMockEngineRunner())
		ctx := context.Background()
		sum, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		a.ReplaceSessionList([]session.Summary{sum})
		view := &state.SessionView{Id: sum.ID}
		a.Views[sum.ID] = view

		priorCanceled := false
		view.TitleCancel = func() { priorCanceled = true }

		m1 := &blockingRefreshTitleModel{title: "首轮标题", entered: make(chan struct{}, 1), release: make(chan struct{})}
		tc.StartAutoTitleAsync(view, nil, m1, sum.ID, "请帮我排查用户登录态刷新报错并定位具体根因", "native", "mini", nil, a.RT.DispatchFn())
		drainUpdates(updates)
		if !priorCanceled {
			t.Fatal("StartAutoTitleAsync 安装新 TitleCancel 前必须先取消旧句柄")
		}
		select {
		case <-m1.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for StartAutoTitleAsync model invocation")
		}

		// 在旧首轮标题仍在途时，覆盖为新一代 TitleCancel（模拟后续标题刷新接管）。
		newerCanceled := false
		tc.installTitleCancelOnUI(view, sum.ID, func() { newerCanceled = true })
		close(m1.release)
		a.RT.WaitTurns()
		drainUpdates(updates)

		if view.TitleCancel == nil {
			t.Fatal("旧 StartAutoTitleAsync 结束回调不得误清空新一代 view.TitleCancel")
		}
		if newerCanceled {
			t.Fatal("新一代 TitleCancel 不应被旧任务误取消")
		}
	})
}
