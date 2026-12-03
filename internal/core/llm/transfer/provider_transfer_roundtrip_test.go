package transfer

import (
	"plume/internal/core/llm"
	"testing"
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
