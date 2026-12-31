// search.go 定义统一延迟工具检索/调用代理定义（tool_search + tool_call）与 MCP 工具代理转发执行。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/llm"
)

const (
	defaultSearchLimit = 5
	maxSearchLimit     = 10
)

// SearchToolDefinition 返回暴露给模型的 tool_search 统一延迟工具检索定义。
func SearchToolDefinition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name: MCPToolSearch,
		Description: `Find deferred plugin and MCP tools listed in the system prompt catalog. ` +
			`They are not in your direct tool list until you search. Search by what you need to do, a tool name, or a source; ` +
			`each match comes back with its full input schema and a bound ref. Then run it with ` + "`" + MCPToolCall + "`" + `.`,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": `What you need to do, or a tool, plugin, or server name, e.g. "linear create issue".`,
				},
				"source": map[string]any{
					"type":        "string",
					"description": "Only search one MCP server or plugin namespace.",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": fmt.Sprintf("How many matches to return, 1-%d. Default %d.", maxSearchLimit, defaultSearchLimit),
					"minimum":     1,
					"maximum":     maxSearchLimit,
				},
			},
			"required": []string{"query"},
		},
	}
}

// CallToolDefinition 返回暴露给模型的 tool_call 统一延迟工具执行入口定义（支持可选绑定 ref 校验）。
func CallToolDefinition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        MCPToolCall,
		Description: fmt.Sprintf(`Run a deferred plugin or MCP tool found with %q. "tool" is the exact name returned; pass the returned "ref" when available and "arguments" matching its input schema.`, MCPToolSearch),
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tool": map[string]any{
					"type":        "string",
					"description": fmt.Sprintf(`Exact tool name from %s, e.g. "mcp__linear__create_issue" or a deferred plugin tool ID.`, MCPToolSearch),
				},
				"ref": map[string]any{
					"type":                 "object",
					"description":          fmt.Sprintf("Optional bound ref returned by %s for session/epoch/instanceGen validation.", MCPToolSearch),
					"additionalProperties": true,
				},
				"arguments": map[string]any{
					"type":                 "object",
					"description":          "Arguments for that tool, matching its input schema.",
					"additionalProperties": true,
				},
			},
			"required": []string{"tool"},
		},
	}
}

// ExecuteCallTool 执行 tool_call 代理：按名称查找工具（含常驻工具）、校验对象入参和必填键并转发至目标工具审批与调用。
func (m *Manager) ExecuteCallTool(ctx context.Context, args map[string]any, run ToolRunContext) ToolCallResult {
	nameRaw, _ := args["tool"].(string)
	name := strings.TrimSpace(nameRaw)
	all := m.Tools()
	if name == "" {
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: fmt.Sprintf(`%s needs "tool" (the exact name %s returned) and "arguments".`, MCPToolCall, MCPToolSearch)},
			IsError:         true,
		}
	}
	target, ok := FindTool(all, name)
	if !ok {
		return ToolCallResult{
			ProcessedResult: ProcessedResult{Output: formatNotFoundTool(name, all)},
			IsError:         true,
		}
	}

	inputRaw := args["arguments"]
	if inputRaw == nil {
		inputRaw = map[string]any{}
	}
	if s, ok := inputRaw.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) == nil {
			inputRaw = parsed
		}
	}
	inputMap, ok := inputRaw.(map[string]any)
	if !ok || inputMap == nil {
		schemaRaw, _ := json.Marshal(target.Parameters)
		return ToolCallResult{
			ProcessedResult: ProcessedResult{
				Output: fmt.Sprintf(`"arguments" must be an object matching %s's input schema, so it was not called.`+"\nInput schema: %s", target.Name, string(schemaRaw)),
			},
			IsError: true,
		}
	}

	missing := missingRequiredArgs(target.Parameters, inputMap)
	if len(missing) > 0 {
		schemaRaw, _ := json.Marshal(target.Parameters)
		return ToolCallResult{
			ProcessedResult: ProcessedResult{
				Output: fmt.Sprintf("%s was not called: required arguments are missing (%s). Fix them and call again.\nInput schema: %s", target.Name, strings.Join(missing, ", "), string(schemaRaw)),
			},
			IsError: true,
		}
	}
	return m.callEntry(ctx, target, inputMap, run)
}
