// registry_plugin_test.go 验证按插件热启停、按会话维度工具过滤、前缀工具同步与并发安全。
package agent

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

type pluginTestTool struct {
	name     string
	readOnly bool
	meta     *prompt.ToolMeta
	executed *int
}

func (t pluginTestTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "test tool " + t.name,
		InputSchema: map[string]any{"type": "object"},
	}
}

func (t pluginTestTool) ReadOnly() bool { return t.readOnly }

func (t pluginTestTool) Meta() prompt.ToolMeta {
	if t.meta != nil {
		return *t.meta
	}
	return prompt.ToolMeta{Name: t.name}
}

func (t pluginTestTool) Execute(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
	if t.executed != nil {
		*t.executed++
	}
	return ToolOutput{Content: "ok:" + t.name}
}

func TestRegistryPluginEnableDisableAndSessionFilter(t *testing.T) {
	reg := NewRegistry()
	if !reg.IsPluginEnabled("plume.subagents") {
		t.Fatal("unset plugin should default to enabled")
	}

	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "task", readOnly: false})
	reg.RegisterPluginTool("plume.sessions", pluginTestTool{name: "send_message", readOnly: false})
	reg.RegisterPluginHook("plume.subagents", Hook{Name: "subagents-hook"})
	reg.RegisterHook(Hook{Name: "core-hook"})

	if _, ok := reg.Lookup("task"); !ok {
		t.Fatal("expected task tool enabled by default")
	}
	if len(reg.Hooks()) != 2 {
		t.Fatalf("expected 2 enabled hooks, got %d", len(reg.Hooks()))
	}

	reg.SetPluginEnabled("plume.subagents", false)
	if reg.IsPluginEnabled("plume.subagents") {
		t.Fatal("expected plume.subagents disabled")
	}
	if _, ok := reg.Lookup("task"); ok {
		t.Fatal("disabled plugin tool must not be returned by Lookup")
	}
	for _, d := range reg.Definitions() {
		if d.Name == "task" {
			t.Fatal("disabled plugin tool must not appear in Definitions")
		}
	}
	for _, m := range reg.ToolMetas() {
		if m.Name == "task" {
			t.Fatal("disabled plugin tool must not appear in ToolMetas")
		}
	}
	hooks := reg.Hooks()
	if len(hooks) != 1 || hooks[0].Name != "core-hook" {
		t.Fatalf("expected only core-hook after disabling subagents, got %+v", hooks)
	}

	reg.SetPluginEnabled("", false)
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("core tool must stay enabled")
	}

	reg.SetPluginEnabled("plume.subagents", true)
	if _, ok := reg.Lookup("task"); !ok {
		t.Fatal("re-enabled plugin tool must be visible again")
	}

	filter := func(sessionID string, tool Tool) bool {
		if sessionID == "child-1" && tool.Definition().Name == "task" {
			return false
		}
		return true
	}
	if _, ok := reg.LookupFor("child-1", "task", filter); ok {
		t.Fatal("child-1 should not see task")
	}
	if _, ok := reg.LookupFor("top-1", "task", filter); !ok {
		t.Fatal("top-1 should see task")
	}
	for _, d := range reg.DefinitionsForSession("child-1", true, filter) {
		if d.Name == "task" {
			t.Fatal("DefinitionsForSession(child-1) must exclude task")
		}
	}
	for _, m := range reg.ToolMetasForSession("child-1", true, filter) {
		if m.Name == "task" {
			t.Fatal("ToolMetasForSession(child-1) must exclude task")
		}
	}
}

func TestRegistryPluginRaceSafety(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "core_read", readOnly: true})
	reg.RegisterPluginTool("plume.collab", pluginTestTool{name: "collab_send", readOnly: false})
	reg.RegisterPluginHook("plume.collab", Hook{Name: "collab-hook"})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				reg.SetPluginEnabled("plume.collab", (i+id)%2 == 0)
				_ = reg.IsPluginEnabled("plume.collab")
				_ = reg.DefinitionsForSession("s1", true, func(_ string, tl Tool) bool { return tl.Definition().Name != "" })
				_ = reg.ToolMetasForSession("s1", true, nil)
				_ = reg.DefinitionsFor(false)
				_, _ = reg.LookupFor("s1", "collab_send", nil)
				_ = reg.Hooks()
			}
		}(g)
	}
	wg.Wait()
}

type pluginTopLevelTool struct {
	pluginTestTool
}

func (pluginTopLevelTool) TopLevelOnly() bool { return true }

func TestRegistryTopLevelAndPluginFilterParity(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool(pluginTopLevelTool{pluginTestTool: pluginTestTool{name: "monitor", readOnly: true}})
	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "task", readOnly: false})
	reg.SyncPrefixedTools("mcp__", []Tool{pluginTestTool{name: "mcp__s__ping", readOnly: true}})

	subDefs := reg.DefinitionsFor(false)
	var subNames []string
	for _, d := range subDefs {
		subNames = append(subNames, d.Name)
	}
	if slices.Contains(subNames, "monitor") || !slices.Contains(subNames, "task") || !slices.Contains(subNames, "mcp__s__ping") {
		t.Fatalf("unexpected non-top-level definitions: %v", subNames)
	}

	reg.RegisterPluginTool("plume.subagents", pluginTestTool{name: "mcp__s__ping", readOnly: true})
	reg.SetPluginEnabled("plume.subagents", false)
	reg.SyncPrefixedTools("mcp__", []Tool{pluginTestTool{name: "mcp__s__ping", readOnly: true}})
	if _, ok := reg.Lookup("mcp__s__ping"); !ok {
		t.Fatal("SyncPrefixedTools refreshed tool must remain enabled even when prior plugin is disabled")
	}
	if _, ok := reg.Lookup("task"); ok {
		t.Fatal("disabled plugin tool task must remain hidden after SyncPrefixedTools")
	}
}

func TestRegistrySyncPrefixedToolsRemovesStaleAndPreservesNonPrefixed(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool(pluginTestTool{name: "read", readOnly: true})
	reg.RegisterTool(pluginTestTool{name: "mcp__srvA__t1", readOnly: true})
	reg.RegisterTool(pluginTestTool{name: "mcp__srvB__t2", readOnly: false})

	reg.SyncPrefixedTools("mcp__", []Tool{
		pluginTestTool{name: "mcp__srvB__t3", readOnly: true},
	})
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("non-prefixed tool must be preserved")
	}
	if _, ok := reg.Lookup("mcp__srvA__t1"); ok {
		t.Fatal("stale mcp__srvA__t1 must be removed")
	}
	if _, ok := reg.Lookup("mcp__srvB__t2"); ok {
		t.Fatal("stale mcp__srvB__t2 must be removed")
	}
	if _, ok := reg.Lookup("mcp__srvB__t3"); !ok {
		t.Fatal("fresh mcp__srvB__t3 must be registered")
	}

	reg.SyncPrefixedTools("mcp__", nil)
	if _, ok := reg.Lookup("mcp__srvB__t3"); ok {
		t.Fatal("all mcp__ tools must be purged when synced with empty slice")
	}
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("non-prefixed tool must survive empty prefix sync")
	}
}
