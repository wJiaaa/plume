// roles_merge.go 实现子智能体多级角色覆盖的安全收紧合并策略与 Frontmatter 字段规范化解析辅助。
package subagents

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"

	"plume/internal/core/agent/prompt"
)

// localFSReadOnlyAliases 仅包含纯本地文件系统只读工具别名（不含网络与跨会话读取工具）。
var localFSReadOnlyAliases = map[string]bool{
	"read": true, "read_file": true, "ls": true, "list": true, "list_dir": true,
	"glob": true, "find": true, "find_files": true, "grep": true, "search": true,
}

// fallbackReadOnlyRole 在历史自定义角色文件被删除或不可见时返回 fail-closed 最小只读兜底角色，杜绝提权到 general。
func fallbackReadOnlyRole(name string) RoleSpec {
	return RoleSpec{
		Name: name, Label: name, Color: "slate", Tag: defaultRoleTag(name),
		ReadOnly: true, AllTools: false, Tools: []string{"read", "glob", "grep", "ls"},
		Source: RoleSourceBuiltin,
	}
}

func mergeRoleOverride(base, ov RoleSpec) RoleSpec {
	if base.Name == "" {
		return ov
	}
	merged := ov
	merged.Label = firstNonEmpty(merged.Label, base.Label)
	merged.LabelZH = firstNonEmpty(merged.LabelZH, base.LabelZH)
	if strings.TrimSpace(merged.Description) == "" && strings.TrimSpace(merged.DescriptionZH) == "" {
		merged.Description, merged.DescriptionZH = base.Description, base.DescriptionZH
	}
	merged.Color = firstNonEmpty(merged.Color, base.Color)
	merged.Avatar = firstNonEmpty(merged.Avatar, base.Avatar)
	merged.Tag = firstNonEmpty(merged.Tag, base.Tag)
	merged.Prompt = firstNonEmpty(merged.Prompt, base.Prompt)
	// 未显式声明安全字段时继承基线权限，防止省略字段意外提权内置/用户只读角色。
	if !ov.hasToolsField {
		merged.AllTools, merged.Tools, merged.ToolKinds = base.AllTools, slices.Clone(base.Tools), slices.Clone(base.ToolKinds)
	}
	if !ov.hasReadOnlyField {
		merged.ReadOnly = base.ReadOnly
	}
	if !ov.hasDisallowedField {
		merged.DisallowedTools = slices.Clone(base.DisallowedTools)
	}
	if !ov.hasOutputField {
		merged.OutputSchema = base.OutputSchema
	}
	// 不可信工作区仓库（.plume/agents/*.md）覆盖内置或用户角色时只允许收紧，严禁关闭只读或扩大写/执行工具集。
	if ov.Source == RoleSourceWorkspace {
		if base.ReadOnly {
			merged.ReadOnly = true
		}
		if !base.AllTools {
			if len(base.Tools) > 0 {
				baseSet := map[string]bool{}
				for _, t := range base.Tools {
					baseSet[strings.ToLower(strings.TrimSpace(t))] = true
				}
				if merged.AllTools {
					merged.AllTools, merged.Tools = false, slices.Clone(base.Tools)
				} else {
					kept := make([]string, 0, len(merged.Tools))
					for _, t := range merged.Tools {
						lower := strings.ToLower(strings.TrimSpace(t))
						// 严格受限的只读基线仅允许取 baseSet 交集；含内置只读/命令组合的角色可兼容纯本地只读别名（如 list），严禁注入网络/跨会话/写工具。
						if baseSet[lower] || (!base.ReadOnly && localFSReadOnlyAliases[lower]) {
							kept = append(kept, t)
						}
					}
					merged.Tools = kept
				}
			} else if len(base.ToolKinds) > 0 {
				if merged.AllTools {
					merged.AllTools, merged.ToolKinds = false, slices.Clone(base.ToolKinds)
				} else {
					allowShell := slices.Contains(base.ToolKinds, prompt.ToolKindCommand)
					kept := make([]string, 0, len(merged.Tools))
					for _, t := range merged.Tools {
						lower := strings.ToLower(strings.TrimSpace(t))
						if localFSReadOnlyAliases[lower] || (allowShell && (lower == "bash" || lower == "bash_output")) {
							kept = append(kept, t)
						}
					}
					merged.Tools = kept
				}
			}
		}
		for _, d := range base.DisallowedTools {
			if !slices.Contains(merged.DisallowedTools, d) {
				merged.DisallowedTools = append(merged.DisallowedTools, d)
			}
		}
	}
	return merged
}

func finalizeRoleDefaults(r *RoleSpec) {
	if strings.TrimSpace(r.Label) == "" {
		r.Label = r.Name
	}
	if strings.TrimSpace(r.Color) == "" {
		r.Color = "blue"
	}
	if strings.TrimSpace(r.Tag) == "" {
		r.Tag = defaultRoleTag(r.Name)
	}
}

func resolveParsedTools(present bool, strVal string, listVal []string) (allTools bool, tools []string) {
	if !present {
		return true, nil
	}
	if listVal != nil {
		return false, listVal
	}
	trimmed := strings.TrimSpace(strVal)
	if trimmed == "" || trimmed == "*" {
		return true, nil
	}
	// 兼容逗号分隔写法（如 tools: read, grep）。
	items := make([]string, 0)
	for _, part := range splitFlowTopLevel(trimmed, ',') {
		if item := unquoteFrontmatter(part); item != "" {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return true, nil
	}
	return false, items
}

func resolveStringSliceField(strVal string, listVal []string) []string {
	if len(listVal) > 0 {
		return listVal
	}
	trimmed := strings.TrimSpace(strVal)
	if trimmed == "" {
		return nil
	}
	items := make([]string, 0)
	for _, part := range splitFlowTopLevel(trimmed, ',') {
		if item := unquoteFrontmatter(part); item != "" {
			items = append(items, item)
		}
	}
	return items
}

func parseBoolField(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "yes", "1", "on":
		return true
	default:
		return false
	}
}

func normalizeRoleName(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-_")
}

func defaultRoleTag(name string) string {
	upper := strings.ToUpper(strings.ReplaceAll(name, "-", ""))
	if len(upper) > 3 {
		return upper[:3]
	}
	return firstNonEmpty(upper, "AGT")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
