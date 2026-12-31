// discovery.go 实现 OAuth 2.0 挑战探测、RFC 9728 受保护资源元数据发现、RFC 8414/OIDC 授权服务器发现与可选 RFC 7591 动态客户端注册（DCR）。
package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"plume/internal/infra/redact"
)

// ChallengeResult 保存前置未鉴权探测得到的元数据地址与建议 scope。
type ChallengeResult struct {
	ResourceMetadataURL string
	Scope               string
}

// ProbeChallenge 不携带令牌轻探远程 MCP 端点，读取 401/403 WWW-Authenticate 挑战参数。
func ProbeChallenge(ctx context.Context, client *http.Client, server ServerTarget) ChallengeResult {
	allowLoopback := isLoopbackDebugURL(server.URL)
	if _, err := ValidateEndpointURL(server.URL, allowLoopback); err != nil {
		return ChallengeResult{}
	}
	guarded := noCrossOriginClient(client, allowLoopback)
	pctx, cancel := context.WithTimeout(ctx, ChallengeTimeout)
	defer cancel()

	var req *http.Request
	var err error
	if server.Transport == "sse" {
		req, err = http.NewRequestWithContext(pctx, http.MethodGet, server.URL, nil)
		if err == nil {
			req.Header.Set("Accept", "text/event-stream")
		}
	} else {
		body := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"plume","version":"0.1.0"}}}`
		req, err = http.NewRequestWithContext(pctx, http.MethodPost, server.URL, strings.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
		}
	}
	if err != nil {
		return ChallengeResult{}
	}
	for k, v := range server.Headers {
		req.Header.Set(k, v)
	}
	resp, err := guarded.Do(req)
	if err != nil {
		return ChallengeResult{}
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // 排空探查响应体以便连接池复用
		_ = resp.Body.Close()                                       // 关闭探查响应体释放连接
	}()
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return ChallengeResult{}
	}
	p := ParseWWWAuthenticate(resp.Header.Get("WWW-Authenticate"))
	return ChallengeResult{
		ResourceMetadataURL: p.ResourceMetadataURL,
		Scope:               p.Scope,
	}
}

// Discover 按 RFC 9728 -> RFC 8414 -> OIDC 顺序发现远程 MCP 服务的 OAuth 端点元数据。
func Discover(ctx context.Context, client *http.Client, serverURL, resourceMetadataURL string) (*DiscoveryState, error) {
	allowLoopback := isLoopbackDebugURL(serverURL)
	parsedServer, err := ValidateEndpointURL(serverURL, allowLoopback)
	if err != nil {
		return nil, err
	}
	guarded := noCrossOriginClient(client, allowLoopback)

	validExplicitRM := ""
	if trimmedRM := strings.TrimSpace(resourceMetadataURL); trimmedRM != "" {
		if _, verr := ValidateEndpointURL(trimmedRM, allowLoopback); verr == nil {
			validExplicitRM = trimmedRM
		}
	}

	state := &DiscoveryState{ResourceMetadataURL: validExplicitRM}
	rmCandidates := protectedResourceCandidates(parsedServer, validExplicitRM)
	for _, cand := range rmCandidates {
		if _, verr := ValidateEndpointURL(cand, allowLoopback); verr != nil {
			continue
		}
		var rm ProtectedResourceMetadata
		if ok, ferr := fetchJSON(ctx, guarded, cand, &rm, allowLoopback); ferr == nil && ok {
			state.ResourceMetadata = &rm
			state.ResourceMetadataURL = cand
			break
		}
	}

	authServerURL := originOf(parsedServer)
	if state.ResourceMetadata != nil && len(state.ResourceMetadata.AuthorizationServers) > 0 {
		if first := strings.TrimSpace(state.ResourceMetadata.AuthorizationServers[0]); first != "" {
			if _, verr := ValidateEndpointURL(first, allowLoopback); verr != nil {
				return nil, verr
			}
			authServerURL = first
		}
	}
	state.AuthorizationServerURL = authServerURL

	parsedAuth, err := ValidateEndpointURL(authServerURL, allowLoopback)
	if err == nil {
		for _, cand := range authServerCandidates(parsedAuth) {
			var asm AuthServerMetadata
			if ok, ferr := fetchJSON(ctx, guarded, cand, &asm, allowLoopback); ferr == nil && ok &&
				asm.AuthorizationEndpoint != "" && asm.TokenEndpoint != "" {
				if verr := validateAuthServerMetadata(&asm, allowLoopback); verr != nil {
					return nil, verr
				}
				state.AuthServerMetadata = &asm
				if asm.Issuer != "" {
					state.AuthorizationServerURL = asm.Issuer
				}
				break
			}
		}
	}

	if state.AuthServerMetadata == nil && state.ResourceMetadata == nil {
		return nil, &LoginError{Code: LoginErrNoMetadata}
	}
	if state.AuthServerMetadata == nil {
		return nil, &LoginError{Code: LoginErrNoMetadata, Detail: "missing authorization server metadata"}
	}
	return state, nil
}

func validateAuthServerMetadata(asm *AuthServerMetadata, allowLoopback bool) error {
	if strings.TrimSpace(asm.Issuer) != "" {
		if _, err := ValidateEndpointURL(asm.Issuer, allowLoopback); err != nil {
			return err
		}
	}
	if _, err := ValidateEndpointURL(asm.AuthorizationEndpoint, allowLoopback); err != nil {
		return err
	}
	if _, err := ValidateEndpointURL(asm.TokenEndpoint, allowLoopback); err != nil {
		return err
	}
	if strings.TrimSpace(asm.RegistrationEndpoint) != "" {
		if _, err := ValidateEndpointURL(asm.RegistrationEndpoint, allowLoopback); err != nil {
			return err
		}
	}
	return nil
}

// RegisterClient 在服务端提供 registration_endpoint 时执行 RFC 7591 动态客户端注册（DCR）。
// 是否允许本机回环调试端点严格以配置的 serverURL 判定，防止恶意授权元数据通过伪造 issuer 提权放行回环。
func RegisterClient(ctx context.Context, client *http.Client, serverURL, regEndpoint, issuer, redirectURI, scope string) (*ClientInfo, error) {
	allowLoopback := isLoopbackDebugURL(serverURL)
	if strings.TrimSpace(issuer) != "" {
		if _, err := ValidateEndpointURL(issuer, allowLoopback); err != nil {
			return nil, err
		}
	}
	if _, err := ValidateEndpointURL(regEndpoint, allowLoopback); err != nil {
		return nil, err
	}
	guarded := noCrossOriginClient(client, allowLoopback)

	payload := map[string]any{
		"client_name":                "Plume",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	if strings.TrimSpace(scope) != "" {
		payload["scope"] = strings.TrimSpace(scope)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, regEndpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := guarded.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // 排空剩余响应体以复用连接
		_ = resp.Body.Close()                                       // 释放 DCR 响应体
	}()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp oauth dcr failed (%d): %s", resp.StatusCode, redact.Text(strings.TrimSpace(string(body))))
	}
	var out ClientInfo
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("mcp oauth dcr decode: %w", err)
	}
	if strings.TrimSpace(out.ClientID) == "" {
		return nil, fmt.Errorf("mcp oauth dcr returned empty client_id")
	}
	if len(out.RedirectURIs) == 0 {
		out.RedirectURIs = []string{redirectURI}
	}
	if out.Issuer == "" {
		out.Issuer = issuer
	}
	return &out, nil
}

func protectedResourceCandidates(server *url.URL, explicit string) []string {
	var out []string
	if strings.TrimSpace(explicit) != "" {
		out = append(out, strings.TrimSpace(explicit))
	}
	origin := originOf(server)
	path := strings.TrimRight(server.EscapedPath(), "/")
	if path != "" && path != "/" {
		out = append(out, origin+"/.well-known/oauth-protected-resource"+path)
	}
	out = append(out, origin+"/.well-known/oauth-protected-resource")
	return dedupStrings(out)
}

func authServerCandidates(as *url.URL) []string {
	origin := originOf(as)
	path := strings.TrimRight(as.EscapedPath(), "/")
	var out []string
	if path != "" && path != "/" {
		out = append(out,
			origin+"/.well-known/oauth-authorization-server"+path,
			origin+"/.well-known/openid-configuration"+path,
			origin+path+"/.well-known/openid-configuration",
		)
	}
	out = append(out,
		origin+"/.well-known/oauth-authorization-server",
		origin+"/.well-known/openid-configuration",
	)
	return dedupStrings(out)
}

func originOf(u *url.URL) string {
	return u.Scheme + "://" + u.Host
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func fetchJSON(ctx context.Context, client *http.Client, targetURL string, dst any, allowLoopback bool) (bool, error) {
	if _, err := ValidateEndpointURL(targetURL, allowLoopback); err != nil {
		return false, err
	}
	guarded := noCrossOriginClient(client, allowLoopback)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := guarded.Do(req)
	if err != nil {
		return false, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // 排空元数据响应体以复用连接
		_ = resp.Body.Close()                                       // 关闭元数据响应体
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, err
	}
	return true, nil
}
