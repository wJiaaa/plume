// memory_transcript.go 实现后台自动总结的会话窗口筛选（12h–30d、工作树归属主仓）、
// 剔除工具结果与 redact.Text 脱敏提取，以及超长写回 MEMORY.md 时的旧记忆保留合并策略。
package memory

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

// sanitizeMemoryText 对记忆或对话文本执行密钥脱敏与本机绝对路径脱敏。
func sanitizeMemoryText(text, canonicalProject, rawCWD, homeDir string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	out := redact.Text(text)
	out = redactLocalPaths(out, canonicalProject, rawCWD, homeDir)
	return strings.TrimSpace(out)
}

// ExtractSanitizedTranscript 从候选已结束会话中提取用户与助手的纯文本对话实质：
// 严格剔除所有 tool_use / tool_result / thinking / image 块，并对所有正文经 redact.Text 与本机路径脱敏。
func ExtractSanitizedTranscript(sessions []EndedSession, maxChars int) string {
	homeDir, _ := os.UserHomeDir() // 仅用于可选家目录路径脱敏，失败退化为空串。
	var b strings.Builder
	for _, sess := range sessions {
		canonical := ResolveCanonicalProject(sess.CWD)
		var sessBuf strings.Builder
		for _, msg := range sess.Messages {
			if msg.Synthetic {
				continue
			}
			role := strings.ToLower(strings.TrimSpace(msg.Role))
			if role != "user" && role != "assistant" {
				continue
			}
			var parts []string
			for _, blk := range msg.Blocks {
				if strings.ToLower(strings.TrimSpace(blk.Type)) != "text" {
					continue
				}
				cleaned := sanitizeMemoryText(blk.Text, canonical, sess.CWD, homeDir)
				if cleaned != "" {
					parts = append(parts, cleaned)
				}
			}
			if len(parts) == 0 {
				continue
			}
			if role == "user" {
				sessBuf.WriteString("User: ")
			} else {
				sessBuf.WriteString("Assistant: ")
			}
			sessBuf.WriteString(strings.Join(parts, "\n"))
			sessBuf.WriteString("\n\n")
		}
		if sessBuf.Len() == 0 {
			continue
		}
		header := fmt.Sprintf("=== Session %s (%s) ===\n", sess.ID, sess.EndedAt.UTC().Format(time.RFC3339))
		chunk := header + sessBuf.String()
		if maxChars > 0 && b.Len()+len(chunk) > maxChars {
			remain := maxChars - b.Len()
			if remain <= 0 {
				break
			}
			b.WriteString(trimUTF8Bytes(chunk, remain))
			break
		}
		b.WriteString(chunk)
	}
	return strings.TrimSpace(b.String())
}

func selectEligibleSessions(all []EndedSession, canonicalProject string, alreadySummarized []string, now time.Time) ([]EndedSession, string) {
	done := make(map[string]bool, len(alreadySummarized))
	for _, id := range alreadySummarized {
		done[id] = true
	}
	var matched []EndedSession
	var latestID string
	var latestTime time.Time

	for _, sess := range all {
		if sess.SkipAutoSummary || sess.IsRunning || strings.TrimSpace(sess.CWD) == "" {
			continue
		}
		if !sameCanonicalPath(ResolveCanonicalProject(sess.CWD), canonicalProject) {
			continue
		}
		if sess.EndedAt.After(latestTime) {
			latestTime = sess.EndedAt
			latestID = sess.ID
		}
		if done[sess.ID] {
			continue
		}
		age := now.Sub(sess.EndedAt)
		if age < SessionMinAge || age > SessionMaxAge {
			continue
		}
		matched = append(matched, sess)
	}
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].EndedAt.Before(matched[j].EndedAt)
	})
	return matched, latestID
}

// mergeBoundedMemory 在完整合并内容超出 maxBytes 时按安全预算截断并优先保留既有旧记忆，绝不整份冲毁。
func mergeBoundedMemory(existing, incoming string, maxBytes int) (string, bool) {
	if len(incoming) <= maxBytes {
		return incoming, false
	}
	if existing == "" {
		return strings.TrimSpace(trimLinesToBytes(incoming, maxBytes)), true
	}

	// 优先保留旧记忆行（若旧记忆自身已接近上限则截断至安全上限），剩余预算用于追加新记忆中未重复的行。
	base := existing
	if len(base) > maxBytes {
		base = strings.TrimSpace(trimLinesToBytes(base, maxBytes))
		return base, true
	}

	seen := make(map[string]bool)
	for _, line := range strings.Split(base, "\n") {
		if k := normalizeMemoryKey(line); k != "" {
			seen[k] = true
		}
	}

	var b strings.Builder
	b.WriteString(base)
	for _, line := range strings.Split(incoming, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		k := normalizeMemoryKey(trimmed)
		if seen[k] {
			continue
		}
		addition := "\n" + trimmed
		if b.Len()+len(addition) > maxBytes {
			break
		}
		seen[k] = true
		b.WriteString(addition)
	}
	return strings.TrimSpace(b.String()), true
}

func trimLinesToBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		sep := 0
		if b.Len() > 0 {
			sep = 1
		}
		if b.Len()+sep+len(line) > maxBytes {
			if b.Len() == 0 {
				return trimUTF8Bytes(line, maxBytes)
			}
			break
		}
		if sep == 1 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return b.String()
}

func trimUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func normalizeMemoryText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func appendUniqueStrings(dst, items []string) []string {
	seen := make(map[string]bool, len(dst)+len(items))
	out := make([]string, 0, len(dst)+len(items))
	for _, x := range dst {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	for _, x := range items {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
