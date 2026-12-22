// assistant_policy_test.go 验证清单级 sessionScope="plugin_owned" fail-closed 隔离与 assistantPolicy.denyBuiltinTools 单向收紧。
package collab

import (
	"context"
	"testing"

	"plume/internal/core/session"
)

type scopedStubTool struct {
	stubRoleTool
	scope string
}

func (s scopedStubTool) SessionScope() string {
	return s.scope
}

func TestDynamicSessionScopeAndAssistantDenyPolicy(t *testing.T) {
	store := newCollabTestStore(t)
	ctx := context.Background()

	pluginSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "com.example.ops", Title: "Remote Ops"})
	if err != nil {
		t.Fatalf("create plugin session: %v", err)
	}
	otherSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "com.acme.other", Title: "Other Ops"})
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}
	mainSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Main Chat"})
	if err != nil {
		t.Fatalf("create main session: %v", err)
	}

	rps := NewRolePolicyStore()
	rps.SetAssistantPolicies(map[string][]string{
		"com.example.ops": {"bash", "powershell", "monitor", "bash_output"},
	})
	filter := rps.WrapToolFilter(nil, store)

	remoteRun := scopedStubTool{
		stubRoleTool: stubRoleTool{name: "com.example.ops/remote_run", pluginID: "com.example.ops"},
		scope:        "plugin_owned",
	}
	bashTool := stubRoleTool{name: "bash", pluginID: "plume.tools", builtin: true}
	readTool := stubRoleTool{name: "read_file", pluginID: "plume.tools", builtin: true}

	// 1. plugin_owned 工具仅在 Owner 匹配的专属会话内可见，其余会话及查库缺失时 fail-closed 拒绝。
	if !filter(pluginSess.ID, remoteRun) {
		t.Fatal("expected plugin_owned tool visible in matching owner session")
	}
	if filter(otherSess.ID, remoteRun) || filter(mainSess.ID, remoteRun) || filter("missing-sid", remoteRun) || filter("", remoteRun) {
		t.Fatal("expected plugin_owned tool hidden in non-matching or missing session")
	}
	nilStoreFilter := rps.WrapToolFilter(nil, nil)
	if nilStoreFilter(pluginSess.ID, remoteRun) {
		t.Fatal("expected plugin_owned tool denied when session store is nil (fail-closed)")
	}

	// 2. assistantPolicy.denyBuiltinTools 仅对目标插件专属会话收紧内置工具，不影响主会话与其它插件。
	if filter(pluginSess.ID, bashTool) {
		t.Fatal("expected bash denied in com.example.ops session via assistantPolicy")
	}
	if !filter(pluginSess.ID, readTool) {
		t.Fatal("expected non-denied builtin tool read_file allowed in com.example.ops session")
	}
	if !filter(mainSess.ID, bashTool) || !filter(otherSess.ID, bashTool) {
		t.Fatal("expected bash allowed in main and unrelated plugin sessions")
	}
}
