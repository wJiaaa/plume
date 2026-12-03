// chatgpt_jwt.go 实现 OIDC Discovery 安全校验、JWKS RS256/ES256 强制验签与 id_token 声明验证。
package providers

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type oidcDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type idTokenClaims struct {
	Subject     string
	Email       string
	WorkspaceID string
}

type jwksDocument struct {
	Keys []jwkKey `json:"keys"`
}

type jwkKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func fetchOIDCDiscovery(ctx context.Context, client *http.Client, issuer string) (oidcDiscovery, error) {
	base := strings.TrimRight(strings.TrimSpace(issuer), "/")
	if err := validateOIDCEndpoint(base, base); err != nil {
		return oidcDiscovery{}, fmt.Errorf("%w: invalid issuer %q: %v", ErrOAuthInvalidToken, base, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/.well-known/openid-configuration", nil)
	if err != nil {
		return oidcDiscovery{}, err
	}
	req.Header.Set("accept", "application/json")
	req.Header.Set("user-agent", "Plume")
	resp, err := client.Do(req)
	if err != nil {
		return oidcDiscovery{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oidcDiscovery{}, &oauthHTTPStatusError{status: resp.StatusCode, label: "oidc discovery"}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return oidcDiscovery{}, err
	}
	var doc oidcDiscovery
	if err := json.Unmarshal(raw, &doc); err != nil {
		return oidcDiscovery{}, err
	}
	// OIDC Discovery §4.3：discovery 返回的 issuer 必须与请求配置的 issuer 严格一致，防止 Issuer Mix-Up。
	if strings.TrimRight(strings.TrimSpace(doc.Issuer), "/") != base {
		return oidcDiscovery{}, fmt.Errorf("%w: discovery issuer mismatch %q", ErrOAuthInvalidToken, doc.Issuer)
	}
	if err := validateOIDCEndpoint(doc.AuthorizationEndpoint, base); err != nil {
		return oidcDiscovery{}, fmt.Errorf("%w: invalid authorization_endpoint: %v", ErrOAuthInvalidToken, err)
	}
	if err := validateOIDCEndpoint(doc.TokenEndpoint, base); err != nil {
		return oidcDiscovery{}, fmt.Errorf("%w: invalid token_endpoint: %v", ErrOAuthInvalidToken, err)
	}
	if err := validateOIDCEndpoint(doc.JWKSURI, base); err != nil {
		return oidcDiscovery{}, fmt.Errorf("%w: invalid jwks_uri: %v", ErrOAuthInvalidToken, err)
	}
	if strings.TrimSpace(doc.RevocationEndpoint) != "" {
		if err := validateOIDCEndpoint(doc.RevocationEndpoint, base); err != nil {
			return oidcDiscovery{}, fmt.Errorf("%w: invalid revocation_endpoint: %v", ErrOAuthInvalidToken, err)
		}
	}
	return doc, nil
}

// validateOIDCEndpoint 校验 OIDC 端点必须为无 userinfo 的 https:// URL；
// 仅当配置的 issuer 本身为本地环回测试地址时才允许端点使用环回 http://。
func validateOIDCEndpoint(rawURL, issuerURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("empty endpoint")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("malformed url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return nil
	}
	if scheme == "http" && isLoopbackHTTPURL(issuerURL) && isLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("disallowed scheme %q", u.Scheme)
}

func isLoopbackHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Scheme, "http") && isLoopbackHost(u.Hostname())
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func verifyIDToken(
	ctx context.Context,
	client *http.Client,
	rawJWT string,
	expectedIssuer string,
	expectedAudiences []string,
	jwksURI string,
	now time.Time,
) (idTokenClaims, error) {
	wantIss := strings.TrimRight(strings.TrimSpace(expectedIssuer), "/")
	if wantIss == "" || strings.TrimSpace(jwksURI) == "" {
		return idTokenClaims{}, fmt.Errorf("%w: issuer and jwks_uri are required", ErrOAuthInvalidToken)
	}
	if err := validateOIDCEndpoint(jwksURI, wantIss); err != nil {
		return idTokenClaims{}, fmt.Errorf("%w: invalid jwks_uri: %v", ErrOAuthInvalidToken, err)
	}
	parts := strings.Split(strings.TrimSpace(rawJWT), ".")
	if len(parts) != 3 {
		return idTokenClaims{}, fmt.Errorf("%w: malformed jwt", ErrOAuthInvalidToken)
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return idTokenClaims{}, fmt.Errorf("%w: invalid jwt header", ErrOAuthInvalidToken)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return idTokenClaims{}, fmt.Errorf("%w: parse jwt header", ErrOAuthInvalidToken)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) == 0 {
		return idTokenClaims{}, fmt.Errorf("%w: invalid jwt signature encoding", ErrOAuthInvalidToken)
	}
	if err := verifyJWTSignatureWithJWKS(ctx, client, jwksURI, hdr.Alg, hdr.Kid, parts[0]+"."+parts[1], sig); err != nil {
		return idTokenClaims{}, err
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return idTokenClaims{}, fmt.Errorf("%w: invalid jwt payload", ErrOAuthInvalidToken)
	}
	var rawClaims map[string]any
	if err := json.Unmarshal(payloadBytes, &rawClaims); err != nil {
		return idTokenClaims{}, fmt.Errorf("%w: parse jwt payload", ErrOAuthInvalidToken)
	}

	iss := strings.TrimRight(claimString(rawClaims, "iss"), "/")
	sub := claimString(rawClaims, "sub")
	email := claimString(rawClaims, "email")
	exp := claimInt64(rawClaims, "exp")
	nbf := claimInt64(rawClaims, "nbf")

	if sub == "" {
		return idTokenClaims{}, fmt.Errorf("%w: missing sub claim", ErrOAuthInvalidToken)
	}
	if iss != wantIss {
		return idTokenClaims{}, fmt.Errorf("%w: issuer mismatch %q", ErrOAuthInvalidToken, iss)
	}
	// OIDC Core §3.1.3.7：exp 必填，允许 60 秒时钟漂移。
	if exp <= 0 || now.Unix() > exp+60 {
		return idTokenClaims{}, fmt.Errorf("%w: id_token missing or expired exp", ErrOAuthInvalidToken)
	}
	if nbf > 0 && now.Unix()+60 < nbf {
		return idTokenClaims{}, fmt.Errorf("%w: id_token not yet valid", ErrOAuthInvalidToken)
	}
	if err := verifyAudienceClaims(rawClaims, expectedAudiences); err != nil {
		return idTokenClaims{}, err
	}

	return idTokenClaims{
		Subject:     sub,
		Email:       email,
		WorkspaceID: extractWorkspaceClaim(rawClaims),
	}, nil
}

func verifyAudienceClaims(claims map[string]any, expected []string) error {
	allowed := map[string]bool{}
	for _, a := range expected {
		if s := strings.TrimSpace(a); s != "" {
			allowed[s] = true
		}
	}
	if len(allowed) == 0 {
		return fmt.Errorf("%w: missing expected audience", ErrOAuthInvalidToken)
	}
	switch aud := claims["aud"].(type) {
	case string:
		if !allowed[strings.TrimSpace(aud)] {
			return fmt.Errorf("%w: aud claim mismatch", ErrOAuthInvalidToken)
		}
		if azp := claimString(claims, "azp"); azp != "" && !allowed[azp] {
			return fmt.Errorf("%w: azp claim mismatch", ErrOAuthInvalidToken)
		}
		return nil
	case []any:
		matched := false
		for _, item := range aud {
			if s, ok := item.(string); ok && allowed[strings.TrimSpace(s)] {
				matched = true
			}
		}
		if !matched {
			return fmt.Errorf("%w: aud claim mismatch", ErrOAuthInvalidToken)
		}
		azp := claimString(claims, "azp")
		if (len(aud) > 1 && !allowed[azp]) || (azp != "" && !allowed[azp]) {
			return fmt.Errorf("%w: azp claim mismatch", ErrOAuthInvalidToken)
		}
		return nil
	}
	return fmt.Errorf("%w: missing or invalid aud claim", ErrOAuthInvalidToken)
}

func verifyJWTSignatureWithJWKS(ctx context.Context, client *http.Client, jwksURI, alg, kid, signingInput string, sig []byte) error {
	if alg != "RS256" && alg != "ES256" {
		return fmt.Errorf("%w: unsupported jwt alg %q", ErrOAuthInvalidToken, alg)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return err
	}
	req.Header.Set("accept", "application/json")
	req.Header.Set("user-agent", "Plume")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: fetch jwks: %v", ErrOAuthInvalidToken, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: jwks HTTP %d", ErrOAuthInvalidToken, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	var doc jwksDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: parse jwks: %v", ErrOAuthInvalidToken, err)
	}
	digest := sha256.Sum256([]byte(signingInput))
	for _, key := range doc.Keys {
		if key.Use != "" && key.Use != "sig" {
			continue
		}
		if key.Alg != "" && key.Alg != alg {
			continue
		}
		if kid != "" && key.Kid != kid {
			continue
		}
		if err := verifyWithJWK(key, alg, digest[:], sig); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: signature verification failed", ErrOAuthInvalidToken)
}

func verifyWithJWK(key jwkKey, alg string, digest, sig []byte) error {
	switch alg {
	case "RS256":
		if key.Kty != "RSA" {
			return ErrOAuthInvalidToken
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(key.N)
		if err != nil {
			return err
		}
		n := new(big.Int).SetBytes(nBytes)
		if n.BitLen() < 2048 {
			return ErrOAuthInvalidToken
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(key.E)
		if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
			return ErrOAuthInvalidToken
		}
		var eVal uint64
		for _, b := range eBytes {
			eVal = (eVal << 8) | uint64(b)
		}
		if eVal < 3 || eVal%2 == 0 || eVal > (1<<31)-1 {
			return ErrOAuthInvalidToken
		}
		pub := &rsa.PublicKey{N: n, E: int(eVal)}
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest, sig)
	case "ES256":
		if key.Kty != "EC" || key.Crv != "P-256" || len(sig) != 64 {
			return ErrOAuthInvalidToken
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(key.X)
		if err != nil || len(xBytes) != 32 {
			return ErrOAuthInvalidToken
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(key.Y)
		if err != nil || len(yBytes) != 32 {
			return ErrOAuthInvalidToken
		}
		x := new(big.Int).SetBytes(xBytes)
		y := new(big.Int).SetBytes(yBytes)
		if !elliptic.P256().IsOnCurve(x, y) {
			return ErrOAuthInvalidToken
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
		r := new(big.Int).SetBytes(sig[:32])
		s := new(big.Int).SetBytes(sig[32:])
		if !ecdsa.Verify(pub, digest, r, s) {
			return ErrOAuthInvalidToken
		}
		return nil
	default:
		return ErrOAuthInvalidToken
	}
}

func claimString(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func claimInt64(m map[string]any, key string) int64 {
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	default:
		return 0
	}
}

func extractWorkspaceClaim(claims map[string]any) string {
	if ws := claimString(claims, "workspace_id"); ws != "" {
		return ws
	}
	if auth, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
		if ws := claimString(auth, "chatgpt_account_id"); ws != "" {
			return ws
		}
		if ws := claimString(auth, "organization_id"); ws != "" {
			return ws
		}
	}
	return ""
}
