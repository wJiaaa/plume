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

// TestSameOriginStrictMatrix 验证已收口的 SameOriginStrict（面向凭据隔离与 NewClient 跨源剥头）
// 对大小写、默认端口、单尾点、多尾点、单点主机、空主机、空协议、相对路径与带空白 scheme 的严格判定。
func TestSameOriginStrictMatrix(t *testing.T) {
	cases := []struct {
		name string
		a    *url.URL
		b    *url.URL
		want bool
	}{
		{"same_host_case", mustParseURL(t, "https://Example.COM/a"), mustParseURL(t, "https://example.com/b"), true},
		{"same_scheme_case", mustParseURL(t, "HTTPS://example.com/a"), mustParseURL(t, "https://example.com/b"), true},
		{"default_port_https", mustParseURL(t, "https://example.com:443/a"), mustParseURL(t, "https://example.com/b"), true},
		{"default_port_http", mustParseURL(t, "http://example.com:80/a"), mustParseURL(t, "http://example.com/b"), true},
		{"wrong_explicit_port_https_80", mustParseURL(t, "https://example.com:80/a"), mustParseURL(t, "https://example.com/b"), false},
		{"wrong_explicit_port_http_443", mustParseURL(t, "http://example.com:443/a"), mustParseURL(t, "http://example.com/b"), false},
		{"diff_scheme", mustParseURL(t, "http://example.com/a"), mustParseURL(t, "https://example.com/a"), false},
		{"diff_host", mustParseURL(t, "https://a.example.com/a"), mustParseURL(t, "https://b.example.com/a"), false},
		{"diff_port", mustParseURL(t, "https://example.com:8443/a"), mustParseURL(t, "https://example.com:9443/a"), false},
		{"single_trailing_dot", mustParseURL(t, "https://example.com./a"), mustParseURL(t, "https://example.com/b"), true},
		{"multi_trailing_dot", mustParseURL(t, "https://example.com../a"), mustParseURL(t, "https://example.com/b"), false},
		{"multi_trailing_dot_both_diff", mustParseURL(t, "https://example.com.../a"), mustParseURL(t, "https://example.com../b"), false},
		{"dot_only_host", mustParseURL(t, "https://./a"), mustParseURL(t, "https://./b"), false},
		{"empty_host", mustParseURL(t, "https:///a"), mustParseURL(t, "https:///b"), false},
		{"empty_scheme", mustParseURL(t, "//example.com/a"), mustParseURL(t, "//example.com/b"), false},
		{"relative_path_both_empty", mustParseURL(t, "/a"), mustParseURL(t, "/b"), false},
		{"scheme_with_spaces_struct", &url.URL{Scheme: " https ", Host: "example.com"}, &url.URL{Scheme: "https", Host: "example.com"}, true},
		// IPv6、nil 与自定义协议边界：
		{"ipv6_default_port", mustParseURL(t, "https://[::1]:443/a"), mustParseURL(t, "https://[::1]/b"), true},
		{"ipv6_case_default_port", mustParseURL(t, "https://[2001:DB8::1]:443/a"), mustParseURL(t, "https://[2001:db8::1]/b"), true},
		{"ipv6_diff_port", mustParseURL(t, "https://[::1]:8443/a"), mustParseURL(t, "https://[::1]/b"), false},
		{"nil_left", nil, mustParseURL(t, "https://example.com/a"), false},
		{"nil_right", mustParseURL(t, "https://example.com/a"), nil, false},
		{"nil_both", nil, nil, false},
		{"custom_scheme_same", mustParseURL(t, "ws://example.com/a"), mustParseURL(t, "ws://example.com/b"), true},
		{"custom_scheme_explicit_port", mustParseURL(t, "ws://example.com:80/a"), mustParseURL(t, "ws://example.com/b"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameOriginStrict(tc.a, tc.b); got != tc.want {
				t.Errorf("SameOriginStrict = %v, want %v", got, tc.want)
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
