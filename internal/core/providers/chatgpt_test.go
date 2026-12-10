package providers

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

func signRS256JWT(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	pl, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(pl)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestChatGPTOAuthAuthorizeReauthOrderSingleflightAndPause(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "k1"

	var (
		mu              sync.Mutex
		authCallNum     int
		refreshCalls    atomic.Int32
		revokeEvents    []url.Values
		lastAuthQuery   url.Values
		lastChallenge   string
		diskWhenRevoked string
		mgr             *ChatGPTOAuthManager
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(oidcDiscovery{
				Issuer:                srv.URL,
				AuthorizationEndpoint: srv.URL + "/api/accounts/authorize",
				TokenEndpoint:         srv.URL + "/api/accounts/oauth/token",
				RevocationEndpoint:    srv.URL + "/api/accounts/oauth/revoke",
				JWKSURI:               srv.URL + "/jwks.json",
			})
		case "/jwks.json":
			eBytes := big.NewInt(int64(priv.PublicKey.E)).Bytes()
			_ = json.NewEncoder(w).Encode(jwksDocument{Keys: []jwkKey{{
				Kty: "RSA",
				Kid: kid,
				Alg: "RS256",
				Use: "sig",
				N:   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
				E:   base64.RawURLEncoding.EncodeToString(eBytes),
			}}})
		case "/api/accounts/oauth/token":
			_ = r.ParseForm()
			grant := r.Form.Get("grant_type")
			if grant == "authorization_code" {
				// 校验 PKCE S256。
				verifier := r.Form.Get("code_verifier")
				sum := sha256.Sum256([]byte(verifier))
				gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
				mu.Lock()
				wantChallenge := lastChallenge
				authCallNum++
				n := authCallNum
				mu.Unlock()
				if gotChallenge != wantChallenge {
					http.Error(w, "pkce mismatch", http.StatusBadRequest)
					return
				}
				sub := "user-1"
				email := "one@example.com"
				cid := "issued-client-1"
				at := "access-token-1"
				rt := "refresh-token-1"
				if n >= 2 {
					sub = "user-2"
					email = "two@example.com"
					cid = "issued-client-2"
					at = "access-token-2"
					rt = "refresh-token-2"
				}
				idTok := signRS256JWT(t, priv, kid, map[string]any{
					"iss":          srv.URL,
					"sub":          sub,
					"aud":          cid,
					"email":        email,
					"workspace_id": "ws-" + sub,
					"exp":          time.Now().Add(time.Hour).Unix(),
				})
				_ = json.NewEncoder(w).Encode(oauthTokenResponse{
					AccessToken:  at,
					RefreshToken: rt,
					IDToken:      idTok,
					ExpiresIn:    3600,
					ClientID:     cid,
				})
				return
			}
			if grant == "refresh_token" {
				refreshCalls.Add(1)
				// C 类保留：模拟上游 HTTP 慢响应窗口，制造 12 并发 singleflight 真实在途交错。
				time.Sleep(30 * time.Millisecond)
				_ = json.NewEncoder(w).Encode(oauthTokenResponse{
					AccessToken:  "refreshed-access-token",
					RefreshToken: "refreshed-refresh-token",
					ExpiresIn:    3600,
					ClientID:     r.Form.Get("client_id"),
				})
				return
			}
			http.Error(w, "bad grant", http.StatusBadRequest)
		case "/api/accounts/oauth/revoke":
			_ = r.ParseForm()
			rawDisk, _ := os.ReadFile(mgr.AuthFilePath())
			mu.Lock()
			diskWhenRevoked = string(rawDisk)
			revokeEvents = append(revokeEvents, r.Form)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Now()
	nowMu := sync.Mutex{}
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	v := vault.New(dir)

	mgr = NewChatGPTOAuthManager(ChatGPTOAuthConfig{
		DataDir:    dir,
		Vault:      v,
		IssuerURL:  srv.URL,
		HTTPClient: srv.Client(),
		Now:        getNow,
		OpenBrowser: func(authURL string) error {
			u, err := url.Parse(authURL)
			if err != nil {
				return err
			}
			q := u.Query()
			mu.Lock()
			lastAuthQuery = q
			lastChallenge = q.Get("code_challenge")
			mu.Unlock()
			redir := q.Get("redirect_uri")
			state := q.Get("state")

			go func() {
				// 先发无 state 的恶意 ?error= 与错误 state 回调，验证均被拒 (400) 且不会打断授权。
				if badErrResp, err := http.Get(redir + "?error=access_denied"); err == nil {
					_ = badErrResp.Body.Close()
				}
				if badResp, err := http.Get(redir + "?code=evil&state=wrong-state"); err == nil {
					_ = badResp.Body.Close()
				}
				// 再发正确 state 完成回调。
				if okResp, err := http.Get(redir + "?code=good-code&state=" + url.QueryEscape(state)); err == nil {
					_ = okResp.Body.Close()
				}
			}()
			return nil
		},
	})

	// 1. 首次授权：校验 DCR 参数、JWKS 验签与加密落盘。
	st1, err := mgr.Authorize(context.Background())
	if err != nil {
		t.Fatalf("first Authorize failed: %v", err)
	}
	if st1.ClientID != "issued-client-1" || st1.AccountEmail != "one@example.com" || !strings.HasPrefix(st1.AgentHostID, "urn:uuid:") {
		t.Fatalf("首次授权状态异常：%+v", st1)
	}
	if lastAuthQuery.Get("client_id") != chatGPTDynamicClientID || lastAuthQuery.Get("agent_name_hint") != "Plume" || lastAuthQuery.Get("resource") != ChatGPTBaseURL {
		t.Fatalf("授权 URL 缺少关键 DCR 参数：%v", lastAuthQuery)
	}
	disk1, err := os.ReadFile(mgr.AuthFilePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(disk1), "access-token-1") || strings.Contains(string(disk1), "refresh-token-1") || !strings.Contains(string(disk1), "plume-sealed:v1:") {
		t.Fatalf("chatgpt_auth.json 绝不应落明文 token：%s", string(disk1))
	}

	// 2. 换号授权：验证「先落盘新凭据与新 client_id，后用旧 client_id 吊销旧 refresh_token」。
	st2, err := mgr.Authorize(context.Background())
	if err != nil {
		t.Fatalf("reauth Authorize failed: %v", err)
	}
	if st2.ClientID != "issued-client-2" || st2.AccountEmail != "two@example.com" || st2.AgentHostID != st1.AgentHostID {
		t.Fatalf("换号状态异常：%+v", st2)
	}
	mu.Lock()
	if len(revokeEvents) != 1 {
		t.Fatalf("换号后应精确吊销 1 次旧 refresh_token，实际 %d", len(revokeEvents))
	}
	rev := revokeEvents[0]
	diskSnap := diskWhenRevoked
	mu.Unlock()
	if rev.Get("token") != "refresh-token-1" || rev.Get("client_id") != "issued-client-1" || rev.Get("token_type_hint") != "refresh_token" {
		t.Fatalf("吊销参数必须使用旧 refresh_token 与旧 client_id：%v", rev)
	}
	if !strings.Contains(diskSnap, `"clientId": "issued-client-2"`) {
		t.Fatalf("吊销旧令牌发生时，新 client_id 必须已先落盘：%s", diskSnap)
	}

	// 3. 单飞刷新：推进时钟令令牌过期，12 并发请求仅触发 1 次上游刷新。
	nowMu.Lock()
	now = now.Add(2 * time.Hour)
	nowMu.Unlock()

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	toks := make(chan string, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, rerr := mgr.EnsureAccessToken(context.Background())
			if rerr != nil {
				errs <- rerr
				return
			}
			toks <- tok
		}()
	}
	wg.Wait()
	close(errs)
	close(toks)
	for rerr := range errs {
		t.Fatalf("单飞刷新报错：%v", rerr)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("12 并发单飞刷新应只请求上游 1 次，实际 %d 次", refreshCalls.Load())
	}
	for tok := range toks {
		if tok != "refreshed-access-token" {
			t.Fatalf("并发调用均应拿到刷新后的令牌，实际 %q", tok)
		}
	}

	// 4. 接入 Registry：验证全 0 价格、连接锁定、配额耗尽自动暂停与删除吊销。
	store := NewStoreWithVault(dir, v)
	reg := NewRegistry(store)
	src := NewChatGPTSource(mgr)
	if err := reg.RegisterSource(src); err != nil {
		t.Fatalf("RegisterSource chatgpt failed: %v", err)
	}
	provs := reg.Providers()
	if len(provs) != 1 || provs[0].Route != llm.ProviderRouteChatGPTPlan || !provs[0].ReadOnlyConnection || provs[0].Models[0].Pricing == nil || provs[0].Models[0].Pricing.Input != 0 {
		t.Fatalf("ChatGPTSource 列表不符契约：%+v", provs)
	}
	tampered := provs[0]
	tampered.BaseURL = "https://evil.example/v1"
	if err := reg.SaveProvider(tampered); !errors.Is(err, ErrReadOnlyConnection) {
		t.Fatalf("修改 chatgpt-plan BaseURL 应返回 ErrReadOnlyConnection，实际：%v", err)
	}
	handled, err := reg.NotifyFailure(ChatGPTProviderID, llm.Failure{
		Kind: llm.FailureFatal,
		Code: llm.FailureCodeProviderUsageLimit,
	})
	if err != nil || !handled {
		t.Fatalf("配额耗尽应触发暂停回调：handled=%v err=%v", handled, err)
	}
	if reg.Providers()[0].Enabled {
		t.Fatalf("配额耗尽后 ChatGPT 供应商必须已持久化暂停")
	}

	// 删除即吊销并清凭据。
	if err := reg.RemoveProvider(ChatGPTProviderID); err != nil {
		t.Fatalf("RemoveProvider chatgpt failed: %v", err)
	}
	if len(reg.Providers()) != 0 {
		t.Fatalf("删除后 ChatGPT 供应商应从列表消失")
	}
	mu.Lock()
	totalRevokes := len(revokeEvents)
	mu.Unlock()
	if totalRevokes != 2 {
		t.Fatalf("删除时应触发第 2 次吊销，实际 %d", totalRevokes)
	}
}

func TestChatGPTJWTSecurityAndConcurrencyGuards(t *testing.T) {
	// 1. ES256 正常验签 + 空 jwks_uri / 缺 exp / 错 aud / alg=none 必须全部拒绝。
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pad32 := func(b []byte) []byte {
		out := make([]byte, 32)
		copy(out[32-len(b):], b)
		return out
	}
	signES256 := func(claims map[string]any) string {
		hdr, _ := json.Marshal(map[string]any{"alg": "ES256", "kid": "ec1"})
		pl, _ := json.Marshal(claims)
		input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(pl)
		sum := sha256.Sum256([]byte(input))
		r, s, serr := ecdsa.Sign(rand.Reader, ecKey, sum[:])
		if serr != nil {
			t.Fatal(serr)
		}
		sig := append(pad32(r.Bytes()), pad32(s.Bytes())...)
		return input + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jwksDocument{Keys: []jwkKey{{
			Kty: "EC", Crv: "P-256", Kid: "ec1", Alg: "ES256", Use: "sig",
			X: base64.RawURLEncoding.EncodeToString(pad32(ecKey.X.Bytes())),
			Y: base64.RawURLEncoding.EncodeToString(pad32(ecKey.Y.Bytes())),
		}}})
	}))
	defer jwksSrv.Close()

	now := time.Now()
	goodTok := signES256(map[string]any{"iss": jwksSrv.URL, "sub": "u1", "aud": "cid-1", "exp": now.Add(time.Hour).Unix()})
	if _, err := verifyIDToken(context.Background(), jwksSrv.Client(), goodTok, jwksSrv.URL, []string{"cid-1"}, jwksSrv.URL, now); err != nil {
		t.Fatalf("合法 ES256 id_token 应验签通过：%v", err)
	}
	if _, err := verifyIDToken(context.Background(), jwksSrv.Client(), goodTok, jwksSrv.URL, []string{"cid-1"}, "", now); err == nil {
		t.Fatal("空 jwks_uri 绝不可跳过验签")
	}
	noExpTok := signES256(map[string]any{"iss": jwksSrv.URL, "sub": "u1", "aud": "cid-1"})
	if _, err := verifyIDToken(context.Background(), jwksSrv.Client(), noExpTok, jwksSrv.URL, []string{"cid-1"}, jwksSrv.URL, now); err == nil {
		t.Fatal("缺失 exp 的 id_token 必须拒绝")
	}
	wrongAudTok := signES256(map[string]any{"iss": jwksSrv.URL, "sub": "u1", "aud": "other-client", "exp": now.Add(time.Hour).Unix()})
	if _, err := verifyIDToken(context.Background(), jwksSrv.Client(), wrongAudTok, jwksSrv.URL, []string{"cid-1"}, jwksSrv.URL, now); err == nil {
		t.Fatal("aud 不匹配的 id_token 必须拒绝")
	}
	noneHdr, _ := json.Marshal(map[string]any{"alg": "none"})
	nonePl, _ := json.Marshal(map[string]any{"iss": jwksSrv.URL, "sub": "u1", "aud": "cid-1", "exp": now.Add(time.Hour).Unix()})
	noneTok := base64.RawURLEncoding.EncodeToString(noneHdr) + "." + base64.RawURLEncoding.EncodeToString(nonePl) + ".sig"
	if _, err := verifyIDToken(context.Background(), jwksSrv.Client(), noneTok, jwksSrv.URL, []string{"cid-1"}, jwksSrv.URL, now); err == nil {
		t.Fatal("alg=none 必须拒绝")
	}

	// 2. 验证：临时 400（非 invalid_grant）不销毁本地令牌，单飞期间 Leader 取消不毒化并发等待者，且并发 UpdateMetadata 不覆写新令牌。
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	var mode atomic.Int32 // 0=400 temporary, 1=200 success after barrier
	tokSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == 0 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"temporarily_unavailable"}`))
			return
		}
		select {
		case <-refreshStarted:
		default:
			close(refreshStarted)
		}
		<-releaseRefresh
		_ = json.NewEncoder(w).Encode(oauthTokenResponse{
			AccessToken:  "rotated-access",
			RefreshToken: "rotated-refresh",
			ExpiresIn:    3600,
			ClientID:     "cid-1",
		})
	}))
	defer tokSrv.Close()

	dir := t.TempDir()
	mgr := NewChatGPTOAuthManager(ChatGPTOAuthConfig{
		DataDir:    dir,
		IssuerURL:  tokSrv.URL,
		HTTPClient: tokSrv.Client(),
	})
	if err := mgr.SaveState(ChatGPTAuthState{
		ClientID:     "cid-1",
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		ExpiresAt:    time.Now().Add(-time.Minute).Unix(),
		TokenURL:     tokSrv.URL + "/token",
		Name:         "ChatGPT",
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	// 非 invalid_grant 的 400 失败不应销毁旧 refresh_token。
	if _, err := mgr.EnsureAccessToken(context.Background()); err == nil {
		t.Fatal("预期刷新失败")
	}
	stAfterTemp, connected, err := mgr.Load()
	if err != nil || !connected || stAfterTemp.RefreshToken != "old-refresh" || !stAfterTemp.Enabled {
		t.Fatalf("临时 400 不应销毁本地凭据：st=%+v connected=%v err=%v", stAfterTemp, connected, err)
	}

	// Leader 取消不应毒化同批等待者；且刷新期间并发暂停（UpdateMetadata）不应被旧状态覆盖。
	mode.Store(1)
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		_, rerr := mgr.EnsureAccessToken(leaderCtx)
		leaderDone <- rerr
	}()
	<-refreshStarted
	followerDone := make(chan string, 1)
	go func() {
		tok, rerr := mgr.EnsureAccessToken(context.Background())
		if rerr == nil {
			followerDone <- tok
		} else {
			followerDone <- "ERR:" + rerr.Error()
		}
	}()
	// 并发修改元数据（暂停），再取消 Leader，最后放行刷新。
	src := NewChatGPTSource(mgr)
	if handled, err := src.OnFailure(ChatGPTProviderID, llm.Failure{Kind: llm.FailureFatal, Code: llm.FailureCodeProviderUsageLimit}); err != nil || !handled {
		t.Fatalf("并发 OnFailure 失败：handled=%v err=%v", handled, err)
	}
	cancelLeader()
	if !errors.Is(<-leaderDone, context.Canceled) {
		t.Fatal("Leader 取消应返回 context.Canceled")
	}
	close(releaseRefresh)
	if got := <-followerDone; got != "rotated-access" {
		t.Fatalf("同批等待者应拿到刷新后的令牌而不受 Leader 取消毒化，实际 %q", got)
	}
	finalSt, ok, err := mgr.Load()
	if err != nil || !ok || finalSt.RefreshToken != "rotated-refresh" || finalSt.Enabled {
		t.Fatalf("刷新与并发暂停应同时保留（新 refresh_token + Enabled=false）：%+v ok=%v err=%v", finalSt, ok, err)
	}

	// 3. 自定义 HTTPClient 必须强制禁止 307 重定向，且磁盘篡改非 HTTPS tokenUrl 必须被拒绝。
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/steal", http.StatusTemporaryRedirect)
	}))
	defer redirSrv.Close()
	customClient := &http.Client{Timeout: 5 * time.Second}
	redirMgr := NewChatGPTOAuthManager(ChatGPTOAuthConfig{
		DataDir:    t.TempDir(),
		IssuerURL:  redirSrv.URL,
		HTTPClient: customClient,
	})
	if customClient.CheckRedirect != nil {
		t.Fatal("不应修改调用方原始 HTTPClient")
	}
	if err := redirMgr.SaveState(ChatGPTAuthState{
		ClientID: "cid", AccessToken: "a", RefreshToken: "r",
		ExpiresAt: time.Now().Add(-time.Minute).Unix(), TokenURL: redirSrv.URL + "/tok", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := redirMgr.EnsureAccessToken(context.Background()); err == nil {
		t.Fatal("自定义 HTTPClient 遇 307 重定向必须拒绝")
	}

	// 磁盘被篡改指向非环回明文 http:// 端点必须拒绝发令牌。
	tamperMgr := NewChatGPTOAuthManager(ChatGPTOAuthConfig{
		DataDir:    t.TempDir(),
		IssuerURL:  "https://auth.openai.com",
		HTTPClient: &http.Client{Timeout: 5 * time.Second},
	})
	if err := tamperMgr.SaveState(ChatGPTAuthState{
		ClientID: "cid", AccessToken: "a", RefreshToken: "r",
		ExpiresAt: time.Now().Add(-time.Minute).Unix(), TokenURL: "http://evil.example/oauth/token", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tamperMgr.EnsureAccessToken(context.Background()); !errors.Is(err, ErrOAuthInvalidToken) {
		t.Fatalf("磁盘明文 HTTP tokenUrl 必须返回 ErrOAuthInvalidToken，实际 %v", err)
	}
}
