// login.go 实现交互式 OAuth 2.0 + PKCE 登录协调器：
// 管理同服务登录互斥作废、元数据发现、可选 DCR、授权码换取 Token 与加密落盘。
package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/redact"
)

type activeLogin struct {
	cancel  context.CancelCauseFunc
	settled chan struct{}
}

// LoginOptions 配置单次 OAuth 登录行为。
type LoginOptions struct {
	HTTPClient   *http.Client
	Timeout      time.Duration
	StaticClient *ClientInfo // 可选：外部预配置固定 ClientID（跳过 DCR）
	Now          func() time.Time
}

// Coordinator 管理远程 MCP 服务的交互式登录会话，保证同一服务再次点击登录时作废前一趟并复用端口。
type Coordinator struct {
	store *Store

	mu     sync.Mutex
	active map[string]*activeLogin
}

// NewCoordinator 创建绑定到 OAuth Store 的登录协调器。
func NewCoordinator(store *Store) *Coordinator {
	return &Coordinator{
		store:  store,
		active: make(map[string]*activeLogin),
	}
}

// Login 执行完整交互式 OAuth 2.0 + PKCE 登录流程：
// 发现元数据 -> 可选 DCR -> 生成 PKCE S256 与随机 state -> 回调 onAuthURL 打开浏览器 -> 等待环回回调 -> 换取并加密保存令牌。
func (c *Coordinator) Login(
	ctx context.Context,
	server ServerTarget,
	onAuthURL func(authURL string) error,
	opts LoginOptions,
) (*Tokens, error) {
	if !UsesOAuth(server.Transport, server.Headers) {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	loginCtx, cancelCause := context.WithCancelCause(ctx)
	mine := &activeLogin{
		cancel:  cancelCause,
		settled: make(chan struct{}),
	}

	c.mu.Lock()
	prev := c.active[server.ID]
	c.active[server.ID] = mine
	c.mu.Unlock()

	defer func() {
		cancelCause(nil)
		c.mu.Lock()
		if c.active[server.ID] == mine {
			delete(c.active, server.ID)
		}
		c.mu.Unlock()
		close(mine.settled)
	}()

	if prev != nil {
		prev.cancel(&LoginError{Code: LoginErrReplaced})
		select {
		case <-prev.settled:
		case <-loginCtx.Done():
			return nil, context.Cause(loginCtx)
		}
	}

	tokens, err := c.loginOnce(loginCtx, server, onAuthURL, opts)
	if err != nil {
		if cause := context.Cause(loginCtx); cause != nil && errors.Is(err, context.Canceled) {
			return nil, cause
		}
		return nil, err
	}
	return tokens, nil
}

func (c *Coordinator) loginOnce(
	ctx context.Context,
	server ServerTarget,
	onAuthURL func(string) error,
	opts LoginOptions,
) (*Tokens, error) {
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	challenge := ProbeChallenge(ctx, httpClient, server)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	discovery, err := Discover(ctx, httpClient, server.URL, challenge.ResourceMetadataURL)
	if err != nil {
		return nil, err
	}
	if err := c.store.Update(server, func(rec Record) *Record {
		rec.Discovery = discovery
		return &rec
	}); err != nil {
		return nil, err
	}

	before, err := c.store.Read(server)
	if err != nil {
		return nil, err
	}
	prevTokScope := ""
	if before.Tokens != nil {
		prevTokScope = before.Tokens.Scope
	}
	scope := MergeScopes(challenge.Scope, before.StepUpScope, prevTokScope)

	preferredPort := loopbackPortFromClient(opts.StaticClient)
	if preferredPort == 0 {
		preferredPort = loopbackPortFromClient(before.Client)
	}
	cb, err := ListenCallback(preferredPort)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cb.Close() }() // 登录收尾关闭临时环回监听，忽略已关闭错误

	clientInfo := opts.StaticClient
	if clientInfo == nil && before.Client != nil {
		issuerOK := before.Client.Issuer == "" || discovery.AuthorizationServerURL == "" || SameURL(before.Client.Issuer, discovery.AuthorizationServerURL)
		beforePort := loopbackPortFromClient(before.Client)
		portOK := beforePort == 0 || cb.Port() == beforePort
		if issuerOK && portOK {
			clientInfo = before.Client
		}
	}
	if clientInfo == nil {
		if discovery.AuthServerMetadata == nil || strings.TrimSpace(discovery.AuthServerMetadata.RegistrationEndpoint) == "" {
			return nil, &LoginError{Code: LoginErrNoMetadata, Detail: "authorization server has no registration_endpoint and no static client_id"}
		}
		clientInfo, err = RegisterClient(ctx, httpClient, server.URL, discovery.AuthServerMetadata.RegistrationEndpoint, discovery.AuthorizationServerURL, cb.RedirectURI(), scope)
		if err != nil {
			return nil, err
		}
		if uerr := c.store.Update(server, func(rec Record) *Record {
			rec.Client = clientInfo
			return &rec
		}); uerr != nil {
			return nil, uerr
		}
	}

	pkce, err := GeneratePKCE()
	if err != nil {
		return nil, err
	}
	state, err := GenerateState()
	if err != nil {
		return nil, err
	}
	cb.SetExpectedState(state)

	authURL, err := buildAuthorizationURL(discovery, clientInfo.ClientID, cb.RedirectURI(), pkce, state, scope, server.URL)
	if err != nil {
		return nil, err
	}
	if onAuthURL != nil {
		if err := onAuthURL(authURL); err != nil {
			return nil, err
		}
	}

	code, err := cb.WaitCode(ctx, state, opts.Timeout)
	if err != nil {
		return nil, err
	}

	tokens, err := exchangeCode(ctx, httpClient, discovery.AuthServerMetadata.TokenEndpoint, clientInfo, cb.RedirectURI(), code, pkce.Verifier, server.URL)
	if err != nil {
		return nil, err
	}

	if err := c.store.Update(server, func(rec Record) *Record {
		rec.Discovery = discovery
		rec.Client = clientInfo
		rec.StepUpScope = ""
		updated := withTokens(rec, tokens, nowFn())
		return &updated
	}); err != nil {
		return nil, err
	}
	return tokens, nil
}

func buildAuthorizationURL(
	discovery *DiscoveryState,
	clientID, redirectURI string,
	pkce PKCEPair,
	state, scope, serverURL string,
) (string, error) {
	if discovery == nil || discovery.AuthServerMetadata == nil || discovery.AuthServerMetadata.AuthorizationEndpoint == "" {
		return "", &LoginError{Code: LoginErrNoMetadata}
	}
	allowLoopback := isLoopbackDebugURL(serverURL)
	u, err := ValidateEndpointURL(discovery.AuthServerMetadata.AuthorizationEndpoint, allowLoopback)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", pkce.Challenge)
	q.Set("code_challenge_method", pkce.Method)
	q.Set("state", state)
	if scope != "" {
		q.Set("scope", scope)
	}
	if discovery.ResourceMetadata != nil && discovery.ResourceMetadata.Resource != "" {
		q.Set("resource", discovery.ResourceMetadata.Resource)
	} else if serverURL != "" {
		q.Set("resource", serverURL)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func exchangeCode(
	ctx context.Context,
	httpClient *http.Client,
	tokenEndpoint string,
	clientInfo *ClientInfo,
	redirectURI, code, verifier, resource string,
) (*Tokens, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientInfo.ClientID)
	form.Set("code_verifier", verifier)
	if clientInfo.ClientSecret != "" {
		form.Set("client_secret", clientInfo.ClientSecret)
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	allowLoopback := isLoopbackDebugURL(resource)
	return postTokenEndpoint(ctx, httpClient, tokenEndpoint, form, allowLoopback)
}

func postTokenEndpoint(ctx context.Context, httpClient *http.Client, tokenEndpoint string, form url.Values, allowLoopback bool) (*Tokens, error) {
	if _, err := ValidateEndpointURL(tokenEndpoint, allowLoopback); err != nil {
		return nil, err
	}
	guarded := noCrossOriginClient(httpClient, allowLoopback)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := guarded.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // 排空令牌响应剩余字节以复用连接
		_ = resp.Body.Close()                                       // 释放令牌响应体
	}()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errPayload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errPayload) // 非 JSON 错误体忽略解析失败，降级使用已脱敏原文
		return nil, &TokenEndpointError{
			StatusCode: resp.StatusCode,
			OAuthError: strings.TrimSpace(errPayload.Error),
			Detail:     redact.Text(strings.TrimSpace(string(body))),
		}
	}
	var tok Tokens
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, fmt.Errorf("mcp oauth decode token: %w", err)
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return nil, errors.New("mcp oauth token endpoint returned empty access_token")
	}
	return &tok, nil
}
