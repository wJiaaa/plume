// tool_mcp.go 实现动态直曝 MCP 工具包装器、审批/永久授权桥接与多模态/文档预览卡结果转换。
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
	"plume/internal/core/workspace/approval"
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
		Pinned:   t.entry.Pinned,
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
	runCtx, denied := buildMCPRunContext(t.bundle, tc)
	res := t.bundle.MCP.CallTool(ctx, t.entry.Name, argsMap, runCtx)
	return mcpResultToToolOutput(ctx, res, formatMCPSummary(res, t.entry.ServerName+" → "+t.entry.RawName), denied)
}

type mcpApprovalCapture struct {
	dec      agent.ApprovalDecision
	reason   string
	captured bool
}

func buildMCPRunContext(bundle *Bundle, tc *agent.ToolContext) (mcp.ToolRunContext, *mcpApprovalCapture) {
	var sc *scratch.Manager
	if tc != nil && tc.Scratch != nil {
		sc = tc.Scratch
	} else if bundle != nil {
		sc = bundle.Scratch
	}

	sessionID := ""
	callID := ""
	var onProgress func(string)
	if tc != nil {
		sessionID = tc.SessionID
		callID = tc.CallID
		onProgress = tc.EmitOutput
	}
	captured := &mcpApprovalCapture{}

	approveFn := func(ctx context.Context, req mcp.ApprovalPrompt) (bool, error) {
		if tc == nil {
			return false, nil
		}
		if tc.EffectiveReadOnly && !req.Meta.EffectiveReadOnly {
			return false, nil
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
			// auto 档下仅在非破坏性且未命中任何受保护红线（DataDir/.plume/config.json/畸形重复键 JSON 等）时直通；
			// 破坏性调用、受保护入参、ask 档及完全访问全部统一收口到 tc.Approve 唯一闸门，杜绝 auto 弱于 bypass 的倒置。
			if approval.NormalizeMode(tc.Permission) == agent.PermissionAuto &&
				!req.Meta.DestructiveHint &&
				!agent.CheckProtectedToolInput(tc.Scope, tc.Permission, tc.EffectiveReadOnly, req.Meta.QualifiedName, toolInput, nil).Protected() {
				return true, nil
			}
			dec, err := tc.Approve(ctx, agent.ApprovalRequest{
				ToolName:     req.Meta.QualifiedName,
				Title:        req.Title,
				Summary:      req.Title,
				Reason:       req.Title,
				Detail:       req.DetailJSON,
				Subject:      req.Subject,
				Plugin:       req.Meta.PluginNamespace,
				ToolInput:    toolInput,
				AllowAlways:  req.AllowAlways,
				MustAskHuman: !req.AllowAlways,
				Rejudge:      true,
			})
			if errors.Is(err, agent.ErrPermissionChanged) && ctx.Err() == nil {
				continue // 卡挂着时用户切了档或命中新授权：按最新状态从头再判
			}
			if err != nil || !dec.Approved() {
				captured.dec = dec
				captured.reason = req.Title
				captured.captured = true
				return false, err
			}
			return true, nil
		}
	}

	return mcp.ToolRunContext{
		SessionID:  sessionID,
		CallID:     callID,
		ReaderTool: "read",
		Scratch:    sc,
		Approve:    approveFn,
		OnProgress: onProgress,
	}, captured
}

func mcpResultToToolOutput(ctx context.Context, res mcp.ToolCallResult, summary string, captured *mcpApprovalCapture) agent.ToolOutput {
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

	if res.Denied && captured != nil && captured.captured {
		out := agent.BuildDeniedToolOutput(ctx, captured.dec, captured.reason, res.Output, summary)
		out.Details = details
		return out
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
