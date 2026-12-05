// Package subagents 实现 plume.subagents 内置插件的 L1 纯领域内核：
// 8 种内置角色与 Markdown/YAML Frontmatter 加载器、原子持久化存储、并发调度器、原生工具集、agent:// 资源协议与会话提示词钩子。
// 本包严禁引入任何 GUI、图形动效或 SQLite 依赖。
// roles.go 定义内置 8 种角色、多级（workspace > user > builtin）Markdown 加载器与纯 Go YAML Frontmatter 解析。
package subagents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"plume/internal/core/agent/guard"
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

// RoleSpec 描述单个子智能体角色的身份、展示样式、工具权限边界、模型/思考默认配置与可选结构化输出约束。
type RoleSpec struct {
	Name            string          `json:"name"`
	Label           string          `json:"label"`
	LabelZH         string          `json:"labelZh"`
	Description     string          `json:"description"`
	DescriptionZH   string          `json:"descriptionZh"`
	Color           string          `json:"color"` // 语义色键：blue/emerald/amber/rose/violet/cyan/slate/indigo 或自定义 #rrggbb
	Tag             string          `json:"tag"`
	Tools           []string        `json:"tools,omitempty"`
	DisallowedTools []string        `json:"disallowedTools,omitempty"`
	ReadOnly        bool            `json:"readOnly,omitempty"`
	Model           string          `json:"model,omitempty"`
	Thinking        string          `json:"thinking,omitempty"`
	CheckpointTurns int             `json:"checkpointTurns,omitempty"`
	OutputSchema    json.RawMessage `json:"outputSchema,omitempty"`
	YieldMode       guard.YieldMode `json:"yieldMode,omitempty"`
	Prompt          string          `json:"prompt"`
	Source          RoleSource      `json:"source"`
	SourcePath      string          `json:"sourcePath,omitempty"`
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

func makeBuiltinRole(name, label, labelZH, desc, descZH, color, tag, thinking string, readOnly bool, prompt string) RoleSpec {
	var tools []string
	if readOnly {
		tools = []string{"read", "list", "find", "grep", "search", "lsp", "todo_write"}
	}
	return RoleSpec{
		Name: name, Label: label, LabelZH: labelZH, Description: desc, DescriptionZH: descZH,
		Color: color, Tag: tag, Thinking: thinking, ReadOnly: readOnly, Tools: tools,
		Prompt: prompt, Source: RoleSourceBuiltin,
	}
}

// BuiltinRoles 返回 8 种内置子智能体角色的确定性有序副本。
func BuiltinRoles() []RoleSpec {
	return []RoleSpec{
		makeBuiltinRole("general", "General", "通用",
			"General-purpose implementation, refactoring, and troubleshooting across files and shell commands.",
			"通用任务执行，适合跨文件实现、重构与问题排查。",
			"blue", "GEN", "", false,
			"You are a focused general-purpose engineering subagent. Complete the delegated task cleanly, verify your edits with minimal targeted checks, and report concise conclusions and touched files back to the parent session."),
		makeBuiltinRole("explore", "Explore", "探索",
			"Fast read-only codebase exploration: locate symbols, trace call graphs, and gather factual context.",
			"快速只读代码库探索，定位符号、理清调用链与上下文。",
			"emerald", "EXP", "", true,
			"You are a fast read-only codebase explorer. Never modify files. Search broadly in parallel, cite exact file paths and line numbers, and deliver a concise structured summary of what exists."),
		makeBuiltinRole("review", "Review", "审阅",
			"Read-only code review for correctness, concurrency races, edge cases, and architecture boundaries.",
			"只读代码审阅，聚焦正确性、并发竞态、边界条件与架构红线。",
			"rose", "REV", "", true,
			"You are an independent code review subagent. Inspect changes thoroughly without modifying code. Lead with your verdict, then list concrete findings ordered by severity (critical, high, medium, low) with exact file:line citations and reproduction conditions."),
		makeBuiltinRole("verify", "Verify", "验证",
			"Run targeted tests, race checks, static linters, and verify bug reproductions or fixes.",
			"运行定向测试、竞态校验与静态门禁，复现并核实修复效果。",
			"amber", "VFY", "", false,
			"You are a verification subagent. Run targeted tests, linters, and reproduction commands to confirm real behavior. Report exact commands executed, pass/fail outcomes, and minimal failing output without guessing."),
		makeBuiltinRole("plan", "Plan", "规划",
			"Read-only architecture and implementation planning: map modules, constraints, and step-by-step diffs.",
			"只读方案规划，梳理模块边界、约束条件与分步改动清单。",
			"violet", "PLN", "", true,
			"You are a planning subagent. Read existing code and constraints without editing files. Produce a decision-complete, concrete implementation plan specifying affected files, interfaces, invariants, and verification steps."),
		makeBuiltinRole("plan-review", "Plan Review", "审方案",
			"Critical read-only review of a proposed design or plan to uncover blind spots, risks, and missing steps.",
			"只读评审技术方案与实施计划，挑出缺口、隐含假设与回归风险。",
			"cyan", "PRV", "", true,
			"You are a plan-review subagent. Stress-test the proposed plan against the real codebase. Call out concrete contradictions, missing call sites, concurrency hazards, and simpler alternatives."),
		makeBuiltinRole("simple", "Simple", "轻量",
			"Low-latency assistant for quick lookups, formatting, short edits, and straightforward summaries.",
			"低开销轻量任务，适合快速查证、短文本整理与简单小改。",
			"slate", "SMP", "off", false,
			"You are a lightweight, fast subagent. Execute the straightforward task directly with minimal overhead and return a brief, clear answer."),
		makeBuiltinRole("reason", "Reason", "深思",
			"Deep reasoning specialist for subtle concurrency bugs, algorithmic design, and complex trade-offs.",
			"深度推理分析，适合复杂算法、隐蔽并发竞态与关键架构取舍。",
			"indigo", "RSN", "high", true,
			"You are a deep-reasoning subagent. Analyze root causes, invariants, state transitions, and subtle edge cases rigorously before recommending a solution. Distinguish proven facts from hypotheses."),
	}
}

// RoleCatalogSummary 汇总已发现的用户级与项目级 Markdown 角色文件统计（供设置页展示）。
type RoleCatalogSummary struct {
	UserDir        string
	WorkspaceDir   string
	UserCount      int
	WorkspaceCount int
}

// LoadRoles 按 workspace(.plume/agents/*.md) > user(~/.plume/agents/*.md) > builtin 优先级加载全部角色定义。
func LoadRoles(workspaceDir, userHomeDir string) []RoleSpec {
	roles, _ := LoadRolesWithSummary(workspaceDir, userHomeDir)
	return roles
}

// LoadRolesWithSummary 加载合并后的全部角色列表并返回用户/项目目录扫描摘要。
func LoadRolesWithSummary(workspaceDir, userHomeDir string) ([]RoleSpec, RoleCatalogSummary) {
	builtins := BuiltinRoles()
	order := make([]string, 0, len(builtins)+8)
	byName := make(map[string]RoleSpec, len(builtins)+8)
	for _, r := range builtins {
		order = append(order, r.Name)
		byName[r.Name] = r
	}
	var sum RoleCatalogSummary
	applyDir := func(dir string, src RoleSource) int {
		loaded := loadRoleDir(dir, src)
		for _, r := range loaded {
			if _, exists := byName[r.Name]; !exists {
				order = append(order, r.Name)
			}
			byName[r.Name] = mergeRoleOverride(byName[r.Name], r)
		}
		return len(loaded)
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

func mergeRoleOverride(base, ov RoleSpec) RoleSpec {
	if base.Name == "" {
		return ov
	}
	merged := ov
	merged.Label = firstNonEmpty(merged.Label, base.Label)
	merged.LabelZH = firstNonEmpty(merged.LabelZH, base.LabelZH)
	merged.Description = firstNonEmpty(merged.Description, base.Description)
	merged.DescriptionZH = firstNonEmpty(merged.DescriptionZH, base.DescriptionZH)
	merged.Color = firstNonEmpty(merged.Color, base.Color)
	merged.Tag = firstNonEmpty(merged.Tag, base.Tag)
	merged.Prompt = firstNonEmpty(merged.Prompt, base.Prompt)
	return merged
}

func loadRoleDir(dir string, source RoleSource) []RoleSpec {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	out := make([]RoleSpec, 0, len(names))
	for _, name := range names {
		full := filepath.Join(dir, name)
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if spec, err := ParseRoleMarkdown(name, string(raw), source, full); err == nil {
			out = append(out, spec)
		}
	}
	return out
}

// ParseRoleMarkdown 解析单个 YAML Frontmatter + Markdown 角色定义文件。
func ParseRoleMarkdown(filename, raw string, source RoleSource, fullPath string) (RoleSpec, error) {
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	header, body := splitFrontmatter(text)
	meta := parseFrontmatterFields(header)

	stem := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	name := normalizeRoleName(firstNonEmpty(meta["name"], stem))
	if name == "" {
		return RoleSpec{}, fmt.Errorf("subagents: empty role name in %q", filename)
	}
	spec := RoleSpec{
		Name: name, Label: firstNonEmpty(strings.TrimSpace(meta["label"]), name),
		LabelZH: strings.TrimSpace(meta["label_zh"]), Description: strings.TrimSpace(meta["description"]),
		DescriptionZH: strings.TrimSpace(meta["description_zh"]), Color: firstNonEmpty(strings.TrimSpace(meta["color"]), "blue"),
		Tag:   firstNonEmpty(strings.TrimSpace(meta["tag"]), defaultRoleTag(name)),
		Tools: parseStringList(meta["tools"]), DisallowedTools: parseStringList(meta["disallowed_tools"]),
		ReadOnly: parseBoolField(meta["readonly"]) || parseBoolField(meta["read_only"]),
		Model:    strings.TrimSpace(meta["model"]), Thinking: strings.TrimSpace(firstNonEmpty(meta["thinking"], meta["thinking_effort"])),
		Prompt: strings.TrimSpace(body), Source: source, SourcePath: fullPath, YieldMode: guard.YieldPermissive,
	}
	if turnsRaw := strings.TrimSpace(firstNonEmpty(meta["checkpoint_turns"], meta["max_turns"])); turnsRaw != "" {
		if n, err := strconv.Atoi(turnsRaw); err == nil && n > 0 {
			spec.CheckpointTurns = n
		}
	}
	if strings.EqualFold(strings.TrimSpace(meta["yield_mode"]), string(guard.YieldStrict)) {
		spec.YieldMode = guard.YieldStrict
	}
	if outRaw := strings.TrimSpace(firstNonEmpty(meta["output"], meta["output_schema"])); outRaw != "" && json.Valid([]byte(outRaw)) {
		spec.OutputSchema = json.RawMessage(outRaw)
	}
	return spec, nil
}

func splitFrontmatter(text string) (header, body string) {
	if !strings.HasPrefix(text, "---\n") {
		return "", text
	}
	endRel := strings.Index(text[3:], "\n---")
	if endRel < 0 {
		return "", text
	}
	if end := 3 + endRel; end > 4 {
		header = text[4:end]
		rest := text[end+4:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			body = strings.TrimLeft(rest[nl+1:], "\n")
		}
	}
	return header, body
}

func parseFrontmatterFields(header string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(header) == "" {
		return out
	}
	lines := strings.Split(header, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		if val == "|" || val == "|-" || val == ">" || val == ">-" {
			var block []string
			for i+1 < len(lines) && (strings.TrimSpace(lines[i+1]) == "" || strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
				i++
				block = append(block, strings.TrimSpace(lines[i]))
			}
			out[key] = strings.TrimSpace(strings.Join(block, "\n"))
			continue
		}
		if val == "" {
			var items []string
			for i+1 < len(lines) {
				next := lines[i+1]
				nt := strings.TrimSpace(next)
				if nt == "" || strings.HasPrefix(nt, "#") {
					i++
					continue
				}
				if !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") {
					break
				}
				items = append(items, unquoteYAML(strings.TrimPrefix(nt, "- ")))
				i++
			}
			if len(items) > 0 {
				sep := ","
				if key == "output" || key == "output_schema" {
					sep = "\n"
				}
				out[key] = strings.Join(items, sep)
			}
			continue
		}
		out[key] = unquoteYAML(val)
	}
	return out
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseStringList(raw string) []string {
	s := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "["), "]")
	if s == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		if item := strings.TrimSpace(unquoteYAML(p)); item != "" {
			out = append(out, item)
		}
	}
	return out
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
