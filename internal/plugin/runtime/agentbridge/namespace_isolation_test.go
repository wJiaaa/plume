// namespace_isolation_test.go 验证外部插件工具桥与拦截钩子适配器严格隔离 plume.* 内置保留命名空间。
package agentbridge

import (
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
)

func TestBridgeAndHookAdapterIgnoreBuiltinNamespace(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterPluginTool("plume.subagents", stubCoreTool{name: "task", readOnly: false})
	reg.RegisterPluginHook("plume.subagents", agent.Hook{Name: "plume.subagents"})
	reg.SetPluginEnabled("plume.subagents", true)

	br := New(reg, &fakeInvoker{}, newFakeBinder())
	ha := NewHookAdapter(reg, nil)

	// 外部桥接器对内置命名空间的所有同步、移除、启停操作都必须静默忽略，不得破坏共享 agent.Registry。
	br.SyncPluginTools("plume.subagents", []pluginapi.ToolDef{{Name: "fake_tool"}})
	br.RemovePluginTools("plume.subagents")
	br.SetPluginEnabled("plume.subagents", false)

	ha.SyncPluginInterceptors("plume.subagents", []pluginapi.InterceptorDecl{{
		Hook:  pluginapi.InterceptPromptSubmit,
		Phase: pluginapi.PhaseBefore,
	}})
	ha.RemovePluginInterceptors("plume.subagents")

	if !reg.IsPluginEnabled("plume.subagents") {
		t.Fatal("external bridge disabled builtin namespace plume.subagents in shared agent.Registry")
	}
	names := toolNames(reg.DefinitionsForSession("s1", true, br.ToolFilter()))
	if !slices.Contains(names, "task") {
		t.Fatalf("builtin tool task vanished after external bridge calls; got=%v", names)
	}
	if slices.Contains(names, "plume.subagents/fake_tool") {
		t.Fatalf("external bridge leaked forged tool into builtin namespace; got=%v", names)
	}
	hooks := reg.Hooks()
	if len(hooks) != 1 || hooks[0].Name != "plume.subagents" {
		t.Fatalf("expected only original builtin hook to remain, got %+v", hooks)
	}

	// 配对正例：普通第三方外部插件仍受桥接器正常管理（注册、停用、移除）。
	br.SyncPluginTools("vendor.demo", []pluginapi.ToolDef{{Name: "ping"}})
	names = toolNames(reg.DefinitionsForSession("s1", true, br.ToolFilter()))
	if !slices.Contains(names, "vendor.demo/ping") {
		t.Fatalf("expected third-party tool vendor.demo/ping to register, got=%v", names)
	}
	br.SetPluginEnabled("vendor.demo", false)
	if reg.IsPluginEnabled("vendor.demo") {
		t.Fatal("expected third-party plugin vendor.demo to be disabled")
	}
	names = toolNames(reg.DefinitionsForSession("s1", true, br.ToolFilter()))
	if slices.Contains(names, "vendor.demo/ping") {
		t.Fatalf("disabled third-party tool vendor.demo/ping should be hidden; got=%v", names)
	}
}
