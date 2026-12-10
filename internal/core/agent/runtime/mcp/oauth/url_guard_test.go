package oauth

import (
	"net/http"
	"net/url"
	"testing"
)

func mustParseOriginURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

func TestSameOriginStrictMatrix(t *testing.T) {
	cases := []struct {
		name string
		a    *url.URL
		b    *url.URL
		want bool
	}{
		{"same_host_case", mustParseOriginURL(t, "https://Example.COM/a"), mustParseOriginURL(t, "https://example.com/b"), true},
		{"same_scheme_case", mustParseOriginURL(t, "HTTPS://example.com/a"), mustParseOriginURL(t, "https://example.com/b"), true},
		{"default_port_https", mustParseOriginURL(t, "https://example.com:443/a"), mustParseOriginURL(t, "https://example.com/b"), true},
		{"default_port_http", mustParseOriginURL(t, "http://example.com:80/a"), mustParseOriginURL(t, "http://example.com/b"), true},
		{"wrong_explicit_port_https_80", mustParseOriginURL(t, "https://example.com:80/a"), mustParseOriginURL(t, "https://example.com/b"), false},
		{"wrong_explicit_port_http_443", mustParseOriginURL(t, "http://example.com:443/a"), mustParseOriginURL(t, "http://example.com/b"), false},
		{"diff_scheme", mustParseOriginURL(t, "http://example.com/a"), mustParseOriginURL(t, "https://example.com/a"), false},
		{"diff_host", mustParseOriginURL(t, "https://a.example.com/a"), mustParseOriginURL(t, "https://b.example.com/a"), false},
		{"diff_port", mustParseOriginURL(t, "https://example.com:8443/a"), mustParseOriginURL(t, "https://example.com:9443/a"), false},
		{"single_trailing_dot", mustParseOriginURL(t, "https://example.com./a"), mustParseOriginURL(t, "https://example.com/b"), true},
		{"multi_trailing_dot", mustParseOriginURL(t, "https://example.com../a"), mustParseOriginURL(t, "https://example.com/b"), false},
		{"multi_trailing_dot_both_diff", mustParseOriginURL(t, "https://example.com.../a"), mustParseOriginURL(t, "https://example.com../b"), false},
		{"dot_only_host", mustParseOriginURL(t, "https://./a"), mustParseOriginURL(t, "https://./b"), false},
		{"empty_host", mustParseOriginURL(t, "https:///a"), mustParseOriginURL(t, "https:///b"), false},
		{"empty_scheme", mustParseOriginURL(t, "//example.com/a"), mustParseOriginURL(t, "//example.com/b"), false},
		{"relative_path_both_empty", mustParseOriginURL(t, "/a"), mustParseOriginURL(t, "/b"), false},
		{"ipv6_default_port", mustParseOriginURL(t, "https://[::1]:443/a"), mustParseOriginURL(t, "https://[::1]/b"), true},
		{"ipv6_case_default_port", mustParseOriginURL(t, "https://[2001:DB8::1]:443/a"), mustParseOriginURL(t, "https://[2001:db8::1]/b"), true},
		{"ipv6_diff_port", mustParseOriginURL(t, "https://[::1]:8443/a"), mustParseOriginURL(t, "https://[::1]/b"), false},
		{"nil_left", nil, mustParseOriginURL(t, "https://example.com/a"), false},
		{"nil_right", mustParseOriginURL(t, "https://example.com/a"), nil, false},
		{"nil_both", nil, nil, false},
		{"custom_scheme_same", mustParseOriginURL(t, "ws://example.com/a"), mustParseOriginURL(t, "ws://example.com/b"), true},
		{"custom_scheme_explicit_port", mustParseOriginURL(t, "ws://example.com:80/a"), mustParseOriginURL(t, "ws://example.com/b"), false},
		{"scheme_with_spaces_struct", &url.URL{Scheme: " https ", Host: "example.com"}, &url.URL{Scheme: "https", Host: "example.com"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameOrigin(tc.a, tc.b); got != tc.want {
				t.Errorf("oauth.SameOrigin = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOAuthRedirectAndEndpointGuardBoundaries(t *testing.T) {
	// 1. sameOriginWithServer 覆盖大小写/默认端口/单尾点放行，与多尾点/空主机/不同端口拒绝。
	if !sameOriginWithServer(mustParseOriginURL(t, "https://API.Example.com.:443/mcp"), "https://api.example.com/rpc") {
		t.Fatal("expected canonical same-origin server URL to match")
	}
	for _, bad := range []string{
		"https://api.example.com../mcp",
		"https:///mcp",
		"//api.example.com/mcp",
		"https://api.example.com:8443/mcp",
		"http://api.example.com/mcp",
	} {
		if sameOriginWithServer(mustParseOriginURL(t, bad), "https://api.example.com/rpc") {
			t.Errorf("expected non-same-origin URL %q to be rejected by sameOriginWithServer", bad)
		}
	}

	// 2. checkSameOriginRedirect 放行同源大小写/默认端口跳转，阻断多尾点与跨源跳转。
	via := []*http.Request{{URL: mustParseOriginURL(t, "https://auth.example.com/authorize")}}
	if err := checkSameOriginRedirect(&http.Request{URL: mustParseOriginURL(t, "https://AUTH.example.com:443/next")}, via); err != nil {
		t.Fatalf("expected canonical same-origin redirect to pass, got %v", err)
	}
	for _, target := range []string{
		"https://auth.example.com../steal",
		"https://evil.example.com/steal",
		"http://auth.example.com/downgrade",
		"https://auth.example.com:8443/other-port",
	} {
		if err := checkSameOriginRedirect(&http.Request{URL: mustParseOriginURL(t, target)}, via); err == nil {
			t.Errorf("expected cross-origin redirect to %q to be blocked", target)
		}
	}

	// 3. ValidateEndpointURL 复用到 netguard.IsBlockedSSRFPrefix 后仍拦截全部高危保留段，并保持本地回环调试策略。
	for _, blocked := range []string{
		"https://100.64.0.1/oauth",
		"https://198.18.0.1/oauth",
		"https://[64:ff9b::1]/oauth",
		"https://[2001:10::1]/oauth",
		"https://[2001:20::1]/oauth",
		"https://[2002:7f00:1::1]/oauth",
		"https://[::7f00:1]/oauth",
		"https://[fec0::1]/oauth",
	} {
		if _, err := ValidateEndpointURL(blocked, false); err == nil {
			t.Errorf("ValidateEndpointURL(%q, false) expected error", blocked)
		}
	}
	for _, loopOK := range []string{
		"http://127.0.0.1:8080/oauth",
		"http://[::1]:8080/oauth",
		"http://localhost:8080/oauth",
	} {
		if _, err := ValidateEndpointURL(loopOK, true); err != nil {
			t.Errorf("ValidateEndpointURL(%q, true) expected allow, got %v", loopOK, err)
		}
	}
}
