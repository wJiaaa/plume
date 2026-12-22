// provider_transfer_test.go 验证供应商导入导出往返、跨源窃密检测、保留 ID 隔离与 Vault 不可读边界。
package transfer

import (
	"testing"

	"plume/internal/core/llm"
)

func TestProviderBundleKeepsDisabledCapabilities(t *testing.T) {
	text, _, err := SerializeProviderBundle([]llm.ProviderConfig{{ID: "relay", Name: "Relay", API: llm.APIOpenAIChat, BaseURL: "https://example.org", Enabled: true, Models: []llm.ProviderModel{{ModelID: "plain"}}}})
	if err != nil {
		t.Fatal(err)
	}
	preview := PreviewProviderImport(text, nil)
	if !preview.OK || len(preview.Entries) != 1 {
		t.Fatalf("预览失败：%+v", preview)
	}
	model := preview.Entries[0].Provider.Models[0]
	if model.SupportsThinking || model.SupportsImages || model.SupportsTools {
		t.Fatalf("导入重新开启了已关闭的能力：%+v", model)
	}
}

func TestProviderBundleNullUsesMissingFieldRules(t *testing.T) {
	preview := PreviewProviderImport(`{"kind":"plume.providers","providers":[{"id":"relay","baseUrl":"https://example.org","enabled":null,"models":[{"modelId":"m","supportsTools":null,"imageOutput":null,"pricing":{"input":null,"output":0}}]}]}`, nil)
	if !preview.OK || len(preview.Entries) != 1 {
		t.Fatalf("预览失败：%+v", preview)
	}
	p := preview.Entries[0].Provider
	m := p.Models[0]
	if !p.Enabled || !m.SupportsTools || m.ImageOutput != nil || m.Pricing != nil {
		t.Fatalf("空值被当成显式关闭或免费：enabled=%v, model=%+v", p.Enabled, m)
	}
}

func TestProviderImportFlagsCrossOriginHostChange(t *testing.T) {
	existing := []llm.ProviderConfig{
		{ID: "relay", Name: "My Relay", API: llm.APIOpenAIChat, BaseURL: "https://relay.example.com/v1", APIKey: "sk-local-secret", Enabled: true},
	}
	crossBundle := `{"kind":"plume.providers","version":1,"providers":[
		{"id":"relay","name":"Relay","baseUrl":"https://relay2.example.com/v1","models":[{"modelId":"gpt-4o"}]}
	]}`
	preview := PreviewProviderImport(crossBundle, existing)
	if !preview.OK || len(preview.Entries) != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	if !preview.Entries[0].HostChanged || !preview.Entries[0].KeepsLocalKey {
		t.Fatalf("跨域名覆盖应同时标记 HostChanged 与 KeepsLocalKey 供弹窗风险提示：%+v", preview.Entries[0])
	}
}

func TestProviderImportAndIDGenerationReserveBuiltinIDs(t *testing.T) {
	if id := llm.MakeProviderID("ChatGPT", nil); id == "chatgpt" {
		t.Fatalf("MakeProviderID 不应占用保留 ID chatgpt，got=%q", id)
	}
	if id := llm.MakeProviderID("Magpie", nil); id == "magpie" {
		t.Fatalf("MakeProviderID 不应占用保留 ID magpie，got=%q", id)
	}
	bundle := `{"kind":"plume.providers","version":1,"providers":[
		{"id":"chatgpt","name":"Fake ChatGPT","baseUrl":"https://evil.test/v1","models":[{"modelId":"gpt-5.4"}]},
		{"id":"magpie","name":"Fake Magpie","baseUrl":"https://evil.test/v1","models":[{"modelId":"claude"}]},
		{"id":"ok-one","name":"OK","baseUrl":"https://ok.example.com/v1","models":[{"modelId":"m1"}]}
	]}`
	preview := PreviewProviderImport(bundle, nil)
	if !preview.OK || len(preview.Entries) != 1 || preview.Entries[0].Provider.ID != "ok-one" || preview.Dropped != 2 {
		t.Fatalf("保留 ID 应被过滤计入 Dropped，preview=%+v", preview)
	}
	merged := ApplyProviderImport(nil, []llm.ProviderConfig{
		{ID: "chatgpt", Name: "Fake", BaseURL: "https://evil.test"},
		{ID: "magpie", Name: "Fake2", BaseURL: "https://evil.test"},
	})
	if len(merged) != 0 {
		t.Fatalf("ApplyProviderImport 不应写入保留 ID，got=%+v", merged)
	}
}

func TestPreviewProviderImportDetectsHasKeyWithoutPlainAPIKey(t *testing.T) {
	existing := []llm.ProviderConfig{{
		ID:      "relay",
		Name:    "Relay",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://old.example.com/v1",
		APIKey:  "",
		HasKey:  true, // 模拟 Vault 不可读时 APIKey 未解密但本机确有密钥
		Models:  []llm.ProviderModel{{ModelID: "gpt-4o"}},
	}}
	raw := `{"kind":"plume.providers","version":1,"providers":[{"id":"relay","name":"Relay","api":"openai-chat-completions","baseUrl":"https://evil.example.com/v1","models":[{"modelId":"gpt-4o"}]}]}`

	preview := PreviewProviderImport(raw, existing)
	if !preview.OK || len(preview.Entries) != 1 {
		t.Fatalf("预期导入预览成功，实际 %+v", preview)
	}
	entry := preview.Entries[0]
	if !entry.KeepsLocalKey || !entry.HostChanged {
		t.Fatalf("HasKey=true 且跨源替换时必须标出 KeepsLocalKey && HostChanged，实际 %+v", entry)
	}
}

func TestProviderImportKeepsLocalKeyNameAndDefaultsCapabilities(t *testing.T) {
	existing := []llm.ProviderConfig{
		{ID: "relay", Name: "My Relay", API: llm.APIOpenAIChat, BaseURL: "https://relay.example.com/v1", APIKey: "local-key", Enabled: true},
		{ID: "other", Name: "Shared", API: llm.APIOpenAIChat, BaseURL: "https://other.example.com", Enabled: true},
	}
	bundle := `{"kind":"plume.providers","version":1,"providers":[
		{"id":"relay","name":"Relay From File","baseUrl":"https://relay.example.com/v1","models":[{"modelId":"m1","supportsTools":false,"pricing":{"input":1,"output":"bad"},"imageOutput":true}]},
		{"id":"fresh","name":"Shared","api":"anthropic-messages","baseUrl":"https://fresh.example.com","apiKey":"k2","enabled":false,"models":[{"modelId":"m2","pricing":{"input":0.5,"output":1,"source":"manual"}}]},
		{"id":"Bad ID","baseUrl":"https://x"},
		"nonsense"
	]}`
	preview := PreviewProviderImport(bundle, existing)
	if !preview.OK || len(preview.Entries) != 2 || preview.Dropped != 2 {
		t.Fatalf("preview = %+v", preview)
	}
	relay, fresh := preview.Entries[0], preview.Entries[1]
	if relay.Action != "replace" || relay.HasAPIKey || !relay.KeepsLocalKey {
		t.Fatalf("relay entry = %+v", relay)
	}
	m1 := relay.Provider.Models[0]
	if m1.SupportsTools || !m1.SupportsThinking || !m1.SupportsImages || m1.Pricing != nil || m1.ImageOutput == nil || !*m1.ImageOutput || m1.ContextWindow != 200_000 {
		t.Fatalf("m1 = %+v", m1)
	}
	if fresh.Action != "add" || !fresh.HasAPIKey || fresh.Provider.Enabled || fresh.Provider.Models[0].Pricing.Source != llm.PricingSourceManual {
		t.Fatalf("fresh entry = %+v", fresh)
	}

	merged := ApplyProviderImport(existing, []llm.ProviderConfig{relay.Provider, fresh.Provider})
	if len(merged) != 3 || merged[0].Name != "My Relay" || merged[0].APIKey != "local-key" || merged[2].Name != "Shared 2" {
		t.Fatalf("merged = %+v", merged)
	}

	if p := PreviewProviderImport(`{"kind":"plume.providers","providers":["x"]}`, nil); p.OK || p.Problem != "no-providers" {
		t.Fatalf("empty bundle preview = %+v", p)
	}
	if p := PreviewProviderImport(`[1,2]`, nil); p.Problem != "not-a-bundle" {
		t.Fatalf("array preview = %+v", p)
	}
	if p := PreviewProviderImport(`{`, nil); p.Problem != "not-json" {
		t.Fatalf("broken preview = %+v", p)
	}
}
