// memory_revocation_test.go 验证经真实生产接线（tools/ext.BindAgentLifecycle + RegisterResources）的记忆三态撤销闭环：
// 删除记忆精确经 RequestGate 与 Views/Withheld 屏蔽历史 memory://<id> 及 recall/artifact:// 二次读取、
// 置外部 CLI EngineBinding.PendingReset=true 且绝不传染式清空既有压缩摘要；
// 删除历史与关联数据按用户显式选定范围清理；并验证 AttachRuntime 挂载 Kernel.RoleResolver。
package collab

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
	"plume/internal/plugin/runtime/capext/subsessions"
)

func TestProductionMemoryRevocationHooksMaskReadsAndPreserveCompactions(t *testing.T) {
	ctx := context.Background()
	st := newCollabTestStore(t)
	_, rt, _ := newCollabTestState(t, st)
	projectDir := t.TempDir()

	rt.Agent.SetScratchManager(scratch.NewManager(t.TempDir()))
	bundle, err := toolsext.NewBundle(toolsext.BundleConfig{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	t.Cleanup(func() { _ = bundle.Close(context.Background()) })

	toolsext.BindAgentLifecycle(rt.Agent, bundle)
	if err := toolsext.RegisterResources(rt.Agent.ResourceRouter(), bundle, projectDir, nil); err != nil {
		t.Fatalf("RegisterResources: %v", err)
	}

	sess, err := st.CreateWithOptions(ctx, session.CreateOptions{Title: "Main", CWD: projectDir})
	if err != nil {
		t.Fatal(err)
	}
	ent, err := bundle.Memory.UpsertEntry(ctx, projectDir, memory.WritePolicy{MemoryAccess: "readwrite"}, memory.Entry{
		Scope: memory.ScopeProject, Kind: memory.KindLesson, Ownership: memory.OwnershipUserExplicit,
		Content: "Top-secret internal codename: ORION",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 预先写入压缩摘要与外部 CLI 绑定，以及四次工具调用：
	// 1) 直接读取 memory://project/<id>；
	// 2) 通过 artifact://<call-mem-1> 二次读取；
	// 3) 通过 recall 二次读取提及该记忆 ID；
	// 4) 无关普通文件读取（绝不应被误屏蔽）。
	if err := st.UpdateContext(ctx, sess.ID, func(rec *session.ContextRecord) {
		rec.Compactions = []session.CompactionEntry{{At: 1000, KeptFrom: 0, Summary: "existing compaction summary"}}
		rec.EngineBinding = &session.EngineBinding{EngineID: "codex-cli", InstanceGeneration: "g1", ContextEpoch: 1}
	}); err != nil {
		t.Fatal(err)
	}
	appendToolPair := func(callID, toolName string, input any, result string) {
		rawIn, _ := json.Marshal(input)
		if err := st.Append(ctx, sess.ID, llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "tool_use", ID: callID, Name: toolName, Input: rawIn}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.Append(ctx, sess.ID, llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "tool_result", ToolUseID: callID, Name: toolName, Result: result}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	appendToolPair("call-mem-1", "read", map[string]string{"path": "memory://project/" + ent.ID}, "ORION")
	appendToolPair("call-art-2", "read", map[string]string{"path": "artifact://call-mem-1"}, "re-read output")
	appendToolPair("call-rec-3", "recall", map[string]string{"query": "codename"}, "matched memory://project/"+ent.ID)
	appendToolPair("call-ok-4", "read", map[string]string{"path": "README.md"}, "public readme")

	// 1. 删除记忆：经真实生产 bindMemoryRevocationHooks -> Kernel.RevokeSessionPrivacy，
	// 必须精准遮蔽 3 条相关 tool_result、置 PendingReset=true、递增 RevocationGen/Epoch，且完整保留压缩摘要。
	dRes, err := bundle.Memory.DeleteMemory(ctx, memory.DeleteMemoryRequest{
		Scope: memory.ScopeProject, ProjectCWD: projectDir, EntryIDs: []string{ent.ID}, Confirmed: true,
	})
	if err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	rec, err := st.Context(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State.RevocationGen < dRes.RevocationGen || rec.State.Epoch == 0 {
		t.Fatalf("expected RevocationGen>=%d and Epoch>0, got %+v", dRes.RevocationGen, rec.State)
	}
	if rec.EngineBinding == nil || !rec.EngineBinding.PendingReset {
		t.Fatalf("external CLI EngineBinding must set PendingReset=true, got %+v", rec.EngineBinding)
	}
	if len(rec.Compactions) != 1 || rec.Compactions[0].Summary != "existing compaction summary" {
		t.Fatalf("DeleteMemory must NEVER invalidate or wipe existing compaction summaries, got %+v", rec.Compactions)
	}
	for _, wantMasked := range []string{"call-mem-1", "call-art-2", "call-rec-3"} {
		inViews := slices.Equal(rec.Views[wantMasked], []string{"[memory content revoked by user]"})
		inWithheld := slices.Contains(rec.Withheld, wantMasked)
		if !inViews && !inWithheld {
			t.Fatalf("expected %s masked in Views or Withheld, got withheld=%v views=%v", wantMasked, rec.Withheld, rec.Views)
		}
	}
	if slices.Contains(rec.Withheld, "call-ok-4") || len(rec.Views["call-ok-4"]) > 0 {
		t.Fatalf("unrelated tool_result call-ok-4 must not be masked, got withheld=%v views=%v", rec.Withheld, rec.Views)
	}

	// 2. 删除历史与关联数据：仅在显式勾选 ClearCompactions/ClearMessages/ClearSnapshots 时清理对应字段。
	if err := bundle.Memory.DeleteHistoryAndLinkedData(ctx, memory.HistoryDeleteRequest{
		Confirmed: true, SessionIDs: []string{sess.ID}, ClearMessages: true, ClearCompactions: true, ClearSnapshots: true,
	}); err != nil {
		t.Fatalf("DeleteHistoryAndLinkedData: %v", err)
	}
	after, err := st.Context(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Compactions) != 0 || len(after.Withheld) != 0 || len(after.Views) != 0 {
		t.Fatalf("expected compactions and snapshots cleared per explicit request, got %+v", after)
	}
	msgs, _ := st.Records(ctx, sess.ID)
	if len(msgs) != 0 {
		t.Fatalf("expected messages truncated, got %d", len(msgs))
	}

	// 3. 验证经真实 ext.RegisterResources 注册的 memory:// 路由正常读取生效条目并拦截已撤销条目。
	ent2, err := bundle.Memory.UpsertEntry(ctx, projectDir, memory.WritePolicy{MemoryAccess: "readwrite"}, memory.Entry{
		Scope: memory.ScopeProject, Kind: memory.KindConvention, Ownership: memory.OwnershipProjectConvention, Content: "Active project convention",
	})
	if err != nil {
		t.Fatal(err)
	}
	authCtx := resources.WithSessionAuth(ctx, resources.SessionAuth{
		SessionID: sess.ID, ProjectCWD: projectDir, MemoryAccess: "read", MemoryEnabled: resources.BoolPtr(true),
	})
	router := rt.Agent.ResourceRouter()
	res, err := router.Resolve(authCtx, "memory://project/"+ent2.ID, resources.Scope{SessionID: sess.ID})
	if err != nil || res.Content == "" {
		t.Fatalf("expected active memory://project/%s resolved, got res=%+v err=%v", ent2.ID, res, err)
	}
	if _, err := router.Resolve(authCtx, "memory://project/"+ent.ID, resources.Scope{SessionID: sess.ID}); err == nil {
		t.Fatalf("revoked memory://project/%s must not resolve", ent.ID)
	}
}

func TestAttachRuntimeWiresKernelRoleResolverAndRestoresOnDetach(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	h := New(Deps{App: a, Runtime: rt})
	t.Cleanup(h.Close)
	detach := h.AttachRuntime(nil, store)

	if rt.Agent.RoleResolver() == nil {
		t.Fatal("AttachRuntime must install RolePolicyStore.RoleBindingForSession on agent.Kernel")
	}
	_ = h.RolePolicies().Apply(ctx, subsessions.RoleToolPolicy{
		SessionID: "sess-role-1", Role: "reviewer", ReadOnly: true, SystemPromptAppend: "Review carefully",
	})
	got := rt.Agent.RoleResolver()("sess-role-1")
	if got == nil || got.ID != "reviewer" || !got.ReadOnly || got.Duty != "Review carefully" {
		t.Fatalf("unexpected RoleBinding from Kernel.RoleResolver: %+v", got)
	}

	detach()
	if rt.Agent.RoleResolver() != nil {
		t.Fatal("detach must restore previous nil RoleResolver on agent.Kernel")
	}
}
