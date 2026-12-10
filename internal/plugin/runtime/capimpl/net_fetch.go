// net_fetch.go 实现受控 net.fetch 网络代理：复用 infra/netguard 抗 SSRF 客户端与 capgate.MatchDomain 域名白名单，并校验重定向与响应体/超时上限。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/infra/netguard"
	"plume/internal/plugin/host/capgate"
)

const (
	defaultFetchTimeout = 30 * time.Second
	maxFetchTimeout     = 30 * time.Second
	maxFetchRedirects   = 5
)

var (
	errSSRFBlocked  = errors.New("ssrf target blocked")
	errSchemeDenied = errors.New("disallowed url scheme")
	errDomainDenied = errors.New("target domain not in capability allowlist")
)

type fetchRequest struct {
	Method    string            `json:"method,omitempty"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      string            `json:"body,omitempty"`
	TimeoutMs int               `json:"timeoutMs,omitempty"`
}

type fetchResult struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body"`
}

func (r *Router) handleNetFetch(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var in fetchRequest
	if err := decodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	method, err := normalizeFetchMethod(in.Method)
	if err != nil {
		return nil, err
	}
	parsedURL, err := parseFetchURL(in.URL)
	if err != nil {
		return nil, err
	}
	allowedDomains := callerNetFetchDomains(req.Caller)
	enforceSSRF := r.httpClient == nil
	if err := validateFetchTarget(parsedURL, allowedDomains, enforceSSRF); err != nil {
		return nil, mapFetchError(ctx, nil, err)
	}

	timeout := defaultFetchTimeout
	if in.TimeoutMs > 0 {
		d := time.Duration(in.TimeoutMs) * time.Millisecond
		if d < maxFetchTimeout {
			timeout = d
		} else {
			timeout = maxFetchTimeout
		}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var bodyReader io.Reader
	if in.Body != "" {
		bodyReader = strings.NewReader(in.Body)
	}
	httpReq, err := http.NewRequestWithContext(fetchCtx, method, parsedURL.String(), bodyReader)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid fetch request: "+err.Error())
	}
	for k, v := range in.Headers {
		if strings.TrimSpace(k) == "" {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	client, ownedClient := r.buildFetchClient(timeout, allowedDomains, enforceSSRF)
	if ownedClient {
		defer client.CloseIdleConnections()
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, mapFetchError(ctx, fetchCtx, err)
	}
	defer resp.Body.Close()

	limit := r.maxFetchBytes
	if limit <= 0 {
		limit = defaultMaxFetchBytes
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, mapFetchError(ctx, fetchCtx, err)
	}
	if int64(len(rawBody)) > limit {
		return nil, pluginapi.NewError(pluginapi.CodeQuotaExceeded, fmt.Sprintf("response body exceeds %d byte limit", limit))
	}

	headers := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			headers[k] = strings.Join(vals, ", ")
		}
	}
	return marshalJSON(fetchResult{
		Status:  resp.StatusCode,
		Headers: headers,
		Body:    string(rawBody),
	})
}

func (r *Router) buildFetchClient(timeout time.Duration, allowedDomains []string, enforceSSRF bool) (*http.Client, bool) {
	wrapRedirect := func(base func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
		return func(nextReq *http.Request, via []*http.Request) error {
			if len(via) >= maxFetchRedirects {
				return fmt.Errorf("too many redirects (max %d)", maxFetchRedirects)
			}
			if err := validateFetchTarget(nextReq.URL, allowedDomains, enforceSSRF); err != nil {
				return err
			}
			// 跨源重定向自动剥离认证凭据，避免令牌泄漏到第三方目标。
			if len(via) > 0 && !sameOrigin(via[0].URL, nextReq.URL) {
				nextReq.Header.Del("Authorization")
				nextReq.Header.Del("Cookie")
			}
			if base != nil {
				if err := base(nextReq, via); err != nil {
					if enforceSSRF && isNetguardPolicyError(err) {
						return fmt.Errorf("%w: %v", errSSRFBlocked, err)
					}
					return err
				}
			}
			return nil
		}
	}

	if r.httpClient != nil {
		cloned := *r.httpClient
		cloned.CheckRedirect = wrapRedirect(r.httpClient.CheckRedirect)
		return &cloned, false
	}

	var hostValidator func(host string) error
	if len(allowedDomains) > 0 {
		hostValidator = func(host string) error {
			if !capgate.MatchDomain(host, allowedDomains) {
				return fmt.Errorf("%w: %s", errDomainDenied, host)
			}
			return nil
		}
	}
	client := netguard.NewClient(netguard.Options{
		Timeout:           timeout,
		MaxRedirects:      maxFetchRedirects,
		AllowHTTP:         true,
		AllowLoopback:     false,
		AllowTunnelFakeIP: true,
		HostValidator:     hostValidator,
	})
	client.CheckRedirect = wrapRedirect(client.CheckRedirect)
	return client, true
}

func parseFetchURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "net.fetch requires url")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid fetch url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("%s: %s", errSchemeDenied.Error(), u.Scheme))
	}
	if u.Hostname() == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "fetch url missing host")
	}
	return u, nil
}

func validateFetchTarget(u *url.URL, allowedDomains []string, enforceSSRF bool) error {
	if u == nil {
		return errSchemeDenied
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: %s", errSchemeDenied, u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: empty host", errSSRFBlocked)
	}
	if len(allowedDomains) > 0 && !capgate.MatchDomain(host, allowedDomains) {
		return fmt.Errorf("%w: %s", errDomainDenied, host)
	}
	if enforceSSRF {
		if _, err := netguard.ValidateURL(u.String(), true, false); err != nil {
			return fmt.Errorf("%w: %v", errSSRFBlocked, err)
		}
	}
	return nil
}

func callerNetFetchDomains(caller capgate.CallerIdentity) []string {
	for _, g := range caller.Capabilities {
		if g.Name == pluginapi.CapNetFetch && len(g.Domains) > 0 {
			return g.Domains
		}
	}
	return nil
}

func normalizeFetchMethod(raw string) (string, error) {
	m := strings.ToUpper(strings.TrimSpace(raw))
	if m == "" {
		return http.MethodGet, nil
	}
	switch m {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
		return m, nil
	default:
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported http method %q", raw))
	}
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func isNetguardPolicyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errSSRFBlocked) || errors.Is(err, errSchemeDenied) || errors.Is(err, errDomainDenied) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, token := range []string{
		"ssrf", "loopback", "private", "link-local", "link local",
		"multicast", "unspecified", "reserved", "disallowed", "not allowed",
		"blocked", "forbidden", "non-global", "local address", "localhost",
	} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}

func mapFetchError(parentCtx, fetchCtx context.Context, err error) error {
	if errors.Is(err, errSSRFBlocked) || errors.Is(err, errSchemeDenied) || errors.Is(err, errDomainDenied) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, err.Error())
	}
	if parentCtx != nil && parentCtx.Err() != nil {
		return capgate.ContextError(parentCtx)
	}
	if errors.Is(err, context.DeadlineExceeded) || (fetchCtx != nil && errors.Is(fetchCtx.Err(), context.DeadlineExceeded)) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "net.fetch timed out")
	}
	if errors.Is(err, context.Canceled) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "net.fetch cancelled")
	}
	if isNetguardPolicyError(err) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, err.Error())
	}
	return pluginapi.NewError(pluginapi.CodeHandlerError, "net.fetch failed: "+err.Error())
}
