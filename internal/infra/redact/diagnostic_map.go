// diagnostic_map.go 实现诊断落盘前的 JSON 树递归净化、敏感键拦截与按字节安全截断（支持只读拷贝与原地有界净化）。
package redact

import (
	"strings"
	"unicode/utf8"
)

var (
	sensitiveKeyLowerSuffixes = [...]string{"_token", "-token", ".token", "_secret", "-secret", ".secret", "_api_key", "-api-key", "_apikey"}
	sensitiveKeyCamelSuffixes = [...]string{"Token", "Secret", "ApiKey", "APIKey", "Password"}
)

// SanitizeDiagnosticMap 递归净化诊断落盘前的任意 JSON 树（保持入参不可变）：
// 1. 按 Electron 基线规则清除 image 块的 data（保留 media 标识，不误伤工具参数中名为 data 的普通字段）；
// 2. 清除 thinking 块的 signature 与 encrypted 密文字段；
// 3. 对全部字符串值做密钥脱敏，且拦截敏感键名（authorization/x-api-key/apiKey/token/secret/password）。
func SanitizeDiagnosticMap(v any) any {
	return sanitizeDiagnosticNode(v, false, 0)
}

// SanitizeDiagnosticMapBounded 原地净化并按单字符串字节硬上限截断刚反序列化出的临时 JSON 树：
// 先剥离 image.data 与 thinking.signature/encrypted，再截断超长字符串后执行脱敏，彻底避免对百 KB 工具输出跑重型正则。
func SanitizeDiagnosticMapBounded(v any, maxStrBytes int) any {
	return sanitizeDiagnosticNode(v, true, maxStrBytes)
}

// ClipUTF8Bytes 按最大字节数沿合法 UTF-8 字符边界截断字符串，超限时附带截断后缀。
func ClipUTF8Bytes(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "... [truncated]", true
}

func sanitizeDiagnosticNode(v any, inPlace bool, maxStrBytes int) any {
	switch cur := v.(type) {
	case string:
		if maxStrBytes > 0 && len(cur) > maxStrBytes {
			cur, _ = ClipUTF8Bytes(cur, maxStrBytes)
		}
		return Text(cur)
	case []any:
		out := cur
		if !inPlace {
			out = make([]any, len(cur))
		}
		for i, item := range cur {
			out[i] = sanitizeDiagnosticNode(item, inPlace, maxStrBytes)
		}
		return out
	case map[string]any:
		typ, _ := cur["type"].(string)
		_, hasMime := cur["mimeType"].(string)
		_, hasMediaType := cur["media_type"].(string)
		isImageBlock := typ == "image" && (hasMime || hasMediaType || cur["media"] != nil || cur["path"] != nil)
		isThinkingBlock := typ == "thinking" && cur["thinking"] != nil

		if inPlace {
			for k, val := range cur {
				if isImageBlock && k == "data" {
					cur[k] = ""
					continue
				}
				if isThinkingBlock && (k == "signature" || k == "encrypted") {
					delete(cur, k)
					continue
				}
				if isSensitiveHeaderOrKey(k) {
					if sv, ok := val.(string); ok && strings.TrimSpace(sv) != "" {
						cur[k] = Placeholder
						continue
					}
				}
				cur[k] = sanitizeDiagnosticNode(val, true, maxStrBytes)
			}
			return cur
		}

		out := make(map[string]any, len(cur))
		for k, val := range cur {
			if isImageBlock && k == "data" {
				out[k] = ""
				continue
			}
			if isThinkingBlock && (k == "signature" || k == "encrypted") {
				continue
			}
			if isSensitiveHeaderOrKey(k) {
				if sv, ok := val.(string); ok && strings.TrimSpace(sv) != "" {
					out[k] = Placeholder
					continue
				}
			}
			out[k] = sanitizeDiagnosticNode(val, false, maxStrBytes)
		}
		return out
	default:
		return v
	}
}

func hasSuffixFoldASCII(s, lowerSuffix string) bool {
	n := len(lowerSuffix)
	if len(s) < n {
		return false
	}
	off := len(s) - n
	for i := 0; i < n; i++ {
		b := s[off+i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if b != lowerSuffix[i] {
			return false
		}
	}
	return true
}

func isSensitiveHeaderOrKey(key string) bool {
	trimmed := strings.TrimSpace(key)
	n := len(trimmed)
	if n < 5 {
		return false
	}
	if n <= 32 {
		var buf [32]byte
		for i := 0; i < n; i++ {
			b := trimmed[i]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			buf[i] = b
		}
		switch string(buf[:n]) {
		case "authorization", "x-api-key", "api-key", "apikey", "api_key",
			"access_token", "accesstoken", "refresh_token", "refreshtoken",
			"client_secret", "clientsecret", "private_key", "privatekey",
			"password", "passwd", "secret", "token", "x-auth-token",
			"x-access-token", "x-subscription-token", "private-token",
			"cookie", "set-cookie", "credential", "credentials":
			return true
		}
	}
	for _, suf := range sensitiveKeyLowerSuffixes {
		if hasSuffixFoldASCII(trimmed, suf) {
			return true
		}
	}
	for _, suf := range sensitiveKeyCamelSuffixes {
		if n > len(suf) && strings.HasSuffix(trimmed, suf) {
			return true
		}
	}
	return false
}
