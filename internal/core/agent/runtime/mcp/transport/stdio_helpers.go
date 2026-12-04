// stdio_helpers.go 提供 stdio 传输层无状态辅助能力：stderr 密钥脱敏、有界行读取与跨平台环境变量合并。
package transport

import (
	"bufio"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

// RedactText 转发调用全仓统一 redact.Text 对错误与诊断文本脱敏。
func RedactText(s string) string {
	return redact.Text(s)
}

// SanitizeText 先替换显式秘密字面值，再经 redact.Text 脱敏。
func SanitizeText(raw string, explicitSecrets []string) string {
	out := raw
	for _, sec := range explicitSecrets {
		if sec != "" {
			out = strings.ReplaceAll(out, sec, redact.Placeholder)
		}
	}
	return redact.Text(out)
}

// sanitizeStderrLine 对单行 stderr 执行显式秘密替换 + redact.Text 规则脱敏并截断超长行。
func sanitizeStderrLine(raw string, explicitSecrets []string) string {
	line := strings.TrimSpace(strings.TrimRight(raw, "\r\n"))
	if line == "" {
		return ""
	}
	line = SanitizeText(line, explicitSecrets)
	return truncateRunes(line, MaxStderrLineChars)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func readLineCapped(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out) < maxBytes {
			remain := maxBytes - len(out)
			if len(frag) > remain {
				out = append(out, frag[:remain]...)
			} else {
				out = append(out, frag...)
			}
		}
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return out, err
	}
}

// MergeStdioEnv 合并基础环境与服务器覆盖环境变量；Windows 下按键名大小写不敏感去重并统一保留后写者。
func MergeStdioEnv(base []string, overrides map[string]string, caseInsensitive bool) []string {
	envMap := make(map[string]string, len(base)+len(overrides))
	spelled := make(map[string]string, len(base)+len(overrides))
	put := func(k, v string) {
		if !caseInsensitive {
			envMap[k] = v
			return
		}
		folded := strings.ToUpper(k)
		if prev, ok := spelled[folded]; ok && prev != k {
			delete(envMap, prev)
		}
		name := k
		if folded == "PATH" || folded == "SYSTEMROOT" || folded == "COMSPEC" || folded == "PATHEXT" {
			name = folded
		}
		spelled[folded] = name
		envMap[name] = v
	}
	for _, entry := range base {
		if idx := strings.IndexByte(entry, '='); idx > 0 {
			put(entry[:idx], entry[idx+1:])
		}
	}
	for k, v := range overrides {
		put(k, v)
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
