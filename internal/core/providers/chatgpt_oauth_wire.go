// chatgpt_oauth_wire.go 提供 plume.chatgpt 单飞令牌刷新、OAuth 换码/吊销与随机凭据生成。
package providers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type oauthHTTPStatusError struct {
	status int
	label  string
}

func (e *oauthHTTPStatusError) Error() string {
	label := e.label
	if label == "" {
		label = "token"
	}
	if e.status == http.StatusTooManyRequests || e.status >= 500 {
		return fmt.Sprintf("oauth %s HTTP %d", label, e.status)
	}
	return fmt.Sprintf("%v: %s HTTP %d", ErrOAuthInvalidToken, label, e.status)
}

func (e *oauthHTTPStatusError) Unwrap() error {
	if e.status == http.StatusTooManyRequests || e.status >= 500 {
		return nil
	}
	return ErrOAuthInvalidToken
}

func (e *oauthHTTPStatusError) HTTPStatusCode() int {
	return e.status
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
	ClientID     string `json:"client_id"`
}

// EnsureAccessToken 返回可用的 access_token；临近过期时以独立 flight 单飞刷新，防止并发轮次耗尽轮转 refresh_token 或相互毒化。
func (m *ChatGPTOAuthManager) EnsureAccessToken(ctx context.Context) (string, error) {
	m.stateMu.Lock()
	st, connected, err := m.loadLocked()
	m.stateMu.Unlock()
	if err != nil {
		return "", err
	}
	if !connected {
		return "", ErrOAuthInvalidToken
	}
	if isAccessTokenFresh(st, m.cfg.Now()) {
		return st.AccessToken, nil
	}

	m.refreshMu.Lock()
	flight := m.inflight
	isLeader := false
	if flight == nil {
		flight = &refreshFlight{done: make(chan struct{})}
		m.inflight = flight
		isLeader = true
	}
	m.refreshMu.Unlock()

	if isLeader {
		// 使用独立有界超时执行上游刷新，避免单个短超时调用者取消时拖垮同批所有等待者。
		go func(f *refreshFlight) {
			rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			tok, rerr := m.refreshWithGenCheck(rctx)
			f.tok = tok
			f.err = rerr
			m.refreshMu.Lock()
			if m.inflight == f {
				m.inflight = nil
			}
			close(f.done)
			m.refreshMu.Unlock()
		}(flight)
	}

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-flight.done:
		return flight.tok, flight.err
	}
}

func (m *ChatGPTOAuthManager) refreshWithGenCheck(ctx context.Context) (string, error) {
	m.stateMu.Lock()
	st, connected, err := m.loadLocked()
	startGen := m.authGen
	m.stateMu.Unlock()
	if err != nil || !connected || st.RefreshToken == "" {
		return "", ErrOAuthInvalidToken
	}
	if isAccessTokenFresh(st, m.cfg.Now()) {
		return st.AccessToken, nil
	}
	tokenURL := st.TokenURL
	if tokenURL == "" {
		disc, derr := m.discover(ctx)
		if derr != nil {
			return "", derr
		}
		tokenURL = disc.TokenEndpoint
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {st.RefreshToken},
		"client_id":     {st.ClientID},
		"resource":      {ChatGPTBaseURL},
	}
	tokResp, statusCode, rawErr, err := m.postTokenForm(ctx, tokenURL, form)
	if err != nil {
		if isPermanentRefreshError(statusCode, rawErr) {
			m.stateMu.Lock()
			if m.authGen == startGen {
				cur, curOK, _ := m.loadLocked()
				if curOK {
					cur.Enabled = false
					cur.AccessToken = ""
					cur.RefreshToken = ""
					_ = m.saveStateLocked(cur)
					m.authGen++
				}
			}
			m.stateMu.Unlock()
		}
		return "", err
	}

	ttl := normalizeTTLSeconds(tokResp.ExpiresIn)
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	// 刷新请求期间若已被换号或解绑（authGen 变化），绝不将过时令牌回写覆盖盘面。
	if m.authGen != startGen {
		latest, latestOK, lerr := m.loadLocked()
		if lerr == nil && latestOK && latest.AccessToken != "" {
			return latest.AccessToken, nil
		}
		return "", ErrOAuthInvalidToken
	}
	latest, latestOK, _ := m.loadLocked()
	if latestOK {
		st.Name = latest.Name
		st.Enabled = latest.Enabled
		st.Models = latest.Models
	}
	st.AccessToken = tokResp.AccessToken
	if tokResp.RefreshToken != "" {
		st.RefreshToken = tokResp.RefreshToken
	}
	if tokResp.ClientID != "" {
		st.ClientID = tokResp.ClientID
	}
	st.TTLSeconds = ttl
	st.ExpiresAt = m.cfg.Now().Unix() + ttl
	if err := m.saveStateLocked(st); err != nil {
		return "", err
	}
	m.authGen++
	return st.AccessToken, nil
}

func isPermanentRefreshError(statusCode int, rawBody string) bool {
	if statusCode == http.StatusUnauthorized {
		return true
	}
	var doc struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(rawBody)), &doc) == nil {
		switch strings.ToLower(strings.TrimSpace(doc.Error)) {
		case "invalid_grant", "invalid_client", "unauthorized_client":
			return true
		}
	}
	return false
}

func normalizeTTLSeconds(expiresIn int64) int64 {
	if expiresIn <= 0 {
		return chatGPTDefaultTTLSeconds
	}
	return expiresIn
}

func isAccessTokenFresh(st ChatGPTAuthState, now time.Time) bool {
	if st.AccessToken == "" || st.ExpiresAt <= 0 {
		return false
	}
	lead := int64(chatGPTRefreshLeadSeconds)
	if st.TTLSeconds > 0 {
		half := st.TTLSeconds / 2
		if half < lead {
			lead = max(int64(1), half)
		}
	}
	return now.Unix()+lead < st.ExpiresAt
}

func (m *ChatGPTOAuthManager) discover(ctx context.Context) (oidcDiscovery, error) {
	// 安全 fail-closed：OIDC discovery 失败时绝不降级到无 jwks_uri 的静态端点。
	return fetchOIDCDiscovery(ctx, m.cfg.HTTPClient, m.cfg.IssuerURL)
}

func buildAuthorizeURL(authEndpoint, hostID, challenge, redirectURI, state string) string {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {chatGPTDynamicClientID},
		"agent_name_hint":       {chatGPTAgentNameHint},
		"ext_agent_host_id":     {hostID},
		"redirect_uri":          {redirectURI},
		"scope":                 {chatGPTScopes},
		"resource":              {ChatGPTBaseURL},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(authEndpoint, "?") {
		sep = "&"
	}
	return authEndpoint + sep + q.Encode()
}

func (m *ChatGPTOAuthManager) exchangeCode(ctx context.Context, tokenEndpoint, code, verifier, redirectURI string) (oauthTokenResponse, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {chatGPTDynamicClientID},
		"code_verifier": {verifier},
		"resource":      {ChatGPTBaseURL},
	}
	resp, _, _, err := m.postTokenForm(ctx, tokenEndpoint, form)
	return resp, err
}

func (m *ChatGPTOAuthManager) postTokenForm(ctx context.Context, tokenEndpoint string, form url.Values) (oauthTokenResponse, int, string, error) {
	if err := validateOIDCEndpoint(tokenEndpoint, m.cfg.IssuerURL); err != nil {
		return oauthTokenResponse{}, 0, "", fmt.Errorf("%w: invalid token endpoint: %v", ErrOAuthInvalidToken, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokenResponse{}, 0, "", err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.Header.Set("accept", "application/json")
	req.Header.Set("user-agent", "Plume")
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return oauthTokenResponse{}, 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return oauthTokenResponse{}, resp.StatusCode, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return oauthTokenResponse{}, resp.StatusCode, string(raw), &oauthHTTPStatusError{status: resp.StatusCode, label: "token"}
	}
	var out oauthTokenResponse
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.AccessToken) == "" {
		return oauthTokenResponse{}, resp.StatusCode, string(raw), fmt.Errorf("%w: invalid token payload", ErrOAuthInvalidToken)
	}
	return out, resp.StatusCode, "", nil
}

func (m *ChatGPTOAuthManager) revokeToken(ctx context.Context, revokeEndpoint, clientID, refreshToken string) error {
	if strings.TrimSpace(revokeEndpoint) == "" || strings.TrimSpace(refreshToken) == "" {
		return nil
	}
	if err := validateOIDCEndpoint(revokeEndpoint, m.cfg.IssuerURL); err != nil {
		return fmt.Errorf("%w: invalid revocation endpoint: %v", ErrOAuthInvalidToken, err)
	}
	form := url.Values{
		"token":           {refreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {clientID},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.Header.Set("user-agent", "Plume")
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func randomBase64URL(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return base64.RawURLEncoding.EncodeToString(buf)
}

func newAgentHostUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("urn:uuid:%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
