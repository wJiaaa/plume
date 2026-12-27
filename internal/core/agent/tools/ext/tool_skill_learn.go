// tool_skill_learn.go 实现 Phase 6 的 skill 与 learn 两个核心扩展工具。
package ext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/core/llm"
)

// --- skill ---

type skillTool struct {
	bundle *Bundle
}

type skillToolDetails struct {
	SkillName    string            `json:"skillName,omitempty"`
	SkillPath    string            `json:"skillPath,omitempty"`
	SkillScope   skills.SkillScope `json:"skillScope,omitempty"`
	Duplicate    bool              `json:"duplicate,omitempty"`
	Instructions bool              `json:"instructions,omitempty"`
}

// ReadOnly 返回 true，加载技能说明文档属于只读操作。
func (*skillTool) ReadOnly() bool { return true }

// Meta 返回 skill 工具的系统提示词元信息。
func (*skillTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    skills.ToolName,
		Kind:    prompt.ToolKindView,
		Plugin:  PluginSkills,
		Builtin: true,
	}
}

// Definition 返回 skill 工具的 JSON Schema 定义。
func (*skillTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        skills.ToolName,
		Description: "Load the full instructions for an enabled skill by name (expands ${CLAUDE_SKILL_DIR} and ${CLAUDE_PLUGIN_ROOT}; deduplicates within a session and allows reloading after compaction).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Target skill name from <available_skills> or a $skill mention",
				},
				"args": map[string]any{
					"type":        "string",
					"description": "Optional extra arguments or task context for the skill",
				},
			},
			"required": []string{"name"},
		},
	}
}

// Execute 按名称检索并展开对应技能的 SKILL.md 指导全文。
func (t *skillTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.Skills == nil || t.bundle.SkillTools == nil {
		return agent.ToolOutput{Content: "技能引擎未初始化。", IsError: true, Summary: "加载技能失败"}
	}
	norm := remapJSONAliases(input, map[string]string{
		"skill":      "name",
		"skill_name": "name",
		"skillName":  "name",
		"arguments":  "args",
		"input":      "args",
	})
	var args struct {
		Name string `json:"name"`
		Args string `json:"args"`
	}
	if err := json.Unmarshal(norm, &args); err != nil || strings.TrimSpace(args.Name) == "" {
		return agent.ToolOutput{
			Content:        "缺少有效的技能名称参数 name。",
			IsError:        true,
			Summary:        "skill: 参数无效",
			SkipRepetition: true,
		}
	}

	cwd := ""
	sessionID := ""
	if tc != nil {
		cwd = tc.Scope.CWD
		sessionID = tc.SessionID
	}
	enabled, err := t.bundle.Skills.EnabledFor(cwd)
	if err != nil {
		return agent.ToolOutput{
			Content: fmt.Sprintf("加载技能列表失败：%v", err),
			IsError: true,
			Summary: "加载技能 " + strings.TrimSpace(args.Name),
		}
	}

	res := t.bundle.SkillTools.Execute(sessionID, enabled, args.Name, args.Args)
	summary := "加载技能 " + firstNonEmptyStr(res.SkillName, strings.TrimSpace(args.Name))
	if res.Duplicate {
		summary = "技能已加载 " + firstNonEmptyStr(res.SkillName, strings.TrimSpace(args.Name))
	}
	return agent.ToolOutput{
		Content: res.Output,
		IsError: res.IsError,
		Summary: summary,
		Details: marshalDetails(skillToolDetails{
			SkillName:    res.SkillName,
			SkillPath:    res.SkillPath,
			SkillScope:   res.SkillScope,
			Duplicate:    res.Duplicate,
			Instructions: res.Instructions,
		}),
	}
}

// --- learn ---

type learnTool struct {
	bundle *Bundle
}

type learnToolDetails struct {
	CanonicalProject string `json:"canonicalProject,omitempty"`
	LearnedPath      string `json:"learnedPath,omitempty"`
	Changed          bool   `json:"changed"`
	Updated          bool   `json:"updated,omitempty"`
}

// ReadOnly 返回 false，持久化学习记忆会写入本地知识存储。
func (*learnTool) ReadOnly() bool { return false }

// Meta 返回 learn 工具的系统提示词元信息。
func (*learnTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    memory.LearnToolName,
		Plugin:  PluginMemory,
		Builtin: true,
	}
}

// Definition 返回 learn 工具的 JSON Schema 定义。
func (*learnTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        memory.LearnToolName,
		Description: "Record a durable project convention, pitfall, or preference in the project's learned.md (automatically resolves worktrees to the main repo, redacts secrets/local paths, and deduplicates).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entry": map[string]any{
					"type":        "string",
					"description": "Concise single-line lesson or convention (<=300 chars; no secrets or local absolute paths)",
				},
				"replace": map[string]any{
					"type":        "string",
					"description": "Optional existing lesson fragment to replace in place; omit to deduplicated-append",
				},
			},
			"required": []string{"entry"},
		},
	}
}

// Execute 校验并持久化用户偏好或项目经验条目。
func (t *learnTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.Memory == nil {
		return agent.ToolOutput{Content: "记忆存储未初始化。", IsError: true, Summary: "记录记忆失败"}
	}
	norm := remapJSONAliases(input, map[string]string{
		"lesson":   "entry",
		"content":  "entry",
		"note":     "entry",
		"text":     "entry",
		"old":      "replace",
		"previous": "replace",
	})
	var args struct {
		Entry   string `json:"entry"`
		Replace string `json:"replace"`
	}
	if err := json.Unmarshal(norm, &args); err != nil || strings.TrimSpace(args.Entry) == "" {
		return agent.ToolOutput{
			Content:        "缺少有效的教训正文参数 entry。",
			IsError:        true,
			Summary:        "learn: 参数无效",
			SkipRepetition: true,
		}
	}

	var (
		cwd          string
		isolated     bool
		readOnly     bool
		memoryAccess string
	)
	if tc != nil {
		cwd = tc.Scope.CWD
		isolated = tc.ScopeState.IsolatedContext
		readOnly = tc.EffectiveReadOnly
		if tc.Role != nil {
			memoryAccess = tc.Role.MemoryAccess
		}
		if !isolated && tc.SessionID != "" && t.bundle.IsSessionIsolated != nil && t.bundle.IsSessionIsolated(tc.SessionID) {
			isolated = true
		}
	}
	res, err := t.bundle.Memory.Learn(memory.LearnInput{
		ProjectCWD:      cwd,
		Entry:           args.Entry,
		Replace:         args.Replace,
		IsolatedContext: isolated,
		ReadOnly:        readOnly,
		MemoryAccess:    memoryAccess,
	})
	if err != nil {
		return agent.ToolOutput{
			Content: fmt.Sprintf("记录项目教训失败：%v", err),
			IsError: true,
			Summary: "记录项目教训失败",
		}
	}

	return agent.ToolOutput{
		Content: res.Output,
		IsError: false,
		Summary: res.Summary,
		Details: marshalDetails(learnToolDetails{
			CanonicalProject: res.CanonicalProject,
			LearnedPath:      res.LearnedPath,
			Changed:          res.Changed,
			Updated:          res.Updated,
		}),
	}
}
