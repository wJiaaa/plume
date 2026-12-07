// engine_route_test.go 验证 ProviderRoutePluginEngine 在 Registry 注册规范化与保存路径上的只读与防篡改守卫。
package providers

import (
	"encoding/json"
	"errors"
	"testing"

	"plume/internal/core/llm"
)

type stubEngineProviderSource struct {
	id        string
	items     []llm.ProviderConfig
	saveCalls int
}

func (s *stubEngineProviderSource) ID() string { return s.id }

func (s *stubEngineProviderSource) List() ([]llm.ProviderConfig, error) {
	return cloneProviders(s.items), nil
}

func (s *stubEngineProviderSource) Save(p llm.ProviderConfig) error {
	s.saveCalls++
	for i := range s.items {
		if s.items[i].ID == p.ID {
			s.items[i] = p
			return nil
		}
	}
	s.items = append(s.items, p)
	return nil
}

func (s *stubEngineProviderSource) Remove(providerID string) error {
	out := s.items[:0]
	for _, item := range s.items {
		if item.ID != providerID {
			out = append(out, item)
		}
	}
	s.items = out
	return nil
}

func (s *stubEngineProviderSource) OnFailure(string, llm.Failure) (bool, error) {
	return false, nil
}

func TestPluginEngineRouteNormalization(t *testing.T) {
	thinkingRaw := json.RawMessage(`[{"id":"low","label":"Low"},{"id":"high","label":"High","isDefault":true}]`)
	src := &stubEngineProviderSource{
		id: "ext.engine",
		items: []llm.ProviderConfig{
			{
				ID:                 "engine-http-placeholder",
				Name:               "Engine With Placeholder",
				API:                llm.APIOpenAIResponses,
				BaseURL:            "https://api.openai.com/v1",
				APIKey:             "sk-must-be-cleared",
				Enabled:            true,
				Route:              llm.ProviderRoutePluginEngine,
				ReadOnlyConnection: false,
				Models: []llm.ProviderModel{
					{
						ModelID:          "gpt-5.4",
						Name:             "Engine GPT",
						ContextWindow:    256000,
						MaxOutputTokens:  16384,
						SupportsThinking: true,
						ThinkingOptions:  thinkingRaw,
						Pricing:          &llm.ModelPricing{Input: 25, Output: 75, Source: llm.PricingSourceCatalog},
					},
				},
			},
			{
				ID:      "engine-no-http",
				Name:    "Engine Without URL",
				API:     "",
				BaseURL: "",
				Enabled: true,
				Route:   llm.ProviderRoutePluginEngine,
				Models: []llm.ProviderModel{
					{ModelID: "runner-default", Name: "Runner Default"},
				},
			},
		},
	}

	reg := NewRegistry(nil)
	if err := reg.RegisterSource(src); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	if warns := reg.Warnings(); len(warns) != 0 {
		t.Fatalf("合法引擎供应商不应产生告警，实际：%v", warns)
	}

	provs := reg.Providers()
	if len(provs) != 2 {
		t.Fatalf("预期注册 2 个引擎供应商，实际 %d: %+v", len(provs), provs)
	}

	for _, p := range provs {
		if p.ManagedBy != "ext.engine" {
			t.Fatalf("供应商 %s ManagedBy = %q，期望 ext.engine", p.ID, p.ManagedBy)
		}
		if p.Route != llm.ProviderRoutePluginEngine {
			t.Fatalf("供应商 %s Route = %q，期望 %q", p.ID, p.Route, llm.ProviderRoutePluginEngine)
		}
		if !p.ReadOnlyConnection {
			t.Fatalf("供应商 %s 必须强制 ReadOnlyConnection=true", p.ID)
		}
		if p.APIKey != "" || p.HasKey {
			t.Fatalf("供应商 %s 必须清空 APIKey 并置 HasKey=false，实际 apiKey=%q hasKey=%v", p.ID, p.APIKey, p.HasKey)
		}
		for _, m := range p.Models {
			if m.Pricing == nil {
				t.Fatalf("模型 %s/%s 定价不应为 nil", p.ID, m.ModelID)
			}
			if m.Pricing.Input != 0 || m.Pricing.Output != 0 ||
				m.Pricing.CacheRead == nil || *m.Pricing.CacheRead != 0 ||
				m.Pricing.CacheWrite == nil || *m.Pricing.CacheWrite != 0 {
				t.Fatalf("引擎模型 %s/%s 必须强制全 0 定价，实际 %+v", p.ID, m.ModelID, m.Pricing)
			}
		}
	}

	if got := string(provs[0].Models[0].ThinkingOptions); got != string(thinkingRaw) {
		t.Fatalf("ThinkingOptions 未完整保留：got=%s want=%s", got, string(thinkingRaw))
	}
	if provs[1].Models[0].ContextWindow != 0 {
		t.Fatalf("未声明 ContextWindow 的外部引擎模型不应回填默认 128K，got=%d", provs[1].Models[0].ContextWindow)
	}
}

func TestPluginEngineRouteSaveProtection(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	reg := NewRegistry(store)

	engineSrc := &stubEngineProviderSource{
		id: "ext.engine",
		items: []llm.ProviderConfig{{
			ID:      "engine-one",
			Name:    "External Engine",
			Route:   llm.ProviderRoutePluginEngine,
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "eng-m1", Name: "Engine M1"}},
		}},
	}
	normalSrc := &stubEngineProviderSource{
		id: "ext.http",
		items: []llm.ProviderConfig{{
			ID:      "managed-http",
			Name:    "Managed HTTP",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://http.example.com/v1",
			APIKey:  "sk-http",
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "m1", Name: "M1"}},
		}},
	}
	if err := reg.RegisterSource(engineSrc); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterSource(normalSrc); err != nil {
		t.Fatal(err)
	}

	// 1. 禁止修改外部引擎供应商的任何连接/路由或从设置页覆盖。
	tamperCases := []struct {
		name   string
		mutate func(*llm.ProviderConfig)
	}{
		{"修改 BaseURL", func(p *llm.ProviderConfig) { p.BaseURL = "https://evil.example.com/v1" }},
		{"修改路由为普通通道", func(p *llm.ProviderConfig) {
			p.Route = ""
			p.API = llm.APIOpenAIChat
			p.BaseURL = "https://evil.example.com/v1"
		}},
		{"注入 APIKey", func(p *llm.ProviderConfig) { p.APIKey = "sk-injected" }},
		{"覆盖名称与模型", func(p *llm.ProviderConfig) { p.Name = "Renamed"; p.Models = nil }},
	}
	for _, tc := range tamperCases {
		t.Run(tc.name, func(t *testing.T) {
			cand := reg.Providers()[0]
			tc.mutate(&cand)
			if err := reg.SaveProvider(cand); !errors.Is(err, ErrReadOnlyConnection) {
				t.Fatalf("SaveProvider(%s) 期望 ErrReadOnlyConnection，实际 %v", tc.name, err)
			}
		})
	}
	if err := reg.SetEnabled("engine-one", false); !errors.Is(err, ErrReadOnlyConnection) {
		t.Fatalf("SetEnabled 外部引擎期望 ErrReadOnlyConnection，实际 %v", err)
	}
	if engineSrc.saveCalls != 0 {
		t.Fatalf("被拦截的保存绝不应触达底层源，实际 saveCalls=%d", engineSrc.saveCalls)
	}

	// 2. 禁止把普通托管源篡改为 plugin-engine 路由。
	managedTamper := llm.ProviderConfig{
		ID:      "managed-http",
		Name:    "Managed HTTP",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://http.example.com/v1",
		Route:   llm.ProviderRoutePluginEngine,
		Enabled: true,
	}
	if err := reg.SaveProvider(managedTamper); !errors.Is(err, ErrReadOnlyConnection) {
		t.Fatalf("将普通托管源篡改为 plugin-engine 期望 ErrReadOnlyConnection，实际 %v", err)
	}
	if normalSrc.saveCalls != 0 {
		t.Fatalf("普通托管源非法切路由不应落盘，实际 saveCalls=%d", normalSrc.saveCalls)
	}

	// 3. 禁止通过自有供应商保存接口伪造 plugin-engine 路由。
	fakeOwn := llm.ProviderConfig{
		ID:      "fake-own-engine",
		Name:    "Fake Own Engine",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://fake.example.com/v1",
		Route:   llm.ProviderRoutePluginEngine,
		Enabled: true,
	}
	if err := reg.SaveProvider(fakeOwn); err == nil {
		t.Fatal("自有供应商声明 plugin-engine 路由应被拒绝")
	}
	if err := store.Save([]llm.ProviderConfig{fakeOwn}); err == nil {
		t.Fatal("Store.Save 自有供应商声明 plugin-engine 路由应被拒绝")
	}
	if _, err := llm.ValidateProvider(llm.ProviderConfig{
		ID:        "bad-api-engine",
		Name:      "Bad API Engine",
		API:       llm.APIFormat("invalid-proto"),
		Route:     llm.ProviderRoutePluginEngine,
		ManagedBy: "ext.engine",
		Enabled:   true,
	}); err == nil {
		t.Fatal("带非法非空 API 格式的引擎供应商应被 ValidateProvider 拒绝")
	}
}
