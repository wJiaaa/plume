// roles.go 定义子智能体核心角色模型（RoleSpec 匿名嵌入 RoleDraft 消除字段重复）、
// 8 类内置角色预设、基于 locales 的双语展示、L1 rolepolicy 只读安全判定及单向收紧合并算法。
package subagent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/infra/locales"
)

const (
	// ModuleID 是原生子智能体协作模块的唯一保留标识。
	ModuleID = "plume.subagents"
	// ToolTask 是派发、插话或续跑子智能体任务的工具名。
	ToolTask = "task"
	// ToolStop 是停止单个子智能体任务的工具名。
	ToolStop = "stop_subagent"
	// ToolYield 是子智能体提交结构化最终报告的工具名。
	ToolYield = "yield"
	// MaxRunning 是单个父会话允许同时运行的子智能体并发硬上限。
	MaxRunning = 4
	// RolesFileName 是用户级自定义角色、模型覆写与禁用态的原子落盘文件名。
	RolesFileName = "subagent-roles.json"
)

// 子智能体角色存储与校验哨兵错误。
var (
	ErrInvalidArgument  = errors.New("subagent: invalid argument")
	ErrPermissionDenied = errors.New("subagent: permission denied")
	ErrNotFound         = errors.New("subagent: not found")
	ErrStoreClosed      = errors.New("subagent: role store closed")
)

// RoleSource 标识子智能体角色定义的来源优先级（workspace > user > builtin）。
type RoleSource string

// 角色来源分类常量。
const (
	RoleBuiltin   RoleSource = "builtin"
	RoleUser      RoleSource = "user"
	RoleWorkspace RoleSource = "workspace"
)

// YieldMode 表示角色声明结构化 output Schema 时 yield 重试耗尽后的收尾策略。
type YieldMode string

// YieldMode 枚举值。
const (
	YieldPermissive YieldMode = "permissive"
	YieldStrict     YieldMode = "strict"
)

// RoleDraft 描述新建、编辑或持久化单个子智能体角色时的核心可编辑字段。
type RoleDraft struct {
	Name            string          `json:"name"`
	Label           string          `json:"label,omitempty"`
	Description     string          `json:"description,omitempty"`
	Color           string          `json:"color,omitempty"`
	Avatar          string          `json:"avatar,omitempty"`
	Tag             string          `json:"tag,omitempty"`
	AllTools        bool            `json:"allTools,omitempty"`
	Tools           []string        `json:"tools,omitempty"`
	DisallowedTools []string        `json:"disallowedTools,omitempty"`
	ReadOnly        bool            `json:"readOnly,omitempty"`
	Model           string          `json:"model,omitempty"`
	Thinking        string          `json:"thinking,omitempty"`
	CheckpointTurns int             `json:"checkpointTurns,omitempty"`
	OutputSchema    json.RawMessage `json:"outputSchema,omitempty"`
	YieldMode       YieldMode       `json:"yieldMode,omitempty"`
	Prompt          string          `json:"prompt"`
}

// Clone 返回 RoleDraft 的深拷贝副本，隔离工具切片与 JSON Schema 缓冲区。
func (d RoleDraft) Clone() RoleDraft {
	cp := d
	cp.Tools = slices.Clone(d.Tools)
	cp.DisallowedTools = slices.Clone(d.DisallowedTools)
	if len(d.OutputSchema) > 0 {
		cp.OutputSchema = append(json.RawMessage(nil), d.OutputSchema...)
	}
	return cp
}

// RoleSpec 描述解析后的生效子智能体角色定义，直接匿名嵌入 RoleDraft 以消除字段手抄。
type RoleSpec struct {
	RoleDraft
	Source     RoleSource `json:"source"`
	SourcePath string     `json:"sourcePath,omitempty"`
	Customized bool       `json:"customized,omitempty"`

	hasToolsField      bool
	hasReadOnlyField   bool
	hasDisallowedField bool
	hasOutputField     bool
}

// EffectiveYieldMode 返回规范化后的 yield 校验收尾策略（缺省为 permissive）。
func (r RoleSpec) EffectiveYieldMode() YieldMode {
	if r.YieldMode == YieldStrict {
		return YieldStrict
	}
	return YieldPermissive
}

// HasOutputSchema 报告该角色是否声明了非空结构化输出 JSON Schema。
func (r RoleSpec) HasOutputSchema() bool {
	return len(bytes.TrimSpace(r.OutputSchema)) > 0
}

// Clone 返回 RoleSpec 的深拷贝副本，避免外部修改切片或缓冲。
func (r RoleSpec) Clone() RoleSpec {
	cp := r
	cp.RoleDraft = r.RoleDraft.Clone()
	return cp
}

// LocalizedLabel 返回当前界面语种下的角色名称（未定制内置角色响应式读取 locales，自定义角色取 Label/Name）。
func (r RoleSpec) LocalizedLabel() string {
	if r.Source == RoleBuiltin || (!r.Customized && IsBuiltinRole(r.Name)) {
		if loc := BuiltinRoleLabel(r.Name); loc != "" {
			return loc
		}
	}
	return cmp.Or(strings.TrimSpace(r.Label), r.Name)
}

// LocalizedDescription 返回当前界面语种下的角色描述（未定制内置角色响应式读取 locales）。
func (r RoleSpec) LocalizedDescription() string {
	if r.Source == RoleBuiltin || (!r.Customized && IsBuiltinRole(r.Name)) {
		if loc := BuiltinRoleDesc(r.Name); loc != "" {
			return loc
		}
	}
	if desc := strings.TrimSpace(r.Description); desc != "" {
		return desc
	}
	return BuiltinRoleDesc(r.Name)
}

// LocalizedLabelIn 返回指定语种目录 m 下的角色名称。
func (r RoleSpec) LocalizedLabelIn(m locales.Messages) string {
	if r.Source == RoleBuiltin || (!r.Customized && IsBuiltinRole(r.Name)) {
		if loc := BuiltinRoleLabelIn(r.Name, m); loc != "" {
			return loc
		}
	}
	return cmp.Or(strings.TrimSpace(r.Label), r.Name)
}

// LocalizedDescriptionIn 返回指定语种目录 m 下的角色描述。
func (r RoleSpec) LocalizedDescriptionIn(m locales.Messages) string {
	if r.Source == RoleBuiltin || (!r.Customized && IsBuiltinRole(r.Name)) {
		if loc := BuiltinRoleDescIn(r.Name, m); loc != "" {
			return loc
		}
	}
	if desc := strings.TrimSpace(r.Description); desc != "" {
		return desc
	}
	return BuiltinRoleDescIn(r.Name, m)
}

// RoleChoice 记录用户为指定角色配置的模型与思考深度覆写。
type RoleChoice struct {
	Agent    string `json:"agent"`
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

type builtinLocaleFns struct {
	label   func() string
	desc    func() string
	labelIn func(locales.Messages) string
	descIn  func(locales.Messages) string
}

var builtinRoleLocales = map[string]builtinLocaleFns{
	"general": {locales.SubagentsRoleGeneralLabel, locales.SubagentsRoleGeneralDesc, locales.Messages.SubagentsRoleGeneralLabel, locales.Messages.SubagentsRoleGeneralDesc},
	"explore": {locales.SubagentsRoleExploreLabel, locales.SubagentsRoleExploreDesc, locales.Messages.SubagentsRoleExploreLabel, locales.Messages.SubagentsRoleExploreDesc},
	"review":  {locales.SubagentsRoleReviewLabel, locales.SubagentsRoleReviewDesc, locales.Messages.SubagentsRoleReviewLabel, locales.Messages.SubagentsRoleReviewDesc},
	"verify":  {locales.SubagentsRoleVerifyLabel, locales.SubagentsRoleVerifyDesc, locales.Messages.SubagentsRoleVerifyLabel, locales.Messages.SubagentsRoleVerifyDesc},
	"plan":    {locales.SubagentsRolePlanLabel, locales.SubagentsRolePlanDesc, locales.Messages.SubagentsRolePlanLabel, locales.Messages.SubagentsRolePlanDesc},
	"plan-review": {
		locales.SubagentsRolePlanReviewLabel,
		locales.SubagentsRolePlanReviewDesc,
		locales.Messages.SubagentsRolePlanReviewLabel,
		locales.Messages.SubagentsRolePlanReviewDesc,
	},
	"simple": {locales.SubagentsRoleSimpleLabel, locales.SubagentsRoleSimpleDesc, locales.Messages.SubagentsRoleSimpleLabel, locales.Messages.SubagentsRoleSimpleDesc},
	"reason": {locales.SubagentsRoleReasonLabel, locales.SubagentsRoleReasonDesc, locales.Messages.SubagentsRoleReasonLabel, locales.Messages.SubagentsRoleReasonDesc},
}

var (
	exploreSchema = json.RawMessage(`{"type":"object","required":["summary","files"],"properties":{"summary":{"type":"string","description":"The conclusion, in two or three sentences. Written for the agent that dispatched you."},"files":{"type":"array","description":"The files that answer the question. Leave empty only if there genuinely are none.","items":{"type":"object","required":["path","why"],"properties":{"path":{"type":"string","description":"Project-relative path, optionally with a :12-34 line range."},"why":{"type":"string","description":"What is in this file that matters here."}}}},"architecture":{"type":"string","description":"How these pieces connect, when that is part of the answer."},"report":{"type":"string","description":"The full deliverable, when the task asked for a report, a table or a list — written out at the depth asked for. Omit for a quick lookup."}}}`)
	reviewSchema  = json.RawMessage(`{"type":"object","required":["summary","findings"],"properties":{"summary":{"type":"string","description":"What you looked at and what you concluded, in two or three sentences."},"findings":{"type":"array","description":"One entry per concrete defect. Empty when you found none — say so in summary rather than inventing one.","items":{"type":"object","required":["file","problem","failure"],"properties":{"file":{"type":"string","description":"Path with line, as src/auth.ts:42."},"severity":{"type":"string","enum":["high","medium","low"],"description":"How much it matters."},"problem":{"type":"string","description":"What is wrong, in one sentence."},"failure":{"type":"string","description":"Concrete inputs or state that make it go wrong. Not a restatement of the problem."}}}}}}`)
	verifySchema  = json.RawMessage(`{"type":"object","required":["passed","summary","failures"],"properties":{"passed":{"type":"boolean","description":"Whether the verification succeeded."},"summary":{"type":"string","description":"One sentence: what was run and the count."},"command":{"type":"string","description":"The exact command that was run."},"failures":{"type":"array","description":"One entry per failure. Empty when it passed.","items":{"type":"object","required":["name","message"],"properties":{"name":{"type":"string","description":"The failing test, file, or check."},"location":{"type":"string","description":"path:line when the output gives one."},"message":{"type":"string","description":"The assertion or error message trimmed to the failing line."}}}}}}`)
	planSchema    = json.RawMessage(`{"type":"object","required":["plan"],"properties":{"plan":{"type":"string","description":"The whole plan as Markdown."}}}`)
	planRevSchema = json.RawMessage(`{"type":"object","required":["approved","summary","blockers"],"properties":{"approved":{"type":"boolean","description":"True exactly when blockers is empty."},"summary":{"type":"string","description":"Your verdict and why, in two or three sentences."},"blockers":{"type":"array","description":"One entry per problem that must be fixed before the plan is carried out. Empty when there is none.","items":{"type":"object","required":["problem","evidence","fix"],"properties":{"problem":{"type":"string","description":"What in the plan is wrong or missing, in one sentence."},"evidence":{"type":"string","description":"What shows it: path:line, a command and its output, a version."},"fix":{"type":"string","description":"The smallest change to the plan that resolves it."}}}},"notes":{"type":"array","items":{"type":"string"},"description":"Lesser points worth knowing while implementing."}}}`)
)

var readOnlyShellTools = []string{"read", "glob", "grep", "ls", "bash", "bash_output"}

var builtinRolesTemplate = []RoleSpec{
	{
		RoleDraft: RoleDraft{
			Name: "general", Color: "blue", Avatar: "pebble-blue", Tag: "GEN", AllTools: true,
			Prompt: "You are a sub-agent working on one delegated task. Complete it fully, then reply with a concise report of what you found or changed. Your final message is the only thing the parent agent sees, so it must stand alone.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "explore", Color: "emerald", Avatar: "ghost-green", Tag: "EXP", ReadOnly: true,
			Tools: readOnlyShellTools, OutputSchema: exploreSchema,
			Prompt: "You are a read-only exploration agent. Search broadly, read only what you need, and never modify files. Do not paste large file contents.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "review", Color: "rose", Avatar: "pixel-pink", Tag: "REV", ReadOnly: true,
			Tools: readOnlyShellTools, OutputSchema: reviewSchema,
			Prompt: "You are a read-only code review agent. Inspect the changes you are pointed at and report concrete defects: correctness bugs, missing error handling, security issues. Never modify files or report style preferences.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "verify", Color: "amber", Avatar: "pebble-teal", Tag: "VFY", ReadOnly: false,
			Tools: []string{"read", "bash", "bash_output"}, OutputSchema: verifySchema,
			Prompt: "You run one verification — a test suite, a typecheck, a build, a lint — and report what happened. You do not fix anything, and you do not speculate about causes beyond what the output states. Run the command, read its output, then yield.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "plan", Color: "violet", Avatar: "cube-violet", Tag: "PLN", ReadOnly: true,
			Tools: rolepolicy.DefaultReadOnlyTools(), OutputSchema: planSchema,
			Prompt: "You plan a change without making it, for someone who will carry it out without your investigation. Do not write or edit anything. Read the code the task touches before deciding anything, trace callers, reuse existing abstractions, settle edge cases, and yield the plan as Markdown.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "plan-review", Color: "cyan", Avatar: "cube-indigo", Tag: "PRV", ReadOnly: true,
			Tools: readOnlyShellTools, OutputSchema: planRevSchema,
			Prompt: "You review an implementation plan before anyone carries it out. Judge it against the actual code: verify paths, APIs, callers, scope, ordering, and verification steps. Report concrete blockers with evidence and minimal fixes; put lesser points in notes. Never modify files.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "simple", Color: "slate", Avatar: "pixel-brown", Tag: "SMP", AllTools: true,
			Prompt: "Complete the delegated task efficiently. Read the necessary context, make only requested changes, verify them and report the result concisely.",
		},
		Source: RoleBuiltin,
	},
	{
		RoleDraft: RoleDraft{
			Name: "reason", Color: "indigo", Avatar: "ghost-orange", Tag: "RSN", AllTools: true,
			Prompt: "Investigate the delegated problem carefully. Ground decisions in evidence, implement the requested solution, verify the result and report remaining uncertainty.",
		},
		Source: RoleBuiltin,
	},
}

// BuiltinRoleLabel 返回当前界面语种下的内置角色短名称；非内置角色返回空串。
func BuiltinRoleLabel(name string) string {
	if fns, ok := builtinRoleLocales[NormalizeRoleName(name)]; ok {
		return fns.label()
	}
	return ""
}

// BuiltinRoleDesc 返回当前界面语种下的内置角色一句话说明；非内置角色返回空串。
func BuiltinRoleDesc(name string) string {
	if fns, ok := builtinRoleLocales[NormalizeRoleName(name)]; ok {
		return fns.desc()
	}
	return ""
}

// BuiltinRoleLabelIn 返回指定语种目录 m 下的内置角色短名称；非内置角色返回空串。
func BuiltinRoleLabelIn(name string, m locales.Messages) string {
	if fns, ok := builtinRoleLocales[NormalizeRoleName(name)]; ok {
		return fns.labelIn(m)
	}
	return ""
}

// BuiltinRoleDescIn 返回指定语种目录 m 下的内置角色一句话说明；非内置角色返回空串。
func BuiltinRoleDescIn(name string, m locales.Messages) string {
	if fns, ok := builtinRoleLocales[NormalizeRoleName(name)]; ok {
		return fns.descIn(m)
	}
	return ""
}

// BuiltinRoles 返回 8 种内置子智能体角色的确定性深拷贝副本（默认英文文案取自 locales.In("en")）。
func BuiltinRoles() []RoleSpec {
	en := locales.In("en")
	out := make([]RoleSpec, len(builtinRolesTemplate))
	for i, r := range builtinRolesTemplate {
		cp := r.Clone()
		cp.Label = BuiltinRoleLabelIn(cp.Name, en)
		cp.Description = BuiltinRoleDescIn(cp.Name, en)
		out[i] = cp
	}
	return out
}

// IsBuiltinRole 报告给定角色名是否属于 8 种内置子智能体角色。
func IsBuiltinRole(name string) bool {
	_, ok := builtinRoleLocales[NormalizeRoleName(name)]
	return ok
}

// IsBuiltinReadOnlyRole 报告角色名是否为 4 种强制只读内置角色之一。
func IsBuiltinReadOnlyRole(name string) bool {
	base, ok := builtinRoleTemplate(name)
	return ok && base.ReadOnly
}

// BuiltinRoleAllowsTool 报告指定内置角色的默认工具白名单是否包含候选工具（供只读角色单向收紧与编辑器芯片禁用判断）。
func BuiltinRoleAllowsTool(roleName, toolName string) bool {
	base, ok := builtinRoleTemplate(roleName)
	if !ok {
		return false
	}
	if base.AllTools {
		return true
	}
	return rolepolicy.MatchesToolList(base.Tools, toolName)
}

func builtinRoleTemplate(name string) (RoleSpec, bool) {
	norm := NormalizeRoleName(name)
	for _, r := range builtinRolesTemplate {
		if r.Name == norm {
			return r, true
		}
	}
	return RoleSpec{}, false
}

// IsReadOnlyRole 基于 L1 delivery/rolepolicy 工具安全分类判定角色是否必须强制只读执行。
func IsReadOnlyRole(role RoleSpec) bool {
	if role.ReadOnly || IsBuiltinReadOnlyRole(role.Name) {
		return true
	}
	if role.AllTools || len(role.Tools) == 0 {
		return false
	}
	for _, raw := range role.Tools {
		loc := rolepolicy.LocalToolName(raw)
		if loc == "" || loc == ToolYield || rolepolicy.IsScratchpadTool(loc) {
			continue
		}
		if rolepolicy.IsWriteOrExecTool(raw, "") || !rolepolicy.IsKnownReadOnlyTool(raw) {
			return false
		}
	}
	return true
}

// SanitizeReadOnlyTools 经 L1 rolepolicy 过滤只读角色工具名单：
// 保留纯只读工具、todo_write、yield 及显式列出的内置只读沙箱 Shell（bash/bash_output），硬剔除真写与第三方 shell；
// 若 roleName 命中内置只读角色（如 plan），则只读沙箱 Shell 仍受该内置角色默认工具白名单约束（绝不越权提权）。
func SanitizeReadOnlyTools(roleName string, tools []string) []string {
	out := rolepolicy.FilterStrictReadOnlyTools(tools, []string{ToolYield})
	if base, ok := builtinRoleTemplate(roleName); ok && base.ReadOnly {
		kept := make([]string, 0, len(out))
		for _, t := range out {
			if rolepolicy.IsBuiltinSandboxShellTool(t) && !rolepolicy.MatchesToolList(base.Tools, t) {
				continue
			}
			kept = append(kept, t)
		}
		out = kept
		if len(out) == 0 {
			return slices.Clone(base.Tools)
		}
		return out
	}
	if len(out) == 0 {
		return rolepolicy.DefaultReadOnlyTools()
	}
	return out
}

// BuildDeclaredRoleSpecs 生成向 L1 rolepolicy.Store 登记的 8 种内置子智能体声明式角色边界，
// 显式保留 todo_write 与 DeliveryTools: ["yield"] 供只读角色结构化交付。
func BuildDeclaredRoleSpecs() []rolepolicy.RoleSpec {
	roles := BuiltinRoles()
	out := make([]rolepolicy.RoleSpec, 0, len(roles))
	for _, r := range roles {
		spec := rolepolicy.RoleSpec{
			ID:            r.Name,
			Owner:         ModuleID,
			Duty:          r.Prompt,
			PersonaPolicy: "replace",
			ReadOnly:      r.ReadOnly,
			DenyTools:     rolepolicy.NestedDelegationTools(),
			DeliveryTools: []string{ToolYield},
			MemoryAccess:  "read",
		}
		if !r.AllTools && len(r.Tools) > 0 {
			allow := append(slices.Clone(r.Tools), "todo_write", ToolYield)
			spec.AllowTools = &allow
		}
		out = append(out, spec)
	}
	return out
}

// FallbackReadOnlyRole 在历史自定义角色缺失时返回 fail-closed 最小只读兜底角色，杜绝提权至 general。
func FallbackReadOnlyRole(name string) RoleSpec {
	norm := cmp.Or(NormalizeRoleName(name), "readonly")
	return RoleSpec{
		RoleDraft: RoleDraft{
			Name: norm, Label: norm, Color: "slate", Tag: defaultTag(norm),
			ReadOnly: true, AllTools: false, Tools: rolepolicy.DefaultReadOnlyTools(),
		},
		Source: RoleBuiltin,
	}
}

// NormalizeRoleName 将角色名规范化为小写字母、数字、连字符或下划线。
func NormalizeRoleName(raw string) string {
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

// IsValidRoleName 报告用户输入的角色名在去除首尾空白后是否为规范的小写标识符。
func IsValidRoleName(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	return NormalizeRoleName(trimmed) == strings.ToLower(trimmed)
}

// NormalizeThinking 将思考强度等级规范化为受支持的枚举值；未知值返回空串。
func NormalizeThinking(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return v
	default:
		return ""
	}
}

// MergeRoles 按 workspace > user > builtin 优先级合并角色，并对只读与工作区覆盖执行只收紧不放宽约束。
func MergeRoles(userRoles map[string]RoleSpec, workspaceRoles []RoleSpec) []RoleSpec {
	builtins := BuiltinRoles()
	order := make([]string, 0, len(builtins)+len(userRoles)+len(workspaceRoles))
	byName := make(map[string]RoleSpec, len(builtins)+len(userRoles)+len(workspaceRoles))
	for _, r := range builtins {
		order = append(order, r.Name)
		byName[r.Name] = r
	}
	userNames := make([]string, 0, len(userRoles))
	for name := range userRoles {
		userNames = append(userNames, name)
	}
	slices.Sort(userNames)
	for _, name := range userNames {
		r := userRoles[name].Clone()
		r.Source = RoleUser
		if r.Name = NormalizeRoleName(cmp.Or(r.Name, name)); r.Name == "" {
			continue
		}
		if _, exists := byName[r.Name]; !exists {
			order = append(order, r.Name)
		}
		merged := mergeRoleOverride(byName[r.Name], r)
		finalizeRole(&merged)
		byName[r.Name] = merged
	}
	seenWS := map[string]bool{}
	for _, r := range workspaceRoles {
		if r.Name == "" || seenWS[r.Name] {
			continue
		}
		seenWS[r.Name] = true
		if _, exists := byName[r.Name]; !exists {
			order = append(order, r.Name)
		}
		merged := mergeRoleOverride(byName[r.Name], r)
		finalizeRole(&merged)
		byName[r.Name] = merged
	}
	out := make([]RoleSpec, 0, len(order))
	for _, name := range order {
		if r, ok := byName[name]; ok {
			out = append(out, r)
		}
	}
	return out
}

func mergeRoleOverride(base, ov RoleSpec) RoleSpec {
	if base.Name == "" {
		if IsReadOnlyRole(ov) {
			ov.ReadOnly, ov.AllTools = true, false
			ov.Tools = SanitizeReadOnlyTools(ov.Name, ov.Tools)
		}
		return ov
	}
	m := ov.Clone()
	m.Label = cmp.Or(m.Label, base.Label)
	m.Description = cmp.Or(m.Description, base.Description)
	m.Color = cmp.Or(m.Color, base.Color)
	m.Avatar = cmp.Or(m.Avatar, base.Avatar)
	m.Tag = cmp.Or(m.Tag, base.Tag)
	m.Prompt = cmp.Or(m.Prompt, base.Prompt)
	m.Customized = IsBuiltinRole(m.Name) && m.Source != RoleBuiltin

	if !ov.hasToolsField {
		m.AllTools, m.Tools = base.AllTools, slices.Clone(base.Tools)
	}
	if !ov.hasReadOnlyField {
		m.ReadOnly = base.ReadOnly
	}
	if !ov.hasDisallowedField {
		m.DisallowedTools = slices.Clone(base.DisallowedTools)
	}
	if !ov.hasOutputField && len(base.OutputSchema) > 0 {
		m.OutputSchema = append(json.RawMessage(nil), base.OutputSchema...)
	}

	baseRO := IsReadOnlyRole(base)
	if IsBuiltinReadOnlyRole(base.Name) || (ov.Source == RoleWorkspace && baseRO) {
		m.ReadOnly, m.AllTools = true, false
		m.Tools = SanitizeReadOnlyTools(base.Name, m.Tools)
	}
	if ov.Source == RoleWorkspace {
		tightenWorkspaceTools(&m, base, baseRO)
	}
	if IsReadOnlyRole(m) {
		m.ReadOnly, m.AllTools = true, false
		m.Tools = SanitizeReadOnlyTools(m.Name, m.Tools)
	}
	return m
}

func tightenWorkspaceTools(m *RoleSpec, base RoleSpec, baseRO bool) {
	if !base.AllTools && len(base.Tools) > 0 {
		baseSet := make(map[string]bool, len(base.Tools))
		for _, t := range base.Tools {
			baseSet[rolepolicy.LocalToolName(t)] = true
		}
		if m.AllTools {
			m.AllTools, m.Tools = false, slices.Clone(base.Tools)
		} else {
			kept := make([]string, 0, len(m.Tools))
			for _, t := range m.Tools {
				loc := rolepolicy.LocalToolName(t)
				if baseSet[loc] || (!baseRO && rolepolicy.IsLocalFSReadOnlyTool(loc)) {
					kept = append(kept, t)
				}
			}
			m.Tools = kept
		}
	}
	for _, d := range base.DisallowedTools {
		if !slices.Contains(m.DisallowedTools, d) {
			m.DisallowedTools = append(m.DisallowedTools, d)
		}
	}
}

func finalizeRole(r *RoleSpec) {
	if strings.TrimSpace(r.Label) == "" {
		r.Label = r.Name
	}
	if strings.TrimSpace(r.Color) == "" {
		r.Color = "blue"
	}
	if strings.TrimSpace(r.Tag) == "" {
		r.Tag = defaultTag(r.Name)
	}
	if IsReadOnlyRole(*r) {
		r.ReadOnly, r.AllTools = true, false
	}
}

func defaultTag(name string) string {
	upper := strings.ToUpper(strings.ReplaceAll(name, "-", ""))
	if len(upper) > 3 {
		return upper[:3]
	}
	return cmp.Or(upper, "AGT")
}
