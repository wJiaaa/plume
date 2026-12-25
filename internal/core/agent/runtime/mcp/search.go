// search.go 实现 MCP 工具定义 token 估算、>3000 token 自动切换按需代理（tool_search + tool_call）、
// 常驻服务直曝、加权词法检索与代理转发执行。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/llm"
)

const (
	defaultSearchLimit = 5
	maxSearchLimit     = 10
)

// ExposedToolSet 描述某一会话在当前轮次应向模型暴露的 MCP 工具表与系统提示词目录段。
type ExposedToolSet struct {
	Deferred         bool
	DirectTools      []ToolEntry
	ProxyDefinitions []llm.ToolDefinition
	HiddenTools      []ToolEntry
	SystemSection    string
	EstimatedTokens  int
}

// EstimateToolTokens 按 1 token ≈ 3.5 字符粗估工具清单的总定义 token 数。
func EstimateToolTokens(tools []ToolEntry) int {
	if len(tools) == 0 {
		return 0
	}
	var b strings.Builder
	for _, t := range tools {
		b.WriteString(t.Name)
		b.WriteString(t.Description)
		if raw, err := json.Marshal(t.Parameters); err == nil {
			b.Write(raw)
		}
	}
	return int(math.Ceil(float64(len(b.String())) / 3.5))
}

// ResolveExposedTools 计算指定会话应暴露的 MCP 工具集合：
// 当非常驻（!Pinned）工具总定义估算 > DeferTokens（默认 3000）或会话已锁定按需模式时，
// 仅直接暴露常驻工具与 tool_search/tool_call 代理，并生成系统提示词目录段。
func (m *Manager) ResolveExposedTools(sessionID string) ExposedToolSet {
	all := m.Tools()
	var pinned, movable []ToolEntry
	for _, t := range all {
		if t.Pinned {
			pinned = append(pinned, t)
		} else {
			movable = append(movable, t)
		}
	}
	est := EstimateToolTokens(movable)
	alreadyDeferred := m.deferred.Has(sessionID)
	if len(movable) > 0 && (alreadyDeferred || est > m.deferThreshold) {
		if sessionID != "" && !alreadyDeferred {
			if err := m.deferred.Add(sessionID); err != nil {
				m.warnf(fmt.Sprintf("持久化会话 %s 按需工具模式失败：%s", sessionID, transport.RedactText(err.Error())))
			}
		}
		return ExposedToolSet{
			Deferred:         true,
			DirectTools:      pinned,
			ProxyDefinitions: []llm.ToolDefinition{SearchToolDefinition(), CallToolDefinition()},
			HiddenTools:      movable,
			SystemSection:    DeferredPromptSection(movable),
			EstimatedTokens:  est,
		}
	}
	return ExposedToolSet{
		Deferred:        false,
		DirectTools:     all,
		EstimatedTokens: est,
	}
}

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

// DeferredPromptSection 生成按需模式下注入系统提示词的 MCP 服务与工具目录段。
func DeferredPromptSection(tools []ToolEntry) string {
	type srvGroup struct {
		name  string
		tools []string
	}
	order := make([]string, 0)
	groups := make(map[string]*srvGroup)
	for _, t := range tools {
		g, ok := groups[t.ServerID]
		if !ok {
			g = &srvGroup{name: t.ServerName}
			groups[t.ServerID] = g
			order = append(order, t.ServerID)
		}
		g.tools = append(g.tools, t.RawName)
	}

	lines := []string{
		"## MCP tools to search for",
		"",
		fmt.Sprintf("The tools of these MCP servers are not in your tool list, to keep it short. When a task needs one, call `%s` with what you need to do, a tool name or a server to get its input schema, then run it with `%s`. Search first: their arguments are not guessable.", MCPToolSearch, MCPToolCall),
		"",
	}
	for _, id := range order {
		g := groups[id]
		sortedNames := append([]string(nil), g.tools...)
		sort.Strings(sortedNames)
		summary := ""
		for _, n := range sortedNames {
			next := n
			if summary != "" {
				next = summary + ", " + n
			}
			if len(next) > 240 {
				summary += ", …"
				break
			}
			summary = next
		}
		lines = append(lines, fmt.Sprintf("- MCP server %s (%d tools): %s", g.name, len(g.tools), summary))
	}
	return strings.Join(lines, "\n")
}

// ExecuteSearchTool 执行 tool_search 检索全部非常驻工具并返回带完整 InputSchema 的匹配说明。
func (m *Manager) ExecuteSearchTool(args map[string]any) ToolCallResult {
	return m.ExecuteSearchToolFiltered(args, nil)
}

// ExecuteSearchToolFiltered 在执行 tool_search 前先按调用方提供的策略谓词 allow 裁剪候选工具池，
// 确保被会话过滤器、单步白名单或只读模式禁用的 MCP 工具与服务器名均不会在搜索结果或报错提示中泄露。
func (m *Manager) ExecuteSearchToolFiltered(args map[string]any, allow func(ToolEntry) bool) ToolCallResult {
	query, _ := args["query"].(string)
	sourceRaw, _ := args["source"].(string)
	limit := defaultSearchLimit
	if rawLim, ok := args["limit"]; ok {
		switch v := rawLim.(type) {
		case float64:
			if v == math.Trunc(v) {
				limit = int(v)
			}
		case int:
			limit = v
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	all := m.Tools()
	pool := make([]ToolEntry, 0, len(all))
	for _, t := range all {
		if t.Pinned {
			continue
		}
		if allow != nil && !allow(t) {
			continue
		}
		pool = append(pool, t)
	}

	scoped := pool
	source := strings.ToLower(strings.TrimSpace(sourceRaw))
	if source != "" {
		scoped = nil
		for _, t := range pool {
			if strings.ToLower(t.ServerName) == source {
				scoped = append(scoped, t)
			}
		}
		if len(scoped) == 0 {
			return ToolCallResult{
				ProcessedResult: ProcessedResult{
					Output: fmt.Sprintf("Nothing in the list is called %q. Servers: %s.", sourceRaw, formatServerList(pool)),
				},
				IsError: true,
			}
		}
	}

	ranked := RankTools(scoped, query)
	if len(ranked) == 0 {
		return ToolCallResult{
			ProcessedResult: ProcessedResult{
				Output: fmt.Sprintf("No tool matched %q. Servers: %s. Try other words, or pass \"source\" to list one server's tools.", query, formatServerList(pool)),
			},
		}
	}
	shown := ranked
	if len(shown) > limit {
		shown = shown[:limit]
	}
	more := len(ranked) - len(shown)
	parts := make([]string, 0, len(shown)+1)
	for _, t := range shown {
		parts = append(parts, describeToolEntry(t))
	}
	footer := fmt.Sprintf(`Call one with %s: {"tool": "<name above>", "arguments": {…matching its input schema}}.`, MCPToolCall)
	if more > 0 {
		footer += fmt.Sprintf(` %d more matched; add words or pass "source" to narrow.`, more)
	}
	parts = append(parts, footer)
	return ToolCallResult{ProcessedResult: ProcessedResult{Output: strings.Join(parts, "\n\n")}}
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
