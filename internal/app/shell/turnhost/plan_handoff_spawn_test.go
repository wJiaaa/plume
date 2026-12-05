// plan_handoff_spawn_test.go 验证 BuildPlanSessionLauncher 经 Store.CreateWithOptions 写入完整 SpawnedFromMeta（含 ToolCallID、ReportBack 与 SpawnedFrom 兼容字段）并纳入兄弟追踪。
package turnhost

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestBuildPlanSessionLauncherWritesSpawnedFromMetaAndReportBack(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-plan", CWD: t.TempDir(), Title: "Plan Origin", Model: "p/m1", ThinkingEffort: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 在来源会话写入一条 submit_plan tool_use，供无显式 ToolCallID 时自动回查。
	_ = store.Append(ctx, origin.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "tool_use", ID: "call-submit-plan-fallback", Name: "submit_plan"}},
	})

	a := &state.App{
		Store:     store,
		CurrentID: origin.ID,
		Models: []state.ComposerModel{
			{Id: "p/m1", ProviderID: "p", ModelID: "m1", Name: "M1"},
			{Id: "p/m2", ProviderID: "p", ModelID: "m2", Name: "M2"},
		},
		ModelIdx: 0,
		Sessions: []session.Summary{origin},
		Views:    map[string]*state.SessionView{origin.ID: {Id: origin.ID}},
	}
	a.Update = func(fn func()) { fn() }

	var startedIDs []string
	launcher := BuildPlanSessionLauncher(a, func(view *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
		startedIDs = append(startedIDs, view.Id)
	})

	// 1. 显式传入 ToolCallID：原子写入 SpawnedFromMeta + SpawnedFrom，保持顶层会话身份并登记 SpawnedReports。
	id1, err := launcher(ctx, workflow.PlanHandoffRequest{
		SourceSessionID: origin.ID,
		ToolCallID:      "call-submit-plan-explicit",
		Title:           "执行计划 A",
		ModelID:         "p/m2",
		Prompt:          "<approved-plan>plan A</approved-plan>",
	})
	if err != nil {
		t.Fatalf("explicit plan handoff failed: %v", err)
	}
	got1, err := store.Get(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if got1.IsChild() || got1.SpawnedFrom != origin.ID || got1.SpawnOriginID() != origin.ID || got1.ParentID() != origin.ID {
		t.Fatalf("plan handoff session must be top-level spawned from origin: %+v", got1)
	}
	if got1.SpawnedFromMeta == nil || got1.SpawnedFromMeta.SessionID != origin.ID ||
		got1.SpawnedFromMeta.ToolCallID != "call-submit-plan-explicit" || !got1.SpawnedFromMeta.ReportBack {
		t.Fatalf("unexpected SpawnedFromMeta: %+v", got1.SpawnedFromMeta)
	}
	if got1.Model != "p/m2" || got1.ThinkingEffort != "high" || got1.Title != "执行计划 A" {
		t.Fatalf("unexpected model/effort/title: %+v", got1)
	}
	sibState := a.AgentRuntime.SpawnedReports.SiblingWaitState(origin.ID)
	if len(sibState.Active) != 1 || sibState.Active[0].SessionID != id1 {
		t.Fatalf("plan handoff session must register in SpawnedReports: %+v", sibState)
	}

	// 2. 未显式传 ToolCallID 时自动从来源会话记录提取最近的 submit_plan CallID。
	id2, err := launcher(ctx, workflow.PlanHandoffRequest{
		SourceSessionID: origin.ID,
		Title:           "执行计划 B",
		Prompt:          "<approved-plan>plan B</approved-plan>",
	})
	if err != nil {
		t.Fatalf("fallback ToolCallID plan handoff failed: %v", err)
	}
	got2, err := store.Get(ctx, id2)
	if err != nil {
		t.Fatal(err)
	}
	if got2.SpawnedFromMeta == nil || got2.SpawnedFromMeta.ToolCallID != "call-submit-plan-fallback" || !got2.SpawnedFromMeta.ReportBack {
		t.Fatalf("expected fallback submit_plan ToolCallID, got %+v", got2.SpawnedFromMeta)
	}

	// 3. 来源会话尚无 submit_plan 记录且未传 ToolCallID（兼容既有单测）：仍应通过 AllowReportWithoutToolCall 成功并带 ReportBack=true。
	bareOrigin, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir(), Title: "Bare Origin"})
	if err != nil {
		t.Fatal(err)
	}
	id3, err := launcher(ctx, workflow.PlanHandoffRequest{
		SourceSessionID: bareOrigin.ID,
		Title:           "兼容执行计划",
		Prompt:          "<approved-plan>compat</approved-plan>",
	})
	if err != nil {
		t.Fatalf("bare origin plan handoff failed: %v", err)
	}
	got3, err := store.Get(ctx, id3)
	if err != nil {
		t.Fatal(err)
	}
	if got3.SpawnedFrom != bareOrigin.ID || got3.SpawnedFromMeta == nil || !got3.SpawnedFromMeta.ReportBack {
		t.Fatalf("expected SpawnedFromMeta with ReportBack=true on bare origin, got %+v", got3)
	}
	if len(startedIDs) != 3 {
		t.Fatalf("expected 3 started handoff turns, got %d", len(startedIDs))
	}
}
