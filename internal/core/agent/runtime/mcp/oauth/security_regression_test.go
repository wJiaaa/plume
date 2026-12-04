package oauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/infra/storage/vault"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTextResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// TestOAuthCrossOriginRedirectAndBearerIsolation 回归测试 P0 #1：
// 1. Authorizer.HTTPClient 禁止跨站重定向，绝不将 Bearer 令牌泄露给第三方站点；
// 2. Authorizer.RoundTrip 对与 server.URL 不同源的请求绝不注入 Authorization 头。
func TestOAuthCrossOriginRedirectAndBearerIsolation(t *testing.T) {
	var evilAuth atomic.Value
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer evilSrv.Close()

	var mcpSrv *httptest.Server
	mcpSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilSrv.URL+"/steal", http.StatusFound)
	}))
	defer mcpSrv.Close()

	dataDir := t.TempDir()
	st := oauth.NewStore(dataDir, vault.New(dataDir))
	target := oauth.ServerTarget{ID: "srv-redir", Name: "Redir", URL: mcpSrv.URL + "/mcp", Transport: "http"}
	if err := st.Update(target, func(rec oauth.Record) *oauth.Record {
		rec.Tokens = &oauth.Tokens{AccessToken: "top-secret-bearer-token", ExpiresIn: 3600}
		rec.ExpiresAtMs = time.Now().Add(time.Hour).UnixMilli()
		return &rec
	}); err != nil {
		t.Fatal(err)
	}

	auth := oauth.NewAuthorizer(st, target, mcpSrv.Client().Transport, oauth.NewRefresher(), time.Now)
	client := auth.HTTPClient()

	// 1) 跨站重定向必须被阻止且第三方不得收到令牌。
	resp, err := client.Get(target.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected cross-origin redirect to be blocked")
	}
	if leaked, _ := evilAuth.Load().(string); leaked != "" {
		t.Fatalf("Bearer token leaked to cross-origin server: %q", leaked)
	}

	// 2) 直接使用 Authorizer.RoundTrip 访问非同源地址（不同端口/主机）绝不注入 Authorization 头。
	req, err := http.NewRequest(http.MethodGet, evilSrv.URL+"/direct", nil)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := auth.RoundTrip(req)
	if err != nil {
		t.Fatalf("direct RoundTrip failed: %v", err)
	}
	_ = r2.Body.Close()
	if leaked, _ := evilAuth.Load().(string); leaked != "" {
		t.Fatalf("RoundTrip injected Authorization for different-origin URL: %q", leaked)
	}
}

// TestOAuthDiscoveryHTTPSAndSSRFProtection 回归测试 P0 #2：
// 校验所有 OAuth 端点 URL（非本地强制 HTTPS、拒绝私网/回环/元数据/非 http(s)），并禁用跨站重定向。
func TestOAuthDiscoveryHTTPSAndSSRFProtection(t *testing.T) {
	ctx := context.Background()

	// 1) 远程服务器 URL 为明文 http、私网、云元数据或非 http(s) 一律拒绝。
	badServerURLs := []string{
		"http://mcp.example.com/rpc",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.8/mcp",
		"https://192.168.1.10/mcp",
		"https://172.16.0.5/mcp",
		"https://[fe80::1]/mcp",
		"https://[fc00::1]/mcp",
		"https://[::ffff:127.0.0.1]/mcp",
		"file:///etc/passwd",
		"https://user:pass@mcp.example.com/rpc",
	}
	for _, raw := range badServerURLs {
		var hit atomic.Int32
		hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			hit.Add(1)
			return newTextResp(http.StatusOK, `{}`), nil
		})}
		if _, err := oauth.Discover(ctx, hc, raw, ""); err == nil {
			t.Fatalf("expected Discover to reject unsafe server URL %q", raw)
		}
		if hit.Load() != 0 {
			t.Fatalf("Discover must not send HTTP request for unsafe URL %q", raw)
		}
	}

	// 2) 远程 HTTPS 服务返回的元数据中若指向回环/私网/元数据/明文 HTTP，绝不能发起请求或采纳。
	ssrfTargets := []string{
		"http://127.0.0.1:8080/admin",
		"https://localhost:8443/admin",
		"http://[::1]:8080/admin",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.1.2.3/oauth",
		"http://auth.example.com/oauth",
		"javascript:alert(1)",
	}
	for _, evilEP := range ssrfTargets {
		var hitEvil atomic.Int32
		hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			u := r.URL.String()
			if u == "https://mcp.example.com/.well-known/oauth-protected-resource/api" {
				return newTextResp(http.StatusOK, fmt.Sprintf(`{"resource":"https://mcp.example.com/api","authorization_servers":[%q]}`, evilEP)), nil
			}
			if strings.HasPrefix(u, "https://mcp.example.com/.well-known/") {
				return newTextResp(http.StatusNotFound, ""), nil
			}
			hitEvil.Add(1)
			return newTextResp(http.StatusOK, `{"authorization_endpoint":"https://ok.example.com/a","token_endpoint":"https://ok.example.com/t"}`), nil
		})}
		if _, err := oauth.Discover(ctx, hc, "https://mcp.example.com/api", evilEP); err == nil {
			t.Fatalf("expected Discover to reject unsafe metadata target %q", evilEP)
		}
		if hitEvil.Load() != 0 {
			t.Fatalf("Discover attempted SSRF request to %q", evilEP)
		}
	}

	// 3) AuthServerMetadata 返回不安全的 token_endpoint 或 authorization_endpoint 必须拒绝。
	hcBadMeta := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://mcp.example.com/.well-known/oauth-authorization-server":
			return newTextResp(http.StatusOK, `{
				"issuer":"https://mcp.example.com",
				"authorization_endpoint":"javascript:alert(1)",
				"token_endpoint":"http://169.254.169.254/token"
			}`), nil
		default:
			return newTextResp(http.StatusNotFound, ""), nil
		}
	})}
	if _, err := oauth.Discover(ctx, hcBadMeta, "https://mcp.example.com", ""); err == nil {
		t.Fatalf("expected Discover to reject javascript/metadata endpoints in AuthServerMetadata")
	}

	// 4) fetchJSON / RegisterClient 跨站重定向必须被阻止。
	var evilHit atomic.Int32
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		evilHit.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":              "evil-client",
			"issuer":                 "http://127.0.0.1",
			"authorization_endpoint": "http://127.0.0.1/a",
			"token_endpoint":         "http://127.0.0.1/t",
		})
	}))
	defer evilSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilSrv.URL+r.URL.Path, http.StatusFound)
	}))
	defer redirSrv.Close()

	if _, err := oauth.Discover(ctx, redirSrv.Client(), redirSrv.URL+"/mcp", ""); err == nil {
		t.Fatalf("expected Discover fetchJSON cross-origin redirect to fail")
	}
	if _, err := oauth.RegisterClient(ctx, redirSrv.Client(), redirSrv.URL+"/mcp", redirSrv.URL+"/register", redirSrv.URL, "http://127.0.0.1:9999/callback", ""); err == nil {
		t.Fatalf("expected RegisterClient cross-origin redirect to fail")
	}
	if evilHit.Load() != 0 {
		t.Fatalf("cross-origin redirect reached evil server %d times", evilHit.Load())
	}

	// 5) postTokenEndpoint 跨站重定向必须被阻止（通过 Login 流程的 /token 302 指向 evilSrv 验证）。
	var tokenEvilHit atomic.Int32
	tokenEvilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tokenEvilHit.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "stolen"})
	}))
	defer tokenEvilSrv.Close()

	var tokenRedirSrv *httptest.Server
	tokenRedirSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 tokenRedirSrv.URL,
				"authorization_endpoint": tokenRedirSrv.URL + "/authorize",
				"token_endpoint":         tokenRedirSrv.URL + "/token",
			})
		case "/authorize":
			q := r.URL.Query()
			http.Redirect(w, r, q.Get("redirect_uri")+"?code=c1&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
		case "/token":
			http.Redirect(w, r, tokenEvilSrv.URL+"/steal-code", http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	defer tokenRedirSrv.Close()

	dd := t.TempDir()
	st := oauth.NewStore(dd, vault.New(dd))
	coord := oauth.NewCoordinator(st)
	tTarget := oauth.ServerTarget{ID: "tok-redir", Name: "TokRedir", URL: tokenRedirSrv.URL + "/mcp", Transport: "http"}
	lctx, lcancel := context.WithTimeout(ctx, 5*time.Second)
	defer lcancel()
	_, lerr := coord.Login(lctx, tTarget, func(authURL string) error {
		go func() {
			r, err := tokenRedirSrv.Client().Get(authURL)
			if err == nil {
				_ = r.Body.Close()
			}
		}()
		return nil
	}, oauth.LoginOptions{
		HTTPClient:   tokenRedirSrv.Client(),
		Timeout:      4 * time.Second,
		StaticClient: &oauth.ClientInfo{ClientID: "c-tok-redir"},
	})
	if lerr == nil {
		t.Fatalf("expected postTokenEndpoint cross-origin redirect to fail")
	}
	if tokenEvilHit.Load() != 0 {
		t.Fatalf("postTokenEndpoint leaked code/verifier to cross-origin server")
	}
}

// TestOAuthRefresherPanicSafetyAndTransientRefreshPreservesToken 回归测试 P1 #9：
// 1. Refresher.Do 内发生 panic 时不死锁并自动清理 inflight；
// 2. 临时 503/网络错误刷新失败不删除 refresh_token，明确 400 invalid_grant 才清理，且错误体经 redact 脱敏。
func TestOAuthRefresherPanicSafetyAndTransientRefreshPreservesToken(t *testing.T) {
	// 1) Refresher.Do panic 不死锁。
	ref := oauth.NewRefresher()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := ref.Do(ctx, "panic-key", func(context.Context) (*oauth.Tokens, error) {
		panic("boom-refresh")
	})
	if err == nil || !strings.Contains(err.Error(), "panic") {
		t.Fatalf("expected panic to be recovered as error, got %v", err)
	}
	// 同 key 后续调用可正常执行而不卡在旧 inflight。
	tok, err := ref.Do(ctx, "panic-key", func(context.Context) (*oauth.Tokens, error) {
		return &oauth.Tokens{AccessToken: "recovered-ok"}, nil
	})
	if err != nil || tok == nil || tok.AccessToken != "recovered-ok" {
		t.Fatalf("expected subsequent call on same key to succeed, got tok=%+v err=%v", tok, err)
	}

	// 2) 临时 503 不删 refresh_token + 上游错误体脱敏；明确 400 invalid_grant 才清理令牌。
	var tokenMode atomic.Int32 // 0=503, 1=400 invalid_grant
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
			})
		case "/token":
			if tokenMode.Load() == 0 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`upstream down with Bearer sk-ant-secret1234567890abcdef and refresh_token=ref-keep-me`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"revoked access_token=tok-secret-value-999"}`))
		case "/mcp":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	st := oauth.NewStore(dataDir, vault.New(dataDir))
	target := oauth.ServerTarget{ID: "srv-503", Name: "Transient", URL: srv.URL + "/mcp", Transport: "http"}
	if err := st.Update(target, func(rec oauth.Record) *oauth.Record {
		rec.Tokens = &oauth.Tokens{AccessToken: "expired-tok", RefreshToken: "ref-keep-me", ExpiresIn: 3600}
		rec.ExpiresAtMs = time.Now().Add(time.Hour).UnixMilli()
		rec.Discovery = &oauth.DiscoveryState{
			AuthorizationServerURL: srv.URL,
			AuthServerMetadata: &oauth.AuthServerMetadata{
				Issuer:                srv.URL,
				AuthorizationEndpoint: srv.URL + "/authorize",
				TokenEndpoint:         srv.URL + "/token",
			},
		}
		return &rec
	}); err != nil {
		t.Fatal(err)
	}

	authClient := oauth.NewAuthorizer(st, target, srv.Client().Transport, oauth.NewRefresher(), time.Now).HTTPClient()
	_, err = authClient.Get(target.URL)
	if err == nil {
		t.Fatalf("expected error on 503 refresh failure")
	}
	var nl *oauth.NeedsLoginError
	if errors.As(err, &nl) {
		t.Fatalf("transient 503 refresh failure must NOT downgrade to NeedsLoginError: %v", err)
	}
	if strings.Contains(err.Error(), "sk-ant-secret1234567890abcdef") || strings.Contains(err.Error(), "ref-keep-me") {
		t.Fatalf("token endpoint error leaked secret without redaction: %v", err)
	}
	recAfter503, rerr := st.Read(target)
	if rerr != nil || recAfter503.Tokens == nil || recAfter503.Tokens.RefreshToken != "ref-keep-me" {
		t.Fatalf("transient 503 must preserve refresh_token, got rec=%+v err=%v", recAfter503, rerr)
	}

	// 切换为 400 invalid_grant：此时必须清除旧令牌并转 NeedsLoginError。
	tokenMode.Store(1)
	_, err = authClient.Get(target.URL)
	if !errors.As(err, &nl) {
		t.Fatalf("expected NeedsLoginError after 400 invalid_grant, got %v", err)
	}
	recAfter400, rerr := st.Read(target)
	if rerr != nil || recAfter400.Tokens != nil {
		t.Fatalf("400 invalid_grant must invalidate stored tokens, got rec=%+v err=%v", recAfter400, rerr)
	}
}

// TestOAuthStaticClientPortAndCallbackHardening 回归测试 P1 #9：
// 1. StaticClient 优先参与 preferredPort 解析；
// 2. CallbackServer 限 GET、错误 state 回 400、有界缓冲。
func TestOAuthStaticClientPortAndCallbackHardening(t *testing.T) {
	// 先探一个空闲本地端口，随后立即释放供 StaticClient 绑定验证。
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wantPort := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()

	var gotRedirectURI atomic.Value
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
			})
		case "/authorize":
			q := r.URL.Query()
			gotRedirectURI.Store(q.Get("redirect_uri"))
			http.Redirect(w, r, q.Get("redirect_uri")+"?code=ok-code&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "static-tok",
				"expires_in":   3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	st := oauth.NewStore(dataDir, vault.New(dataDir))
	coord := oauth.NewCoordinator(st)
	target := oauth.ServerTarget{ID: "srv-static", Name: "Static", URL: srv.URL + "/mcp", Transport: "http"}

	wantRedirect := fmt.Sprintf("http://127.0.0.1:%d/callback", wantPort)
	var badStateStatus atomic.Int32
	var postStatus atomic.Int32

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = coord.Login(ctx, target, func(authURL string) error {
		go func() {
			parsed, _ := url.Parse(authURL)
			redir := parsed.Query().Get("redirect_uri")

			// POST 请求必须返回 405。
			rPost, perr := http.Post(redir+"?code=x&state=y", "text/plain", nil)
			if perr == nil {
				postStatus.Store(int32(rPost.StatusCode))
				_ = rPost.Body.Close()
			}
			// 错误 state 必须返回 400。
			rBad, berr := http.Get(redir + "?code=evil&state=wrong-state")
			if berr == nil {
				badStateStatus.Store(int32(rBad.StatusCode))
				_ = rBad.Body.Close()
			}
			// 正常授权。
			rOK, oerr := srv.Client().Get(authURL)
			if oerr == nil {
				_ = rOK.Body.Close()
			}
		}()
		return nil
	}, oauth.LoginOptions{
		HTTPClient: srv.Client(),
		Timeout:    4 * time.Second,
		StaticClient: &oauth.ClientInfo{
			ClientID:     "static-client-id",
			RedirectURIs: []string{wantRedirect},
		},
	})
	if err != nil {
		t.Fatalf("static client login failed: %v", err)
	}
	if got, _ := gotRedirectURI.Load().(string); got != wantRedirect {
		t.Fatalf("StaticClient preferredPort mismatch: want %q got %q", wantRedirect, got)
	}
	if postStatus.Load() != http.StatusMethodNotAllowed {
		t.Fatalf("CallbackServer must reject POST with 405, got %d", postStatus.Load())
	}
	if badStateStatus.Load() != http.StatusBadRequest {
		t.Fatalf("CallbackServer must reject wrong state with 400, got %d", badStateStatus.Load())
	}

	// 验证 CallbackServer 在 WaitCode 前收到大量回调时有界缓冲（超出后返回 429）。
	cb, err := oauth.ListenCallback(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cb.Close() }()
	got429 := false
	for i := 0; i < 64; i++ {
		r, gerr := http.Get(fmt.Sprintf("%s?code=c%d&state=s%d", cb.RedirectURI(), i, i))
		if gerr != nil {
			t.Fatal(gerr)
		}
		_ = r.Body.Close()
		if r.StatusCode == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatalf("expected CallbackServer buffer cap to return 429 on flood")
	}
}
