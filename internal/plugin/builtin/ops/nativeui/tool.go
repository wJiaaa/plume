// Package nativeui 实现 plume.native-ui 内置插件的纯领域层（零 GUI，入 DOMAIN_OR_BASE）：
// 承载嵌入式 ui_help 语法手册、ui_help 只读工具、:followup 系统提示词规则与下轮诊断注入钩子。
//
// tool.go 定义插件标识常量、//go:embed 文档加载与 ui_help 原生只读工具。
package nativeui

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

const (
	// PluginID 为原生界面与下一步建议内置插件的保留唯一标识。
	PluginID = "plume.native-ui"
	// HelpToolName 为向模型按需返回 ```ui 语法手册的只读工具名。
	HelpToolName = "ui_help"
	// MaxDiagnosticsPerSession 限制单会话下轮附带给模型的原生界面块诊断上限。
	MaxDiagnosticsPerSession = 8
)

//go:embed ui_help_doc.md
var embeddedHelpDoc string

var (
	_ agent.Tool                 = (*HelpTool)(nil)
	_ agent.ToolMetadataProvider = (*HelpTool)(nil)
	_ agent.TopLevelOnlyTool     = (*HelpTool)(nil)
)

// HelpTool 按需返回 Plume ```ui 22 类原生组件语法、硬门限与 :followup 规范文档（仅顶层会话可见、只读）。
type HelpTool struct{}

// NewHelpTool 构造 ui_help 工具实例。
func NewHelpTool() *HelpTool { return &HelpTool{} }

// TopLevelOnly 声明 ui_help 仅在顶层会话暴露，子智能体与侧聊会话隐藏。
func (*HelpTool) TopLevelOnly() bool { return true }

// ReadOnly 声明 ui_help 为纯只读工具。
func (*HelpTool) ReadOnly() bool { return true }

// Meta 返回确定性工具排序与插件归属元数据。
func (*HelpTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    HelpToolName,
		Plugin:  PluginID,
		Builtin: true,
	}
}

// Definition 返回 ui_help 的 JSON Schema 工具声明。
func (*HelpTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        HelpToolName,
		Description: "Return the syntax reference, 22 native component schemas, safety limits, and :followup[...] rules for Plume ```ui interactive blocks.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": map[string]any{
					"type":        "string",
					"description": "Optional section filter: all, layout, display, data, forms, limits, followup.",
					"enum":        []string{"all", "layout", "display", "data", "forms", "limits", "followup"},
				},
			},
		},
	}
}

type helpInput struct {
	Topic string `json:"topic,omitempty"`
}

// Execute 返回嵌入式 ```ui 语法手册（支持按 topic 截取对应章节）。
func (*HelpTool) Execute(_ context.Context, _ *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var in helpInput
	if len(input) > 0 {
		_ = json.Unmarshal(input, &in)
	}
	content := HelpDocForTopic(in.Topic)
	return agent.ToolOutput{
		Content: content,
		Summary: "ui_help",
	}
}

// HelpDocForTopic 返回全量或指定主题的嵌入式 ```ui 语法文档。
func HelpDocForTopic(topic string) string {
	t := strings.ToLower(strings.TrimSpace(topic))
	if t == "" || t == "all" {
		return embeddedHelpDoc
	}
	headingPrefix := ""
	switch t {
	case "layout":
		headingPrefix = "## 1."
	case "display":
		headingPrefix = "## 2."
	case "data", "table", "chart":
		headingPrefix = "## 3."
	case "forms", "form", "button":
		headingPrefix = "## 4."
	case "limits", "limit", "safety":
		headingPrefix = "## 5."
	case "followup":
		headingPrefix = "## 6."
	default:
		return embeddedHelpDoc
	}
	idx := strings.Index(embeddedHelpDoc, headingPrefix)
	if idx < 0 {
		return embeddedHelpDoc
	}
	rest := embeddedHelpDoc[idx:]
	if next := strings.Index(rest[len(headingPrefix):], "\n## "); next >= 0 {
		return strings.TrimSpace(rest[:len(headingPrefix)+next])
	}
	return strings.TrimSpace(rest)
}
