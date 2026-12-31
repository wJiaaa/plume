// resources.go 渲染可用 scheme:// 资源协议清单段，按协议名字母序稳定输出以保护系统提示词前缀缓存。
package prompt

import (
	"slices"
	"strings"

	"plume/internal/core/workspace/resources"
)

// ResourceSchemeInfo 描述单个已注册 scheme:// 资源协议的名称、简要说明与写权限，供注入系统提示词。
type ResourceSchemeInfo struct {
	Scheme      string
	Description string
	Writable    bool
}

var defaultResourceDescriptions = map[string]string{
	"scratch":  "current session scratch workspace (read-write)",
	"artifact": "overflowed tool output artifacts for this session",
	"session":  "sanitized transcripts of other top-level sessions",
	"skill":    "enabled skill documents and bundled references",
	"mcp":      "resources exposed by connected MCP servers",
	"agent":    "subagent definitions and state",
	"plugin":   "resources exposed by installed plugins",
}

func buildResourcesSectionText(schemes []ResourceSchemeInfo) string {
	if len(schemes) == 0 {
		return ""
	}
	byName := make(map[string]ResourceSchemeInfo, len(schemes))
	order := make([]string, 0, len(schemes))
	for _, raw := range schemes {
		name := normalizeResourceScheme(raw.Scheme)
		if name == "" {
			continue
		}
		if _, exists := byName[name]; !exists {
			order = append(order, name)
		}
		desc := strings.TrimSpace(raw.Description)
		if desc == "" {
			desc = defaultResourceDescriptions[name]
		}
		byName[name] = ResourceSchemeInfo{
			Scheme:      name,
			Description: desc,
			Writable:    raw.Writable,
		}
	}
	if len(order) == 0 {
		return ""
	}
	slices.Sort(order)

	var b strings.Builder
	b.WriteString("Available resource URIs (pass to read, ls, glob, or grep; pass `scheme://` alone to list entries):")
	for _, name := range order {
		info := byName[name]
		access := "read-only"
		if info.Writable {
			access = "read-write"
		}
		b.WriteString("\n- `")
		b.WriteString(info.Scheme)
		b.WriteString("://` (")
		b.WriteString(access)
		b.WriteString(")")
		if info.Description != "" {
			b.WriteString(": ")
			b.WriteString(resources.EscapeBoundaryText(info.Description))
		}
	}
	return b.String()
}

func normalizeResourceScheme(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, "://")
	s = strings.TrimSuffix(s, ":")
	return strings.TrimSpace(s)
}
