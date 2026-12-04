// client.go 实现后台自动 OAuth 鉴权 RoundTripper：
// 支持临近过期自动刷新、按 refresh_token 单飞去重防并发作废轮换令牌，以及 401/403 精准归类 NeedsLoginError。
package oauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type refreshCall struct {
	done   chan struct{}
	tokens *Tokens
	err    error
}

// Refresher 按 refresh_token 对并发刷新请求执行单飞去重，防止轮换式刷新令牌被二次使用而失效。
type Refresher struct {
	mu       sync.Mutex
	inflight map[string]*refreshCall
}

// NewRefresher 创建并发单飞令牌刷新器。
func NewRefresher() *Refresher {
	return &Refresher{inflight: make(map[string]*refreshCall)}
}

// Do 对同一 refreshToken 的并发刷新合并为单次上游请求，所有等待方共享同一份新令牌或错误。
func (r *Refresher) Do(ctx context.Context, refreshToken string, fn func(context.Context) (*Tokens, error)) (*Tokens, error) {
	r.mu.Lock()
	if existing, ok := r.inflight[refreshToken]; ok {
		r.mu.Unlock()
		select {
		case <-existing.done:
			return existing.tokens, existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &refreshCall{done: make(chan struct{})}
	r.inflight[refreshToken] = call
	r.mu.Unlock()

	go func() {
		tok, err := fn(context.Background())
		call.tokens = tok
		call.err = err
		close(call.done)
		r.mu.Lock()
		delete(r.inflight, refreshToken)
		r.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.tokens, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Authorizer 为单台远程 MCP 服务提供后台只读鉴权与单飞自动刷新，永不主动拉起浏览器。
type Authorizer struct {
	store     *Store
	server    ServerTarget
	base      http.RoundTripper
	refresher *Refresher
	now       func() time.Time
}

// NewAuthorizer 创建绑定到指定服务与凭据存储的后台鉴权器。
func NewAuthorizer(store *Store, server ServerTarget, base http.RoundTripper, refresher *Refresher, now func() time.Time) *Authorizer {
	if base == nil {
		base = http.DefaultTransport
	}
	if refresher == nil {
		refresher = NewRefresher()
	}
	if now == nil {
		now = time.Now
	}
	return &Authorizer{
		store:     store,
		server:    server,
		base:      base,
		refresher: refresher,
		now:       now,
	}
}

// HTTPClient 返回挂载了当前 Authorizer 的标准 *http.Client。
func (a *Authorizer) HTTPClient() *http.Client {
	return &http.Client{Transport: a}
}

// RoundTrip 在发往 MCP 服务的 HTTP 请求中注入 Bearer 令牌，按需单飞刷新并处理 401/403 鉴权边界。
func (a *Authorizer) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	rec, err := a.store.Read(a.server)
	if err != nil {
		return nil, err
	}

	// 临近过期时在发请求前单飞刷新。
	if a.dueForRefresh(rec) {
		if updated, rerr := a.refreshTokens(ctx, rec); rerr == nil && updated != nil {
			rec = *updated
		}
	}

	var bodySnapshot []byte
	if req.Body != nil {
		bodySnapshot, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
	}

	send := func(token string) (*http.Response, error) {
		cloned := req.Clone(ctx)
		if bodySnapshot != nil {
			cloned.Body = io.NopCloser(bytes.NewReader(bodySnapshot))
			cloned.ContentLength = int64(len(bodySnapshot))
		}
		if token != "" {
			cloned.Header.Set("Authorization", "Bearer "+token)
		}
		return a.base.RoundTrip(cloned)
	}

	accessToken := ""
	if rec.Tokens != nil {
		accessToken = rec.Tokens.AccessToken
	}

	resp, err := send(accessToken)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		wwwAuth := resp.Header.Get("WWW-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		// 若存在可用 refresh_token 且未待提权，单飞刷新后重放一次。
		if rec.Tokens != nil && rec.Tokens.RefreshToken != "" && rec.StepUpScope == "" {
			if updated, rerr := a.refreshTokens(ctx, rec); rerr == nil && updated != nil && updated.Tokens != nil {
				retryResp, serr := send(updated.Tokens.AccessToken)
				if serr != nil {
					return nil, serr
				}
				if retryResp.StatusCode != http.StatusUnauthorized {
					return retryResp, nil
				}
				wwwAuth = retryResp.Header.Get("WWW-Authenticate")
				_, _ = io.Copy(io.Discard, io.LimitReader(retryResp.Body, 4096))
				_ = retryResp.Body.Close()
			} else {
				_ = a.invalidateTokens(rec.Tokens.RefreshToken)
			}
		}

		// 检查目标是否真有 OAuth 元数据；无元数据时提示填写静态 Authorization 请求头。
		params := ParseWWWAuthenticate(wwwAuth)
		discovery, derr := Discover(ctx, &http.Client{Transport: a.base, Timeout: ChallengeTimeout}, a.server.URL, params.ResourceMetadataURL)
		if derr != nil {
			var le *LoginError
			if errors.As(derr, &le) && le.Code == LoginErrNoMetadata {
				return nil, fmt.Errorf("MCP server %q requires authentication (401) but offers no OAuth metadata; add an Authorization header if it uses an API key", a.server.Name)
			}
		} else {
			_ = a.store.Update(a.server, func(cur Record) *Record {
				cur.Discovery = discovery
				return &cur
			})
			if rec.Client != nil && rec.Client.Issuer != "" && discovery.AuthorizationServerURL != "" && !SameURL(rec.Client.Issuer, discovery.AuthorizationServerURL) {
				return nil, &NeedsLoginError{Server: a.server.Name, Reason: ReasonIssuer}
			}
		}
		reason := ReasonNever
		if rec.StepUpScope != "" {
			reason = ReasonScope
		} else if rec.Tokens != nil {
			reason = ReasonExpired
		}
		return nil, &NeedsLoginError{Server: a.server.Name, Reason: reason}
	}

	if resp.StatusCode == http.StatusForbidden {
		params := ParseWWWAuthenticate(resp.Header.Get("WWW-Authenticate"))
		if params.Error == "insufficient_scope" {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if params.Scope != "" {
				_ = a.store.Update(a.server, func(cur Record) *Record {
					cur.StepUpScope = MergeScopes(cur.StepUpScope, params.Scope)
					return &cur
				})
			}
			return nil, &NeedsLoginError{Server: a.server.Name, Reason: ReasonScope}
		}
	}

	return resp, nil
}

func (a *Authorizer) dueForRefresh(rec Record) bool {
	if rec.Tokens == nil || rec.Tokens.RefreshToken == "" || rec.ExpiresAtMs <= 0 || rec.StepUpScope != "" {
		return false
	}
	ahead := RefreshAhead
	if rec.Tokens.ExpiresIn > 0 {
		half := time.Duration(rec.Tokens.ExpiresIn) * time.Second / 2
		if half < ahead {
			ahead = half
		}
	}
	return rec.ExpiresAtMs-a.now().UnixMilli() < ahead.Milliseconds()
}

func (a *Authorizer) refreshTokens(ctx context.Context, rec Record) (*Record, error) {
	if rec.Tokens == nil || rec.Tokens.RefreshToken == "" {
		return nil, errors.New("mcp oauth: no refresh token")
	}
	tokenEndpoint := ""
	if rec.Discovery != nil && rec.Discovery.AuthServerMetadata != nil {
		tokenEndpoint = rec.Discovery.AuthServerMetadata.TokenEndpoint
	}
	if tokenEndpoint == "" {
		disc, err := Discover(ctx, &http.Client{Transport: a.base, Timeout: ChallengeTimeout}, a.server.URL, "")
		if err != nil {
			return nil, err
		}
		rec.Discovery = disc
		tokenEndpoint = disc.AuthServerMetadata.TokenEndpoint
	}
	usedRefresh := rec.Tokens.RefreshToken
	newTok, err := a.refresher.Do(ctx, a.server.ID+"\x00"+usedRefresh, func(rctx context.Context) (*Tokens, error) {
		// 单飞内部先重读持久化存储：若前序并发协程刚完成轮换写盘，直接复用新令牌杜绝二次消费旧 refresh_token。
		if latest, rerr := a.store.Read(a.server); rerr == nil && latest.Tokens != nil && latest.Tokens.RefreshToken != "" && latest.Tokens.RefreshToken != usedRefresh {
			return latest.Tokens, nil
		}
		form := url.Values{}
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", usedRefresh)
		if rec.Client != nil && rec.Client.ClientID != "" {
			form.Set("client_id", rec.Client.ClientID)
			if rec.Client.ClientSecret != "" {
				form.Set("client_secret", rec.Client.ClientSecret)
			}
		}
		tok, perr := postTokenEndpoint(rctx, &http.Client{Transport: a.base, Timeout: 30 * time.Second}, tokenEndpoint, form)
		if perr != nil {
			return nil, perr
		}
		// 部分授权服务器刷新响应不重复下发 refresh_token，保留原刷新令牌。
		if tok.RefreshToken == "" {
			tok.RefreshToken = usedRefresh
		}
		// 在单飞退出前完成落盘，保证后续进入单飞的协程读到的已是最新轮换令牌。
		if uerr := a.store.Update(a.server, func(cur Record) *Record {
			if rec.Discovery != nil {
				cur.Discovery = rec.Discovery
			}
			next := withTokens(cur, tok, a.now())
			return &next
		}); uerr != nil {
			return nil, uerr
		}
		return tok, nil
	})
	if err != nil {
		return nil, err
	}
	latest, rerr := a.store.Read(a.server)
	if rerr != nil {
		updated := withTokens(rec, newTok, a.now())
		return &updated, nil
	}
	return &latest, nil
}

func (a *Authorizer) invalidateTokens(usedRefresh string) error {
	return a.store.Update(a.server, func(cur Record) *Record {
		if cur.Tokens != nil && cur.Tokens.RefreshToken != usedRefresh {
			// 已被其他并发连接成功刷新为新令牌，绝不误删。
			return &cur
		}
		cur.Tokens = nil
		cur.ExpiresAtMs = 0
		return &cur
	})
}
