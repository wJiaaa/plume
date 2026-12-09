// Package subagents 实现 plume.subagents 内置插件的 L1 纯领域内核：
// 8 种内置角色与 Markdown/YAML Frontmatter 加载器、定义 CRUD、原子持久化存储、并发调度器、原生工具集、agent:// 资源协议与会话提示词钩子。
// 本包严禁引入任何 GUI、图形动效或 SQLite 依赖。
// roles.go 定义 RoleSpec、ToolOption、多级（workspace > user > builtin）Markdown 加载器与 Frontmatter 字段提取。
package subagents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
)

const (
	// PluginID 是子智能体内置插件的保留唯一标识。
	PluginID = "plume.subagents"
	// PanelKind 是右侧子 Agent 面板标签页类型标识。
	PanelKind = "subagents"
	// MaxRunning 是单个父会话允许同时运行的子智能体并发硬上限。
	MaxRunning = 4
)

// RoleSource 标识子智能体角色定义的来源优先级（workspace > user > builtin）。
type RoleSource string

const (
	RoleSourceBuiltin   RoleSource = "builtin"
	RoleSourceUser      RoleSource = "user"
	RoleSourceWorkspace RoleSource = "workspace"
)

// ToolOption 描述宿主工具注册表中单个可用工具的名称与行为类别（供内置角色按 Kind 动态解析）。
type ToolOption struct {
	Name string          `json:"name"`
	Kind prompt.ToolKind `json:"kind"`
}

// RoleSpec 描述单个子智能体角色的身份、展示样式、工具权限边界、模型/思考默认配置与可选结构化输出约束。
type RoleSpec struct {
	Name                                                                string            `json:"name"`
	Label                                                               string            `json:"label"`
	LabelZH                                                             string            `json:"labelZh"`
	Description                                                         string            `json:"description"`
	DescriptionZH                                                       string            `json:"descriptionZh"`
	Color                                                               string            `json:"color"` // 语义色键：blue/emerald/amber/rose/violet/cyan/slate/indigo 或自定义 #rrggbb
	Avatar                                                              string            `json:"avatar,omitempty"`
	Tag                                                                 string            `json:"tag"`
	AllTools                                                            bool              `json:"allTools,omitempty"`
	Tools                                                               []string          `json:"tools,omitempty"`
	ToolKinds                                                           []prompt.ToolKind `json:"toolKinds,omitempty"`
	DisallowedTools                                                     []string          `json:"disallowedTools,omitempty"`
	ReadOnly                                                            bool              `json:"readOnly,omitempty"`
	Model                                                               string            `json:"model,omitempty"`
	Thinking                                                            string            `json:"thinking,omitempty"`
	CheckpointTurns                                                     int               `json:"checkpointTurns,omitempty"`
	OutputSchema                                                        json.RawMessage   `json:"outputSchema,omitempty"`
	YieldMode                                                           guard.YieldMode   `json:"yieldMode,omitempty"`
	Prompt                                                              string            `json:"prompt"`
	Source                                                              RoleSource        `json:"source"`
	SourcePath                                                          string            `json:"sourcePath,omitempty"`
	hasToolsField, hasReadOnlyField, hasDisallowedField, hasOutputField bool
}

// EffectiveCheckpointTurns 返回经 guard.ClampTurnSteps 规范化后的分段步数上限（默认 60，顶限 200）。
func (r RoleSpec) EffectiveCheckpointTurns() int { return guard.ClampTurnSteps(r.CheckpointTurns) }

// EffectiveYieldMode 返回规范化后的 yield 校验收尾策略（缺省为 permissive）。
func (r RoleSpec) EffectiveYieldMode() guard.YieldMode {
	if r.YieldMode == guard.YieldStrict {
		return guard.YieldStrict
	}
	return guard.YieldPermissive
}

// HasOutputSchema 报告该角色是否声明了非空结构化输出 JSON Schema。
func (r RoleSpec) HasOutputSchema() bool { return len(strings.TrimSpace(string(r.OutputSchema))) > 0 }

// RoleCatalogSummary 汇总已发现的用户级与项目级 Markdown 角色文件统计（供设置页展示）。
type RoleCatalogSummary struct {
	UserDir        string
	WorkspaceDir   string
	UserCount      int
	WorkspaceCount int
}

// LoadRoles 按 workspace(.plume/agents/*.md) > user(~/.plume-mygo/agents/*.md) > builtin 优先级加载全部角色定义。
func LoadRoles(workspaceDir, userHomeDir string) []RoleSpec {
	roles, _ := LoadRolesForTools(workspaceDir, userHomeDir, nil)
	return roles
}

// LoadRolesWithSummary 加载合并后的全部角色列表并返回用户/项目目录扫描摘要。
func LoadRolesWithSummary(workspaceDir, userHomeDir string) ([]RoleSpec, RoleCatalogSummary) {
	return LoadRolesForTools(workspaceDir, userHomeDir, nil)
}

// LoadRolesForTools 按 workspace > user > builtin 优先级加载合并后的全部角色定义，并用 tools 解析内置角色工具列表。
func LoadRolesForTools(workspaceDir, userHomeDir string, tools []ToolOption) ([]RoleSpec, RoleCatalogSummary) {
	builtins := BuiltinRolesForTools(tools)
	order := make([]string, 0, len(builtins)+8)
	byName := make(map[string]RoleSpec, len(builtins)+8)
	for _, r := range builtins {
		order = append(order, r.Name)
		byName[r.Name] = r
	}
	var sum RoleCatalogSummary
	applyDir := func(dir string, src RoleSource) int {
		loaded := loadRoleDir(dir, src)
		seen := make(map[string]bool, len(loaded))
		count := 0
		for _, r := range loaded {
			if seen[r.Name] {
				continue
			}
			seen[r.Name] = true
			count++
			if _, exists := byName[r.Name]; !exists {
				order = append(order, r.Name)
			}
			merged := mergeRoleOverride(byName[r.Name], r)
			finalizeRoleDefaults(&merged)
			byName[r.Name] = merged
		}
		return count
	}
	if home := strings.TrimSpace(userHomeDir); home != "" {
		sum.UserDir = filepath.Join(home, ".plume", "agents")
		sum.UserCount = applyDir(sum.UserDir, RoleSourceUser)
	}
	if ws := strings.TrimSpace(workspaceDir); ws != "" {
		sum.WorkspaceDir = filepath.Join(ws, ".plume", "agents")
		sum.WorkspaceCount = applyDir(sum.WorkspaceDir, RoleSourceWorkspace)
	}
	out := make([]RoleSpec, 0, len(order))
	for _, name := range order {
		if r, ok := byName[name]; ok {
			out = append(out, r)
		}
	}
	return out, sum
}

func loadRoleDir(dir string, source RoleSource) []RoleSpec {
	paths := markdownFilesInDir(dir)
	out := make([]RoleSpec, 0, len(paths))
	for _, full := range paths {
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if spec, err := ParseRoleMarkdown(filepath.Base(full), string(raw), source, full); err == nil {
			out = append(out, spec)
		}
	}
	return out
}

func markdownFilesInDir(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(name), ".md") && !strings.HasPrefix(name, ".") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, filepath.Join(dir, name))
	}
	return out
}

var positiveIntRE = regexp.MustCompile(`^[1-9]\d*$`)

// ParseRoleMarkdown 解析单个 YAML Frontmatter + Markdown 角色定义文件（兼容 Electron 格式）。
func ParseRoleMarkdown(filename, raw string, source RoleSource, fullPath string) (RoleSpec, error) {
	front, _, body, _ := splitFrontmatterLines(raw)
	entries := parseFrontmatterEntries(front)

	exactStr := map[string]string{}
	lowerStr := map[string]string{}
	listByLower := map[string][]string{}
	hasKey := map[string]bool{}
	entryByLower := map[string]frontmatterEntry{}
	for _, e := range entries {
		if e.key == "" {
			continue
		}
		lk := strings.ToLower(e.key)
		hasKey[lk] = true
		if _, exists := entryByLower[lk]; !exists {
			entryByLower[lk] = e
		}
		sv, lv, isList := entryValue(e)
		if isList {
			listByLower[lk] = lv
			delete(exactStr, e.key)
			delete(lowerStr, lk)
		} else {
			exactStr[e.key] = sv
			lowerStr[lk] = sv
		}
	}
	strExact := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(exactStr[k]); v != "" {
				return v
			}
			if v := strings.TrimSpace(lowerStr[strings.ToLower(k)]); v != "" {
				return v
			}
		}
		return ""
	}

	stem := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	name := normalizeRoleName(firstNonEmpty(strExact("name"), stem))
	if name == "" {
		return RoleSpec{}, fmt.Errorf("subagents: empty role name in %q", filename)
	}

	allTools, tools := resolveParsedTools(hasKey["tools"], lowerStr["tools"], listByLower["tools"])
	spec := RoleSpec{
		Name:               name,
		Label:              strExact("label"),
		LabelZH:            strExact("label_zh"),
		Description:        strExact("description"),
		DescriptionZH:      strExact("description_zh"),
		Color:              strExact("color"),
		Avatar:             strExact("avatar"),
		Tag:                strExact("tag"),
		AllTools:           allTools,
		Tools:              tools,
		DisallowedTools:    resolveStringSliceField(lowerStr["disallowed_tools"], listByLower["disallowed_tools"]),
		ReadOnly:           parseBoolField(strExact("readonly", "read_only")),
		Model:              strExact("model"),
		Thinking:           strExact("thinking", "thinking_effort"),
		Prompt:             strings.TrimSpace(body),
		Source:             source,
		SourcePath:         fullPath,
		YieldMode:          guard.YieldPermissive,
		hasToolsField:      hasKey["tools"],
		hasReadOnlyField:   hasKey["readonly"] || hasKey["read_only"],
		hasDisallowedField: hasKey["disallowed_tools"],
		hasOutputField:     hasKey["output"] || hasKey["output_schema"],
	}
	if turnsRaw := strExact("max-turns", "maxTurns", "checkpoint_turns", "checkpoint-turns"); positiveIntRE.MatchString(turnsRaw) {
		if n, err := strconv.Atoi(turnsRaw); err == nil && n > 0 {
			spec.CheckpointTurns = n
		}
	}
	switch strExact("schema-mode", "schemaMode", "yield_mode", "yield-mode") {
	case string(guard.YieldStrict):
		spec.YieldMode = guard.YieldStrict
	case string(guard.YieldPermissive):
		spec.YieldMode = guard.YieldPermissive
	}
	if e, ok := entryByLower["output"]; ok {
		spec.OutputSchema = parseSchemaEntry(e)
	} else if e, ok := entryByLower["output_schema"]; ok {
		spec.OutputSchema = parseSchemaEntry(e)
	}
	return spec, nil
}

// localFSReadOnlyAliases 仅包含纯本地文件系统只读工具别名（不含网络与跨会话读取工具）。
var localFSReadOnlyAliases = map[string]bool{
	"read": true, "read_file": true, "ls": true, "list": true, "list_dir": true,
	"glob": true, "find": true, "find_files": true, "grep": true, "search": true,
}

// fallbackReadOnlyRole 在历史自定义角色文件被删除或不可见时返回 fail-closed 最小只读兜底角色，杜绝提权到 general。
func fallbackReadOnlyRole(name string) RoleSpec {
	return RoleSpec{
		Name: name, Label: name, Color: "slate", Tag: defaultRoleTag(name),
		ReadOnly: true, AllTools: false, Tools: []string{"read", "glob", "grep", "ls"}, Source: RoleSourceBuiltin,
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
		merged.AllTools = base.AllTools
		merged.Tools = slices.Clone(base.Tools)
		merged.ToolKinds = slices.Clone(base.ToolKinds)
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
