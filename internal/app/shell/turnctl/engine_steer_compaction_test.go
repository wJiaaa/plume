package turnctl

import (
	"context"
	"encoding/json"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"sync"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestPluginEngineLiveSteerPersistsAndRendersBubble(t *testing.T) {
	t.Run("pre_first_token_steer_inserts_before_streaming_reply_and_persists", func(t *testing.T) {
		runner := newMockEngineRunner()
		started := make(chan struct{})
		release := make(chan struct{})
		runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			close(started)
			<-release
			return pluginapi.EngineTurnResult{StopReason: "done", Text: "已融合插话完成"}, nil
		}
		runner.onSteer = func(_ context.Context, _ string, _ pluginapi.EngineTurnSteerRequest) (bool, string, error) {
			return true, "accepted", nil
		}

		tc, sc, a, st, updates, engModel := newEngineTestHarness(t, runner)
		ctx := context.Background()
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		view := &state.SessionView{Id: sum.ID}
		a.Views[sum.ID] = view

		tc.StartTurn(view, "实现功能 A", nil, false, engModel)
		<-started

		tc.EnqueueSteeredToView(view, "顺便补上边界测试", nil)
		waitCond(t, updates, "受理插话后出队且气泡入流", func() bool {
			return len(view.Queue) == 0 && len(view.Messages) >= 3
		})

		if len(view.Messages) != 3 {
			close(release)
			t.Fatalf("期望 [user0, steeredUser, streamingReply] 共 3 条消息，got=%d", len(view.Messages))
		}
		steeredMsg := view.Messages[1]
		if !steeredMsg.Mine || !steeredMsg.Steered || !steeredMsg.Done || steeredMsg.Text != "顺便补上边界测试" || steeredMsg.Seq < 0 {
			close(release)
			t.Fatalf("插话气泡状态异常: %+v", steeredMsg)
		}
		if view.Messages[2].Mine || view.Messages[2].Done {
			close(release)
			t.Fatalf("插话气泡应插入在流式助手占位气泡之前，末尾消息=%+v", view.Messages[2])
		}

		storedMid, err := st.Messages(ctx, sum.ID)
		if err != nil {
			close(release)
			t.Fatal(err)
		}
		if len(storedMid) != 2 || storedMid[1].Role != llm.RoleUser || !storedMid[1].Steered || storedMid[1].Text() != "顺便补上边界测试" {
			close(release)
			t.Fatalf("SQLite 未持久化插话用户消息: %+v", storedMid)
		}

		close(release)
		waitCond(t, updates, "首轮完成", func() bool {
			return view.Cancel == nil && len(view.Messages) == 3 && view.Messages[2].Done
		})
		drainUpdates(updates)
		if view.Messages[2].Text != "已融合插话完成" {
			t.Fatalf("融合回复应落入插话气泡之后的助手消息: %+v", view.Messages[2])
		}

		delete(a.Views, sum.ID)
		sc.ShowSession(sum.ID)
		waitCond(t, updates, "重开会话回放完成", func() bool {
			v := a.Views[sum.ID]
			return v != nil && !v.Loading
		})
		reloaded := a.Views[sum.ID]
		if len(reloaded.Messages) != 3 || !reloaded.Messages[1].Steered || reloaded.Messages[1].Text != "顺便补上边界测试" || reloaded.Messages[2].Text != "已融合插话完成" {
			t.Fatalf("SQLite 回放与实时视图不一致: %+v", reloaded.Messages)
		}
	})

	t.Run("mid_stream_steer_splits_step_and_orders_after_prior_output", func(t *testing.T) {
		runner := newMockEngineRunner()
		firstTextSent := make(chan struct{})
		releaseAfterSteer := make(chan struct{})
		runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "先完成主逻辑"})
			close(firstTextSent)
			<-releaseAfterSteer
			emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "已同步更新文档"})
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		}
		runner.onSteer = func(_ context.Context, _ string, _ pluginapi.EngineTurnSteerRequest) (bool, string, error) {
			return true, "accepted", nil
		}

		tc, sc, a, st, updates, engModel := newEngineTestHarness(t, runner)
		ctx := context.Background()
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		view := &state.SessionView{Id: sum.ID}
		a.Views[sum.ID] = view
		a.CommitActiveSession(sum.ID)

		tc.StartTurn(view, "开发主逻辑", nil, false, engModel)
		<-firstTextSent
		waitCond(t, updates, "首段正文上屏", func() bool {
			return len(view.Messages) >= 2 && view.Messages[1].Text == "先完成主逻辑"
		})

		tc.EnqueueSteeredToView(view, "别忘了更新文档", nil)
		waitCond(t, updates, "流式中途插话入流并开启下一步", func() bool {
			return len(view.Queue) == 0 && len(view.Messages) >= 4
		})

		if !view.Messages[2].Mine || !view.Messages[2].Steered || view.Messages[2].Text != "别忘了更新文档" {
			close(releaseAfterSteer)
			t.Fatalf("流式中途插话气泡顺序或标记异常: %+v", view.Messages)
		}

		close(releaseAfterSteer)
		waitCond(t, updates, "回合结束", func() bool {
			return view.Cancel == nil && len(view.Messages) == 4 && view.Messages[3].Done
		})
		drainUpdates(updates)

		if view.Messages[1].Text != "先完成主逻辑" || view.Messages[2].Text != "别忘了更新文档" || view.Messages[3].Text != "已同步更新文档" {
			t.Fatalf("实时消息顺序异常: m1=%q m2=%q m3=%q", view.Messages[1].Text, view.Messages[2].Text, view.Messages[3].Text)
		}

		delete(a.Views, sum.ID)
		sc.ShowSession(sum.ID)
		waitCond(t, updates, "SQLite 回放完成", func() bool {
			v := a.Views[sum.ID]
			return v != nil && !v.Loading
		})
		reloaded := a.Views[sum.ID]
		if len(reloaded.Messages) != 4 || reloaded.Messages[1].Text != "先完成主逻辑" || !reloaded.Messages[2].Steered || reloaded.Messages[2].Text != "别忘了更新文档" || reloaded.Messages[3].Text != "已同步更新文档" {
			t.Fatalf("SQLite 回放顺序与内容异常: len=%d msgs=%+v", len(reloaded.Messages), reloaded.Messages)
		}
	})
}

func TestPluginEngineMidTurnCompactionEvent(t *testing.T) {
	t.Run("done_persists_run_and_updates_estimate_and_callback", func(t *testing.T) {
		runner := newMockEngineRunner()
		runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			emit(pluginapi.EngineTurnEvent{Kind: "context_estimate", UsedTokens: 90000, WindowTokens: 200000})
			emit(pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "c1", ToolName: "read", ToolInput: json.RawMessage(`{"path":"a.go"}`)})
			emit(pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "c1", ToolName: "read", ToolOutput: "package a"})
			emit(pluginapi.EngineTurnEvent{Kind: "step_start"})
			emit(pluginapi.EngineTurnEvent{Kind: "compaction", UsedTokens: 18000, WindowTokens: 0, IsError: false})
			emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "压缩后继续完成任务"})
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		}

		tc, _, a, st, updates, engModel := newEngineTestHarness(t, runner)
		ctx := context.Background()
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}

		var (
			mu        sync.Mutex
			runs      []session.CompactionRun
			estimates []session.ContextEstimate
		)
		_, err = tc.runPluginEngineTurn(ctx, st, a.RT.Agent, agent.TurnRequest{
			SessionID: sum.ID,
			Text:      "执行长任务",
		}, engModel, agent.TurnCallbacks{
			OnCompaction: func(run session.CompactionRun) {
				mu.Lock()
				runs = append(runs, run)
				mu.Unlock()
			},
			OnContextEstimate: func(est session.ContextEstimate) {
				mu.Lock()
				estimates = append(estimates, est)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("runPluginEngineTurn 失败: %v", err)
		}
		drainUpdates(updates)

		if len(runs) != 1 {
			t.Fatalf("期望收到 1 次 OnCompaction 回调，got=%+v", runs)
		}
		if runs[0].Via != "engine" || runs[0].Status != "done" || runs[0].Manual || runs[0].Error != "" || runs[0].ID == "" || runs[0].AfterSeq < 0 {
			t.Fatalf("中段压缩 CompactionRun 字段异常: %+v", runs[0])
		}
		if len(estimates) < 2 {
			t.Fatalf("期望收到压缩后的 OnContextEstimate 更新，got=%+v", estimates)
		}
		lastEst := estimates[len(estimates)-1]
		if !lastEst.Compacted || lastEst.Messages != 18000 || lastEst.WindowTokens != 200000 {
			t.Fatalf("压缩后 ContextEstimate 未正确更新或继承 WindowTokens: %+v", lastEst)
		}

		ctxRec, err := st.Context(ctx, sum.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(ctxRec.Runs) != 1 || ctxRec.Runs[0].ID != runs[0].ID || ctxRec.Runs[0].Status != "done" || ctxRec.Runs[0].Via != "engine" {
			t.Fatalf("SQLite 未持久化中段 CompactionRun: %+v", ctxRec.Runs)
		}
		if ctxRec.Estimate == nil || !ctxRec.Estimate.Compacted || ctxRec.Estimate.Messages != 18000 || ctxRec.Estimate.WindowTokens != 200000 {
			t.Fatalf("SQLite 未持久化压缩后的 ContextEstimate: %+v", ctxRec.Estimate)
		}
	})

	t.Run("error_records_failed_compaction_run", func(t *testing.T) {
		runner := newMockEngineRunner()
		runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			emit(pluginapi.EngineTurnEvent{Kind: "compaction", UsedTokens: 80000, WindowTokens: 200000, IsError: true, Text: "context compaction failed"})
			emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "继续执行"})
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		}

		tc, _, a, st, updates, engModel := newEngineTestHarness(t, runner)
		ctx := context.Background()
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}

		var (
			runs      []session.CompactionRun
			estimates []session.ContextEstimate
		)
		_, err = tc.runPluginEngineTurn(ctx, st, a.RT.Agent, agent.TurnRequest{
			SessionID: sum.ID,
			Text:      "触发压缩失败",
		}, engModel, agent.TurnCallbacks{
			OnCompaction:      func(run session.CompactionRun) { runs = append(runs, run) },
			OnContextEstimate: func(est session.ContextEstimate) { estimates = append(estimates, est) },
		})
		if err != nil {
			t.Fatalf("runPluginEngineTurn 失败: %v", err)
		}
		drainUpdates(updates)

		if len(runs) != 1 || runs[0].Status != "failed" || runs[0].Via != "engine" || runs[0].Manual || runs[0].Error != "context compaction failed" {
			t.Fatalf("压缩失败 CompactionRun 字段异常: %+v", runs)
		}
		if len(estimates) != 1 || estimates[0].Compacted || estimates[0].Messages != 80000 {
			t.Fatalf("压缩失败时 Compacted 应为 false: %+v", estimates)
		}
		ctxRec, err := st.Context(ctx, sum.ID)
		if err != nil || len(ctxRec.Runs) != 1 || ctxRec.Runs[0].Status != "failed" || ctxRec.Runs[0].Error != "context compaction failed" {
			t.Fatalf("SQLite 持久化失败压缩记录异常: runs=%+v err=%v", ctxRec.Runs, err)
		}
	})
}

func TestPluginEngineFlushPendingStepsInvokesOnStepSaved(t *testing.T) {
	runner := newMockEngineRunner()
	runner.onRun = func(_ context.Context, _ string, _ pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		emit(pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "bg-1", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"echo hi"}`)})
		// 工具未完成时发正文，使第 0 步进入 pendingSteps。
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "正在运行命令。"})
		// 工具完成后 flushCompletedPendingStepsLocked 落盘第 0 步，必须触发 OnStepSaved(0, seq)。
		emit(pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "bg-1", ToolName: "bash", ToolOutput: "hi"})
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}

	tc, _, a, st, updates, engModel := newEngineTestHarness(t, runner)
	ctx := context.Background()
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	type savedStep struct {
		stepIdx int
		seq     int
	}
	var (
		mu    sync.Mutex
		saved []savedStep
	)
	_, err = tc.runPluginEngineTurn(ctx, st, a.RT.Agent, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "并发工具落盘回调测试",
	}, engModel, agent.TurnCallbacks{
		OnStepSaved: func(stepIdx, replySeq int, _ *llm.Usage) {
			mu.Lock()
			saved = append(saved, savedStep{stepIdx: stepIdx, seq: replySeq})
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("runPluginEngineTurn 失败: %v", err)
	}
	drainUpdates(updates)

	if len(saved) != 2 {
		t.Fatalf("期望第 0 步（pending flush）和第 1 步（finalize）共触发 2 次 OnStepSaved，got=%+v", saved)
	}
	if saved[0].stepIdx != 0 || saved[0].seq < 0 {
		t.Fatalf("第 0 步 pending flush 未触发有效 OnStepSaved: got=%+v", saved[0])
	}
	if saved[1].stepIdx != 1 || saved[1].seq <= saved[0].seq {
		t.Fatalf("第 1 步 finalize 的 OnStepSaved 序号异常: got=%+v", saved)
	}
	_ = time.Second
}
