// settings_extensions_test.go 回归验证设置子页宿主接线（含记忆设置页的可用模型列表透传）。
package dialog

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestMemorySettingsHostPassesAvailableModels(t *testing.T) {
	v := &view{
		App: &state.App{
			Projects: []project.Project{
				{ID: "p1", Name: "Plume", Path: "/tmp/plume"},
			},
			Models: []state.ComposerModel{
				{Id: "anthropic/claude-haiku-4-5", ModelID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic", Window: "200K"},
				{Id: "   ", Name: "EmptyIDShouldBeSkipped", Provider: "Unknown"},
				{Id: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "400K"},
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
	if host.Models[0].ID != "anthropic/claude-haiku-4-5" || host.Models[0].ModelID != "claude-haiku-4-5" || host.Models[0].Name != "Claude Haiku 4.5" || host.Models[0].Provider != "Anthropic" || host.Models[0].Window != "200K" {
		t.Fatalf("首个模型映射异常：%+v", host.Models[0])
	}
	if host.Models[1].ID != "openai/gpt-5-mini" || host.Models[1].ModelID != "gpt-5-mini" || host.Models[1].Name != "GPT-5 Mini" || host.Models[1].Provider != "OpenAI" || host.Models[1].Window != "400K" {
		t.Fatalf("第二个模型映射异常：%+v", host.Models[1])
	}
}

func TestGeneralTitleModelUsesSharedModelPicker(t *testing.T) {
	v := &view{
		App: &state.App{
			SettingsUIState: state.SettingsUIState{
				SettingsOpen:    true,
				SettingsSection: state.SecGeneral,
			},
			Models: []state.ComposerModel{
				{Id: "anthropic/claude-haiku-4-5", ModelID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic", Window: "200K"},
				{Id: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "400K"},
			},
		},
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-CN")

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(24).Children(func() {
			v.buildTitleModelRow(c, p, m)
		})
		v.buildExtSettingsOverlays(c, p)
	}, 720, 600)
	tester.Frame()

	if v.hasExtSettingsChildOverlay() {
		t.Fatal("未展开标题模型弹层时不应标记存在子浮层")
	}
	clicked := false
	for _, info := range tester.AccessAll() {
		if info.Name == m.SettingsTitleModel() && (info.Role == ui.RoleButton || info.Role == ui.RoleComboBox) {
			tester.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatalf("找不到自动标题模型触发按钮，access=%+v", tester.AccessAll())
	}
	tester.Frame()
	if !v.titleModelPickerState().Open || !v.hasExtSettingsChildOverlay() {
		t.Fatal("点击自动标题模型触发器后应打开共享弹层并登记为子浮层")
	}
	if err := tester.Click(m.SettingsTitleModel() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("在共享模型弹层中选择 GPT-5 Mini 失败：%v", err)
	}
	tester.Frame()
	if v.Prefs.TitleModel != "openai/gpt-5-mini" || v.titleModelPickerState().Open {
		t.Fatalf("选中后应保存 TitleModel 并关闭弹层：titleModel=%q open=%v", v.Prefs.TitleModel, v.titleModelPickerState().Open)
	}
}
