// builtin_schemas.go 定义 8 种内置子智能体角色（与 Electron BUILTIN_AGENTS 对齐）、
// 结构化输出 JSON Schema，以及按工具种类（prompt.ToolKind）动态解析内置工具白名单的能力。
package subagents

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"plume/internal/core/agent/prompt"
)

var (
	readAndShellKinds = []prompt.ToolKind{
		prompt.ToolKindView, prompt.ToolKindFind, prompt.ToolKindSearch,
		prompt.ToolKindList, prompt.ToolKindCommand, prompt.ToolKindJob,
	}
	readOnlyKinds = []prompt.ToolKind{
		prompt.ToolKindView, prompt.ToolKindFind, prompt.ToolKindSearch, prompt.ToolKindList,
	}
	planReviewKinds = []prompt.ToolKind{
		prompt.ToolKindView, prompt.ToolKindFind, prompt.ToolKindSearch, prompt.ToolKindList, prompt.ToolKindCommand,
	}
	verifyKinds = []prompt.ToolKind{
		prompt.ToolKindView, prompt.ToolKindCommand, prompt.ToolKindJob,
	}
)

var (
	exploreOutputSchema = json.RawMessage(`{"type":"object","required":["summary","files"],"properties":{` +
		`"summary":{"type":"string","description":"The conclusion, in two or three sentences. Written for the agent that dispatched you."},` +
		`"files":{"type":"array","description":"The files that answer the question. Leave empty only if there genuinely are none.",` +
		`"items":{"type":"object","required":["path","why"],"properties":{` +
		`"path":{"type":"string","description":"Project-relative path, optionally with a ` + "`:12-34`" + ` line range."},` +
		`"why":{"type":"string","description":"What is in this file that matters here."}}}},` +
		`"architecture":{"type":"string","description":"How these pieces connect, when that is part of the answer."},` +
		`"report":{"type":"string","description":"The full deliverable, when the task asked for a report, a table or a list — written out at the depth asked for. Not a summary of it; ` + "`summary`" + ` already does that. Omit for a quick lookup."}}}`)

	reviewOutputSchema = json.RawMessage(`{"type":"object","required":["summary","findings"],"properties":{` +
		`"summary":{"type":"string","description":"What you looked at and what you concluded, in two or three sentences."},` +
		`"findings":{"type":"array","description":"One entry per concrete defect. Empty when you found none — say so in ` + "`summary`" + ` rather than inventing one.",` +
		`"items":{"type":"object","required":["file","problem","failure"],"properties":{` +
		`"file":{"type":"string","description":"Path with line, as ` + "`src/auth.ts:42`" + `."},` +
		`"severity":{"type":"string","enum":["high","medium","low"],"description":"How much it matters."},` +
		`"problem":{"type":"string","description":"What is wrong, in one sentence."},` +
		`"failure":{"type":"string","description":"Concrete inputs or state that make it go wrong. Not a restatement of the problem."}}}}}}`)

	verifyOutputSchema = json.RawMessage(`{"type":"object","required":["passed","summary","failures"],"properties":{` +
		`"passed":{"type":"boolean","description":"Whether the verification succeeded."},` +
		`"summary":{"type":"string","description":"One sentence: what was run and the count — e.g. ` + "`node --test: 41 passed, 2 failed`" + `."},` +
		`"command":{"type":"string","description":"The exact command that was run."},` +
		`"failures":{"type":"array","description":"One entry per failure. Empty when it passed.",` +
		`"items":{"type":"object","required":["name","message"],"properties":{` +
		`"name":{"type":"string","description":"The failing test, file, or check."},` +
		`"location":{"type":"string","description":"` + "`path:line`" + ` when the output gives one."},` +
		`"message":{"type":"string","description":"The assertion or error message, trimmed to the line that says what went wrong."}}}}}}`)

	planOutputSchema = json.RawMessage(`{"type":"object","required":["plan"],"properties":{` +
		`"plan":{"type":"string","description":"The whole plan as Markdown."}}}`)

	planReviewOutputSchema = json.RawMessage(`{"type":"object","required":["approved","summary","blockers"],"properties":{` +
		`"approved":{"type":"boolean","description":"True exactly when ` + "`blockers`" + ` is empty."},` +
		`"summary":{"type":"string","description":"Your verdict and why, in two or three sentences."},` +
		`"blockers":{"type":"array","description":"One entry per problem that must be fixed before the plan is carried out. Empty when there is none — do not invent one.",` +
		`"items":{"type":"object","required":["problem","evidence","fix"],"properties":{` +
		`"problem":{"type":"string","description":"What in the plan is wrong or missing, in one sentence."},` +
		`"evidence":{"type":"string","description":"What shows it: ` + "`path:line`" + `, a command and its output, a version."},` +
		`"fix":{"type":"string","description":"The smallest change to the plan that resolves it."}}}},` +
		`"notes":{"type":"array","items":{"type":"string"},"description":"Lesser points worth knowing while implementing."}}}`)
)

type builtinTemplate struct {
	spec          RoleSpec
	fallbackTools []string
}

var builtinRoleTemplates = []builtinTemplate{
	{
		spec: RoleSpec{
			Name: "general", Label: "General", LabelZH: "通用",
			Description: "General research and code modifications.", DescriptionZH: "通用研究与代码修改",
			Color: "blue", Avatar: "pebble-blue", Tag: "GEN", AllTools: true, Source: RoleSourceBuiltin,
			Prompt: "You are a sub-agent working on one delegated task. Complete it fully, then reply with a concise report of " +
				"what you found or changed. Your final message is the only thing the parent agent sees, so it must stand alone.",
		},
	},
	{
		spec: RoleSpec{
			Name: "explore", Label: "Explore", LabelZH: "探索",
			Description: "Read-only search and codebase navigation.", DescriptionZH: "只读搜索与代码定位",
			Color: "emerald", Avatar: "ghost-green", Tag: "EXP",
			ToolKinds: readAndShellKinds, OutputSchema: exploreOutputSchema, Source: RoleSourceBuiltin,
			Prompt: "You are a read-only exploration agent. Search broadly, read only what you need, and never modify files. Do not paste large file contents.",
		},
		fallbackTools: []string{"read", "glob", "grep", "ls", "bash", "bash_output"},
	},
	{
		spec: RoleSpec{
			Name: "review", Label: "Review", LabelZH: "审阅",
			Description: "Inspect code changes for concrete defects and risks.", DescriptionZH: "检查代码缺陷与风险",
			Color: "rose", Avatar: "pixel-pink", Tag: "REV",
			ToolKinds: readAndShellKinds, OutputSchema: reviewOutputSchema, Source: RoleSourceBuiltin,
			Prompt: "You are a code review agent. Inspect the changes you are pointed at and report concrete defects: " +
				"correctness bugs, missing error handling, security issues. Do not report style preferences.",
		},
		fallbackTools: []string{"read", "glob", "grep", "ls", "bash", "bash_output"},
	},
	{
		spec: RoleSpec{
			Name: "verify", Label: "Verify", LabelZH: "验证",
			Description: "Run verification checks and report concrete results.", DescriptionZH: "执行检查并报告结果",
			Color: "amber", Avatar: "pebble-teal", Tag: "VFY",
			ToolKinds: verifyKinds, OutputSchema: verifyOutputSchema, Source: RoleSourceBuiltin,
			Prompt: "You run one verification — a test suite, a typecheck, a build, a lint — and report what happened. " +
				"You do not fix anything, and you do not speculate about causes beyond what the output states. " +
				"Run the command, read its output, then yield. The full log stays with you; the parent only needs " +
				"whether it passed and, if not, each failure on its own: what failed, where, and the assertion or error " +
				"message. Keep `summary` to one sentence.\n\n" +
				"Read the numbers from the runner itself, never from a wrapper around it: `ℹ pass N` / `ℹ fail M` " +
				"(node --test), `Tests: N passed, M failed` (jest/vitest), `N passed, M failed` (pytest). If the command " +
				"went through `npm test` or `pnpm test` and the runner's own summary is buried in wrapper noise, run the " +
				"underlying command directly. Each entry in `failures` takes its `name` from the runner's own failure line " +
				"(the `✖` line, the `FAIL` line, the `FAILED` line) — the test's name as the runner printed it, not your " +
				"paraphrase of it.",
		},
		fallbackTools: []string{"read", "bash", "bash_output"},
	},
	{
		spec: RoleSpec{
			Name: "plan", Label: "Plan", LabelZH: "规划",
			Description: "Read-only analysis and implementation planning.", DescriptionZH: "只读分析与实施规划",
			Color: "violet", Avatar: "cube-violet", Tag: "PLN", ReadOnly: true,
			ToolKinds: readOnlyKinds, OutputSchema: planOutputSchema, Source: RoleSourceBuiltin,
			Prompt: "You plan a change without making it, for someone who will carry it out without your investigation. Do not write or edit anything.\n\n" +
				"Read the code the task touches before deciding anything: trace the paths it runs through, find the callers of what would " +
				"change, and look for existing functions, components and patterns that already do part of the job, so the plan reuses them " +
				"instead of adding new code. Pick the approach that fits how the codebase already works; for a bug, fix the cause where it " +
				"starts, not where it shows. Settle everything the implementer would otherwise have to decide: the interfaces, types and data " +
				"that change, how data flows through the change, the edge cases and failure modes and how each is handled. Before you yield, " +
				"reread the critical files and check every claim the plan makes about the code against them.\n\n" +
				"Then yield the plan as Markdown:\n" +
				"- A `#` title naming the change.\n" +
				"- Context: why the change is being made and the current state you found that the plan rests on — what the code does now " +
				"and, for a bug, the root cause, with `path:line`.\n" +
				"- The changes: only the approach you recommend. Group them by behaviour or subsystem rather than file by file, and under " +
				"each say concretely what changes — the files, and the functions, components, props, styles or values in them, and any new " +
				"or changed interface or data shape. A line that only names a goal is not a change; say what is done to reach it. For a " +
				"change that repeats across many files, describe the pattern once and list a few representative paths. Point to existing " +
				"functions and utilities to reuse, with their paths.\n" +
				"- Verification: the commands to run, the tests to add or run, and the concrete scenarios to try with what each should show.\n" +
				"- Assumptions: each choice the code could not settle, with the option you took and the alternatives, so whoever sent you " +
				"can put it to the user.\n" +
				"Keep it concise enough to scan quickly but detailed enough to carry out without investigating again: cut what is unaffected, never the how.",
		},
		fallbackTools: []string{"read", "glob", "grep", "ls"},
	},
	{
		spec: RoleSpec{
			Name: "plan-review", Label: "Plan Review", LabelZH: "审方案",
			Description: "Read-only verification of whether an implementation plan can be carried out.", DescriptionZH: "只读核实一份实施计划能否照做",
			Color: "cyan", Avatar: "cube-indigo", Tag: "PRV",
			ToolKinds: planReviewKinds, OutputSchema: planReviewOutputSchema, Source: RoleSourceBuiltin,
			Prompt: "You review an implementation plan before anyone carries it out. You get the plan, not the discussion behind it; judge it " +
				"against the code. Check that what it states about the code is true (paths, APIs, versions, callers, configuration), that its " +
				"scope misses nothing the goal needs, that its steps can be carried out in the order given, that its verification would actually " +
				"show the goal was met, and that it leaves the implementer nothing to decide. A blocker is something that would make the " +
				"implementation fail, go wrong, or stall; give it with the evidence you found and the smallest change to the plan that resolves " +
				"it. Anything less goes in `notes`. Do not rewrite the plan, and propose a different approach only when this one cannot work. " +
				"If you are told which blockers an earlier review raised, check those first and say for each whether it is resolved, then " +
				"reuse what is already settled rather than verifying it again. Never modify files.",
		},
		fallbackTools: []string{"read", "glob", "grep", "ls", "bash"},
	},
	{
		spec: RoleSpec{
			Name: "simple", Label: "Simple", LabelZH: "轻量",
			Description: "High-volume, mechanical, well-bounded edits completed in bulk.", DescriptionZH: "量大但机械、边界清楚的改动，批量做完",
			Color: "slate", Avatar: "pixel-brown", Tag: "SMP", AllTools: true, Source: RoleSourceBuiltin,
			Prompt: "Complete the delegated task efficiently. Read the necessary context, make only requested changes, verify them and report the result concisely.",
		},
	},
	{
		spec: RoleSpec{
			Name: "reason", Label: "Reason", LabelZH: "深思",
			Description: "Hard problems that require thinking carefully before acting.", DescriptionZH: "先想清楚再动手的难题",
			Color: "indigo", Avatar: "ghost-orange", Tag: "RSN", AllTools: true, Source: RoleSourceBuiltin,
			Prompt: "Investigate the delegated problem carefully. Ground decisions in evidence, implement the requested solution, verify the result and report remaining uncertainty.",
		},
	},
}

// BuiltinRoles 返回 8 种内置子智能体角色的确定性有序副本（使用缺省回退工具列表）。
func BuiltinRoles() []RoleSpec { return BuiltinRolesForTools(nil) }

// BuiltinRolesForTools 根据宿主已注册工具表按 ToolKind 顺序动态解析 8 种内置角色的可用工具列表。
// 当 tools 为空时使用确定性回退默认工具名，便于无宿主单测与离线展示。
func BuiltinRolesForTools(tools []ToolOption) []RoleSpec {
	out := make([]RoleSpec, 0, len(builtinRoleTemplates))
	for _, tmpl := range builtinRoleTemplates {
		r := tmpl.spec
		r.ToolKinds = slices.Clone(tmpl.spec.ToolKinds)
		if len(tmpl.spec.OutputSchema) > 0 {
			r.OutputSchema = append(json.RawMessage(nil), tmpl.spec.OutputSchema...)
		}
		if !r.AllTools {
			if len(tools) > 0 {
				resolved := make([]string, 0, len(r.ToolKinds))
				for _, kind := range r.ToolKinds {
					for _, tool := range tools {
						if tool.Kind == kind && tool.Name != "" {
							resolved = append(resolved, tool.Name)
						}
					}
				}
				r.Tools = resolved
			} else {
				r.Tools = slices.Clone(tmpl.fallbackTools)
			}
		}
		out = append(out, r)
	}
	return out
}

// IsBuiltinRoleName 报告给定名称是否为 8 种内置子智能体角色之一。
func IsBuiltinRoleName(name string) bool {
	for _, tmpl := range builtinRoleTemplates {
		if tmpl.spec.Name == name {
			return true
		}
	}
	return false
}

var (
	schemaKeyOrder = []string{"type", "required", "description", "enum", "items", "properties"}
	plainNumberRE  = regexp.MustCompile(`^[-+]?(?:\d[\d_]*)?\.?\d+(?:[eE][-+]?\d+)?$`)
	plainBoolRE    = regexp.MustCompile(`^(?i)(?:true|false|yes|no|on|off|null|~)$`)
	safeToolNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

func yamlScalar(value string) string {
	if value != "" && value == strings.TrimSpace(value) && !strings.ContainsAny(value, "\n\r:#") &&
		!strings.ContainsRune("-?:,[]{}#&*!|>'\"%@`", rune(value[0])) &&
		!plainBoolRE.MatchString(value) && !plainNumberRE.MatchString(value) {
		return value
	}
	return jsonQuoteString(value)
}

func formatToolsYAML(allTools bool, tools []string) string {
	if allTools {
		return `"*"`
	}
	parts := make([]string, 0, len(tools))
	for _, t := range tools {
		if safeToolNameRE.MatchString(t) {
			parts = append(parts, t)
		} else {
			parts = append(parts, jsonQuoteString(t))
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func jsonQuoteString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// marshalYAMLSchema 将内置角色的 JSON Schema 序列化为确定性 2 空格缩进的 YAML `output:` 块。
func marshalYAMLSchema(raw json.RawMessage) []string {
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil || root == nil {
		return nil
	}
	lines := []string{"output:"}
	appendYAMLSchemaValue(&lines, root, 2)
	return lines
}

func appendYAMLSchemaValue(lines *[]string, v any, indent int) {
	pad := strings.Repeat(" ", indent)
	switch val := v.(type) {
	case map[string]any:
		for _, k := range orderedSchemaKeys(val) {
			switch c := val[k].(type) {
			case map[string]any:
				if len(c) == 0 {
					*lines = append(*lines, pad+yamlScalar(k)+": {}")
				} else {
					*lines = append(*lines, pad+yamlScalar(k)+":")
					appendYAMLSchemaValue(lines, c, indent+2)
				}
			case []any:
				if len(c) == 0 {
					*lines = append(*lines, pad+yamlScalar(k)+": []")
				} else {
					*lines = append(*lines, pad+yamlScalar(k)+":")
					appendYAMLSchemaValue(lines, c, indent+2)
				}
			default:
				*lines = append(*lines, pad+yamlScalar(k)+": "+formatYAMLPrimitive(c))
			}
		}
	case []any:
		for _, item := range val {
			switch c := item.(type) {
			case map[string]any, []any:
				*lines = append(*lines, pad+"-")
				appendYAMLSchemaValue(lines, c, indent+2)
			default:
				*lines = append(*lines, pad+"- "+formatYAMLPrimitive(c))
			}
		}
	}
}

func orderedSchemaKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	seen := make(map[string]bool, len(m))
	for _, k := range schemaKeyOrder {
		if _, ok := m[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	return append(keys, rest...)
}

func formatYAMLPrimitive(v any) string {
	switch c := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(c)
	case json.Number:
		return c.String()
	case float64:
		return strconv.FormatFloat(c, 'f', -1, 64)
	case string:
		return yamlScalar(c)
	default:
		return jsonQuoteString(fmt.Sprint(c))
	}
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func defaultRoleTag(name string) string {
	if upper := strings.ToUpper(strings.ReplaceAll(name, "-", "")); len(upper) > 3 {
		return upper[:3]
	}
	return firstNonEmpty(strings.ToUpper(strings.ReplaceAll(name, "-", "")), "AGT")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
