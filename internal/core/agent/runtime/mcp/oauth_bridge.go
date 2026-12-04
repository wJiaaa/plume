// oauth_bridge.go 负责 Manager 的远程 OAuth 登录/登出协调、环境占位符展开与默认传输实例构造。
package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/workspace/sandbox"
)

func init() {
	// 将全仓统一 redact.Text（经 transport 桥接）注入 oauth 子包，保持 ADR-0005 包依赖边界洁净。
	oauth.SetRedactor(transport.RedactText)
}

// UsesOAuth 判断指定远程 MCP 服务器是否通过 OAuth 2.0 授权访问。
func (m *Manager) UsesOAuth(server ServerConfig) bool {
	resolved, _ := m.resolveWithEnv(server)
	target := oauthTarget(resolved)
	return oauth.UsesOAuth(target.Transport, target.Headers)
}

// LoginDefault 使用默认 OAuth 参数发起交互式登录并在成功后自动重连。
func (m *Manager) LoginDefault(ctx context.Context, server ServerConfig, onAuthURL func(string) error) (*OAuthTokens, error) {
	return m.Login(ctx, server, onAuthURL, oauth.LoginOptions{})
}

// SignedIn 查询远程 OAuth 服务是否持有有效未提权令牌。
func (m *Manager) SignedIn(server ServerConfig) (bool, error) {
	resolved, missing := m.resolveWithEnv(server)
	if len(missing) > 0 {
		return false, nil
	}
	return m.oauthStore.SignedIn(oauthTarget(resolved))
}

// Login 执行远程 OAuth 2.0 + PKCE 交互式登录，成功后自动重连该服务。
func (m *Manager) Login(ctx context.Context, server ServerConfig, onAuthURL func(string) error, opts oauth.LoginOptions) (*OAuthTokens, error) {
	resolved, missing := m.resolveWithEnv(server)
	if len(missing) > 0 {
		return nil, errors.New("mcp oauth: server has unresolved placeholders")
	}
	target := oauthTarget(resolved)
	if !oauth.UsesOAuth(target.Transport, target.Headers) {
		return nil, nil
	}
	tokens, err := m.oauthLogin.Login(ctx, target, onAuthURL, opts)
	if err != nil {
		return nil, err
	}
	if rerr := m.Reconnect(ctx, server.ID); rerr != nil {
		m.warnf(fmt.Sprintf("%s OAuth 登录已保存，但自动重连失败：%s", server.Name, transport.RedactText(rerr.Error())))
	}
	return tokens, nil
}

// Logout 清除指定远程服务的 OAuth 令牌并重连（转为 needs-login）。
func (m *Manager) Logout(ctx context.Context, server ServerConfig) error {
	resolved, _ := m.resolveWithEnv(server)
	target := oauthTarget(resolved)
	if !oauth.UsesOAuth(target.Transport, target.Headers) {
		return nil
	}
	if err := m.oauthStore.Forget(target); err != nil {
		return err
	}
	return m.Reconnect(ctx, server.ID)
}

// ForgetLogin 删除服务时彻底清除其 OAuth 令牌与已注册客户端。
func (m *Manager) ForgetLogin(server ServerConfig) error {
	resolved, missing := m.resolveWithEnv(server)
	if len(missing) > 0 {
		return nil
	}
	target := oauthTarget(resolved)
	if !oauth.UsesOAuth(target.Transport, target.Headers) {
		return nil
	}
	return m.oauthStore.Drop(target)
}

func (m *Manager) baseEnvSlice() []string {
	if m.opts.EnvProvider != nil {
		return m.opts.EnvProvider()
	}
	return sandbox.CommandEnv(nil)
}

func (m *Manager) resolveWithEnv(server ServerConfig) (ServerConfig, []string) {
	var envMap map[string]string
	if server.Transport == TransportStdio || len(store.PlaceholdersOf(server)) > 0 {
		envMap = store.EnvSliceToMap(m.baseEnvSlice())
	}
	missing := store.MissingFor(server, envMap)
	if len(missing) > 0 {
		return server, missing
	}
	return store.ResolveServer(server, envMap), nil
}

func oauthTarget(s ServerConfig) oauth.ServerTarget {
	return oauth.ServerTarget{
		ID:        s.ID,
		Name:      s.Name,
		URL:       s.URL,
		Transport: string(s.Transport),
		Headers:   s.Headers,
	}
}

func defaultTransportFor(server ServerConfig, baseEnv []string, secrets []string, onStderr func(string), auth *oauth.Authorizer) (transport.Transport, error) {
	if server.Transport == TransportStdio {
		return transport.NewStdioTransport(transport.StdioOptions{
			Command:      server.Command,
			Args:         server.Args,
			Env:          server.Env,
			BaseEnv:      baseEnv,
			Secrets:      secrets,
			OnStderrLine: onStderr,
		}), nil
	}
	var hc *http.Client
	if auth != nil {
		hc = auth.HTTPClient()
	}
	if server.Transport == TransportSSE {
		return transport.NewSSETransport(transport.SSEOptions{
			URL:        server.URL,
			Headers:    server.Headers,
			HTTPClient: hc,
		}), nil
	}
	if server.Transport == TransportHTTP {
		return transport.NewStreamableHTTPTransport(transport.StreamableHTTPOptions{
			URL:        server.URL,
			Headers:    server.Headers,
			HTTPClient: hc,
		}), nil
	}
	return nil, fmt.Errorf("mcp: unsupported transport %q", server.Transport)
}
