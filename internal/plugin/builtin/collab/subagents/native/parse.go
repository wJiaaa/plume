// parse.go 提供外部引擎 subagent 入参解析、MCP 文本任务 ID 提取、稳定主键哈希与有界活动日志裁剪辅助。
package native

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

const (
	maxActivityLines = 120
	maxActivityBytes = 32 * 1024
)

var saTaskIDRE = regexp.MustCompile(`\bsa-[0-9a-f]{6,}\b`)

// ParsedInput 是从外部引擎 subagent 工具入参 JSON 中抽取的标准化元数据。
type ParsedInput struct {
	Provider    string
	NativeID    string
	Agent       string
	Label       string
	Description string
	Prompt      string
	Model       string
	Thinking    string
	Status      string
	Activity    string
	ToolCalls   int
}

// ParseToolInput 宽容解析 Codex 与 Antigravity/ACP 约定的 subagent 工具入参 JSON。
func ParseToolInput(raw json.RawMessage) ParsedInput {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return ParsedInput{}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return ParsedInput{}
	}
	out := ParsedInput{
		Provider:    firstMapString(m, "provider", "engine"),
		NativeID:    firstMapString(m, "childSessionId", "childThreadId", "threadId", "nativeId", "id"),
		Agent:       firstMapString(m, "agent", "role", "agentType", "subagent_type"),
		Label:       firstMapString(m, "label", "title", "nickname"),
		Description: firstMapString(m, "description", "summary"),
		Prompt:      firstMapString(m, "prompt", "instruction"),
		Model:       firstMapString(m, "model"),
		Thinking:    firstMapString(m, "thinking", "effort", "reasoningEffort"),
		Status:      strings.ToLower(firstMapString(m, "status", "state")),
		Activity:    firstMapString(m, "activity", "currentActivity"),
		ToolCalls:   firstMapInt(m, "toolCalls", "tool_calls", "toolCallCount"),
	}
	if out.Description == "" {
		out.Description = out.Label
	}
	if out.Agent == "" {
		out.Agent = deriveAgentName(out.Label, out.Provider)
	} else {
		out.Agent = sanitizeAgentSlug(out.Agent)
	}
	return out
}

// ExtractTaskIDFromText 从 MCP 文本结果或摘要中提取 Plume 子任务 ID（sa-<hex>）。
func ExtractTaskIDFromText(text string) string {
	return saTaskIDRE.FindString(text)
}

// TaskID 为 (parentID, toolCallID/nativeID) 生成稳定确定的原生子任务主键。
func TaskID(parentID, toolCallID, nativeID string) string {
	key := strings.TrimSpace(toolCallID)
	if key == "" {
		key = strings.TrimSpace(nativeID)
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(parentID) + "\x00" + key))
	return "ns-" + hex.EncodeToString(sum[:6])
}

// AppendActivity 将增量文本按行拆入有界活动日志（最多 120 行且 ≤ 32 KiB），并返回最新一条有效活动摘要。
func AppendActivity(existing []string, chunk string) ([]string, string) {
	if strings.TrimSpace(chunk) == "" {
		return existing, ""
	}
	out := append([]string(nil), existing...)
	latest := ""
	for _, rawLine := range strings.Split(strings.ReplaceAll(chunk, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		latest = line
		if len(out) > 0 && out[len(out)-1] == line {
			continue
		}
		out = append(out, line)
	}
	return trimActivityLog(out), latest
}

func trimActivityLog(lines []string) []string {
	if len(lines) > maxActivityLines {
		lines = lines[len(lines)-maxActivityLines:]
	}
	total := 0
	for _, l := range lines {
		total += len(l) + 1
	}
	for len(lines) > 1 && total > maxActivityBytes {
		total -= len(lines[0]) + 1
		lines = lines[1:]
	}
	return lines
}

func firstMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func firstMapInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if v > 0 {
				return int(v)
			}
		case int:
			if v > 0 {
				return v
			}
		}
	}
	return 0
}

func deriveAgentName(label, provider string) string {
	if idx := strings.Index(label, " ("); idx > 0 {
		label = label[:idx]
	}
	if slug := sanitizeAgentSlug(label); slug != "" && !strings.HasPrefix(slug, "subagent-") {
		return slug
	}
	if slug := sanitizeAgentSlug(provider); slug != "" {
		return slug
	}
	return "subagent"
}

func sanitizeAgentSlug(raw string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(trimmed) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == ' ' || r == '/' || r == ':' || r == '.':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
		if b.Len() >= 28 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func firstNonEmptyLine(s string, maxRunes int) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		runes := []rune(trimmed)
		if len(runes) > maxRunes {
			return string(runes[:maxRunes-1]) + "…"
		}
		return trimmed
	}
	return ""
}
