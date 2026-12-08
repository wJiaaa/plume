package pane

import (
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
)

func TestComposerModelEngineMetadataFields(t *testing.T) {
	// 宿主直连模型保持零值引擎元数据。
	host := ComposerModel{
		Id:         "openai/gpt-5",
		ProviderID: "openai",
		ModelID:    "gpt-5",
		Api:        llm.APIOpenAIChat,
	}
	if host.AgentID != "" || host.PluginID != "" || host.EngineModelMode != "" ||
		host.EngineIcon != "" || len(host.NativeTools) != 0 ||
		host.EngineCaps != (pluginapi.EngineCapabilities{}) {
		t.Fatalf("宿主直连模型零值引擎元数据不匹配: %+v", host)
	}

	// 外部引擎模型显式携带完整能力矩阵与原生工具组。
	ext := ComposerModel{
		Id:              "eng-codex/gpt-5-codex",
		ProviderID:      "eng-codex",
		ModelID:         "gpt-5-codex",
		Route:           llm.ProviderRoutePluginEngine,
		ManagedBy:       "com.plumeai.codex",
		AgentID:         "codex",
		PluginID:        "com.plumeai.codex",
		EngineModelMode: pluginapi.EngineModelModeOwnModels,
		EngineIcon:      "terminal",
		EngineCaps: pluginapi.EngineCapabilities{
			Compact:             true,
			AutoTitle:           true,
			Revert:              true,
			MCPBridge:           true,
			SessionLock:         true,
			ApprovalGranularity: pluginapi.EngineApprovalTurnOnly,
		},
		NativeTools: []string{"fs", "shell", "search"},
	}
	if ext.AgentID != "codex" || ext.PluginID != "com.plumeai.codex" {
		t.Fatalf("引擎身份字段不匹配: agent=%q plugin=%q", ext.AgentID, ext.PluginID)
	}
	if ext.EngineModelMode != pluginapi.EngineModelModeOwnModels || ext.EngineIcon != "terminal" {
		t.Fatalf("引擎模式或图标字段不匹配: mode=%q icon=%q", ext.EngineModelMode, ext.EngineIcon)
	}
	if !ext.EngineCaps.Compact || !ext.EngineCaps.SessionLock ||
		ext.EngineCaps.ApprovalGranularity != pluginapi.EngineApprovalTurnOnly {
		t.Fatalf("引擎能力字段不匹配: %+v", ext.EngineCaps)
	}
	if !slices.Equal(ext.NativeTools, []string{"fs", "shell", "search"}) {
		t.Fatalf("原生工具组字段不匹配: %v", ext.NativeTools)
	}
}
