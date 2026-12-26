package dialog_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/llm/anthropic"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/llm/openai"
)

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSettingsModelsEmptyAndAddProviderFlow(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.tester.Frame()
	h.settle()

	if !h.tester.HasText("还没有配置模型供应商") {
		t.Fatal("未配置供应商且未连 Magpie 时应展示空状态")
	}

	// 打开添加供应商弹窗
	if err := h.tester.Click("添加第一个供应商"); err != nil {
		t.Fatalf("点击添加第一个供应商失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if h.app.Settings.SettingsModels.AddModal == nil {
		t.Fatal("应打开添加供应商弹窗")
	}
	h.app.Settings.SettingsModels.AddModal.Name = "OpenAI"
	h.app.Settings.SettingsModels.AddModal.BaseURL = "https://api.openai.com/v1"
	h.app.Settings.SettingsModels.AddModal.Api = llm.APIOpenAIResponses
	h.app.Settings.SettingsModels.AddModal.ApiKey = "sk-test-openai"
	h.app.Settings.SettingsModels.AddModal.AutoFetch = false
	h.app.Settings.SettingsModels.BumpPageRev()
	h.tester.Frame()
	h.settle()

	if err := h.tester.Click("添加供应商"); err != nil {
		t.Fatalf("提交添加供应商失败: %v", err)
	}
	h.tester.Frame()
	h.settle()

	if len(h.app.Providers) != 1 || h.app.Providers[0].ID != "openai" {
		t.Fatalf("添加后供应商列表异常: %+v", h.app.Providers)
	}
	// 确认已落盘到 providers.json
	loaded, err := llm.LoadProviders(h.app.DataDir)
	if err != nil || len(loaded) != 1 || loaded[0].API != llm.APIOpenAIResponses {
		t.Fatalf("Reload providers = %+v, err=%v", loaded, err)
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsModelsMultiProviderEditorFetchTestAndDialogs(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.ProviderHTTPClient = &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/models":
			return testHTTPResponse(http.StatusOK, `{"data":[{"id":"gpt-5.2-codex"},{"id":"o3-pro"},{"id":"gpt-4.1-mini"}]}`), nil
		case "/v1/chat/completions":
			return testHTTPResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
		default:
			return testHTTPResponse(http.StatusOK, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5}}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"), nil
		}
	})}

	// 预置 OpenAI、Anthropic 两个自有供应商 + 一个外部插件托管的 Magpie 供应商（只读连接）
	if err := setproviders.AddProvider(&h.app.App, &h.app.providersHost, "OpenAI", "https://api.openai.com/v1", llm.APIOpenAIChat, "sk-openai", false); err != nil {
		t.Fatal(err)
	}
	setproviders.SaveProviderModel(&h.app.App, &h.app.providersHost, "openai", catalog.DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex"), "")
	setproviders.SaveProviderModel(&h.app.App, &h.app.providersHost, "openai", catalog.DefaultProviderModel("https://api.openai.com/v1", "o3-pro"), "")

	if err := setproviders.AddProvider(&h.app.App, &h.app.providersHost, "Anthropic", "https://api.anthropic.com", llm.APIAnthropicMessages, "sk-ant", false); err != nil {
		t.Fatal(err)
	}
	claudeSonnet := catalog.DefaultProviderModel("https://api.anthropic.com", "claude-sonnet-4-5-20250929")
	claudeSonnet.Name = "Claude Sonnet 4.5"
	setproviders.SaveProviderModel(&h.app.App, &h.app.providersHost, "anthropic", claudeSonnet, "")

	h.app.PluginProviders = []llm.ProviderConfig{{
		ID:                 "magpie",
		Name:               "Magpie",
		API:                llm.APIAnthropicMessages,
		BaseURL:            "http://127.0.0.1:1",
		Enabled:            true,
		ManagedBy:          "com.plumeai.magpie",
		ReadOnlyConnection: true,
		Models: []llm.ProviderModel{
			{ModelID: "google/gemini-2.5-pro", Name: "Gemini 2.5 Pro", ContextWindow: 1_000_000},
		},
	}}
	setproviders.RebuildModels(&h.app.App, &h.app.providersHost)
	setproviders.SetDefaultModelID(&h.app.App, &h.app.providersHost, "openai/gpt-5.2-codex")
	setproviders.SelectSettingsProvider(&h.app.App, "openai")

	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.tester.Frame()
	h.settle()

	// 1. 测试供应商连接与单模型测速（走内存 mock RoundTripper）
	if err := h.tester.Click("测试连接"); err != nil {
		t.Fatalf("点击测试连接失败: %v", err)
	}
	h.applyUntil("供应商连接测试完成", func() bool {
		_, ok := h.app.Settings.SettingsModels.ProviderTestResults["openai"]
		return ok
	})
	h.tester.Frame()
	h.settle()
	if res := h.app.Settings.SettingsModels.ProviderTestResults["openai"]; !res.OK {
		t.Fatalf("供应商测试应成功，得到: %+v", res)
	}

	if err := h.tester.Click("测试此模型 gpt-5.2-codex"); err != nil {
		t.Fatalf("点击单模型测试失败: %v", err)
	}
	h.applyUntil("单模型测试完成", func() bool {
		_, ok := h.app.Settings.SettingsModels.ModelTestResults["openai/gpt-5.2-codex"]
		return ok
	})
	h.tester.Frame()
	h.settle()

	// 深色模式 + 窄窗口无崩溃渲染验证
	h.app.setThemeSource(mygo.ThemeDark)
	h.tester.Resize(720, 640)
	h.tester.Frame()
	h.settle()

	h.app.setThemeSource(mygo.ThemeLight)
	h.tester.Resize(1240, 760)
	h.tester.Frame()
	h.settle()

	// 2. 拉取模型弹窗（从 mock /v1/models 发现 gpt-4.1-mini 并应用）
	if err := h.tester.Click("拉取模型"); err != nil {
		t.Fatalf("点击拉取模型失败: %v", err)
	}
	h.applyUntil("拉取模型列表完成", func() bool {
		return h.app.Settings.SettingsModels.FetchModal != nil
	})
	h.tester.Frame()
	h.settle()

	// 端点新列出的模型一开始就勾着（对齐 Electron），直接应用即加入。
	if err := h.tester.Click("添加 1 个"); err != nil {
		t.Fatalf("应用拉取模型变更失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if idx := h.app.ModelIndexByID("openai/gpt-4.1-mini"); idx < 0 {
		t.Fatal("应用变更后 openai/gpt-4.1-mini 应进入全局可用模型列表")
	}

	// 3. 点击模型行打开模型编辑器弹窗并保存别名修改
	if err := h.tester.Click("编辑模型 o3-pro"); err != nil {
		t.Fatalf("打开模型编辑器失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if h.app.Settings.SettingsModels.ModelModal == nil {
		t.Fatal("应打开模型编辑器弹窗")
	}
	h.app.Settings.SettingsModels.ModelModal.Name = "o3 Pro Reasoning"
	h.app.Settings.SettingsModels.BumpPageRev()
	h.tester.Frame()
	h.settle()

	if err := h.tester.Click("保存"); err != nil {
		t.Fatalf("保存模型编辑失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if idx := h.app.ModelIndexByID("openai/o3-pro"); idx < 0 || h.app.Models[idx].Name != "o3 Pro Reasoning" {
		t.Fatalf("保存后模型别名未更新: %+v", h.app.Models)
	}

	// 4. 切换到托管 Magpie 供应商视图
	if err := h.tester.Click("Magpie"); err != nil {
		t.Fatalf("切换到 Magpie 失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if !h.tester.HasText("google/gemini-2.5-pro") {
		t.Fatal("Magpie 托管页应展示其同步模型")
	}

	// 5. 切回 OpenAI 并测试批量选择删除与多协议模型分发
	setproviders.SelectSettingsProvider(&h.app.App, "openai")
	h.tester.Frame()
	h.settle()

	if err := h.tester.Click("选择"); err != nil {
		t.Fatalf("进入批量选择模式失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if err := h.tester.Click("选择 gpt-4.1-mini"); err != nil {
		t.Fatalf("勾选 gpt-4.1-mini 失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if err := h.tester.Click("删除已选 (1)"); err != nil {
		t.Fatalf("点击删除已选失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if err := h.tester.Click("删除"); err != nil {
		t.Fatalf("确认批量删除失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if idx := h.app.ModelIndexByID("openai/gpt-4.1-mini"); idx >= 0 {
		t.Fatal("批量删除后 openai/gpt-4.1-mini 不应再存在")
	}

	// 6. 验证多协议 createTurnModel 分发：OpenAI 走 OpenAIChat，Anthropic 走 Anthropic
	openAIModel := h.app.Models[h.app.ModelIndexByID("openai/gpt-5.2-codex")]
	if _, ok := setproviders.CreateTurnModel(&h.app.App, openAIModel).(*openai.OpenAIChat); !ok {
		t.Fatalf("openai-chat-completions 应构造 *llm.OpenAIChat，实际 %T", setproviders.CreateTurnModel(&h.app.App, openAIModel))
	}
	antModel := h.app.Models[h.app.ModelIndexByID("anthropic/claude-sonnet-4-5-20250929")]
	if _, ok := setproviders.CreateTurnModel(&h.app.App, antModel).(*anthropic.Anthropic); !ok {
		t.Fatalf("anthropic-messages 应构造 *llm.Anthropic，实际 %T", setproviders.CreateTurnModel(&h.app.App, antModel))
	}

	// 7. 验证英文 locale 正常渲染
	h.tester.SetLocale("en")
	h.tester.Frame()
	h.settle()
	if !h.tester.HasText("Add provider") {
		t.Fatal("英文界面应显示 Add provider")
	}
	assertCleanDialogTestSignals(t, h.tester)
}
