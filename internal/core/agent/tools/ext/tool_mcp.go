// tool_mcp.go 实现 mcp_search、mcp_call 代理工具、动态直曝 MCP 工具包装器、审批/永久授权桥接与多模态/文档预览卡结果转换。
package ext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
)

// MCPToolResultDetails 携带 MCP 工具结果的多模态展示图片、嵌入文档预览卡与落盘引用，供前端渲染。
type MCPToolResultDetails struct {
	ServerName  string            `json:"serverName,omitempty"`
	ToolName    string            `json:"toolName,omitempty"`
	ShownImages []mcp.ImageBlock  `json:"shownImages,omitempty"`
	Documents   []mcp.DocumentRef `json:"documents,omitempty"`
	Spill       *mcp.SpillRef     `json:"spill,omitempty"`
	Denied      bool              `json:"denied,omitempty"`
}

// --- mcp_search ---

type mcpSearchTool struct {
	bundle *Bundle
}

// ReadOnly 返回 true，检索已连接 MCP 工具目录为纯只读操作。
func (*mcpSearchTool) ReadOnly() bool { return true }

// Meta 返回 mcp_search 工具的系统提示词元信息。
func (*mcpSearchTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:     mcp.MCPToolSearch,
		Kind:     prompt.ToolKindSearch,
		Plugin:   PluginMCP,
		Builtin:  true,
		Category: "mcp",
	}
}

// Definition 返回 mcp_search 工具的 JSON Schema 定义。
func (*mcpSearchTool) Definition() llm.ToolDefinition {
	return mcp.SearchToolDefinition()
}

// Execute 按关键词过滤并列举当前已注册的 MCP 工具及其入参摘要。
func (t *mcpSearchTool) Execute(_ context.Context, _ *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.MCP == nil {
		return agent.ToolOutput{Content: "MCP 运行时未初始化。", IsError: true, Summary: "搜索 MCP 工具失败"}
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("mcp_search 参数 JSON 无效：%v", err),
			IsError:        true,
			Summary:        "mcp_search: 参数无效",
			SkipRepetition: true,
		}
	}
	res := t.bundle.MCP.ExecuteSearchTool(argsMap)
	query, _ := argsMap["query"].(string)
	summary := "搜索 MCP 工具"
	if q := strings.TrimSpace(query); q != "" {
		summary = "搜索 MCP 工具 " + q
	}
	return mcpResultToToolOutput(context.Background(), res, summary)
}

// --- mcp_call ---

type mcpCallTool struct {
	bundle *Bundle
}

// ReadOnly 返回 false，远端 MCP 工具调用可能产生外部副作用。
func (*mcpCallTool) ReadOnly() bool { return false }

// ReadOnlyForInput 仅当目标 MCP 工具存在且显式标注为只读且非破坏性（EffectiveReadOnly）时返回 true；
// 非只读、破坏性、未知工具或畸形参数一律保守返回 false。
func (t *mcpCallTool) ReadOnlyForInput(input json.RawMessage) bool {
	if t == nil || t.bundle == nil || t.bundle.MCP == nil {
		return false
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return false
	}
	toolName := extractStringArg(argsMap, "tool")
	if toolName == "" {
		return false
	}
	entry, ok := mcp.FindTool(t.bundle.MCP.Tools(), toolName)
	return ok && entry.Approval.EffectiveReadOnly
}

// Meta 返回 mcp_call 工具的系统提示词元信息。
func (*mcpCallTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:     mcp.MCPToolCall,
		Plugin:   PluginMCP,
		Builtin:  true,
		Category: "mcp",
	}
}

// Definition 返回 mcp_call 通用调用入口的 JSON Schema 定义。
func (*mcpCallTool) Definition() llm.ToolDefinition {
	return mcp.CallToolDefinition()
}

// Execute 按服务器名与工具名路由调用远端 MCP 工具并返回结构化输出。
func (t *mcpCallTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.MCP == nil {
		return agent.ToolOutput{Content: "MCP 运行时未初始化。", IsError: true, Summary: "调用 MCP 工具失败"}
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("mcp_call 参数 JSON 无效：%v", err),
			IsError:        true,
			Summary:        "mcp_call: 参数无效",
			SkipRepetition: true,
		}
	}

	// 计划只读模式下，仅允许代理转发显式标注为只读且非破坏性的 MCP 工具。
	if tc != nil && tc.EffectiveReadOnly {
		toolName, _ := argsMap["tool"].(string)
		if entry, ok := mcp.FindTool(t.bundle.MCP.Tools(), strings.TrimSpace(toolName)); ok && !entry.Approval.EffectiveReadOnly {
			return agent.ToolOutput{
				Content: fmt.Sprintf("计划模式（只读）下禁止调用非只读 MCP 工具：%s → %s。", entry.ServerName, entry.RawName),
				IsError: true,
				Status:  "denied",
				Summary: fmt.Sprintf("已拒绝 %s → %s", entry.ServerName, entry.RawName),
			}
		}
	}

	runCtx := buildMCPRunContext(t.bundle, tc)
	res := t.bundle.MCP.ExecuteCallTool(ctx, argsMap, runCtx)
	return mcpResultToToolOutput(ctx, res, formatMCPSummary(res, strings.TrimSpace(fmt.Sprint(argsMap["tool"]))))
}

// --- 动态直曝 MCP 工具包装器 ---

type mcpDirectTool struct {
	bundle *Bundle
	entry  mcp.ToolEntry
}

// WrapMCPTool 将单条活跃 MCP 工具条目包装为符合 agent.Tool 与 ToolMetadataProvider 契约的直曝工具。
func WrapMCPTool(bundle *Bundle, entry mcp.ToolEntry) agent.Tool {
	return &mcpDirectTool{bundle: bundle, entry: entry}
}

// Definition 返回单条直连 MCP 工具的原始 JSON Schema 定义。
func (t *mcpDirectTool) Definition() llm.ToolDefinition {
	return t.entry.LLMDefinition()
}

// ReadOnly 仅在服务端注解同时满足 readOnlyHint && !destructiveHint 时为真。
func (t *mcpDirectTool) ReadOnly() bool {
	return t.entry.Approval.EffectiveReadOnly
}

// Meta 返回直连 MCP 工具的提示词元数据。
func (t *mcpDirectTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:     t.entry.Name,
		Plugin:   t.entry.Approval.PluginNamespace,
		Builtin:  false,
		Category: "mcp",
	}
}

// Execute 直接经 MCP 管理器调用绑定的远端服务器工具。
func (t *mcpDirectTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.MCP == nil {
		return agent.ToolOutput{Content: "MCP 运行时未初始化。", IsError: true, Summary: t.entry.Name}
	}
	if tc != nil && tc.EffectiveReadOnly && !t.entry.Approval.EffectiveReadOnly {
		return agent.ToolOutput{
			Content: fmt.Sprintf("计划模式（只读）下禁止调用非只读 MCP 工具：%s → %s。", t.entry.ServerName, t.entry.RawName),
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("已拒绝 %s → %s", t.entry.ServerName, t.entry.RawName),
		}
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("MCP 工具 %s 参数 JSON 无效：%v", t.entry.Name, err),
			IsError:        true,
			Summary:        fmt.Sprintf("%s: 参数无效", t.entry.RawName),
			SkipRepetition: true,
		}
	}
	runCtx := buildMCPRunContext(t.bundle, tc)
	res := t.bundle.MCP.CallTool(ctx, t.entry.Name, argsMap, runCtx)
	return mcpResultToToolOutput(ctx, res, formatMCPSummary(res, t.entry.ServerName+" → "+t.entry.RawName))
}

func buildMCPRunContext(bundle *Bundle, tc *agent.ToolContext) mcp.ToolRunContext {
	var sc *scratch.Manager
	if tc != nil && tc.Scratch != nil {
		sc = tc.Scratch
	} else if bundle != nil {
		sc = bundle.Scratch
	}

	sessionID := ""
	callID := ""
	permMode := string(agent.PermissionAuto)
	var onProgress func(string)
	if tc != nil {
		sessionID = tc.SessionID
		callID = tc.CallID
		permMode = string(agent.NormalizePermissionMode(tc.Permission))
		onProgress = tc.EmitOutput
	}

	var isAlways func(string) bool
	var grantAlways func(string) error
	if bundle != nil && bundle.AlwaysAllow != nil {
		store := bundle.AlwaysAllow
		isAlways = func(subject string) bool {
			return store.Has(agent.AlwaysAllowGrant{Subject: subject, Plugin: PluginMCP})
		}
		grantAlways = func(subject string) error {
			return store.Grant(agent.AlwaysAllowGrant{Subject: subject, Plugin: PluginMCP})
		}
	}

	approveFn := func(ctx context.Context, req mcp.ApprovalPrompt) (mcp.ApprovalDecision, error) {
		if tc == nil {
			return mcp.ApprovalDenied, nil
		}
		if tc.EffectiveReadOnly && !req.Meta.EffectiveReadOnly {
			return mcp.ApprovalDenied, nil
		}
		var toolInput json.RawMessage
		if len(req.ArgumentsMap) > 0 {
			if raw, mErr := json.Marshal(req.ArgumentsMap); mErr == nil {
				toolInput = raw
			}
		} else if trimmed := strings.TrimSpace(req.DetailJSON); strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
			toolInput = json.RawMessage(trimmed)
		}
		for {
			// 只有「请求批准」出审批卡：完全访问一律放行；帮我批准放行普通调用，标注会改动或删除数据（DestructiveHint）的
			// 交给 tc.Approve 自动拦下并把原因回给模型。
			switch agent.NormalizePermissionMode(tc.Permission) {
			case agent.PermissionFull:
				return mcp.ApprovalAllowedOnce, nil
			case agent.PermissionAuto:
				if !req.Meta.DestructiveHint {
					return mcp.ApprovalAllowedOnce, nil
				}
			}
			// 统一经 tc.Approve 执行权威安全矩阵与插件人审前拦截器（tool.approve prompt）。
			ok, err := tc.Approve(ctx, agent.ApprovalRequest{
				ToolName:     req.Meta.QualifiedName,
				Title:        req.Title,
				Summary:      req.Title,
				Detail:       req.DetailJSON,
				Subject:      req.Subject,
				Plugin:       req.Meta.PluginNamespace,
				ToolInput:    toolInput,
				AllowAlways:  req.AllowAlways,
				MustAskHuman: !req.AllowAlways,
				Rejudge:      true,
			})
			if errors.Is(err, agent.ErrPermissionChanged) && ctx.Err() == nil {
				continue // 卡挂着时用户切了档：按新档位从头再判
			}
			return mcpApprovalResult(ok, err)
		}
	}

	return mcp.ToolRunContext{
		SessionID:       sessionID,
		CallID:          callID,
		PermissionMode:  permMode,
		ReaderTool:      "read",
		Scratch:         sc,
		IsAlwaysAllowed: isAlways,
		GrantAlways:     grantAlways,
		Approve:         approveFn,
		OnProgress:      onProgress,
	}
}

// mcpApprovalResult 把审批闸门的结论换成 MCP 的裁决。若宿主审批器选择了「以后不再问」，tc.Approve 已写入
// tc.alwaysStore/会话内存；这里返回 ApprovalAllowedOnce 避免在一次批准中重复写入两次。
func mcpApprovalResult(ok bool, err error) (mcp.ApprovalDecision, error) {
	if err != nil {
		return mcp.ApprovalDenied, err
	}
	if !ok {
		return mcp.ApprovalDenied, nil
	}
	return mcp.ApprovalAllowedOnce, nil
}

func mcpResultToToolOutput(ctx context.Context, res mcp.ToolCallResult, summary string) agent.ToolOutput {
	var images []llm.Content
	if len(res.Images) > 0 {
		images = make([]llm.Content, 0, len(res.Images))
		for _, img := range res.Images {
			images = append(images, llm.Content{
				Type:      "image",
				MediaType: img.MimeType,
				Data:      img.Data,
				Path:      img.Path,
			})
		}
	}

	status := ""
	if res.Denied {
		status = "denied"
		if ctx != nil && ctx.Err() != nil {
			status = "stopped"
		}
	} else if res.IsError && ctx != nil && ctx.Err() != nil {
		status = "stopped"
	}

	var details json.RawMessage
	if res.ServerName != "" || res.ToolName != "" || len(res.ShownImages) > 0 || len(res.Documents) > 0 || res.Spill != nil || res.Denied {
		details = marshalDetails(MCPToolResultDetails{
			ServerName:  res.ServerName,
			ToolName:    res.ToolName,
			ShownImages: res.ShownImages,
			Documents:   res.Documents,
			Spill:       res.Spill,
			Denied:      res.Denied,
		})
	}

	return agent.ToolOutput{
		Content: res.Output,
		Images:  images,
		IsError: res.IsError,
		Status:  status,
		Summary: summary,
		Details: details,
	}
}

func formatMCPSummary(res mcp.ToolCallResult, fallback string) string {
	if res.ServerName != "" && res.ToolName != "" {
		if res.Denied {
			return fmt.Sprintf("已拒绝 %s → %s", res.ServerName, res.ToolName)
		}
		return fmt.Sprintf("%s → %s", res.ServerName, res.ToolName)
	}
	if fallback != "" {
		return fallback
	}
	return "MCP 工具调用"
}

func decodeJSONObject(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return map[string]any{}, nil
	}
	return m, nil
}

func extractStringArg(input map[string]any, keys ...string) string {
	if len(input) == 0 {
		return ""
	}
	for _, k := range keys {
		if raw, ok := input[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
