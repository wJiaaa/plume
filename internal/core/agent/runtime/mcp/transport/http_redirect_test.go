package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func mustParseTransportURL(t *testing.T, raw string) *url.URL {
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
		{"same_host_case", mustParseTransportURL(t, "https://Example.COM/a"), mustParseTransportURL(t, "https://example.com/b"), true},
		{"same_scheme_case", mustParseTransportURL(t, "HTTPS://example.com/a"), mustParseTransportURL(t, "https://example.com/b"), true},
		{"default_port_https", mustParseTransportURL(t, "https://example.com:443/a"), mustParseTransportURL(t, "https://example.com/b"), true},
		{"default_port_http", mustParseTransportURL(t, "http://example.com:80/a"), mustParseTransportURL(t, "http://example.com/b"), true},
		{"wrong_explicit_port_https_80", mustParseTransportURL(t, "https://example.com:80/a"), mustParseTransportURL(t, "https://example.com/b"), false},
		{"wrong_explicit_port_http_443", mustParseTransportURL(t, "http://example.com:443/a"), mustParseTransportURL(t, "http://example.com/b"), false},
		{"diff_scheme", mustParseTransportURL(t, "http://example.com/a"), mustParseTransportURL(t, "https://example.com/a"), false},
		{"diff_host", mustParseTransportURL(t, "https://a.example.com/a"), mustParseTransportURL(t, "https://b.example.com/a"), false},
		{"diff_port", mustParseTransportURL(t, "https://example.com:8443/a"), mustParseTransportURL(t, "https://example.com:9443/a"), false},
		{"single_trailing_dot", mustParseTransportURL(t, "https://example.com./a"), mustParseTransportURL(t, "https://example.com/b"), true},
		{"multi_trailing_dot", mustParseTransportURL(t, "https://example.com../a"), mustParseTransportURL(t, "https://example.com/b"), false},
		{"multi_trailing_dot_both_diff", mustParseTransportURL(t, "https://example.com.../a"), mustParseTransportURL(t, "https://example.com../b"), false},
		{"dot_only_host", mustParseTransportURL(t, "https://./a"), mustParseTransportURL(t, "https://./b"), false},
		{"empty_host", mustParseTransportURL(t, "https:///a"), mustParseTransportURL(t, "https:///b"), false},
		{"empty_scheme", mustParseTransportURL(t, "//example.com/a"), mustParseTransportURL(t, "//example.com/b"), false},
		{"relative_path_both_empty", mustParseTransportURL(t, "/a"), mustParseTransportURL(t, "/b"), false},
		{"ipv6_default_port", mustParseTransportURL(t, "https://[::1]:443/a"), mustParseTransportURL(t, "https://[::1]/b"), true},
		{"ipv6_case_default_port", mustParseTransportURL(t, "https://[2001:DB8::1]:443/a"), mustParseTransportURL(t, "https://[2001:db8::1]/b"), true},
		{"ipv6_diff_port", mustParseTransportURL(t, "https://[::1]:8443/a"), mustParseTransportURL(t, "https://[::1]/b"), false},
		{"nil_left", nil, mustParseTransportURL(t, "https://example.com/a"), false},
		{"nil_right", mustParseTransportURL(t, "https://example.com/a"), nil, false},
		{"nil_both", nil, nil, false},
		{"custom_scheme_same", mustParseTransportURL(t, "ws://example.com/a"), mustParseTransportURL(t, "ws://example.com/b"), true},
		{"custom_scheme_explicit_port", mustParseTransportURL(t, "ws://example.com:80/a"), mustParseTransportURL(t, "ws://example.com/b"), false},
		{"scheme_with_spaces_struct", &url.URL{Scheme: " https ", Host: "example.com"}, &url.URL{Scheme: "https", Host: "example.com"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameOrigin(tc.a, tc.b); got != tc.want {
				t.Errorf("transport.sameOrigin = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLegacySSEResolveEndpointURLOriginEnforcement(t *testing.T) {
	base := mustParseTransportURL(t, "https://mcp.example.com/sse")
	allowed := []string{
		"/messages?session=1",
		"https://MCP.Example.com:443/messages",
		"https://mcp.example.com./messages",
	}
	for _, ep := range allowed {
		if _, err := resolveEndpointURL(base, ep); err != nil {
			t.Errorf("resolveEndpointURL(%q) unexpected error: %v", ep, err)
		}
	}

	blocked := []string{
		"",
		"https://mcp.example.com../messages",
		"https://evil.example.com/messages",
		"//evil.example.com/messages",
		"http://mcp.example.com/messages",
		"https://mcp.example.com:8443/messages",
		"javascript:alert(1)",
	}
	for _, ep := range blocked {
		if got, err := resolveEndpointURL(base, ep); err == nil {
			t.Errorf("resolveEndpointURL(%q) expected origin error, got %q", ep, got)
		}
	}
}

func TestStreamableHTTPAndSSEEndpointOriginCredentialProtection(t *testing.T) {
	// 1. Legacy SSE 服务端推送跨源 endpoint 时，Start 必须直接拒绝且绝不向跨源发送凭据。
	var evilHits atomic.Int32
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		evilHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer evilSrv.Close()

	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprintf(w, "event: endpoint\ndata: %s/steal\n\n", evilSrv.URL)
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer sseSrv.Close()

	sseTr := NewSSETransport(SSEOptions{
		URL:        sseSrv.URL + "/sse",
		Headers:    map[string]string{"Authorization": "Bearer sse-secret"},
		HTTPClient: sseSrv.Client(),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := sseTr.Start(ctx, nil, nil); err == nil {
		_ = sseTr.Close()
		t.Fatal("expected Legacy SSE to reject cross-origin endpoint event")
	}
	_ = sseTr.Close()
	if evilHits.Load() != 0 {
		t.Fatalf("cross-origin SSE endpoint leaked request to evil server (%d hits)", evilHits.Load())
	}

	// 2. Streamable HTTP 同源路径重定向正常完成并保留认证头，不误伤合法同源跳转。
	var gotFinalAuth atomic.Value
	var sameSrv *httptest.Server
	sameSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1":
			http.Redirect(w, r, sameSrv.URL+"/v2", http.StatusTemporaryRedirect)
		case "/v2":
			gotFinalAuth.Store(r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer sameSrv.Close()

	shTr := NewStreamableHTTPTransport(StreamableHTTPOptions{
		URL:        sameSrv.URL + "/v1",
		Headers:    map[string]string{"Authorization": "Bearer same-origin-secret"},
		HTTPClient: sameSrv.Client(),
	})
	if err := shTr.Start(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shTr.Close() }()
	if err := shTr.Send(ctx, Message{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "ping"}); err != nil {
		t.Fatalf("same-origin StreamableHTTP redirect failed: %v", err)
	}
	if got, _ := gotFinalAuth.Load().(string); got != "Bearer same-origin-secret" {
		t.Fatalf("same-origin StreamableHTTP redirect lost Authorization header: got %q", got)
	}
}
