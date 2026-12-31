// providers_gateway_pricing_test.go 验证外部插件托管供应商（含保留 ID "magpie"）、默认模型校验切换与输入框模型计价解析契约。
package providers_test

import (
	"testing"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	coreproviders "plume/internal/core/providers"
)

type stubExternalMagpieSource struct {
	list []llm.ProviderConfig
	err  error
}

func (s *stubExternalMagpieSource) ID() string                                  { return "com.plumeai.magpie" }
func (s *stubExternalMagpieSource) List() ([]llm.ProviderConfig, error)         { return s.list, s.err }
func (s *stubExternalMagpieSource) Save(llm.ProviderConfig) error               { return nil }
func (s *stubExternalMagpieSource) Remove(string) error                         { return nil }
func (s *stubExternalMagpieSource) OnFailure(string, llm.Failure) (bool, error) { return false, nil }

func TestExternalPluginCanRegisterMagpieIDAndSetDefaultModelChecked(t *testing.T) {
	reg := coreproviders.NewRegistry(nil)
	if err := reg.RegisterSource(&stubExternalMagpieSource{
		list: []llm.ProviderConfig{{
			ID:                 coreproviders.MagpieProviderID,
			Name:               "Magpie",
			API:                llm.APIAnthropicMessages,
			BaseURL:            "http://127.0.0.1:4310",
			Enabled:            true,
			ManagedBy:          "com.plumeai.magpie",
			ReadOnlyConnection: true,
			Models: []llm.ProviderModel{
				{ModelID: "claude-sonnet", Name: "Claude Sonnet", ContextWindow: 200000, SupportsThinking: true},
				{ModelID: "claude-opus", Name: "Claude Opus", ContextWindow: 200000},
			},
		}},
	}); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}

	a := &state.App{
		DataDir:          t.TempDir(),
		Prefs:            prefs.NewStore(prefs.Preferences{Model: "openai/gpt-5", ThinkingEffort: string(llm.ThinkingHigh)}),
		ProviderRegistry: reg,
		Providers: []llm.ProviderConfig{{
			ID:      "openai",
			Name:    "OpenAI",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://api.openai.com/v1",
			APIKey:  "sk-test",
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "gpt-5", Name: "GPT-5", ContextWindow: 128000}},
		}},
	}
	h := &setproviders.Host{}

	setproviders.SyncPluginProviders(a, h)
	if got := setproviders.FindDisplayProvider(a, "magpie"); got == nil || got.ManagedBy != "com.plumeai.magpie" || !got.ReadOnlyConnection {
		t.Fatalf("外部插件注册的 id=magpie 必须可见且保持只读连接：%+v", got)
	}
	wantIdx := a.ModelIndexByID("magpie/claude-sonnet")
	if wantIdx < 0 {
		t.Fatalf("外部插件注册的 magpie/claude-sonnet 必须进入可用模型目录：%+v", a.Models())
	}

	ps := a.ActivePaneScope()
	ps.ThinkingSliderVal = -1
	if err := setproviders.SetDefaultModelChecked(a, h, "magpie/claude-sonnet"); err != nil {
		t.Fatalf("SetDefaultModelChecked 应允许切换至存在的插件模型：%v", err)
	}
	wantModel := a.CurrentComposerModel(wantIdx)
	wantSlider := float64(kit.ThinkingOptionIndex(
		a.ThinkingEffortForSession(a.CurrentID),
		kit.ThinkingOptionsForModel(wantModel.SupportsThinking, wantModel.ThinkingOptions),
	))
	if wantSlider <= 0 {
		t.Fatalf("预置高思考档位应映射到非零滑杆位置：got=%v", wantSlider)
	}
	if a.Prefs.Model() != "magpie/claude-sonnet" || a.ModelIdx() != wantIdx || ps.ThinkingSliderVal != wantSlider {
		t.Fatalf("切换默认模型后会话模型下标与思考档位未同步：model=%q idx=%d(want=%d) slider=%v(want=%v)",
			a.Prefs.Model(), a.ModelIdx(), wantIdx, ps.ThinkingSliderVal, wantSlider)
	}
	if err := setproviders.SetDefaultModelChecked(a, h, "magpie/nonexistent"); err == nil {
		t.Fatal("SetDefaultModelChecked 对不存在的模型必须返回错误")
	}
	if a.Prefs.Model() != "magpie/claude-sonnet" {
		t.Fatalf("非法切换失败后原默认模型不应被修改：got=%q", a.Prefs.Model())
	}
}

func TestRebuildModelsPreservesPrefsModelWhileProviderSourceFailed(t *testing.T) {
	src := &stubExternalMagpieSource{err: coreproviders.ErrSourceNotFound}
	reg := coreproviders.NewRegistry(nil)
	if err := reg.RegisterSource(src); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}

	a := &state.App{
		DataDir:          t.TempDir(),
		Prefs:            prefs.NewStore(prefs.Preferences{Model: "magpie/claude-sonnet"}),
		ProviderRegistry: reg,
		Providers: []llm.ProviderConfig{{
			ID:      "openai",
			Name:    "OpenAI",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://api.openai.com/v1",
			APIKey:  "sk-test",
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "gpt-5", Name: "GPT-5", ContextWindow: 128000}},
		}},
	}
	h := &setproviders.Host{Deps: setproviders.Deps{
		ExternalEngines: &setproviders.ExternalEngineSource{
			Snapshot: func() ([]stateplugins.ExternalEngineModel, bool) { return nil, false },
		},
	}}

	// 托管供应商源短暂拉取失败时：即使外部引擎已非 pending，也不得覆盖用户持久化的默认模型。
	setproviders.SyncPluginProviders(a, h)
	if a.ModelIdx() != 0 {
		t.Fatalf("托管源暂未就绪时临时展示下标应回落为 0，got=%d", a.ModelIdx())
	}
	if a.Prefs.Model() != "magpie/claude-sonnet" {
		t.Fatalf("托管供应商源拉取失败期间严禁覆写 Prefs.Model，got=%q", a.Prefs.Model())
	}

	// 托管源恢复并上报模型后，重新同步应自动恢复命中原默认模型。
	src.err = nil
	src.list = []llm.ProviderConfig{{
		ID:                 coreproviders.MagpieProviderID,
		Name:               "Magpie",
		API:                llm.APIAnthropicMessages,
		BaseURL:            "http://127.0.0.1:4310",
		Enabled:            true,
		ManagedBy:          "com.plumeai.magpie",
		ReadOnlyConnection: true,
		Models: []llm.ProviderModel{
			{ModelID: "claude-sonnet", Name: "Claude Sonnet", ContextWindow: 200000},
		},
	}}
	if _, err := reg.Reload(); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	setproviders.SyncPluginProviders(a, h)
	if a.Prefs.Model() != "magpie/claude-sonnet" || a.Models()[a.ModelIdx()].Id != "magpie/claude-sonnet" {
		t.Fatalf("托管源恢复后应自动切回原默认模型，prefs=%q active=%+v", a.Prefs.Model(), a.Models()[a.ModelIdx()])
	}
}

func TestResolveComposerModelPricing(t *testing.T) {
	if got := setproviders.ResolveComposerModelPricing(nil, nil, pane.ComposerModel{Id: "openai/gpt-5"}); got != nil {
		t.Fatalf("nil App 应返回 nil，实际 %+v", got)
	}

	customPrice := &llm.ModelPricing{Input: 1.25, Output: 5.5}
	otherPrice := &llm.ModelPricing{Input: 9.0, Output: 18.0}
	a := &state.App{
		Providers: []llm.ProviderConfig{
			{
				ID:      "custom",
				Name:    "Custom",
				API:     llm.APIOpenAIChat,
				BaseURL: "https://custom.example.com/v1",
				Enabled: true,
				Models: []llm.ProviderModel{
					{ModelID: "shared-model", Pricing: customPrice},
					{ModelID: "only-custom", Pricing: customPrice},
				},
			},
			{
				ID:      "other",
				Name:    "Other",
				API:     llm.APIOpenAIChat,
				BaseURL: "https://other.example.com/v1",
				Enabled: true,
				Models: []llm.ProviderModel{
					{ModelID: "shared-model", Pricing: otherPrice},
					{ModelID: "gpt-5.4", Pricing: &llm.ModelPricing{Input: 2.5, Output: 15.0}},
				},
			},
			{
				ID:      "anth",
				Name:    "Anthropic",
				API:     llm.APIAnthropicMessages,
				BaseURL: "https://api.anthropic.com/v1",
				Enabled: true,
				Models: []llm.ProviderModel{
					{ModelID: "claude-sonnet-4-5"},
				},
			},
		},
	}
	h := &setproviders.Host{}

	// 1. 空模型 ID 返回 nil。
	if got := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "   "}); got != nil {
		t.Fatalf("空模型 ID 应返回 nil，实际 %+v", got)
	}

	// 2. ChatGPT 订阅模型固定零费率，即使 chatgpt 供应商已移除且其他供应商配置了同名付费模型。
	gotZero := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "chatgpt/gpt-5.4"})
	if gotZero == nil || gotZero.Input != 0 || gotZero.Output != 0 {
		t.Fatalf("chatgpt 订阅模型应固定返回零费率，实际 %+v", gotZero)
	}

	// 3. 精确 providerID/modelID 优先匹配对应供应商。
	gotCustom := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "custom/shared-model"})
	if gotCustom == nil || gotCustom.Input != 1.25 || gotCustom.Output != 5.5 {
		t.Fatalf("custom/shared-model 应命中 custom 费率，实际 %+v", gotCustom)
	}
	gotOther := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "other/shared-model"})
	if gotOther == nil || gotOther.Input != 9.0 || gotOther.Output != 18.0 {
		t.Fatalf("other/shared-model 应命中 other 费率，实际 %+v", gotOther)
	}

	// 4. 裸 modelID 或已改名的 providerID 回落到第二轮无 providerID 限制匹配。
	gotBare := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "only-custom"})
	if gotBare == nil || gotBare.Input != 1.25 {
		t.Fatalf("裸 modelID 应兜底匹配，实际 %+v", gotBare)
	}
	gotRenamed := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "removed-provider/only-custom"})
	if gotRenamed == nil || gotRenamed.Input != 1.25 {
		t.Fatalf("旧 providerID 应按裸 modelID 兜底匹配，实际 %+v", gotRenamed)
	}

	// 5. 供应商未配置显式定价时回落到内置 catalog 目录定价。
	entry, ok := catalog.CatalogModelFor("https://api.anthropic.com/v1", "claude-sonnet-4-5")
	if !ok {
		t.Fatal("内置目录缺少 claude-sonnet-4-5 基准数据")
	}
	wantCatalog := catalog.CatalogPricing(entry.Model)
	gotCatalog := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "anth/claude-sonnet-4-5"})
	if gotCatalog == nil || wantCatalog == nil || gotCatalog.Input != wantCatalog.Input || gotCatalog.Output != wantCatalog.Output {
		t.Fatalf("目录兜底定价不匹配：got=%+v want=%+v", gotCatalog, wantCatalog)
	}

	// 6. 未知模型返回 nil。
	if got := setproviders.ResolveComposerModelPricing(a, h, pane.ComposerModel{Id: "unknown/no-such-model-xyz"}); got != nil {
		t.Fatalf("未知模型应返回 nil，实际 %+v", got)
	}
}
