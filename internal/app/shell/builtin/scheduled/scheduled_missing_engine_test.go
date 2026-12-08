// scheduled_missing_engine_test.go 回归验证外部引擎插件卸载/缺失时定时任务明确报错，严禁后台静默偷换收费模型。
package scheduled

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/scheduled"
)

func TestScheduledTaskRefusesSilentFallbackWhenBoundExternalEngineRemoved(t *testing.T) {
	ctx := context.Background()

	t.Run("last_session_external_harness_removed", func(t *testing.T) {
		h := newUIHarness(t)
		var started atomic.Int32
		h.plugin.shellHost.StartTurn = func(_ *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
			started.Add(1)
		}

		// 1. 首次运行绑定外部引擎 codex，成功并持久化 HarnessID。
		h.app.Models = []state.ComposerModel{
			{Id: "codex/gpt-5.4", AgentID: "codex", ProviderID: "codex", ModelID: "gpt-5.4"},
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0
		h.app.Prefs.Model = ""

		task, err := h.plugin.Store().Create(domain.Task{
			Name:            "Codex Daily Audit",
			Prompt:          "audit repo",
			ProjectID:       "proj-alpha",
			CWD:             h.alphaDir,
			Kind:            domain.ScheduleInterval,
			IntervalMinutes: 30,
			Enabled:         true,
		})
		if err != nil {
			t.Fatal(err)
		}
		ran1, err := h.plugin.RunNow(ctx, task.ID)
		if err != nil || ran1.LastSessionID == "" || started.Load() != 1 {
			t.Fatalf("first codex run should succeed: task=%+v err=%v started=%d", ran1, err, started.Load())
		}
		firstSess, err := h.store.Get(ctx, ran1.LastSessionID)
		if err != nil {
			t.Fatal(err)
		}
		if firstSess.HarnessID != "codex" {
			t.Fatalf("expected HarnessID=codex persisted on scheduled session, got %+v", firstSess)
		}
		// 结束首轮状态以便触发下一次运行。
		_, _, _ = h.plugin.Store().RecordTurnFinished(ran1.LastSessionID, false, "", h.clock.Now())

		// 2. 卸载 codex 插件，候选模型仅剩收费直连模型 openai/gpt-5。
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0

		ran2, runErr := h.plugin.RunNow(ctx, task.ID)
		if runErr == nil {
			t.Fatalf("expected RunNow to fail when bound codex engine removed, got task=%+v", ran2)
		}
		if !strings.Contains(runErr.Error(), "codex") {
			t.Fatalf("expected error to mention missing codex engine, got %v", runErr)
		}
		if started.Load() != 1 {
			t.Fatalf("must never invoke StartTurn with fallback paid model, started=%d", started.Load())
		}
		after, ok := h.plugin.Store().Get(task.ID)
		if !ok || after.LastStatus != domain.StatusFailed || !after.UnseenFailure || !strings.Contains(after.LastError, "codex") {
			t.Fatalf("task must be recorded as failed with explicit LastError, got %+v", after)
		}
	})

	t.Run("prefs_model_bound_to_removed_external_engine", func(t *testing.T) {
		h := newUIHarness(t)
		var started atomic.Int32
		h.plugin.shellHost.StartTurn = func(_ *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
			started.Add(1)
		}
		// 用户默认模型指向已卸载的 agy 外部引擎，当前仅剩收费模型 openai/gpt-5。
		h.app.Prefs.Model = "agy/claude-sonnet"
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0

		task, err := h.plugin.Store().Create(domain.Task{
			Name:            "AGY Nightly Check",
			Prompt:          "check build",
			ProjectID:       "proj-alpha",
			CWD:             h.alphaDir,
			Kind:            domain.ScheduleInterval,
			IntervalMinutes: 60,
			Enabled:         true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.plugin.RunNow(ctx, task.ID); err == nil {
			t.Fatal("expected RunNow to refuse silent fallback when Prefs.Model engine is removed")
		}
		if started.Load() != 0 {
			t.Fatalf("must never invoke StartTurn on fallback paid model, started=%d", started.Load())
		}
	})

	t.Run("last_session_model_only_binding_missing", func(t *testing.T) {
		h := newUIHarness(t)
		var started atomic.Int32
		h.plugin.shellHost.StartTurn = func(_ *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
			started.Add(1)
		}
		prev, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
			ProjectID: "proj-alpha", CWD: h.alphaDir, Title: "Prev", Model: "codex/gpt-5.4",
		})
		if err != nil {
			t.Fatal(err)
		}
		h.app.Prefs.Model = ""
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0

		task, err := h.plugin.Store().Create(domain.Task{
			Name: "Model Bound Task", Prompt: "run", ProjectID: "proj-alpha", CWD: h.alphaDir,
			Kind: domain.ScheduleInterval, IntervalMinutes: 60, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = h.plugin.Store().RecordRunStarted(task.ID, prev.ID, h.clock.Now())
		_, _, _ = h.plugin.Store().RecordTurnFinished(prev.ID, false, "", h.clock.Now())

		if _, err := h.plugin.RunNow(ctx, task.ID); err == nil || started.Load() != 0 {
			t.Fatalf("expected missing previous model to fail without fallback: err=%v started=%d", err, started.Load())
		}
	})

	t.Run("task_agent_id_survives_last_session_cleanup", func(t *testing.T) {
		h := newUIHarness(t)
		var started atomic.Int32
		h.plugin.shellHost.StartTurn = func(_ *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
			started.Add(1)
		}
		h.app.Models = []state.ComposerModel{
			{Id: "codex/gpt-5.4", AgentID: "codex", ProviderID: "codex", ModelID: "gpt-5.4"},
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0
		h.app.Prefs.Model = ""

		task, err := h.plugin.Store().Create(domain.Task{
			Name: "Persist AgentID Task", Prompt: "check", ProjectID: "proj-alpha", CWD: h.alphaDir,
			Kind: domain.ScheduleInterval, IntervalMinutes: 30, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		ran1, err := h.plugin.RunNow(ctx, task.ID)
		if err != nil || ran1.AgentID != "codex" {
			t.Fatalf("expected AgentID=codex persisted on task struct, got task=%+v err=%v", ran1, err)
		}
		_, _, _ = h.plugin.Store().RecordTurnFinished(ran1.LastSessionID, false, "", h.clock.Now())
		// 模拟历史会话清理：删除 LastSessionID 并清掉任务对历史会话的引用。
		_ = h.store.Delete(ctx, ran1.LastSessionID)
		if _, err := h.plugin.Store().ClearSessionRef(ran1.LastSessionID); err != nil {
			t.Fatal(err)
		}
		cleaned, ok := h.plugin.Store().Get(task.ID)
		if !ok || cleaned.LastSessionID != "" || cleaned.AgentID != "codex" {
			t.Fatalf("ClearSessionRef must clear LastSessionID while preserving task.AgentID, got %+v", cleaned)
		}
		// 卸载 codex 插件后即使 LastSessionID 已清空，依然必须拒绝偷换 openai/gpt-5。
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		if _, err := h.plugin.RunNow(ctx, task.ID); err == nil || !strings.Contains(err.Error(), "codex") || started.Load() != 1 {
			t.Fatalf("expected task.AgentID to block silent fallback after LastSessionID cleared, err=%v started=%d", err, started.Load())
		}
	})
}
