package catalog

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"plume/internal/core/llm"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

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
	if known.ContextWindow != entry.Model.ContextWindow || known.Pricing == nil || known.Pricing.Source != llm.PricingSourceCatalog {
		t.Fatalf("catalog fill = %+v, entry = %+v", known, entry.Model)
	}
	if known.MaxOutputTokens > known.ContextWindow || !known.SupportsTools {
		t.Fatalf("catalog fill limits = %+v", known)
	}
	unknown := DefaultProviderModel("https://relay.example.com", "house-artist-v9")
	if unknown.ContextWindow != llm.DefaultModelLimits.ContextWindow || !unknown.SupportsThinking || unknown.Pricing != nil || unknown.Name != "house-artist-v9" {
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

type repeatByteReader struct {
	b      byte
	remain int64
}

func (r *repeatByteReader) Read(p []byte) (int, error) {
	if r.remain <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.remain {
		n = int(r.remain)
	}
	for i := 0; i < n; i++ {
		p[i] = r.b
	}
	r.remain -= int64(n)
	return n, nil
}

func TestSyncCatalogRejectsOversizedBodyAndCreatesNestedCacheDir(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     http.StatusText(http.StatusOK),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(&repeatByteReader{b: 'x', remain: maxCatalogBodyBytes + 16}),
		}, nil
	})}
	cache := filepath.Join(t.TempDir(), "nested", "model-catalog.json")
	res := SyncCatalog(context.Background(), cache, client)
	if res.Status != CatalogFailed || !strings.Contains(res.Error, "exceeds") {
		t.Fatalf("expected oversized body to fail with exceeds error, got %+v", res)
	}
	if err := writeCatalogCache(cache, `"etag-1"`, ActiveCatalog()); err != nil {
		t.Fatalf("writeCatalogCache should create parent dir and succeed: %v", err)
	}
}

func TestUniqueProviderName(t *testing.T) {
	taken := []string{"OpenAI", "OpenAI 2", " Relay "}
	if got := llm.UniqueProviderName(taken, "OpenAI"); got != "OpenAI 3" {
		t.Fatalf("got %q", got)
	}
	if got := llm.UniqueProviderName(taken, "Relay"); got != "Relay 2" {
		t.Fatalf("got %q", got)
	}
	if got := llm.UniqueProviderName(taken, "Fresh"); got != "Fresh" {
		t.Fatalf("got %q", got)
	}
}

func TestBundledCatalogGzipMatchesSourceJSON(t *testing.T) {
	if len(bundledCatalogGzip) == 0 {
		t.Fatal("bundledCatalogGzip 不应为空")
	}
	decompressed, err := decodeBundledCatalog(bundledCatalogGzip)
	if err != nil {
		t.Fatalf("解压 bundledCatalogGzip 失败: %v", err)
	}
	srcJSON, err := os.ReadFile(filepath.Join("catalogdata", "model-catalog.json"))
	if err != nil {
		t.Fatalf("读取 catalogdata/model-catalog.json 失败: %v", err)
	}
	if !bytes.Equal(decompressed, srcJSON) {
		t.Fatal("model-catalog.json.gz 解压内容与 model-catalog.json 不一致，请运行 make optimize-assets 同步")
	}
	if len(bundledCatalogGzip) >= len(srcJSON)/4 {
		t.Fatalf("model-catalog.json.gz 压缩率异常: gz=%d raw=%d", len(bundledCatalogGzip), len(srcJSON))
	}
	doc, err := ParseCatalog(decompressed)
	if err != nil || doc.ModelCount() == 0 {
		t.Fatalf("ParseCatalog 解压校验失败: err=%v count=%d", err, doc.ModelCount())
	}
}

func TestResolveModelPricing(t *testing.T) {
	if got := ResolveModelPricing("   ", nil); got != nil {
		t.Fatalf("空模型键应返回 nil，got=%+v", got)
	}
	if got := ResolveModelPricing("chatgpt/gpt-5", nil); got == nil || got.Input != 0 || got.Output != 0 {
		t.Fatalf("chatgpt 订阅套餐应固定返回零费用，got=%+v", got)
	}
	custom := &llm.ModelPricing{Input: 1.5, Output: 6.0}
	provs := []llm.ProviderConfig{{
		ID:      "acme",
		BaseURL: "https://api.openai.com/v1",
		Models: []llm.ProviderModel{
			{ModelID: "custom-m", Pricing: custom},
			{ModelID: "gpt-4o"},
		},
	}}
	if got := ResolveModelPricing("acme/custom-m", provs); got != custom {
		t.Fatalf("显式模型定价应优先命中：got=%+v want=%+v", got, custom)
	}
	if got := ResolveModelPricing("custom-m", provs); got != custom {
		t.Fatalf("裸 modelID 回退应命中同模型自定义定价：got=%+v", got)
	}
	if got := ResolveModelPricing("acme/gpt-4o", provs); got == nil || got.Input <= 0 {
		t.Fatalf("未配置自定义定价时应回落目录参考定价：got=%+v", got)
	}
}
