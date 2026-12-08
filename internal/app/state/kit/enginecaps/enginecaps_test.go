package enginecaps

import (
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/pane"
)

func TestHostModelDefaults(t *testing.T) {
	hostModels := []pane.ComposerModel{
		{},
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		{Id: "chatgpt/gpt-5", ProviderID: "chatgpt", Route: "chatgpt-plan", ManagedBy: "com.plumeai.chatgpt"},
		{Id: "magpie/claude", ProviderID: "magpie", ManagedBy: "Magpie"},
	}

	for _, m := range hostModels {
		if IsExternalEngine(m) {
			t.Fatalf("宿主模型不应判定为外部引擎: %+v", m)
		}
		if got := EffectiveModelMode(m); got != pluginapi.EngineModelModeHostModels {
			t.Fatalf("宿主模型默认模式应为 host_models，got=%q (%+v)", got, m)
		}
		if UsesOwnModels(m) || !UsesHostModels(m) || !CanDirectAPI(m) {
			t.Fatalf("宿主模型模式/直连判定错误: own=%v host=%v direct=%v", UsesOwnModels(m), UsesHostModels(m), CanDirectAPI(m))
		}
		if !SupportsCompact(m) || !SupportsAutoTitle(m) || !SupportsOneshotText(m) ||
			!SupportsRevert(m) || !SupportsFork(m) || !SupportsSteer(m) ||
			!SupportsCWDCommands(m) || !SupportsNativeSubagents(m) ||
			!SupportsContextEstimate(m) || !SupportsIdleCompaction(m) {
			t.Fatalf("宿主模型应默认支持全部宿主原生能力: %+v", m)
		}
		if SupportsMCPBridge(m) || SupportsSessionLock(m) {
			t.Fatalf("宿主模型不应启用外部引擎专属能力: mcpBridge=%v sessionLock=%v", SupportsMCPBridge(m), SupportsSessionLock(m))
		}
		if got := ApprovalGranularity(m); got != pluginapi.EngineApprovalStep {
			t.Fatalf("宿主模型审批粒度应为 step，got=%q", got)
		}
		if IsTurnOnlyApproval(m) || IsReadOnlyApproval(m) {
			t.Fatalf("宿主模型不应命中 turn_only/readonly_only 审批粒度")
		}
		for _, grp := range AllNativeToolGroups() {
			if !HasNativeTool(m, grp) {
				t.Fatalf("宿主模型应具备全部原生工具组，缺失 %q", grp)
			}
		}
		if HasNativeTool(m, "unknown") || HasNativeTool(m, "") {
			t.Fatal("非法或空工具组不应返回 true")
		}
		if missing := MissingNativeTools(m); missing != nil {
			t.Fatalf("宿主模型 MissingNativeTools 应为 nil，got=%v", missing)
		}
	}
}

func TestExternalEngineIdentityAndModelMode(t *testing.T) {
	cases := []struct {
		name       string
		model      pane.ComposerModel
		external   bool
		mode       pluginapi.EngineModelMode
		ownModels  bool
		hostModels bool
		directAPI  bool
	}{
		{
			name:       "by AgentID defaults own_models",
			model:      pane.ComposerModel{AgentID: "codex"},
			external:   true,
			mode:       pluginapi.EngineModelModeOwnModels,
			ownModels:  true,
			hostModels: false,
			directAPI:  false,
		},
		{
			name:       "by PluginID defaults own_models",
			model:      pane.ComposerModel{PluginID: "com.plumeai.agy"},
			external:   true,
			mode:       pluginapi.EngineModelModeOwnModels,
			ownModels:  true,
			hostModels: false,
			directAPI:  false,
		},
		{
			name:       "legacy plugin-engine route alone is no longer treated as external",
			model:      pane.ComposerModel{Route: "plugin-engine"},
			external:   false,
			mode:       pluginapi.EngineModelModeHostModels,
			ownModels:  false,
			hostModels: true,
			directAPI:  true,
		},
		{
			name:       "whitespace identity treated as host",
			model:      pane.ComposerModel{AgentID: "   ", PluginID: "\t", Route: "  "},
			external:   false,
			mode:       pluginapi.EngineModelModeHostModels,
			ownModels:  false,
			hostModels: true,
			directAPI:  true,
		},
		{
			name: "external host_models without API endpoint cannot direct API",
			model: pane.ComposerModel{
				AgentID:         "custom-runner",
				EngineModelMode: pluginapi.EngineModelModeHostModels,
			},
			external:   true,
			mode:       pluginapi.EngineModelModeHostModels,
			ownModels:  false,
			hostModels: true,
			directAPI:  false,
		},
		{
			name: "external host_models with API format can direct API",
			model: pane.ComposerModel{
				AgentID:         "custom-runner",
				EngineModelMode: pluginapi.EngineModelModeHostModels,
				Api:             "openai-chat-completions",
			},
			external:   true,
			mode:       pluginapi.EngineModelModeHostModels,
			ownModels:  false,
			hostModels: true,
			directAPI:  true,
		},
		{
			name: "external host_models with BaseURL can direct API",
			model: pane.ComposerModel{
				PluginID:        "com.vendor.runner",
				EngineModelMode: pluginapi.EngineModelModeHostModels,
				BaseURL:         "https://api.example.com/v1",
			},
			external:   true,
			mode:       pluginapi.EngineModelModeHostModels,
			ownModels:  false,
			hostModels: true,
			directAPI:  true,
		},
		{
			name: "explicit own_models disables direct API even if BaseURL set",
			model: pane.ComposerModel{
				AgentID:         "codex",
				EngineModelMode: pluginapi.EngineModelModeOwnModels,
				BaseURL:         "https://api.example.com/v1",
			},
			external:   true,
			mode:       pluginapi.EngineModelModeOwnModels,
			ownModels:  true,
			hostModels: false,
			directAPI:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsExternalEngine(tc.model); got != tc.external {
				t.Fatalf("IsExternalEngine=%v, want %v", got, tc.external)
			}
			if got := EffectiveModelMode(tc.model); got != tc.mode {
				t.Fatalf("EffectiveModelMode=%q, want %q", got, tc.mode)
			}
			if got := UsesOwnModels(tc.model); got != tc.ownModels {
				t.Fatalf("UsesOwnModels=%v, want %v", got, tc.ownModels)
			}
			if got := UsesHostModels(tc.model); got != tc.hostModels {
				t.Fatalf("UsesHostModels=%v, want %v", got, tc.hostModels)
			}
			if got := CanDirectAPI(tc.model); got != tc.directAPI {
				t.Fatalf("CanDirectAPI=%v, want %v", got, tc.directAPI)
			}
		})
	}
}

func TestExternalEngineBooleanCapabilitiesIsolation(t *testing.T) {
	// 外部引擎零值能力矩阵全部为 false。
	emptyExt := pane.ComposerModel{AgentID: "codex"}
	checks := []struct {
		name  string
		apply func(*pluginapi.EngineCapabilities)
		fn    func(pane.ComposerModel) bool
	}{
		{"Compact", func(c *pluginapi.EngineCapabilities) { c.Compact = true }, SupportsCompact},
		{"AutoTitle", func(c *pluginapi.EngineCapabilities) { c.AutoTitle = true }, SupportsAutoTitle},
		{"OneshotText", func(c *pluginapi.EngineCapabilities) { c.OneshotText = true }, SupportsOneshotText},
		{"Revert", func(c *pluginapi.EngineCapabilities) { c.Revert = true }, SupportsRevert},
		{"Fork", func(c *pluginapi.EngineCapabilities) { c.Fork = true }, SupportsFork},
		{"Steer", func(c *pluginapi.EngineCapabilities) { c.Steer = true }, SupportsSteer},
		{"CWDCommands", func(c *pluginapi.EngineCapabilities) { c.CWDCommands = true }, SupportsCWDCommands},
		{"MCPBridge", func(c *pluginapi.EngineCapabilities) { c.MCPBridge = true }, SupportsMCPBridge},
		{"NativeSubagents", func(c *pluginapi.EngineCapabilities) { c.NativeSubagents = true }, SupportsNativeSubagents},
		{"ContextEstimate", func(c *pluginapi.EngineCapabilities) { c.ContextEstimate = true }, SupportsContextEstimate},
		{"IdleCompaction", func(c *pluginapi.EngineCapabilities) { c.IdleCompaction = true }, SupportsIdleCompaction},
		{"SessionLock", func(c *pluginapi.EngineCapabilities) { c.SessionLock = true }, SupportsSessionLock},
	}

	for _, c := range checks {
		if c.fn(emptyExt) {
			t.Fatalf("零值外部引擎的 %s 应为 false", c.name)
		}
	}

	// 逐项开启单开关，确认严格一对一映射无串线。
	for i, target := range checks {
		m := pane.ComposerModel{AgentID: "codex"}
		target.apply(&m.EngineCaps)
		for j, other := range checks {
			want := i == j
			if got := other.fn(m); got != want {
				t.Fatalf("仅开启 %s 时，%s 返回 %v，期望 %v", target.name, other.name, got, want)
			}
		}
	}
}

func TestApprovalGranularity(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		want     string
		turnOnly bool
		readOnly bool
	}{
		{"empty defaults to step", "", pluginapi.EngineApprovalStep, false, false},
		{"whitespace defaults to step", "   ", pluginapi.EngineApprovalStep, false, false},
		{"explicit step", pluginapi.EngineApprovalStep, pluginapi.EngineApprovalStep, false, false},
		{"turn_only", pluginapi.EngineApprovalTurnOnly, pluginapi.EngineApprovalTurnOnly, true, false},
		{"readonly_only", pluginapi.EngineApprovalReadOnlyOnly, pluginapi.EngineApprovalReadOnlyOnly, false, true},
		{"trimmed turn_only", " turn_only ", pluginapi.EngineApprovalTurnOnly, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := pane.ComposerModel{
				AgentID:    "codex",
				EngineCaps: pluginapi.EngineCapabilities{ApprovalGranularity: tc.raw},
			}
			if got := ApprovalGranularity(m); got != tc.want {
				t.Fatalf("ApprovalGranularity=%q, want %q", got, tc.want)
			}
			if got := IsTurnOnlyApproval(m); got != tc.turnOnly {
				t.Fatalf("IsTurnOnlyApproval=%v, want %v", got, tc.turnOnly)
			}
			if got := IsReadOnlyApproval(m); got != tc.readOnly {
				t.Fatalf("IsReadOnlyApproval=%v, want %v", got, tc.readOnly)
			}
		})
	}
}

func TestNativeToolsAndMissingNativeTools(t *testing.T) {
	all := AllNativeToolGroups()
	if len(all) != pluginapi.MaxEngineNativeTools {
		t.Fatalf("标准原生工具组数应为 %d，got=%d", pluginapi.MaxEngineNativeTools, len(all))
	}
	// 修改返回切片不应污染包级定义。
	all[0] = "mutated"
	if fresh := AllNativeToolGroups(); fresh[0] != "fs" {
		t.Fatalf("AllNativeToolGroups 必须返回独立副本，got=%v", fresh)
	}

	// 空声明外部引擎缺失全部 8 组，按固定顺序返回。
	none := pane.ComposerModel{AgentID: "minimal"}
	if got := MissingNativeTools(none); !slices.Equal(got, AllNativeToolGroups()) {
		t.Fatalf("空声明外部引擎 MissingNativeTools=%v, want %v", got, AllNativeToolGroups())
	}

	// 部分声明支持大小写与首尾空白归一化，并过滤非法组名。
	partial := pane.ComposerModel{
		AgentID:     "codex",
		NativeTools: []string{" FS ", "Shell", "search", "web", "invalid_group"},
	}
	if !HasNativeTool(partial, "fs") || !HasNativeTool(partial, "SHELL") || !HasNativeTool(partial, " web ") {
		t.Fatal("HasNativeTool 应支持大小写与空白归一化")
	}
	if HasNativeTool(partial, "monitor") || HasNativeTool(partial, "invalid_group") || HasNativeTool(partial, "") {
		t.Fatal("未声明或非法工具组应返回 false")
	}
	wantMissing := []string{"monitor", "subagents", "interaction", "schedule"}
	if got := MissingNativeTools(partial); !slices.Equal(got, wantMissing) {
		t.Fatalf("MissingNativeTools=%v, want %v", got, wantMissing)
	}

	// 声明齐备返回 nil。
	full := pane.ComposerModel{
		AgentID:     "full-engine",
		NativeTools: AllNativeToolGroups(),
	}
	if got := MissingNativeTools(full); got != nil {
		t.Fatalf("全量声明外部引擎 MissingNativeTools 应为 nil，got=%v", got)
	}
}
