// auth.go 提供 MCP 回环桥接的来源地址校验、路由路径解析、Bearer 令牌提取与加密随机串生成。
package mcpbridge

import (
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"strings"
)

func isLoopbackRemoteAddr(remoteAddr string) bool {
	ap, err := netip.ParseAddrPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		return false
	}
	return ap.Addr().Unmap().IsLoopback()
}

func parseMCPRouteID(urlPath string) (string, bool) {
	if !strings.HasPrefix(urlPath, mcpPathPrefix) {
		return "", false
	}
	routeID := urlPath[len(mcpPathPrefix):]
	if routeID == "" || strings.ContainsRune(routeID, '/') {
		return "", false
	}
	return routeID, true
}

func extractBearerToken(authHeader string) (string, bool) {
	scheme, rest, found := strings.Cut(strings.TrimSpace(authHeader), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(rest)
	return token, token != ""
}

func randomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
