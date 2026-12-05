// plugins_test.go 使用 ui.NewTester 无头验证「设置 › 插件」页的内置+外部列表展示、热启停开关、内联设置面板、空态与亮暗主题渲染。
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type testTool struct{ name string }

func (t testTool) Definition() llm.ToolDefinition { return llm.ToolDefinition{Name: t.name} }
func (t testTool) ReadOnly() bool                 { return true }
func (t testTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{}
}

type testPlugin struct {
	manifest     stateplugins.BuiltinManifest
	tools        []agent.Tool
	settingsText string
	failActivate error
}

func (p *testPlugin) Manifest() stateplugins.BuiltinManifest { return p.manifest }
func (p *testPlugin) Activate(_ stateplugins.HostContext) error {
	return p.failActivate
}
func (p *testPlugin) Deactivate(_ context.Context) error   { return nil }
func (p *testPlugin) AgentTools() []agent.Tool             { return p.tools }
func (p *testPlugin) AgentHooks() []agent.Hook             { return nil }
func (p *testPlugin) AllowToolForSession(_, _ string) bool { return true }

type configurableTestPlugin struct {
	testPlugin
}

func (p *configurableTestPlugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, _ locales.Messages) {
	ui.Text(c.Key("stub-settings-body-"+p.manifest.ID), p.settingsText).FontSize(theme.FontCaption).TextColor(pal.Ink)
}

func TestPluginsSettingsPageRenderToggleSettingsAndThemes(t *testing.T) {
	reg := stateplugins.NewRegistry()
	pSplit := &configurableTestPlugin{
		testPlugin: testPlugin{
			manifest: stateplugins.BuiltinManifest{
				ID:             "plume.split-view",
				Version:        "1.0.0",
				Name:           func(locales.Messages) string { return "双会话分屏" },
				Desc:           func(locales.Messages) string { return "并排打开两个独立会话窗格" },
				Category:       stateplugins.CategoryWorkspace,
				Icon:           icons.Columns,
				DefaultEnabled: true,
				CanDisable:     true,
			},
			tools:        []agent.Tool{testTool{name: "split_open"}, testTool{name: "split_swap"}},
			settingsText: "分屏默认比例配置表单",
		},
	}
	pCore := &testPlugin{
		manifest: stateplugins.BuiltinManifest{
			ID:             "plume.core-guard",
			Version:        "1.0.0",
			Name:           func(locales.Messages) string { return "核心安全底座" },
			Desc:           func(locales.Messages) string { return "不可停用的内置能力" },
			Category:       stateplugins.CategoryExtension,
			DefaultEnabled: true,
			CanDisable:     false,
		},
	}
	if err := reg.Register(pSplit); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(pCore); err != nil {
		t.Fatal(err)
	}
	if err := reg.ActivateAll(nil); err != nil {
		t.Fatal(err)
	}
	reg.SetExternalProvider(func() []stateplugins.PluginOverview {
		return []stateplugins.PluginOverview{
			{
				ID:        "vendor.ext-denied",
				Name:      "External Sandbox Tool",
				Version:   "0.9.0",
				Source:    stateplugins.SourceExternal,
				Status:    stateplugins.StatusUnavailable,
				Reason:    "isolation_unavailable: sandbox disabled",
				ToolCount: 1,
			},
			{
				ID:        "vendor.ext-ready",
				Name:      "External Ready Tool",
				Version:   "1.2.0",
				Source:    stateplugins.SourceExternal,
				Status:    stateplugins.StatusEnabled,
				ToolCount: 3,
			},
		}
	})

	pref := prefs.Preferences{}
	st := StateFor(new(any))
	m := locales.In("zh-Hans")
	dark := false
	toggleCalls := 0

	host := Host{
		Reduced: true,
		Catalog: reg.Catalog,
		SetEnabled: func(pluginID string, enabled bool) error {
			toggleCalls++
			if err := reg.SetEnabled(pluginID, enabled, nil); err != nil {
				return err
			}
			pref.SetPluginEnabled(pluginID, enabled)
			return nil
		},
		BuildSettingsBody: func(pluginID string, c *ui.Context, p theme.Palette, msg locales.Messages) bool {
			sc := reg.SettingsContributorFor(pluginID)
			if sc == nil {
				return false
			}
			sc.BuildSettingsBody(c, p, msg)
			return true
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.Hex("#3B82F6"), 0)
		ui.Scroll(c.Key("test-scroll")).Fill().Children(func() {
			BuildPage(c, p, m, st, host)
		})
	}, 760, 720)

	// 1. 首帧验证内置+外部列表、状态、工具数与 isolation_unavailable 原因徽标。
	tester.Frame()
	for _, want := range []string{
		m.SettingsPluginsTitle(),
		m.SettingsPluginsSectionBuiltin(),
		m.SettingsPluginsSectionExternal(),
		"双会话分屏",
		"核心安全底座",
		m.SettingsPluginsAlwaysOn(),
		m.SettingsPluginsToolCount(2),
		"External Sandbox Tool",
		"isolation_unavailable",
		m.SettingsPluginsReasonIsolation(),
		"External Ready Tool",
		m.SettingsPluginsReadOnly(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("插件设置页缺少预期文本 %q，实际文本：%q", want, tester.Texts())
		}
	}

	// 2. 点击「配置」展开 SettingsContributor 原生配置区，再次点击收起。
	if tester.HasText("分屏默认比例配置表单") {
		t.Fatal("未展开配置前不应渲染插件专属配置表单")
	}
	if err := tester.Click(m.SettingsPluginsConfigure()); err != nil {
		t.Fatalf("点击配置按钮失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText("分屏默认比例配置表单") || !tester.HasText(m.SettingsPluginsConfigTitle()) {
		t.Fatalf("展开配置后应渲染 SettingsContributor 内容，实际文本：%q", tester.Texts())
	}
	if err := tester.Click(m.SettingsPluginsHideConfig()); err != nil {
		t.Fatalf("点击收起配置失败: %v", err)
	}
	tester.Frame()
	if tester.HasText("分屏默认比例配置表单") {
		t.Fatal("收起配置后应隐藏插件专属配置表单")
	}

	// 3. 点击开关热停用内置插件，验证状态、偏好同步；再点击重新启用。
	switchLabel := m.SettingsPluginsToggleLabel("双会话分屏")
	if err := tester.Click(switchLabel); err != nil {
		t.Fatalf("点击内置插件开关失败: %v", err)
	}
	tester.Frame()
	if toggleCalls != 1 || reg.IsEnabled("plume.split-view") || pref.PluginEnabled("plume.split-view", true) {
		t.Fatalf("停用后注册表与偏好应同步为 false: calls=%d enabled=%v pref=%v",
			toggleCalls, reg.IsEnabled("plume.split-view"), pref.PluginEnabled("plume.split-view", true))
	}

	// 模拟重新启用失败：展示内联错误横幅。
	pSplit.failActivate = errors.New("backend missing")
	if err := tester.Click(switchLabel); err != nil {
		t.Fatalf("再次点击开关失败: %v", err)
	}
	tester.Frame()
	if st.Error == "" || !tester.HasText("backend missing") {
		t.Fatalf("启用失败应内联展示错误横幅，st.Error=%q texts=%q", st.Error, tester.Texts())
	}

	// 恢复后再次点击开关启用成功，错误清空。
	pSplit.failActivate = nil
	if err := tester.Click(switchLabel); err != nil {
		t.Fatalf("恢复后点击开关失败: %v", err)
	}
	tester.Frame()
	if !reg.IsEnabled("plume.split-view") || !pref.PluginEnabled("plume.split-view", false) || st.Error != "" {
		t.Fatalf("恢复启用失败: enabled=%v pref=%v err=%q", reg.IsEnabled("plume.split-view"), pref.PluginEnabled("plume.split-view", false), st.Error)
	}

	// 4. 切换暗色主题多帧渲染无 panic。
	dark = true
	tester.Frame()
	tester.Frame()
	dark = false
	tester.Frame()
}

func TestPluginsSettingsPageEmptyExternalAndEnglish(t *testing.T) {
	st := StateFor(new(any))
	m := locales.In("en")
	host := Host{
		Reduced: true,
		Catalog: func(locales.Messages) []stateplugins.PluginOverview { return nil },
	}
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(true, ui.Hex("#3B82F6"), 0)
		BuildPage(c, p, m, st, host)
	}, 720, 600)

	tester.Frame()
	for _, want := range []string{
		m.SettingsPluginsSectionBuiltin(),
		m.SettingsPluginsSectionExternal(),
		m.SettingsPluginsEmptyBuiltin(),
		m.SettingsPluginsEmptyExternal(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("英文空态插件页缺少 %q，实际文本：%q", want, tester.Texts())
		}
	}
}
