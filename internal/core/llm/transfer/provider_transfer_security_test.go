// provider_transfer_security_test.go 验证供应商导入防跨主机窃取密钥与保留 ID 隔离安全红线。
package transfer

import (
	"plume/internal/core/llm"
	"testing"
)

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
