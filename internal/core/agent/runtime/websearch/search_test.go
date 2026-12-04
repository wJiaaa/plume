package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/infra/storage/vault"
)

func TestSettingsStoreEncryptionAndToggle(t *testing.T) {
	dir := t.TempDir()
	v := vault.New(dir)
	store, err := NewSettingsStore(DefaultSettingsPath(dir), v)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}

	view, err := store.SetKey(KeyBrave, "  secret-brave-token-999  ")
	if err != nil {
		t.Fatalf("SetKey: %v", err)
	}
	if !view.Keys[KeyBrave] || view.Keys[KeyTavily] {
		t.Fatalf("unexpected view after SetKey: %+v", view)
	}

	// 验证磁盘零明文且使用 plume-sealed:v1: 密文，Unix 权限为 0600。
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "secret-brave-token-999") {
		t.Fatalf("settings file leaked plaintext key: %s", string(raw))
	}
	var disk struct {
		Provider *string           `json:"provider"`
		Keys     map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("Unmarshal disk settings: %v", err)
	}
	if !vault.IsPluginSealed(disk.Keys[string(KeyBrave)]) {
		t.Fatalf("expected sealed value, got %q", disk.Keys[string(KeyBrave)])
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(store.Path())
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 perm, got %o", perm)
		}
	}

	// 读回明文正确。
	cfg, err := store.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if cfg.Keys[KeyBrave] != "secret-brave-token-999" {
		t.Fatalf("unexpected decrypted key: %q", cfg.Keys[KeyBrave])
	}

	// 再次点击已选源回到自动语义（ToggleProvider）。
	v1, err := store.ToggleProvider(ProviderBrave)
	if err != nil {
		t.Fatalf("ToggleProvider select: %v", err)
	}
	if v1.Provider != ProviderBrave {
		t.Fatalf("expected brave, got %q", v1.Provider)
	}
	v2, err := store.ToggleProvider(ProviderBrave)
	if err != nil {
		t.Fatalf("ToggleProvider unselect: %v", err)
	}
	if v2.Provider != "" {
		t.Fatalf("expected empty auto after toggling selected provider, got %q", v2.Provider)
	}

	// 非法搜索源报错。
	if _, err := store.SetProvider("bing"); err == nil {
		t.Fatal("expected error for unknown provider")
	}

	// 解不开的密文视为未填；手写明文兼容读出并在下次写入加密。
	mixed := `{"provider":null,"keys":{"tavily":"plume-sealed:v1:AAAA","exa":"hand-written-key"}}`
	if err := os.WriteFile(store.Path(), []byte(mixed), 0o600); err != nil {
		t.Fatalf("WriteFile mixed: %v", err)
	}
	cfg2, err := store.Read()
	if err != nil {
		t.Fatalf("Read mixed: %v", err)
	}
	if cfg2.Keys[KeyTavily] != "" || cfg2.Keys[KeyExa] != "hand-written-key" {
		t.Fatalf("unexpected mixed settings: %+v", cfg2.Keys)
	}
	if _, err := store.SetProvider(ProviderAuto); err != nil {
		t.Fatalf("SetProvider auto: %v", err)
	}
	raw2, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("ReadFile after migration: %v", err)
	}
	if strings.Contains(string(raw2), "hand-written-key") {
		t.Fatalf("hand-written key was not sealed on save: %s", string(raw2))
	}
}

func TestSettingsStoreUnreadableVaultDoesNotClobber(t *testing.T) {
	dir := t.TempDir()
	goodVault := vault.New(dir)
	store, err := NewSettingsStore(filepath.Join(dir, "search.json"), goodVault)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	if _, err := store.SetKey(KeyTavily, "tvly-secret-123"); err != nil {
		t.Fatalf("SetKey: %v", err)
	}

	// 模拟 vault.key 长度损坏不可读，Read 与 Update 必须返回错误，绝不覆盖旧密文。
	if err := os.WriteFile(goodVault.KeyFile(), []byte("short"), 0o600); err != nil {
		t.Fatalf("corrupt key file: %v", err)
	}
	goodVault.ResetCache()

	if _, err := store.Read(); err == nil {
		t.Fatal("expected error when vault key is invalid")
	}
	if _, err := store.SetProvider(ProviderDDGInstant); err == nil {
		t.Fatal("expected SetProvider to fail instead of wiping unreadable sealed keys")
	}
}

func TestRegistrySelectionRules(t *testing.T) {
	makeReg := func(keys SearchKeys) *Registry {
		return NewRegistry(DefaultProviders(func() SearchKeys { return keys }, ProviderOptions{}))
	}

	// 1. 全空 → 免配置默认 ddg-instant
	p, err := makeReg(nil).Select("")
	if err != nil || p.ID() != ProviderDDGInstant {
		t.Fatalf("empty auto: got (%v, %v), want ddg-instant", p, err)
	}
	p, err = makeReg(SearchKeys{KeyTavily: "   "}).Select(ProviderAuto)
	if err != nil || p.ID() != ProviderDDGInstant {
		t.Fatalf("whitespace key auto: got (%v, %v), want ddg-instant", p, err)
	}

	// 2. 仅 1 把有效 key → 直用该 key 后端（胜过免配置默认）
	p, err = makeReg(SearchKeys{KeyBrave: "brave-k"}).Select("")
	if err != nil || p.ID() != ProviderBrave {
		t.Fatalf("single key auto: got (%v, %v), want brave", p, err)
	}

	// 3. 多把 key 且未指定默认源 → 必须明确报错 SEARCH_PROVIDER_AMBIGUOUS，绝不静默乱选
	_, err = makeReg(SearchKeys{KeyBrave: "k1", KeyExa: "k2"}).Select("")
	var se *SearchError
	if !errors.As(err, &se) || se.Code != ErrCodeProviderAmbiguous {
		t.Fatalf("multi-key auto: got %v, want SEARCH_PROVIDER_AMBIGUOUS", err)
	}
	if !strings.Contains(se.Message, ProviderBrave) || !strings.Contains(se.Message, ProviderExa) {
		t.Fatalf("ambiguous error should list candidates, got: %s", se.Message)
	}

	// 4. 显式点名优先（包括可选免配置 duckduckgo）
	p, err = makeReg(SearchKeys{KeyBrave: "k1", KeyExa: "k2"}).Select(ProviderExa)
	if err != nil || p.ID() != ProviderExa {
		t.Fatalf("explicit exa: got (%v, %v)", p, err)
	}
	p, err = makeReg(nil).Select(ProviderDuckDuckGo)
	if err != nil || p.ID() != ProviderDuckDuckGo {
		t.Fatalf("explicit duckduckgo: got (%v, %v)", p, err)
	}

	// 5. 选了需 key 但没填 key / 选了不存在的源
	_, err = makeReg(nil).Select(ProviderTavily)
	if !errors.As(err, &se) || se.Code != ErrCodeProviderUnavailable {
		t.Fatalf("missing key: got %v, want SEARCH_PROVIDER_UNAVAILABLE", err)
	}
	_, err = makeReg(nil).Select("nonexistent")
	if !errors.As(err, &se) || se.Code != ErrCodeProviderMissing {
		t.Fatalf("unknown provider: got %v, want SEARCH_PROVIDER_MISSING", err)
	}
}

func TestAllSixProvidersAndSearchEngine(t *testing.T) {
	var ddgAttempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tavily":
			if r.Header.Get("Authorization") != "Bearer k-tavily" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			// 返回 10 条验证 8 条硬上限截断。
			results := make([]map[string]string, 10)
			for i := range results {
				results[i] = map[string]string{
					"url":     "https://tavily.example/" + string(rune('a'+i)),
					"title":   "Title",
					"content": "Snippet",
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"answer": "Short answer", "results": results})
		case "/deepseek":
			if r.Header.Get("Authorization") != "Bearer k-ds" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]string{
					{"url": "https://ds.example/1", "title": "DS1", "snippet": "short", "summary": "long summary", "date": "2026-01-01"},
					{"url": "https://ds.example/2", "title": "DS2", "snippet": "fallback snippet"},
				},
			})
		case "/brave":
			if r.Header.Get("X-Subscription-Token") != "k-brave" || r.Method != http.MethodGet {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"web": map[string]any{
					"results": []map[string]string{
						{"url": "https://brave.example/1", "title": "<b>Brave</b> Hit", "description": "Match <strong>here</strong>", "age": "2d"},
					},
				},
			})
		case "/exa":
			if r.Header.Get("x-api-key") != "k-exa" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"url": "https://exa.example/no-hl", "title": "Skip Me", "highlights": []string{"  "}},
					{"url": "https://exa.example/ok", "title": "Exa OK", "highlights": []string{"Real highlight"}, "publishedDate": "2026-02-02"},
				},
			})
		case "/ddg-instant":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AbstractText": "Go is a programming language.",
				"AbstractURL":  "https://go.dev",
				"RelatedTopics": []map[string]any{
					{"Name": "Group", "Topics": []map[string]any{
						{"FirstURL": "https://pkg.go.dev", "Text": "pkg.go.dev - Go packages"},
					}},
				},
			})
		case "/ddg-html":
			if ddgAttempts.Add(1) == 1 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			_, _ = w.Write([]byte(`
				<a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fa%3Fx%3D1&amp;rut=1">Example &amp; <b>A</b></a>
				<a class="result__snippet" href="#">First &lt;snippet&gt;</a>
				<a rel="nofollow" class="result__a" href="javascript:void(0)">Broken</a>
				<a class="result__snippet" href="#">Ignored</a>
				<a rel="nofollow" class="result__a" href="https://example.org/b">B</a>
				<a class="result__a" href="https://example.org/c">C</a>
				<a class="result__snippet" href="#">Only C snippet</a>
			`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	overrides := map[string]string{
		ProviderTavily:     srv.URL + "/tavily",
		ProviderDeepSeek:   srv.URL + "/deepseek",
		ProviderBrave:      srv.URL + "/brave",
		ProviderExa:        srv.URL + "/exa",
		ProviderDDGInstant: srv.URL + "/ddg-instant",
		ProviderDuckDuckGo: srv.URL + "/ddg-html",
	}

	allKeys := SearchKeys{
		KeyTavily:   "k-tavily",
		KeyDeepSeek: "k-ds",
		KeyBrave:    "k-brave",
		KeyExa:      "k-exa",
	}

	runWith := func(provider string, keys SearchKeys) (SearchOutput, error) {
		eng := NewSearchEngine(SearchEngineConfig{
			ReadSettings: func() (SearchSettings, error) {
				return SearchSettings{Provider: provider, Keys: keys}, nil
			},
			Client:            srv.Client(),
			EndpointOverrides: overrides,
			DDGBackoff:        []time.Duration{0, 0},
		})
		return eng.Search(context.Background(), "golang")
	}

	// Tavily：截断至 8 条 + 包含不可信安全提示。
	out, err := runWith(ProviderTavily, allKeys)
	if err != nil {
		t.Fatalf("tavily search: %v", err)
	}
	if out.ProviderID != ProviderTavily || out.Count != DefaultMaxResults || !out.Result.Truncated {
		t.Fatalf("unexpected tavily output: %+v", out)
	}
	if !strings.Contains(out.Formatted, UntrustedContentNotice) || !strings.Contains(out.Formatted, "[只显示前 8 条]") {
		t.Fatalf("missing untrusted notice or truncation hint: %s", out.Formatted)
	}

	// DeepSeek：优先 summary，缺省退回 snippet。
	out, err = runWith(ProviderDeepSeek, allKeys)
	if err != nil || len(out.Result.Sources) != 2 || out.Result.Sources[0].Snippet != "long summary" || out.Result.Sources[1].Snippet != "fallback snippet" {
		t.Fatalf("unexpected deepseek output: (%+v, %v)", out, err)
	}

	// Brave：剥离 <b>/<strong> 高亮标签。
	out, err = runWith(ProviderBrave, allKeys)
	if err != nil || len(out.Result.Sources) != 1 || out.Result.Sources[0].Title != "Brave Hit" || out.Result.Sources[0].Snippet != "Match here" {
		t.Fatalf("unexpected brave output: (%+v, %v)", out, err)
	}

	// Exa：丢弃无有效 highlight 条目。
	out, err = runWith(ProviderExa, allKeys)
	if err != nil || len(out.Result.Sources) != 1 || out.Result.Sources[0].URL != "https://exa.example/ok" {
		t.Fatalf("unexpected exa output: (%+v, %v)", out, err)
	}

	// ddg-instant：自动选源且摊平分组 RelatedTopics。
	out, err = runWith("", nil)
	if err != nil || out.ProviderID != ProviderDDGInstant || out.Result.Content != "Go is a programming language." || len(out.Result.Sources) != 2 {
		t.Fatalf("unexpected ddg-instant output: (%+v, %v)", out, err)
	}

	// duckduckgo：202 退避重试 + 解开 uddg= + 缺摘要不错位。
	out, err = runWith(ProviderDuckDuckGo, nil)
	if err != nil || ddgAttempts.Load() != 2 || len(out.Result.Sources) != 3 {
		t.Fatalf("unexpected ddg html output: (%+v, %v, attempts=%d)", out, err, ddgAttempts.Load())
	}
	if out.Result.Sources[0].URL != "https://example.com/a?x=1" || out.Result.Sources[0].Title != "Example & A" || out.Result.Sources[0].Snippet != "First <snippet>" {
		t.Fatalf("unexpected ddg source[0]: %+v", out.Result.Sources[0])
	}
	if out.Result.Sources[1].Snippet != "" || out.Result.Sources[2].Snippet != "Only C snippet" {
		t.Fatalf("ddg snippet misalignment: %+v", out.Result.Sources)
	}
}

func TestSearchTimeoutAndRedactionAndConcurrency(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]string{{"url": "https://ok.example", "title": "OK", "content": "ok"}},
		})
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	// 超时验证（使用 40ms 快速触发，无 time.Sleep）。
	slowEng := NewSearchEngine(SearchEngineConfig{
		ReadSettings: func() (SearchSettings, error) {
			return SearchSettings{Provider: ProviderTavily, Keys: SearchKeys{KeyTavily: "sk-proj-secret1234567890abcdef"}}, nil
		},
		Client:            srv.Client(),
		EndpointOverrides: map[string]string{ProviderTavily: srv.URL + "/slow"},
		Timeout:           40 * time.Millisecond,
	})
	_, err := slowEng.Search(context.Background(), "timeout")
	var se *SearchError
	if !errors.As(err, &se) || se.Code != ErrCodeTimeout {
		t.Fatalf("expected timeout SearchError, got %v", err)
	}
	if strings.Contains(err.Error(), "sk-proj-secret1234567890abcdef") {
		t.Fatalf("timeout error leaked secret: %v", err)
	}

	// 并发安全测试（配合 -race -count=3）。
	dir := t.TempDir()
	store, err := NewSettingsStore(filepath.Join(dir, "search.json"), vault.New(dir))
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	if _, err := store.SetKey(KeyTavily, "tvly-concurrent-key"); err != nil {
		t.Fatalf("SetKey: %v", err)
	}
	eng := NewSearchEngine(SearchEngineConfig{
		Store:             store,
		Client:            srv.Client(),
		EndpointOverrides: map[string]string{ProviderTavily: srv.URL + "/fast"},
	})
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, serr := eng.Search(context.Background(), "race-check"); serr != nil {
				errs <- serr
			}
		}()
	}
	wg.Wait()
	close(errs)
	for serr := range errs {
		t.Fatalf("concurrent search failed: %v", serr)
	}
}
