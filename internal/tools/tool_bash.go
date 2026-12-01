// 受沙箱与权限审批约束的 shell 命令执行工具（bash）与流式输出合批写入器。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/sandbox"
)

type bashTool struct{}

func (bashTool) ReadOnly() bool { return false }

func (bashTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "bash",
		Description: "在当前工作目录执行 shell 命令（受当前权限模式与沙箱约束）。如需离开沙箱执行，传 escalate=true 并说明 reason。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":     map[string]any{"type": "string", "description": "要执行的 shell 命令"},
				"description": map[string]any{"type": "string", "description": "一句话说明这条命令要做什么"},
				"timeout_sec": map[string]any{"type": "integer", "description": "超时秒数（默认 30，上限 120）"},
				"escalate":    map[string]any{"type": "boolean", "description": "是否申请离开沙箱运行（必须人工批准）"},
				"reason":      map[string]any{"type": "string", "description": "申请提权的理由"},
			},
			"required": []string{"command"},
		},
	}
}

func (bashTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		TimeoutSec  int    `json:"timeout_sec"`
		Escalate    bool   `json:"escalate"`
		Reason      string `json:"reason"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return agent.ToolOutput{Content: "缺少 command 参数", IsError: true, Summary: "bash 参数错误"}
	}

	desc := strings.TrimSpace(args.Description)
	label := desc
	if label == "" {
		label = args.Command
		if r := []rune(label); len(r) > 42 {
			label = string(r[:42]) + "…"
		}
	}

	// 决定沙箱策略与是否需要审批。
	risk := agent.AssessCommand(args.Command, tc.Scope)
	policy := sandbox.Policy{WorkspaceRoot: tc.Scope.CWD}
	needAsk := false
	askTitle := "允许运行命令？"
	askReason := risk.Reason
	allowAlways := risk.AllowAlways
	subject := "bash:" + firstCommandWord(args.Command)

	switch {
	case args.Escalate:
		// 提权离开沙箱：任何档位都必须人点头且不允许「以后不再问」。
		policy.Mode = sandbox.ModeFullAccess
		needAsk = true
		askTitle = "申请离开沙箱运行命令？"
		askReason = strings.TrimSpace(args.Reason)
		if askReason == "" {
			askReason = "命令申请脱离沙箱以完全权限运行"
		}
		allowAlways = false
		subject = ""
	case risk.MustAskHuman:
		policy.Mode = sandbox.ModeWorkspaceWrite
		if tc.Permission == agent.PermissionFull {
			policy.Mode = sandbox.ModeFullAccess
		}
		needAsk = true
		allowAlways = false
		subject = ""
	case tc.Permission == agent.PermissionFull:
		policy.Mode = sandbox.ModeFullAccess
	case tc.Permission == agent.PermissionAsk:
		policy.Mode = sandbox.ModeReadOnly
		if !agent.IsReadOnlyCommand(args.Command) {
			needAsk = true
			policy.Mode = sandbox.ModeWorkspaceWrite
			if askReason == "" {
				askReason = "当前为「请求批准」模式，非只读命令需确认"
			}
			allowAlways = !risk.Risky || risk.AllowAlways
		}
	default: // PermissionAuto
		policy.Mode = sandbox.ModeWorkspaceWrite
		if risk.Risky {
			needAsk = true
		}
	}

	if needAsk {
		ok, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    "bash",
			Title:       askTitle,
			Summary:     label,
			Reason:      askReason,
			Detail:      args.Command,
			Subject:     subject,
			AllowAlways: allowAlways,
		})
		if err != nil || !ok {
			status := "denied"
			if ctx.Err() != nil {
				status = "stopped"
			}
			return agent.ToolOutput{Content: "用户拒绝了执行命令：" + args.Command, IsError: true, Status: status, Summary: "已拒绝运行 " + label}
		}
	}

	timeout := defaultBashTimeout
	if args.TimeoutSec > 0 {
		timeout = min(time.Duration(args.TimeoutSec)*time.Second, maxBashTimeout)
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd, err := sandbox.Command(runCtx, policy, args.Command, tc.Scope.CWD)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnavailable) {
			return agent.ToolOutput{
				Content: err.Error() + "。如确实需要运行，可带 escalate=true 并说明理由向用户申请提权。",
				IsError: true,
				Summary: "沙箱不可用 " + label,
			}
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "启动命令失败"}
	}

	streamW := &liveToolWriter{emit: tc.EmitOutput}
	cmd.Stdout = streamW
	cmd.Stderr = streamW
	runErr := cmd.Run()
	streamW.Flush()
	output := truncateOutput(strings.TrimRight(streamW.String(), "\n"))
	if output == "" {
		output = "（没有输出）"
	}

	if runErr != nil {
		if ctx.Err() != nil {
			return agent.ToolOutput{
				Content: output,
				IsError: true,
				Status:  "stopped",
				Summary: "已停止 " + label,
			}
		}
		if runCtx.Err() == context.DeadlineExceeded {
			return agent.ToolOutput{
				Content: fmt.Sprintf("命令超时（%s）：\n%s", timeout, output),
				IsError: true,
				Summary: "超时 " + label,
			}
		}
		if policy.Mode != sandbox.ModeFullAccess && sandbox.LooksDenied(output) {
			output += "\n\n[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("命令退出失败（%v）：\n%s", runErr, output),
			IsError: true,
			Summary: "失败 " + label,
		}
	}
	summary := "运行 " + label
	if desc != "" {
		summary = desc
	}
	return agent.ToolOutput{
		Content: output,
		Summary: summary,
	}
}

type liveToolWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	pending bytes.Buffer
	last    time.Time
	emit    func(string)
}

func (w *liveToolWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	var flush string
	if w.emit != nil {
		w.pending.Write(p)
		now := time.Now()
		if now.Sub(w.last) >= 80*time.Millisecond || w.pending.Len() >= 1024 {
			flush = w.pending.String()
			w.pending.Reset()
			w.last = now
		}
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
	return len(p), nil
}

func (w *liveToolWriter) Flush() {
	w.mu.Lock()
	var flush string
	if w.emit != nil && w.pending.Len() > 0 {
		flush = w.pending.String()
		w.pending.Reset()
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
}

func (w *liveToolWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func firstCommandWord(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return filepath.Base(fields[0])
}
