// path.go 提供本机家目录路径匿名化与组合脱敏能力，供诊断导出、遥测快照与日志裁剪复用（纯标准库、零外部依赖）。
package redact

import "strings"

// HomePlaceholder 是诊断导出中替代本机用户家目录前缀的统一匿名占位符。
const HomePlaceholder = "<HOME>"

// TextWithHome 对文本同时执行本机家目录路径匿名化（替换为 <HOME>）与全套密钥凭据脱敏（替换为 [secret]）。
func TextWithHome(s, homeDir string) string {
	if s == "" {
		return s
	}
	return Text(AnonymizeHomeDir(s, homeDir))
}

// AnonymizeHomeDir 将文本中出现的 homeDir 前缀（兼容 POSIX、Windows 反斜杠与 JSON 双反斜杠转义形式）
// 按路径边界替换为 <HOME>，避免把邻近用户名（如 /home/alice2）或根目录误替换。
func AnonymizeHomeDir(s, homeDir string) string {
	if s == "" {
		return s
	}
	cleanHome := trimTrailingPathSeps(strings.TrimSpace(homeDir))
	if !isSafeHomePrefix(cleanHome) {
		return s
	}
	variants, ignoreCase := buildHomeVariants(cleanHome)
	out := s
	for _, needle := range variants {
		if needle == "" || len(out) < len(needle) {
			continue
		}
		out = replaceHomeVariant(out, needle, ignoreCase)
	}
	return out
}

func trimTrailingPathSeps(p string) string {
	for len(p) > 1 && (p[len(p)-1] == '/' || p[len(p)-1] == '\\') {
		p = p[:len(p)-1]
	}
	return p
}

func isSafeHomePrefix(p string) bool {
	if len(p) < 3 {
		return false
	}
	// 拒绝根目录（/、\）或仅盘符根（X:、X:\、X:/），避免误伤正常文本。
	if len(p) == 3 && p[1] == ':' && (p[2] == '/' || p[2] == '\\') {
		return false
	}
	return strings.ContainsAny(p, `/\`)
}

func buildHomeVariants(cleanHome string) ([]string, bool) {
	isWinDrive := len(cleanHome) >= 2 && isASCIIAlpha(cleanHome[0]) && cleanHome[1] == ':'
	slashForm := strings.ReplaceAll(cleanHome, `\`, `/`)
	var variants []string
	addUnique := func(v string) {
		for _, cur := range variants {
			if cur == v {
				return
			}
		}
		variants = append(variants, v)
	}
	if isWinDrive || strings.Contains(cleanHome, `\`) {
		backForm := strings.ReplaceAll(slashForm, `/`, `\`)
		escapedBackForm := strings.ReplaceAll(backForm, `\`, `\\`)
		// 先替换更长的双反斜杠形式（JSON 转义路径），再替换单反斜杠与正斜杠形式。
		addUnique(escapedBackForm)
		addUnique(backForm)
	}
	addUnique(slashForm)
	return variants, isWinDrive
}

func replaceHomeVariant(s, needle string, ignoreCase bool) string {
	n := len(needle)
	var b strings.Builder
	last := 0
	changed := false
	for i := 0; i <= len(s)-n; {
		if !matchPrefixAt(s, i, needle, ignoreCase) {
			i++
			continue
		}
		if !isHomeMatchBoundary(s, i, i+n, needle) {
			i++
			continue
		}
		if !changed {
			b.Grow(len(s))
			changed = true
		}
		b.WriteString(s[last:i])
		b.WriteString(HomePlaceholder)
		i += n
		last = i
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func matchPrefixAt(s string, pos int, needle string, ignoreCase bool) bool {
	if !ignoreCase {
		return s[pos:pos+len(needle)] == needle
	}
	for j := 0; j < len(needle); j++ {
		a := s[pos+j]
		b := needle[j]
		if a == b {
			continue
		}
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func isHomeMatchBoundary(s string, start, end int, needle string) bool {
	if start > 0 {
		prev := s[start-1]
		if isASCIIWord(prev) || prev == '-' || prev == '.' {
			return false
		}
		if needle[0] != '/' && needle[0] != '\\' && (prev == '/' || prev == '\\') {
			return false
		}
	}
	if end < len(s) {
		next := s[end]
		if isASCIIWord(next) || next == '-' || next == '.' {
			return false
		}
	}
	return true
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
