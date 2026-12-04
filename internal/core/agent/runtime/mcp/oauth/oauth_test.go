package oauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/infra/storage/vault"
)

func TestOAuthPKCEFlowVaultStorageAndSingleflightRefresh(t *testing.T) {
	var (
		mu                sync.Mutex
		registeredClients = map[string]string{}
		issuedCodes       = map[string]struct{ challenge, redirectURI, clientID string }{}
		validAccessToken  = "tok-initial-111"
		validRefreshToken = "ref-initial-111"
		refreshHits       atomic.Int32
		apiHits           atomic.Int32
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              srv.URL + "/mcp",
				"authorization_servers": []string{srv.URL},
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                           srv.URL,
				"authorization_endpoint":           srv.URL + "/authorize",
				"token_endpoint":                   srv.URL + "/token",
				"registration_endpoint":            srv.URL + "/register",
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			var req struct {
				RedirectURIs []string `json:"redirect_uris"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			cid := fmt.Sprintf("dcr-client-%d", len(registeredClients)+1)
			registeredClients[cid] = req.RedirectURIs[0]
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":     cid,
				"redirect_uris": req.RedirectURIs,
			})
		case "/authorize":
			q := r.URL.Query()
			if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
				http.Error(w, "missing S256 pkce", http.StatusBadRequest)
				return
			}
			code := "auth-code-xyz"
			mu.Lock()
			issuedCodes[code] = struct{ challenge, redirectURI, clientID string }{
				challenge:   q.Get("code_challenge"),
				redirectURI: q.Get("redirect_uri"),
				clientID:    q.Get("client_id"),
			}
			mu.Unlock()
			redirectURL := q.Get("redirect_uri") + "?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(q.Get("state"))
			http.Redirect(w, r, redirectURL, http.StatusFound)
		case "/token":
			_ = r.ParseForm()
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				code := r.Form.Get("code")
				verifier := r.Form.Get("code_verifier")
				mu.Lock()
				entry, ok := issuedCodes[code]
				mu.Unlock()
				if !ok {
					http.Error(w, "unknown code", http.StatusBadRequest)
					return
				}
				sum := sha256.Sum256([]byte(verifier))
				expectedChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
				if expectedChallenge != entry.challenge {
					http.Error(w, "pkce mismatch", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  validAccessToken,
					"token_type":    "Bearer",
					"refresh_token": validRefreshToken,
					"expires_in":    120,
				})
			case "refresh_token":
				// 轮换式 refresh_token：只允许使用一次，验证单飞并发刷新。
				refreshHits.Add(1)
				mu.Lock()
				if r.Form.Get("refresh_token") != validRefreshToken {
					mu.Unlock()
					http.Error(w, "refresh token already rotated", http.StatusUnauthorized)
					return
				}
				validAccessToken = "tok-refreshed-222"
				validRefreshToken = "ref-refreshed-222"
				tok := validAccessToken
				ref := validRefreshToken
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  tok,
					"token_type":    "Bearer",
					"refresh_token": ref,
					"expires_in":    3600,
				})
			default:
				http.Error(w, "unsupported grant", http.StatusBadRequest)
			}
		case "/mcp":
			mu.Lock()
			want := "Bearer " + validAccessToken
			mu.Unlock()
			if r.Header.Get("Authorization") != want {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp", scope="read write"`, srv.URL))
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			apiHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	v := vault.New(dataDir)
	st := oauth.NewStore(dataDir, v)
	coord := oauth.NewCoordinator(st)
	target := oauth.ServerTarget{
		ID:        "srv-oauth",
		Name:      "RemoteOAuth",
		URL:       srv.URL + "/mcp",
		Transport: "http",
	}

	// 1. 登录前后台 Authorizer 应直接返回 NeedsLoginError（绝不开浏览器）。
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	refresher := oauth.NewRefresher()
	authClient := oauth.NewAuthorizer(st, target, srv.Client().Transport, refresher, nowFn).HTTPClient()
	_, err := authClient.Post(target.URL, "application/json", strings.NewReader(`{}`))
	var needsLogin *oauth.NeedsLoginError
	if !errors.As(err, &needsLogin) || needsLogin.Reason != oauth.ReasonNever {
		t.Fatalf("expected NeedsLoginError(never), got %v", err)
	}

	// 2. 执行完整 OAuth 2.0 + PKCE 登录，同时先投递伪造 state 确认恒定时间校验会忽略它。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tokens, err := coord.Login(ctx, target, func(authURL string) error {
		go func() {
			parsed, _ := url.Parse(authURL)
			redir := parsed.Query().Get("redirect_uri")
			// 先发一个错误 state 的伪造回调，应被忽略。
			respBad, err := http.Get(redir + "?code=evil&state=wrong-state")
			if err == nil {
				_ = respBad.Body.Close()
			}
			// 再走真实浏览器跳转授权。
			respOK, err := srv.Client().Get(authURL)
			if err == nil {
				_ = respOK.Body.Close()
			}
		}()
		return nil
	}, oauth.LoginOptions{
		HTTPClient: srv.Client(),
		Timeout:    5 * time.Second,
		Now:        nowFn,
	})
	if err != nil {
		t.Fatalf("oauth login failed: %v", err)
	}
	if tokens.AccessToken != "tok-initial-111" {
		t.Fatalf("unexpected initial token: %+v", tokens)
	}

	// 3. 验证凭据文件全部经过 vault 加密落盘，无明文泄露。
	entries, err := os.ReadDir(filepath.Join(dataDir, "oauth"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 encrypted oauth file, got %v (err=%v)", entries, err)
	}
	diskRaw, err := os.ReadFile(filepath.Join(dataDir, "oauth", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(diskRaw)), "plume-sealed:v1:") ||
		strings.Contains(string(diskRaw), "tok-initial-111") ||
		strings.Contains(string(diskRaw), "ref-initial-111") {
		t.Fatalf("oauth store must be sealed by vault without plaintext tokens: %q", string(diskRaw))
	}

	// 4. 推进假时钟使令牌临近过期，10 个并发请求共享单飞刷新（上游 /token refresh 必须仅命中 1 次！）。
	now = now.Add(100 * time.Second)
	var wg sync.WaitGroup
	errCh := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cli := oauth.NewAuthorizer(st, target, srv.Client().Transport, refresher, nowFn).HTTPClient()
			resp, rerr := cli.Post(target.URL, "application/json", strings.NewReader(`{}`))
			if rerr != nil {
				errCh <- rerr
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("unexpected status %d", resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for rerr := range errCh {
		t.Fatalf("concurrent singleflight request failed: %v", rerr)
	}
	if got := refreshHits.Load(); got != 1 {
		t.Fatalf("expected singleflight refresh to hit token endpoint exactly 1 time, got %d", got)
	}
	if got := apiHits.Load(); got != 10 {
		t.Fatalf("expected all 10 concurrent API calls to succeed, got %d", got)
	}
}
