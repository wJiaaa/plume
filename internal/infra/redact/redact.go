// Package redact 提供全仓统一的密钥脱敏与诊断内容净化能力（纯 Go 标准库，零外部依赖）。
// 覆盖 diagnostics.db、日志、命令文本、工具出参、导出文本与未来 MCP/记忆链路，防止凭据外泄。
package redact

import (
	"regexp"
	"strings"
)

const (
	Placeholder = "[secret]"
	// kvSecretKeyPattern 覆盖常见敏感键名与 token/secret 独立词、分隔符前缀及驼峰边界。
	kvSecretKeyPattern = `(?:(?:[A-Z0-9_.-]+[_.-])?(?:token|secret)|(?-i:[a-z0-9]+(?:Token|Secret))|[A-Z0-9_.-]*(?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|secret[_-]?key|client[_-]?secret|private[_-]?key|password|passwd|session[_-]?token|bearer[_-]?token|cookie|credential))`
)

var (
	// 1. PEM 私钥整块脱敏（多行）。
	pemBlockRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	// 2. HTTP Authorization / Bearer / Basic 凭据头。
	authHeaderRe = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*(?:bearer|basic|token|digest)\s+|bearer\s+|basic\s+)([A-Za-z0-9._~+/=-]{8,})`)
	// 3. 常见认证请求头（x-api-key / api-key / x-auth-token / x-subscription-token 等）。
	apiKeyHeaderRe = regexp.MustCompile(`(?i)\b(x-api-key|api-key|x-auth-token|x-access-token|x-subscription-token|private-token)\s*[:=]\s*["']?([A-Za-z0-9._~+/=-]{8,})["']?`)
	// 4. URL 内嵌用户密码（https://user:pass@host）。
	urlCredRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@"'` + "`" + `]+:)([^/\s@"'` + "`" + `]+)(@)`)
	// 5. 知名云与模型供应商密钥前缀（OpenAI/Anthropic/GitHub/GitLab/Slack/AWS/Google/Stripe/HuggingFace/npm）。
	knownPrefixRe = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{18,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[baprs]-[A-Za-z0-9-]{14,}|AKIA[0-9A-Z]{16}|ASIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|hf_[A-Za-z0-9]{20,}|npm_[A-Za-z0-9]{20,}|(?:rk|pk|sk)_(?:live|test)_[0-9A-Za-z]{16,})\b`)
	// 6. JWT 三段式令牌（header.payload.signature，header 以 eyJ 开头）。
	jwtRe = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	// 7. 命令行/环境变量/JSON 键值与 URL 参数中的敏感字段（KEY/TOKEN/SECRET/PASSWORD/PASSWD/CREDENTIAL）。
	// 要求成对 JSON 双引号键或明确分隔符前导的无引号键，既避免误伤 betoken/max_tokens，也避免误把 URL 路径 "http://host/secret": Refused 错当键值。
	kvSecretRe = regexp.MustCompile(`(?i)((?:"` + kvSecretKeyPattern + `"\s*[:=]|(?:^|[\s,;&?({\[])` + kvSecretKeyPattern + `\s*[:=])\s*["']?)([^\s"',;}{&)\]` + "`" + `]{6,})(["']?)`)
	// 8. curl -u user:pass / --user user:pass / -H 'Authorization: ...' 简写密码。
	curlUserRe = regexp.MustCompile(`(?i)((?:^|\s)(?:-u|--user)\s+["']?[^:\s"']+:?)([^\s"']{3,})(["']?)`)
)

// Text 对任意原始文本执行全套密钥与凭据脱敏，替换为统一占位符 [secret]。
// 先做单遍零分配 ASCII 特征快筛，纯中文长文与无特征正文 1 遍直返 0 堆分配，彻底消除正则回溯热点。
func Text(s string) string {
	if s == "" {
		return s
	}
	var hasAlpha, hasSep, hasAt, hasDot, hasDash, hasUnder bool
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			continue
		}
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
			hasAlpha = true
		} else if b == ':' || b == '=' {
			hasSep = true
		} else if b == '@' {
			hasAt = true
		} else if b == '.' {
			hasDot = true
		} else if b == '-' {
			hasDash = true
		} else if b == '_' {
			hasUnder = true
		}
	}
	// 所有 8 类密钥/凭据正则均必然包含至少一个 ASCII 字母。
	if !hasAlpha {
		return s
	}
	out := s
	if hasDash && strings.Contains(out, "PRIVATE KEY") {
		out = pemBlockRe.ReplaceAllString(out, Placeholder)
	}
	if containsFoldASCII(out, "bearer") || containsFoldASCII(out, "basic") || (hasSep && containsFoldASCII(out, "authorization")) {
		out = authHeaderRe.ReplaceAllString(out, "${1}"+Placeholder)
	}
	if hasSep && hasDash && (containsFoldASCII(out, "key") || containsFoldASCII(out, "token")) {
		out = apiKeyHeaderRe.ReplaceAllString(out, "${1}: "+Placeholder)
	}
	if hasAt && hasSep && strings.Contains(out, "://") {
		out = urlCredRe.ReplaceAllString(out, "${1}"+Placeholder+"${3}")
	}
	if hasKnownSecretPrefixHint(out, hasDash, hasUnder) {
		out = knownPrefixRe.ReplaceAllString(out, Placeholder)
	}
	if hasDot && strings.Contains(out, "eyJ") {
		out = jwtRe.ReplaceAllString(out, Placeholder)
	}
	if hasDash && (containsFoldASCII(out, "-u") || containsFoldASCII(out, "--user")) {
		out = curlUserRe.ReplaceAllString(out, "${1}"+Placeholder+"${3}")
	}
	if hasSep && hasKVSecretKeyHint(out) {
		out = kvSecretRe.ReplaceAllStringFunc(out, func(m string) string {
			sub := kvSecretRe.FindStringSubmatch(m)
			if len(sub) < 4 {
				return m
			}
			val := strings.TrimSpace(sub[2])
			// 跳过明显非密钥的占位词或布尔值。
			low := strings.ToLower(val)
			if low == Placeholder || low == "true" || low == "false" || low == "null" || low == "none" || strings.HasPrefix(val, "$") {
				return m
			}
			return sub[1] + Placeholder + sub[3]
		})
	}
	return out
}

// containsFoldASCII 零分配检查 s 是否包含指定全小写 ASCII 子串（忽略 ASCII 大小写）。
func containsFoldASCII(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 || len(s) < n {
		return false
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func hasKnownSecretPrefixHint(s string, hasDash, hasUnder bool) bool {
	if hasDash && (strings.Contains(s, "sk-") || strings.Contains(s, "glpat-") || strings.Contains(s, "xox")) {
		return true
	}
	if hasUnder && (strings.Contains(s, "gh") || strings.Contains(s, "github_pat_") || strings.Contains(s, "hf_") || strings.Contains(s, "npm_") || strings.Contains(s, "_live_") || strings.Contains(s, "_test_")) {
		return true
	}
	return strings.Contains(s, "AKIA") || strings.Contains(s, "ASIA") || strings.Contains(s, "AIza")
}

func hasKVSecretKeyHint(s string) bool {
	return containsFoldASCII(s, "token") ||
		containsFoldASCII(s, "secret") ||
		containsFoldASCII(s, "key") ||
		containsFoldASCII(s, "pass") ||
		containsFoldASCII(s, "cookie") ||
		containsFoldASCII(s, "credential")
}

// SanitizeDiagnosticMap 递归净化诊断落盘前的任意 JSON 树：
// 1. 按 Electron 基线规则清除 image 块的 data（保留 media 标识，不误伤工具参数中名为 data 的普通字段）；
// 2. 清除 thinking 块的 signature 与 encrypted 密文字段；
// 3. 对全部字符串值做密钥脱敏，且拦截敏感键名（authorization/x-api-key/apiKey/token/secret/password）。
func SanitizeDiagnosticMap(v any) any {
	switch cur := v.(type) {
	case string:
		return Text(cur)
	case []any:
		out := make([]any, len(cur))
		for i, item := range cur {
			out[i] = SanitizeDiagnosticMap(item)
		}
		return out
	case map[string]any:
		typ, _ := cur["type"].(string)
		_, hasMime := cur["mimeType"].(string)
		_, hasMediaType := cur["media_type"].(string)
		isImageBlock := typ == "image" && (hasMime || hasMediaType || cur["media"] != nil || cur["path"] != nil)
		isThinkingBlock := typ == "thinking" && cur["thinking"] != nil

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
			out[k] = SanitizeDiagnosticMap(val)
		}
		return out
	default:
		return v
	}
}

func isSensitiveHeaderOrKey(key string) bool {
	trimmed := strings.TrimSpace(key)
	low := strings.ToLower(trimmed)
	switch low {
	case "authorization", "x-api-key", "api-key", "apikey", "api_key",
		"access_token", "accesstoken", "refresh_token", "refreshtoken",
		"client_secret", "clientsecret", "private_key", "privatekey",
		"password", "passwd", "secret", "token", "x-auth-token",
		"x-access-token", "x-subscription-token", "private-token",
		"cookie", "set-cookie", "credential", "credentials":
		return true
	}
	for _, suf := range []string{"_token", "-token", ".token", "_secret", "-secret", ".secret", "_api_key", "-api-key", "_apikey"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	for _, suf := range []string{"Token", "Secret", "ApiKey", "APIKey", "Password"} {
		if len(trimmed) > len(suf) && strings.HasSuffix(trimmed, suf) {
			return true
		}
	}
	return false
}
