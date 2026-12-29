// namespace_isolation_test.go 验证 agentbridge 完整管理已接入的 plume.* 内置契约插件与第三方外部插件，
// 且对单个契约插件的同步/启停/移除绝不干扰共享 agent.Registry 中其他内置插件的工具与钩子。
package agentbridge

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
)

func TestBridgeAndHookAdapterManageBuiltinContractAndPreservePeers(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterPluginTool("plume.subagents", stubCoreTool{name: "task", readOnly: false})
	reg.RegisterPluginHook("plume.subagents", agent.Hook{Name: "plume.subagents"})
	reg.SetPluginEnabled("plume.subagents", true)

	br := New(reg, &fakeInvoker{}, newFakeBinder(), nil)
	ha := NewHookAdapter(reg, &haTestInvoker{}, nil)

	// 已通过宿主 OriginBuiltin 注册的 plume.* 契约插件可经 Bridge 与 HookAdapter 完整管理工具与拦截器。
	br.SyncPluginTools("plume.contract-demo", []pluginapi.ToolDef{{Name: "inspect", ReadOnly: true}})
	ha.SyncPluginInterceptors("plume.contract-demo", []pluginapi.InterceptorDecl{{
		Hook:  pluginapi.InterceptPromptSubmit,
		Phase: pluginapi.PhaseBefore,
		Order: 10,
	}})

	names := toolNames(reg.DefinitionsForSession("s1", true, br.ToolFilter()))
	if !slices.Contains(names, "plume.contract-demo/inspect") {
		t.Fatalf("expected builtin contract tool plume.contract-demo/inspect registered, got=%v", names)
	}
	if !slices.Contains(names, "task") || !reg.IsPluginEnabled("plume.subagents") {
		t.Fatalf("peer builtin plume.subagents must remain intact, got=%v", names)
	}
	if gotHooks := len(reg.Hooks()); gotHooks != 2 {
		t.Fatalf("expected original builtin hook + contract interceptor hook (2), got %d", gotHooks)
	}

	// 停用与移除 plume.contract-demo 仅回收自身工具与拦截器，绝不影响同命名空间的其他原生内置插件。
	br.SetPluginEnabled("plume.contract-demo", false)
	if reg.IsPluginEnabled("plume.contract-demo") {
		t.Fatal("expected plume.contract-demo to be disabled")
	}
	names = toolNames(reg.DefinitionsForSession("s1", true, br.ToolFilter()))
	if slices.Contains(names, "plume.contract-demo/inspect") {
		t.Fatalf("disabled builtin contract tool must be hidden, got=%v", names)
	}
	br.RemovePluginTools("plume.contract-demo")
	ha.RemovePluginInterceptors("plume.contract-demo")

	if !reg.IsPluginEnabled("plume.subagents") {
		t.Fatal("removing contract plugin must not disable peer builtin plume.subagents")
	}
	names = toolNames(reg.DefinitionsForSession("s1", true, br.ToolFilter()))
	if !slices.Contains(names, "task") {
		t.Fatalf("peer builtin tool task vanished; got=%v", names)
	}
	hooks := reg.Hooks()
	if len(hooks) != 1 || hooks[0].Name != "plume.subagents" {
		t.Fatalf("expected only original peer builtin hook to remain, got %+v", hooks)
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

func TestExternalPluginToolsDeferByDefaultAndDirectWhenPinned(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(stubCoreTool{name: agent.ProxyToolSearch, readOnly: true})
	reg.RegisterTool(stubCoreTool{name: agent.ProxyToolCall, readOnly: false})

	br := New(reg, &fakeInvoker{}, newFakeBinder(), nil)
	heavyDesc := strings.Repeat("External plugin schema documentation payload for deferred vs pinned exposure check. ", 40)

	var extDefsA []pluginapi.ToolDef
	for i := 0; i < 6; i++ {
		extDefsA = append(extDefsA, pluginapi.ToolDef{
			Name:        fmt.Sprintf("gen_op_%02d", i),
			Description: heavyDesc,
		})
	}
	br.SyncPluginTools("com.acme.pinned", extDefsA)

	var extDefsB []pluginapi.ToolDef
	for i := 0; i < 6; i++ {
		extDefsB = append(extDefsB, pluginapi.ToolDef{
			Name:        fmt.Sprintf("ext_op_%02d", i),
			Description: heavyDesc,
		})
	}
	br.SyncPluginTools("com.acme.heavy", extDefsB)

	metas := reg.ToolMetasForSession("s1", true, br.ToolFilter())
	metaByName := make(map[string]prompt.ToolMeta, len(metas))
	for _, m := range metas {
		metaByName[m.Name] = m
	}
	// 0 内置契约插件终态下，所有经 agentbridge 同步的插件工具均保持 Builtin=false。
	if got := metaByName["com.acme.pinned/gen_op_00"]; got.Builtin || got.Plugin != "com.acme.pinned" {
		t.Fatalf("external plugin tool must have Builtin=false, got=%+v", got)
	}

	// 1. 默认未置顶时，超过 3000 tokens 阈值的外部插件工具均转入延迟池并暴露代理入口。
	defs := reg.DefinitionsForSession("s1", true, br.ToolFilter())
	poolDefault := agent.PlanToolPool(agent.ToolPoolInput{
		SessionID:     "s1",
		EligibleDefs:  defs,
		EligibleMetas: metas,
		Registry:      reg,
	})
	if !poolDefault.ExposeProxy || len(poolDefault.Deferred) != 12 {
		t.Fatalf("unpinned heavy external plugin tools must defer: expose=%v deferred=%d", poolDefault.ExposeProxy, len(poolDefault.Deferred))
	}

	// 2. 用户显式置顶 com.acme.pinned 后，其工具留在 DirectDefs，未置顶的 com.acme.heavy 仍留在延迟池。
	pinned := make(map[string]bool, 6)
	for i := 0; i < 6; i++ {
		pinned[fmt.Sprintf("com.acme.pinned/gen_op_%02d", i)] = true
	}
	pool2 := agent.PlanToolPool(agent.ToolPoolInput{
		SessionID:     "s1",
		EligibleDefs:  defs,
		EligibleMetas: metas,
		Registry:      reg,
		PinnedTools:   pinned,
	})
	if !pool2.ExposeProxy || len(pool2.Deferred) != 6 {
		t.Fatalf("only unpinned heavy plugin tools must defer: expose=%v deferred=%d", pool2.ExposeProxy, len(pool2.Deferred))
	}
	var directNames2 []string
	for _, d := range pool2.DirectDefs {
		directNames2 = append(directNames2, d.Name)
	}
	if !slices.Contains(directNames2, "com.acme.pinned/gen_op_00") {
		t.Fatalf("pinned external plugin tool must remain direct, got=%v", directNames2)
	}
	if slices.Contains(directNames2, "com.acme.heavy/ext_op_00") {
		t.Fatalf("unpinned heavy tool should be deferred out of DirectDefs, got=%v", directNames2)
	}
	if _, ok := pool2.DeferredByName["com.acme.heavy/ext_op_00"]; !ok {
		t.Fatalf("expected com.acme.heavy/ext_op_00 in DeferredByName, got=%v", pool2.DeferredByName)
	}

	// 3. 插件单向声明 Defer: true 时，即使低于阈值也主动进入延迟池。
	br.SyncPluginTools("com.acme.small", []pluginapi.ToolDef{{
		Name:        "rare_action",
		Description: "opt-in deferred external tool",
		Defer:       true,
	}})
	defs3 := reg.DefinitionsForSession("s1", true, br.ToolFilter())
	metas3 := reg.ToolMetasForSession("s1", true, br.ToolFilter())
	pool3 := agent.PlanToolPool(agent.ToolPoolInput{
		SessionID:           "s1",
		EligibleDefs:        defs3,
		EligibleMetas:       metas3,
		Registry:            reg,
		DeferTokenThreshold: 1_000_000,
	})
	if !pool3.ExposeProxy {
		t.Fatalf("explicit Defer: true tools must expose deferred proxy even below threshold")
	}
	if _, ok := pool3.DeferredByName["com.acme.small/rare_action"]; !ok {
		t.Fatalf("expected com.acme.small/rare_action deferred, got=%v", pool3.DeferredByName)
	}
}
