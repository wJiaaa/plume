package oauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/infra/storage/vault"
)

// TestOAuthMetadataIssuerAndBadURLRedactionRegression 回归测试 P2-2 与 P2-3：
// 1. validateAuthServerMetadata 必须校验 asm.Issuer，拒绝远程服务声明 loopback/私网/非 https issuer；
// 2. ValidateEndpointURL 对含凭据/密钥的非法 URL 返回错误时，Detail 必须经 redactText 脱敏；
// 3. ValidateEndpointURL 拒绝 NAT64（64:ff9b::/96）等高危保留段。
func TestOAuthMetadataIssuerAndBadURLRedactionRegression(t *testing.T) {
	ctx := context.Background()

	// 1) 远程 HTTPS 服务返回的 AuthServerMetadata 中 issuer 指向 loopback/私网/明文 HTTP 必须被拒绝。
	badIssuers := []string{
		"http://127.0.0.1:8080",
		"https://localhost:8443",
		"https://169.254.169.254",
		"http://auth.example.com",
		"javascript:alert(1)",
	}
	for _, evilIssuer := range badIssuers {
		hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == "https://mcp.example.com/.well-known/oauth-authorization-server" {
				body, _ := json.Marshal(map[string]any{
					"issuer":                 evilIssuer,
					"authorization_endpoint": "https://auth.example.com/authorize",
					"token_endpoint":         "https://auth.example.com/token",
				})
				return newTextResp(http.StatusOK, string(body)), nil
			}
			return newTextResp(http.StatusNotFound, ""), nil
		})}
		if _, err := oauth.Discover(ctx, hc, "https://mcp.example.com", ""); err == nil {
			t.Fatalf("expected Discover to reject unsafe asm.Issuer %q", evilIssuer)
		}
	}

	// 2) 非法 URL 包含内嵌密码或密钥参数时，LoginError.Detail 必须脱敏。
	badRaw := "not-a-valid-url?api_key=sk-ant-secret1234567890abcdef&token=Bearer"
	_, err := oauth.ValidateEndpointURL(badRaw, false)
	if err == nil {
		t.Fatalf("expected ValidateEndpointURL to reject bad raw URL")
	}
	if strings.Contains(err.Error(), "sk-ant-secret1234567890abcdef") {
		t.Fatalf("ValidateEndpointURL leaked secret in error detail: %v", err)
	}
	badCredRaw := "https://alice:super-secret-pass@:invalid"
	_, err = oauth.ValidateEndpointURL(badCredRaw, false)
	if err == nil {
		t.Fatalf("expected ValidateEndpointURL to reject malformed credential URL")
	}
	if strings.Contains(err.Error(), "super-secret-pass") {
		t.Fatalf("ValidateEndpointURL leaked URL password in error detail: %v", err)
	}

	// 3) NAT64 与测试保留段 IP 必须被拒绝。
	for _, raw := range []string{
		"https://[64:ff9b::10.0.0.1]/mcp",
		"https://[64:ff9b::127.0.0.1]/mcp",
		"https://100.64.0.1/mcp",
		"https://0.1.2.3/mcp",
	} {
		if _, verr := oauth.ValidateEndpointURL(raw, false); verr == nil {
			t.Fatalf("expected ValidateEndpointURL to reject reserved/NAT64 URL %q", raw)
		}
	}

	// 4) RegisterClient 必须依据 serverURL 而非 issuer 判定 allowLoopback：
	// 远程 HTTPS MCP 服务即使 issuer/regEndpoint 被伪造为 127.0.0.1 也绝不能放行。
	var hitLoopback atomic.Int32
	loopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hitLoopback.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "should-never-issue"})
	}))
	defer loopSrv.Close()

	if _, rerr := oauth.RegisterClient(
		ctx,
		loopSrv.Client(),
		"https://remote-mcp.example.com/mcp",
		loopSrv.URL+"/register",
		loopSrv.URL,
		"http://127.0.0.1:9999/callback",
		"",
	); rerr == nil {
		t.Fatalf("expected RegisterClient to reject loopback endpoint when serverURL is remote HTTPS")
	}
	if hitLoopback.Load() != 0 {
		t.Fatalf("RegisterClient must not send HTTP request to loopback when serverURL is remote")
	}
}

// TestOAuthNonInvalidGrantRefreshFailurePreservesToken 回归测试 P1-3：
// 400/401 响应仅当 OAuth error 为 invalid_grant（大小写不敏感）时才清除 refresh_token；
// 400 invalid_request、401 invalid_client、400/401 非 JSON 响应均必须保留有效 refresh_token。
func TestOAuthNonInvalidGrantRefreshFailurePreservesToken(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantDelete bool
	}{
		{
			name:       "400_invalid_request_preserves_token",
			status:     http.StatusBadRequest,
			body:       `{"error":"invalid_request","error_description":"temporary bad param"}`,
			wantDelete: false,
		},
		{
			name:       "401_invalid_client_preserves_token",
			status:     http.StatusUnauthorized,
			body:       `{"error":"invalid_client","error_description":"gateway rotation"}`,
			wantDelete: false,
		},
		{
			name:       "401_plain_text_preserves_token",
			status:     http.StatusUnauthorized,
			body:       `proxy unauthorized`,
			wantDelete: false,
		},
		{
			name:       "400_plain_text_preserves_token",
			status:     http.StatusBadRequest,
			body:       `bad request from waf`,
			wantDelete: false,
		},
		{
			name:       "400_invalid_grant_deletes_token",
			status:     http.StatusBadRequest,
			body:       `{"error":"invalid_grant"}`,
			wantDelete: true,
		},
		{
			name:       "401_INVALID_GRANT_case_insensitive_deletes_token",
			status:     http.StatusUnauthorized,
			body:       `{"error":"INVALID_GRANT"}`,
			wantDelete: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var curStatus atomic.Int32
			curStatus.Store(int32(tc.status))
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
					w.WriteHeader(int(curStatus.Load()))
					_, _ = w.Write([]byte(tc.body))
				case "/mcp":
					w.WriteHeader(http.StatusUnauthorized)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			dataDir := t.TempDir()
			st := oauth.NewStore(dataDir, vault.New(dataDir))
			target := oauth.ServerTarget{ID: "srv-" + tc.name, Name: tc.name, URL: srv.URL + "/mcp", Transport: "http"}
			if err := st.Update(target, func(rec oauth.Record) *oauth.Record {
				rec.Tokens = &oauth.Tokens{AccessToken: "old-access", RefreshToken: "ref-valid-keep", ExpiresIn: 3600}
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

			cli := oauth.NewAuthorizer(st, target, srv.Client().Transport, oauth.NewRefresher(), time.Now).HTTPClient()
			_, err := cli.Get(target.URL)
			if err == nil {
				t.Fatalf("expected error")
			}

			rec, rerr := st.Read(target)
			if rerr != nil {
				t.Fatal(rerr)
			}
			var nl *oauth.NeedsLoginError
			if tc.wantDelete {
				if !errors.As(err, &nl) {
					t.Fatalf("expected NeedsLoginError for invalid_grant, got %v", err)
				}
				if rec.Tokens != nil {
					t.Fatalf("expected stored tokens to be cleared on invalid_grant, got %+v", rec.Tokens)
				}
			} else {
				if errors.As(err, &nl) {
					t.Fatalf("non-invalid_grant failure must NOT downgrade to NeedsLoginError, got %v", err)
				}
				if rec.Tokens == nil || rec.Tokens.RefreshToken != "ref-valid-keep" {
					t.Fatalf("non-invalid_grant failure must preserve refresh_token, got %+v", rec.Tokens)
				}
			}
		})
	}
}
