// settings_extensions_test.go 回归验证设置子页宿主接线、默认模型集中管理页（5 项全覆盖）与常规页去重。
package dialog

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/dialog/defaultmodels"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	toolsext "plume/internal/core/agent/tools/ext"
	corememory "plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestMemorySettingsHostPassesProjects(t *testing.T) {
	v := &view{
		App: &state.App{
			Projects: []project.Project{
				{ID: "p1", Name: "Plume", Path: "/tmp/plume"},
			},
		},
	}

	host := v.memorySettingsHost()
	if len(host.Projects) != 1 || host.Projects[0].Name != "Plume" {
		t.Fatalf("应正确透传项目列表：%+v", host.Projects)
	}
}

func TestDefaultModelsSectionIntegratesAllFiveModelsAndRemovesGeneralDuplicates(t *testing.T) {
	memStore := corememory.NewStore(t.TempDir(), nil)
	imgTrue := true
	var savedSideModel string
	sideEnabled := true

	v := &view{
		App: &state.App{
			RT: &state.Runtime{
				ExtBundle: &toolsext.Bundle{
					Memory: memStore,
				},
			},
			Settings: state.SettingsUIState{
				SettingsOpen:    true,
				SettingsSection: state.SecDefaultModels,
			},
			Providers: []llm.ProviderConfig{
				{
					ID: "openai", Name: "OpenAI", Enabled: true,
					Models: []llm.ProviderModel{
						{ModelID: "gpt-5-mini", Name: "GPT-5 Mini", ContextWindow: 400000},
						{ModelID: "gpt-image-1", Name: "GPT Image 1", ImageOutput: &imgTrue},
					},
				},
				{
					ID: "anthropic", Name: "Anthropic", Enabled: true,
					Models: []llm.ProviderModel{
						{ModelID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", ContextWindow: 200000},
					},
				},
			},
			Models: []state.ComposerModel{
				{Id: "anthropic/claude-haiku-4-5", ModelID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic", Window: "200K"},
				{Id: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "400K"},
			},
		},
		host: &Host{
			Providers: &setproviders.Host{
				SyncSessionModelAndEffortOnSwitch: func() {},
			},
			SideChatDefaultModel: func() (string, bool) { return savedSideModel, sideEnabled },
			SetSideChatDefaultModel: func(id string) error {
				savedSideModel = id
				return nil
			},
		},
	}

	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(24)).Children(func() {
			v.buildDefaultModelsSettingsPage(p, m)
		})
		v.buildExtSettingsOverlays(p)
	}, 760, 760)
	tester.Frame()

	if v.hasExtSettingsChildOverlay() {
		t.Fatal("初始未展开任何模型弹层时不应标记存在子浮层")
	}

	clickTrigger := func(label string) {
		t.Helper()
		for _, info := range tester.AccessAll() {
			if info.Name == label && (info.Role == ui.RoleButton || info.Role == ui.RoleComboBox) {
				tester.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
				return
			}
		}
		t.Fatalf("找不到模型选择器触发按钮 %q，access=%+v", label, tester.AccessAll())
	}

	// 1. 默认对话模型 -> GPT-5 Mini
	clickTrigger(m.SettingsDefaultChatModelTitle())
	tester.Frame()
	if v.defaultModelsState().ActiveSlot() != defaultmodels.SlotChat || !v.hasExtSettingsChildOverlay() {
		t.Fatal("点击默认对话模型触发器应打开弹层并登记为子浮层")
	}
	if err := tester.Click(m.SettingsDefaultChatModelTitle() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("选择默认对话模型失败：%v", err)
	}
	tester.Frame()
	if v.Prefs.Model != "openai/gpt-5-mini" {
		t.Fatalf("选中默认对话模型后应保存 Prefs.Model，got=%q", v.Prefs.Model)
	}

	// 2. 默认生图模型 -> GPT Image 1
	clickTrigger(m.SettingsImageModelTitle())
	tester.Frame()
	if err := tester.Click(m.SettingsImageModelTitle() + " · GPT Image 1"); err != nil {
		t.Fatalf("选择默认生图模型失败：%v", err)
	}
	tester.Frame()
	if v.Prefs.ImageModel != "openai/gpt-image-1" {
		t.Fatalf("选中默认生图模型后应保存 Prefs.ImageModel，got=%q", v.Prefs.ImageModel)
	}

	// 3. 自动标题模型 -> GPT-5 Mini
	clickTrigger(m.SettingsTitleModel())
	tester.Frame()
	if err := tester.Click(m.SettingsTitleModel() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("选择自动标题模型失败：%v", err)
	}
	tester.Frame()
	if v.Prefs.TitleModel != "openai/gpt-5-mini" {
		t.Fatalf("选中自动标题模型后应保存 Prefs.TitleModel，got=%q", v.Prefs.TitleModel)
	}

	// 4. 记忆整理模型 -> Claude Haiku 4.5（验证落盘且保留 3 个默认开关）
	clickTrigger(m.SettingsMemoryModelTitle())
	tester.Frame()
	if err := tester.Click(m.SettingsMemoryModelTitle() + " · Claude Haiku 4.5"); err != nil {
		t.Fatalf("选择记忆整理模型失败：%v", err)
	}
	tester.Frame()
	memCfg, err := memStore.Settings()
	if err != nil || memCfg.SummarizeModel != "anthropic/claude-haiku-4-5" || !memCfg.UserEnabled || !memCfg.ProjectEnabled {
		t.Fatalf("记忆整理模型应落盘并保留默认记忆开关：err=%v cfg=%+v", err, memCfg)
	}

	// 5. 侧边聊天默认模型 -> Claude Haiku 4.5
	clickTrigger(m.SettingsSideChatModelTitle())
	tester.Frame()
	if err := tester.Click(m.SettingsSideChatModelTitle() + " · Claude Haiku 4.5"); err != nil {
		t.Fatalf("选择侧边聊天默认模型失败：%v", err)
	}
	tester.Frame()
	if savedSideModel != "anthropic/claude-haiku-4-5" || v.hasExtSettingsChildOverlay() {
		t.Fatalf("侧边聊天默认模型应写入并收起弹层：saved=%q childOverlay=%v", savedSideModel, v.hasExtSettingsChildOverlay())
	}

	// 6. 验证原「常规」页不再出现自动标题模型和默认生图模型。
	genApp := newNarrowSettingsApp(t)
	genApp.Providers = v.Providers
	genApp.Models = v.Models
	genTester, _ := renderSettingsAt(t, genApp, state.SecGeneral, 960, 800)
	if genTester.HasText(m.SettingsTitleModel()) {
		t.Fatalf("常规页不应再渲染「%s」", m.SettingsTitleModel())
	}
	if genTester.HasText(m.SettingsImageModelTitle()) {
		t.Fatalf("常规页不应再渲染「%s」", m.SettingsImageModelTitle())
	}
	assertCleanDialogInternalSignals(t, tester)
	assertCleanDialogInternalSignals(t, genTester)
}
