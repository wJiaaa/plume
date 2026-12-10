package netguard

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

// TestSameOriginStrictAndLooseDivergenceMatrix 锁定 E4 裁决与 SD-7 边界：
// 验证 SameOriginStrict（面向凭据隔离）与私有 sameOrigin（仅用于 NewClient 跨源剥头）
// 在 18 组常规样本上一致，并在多尾点、单点主机、空主机、空协议、相对路径与带空白 scheme 上刻意保留差异。
func TestSameOriginStrictAndLooseDivergenceMatrix(t *testing.T) {
	cases := []struct {
		name       string
		a          *url.URL
		b          *url.URL
		wantStrict bool
		wantLoose  bool
	}{
		{"same_host_case", mustParseURL(t, "https://Example.COM/a"), mustParseURL(t, "https://example.com/b"), true, true},
		{"same_scheme_case", mustParseURL(t, "HTTPS://example.com/a"), mustParseURL(t, "https://example.com/b"), true, true},
		{"default_port_https", mustParseURL(t, "https://example.com:443/a"), mustParseURL(t, "https://example.com/b"), true, true},
		{"default_port_http", mustParseURL(t, "http://example.com:80/a"), mustParseURL(t, "http://example.com/b"), true, true},
		{"wrong_explicit_port_https_80", mustParseURL(t, "https://example.com:80/a"), mustParseURL(t, "https://example.com/b"), false, false},
		{"wrong_explicit_port_http_443", mustParseURL(t, "http://example.com:443/a"), mustParseURL(t, "http://example.com/b"), false, false},
		{"diff_scheme", mustParseURL(t, "http://example.com/a"), mustParseURL(t, "https://example.com/a"), false, false},
		{"diff_host", mustParseURL(t, "https://a.example.com/a"), mustParseURL(t, "https://b.example.com/a"), false, false},
		{"diff_port", mustParseURL(t, "https://example.com:8443/a"), mustParseURL(t, "https://example.com:9443/a"), false, false},
		{"single_trailing_dot", mustParseURL(t, "https://example.com./a"), mustParseURL(t, "https://example.com/b"), true, true},
		// 以下 7 项为 SameOriginStrict 与 netguard.sameOrigin 的真实策略分歧（SD-7 刻意保留）：
		{"multi_trailing_dot", mustParseURL(t, "https://example.com../a"), mustParseURL(t, "https://example.com/b"), false, true},
		{"multi_trailing_dot_both_diff", mustParseURL(t, "https://example.com.../a"), mustParseURL(t, "https://example.com../b"), false, true},
		{"dot_only_host", mustParseURL(t, "https://./a"), mustParseURL(t, "https://./b"), false, true},
		{"empty_host", mustParseURL(t, "https:///a"), mustParseURL(t, "https:///b"), false, true},
		{"empty_scheme", mustParseURL(t, "//example.com/a"), mustParseURL(t, "//example.com/b"), false, true},
		{"relative_path_both_empty", mustParseURL(t, "/a"), mustParseURL(t, "/b"), false, true},
		{"scheme_with_spaces_struct", &url.URL{Scheme: " https ", Host: "example.com"}, &url.URL{Scheme: "https", Host: "example.com"}, true, false},
		// IPv6、nil 与自定义协议边界：
		{"ipv6_default_port", mustParseURL(t, "https://[::1]:443/a"), mustParseURL(t, "https://[::1]/b"), true, true},
		{"ipv6_case_default_port", mustParseURL(t, "https://[2001:DB8::1]:443/a"), mustParseURL(t, "https://[2001:db8::1]/b"), true, true},
		{"ipv6_diff_port", mustParseURL(t, "https://[::1]:8443/a"), mustParseURL(t, "https://[::1]/b"), false, false},
		{"nil_left", nil, mustParseURL(t, "https://example.com/a"), false, false},
		{"nil_right", mustParseURL(t, "https://example.com/a"), nil, false, false},
		{"nil_both", nil, nil, false, false},
		{"custom_scheme_same", mustParseURL(t, "ws://example.com/a"), mustParseURL(t, "ws://example.com/b"), true, true},
		{"custom_scheme_explicit_port", mustParseURL(t, "ws://example.com:80/a"), mustParseURL(t, "ws://example.com/b"), false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameOriginStrict(tc.a, tc.b); got != tc.wantStrict {
				t.Errorf("SameOriginStrict = %v, want %v", got, tc.wantStrict)
			}
			if got := sameOrigin(tc.a, tc.b); got != tc.wantLoose {
				t.Errorf("sameOrigin (loose) = %v, want %v", got, tc.wantLoose)
			}
		})
	}
}

// TestNewClient_MultiHopCrossOriginBounceStripsCredentials 验证 A -> B -> A 跨源回跳时，
// 通用客户端 CheckRedirect 仍能检测 via[len-1] 与最终跳不同源并剥离敏感凭据头，不将凭据带过跨源跳。
func TestNewClient_MultiHopCrossOriginBounceStripsCredentials(t *testing.T) {
	var hopBAuth, hopBCookie string
	var finalAAuth, finalAProxyAuth, finalACookie string

	var srvA *httptest.Server
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hopBAuth = r.Header.Get("Authorization")
		hopBCookie = r.Header.Get("Cookie")
		http.Redirect(w, r, srvA.URL+"/final", http.StatusFound)
	}))
	defer srvB.Close()

	srvA = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, srvB.URL+"/bounce", http.StatusFound)
		case "/final":
			finalAAuth = r.Header.Get("Authorization")
			finalAProxyAuth = r.Header.Get("Proxy-Authorization")
			finalACookie = r.Header.Get("Cookie")
			_, _ = w.Write([]byte("done"))
		}
	}))
	defer srvA.Close()

	client := NewClient(Options{
		Timeout:       5 * time.Second,
		MaxRedirects:  5,
		AllowHTTP:     true,
		AllowLoopback: true,
	})
	req, err := http.NewRequest(http.MethodGet, srvA.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer top-secret")
	req.Header.Set("Proxy-Authorization", "Basic c2VjcmV0")
	req.Header.Set("Cookie", "session=secret")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("multi-hop redirect failed: %v", err)
	}
	_ = resp.Body.Close()

	if hopBAuth != "" || hopBCookie != "" {
		t.Fatalf("cross-origin hop B leaked credentials: auth=%q cookie=%q", hopBAuth, hopBCookie)
	}
	if finalAAuth != "" || finalAProxyAuth != "" || finalACookie != "" {
		t.Fatalf("bounce-back hop A retained credentials after cross-origin hop: auth=%q proxyAuth=%q cookie=%q", finalAAuth, finalAProxyAuth, finalACookie)
	}
}
