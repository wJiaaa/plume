package llm

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogModelForMatchesEndpointFamilyAndDecorations(t *testing.T) {
	// 官方端点下的同名模型：值来自目录，价格标为目录来源。
	entry, ok := CatalogModelFor("https://api.anthropic.com/v1", "claude-sonnet-4-5")
	if !ok || entry.ProviderID != "anthropic" {
		t.Fatalf("anthropic endpoint lookup = %+v, %v", entry, ok)
	}
	// 中转端点 + 带日期后缀与点号版本：按家族落到厂商官方条目。
	if entry, ok := CatalogModelFor("https://relay.example.com/v1", "claude-sonnet-4.5-20250929"); !ok || entry.ProviderID != "anthropic" {
		t.Fatalf("relay family lookup = %+v, %v", entry, ok)
	}
	if _, ok := CatalogModelFor("https://relay.example.com/v1", "house-artist-v9"); ok {
		t.Fatal("unknown private model should not match the catalog")
	}
}

func TestDefaultProviderModelUsesCatalogOrDefaultLimits(t *testing.T) {
	known := DefaultProviderModel("https://api.openai.com/v1", "gpt-4.1-mini")
	entry, _ := CatalogModelFor("https://api.openai.com/v1", "gpt-4.1-mini")
	if known.ContextWindow != entry.Model.ContextWindow || known.Pricing == nil || known.Pricing.Source != PricingSourceCatalog {
		t.Fatalf("catalog fill = %+v, entry = %+v", known, entry.Model)
	}
	if known.MaxOutputTokens > known.ContextWindow || !known.SupportsTools {
		t.Fatalf("catalog fill limits = %+v", known)
	}
	unknown := DefaultProviderModel("https://relay.example.com", "house-artist-v9")
	if unknown.ContextWindow != DefaultModelLimits.ContextWindow || !unknown.SupportsThinking || unknown.Pricing != nil || unknown.Name != "house-artist-v9" {
		t.Fatalf("default limits = %+v", unknown)
	}
}

func TestSearchCatalogRanksVendorEntriesFirst(t *testing.T) {
	results := SearchCatalog("claude sonnet", 30)
	if len(results) == 0 || len(results) > 30 {
		t.Fatalf("search results = %d", len(results))
	}
	if !catalogPrimary[results[0].ProviderID] {
		t.Fatalf("first result should come from a primary vendor, got %s", results[0].ProviderID)
	}
	if SearchCatalog("   ", 30) != nil {
		t.Fatal("blank query should return nothing")
	}
}

func TestSyncCatalogInstallsNewerAndCaches(t *testing.T) {
	before := ActiveCatalog()
	t.Cleanup(func() {
		catalogMu.Lock()
		activeCatalog = indexCatalog(before)
		catalogMu.Unlock()
	})
	pi := `{"acme":{"acme-1":{"id":"acme-1","name":"Acme 1","baseUrl":"https://acme.example/v1","contextWindow":64000,"maxTokens":4096,"reasoning":true,"thinkingLevelMap":{"xhigh":"xhigh","minimal":"low"},"input":["text","image"],"cost":{"input":1,"output":2}},"broken":{"id":"broken","contextWindow":0}}}`
	var sawETag string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sawETag = r.Header.Get("If-None-Match")
		resp := fakeResponse(http.StatusOK, pi)
		resp.Header.Set("ETag", `"v2"`)
		resp.Header.Set("Last-Modified", "Wed, 01 Dec 2100 00:00:00 GMT")
		resp.Header.Set("X-Pi-Model-Catalog-Revision", "rev-2")
		return resp, nil
	})}
	cache := filepath.Join(t.TempDir(), "model-catalog.json")
	res := SyncCatalog(context.Background(), cache, client)
	if res.Status != CatalogUpdated || res.Error != "" || sawETag != "" {
		t.Fatalf("sync result = %+v, etag sent %q", res, sawETag)
	}
	doc := ActiveCatalog()
	if doc.Source.Revision != "rev-2" || doc.ModelCount() != 1 {
		t.Fatalf("installed catalog = %+v", doc.Source)
	}
	m := doc.Providers[0].Models[0]
	if strings.Join(m.ThinkingLevels, ",") != "off,low,medium,high,xhigh" || !m.SupportsImages {
		t.Fatalf("compacted model = %+v", m)
	}

	// 第二次带上缓存的 ETag；304 视为未变。
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sawETag = r.Header.Get("If-None-Match")
		return fakeResponse(http.StatusNotModified, ""), nil
	})
	if res := SyncCatalog(context.Background(), cache, client); res.Status != CatalogUnchanged || sawETag != `"v2"` {
		t.Fatalf("second sync = %+v, etag %q", res, sawETag)
	}

	// 回到内嵌快照后读缓存，能重新换上更新的那份。
	catalogMu.Lock()
	activeCatalog = indexCatalog(before)
	catalogMu.Unlock()
	if !LoadCachedCatalog(cache) || ActiveCatalog().Source.Revision != "rev-2" {
		t.Fatal("cached catalog should be installed on load")
	}
}

func TestProviderImportKeepsLocalKeyNameAndDefaultsCapabilities(t *testing.T) {
	existing := []ProviderConfig{
		{ID: "relay", Name: "My Relay", API: APIOpenAIChat, BaseURL: "https://relay.example.com/v1", APIKey: "local-key", Enabled: true},
		{ID: "other", Name: "Shared", API: APIOpenAIChat, BaseURL: "https://other.example.com", Enabled: true},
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
	if fresh.Action != "add" || !fresh.HasAPIKey || fresh.Provider.Enabled || fresh.Provider.Models[0].Pricing.Source != PricingSourceManual {
		t.Fatalf("fresh entry = %+v", fresh)
	}

	merged := ApplyProviderImport(existing, []ProviderConfig{relay.Provider, fresh.Provider})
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

func TestUniqueProviderName(t *testing.T) {
	taken := []string{"OpenAI", "OpenAI 2", " Relay "}
	if got := UniqueProviderName(taken, "OpenAI"); got != "OpenAI 3" {
		t.Fatalf("got %q", got)
	}
	if got := UniqueProviderName(taken, "Relay"); got != "Relay 2" {
		t.Fatalf("got %q", got)
	}
	if got := UniqueProviderName(taken, "Fresh"); got != "Fresh" {
		t.Fatalf("got %q", got)
	}
}
