// tool_lsp.go 实现 Phase 6 的 lsp 语言服务语义工具：按 OperationPermissionClass 对齐 read/write，
// 计划只读模式硬拦截 rename，缺失或冷启动未就绪服务器坚决拒绝 rename 降级。
package ext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/approval"
)

type lspTool struct {
	bundle *Bundle
}

// ReadOnly 返回 true 使未解析入参时的静态能力描述对齐只读查询；
// 实际并发分组与计划模式白名单统一由 ReadOnlyForInput 按具体操作精确判定。
func (*lspTool) ReadOnly() bool { return true }

// ReadOnlyForInput 按具体操作区分只读语义查询与 rename 写操作，确保 rename 绝不混入并发只读组且在计划模式下被工具层拦截。
func (*lspTool) ReadOnlyForInput(input json.RawMessage) bool {
	req, err := lsp.ParseToolRequest(input)
	if err != nil {
		return false
	}
	if strings.TrimSpace(string(req.Operation)) == "" {
		if m, merr := decodeJSONObject(input); merr == nil {
			if strings.EqualFold(extractStringArg(m, "action"), string(lsp.OpRename)) {
				return false
			}
		}
		return false
	}
	return lsp.OperationPermissionClass(req.Operation) == lsp.PermissionRead
}

// Meta 返回 LSP 语义分析工具的系统提示词元信息。
func (*lspTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "lsp",
		Kind:    prompt.ToolKindSearch,
		Plugin:  PluginLSP,
		Builtin: true,
	}
}

// Definition 返回暴露给模型的 lsp 工具 JSON Schema 定义。
func (*lspTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "lsp",
		Description: "基于语言服务器（TS/JS、Python、Go、Rust、C/C++）执行精确语义查询（definition/references/hover/documentSymbol/workspaceSymbol/implementation/callHierarchy/diagnostics）与重命名（rename，需写权限且绝不降级文本替换）。",
		InputSchema: lsp.ToolInputSchema(),
	}
}

// Execute 解析参数并调度目标语言服务器执行语义查询或重命名操作。
func (t *lspTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.LSP == nil {
		return agent.ToolOutput{Content: "LSP 管理器未初始化。", IsError: true, Summary: "LSP 未就绪"}
	}
	req, err := lsp.ParseToolRequest(input)
	if err != nil {
		return agent.ToolOutput{
			Content:        err.Error(),
			IsError:        true,
			Summary:        "lsp: 参数无效",
			SkipRepetition: true,
		}
	}
	if strings.TrimSpace(string(req.Operation)) == "" {
		return agent.ToolOutput{
			Content:        "lsp 缺少必需参数 operation。",
			IsError:        true,
			Summary:        "lsp: 参数无效",
			SkipRepetition: true,
		}
	}

	permClass := lsp.OperationPermissionClass(req.Operation)
	// 计划只读模式强制硬拦截 rename（无论 apply=true 还是 preview，归写操作一律拒绝）。
	if tc != nil && tc.EffectiveReadOnly && permClass == lsp.PermissionWrite {
		return agent.ToolOutput{
			Content: "计划模式（只读）下禁止执行 LSP rename 写操作。",
			IsError: true,
			Status:  "denied",
			Summary: "已拒绝重命名",
			Details: marshalDetails(lsp.ResultDetails{
				Operation:     req.Operation,
				Confidence:    "degraded",
				Degraded:      true,
				DegradeReason: "plan_mode_readonly",
				Symbol:        req.Symbol,
			}),
		}
	}

	cwd := ""
	if tc != nil {
		cwd = tc.Scope.CWD
		if tc.SessionID != "" && cwd != "" {
			t.bundle.LSP.AttachSession(tc.SessionID, cwd)
		}
	}

	// rename 涉及跨文件写盘，串行化避免与并发组内其他 rename 互相踩踏。
	if permClass == lsp.PermissionWrite {
		t.bundle.renameMu.Lock()
		defer t.bundle.renameMu.Unlock()
	}

	var auth lsp.Authorizer
	if tc != nil {
		inputCopy := append(json.RawMessage(nil), input...)
		auth = &lsp.ScopeAuthorizer{
			Scope:             tc.Scope,
			Permission:        approval.PermissionMode(tc.Permission),
			EffectiveReadOnly: tc.EffectiveReadOnly,
			Ask: func(askCtx context.Context, p lsp.ApprovalPrompt) (bool, error) {
				title := "允许 LSP 读取文件"
				if p.Write {
					title = "允许 LSP 重命名修改文件"
				}
				reqApproval := agent.ApprovalRequest{
					ToolName:     "lsp",
					Title:        title,
					Summary:      p.DisplayPath,
					Reason:       p.Reason,
					Detail:       p.Path,
					Subject:      p.Subject,
					Plugin:       p.Plugin,
					ToolInput:    inputCopy,
					AllowAlways:  p.AllowAlways,
					MustAskHuman: !p.AllowAlways,
				}
				if p.Write {
					reqApproval.DiffPath = p.Path
				}
				// 统一经 tc.Approve（外层 WrapApprover）单次派发 PermissionRequest 钩子并强制安全护栏。
				return tc.Approve(askCtx, reqApproval)
			},
		}
	}

	res := t.bundle.LSP.ExecuteTool(ctx, req, lsp.ExecuteOptions{
		WorkspaceRoot: cwd,
		Authorizer:    auth,
	})

	status := ""
	if res.IsError {
		if ctx.Err() != nil {
			status = "stopped"
		} else if strings.Contains(res.Output, lsp.ErrUnauthorized.Error()) || strings.Contains(res.Output, "用户拒绝了") {
			status = "denied"
		}
	}

	return agent.ToolOutput{
		Content: res.Output,
		IsError: res.IsError,
		Status:  status,
		Summary: firstNonEmptyStr(res.Summary, fmt.Sprintf("LSP %s", req.Operation)),
		Details: marshalDetails(res.Details),
	}
}
