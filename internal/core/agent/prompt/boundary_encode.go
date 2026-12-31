// boundary_encode.go 提供跨会话来信反注入清洗器（SanitizePeerText / SanitizePeerLabel），
// 复用 workspace/resources 的单一事实源保留标签编码器，剥除零宽与双向控制符、中和合成边界头并隔离前导斜杠命令。
package prompt

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/core/workspace/resources"
)

// MaxPeerLabelRunes 限制跨会话来信发送方标签清洗后的最大 Unicode 字符数。
const MaxPeerLabelRunes = 64

var syntheticBracketHeadersLower = []string{
	"[peer letter",
	"[background delivery",
}

// SanitizePeerText 对跨会话来信与引用摘录执行幂等反注入清洗：
// 1) 剥除全部零宽与双向格式控制字符并归一化回车；
// 2) 复用 resources.EscapeBoundaryText 转义 plume:* 及全部保留协议容器标签；
// 3) 大小写不敏感地全角化中和伪造合成边界头（[Peer letter / [Background delivery）；
// 4) 对首 token 为 /cmd 的前导斜杠命令包裹反引号，防止误触斜杠命令解析。
func SanitizePeerText(raw string) string {
	if raw == "" {
		return ""
	}
	cleaned := stripIgnorableAndCR(raw)
	cleaned = resources.EscapeBoundaryText(cleaned)
	cleaned = neutralizeSyntheticBracketHeaders(cleaned)
	cleaned = wrapLeadingSlashCommand(cleaned)
	return cleaned
}

// SanitizePeerLabel 对跨会话发送方名称与会话标题执行单行反注入清洗：
// 剥除零宽/双向/控制符与换行、移除引号与尖括号、中和伪造边界头、折叠空白并截断至 MaxPeerLabelRunes（64）字符。
func SanitizePeerLabel(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if resources.IsShadowIgnorableRune(r) {
			continue
		}
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		switch r {
		case '<', '>', '"', '\'':
			continue
		default:
			b.WriteRune(r)
		}
	}
	cleaned := neutralizeSyntheticBracketHeaders(b.String())
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > MaxPeerLabelRunes {
		return string(runes[:MaxPeerLabelRunes])
	}
	return cleaned
}

func stripIgnorableAndCR(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] == '\r' {
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
				continue
			}
			b.WriteByte('\n')
			i++
			continue
		}
		if raw[i] < utf8.RuneSelf {
			b.WriteByte(raw[i])
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		if !resources.IsShadowIgnorableRune(r) {
			b.WriteString(raw[i : i+size])
		}
		i += size
	}
	return b.String()
}

func neutralizeSyntheticBracketHeaders(s string) string {
	if strings.IndexByte(s, '[') < 0 {
		return s
	}
	lower := strings.ToLower(s)
	var b strings.Builder
	prev := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '[' {
			continue
		}
		matched := false
		for _, hdr := range syntheticBracketHeadersLower {
			if strings.HasPrefix(lower[i:], hdr) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(s) + 8)
		}
		b.WriteString(s[prev:i])
		b.WriteRune('［')
		prev = i + 1
	}
	if prev == 0 {
		return s
	}
	b.WriteString(s[prev:])
	return b.String()
}

func wrapLeadingSlashCommand(s string) string {
	start := 0
	for start < len(s) {
		r, size := utf8.DecodeRuneInString(s[start:])
		if !unicode.IsSpace(r) {
			break
		}
		start += size
	}
	if start >= len(s) || s[start] != '/' {
		return s
	}
	end := start + 1
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		if unicode.IsSpace(r) {
			break
		}
		end += size
	}
	if end <= start+1 {
		return s
	}
	second := s[start+1]
	isCmdStart := (second >= 'a' && second <= 'z') ||
		(second >= 'A' && second <= 'Z') ||
		(second >= '0' && second <= '9') ||
		second == '_' || second == '-'
	if !isCmdStart {
		return s
	}
	return s[:start] + "`" + s[start:end] + "`" + s[end:]
}
