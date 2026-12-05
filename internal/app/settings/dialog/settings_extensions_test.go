// settings_extensions_test.go 回归验证设置子页宿主接线（含记忆设置页的可用模型列表透传）。
package dialog

import (
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/workspace/project"
)

func TestMemorySettingsHostPassesAvailableModels(t *testing.T) {
	v := &view{
		App: &state.App{
			Projects: []project.Project{
				{ID: "p1", Name: "Plume", Path: "/tmp/plume"},
			},
			Models: []state.ComposerModel{
				{Id: "anthropic/claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic"},
				{Id: "   ", Name: "EmptyIDShouldBeSkipped", Provider: "Unknown"},
				{Id: "openai/gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI"},
			},
		},
	}

	host := v.memorySettingsHost(nil)
	if len(host.Projects) != 1 || host.Projects[0].Name != "Plume" {
		t.Fatalf("应正确透传项目列表：%+v", host.Projects)
	}
	if len(host.Models) != 2 {
		t.Fatalf("应过滤空 ID 并透传 2 个可用模型，got=%+v", host.Models)
	}
	if host.Models[0].ID != "anthropic/claude-haiku-4-5" || host.Models[0].Name != "Claude Haiku 4.5" || host.Models[0].Provider != "Anthropic" {
		t.Fatalf("首个模型映射异常：%+v", host.Models[0])
	}
	if host.Models[1].ID != "openai/gpt-5-mini" || host.Models[1].Name != "GPT-5 Mini" || host.Models[1].Provider != "OpenAI" {
		t.Fatalf("第二个模型映射异常：%+v", host.Models[1])
	}
}
