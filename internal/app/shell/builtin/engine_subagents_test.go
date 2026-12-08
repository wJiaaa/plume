// engine_subagents_test.go 验证 AgentRegistry 动态展示元数据查询、MCP 工具名归一化与动态暴露工具提示词。
package builtin

import (
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/ui/tokens/icons"
)

func TestLookupAndListEngineDisplayMetaFromAgentRegistry(t *testing.T) {
	if _, ok := LookupEngineDisplayMeta(nil, "any"); ok {
		t.Fatal("nil AgentRegistry must return false")
	}

	reg := extproviders.NewAgentRegistry(extproviders.AgentRegistryConfig{})
	if _, err := reg.SyncPlugin("vendor.alpha", extproviders.EnginePluginMeta{}, []pluginapi.EngineDecl{
		{
			ID:          "alpha-cli",
			DisplayName: "Alpha Agent CLI",
			Icon:        "terminal",
		},
	}); err != nil {
		t.Fatalf("SyncPlugin failed: %v", err)
	}

	aid := extproviders.AgentID("vendor.alpha", "alpha-cli")
	for _, query := range []string{aid, "alpha-cli", "ALPHA-CLI", "vendor.alpha"} {
		meta, ok := LookupEngineDisplayMeta(reg, query)
		if !ok {
			t.Fatalf("LookupEngineDisplayMeta(%q) expected match", query)
		}
		if meta.DisplayName != "Alpha Agent CLI" || meta.Icon != "terminal" || meta.AgentID != aid {
			t.Fatalf("LookupEngineDisplayMeta(%q) unexpected: %+v", query, meta)
		}
	}

	// 内置默认代理也能动态查出 DisplayName 与 Icon。
	defMeta, ok := LookupEngineDisplayMeta(reg, extproviders.DefaultHarnessID)
	if !ok || defMeta.DisplayName != "Plume" || defMeta.Icon != "sparkles" {
		t.Fatalf("expected builtin default harness metadata, got %+v ok=%v", defMeta, ok)
	}

	if _, ok := LookupEngineDisplayMeta(reg, "unknown-engine"); ok {
		t.Fatal("unknown provider should not match")
	}

	all := ListEngineDisplayMetas(reg)
	if len(all) != 2 || all[0].AgentID != extproviders.DefaultHarnessID || all[1].AgentID != aid {
		t.Fatalf("unexpected ListEngineDisplayMetas: %+v", all)
	}

	// 验证 BindNativeSubagentMetaResolver 将 nativeview 完整接通至动态 AgentRegistry。
	t.Cleanup(func() { BindNativeSubagentMetaResolver(nil) })
	BindNativeSubagentMetaResolver(func() *extproviders.AgentRegistry { return reg })
	resolved := nativeview.ResolveMeta(aid)
	if resolved.DisplayName != "Alpha Agent CLI" || resolved.Icon != "terminal" {
		t.Fatalf("nativeview.ResolveMeta via AgentRegistry unexpected: %+v", resolved)
	}
	if nativeview.ProviderLabel("alpha-cli") != "Alpha Agent CLI" || nativeview.ProviderIcon("vendor.alpha") != icons.Terminal {
		t.Fatalf("nativeview ProviderLabel/ProviderIcon mismatch: label=%q", nativeview.ProviderLabel("alpha-cli"))
	}
	BindNativeSubagentMetaResolver(nil)
	if fallback := nativeview.ProviderLabel("alpha-cli"); fallback != "Alpha Cli" {
		t.Fatalf("reset resolver should fall back to humanized slug, got %q", fallback)
	}
}

func TestExternalEngineToolsPromptDynamicAndTruthful(t *testing.T) {
	if got := ExternalEngineToolsPrompt(nil); got != "" {
		t.Fatalf("expected empty prompt when no tools exposed, got %q", got)
	}
	got := ExternalEngineToolsPrompt([]string{"task", "spawn_session"})
	if !strings.Contains(got, "<plume_orchestration_routing>") ||
		!strings.Contains(got, "`task`") ||
		!strings.Contains(got, "`spawn_session`") {
		t.Fatalf("unexpected collab prompt: %q", got)
	}
	if strings.Contains(got, "built-in sub-agent") || strings.Contains(got, "plume_direct") {
		t.Fatalf("prompt must not hardcode untrue engine assumptions or legacy prefixes: %q", got)
	}

	// 仅暴露子会话 yield 与自定义工具时，绝不提及 task/stop_subagent。
	childPrompt := ExternalEngineToolsPrompt([]string{"yield", "memory_search"})
	if strings.Contains(childPrompt, "`task`") || strings.Contains(childPrompt, "stop_subagent") {
		t.Fatalf("child prompt must not mention top-level tools: %q", childPrompt)
	}
	if !strings.Contains(childPrompt, "`yield`") || !strings.Contains(childPrompt, "memory_search") {
		t.Fatalf("child prompt missing exposed tools: %q", childPrompt)
	}
}

func TestNormalizePlumeMCPToolName(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		normed bool
	}{
		{"mcp__plume__task", "task", true},
		{"mcp__plume_direct__stop_subagent", "stop_subagent", true},
		{"mcp__plume-direct__yield", "yield", true},
		{"mcp__github__list_issues", "mcp__github__list_issues", false},
		{"task", "task", false},
	}
	for _, tc := range cases {
		got, ok := NormalizePlumeMCPToolName(tc.in)
		if got != tc.want || ok != tc.normed {
			t.Fatalf("NormalizePlumeMCPToolName(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.normed)
		}
	}
}
