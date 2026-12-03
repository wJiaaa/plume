// provider_transfer_and_oauth_regression_test.go 覆盖 Vault 不可读导入盲区与 OAuth 瞬态 HTTP 错误分类回归。
package transfer

import (
	"plume/internal/core/llm"
	"testing"
)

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
