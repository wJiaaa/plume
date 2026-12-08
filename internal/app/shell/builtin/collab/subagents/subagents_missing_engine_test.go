// subagents_missing_engine_test.go 回归验证固定绑定外部引擎的子智能体在插件卸载/缺失时明确报错或标记失效，严禁静默偷换收费模型。
package subagents

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
)

func TestSubagentFixedExternalEngineRefusesSilentFallbackOnUninstall(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		CWD:   t.TempDir(),
		Title: "Parent Session",
		Model: "openai/gpt-5",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	// 外部引擎 codex 已卸载，仅剩收费直连模型 openai/gpt-5。
	a := &state.App{
		RT:        rt,
		CurrentID: parent.ID,
		Models: []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "Paid GPT-5"},
		},
		ModelIdx: 0,
		Sessions: []session.Summary{parent},
		Views:    map[string]*state.SessionView{parent.ID: {Id: parent.ID}},
	}
	var started atomic.Int32
	p := New(a, &Host{
		ModelForSession: func(string) (state.ComposerModel, bool) {
			return a.Models[0], true
		},
		StartTurn: func(_ *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ ...llm.FileAttachment) {
			started.Add(1)
		},
	})
	runner := &appRunner{plugin: p}

	// 1. 固定绑定 codex/gpt-5.4 的子智能体角色：CreateChildSession 必须直接报错且不创建孤儿会话。
	childID, err := runner.CreateChildSession(ctx, domain.CreateChildReq{
		ParentID: parent.ID,
		Title:    "@codex-reviewer · review",
		Model:    "codex/gpt-5.4",
	})
	if err == nil || childID != "" {
		t.Fatalf("expected CreateChildSession to reject missing pinned external engine, got id=%q err=%v", childID, err)
	}
	if !strings.Contains(err.Error(), "codex/gpt-5.4") {
		t.Fatalf("expected error to name missing model/engine, got %v", err)
	}
	if all, _ := store.List(ctx); len(all) != 1 {
		t.Fatalf("failed CreateChildSession must not leave orphan child session, total=%d", len(all))
	}

	// 2. StartChildTurn 收到已卸载固定模型时也必须明确报错，绝不得回退到父会话或默认收费模型。
	err = runner.StartChildTurn(ctx, domain.StartChildTurnReq{
		ParentID:  parent.ID,
		SessionID: "child-x",
		Model:     "codex/gpt-5.4",
		Prompt:    "review diff",
	})
	if err == nil || !strings.Contains(err.Error(), "codex/gpt-5.4") {
		t.Fatalf("expected StartChildTurn to return explicit missing engine error, got %v", err)
	}
	if started.Load() != 0 {
		t.Fatalf("must never invoke StartTurn with fallback paid model, started=%d", started.Load())
	}

	// 3. 父会话绑定已卸载外部引擎 agy 时，未显式指定模型的子智能体同样拒绝偷换为 openai/gpt-5。
	agyParent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		CWD:       t.TempDir(),
		Title:     "AGY Parent",
		Model:     "agy/claude-sonnet",
		HarnessID: "agy",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions = append(a.Sessions, agyParent)
	if id, err := runner.CreateChildSession(ctx, domain.CreateChildReq{
		ParentID: agyParent.ID,
		Title:    "@explore · scan",
	}); err == nil || id != "" || !strings.Contains(err.Error(), "agy") {
		t.Fatalf("expected missing parent external engine agy to fail, got id=%q err=%v", id, err)
	}

	// 4. 设置页模型解析：固定定义 def.Model 指向已卸载外部引擎且用户未改选时，必须标 invalidModel=true 且不偷换默认模型。
	st := resolveModelAndThinking(a, domain.RoleSpec{Name: "codex-reviewer", Model: "codex/gpt-5.4"}, domain.AgentChoice{}, locales.In("zh-Hans"), settingsMsg{})
	if !st.invalidModel || st.effectiveModel != nil {
		t.Fatalf("expected invalidModel=true and nil effectiveModel when def.Model is uninstalled, got %+v", st)
	}

	// 5. 当外部引擎可用时，CreateChildSession 正常通过并持久化 HarnessID。
	a.Models = append(a.Models, state.ComposerModel{
		Id: "codex/gpt-5.4", AgentID: "codex", ProviderID: "codex", ModelID: "gpt-5.4",
	})
	okID, err := runner.CreateChildSession(ctx, domain.CreateChildReq{
		ParentID: parent.ID,
		Title:    "@codex-reviewer · review",
		Model:    "codex/gpt-5.4",
	})
	if err != nil || okID == "" {
		t.Fatalf("expected CreateChildSession to succeed when codex engine present, got id=%q err=%v", okID, err)
	}
	gotChild, err := store.Get(ctx, okID)
	if err != nil {
		t.Fatal(err)
	}
	if gotChild.HarnessID != "codex" || gotChild.Model != "codex/gpt-5.4" {
		t.Fatalf("expected child session HarnessID=codex & Model=codex/gpt-5.4, got %+v", gotChild)
	}

	// 6. 父会话使用外部引擎的次选模型（codex/gpt-5.4-mini）时，未指定固定模型的子智能体必须优先继承父会话同引擎的完整模型 ID。
	a.Models = append(a.Models, state.ComposerModel{
		Id: "codex/gpt-5.4-mini", AgentID: "codex", ProviderID: "codex", ModelID: "gpt-5.4-mini",
	})
	codexParent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		CWD:       t.TempDir(),
		Title:     "Codex Mini Parent",
		Model:     "codex/gpt-5.4-mini",
		HarnessID: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions = append(a.Sessions, codexParent)
	inheritedID, err := runner.CreateChildSession(ctx, domain.CreateChildReq{
		ParentID: codexParent.ID,
		Title:    "@explore · inherit exact parent model",
	})
	if err != nil || inheritedID == "" {
		t.Fatalf("expected child session inheriting codex/gpt-5.4-mini to succeed, got id=%q err=%v", inheritedID, err)
	}
	gotInherited, err := store.Get(ctx, inheritedID)
	if err != nil {
		t.Fatal(err)
	}
	if gotInherited.HarnessID != "codex" || gotInherited.Model != "codex/gpt-5.4-mini" {
		t.Fatalf("child must inherit parent exact model codex/gpt-5.4-mini on same engine, got %+v", gotInherited)
	}
}
