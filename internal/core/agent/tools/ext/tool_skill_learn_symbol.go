// tool_skill_learn_symbol.go 实现 Phase 6 的 skill、learn 与 symbol 三个核心扩展工具。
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
	"plume/internal/core/commands/symbols"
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
		Description: "按名称加载已启用技能的完整正文（自动展开 ${CLAUDE_SKILL_DIR} 与 ${CLAUDE_PLUGIN_ROOT}，同会话自动去重，压缩后可重新加载）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "目标技能名称（对应系统提示词 <available_skills> 或 $技能名）",
				},
				"args": map[string]any{
					"type":        "string",
					"description": "可选：附带给该技能任务的补充说明或参数",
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
		Description: "将本项目长期有效的工程约定、踩坑教训或偏好记录到项目 learned.md（工作树自动归属主仓、自动脱敏密钥与本机路径并防重）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entry": map[string]any{
					"type":        "string",
					"description": "简明单行项目教训或约定（≤300 字，不含密钥与本机绝对路径）",
				},
				"replace": map[string]any{
					"type":        "string",
					"description": "可选：要原地更新替换的旧教训文本片段；留空表示防重追加",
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

	cwd := ""
	if tc != nil {
		cwd = tc.Scope.CWD
	}
	res, err := t.bundle.Memory.Learn(memory.LearnInput{
		ProjectCWD: cwd,
		Entry:      args.Entry,
		Replace:    args.Replace,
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

// --- symbol ---

type symbolTool struct {
	bundle *Bundle
}

type symbolToolDetails struct {
	Query        string `json:"query,omitempty"`
	TotalMatches int    `json:"totalMatches"`
	Shown        int    `json:"shown"`
	Truncated    bool   `json:"truncated,omitempty"`
	FileCount    int    `json:"fileCount"`
	SymbolCount  int    `json:"symbolCount"`
}

// ReadOnly 返回 true，代码符号索引查询属于只读操作。
func (*symbolTool) ReadOnly() bool { return true }

// Meta 返回 symbol 工具的系统提示词元信息。
func (*symbolTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "symbol",
		Kind:    prompt.ToolKindSearch,
		Plugin:  PluginSymbols,
		Builtin: true,
	}
}

// Definition 返回 symbol 工具的 JSON Schema 定义。
func (*symbolTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "symbol",
		Description: "基于 20 种编程语言正则符号索引快速查找函数、类型、类、方法、接口与常量定义（只读；触及 40000 符号上限或动态宏定义时请回落 grep）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "要查找的符号名（支持精确、前缀、驼峰缩写与模糊子序列匹配）",
				},
				"exact": map[string]any{
					"type":        "boolean",
					"description": "是否仅精确匹配符号名（忽略大小写，默认 false）",
				},
				"language": map[string]any{
					"type":        "string",
					"description": "可选：按语言过滤（如 go/ts/js/python/rust/java/cpp/swift/kotlin 等）",
				},
				"kind": map[string]any{
					"type":        "string",
					"description": "可选：按符号类别过滤（func/method/class/struct/interface/type/enum/const/var/trait/module/table）",
				},
				"path_prefix": map[string]any{
					"type":        "string",
					"description": "可选：按相对工作区路径前缀过滤",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "最多返回条数（默认 30，上限 100）",
				},
			},
			"required": []string{"query"},
		},
	}
}

// Execute 在工作区代码索引中检索符号定义、引用或文件大纲。
func (t *symbolTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.Symbols == nil {
		return agent.ToolOutput{Content: "符号索引器未初始化。", IsError: true, Summary: "查找符号失败"}
	}
	norm := remapJSONAliases(input, map[string]string{
		"name":       "query",
		"symbol":     "query",
		"pattern":    "query",
		"lang":       "language",
		"type":       "kind",
		"pathPrefix": "path_prefix",
		"path":       "path_prefix",
	})
	var args struct {
		Query      string `json:"query"`
		Exact      bool   `json:"exact"`
		Language   string `json:"language"`
		Kind       string `json:"kind"`
		PathPrefix string `json:"path_prefix"`
		Limit      int    `json:"limit"`
	}
	if err := json.Unmarshal(norm, &args); err != nil {
		return agent.ToolOutput{
			Content:        "symbol 参数 JSON 无效。",
			IsError:        true,
			Summary:        "symbol: 参数无效",
			SkipRepetition: true,
		}
	}
	if strings.TrimSpace(args.Query) == "" && strings.TrimSpace(args.Language) == "" &&
		strings.TrimSpace(args.Kind) == "" && strings.TrimSpace(args.PathPrefix) == "" {
		return agent.ToolOutput{
			Content:        "缺少有效的查询条件 query。",
			IsError:        true,
			Summary:        "symbol: 参数无效",
			SkipRepetition: true,
		}
	}

	cwd := ""
	if tc != nil {
		cwd = tc.Scope.CWD
	}
	res := symbols.ExecuteTool(ctx, t.bundle.Symbols, cwd, symbols.QueryOptions{
		Query:      args.Query,
		Exact:      args.Exact,
		Language:   args.Language,
		Kind:       args.Kind,
		PathPrefix: args.PathPrefix,
		Limit:      args.Limit,
	})
	return agent.ToolOutput{
		Content: res.Output,
		IsError: res.IsError,
		Summary: res.Summary,
		Details: marshalDetails(symbolToolDetails{
			Query:        res.Result.Query,
			TotalMatches: res.Result.TotalMatches,
			Shown:        len(res.Result.Hits),
			Truncated:    res.Result.Truncated,
			FileCount:    res.Result.Stats.FileCount,
			SymbolCount:  res.Result.Stats.SymbolCount,
		}),
	}
}
