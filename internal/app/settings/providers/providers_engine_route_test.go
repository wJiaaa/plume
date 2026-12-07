// providers_engine_route_test.go 验证外部插件执行引擎路由在设置/模型桥接层的完整防误调与合并行为。
package providers_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	coreproviders "plume/internal/core/providers"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type staticEngineSource struct {
	id    string
	items []llm.ProviderConfig
}

func (s *staticEngineSource) ID() string                                  { return s.id }
func (s *staticEngineSource) List() ([]llm.ProviderConfig, error)         { return s.items, nil }
func (s *staticEngineSource) Save(llm.ProviderConfig) error               { return nil }
func (s *staticEngineSource) Remove(string) error                         { return nil }
func (s *staticEngineSource) OnFailure(string, llm.Failure) (bool, error) { return false, nil }

func newEngineRouteTestApp(t *testing.T) (*state.App, *atomic.Int32) {
	t.Helper()
	imgTrue := true
	thinkingRaw := json.RawMessage(`[{"id":"low","label":"Low"},{"id":"high","label":"High","isDefault":true}]`)

	reg := coreproviders.NewRegistry(nil)
	err := reg.RegisterSource(&staticEngineSource{
		id: "ext.runner",
		items: []llm.ProviderConfig{{
			ID:      "ext-engine",
			Name:    "External Engine",
			API:     llm.APIOpenAIResponses,
			BaseURL: "https://placeholder.invalid/v1",
			APIKey:  "sk-should-strip",
			Enabled: true,
			Route:   llm.ProviderRoutePluginEngine,
			Models: []llm.ProviderModel{
				{
					ModelID:          "eng-chat",
					Name:             "Engine Chat",
					ContextWindow:    256000,
					MaxOutputTokens:  16384,
					SupportsThinking: true,
					SupportsImages:   true,
					SupportsTools:    true,
					ThinkingOptions:  thinkingRaw,
				},
				{
					ModelID:     "eng-image",
					Name:        "Engine Image",
					ImageOutput: &imgTrue,
				},
			},
		}},
	})
	if err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}

	var httpCalls atomic.Int32
	a := &state.App{
		RT:               &state.Runtime{},
		Prefs:            state.DefaultPreferences(),
		ProviderRegistry: reg,
		ProviderHTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return nil, errors.New("unexpected http request for plugin-engine: " + r.URL.String())
		})},
	}
	setproviders.SyncPluginProviders(a, &setproviders.Host{})
	return a, &httpCalls
}

func TestSyncPluginProvidersMergesEngineModels(t *testing.T) {
	a, _ := newEngineRouteTestApp(t)

	if len(a.PluginProviders) != 1 {
		t.Fatalf("预期同步 1 个插件供应商，实际 %d", len(a.PluginProviders))
	}
	plug := a.PluginProviders[0]
	if plug.Route != llm.ProviderRoutePluginEngine || plug.ManagedBy != "ext.runner" || !plug.ReadOnlyConnection || plug.APIKey != "" {
		t.Fatalf("同步后的插件引擎供应商字段不符：%+v", plug)
	}

	if len(a.Models) != 1 {
		t.Fatalf("预期仅合并 1 个非生图对话模型，实际 %d: %+v", len(a.Models), a.Models)
	}
	m := a.Models[0]
	if m.Id != "ext-engine/eng-chat" || m.Route != llm.ProviderRoutePluginEngine || m.ManagedBy != "ext.runner" {
		t.Fatalf("合并到 a.Models 的引擎模型元数据不符：%+v", m)
	}
	if len(m.ThinkingOptions) != 2 || m.ThinkingOptions[0].ID != llm.ThinkingLow || m.ThinkingOptions[1].ID != llm.ThinkingHigh || !m.ThinkingOptions[1].IsDefault {
		t.Fatalf("ThinkingOptions 未正确保留到 ComposerModel：%+v", m.ThinkingOptions)
	}
}

func TestCreateTurnModelReturnsNilForPluginEngine(t *testing.T) {
	a, httpCalls := newEngineRouteTestApp(t)
	factoryCalled := false
	a.NewProviderModel = func(state.ComposerModel) agent.Model {
		factoryCalled = true
		return nil
	}

	if got := setproviders.CreateTurnModel(a, a.Models[0]); got != nil {
		t.Fatalf("CreateTurnModel 对引擎路由必须返回 nil，实际 %#v", got)
	}
	if factoryCalled {
		t.Fatal("CreateTurnModel 对引擎路由不应调用 NewProviderModel 工厂")
	}
	if model, id := setproviders.ResolveTurnModel(a, "ext-engine/eng-chat"); model != nil || id != "ext-engine/eng-chat" {
		t.Fatalf("ResolveTurnModel 期望返回 (nil, ext-engine/eng-chat)，实际 (%#v, %q)", model, id)
	}
	if httpCalls.Load() != 0 {
		t.Fatalf("构造模型阶段不应产生任何 HTTP 请求，实际 %d", httpCalls.Load())
	}
}

func TestRunProviderTestAndFetchModelsSkipHTTPForPluginEngine(t *testing.T) {
	a, httpCalls := newEngineRouteTestApp(t)

	// 1. 供应商级测速与单模型测速均跳过 HTTP 并弹出 info Toast。
	setproviders.RunProviderTest(a, "ext-engine", "")
	setproviders.RunProviderTest(a, "ext-engine", "eng-chat")
	if httpCalls.Load() != 0 {
		t.Fatalf("外部引擎执行测速绝不应发起 HTTP 请求，实际 %d 次", httpCalls.Load())
	}
	if a.Settings.SettingsModels.TestingProviders["ext-engine"] {
		t.Fatal("跳过测速后不应残留 TestingProviders 状态")
	}
	if a.Settings.SettingsModels.TestingModels["ext-engine/eng-chat"] {
		t.Fatal("跳过单模型测速后不应残留 TestingModels 状态")
	}
	if len(a.PendingToasts) != 2 {
		t.Fatalf("两次测速调用应各弹出 1 条提示 Toast，实际 %d: %+v", len(a.PendingToasts), a.PendingToasts)
	}
	for i, toast := range a.PendingToasts {
		if toast.Type != "info" || !strings.Contains(toast.Title, "插件托管") || !strings.Contains(toast.Title, "插件设置页") {
			t.Fatalf("第 %d 条 Toast 内容不符合预期：%+v", i, toast)
		}
	}

	// 2. 拉取模型列表对引擎路由（即便 ManagedBy 为空）也直接早退不发 HTTP。
	setproviders.RunProviderFetchModels(a, "ext-engine")
	a.PluginProviders[0].ManagedBy = ""
	setproviders.RunProviderFetchModels(a, "ext-engine")
	if httpCalls.Load() != 0 {
		t.Fatalf("外部引擎拉取模型绝不应发起 HTTP 请求，实际 %d 次", httpCalls.Load())
	}
	if a.Settings.SettingsModels.FetchingProviders["ext-engine"] {
		t.Fatal("跳过拉取后不应残留 FetchingProviders 状态")
	}
}

func TestResolveImageModelEndpointSkipsPluginEngine(t *testing.T) {
	a, _ := newEngineRouteTestApp(t)

	if u, k, m := setproviders.ResolveImageModelEndpoint(a, nil, ""); u != "" || k != "" || m != "" {
		t.Fatalf("仅存在引擎供应商时默认生图端点应为空，实际 (%q, %q, %q)", u, k, m)
	}
	if u, k, m := setproviders.ResolveImageModelEndpoint(a, nil, "ext-engine/eng-image"); u != "" || k != "" || m != "" {
		t.Fatalf("显式指定引擎生图模型应跳过，实际 (%q, %q, %q)", u, k, m)
	}

	// 同时存在普通 HTTP 生图供应商时，引擎项被跳过且正常命中 HTTP 端点。
	imgTrue := true
	a.Providers = []llm.ProviderConfig{{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-image-key",
		Enabled: true,
		Models: []llm.ProviderModel{{
			ModelID:     "gpt-image-1",
			Name:        "GPT Image 1",
			ImageOutput: &imgTrue,
		}},
	}}
	if u, k, m := setproviders.ResolveImageModelEndpoint(a, nil, "ext-engine/eng-image"); u != "" || k != "" || m != "" {
		t.Fatalf("显式请求引擎生图模型仍应跳过，实际 (%q, %q, %q)", u, k, m)
	}
	if u, k, m := setproviders.ResolveImageModelEndpoint(a, nil, ""); u != "https://api.openai.com/v1" || k != "sk-image-key" || m != "gpt-image-1" {
		t.Fatalf("普通生图供应商应正常解析，实际 (%q, %q, %q)", u, k, m)
	}
}
